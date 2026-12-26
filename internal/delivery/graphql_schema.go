package delivery

import (
	"fmt"
	"strings"

	"github.com/ccbrown/api-fu/graphql"
	"github.com/ccbrown/api-fu/graphql/ast"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

var graphDateTime = &graphql.ScalarType{
	Name: "DateTime",
	LiteralCoercion: func(value ast.Value) any {
		return graphDateValue(graphql.StringType.LiteralCoercion(value))
	},
	VariableValueCoercion: graphDateValue,
	ResultCoercion:        graphDateValue,
}

func graphDateValue(value any) any {
	if text, ok := value.(string); ok {
		if _, err := seed.ParseDate(text); err == nil {
			return text
		}
	}
	return nil
}

func buildGraphQLSchema(models []seed.ContentType) (*graphql.Schema, error) {
	sys := &graphql.ObjectType{Name: "Sys", Fields: graphFields{
		"id": {Type: graphql.NewNonNullType(graphql.StringType), Resolve: func(field graphql.FieldContext) (any, error) {
			return field.Object.(string), nil
		}},
	}}
	sysField := &graphql.FieldDefinition{Type: graphql.NewNonNullType(sys), Resolve: func(field graphql.FieldContext) (any, error) {
		return field.Object.(graphNode).data.ID, nil
	}}
	entry := &graphql.InterfaceType{Name: "Entry", Fields: graphFields{"sys": sysField}}
	asset := &graphql.ObjectType{Name: "Asset", Fields: graphFields{
		"sys":         sysField,
		"title":       graphScalarField("title", stringValue),
		"description": graphScalarField("description", stringValue),
		"url":         {Type: graphql.StringType, Arguments: graphLocaleArguments(), Resolve: resolveGraphAssetURL},
	}}
	query := &graphql.ObjectType{Name: "Query", Fields: graphFields{}}
	sysFilter := &graphql.InputObjectType{Name: "SysFilter", Fields: graphArguments{
		"id": {Type: graphql.StringType},
	}}
	addGraphQueries(query, "asset", asset, sysFilter, store.Asset, seed.ContentType{})

	types := make(map[string]*graphql.ObjectType, len(models))
	for _, model := range models {
		name := graphName(model.ID, true)
		if name == "" {
			return nil, fmt.Errorf("content type %q does not produce a GraphQL name", model.ID)
		}
		types[model.ID] = &graphql.ObjectType{
			Name: name, Description: model.Description, Fields: graphFields{"sys": sysField},
			ImplementedInterfaces: []*graphql.InterfaceType{entry},
			IsTypeOf: func(value any) bool {
				node, ok := value.(graphNode)
				return ok && node.data.ContentType == model.ID
			},
		}
	}

	for _, model := range models {
		object := types[model.ID]
		names := map[string]string{"sys": "the built-in sys field"}
		for _, field := range model.Fields {
			definition := graphModelField(field, entry, asset, types)
			if definition == nil {
				continue
			}
			name := graphName(field.ID, false)
			if name == "" {
				return nil, fmt.Errorf("field %q on %q does not produce a GraphQL name", field.ID, model.ID)
			}
			if original, used := names[name]; used {
				return nil, fmt.Errorf("field %q on %q conflicts with %s at GraphQL field %q", field.ID, model.ID, original, name)
			}
			names[name] = fmt.Sprintf("field %q", field.ID)
			object.Fields[name] = definition
		}

		root := graphName(model.ID, false)
		for _, name := range []string{root, root + "Collection"} {
			if _, used := query.Fields[name]; used {
				return nil, fmt.Errorf("content type %q conflicts with GraphQL query field %q", model.ID, name)
			}
		}
		addGraphQueries(query, root, object, sysFilter, store.Entry, model)
	}

	return graphql.NewSchema(&graphql.SchemaDefinition{
		Query: query,
		Directives: map[string]*graphql.DirectiveDefinition{
			"include": graphql.IncludeDirective,
			"skip":    graphql.SkipDirective,
		},
	})
}

type graphFields = map[string]*graphql.FieldDefinition
type graphArguments = map[string]*graphql.InputValueDefinition

// graphName translates model and field IDs to PascalCase and lower camel case.
func graphName(id string, upper bool) string {
	words := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	if len(words) == 0 || (words[0][0] >= '0' && words[0][0] <= '9') {
		return ""
	}
	for i, word := range words {
		initial := strings.ToUpper(word[:1])
		if i == 0 && !upper {
			initial = strings.ToLower(word[:1])
		}
		words[i] = initial + word[1:]
	}
	return strings.Join(words, "")
}

func graphLocaleArguments() graphArguments {
	return graphArguments{"locale": {Type: graphql.StringType}}
}

func graphReadArguments() graphArguments {
	args := graphLocaleArguments()
	args["preview"] = &graphql.InputValueDefinition{Type: graphql.BooleanType}
	return args
}

func graphModelField(field seed.FieldDefinition, entry *graphql.InterfaceType, asset *graphql.ObjectType, types map[string]*graphql.ObjectType) *graphql.FieldDefinition {
	switch {
	case field.Type == "Link" && field.LinkType == "Asset":
		return graphLinkField(field.ID, store.Asset, asset, "")
	case field.Type == "Link" && field.LinkType == "Entry":
		if target := types[field.LinkTarget]; target != nil {
			return graphLinkField(field.ID, store.Entry, target, field.LinkTarget)
		}
		return graphLinkField(field.ID, store.Entry, entry, "")
	case field.Type == "Text":
		return graphScalarField(field.ID, stringValue)
	default:
		kind := modelValueKind(field.Type)
		if graphScalarType(kind) == nil {
			return nil
		}
		return graphScalarField(field.ID, kind)
	}
}

func graphScalarType(kind valueKind) graphql.Type {
	switch kind {
	case stringValue:
		return graphql.StringType
	case integerValue:
		return graphql.IntType
	case numberValue:
		return graphql.FloatType
	case dateValue:
		return graphDateTime
	case booleanValue:
		return graphql.BooleanType
	default:
		return nil
	}
}

func addGraphQueries(query *graphql.ObjectType, name string, item *graphql.ObjectType, sysFilter *graphql.InputObjectType, kind store.Kind, model seed.ContentType) {
	singleArgs := graphReadArguments()
	singleArgs["id"] = &graphql.InputValueDefinition{Type: graphql.NewNonNullType(graphql.StringType)}
	query.Fields[name] = &graphql.FieldDefinition{
		Type: item, Arguments: singleArgs, Resolve: resolveGraphEntry(kind, model.ID),
	}

	filter := &graphql.InputObjectType{Name: item.Name + "Filter", Fields: graphArguments{
		"sys": {Type: sysFilter},
	}}
	order := &graphql.EnumType{Name: item.Name + "Order", Values: make(map[string]*graphql.EnumValueDefinition)}
	addGraphOrder(order, "sys_id", "sys.id")
	for _, field := range model.Fields {
		scalar := graphScalarType(modelValueKind(field.Type))
		if scalar == nil {
			continue
		}
		fieldName := graphName(field.ID, false)
		filter.Fields[fieldName] = &graphql.InputValueDefinition{Type: scalar}
		addGraphOrder(order, fieldName, "fields."+field.ID)
	}

	args := graphReadArguments()
	args["where"] = &graphql.InputValueDefinition{Type: filter}
	args["order"] = &graphql.InputValueDefinition{Type: graphql.NewListType(graphql.NewNonNullType(order))}
	args["skip"] = &graphql.InputValueDefinition{Type: graphql.IntType, DefaultValue: 0}
	args["limit"] = &graphql.InputValueDefinition{Type: graphql.IntType, DefaultValue: collectionLimit}
	query.Fields[name+"Collection"] = &graphql.FieldDefinition{
		Type:      graphCollectionType(item),
		Arguments: args,
		Cost: func(field graphql.FieldCostContext) graphql.FieldCost {
			return graphql.FieldCost{Resolver: 1, Multiplier: graphLimit(field.Arguments)}
		},
		Resolve: resolveGraphCollection(kind, model),
	}
}

func addGraphOrder(order *graphql.EnumType, name, field string) {
	order.Values[name+"_ASC"] = &graphql.EnumValueDefinition{Value: sortSpec{field: field}}
	order.Values[name+"_DESC"] = &graphql.EnumValueDefinition{Value: sortSpec{field: field, descending: true}}
}

func graphCollectionType(item *graphql.ObjectType) *graphql.ObjectType {
	return &graphql.ObjectType{Name: item.Name + "Collection", Fields: graphFields{
		"total": graphCollectionInt(func(page graphCollection) int { return page.total }),
		"skip":  graphCollectionInt(func(page graphCollection) int { return page.skip }),
		"limit": graphCollectionInt(func(page graphCollection) int { return page.limit }),
		"items": {
			Type: graphql.NewNonNullType(graphql.NewListType(item)),
			Resolve: func(field graphql.FieldContext) (any, error) {
				return field.Object.(graphCollection).items, nil
			},
		},
	}}
}

func graphCollectionInt(read func(graphCollection) int) *graphql.FieldDefinition {
	return &graphql.FieldDefinition{Type: graphql.NewNonNullType(graphql.IntType), Resolve: func(field graphql.FieldContext) (any, error) {
		return read(field.Object.(graphCollection)), nil
	}}
}
