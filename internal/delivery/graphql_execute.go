package delivery

import (
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/introspection"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"
	"github.com/vektah/gqlparser/v2/validator/rules"
)

const maxGraphQLTokens = 4096

type graphRequest struct {
	Query         string         `json:"query"`
	OperationName string         `json:"operationName"`
	Variables     map[string]any `json:"variables"`
}

type graphResponse struct {
	Data   *map[string]any `json:"data,omitempty"`
	Errors gqlerror.List   `json:"errors,omitempty"`
}

func (req graphRequest) prepare(schema *ast.Schema) (*graphql.OperationContext, gqlerror.List) {
	doc, err := parser.ParseQueryWithTokenLimit(&ast.Source{Input: req.Query}, maxGraphQLTokens)
	if err != nil {
		return nil, gqlerror.List{gqlerror.WrapIfUnwrapped(err)}
	}
	if errs := validator.ValidateWithRules(schema, doc, rules.NewDefaultRules()); len(errs) != 0 {
		return nil, errs
	}
	operation := doc.Operations.ForName(req.OperationName)
	if operation == nil {
		return nil, gqlerror.List{gqlerror.Errorf("Specify the name of an operation in the GraphQL document")}
	}
	if operation.Operation != ast.Query {
		return nil, gqlerror.List{gqlerror.Errorf("Unsupported GraphQL operation %s", operation.Operation)}
	}
	variables, err := validator.VariableValues(schema, operation, req.Variables)
	if err != nil {
		return nil, gqlerror.List{gqlerror.WrapIfUnwrapped(err)}
	}
	return &graphql.OperationContext{Doc: doc, Operation: operation, Variables: variables}, nil
}

type graphExecution struct {
	schema    *graphSchema
	operation *graphql.OperationContext
	read      *graphRead
	remaining int
	errors    gqlerror.List
}

func (execution *graphExecution) object(typeName string, source any, selections ast.SelectionSet, path ast.Path) map[string]any {
	satisfies := []string{typeName}
	for _, definition := range execution.schema.document.Implements[typeName] {
		satisfies = append(satisfies, definition.Name)
	}
	fields := graphql.CollectFields(execution.operation, selections, satisfies)
	result := make(map[string]any, len(fields))
	for _, field := range fields {
		fieldPath := append(slices.Clone(path), ast.PathName(field.Alias))
		if !execution.spend(1, fieldPath) {
			return nil
		}
		if field.Name == "__typename" {
			result[field.Alias] = typeName
			continue
		}
		errorCount := len(execution.errors)
		args := field.ArgumentMap(execution.operation.Variables)
		value, err := execution.resolve(typeName, field.Name, graphField{read: execution.read, source: source, args: args})
		if err != nil {
			execution.report(field, fieldPath, err)
		} else {
			value = execution.complete(field.Definition.Type, value, field, fieldPath)
		}
		if execution.remaining < 0 {
			return nil
		}
		if value == nil && field.Definition.Type.NonNull {
			if len(execution.errors) == errorCount {
				execution.errors = append(execution.errors, gqlerror.ErrorPathf(fieldPath, "GraphQL field cannot be null"))
			}
			return nil
		}
		result[field.Alias] = value
	}
	return result
}

func (execution *graphExecution) report(field graphql.CollectedField, path ast.Path, err error) {
	reported := gqlerror.WrapPath(path, err)
	var broken *graphLinkError
	if errors.As(err, &broken) {
		reported.Locations = []gqlerror.Location{{Line: field.Position.Line, Column: field.Position.Column}}
		reported.Extensions = broken.extensions()
	}
	execution.errors = append(execution.errors, reported)
}

// spend charges resolved fields, followed collection links and scalar list
// items against the limit of the operation. A negative remainder aborts it.
func (execution *graphExecution) spend(cost int, path ast.Path) bool {
	if execution.remaining < 0 {
		return false
	}
	if execution.remaining < cost {
		execution.remaining = -1
		execution.errors = append(execution.errors, gqlerror.ErrorPathf(path, "GraphQL operation exceeded its field limit"))
		return false
	}
	execution.remaining -= cost
	return true
}

func (execution *graphExecution) complete(typ *ast.Type, value any, field graphql.CollectedField, path ast.Path) any {
	if link, ok := value.(graphLink); ok {
		if !execution.spend(1, path) {
			return nil
		}
		var err error
		if value, err = link.follow(execution.read); err != nil {
			execution.report(field, path, err)
			return nil
		}
	}
	if value == nil {
		return nil
	}
	reflected := reflect.ValueOf(value)
	if reflected.Kind() == reflect.Pointer && reflected.IsNil() {
		return nil
	}
	if typ.Elem != nil {
		if len(field.Selections) == 0 && !execution.spend(reflected.Len(), path) {
			return nil
		}
		list := make([]any, reflected.Len())
		for i := range list {
			itemPath := append(slices.Clone(path), ast.PathIndex(i))
			list[i] = execution.complete(typ.Elem, reflected.Index(i).Interface(), field, itemPath)
			if execution.remaining < 0 || (list[i] == nil && typ.Elem.NonNull) {
				return nil
			}
		}
		return list
	}
	name := typ.NamedType
	if name == "Int" {
		integer, err := graphql.UnmarshalInt32(value)
		if err != nil {
			execution.errors = append(execution.errors, gqlerror.ErrorPathf(path, "GraphQL Int is out of range"))
			return nil
		}
		return integer
	}
	if len(field.Selections) == 0 {
		return value
	}
	if definition := execution.schema.document.Types[name]; definition.IsAbstractType() {
		name = execution.schema.entryNames[value.(graphNode).data.ContentType]
	}
	object := execution.object(name, value, field.Selections, path)
	if object == nil {
		return nil
	}
	return object
}

func (execution *graphExecution) resolve(typeName, fieldName string, field graphField) (any, error) {
	if typeName == "Query" {
		switch fieldName {
		case "__schema":
			return introspection.WrapSchema(execution.schema.document), nil
		case "__type":
			name, _ := field.args["name"].(string)
			return introspection.WrapTypeFromDef(execution.schema.document, execution.schema.document.Types[name]), nil
		}
	}
	if strings.HasPrefix(typeName, "__") {
		return graphIntrospectionField(fieldName, field)
	}
	if resolve := execution.schema.resolvers[typeName][fieldName]; resolve != nil {
		return resolve(field)
	}
	return nil, errors.New("GraphQL field could not be resolved")
}

// The introspection wrappers expose their validated fields as Go methods or
// struct fields. Only the built-in introspection types use this dispatch.
func graphIntrospectionField(name string, field graphField) (any, error) {
	value := reflect.ValueOf(field.source)
	if value.Kind() != reflect.Pointer {
		pointer := reflect.New(value.Type())
		pointer.Elem().Set(value)
		value = pointer
	}
	if typ, ok := value.Interface().(*introspection.Type); ok {
		kind := typ.Kind()
		switch name {
		case "fields", "interfaces":
			if kind != "OBJECT" && kind != "INTERFACE" {
				return nil, nil
			}
		case "inputFields":
			if kind != "INPUT_OBJECT" {
				return nil, nil
			}
		case "enumValues":
			if kind != "ENUM" {
				return nil, nil
			}
		case "possibleTypes":
			if kind != "INTERFACE" && kind != "UNION" {
				return nil, nil
			}
		}
	}
	goName := strings.ToUpper(name[:1]) + name[1:]
	switch name {
	case "args":
		goName = "VisibleArgs"
	case "inputFields":
		goName = "VisibleInputFields"
	}
	if method := value.MethodByName(goName); method.IsValid() {
		var args []reflect.Value
		if method.Type().NumIn() == 1 {
			include, _ := field.args["includeDeprecated"].(bool)
			args = []reflect.Value{reflect.ValueOf(include)}
		}
		return method.Call(args)[0].Interface(), nil
	}
	if member := value.Elem().FieldByName(goName); member.IsValid() && member.CanInterface() {
		return member.Interface(), nil
	}
	return nil, errors.New("GraphQL introspection field could not be resolved")
}
