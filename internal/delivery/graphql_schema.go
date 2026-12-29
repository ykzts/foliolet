package delivery

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/systime"
)

type graphSchema struct {
	document   *ast.Schema
	resolvers  map[string]map[string]graphResolve
	entryNames map[string]string
}

type graphResolve func(graphField) (any, error)

// graphDeferred resolves a list item during completion, so that its error has
// the path of the item and its read counts toward the field limit.
type graphDeferred func() (any, error)

type graphField struct {
	read   *graphRead
	source any
	args   map[string]any
}

func buildGraphQLSchema(models []seed.ContentType) (*graphSchema, error) {
	schema := &graphSchema{
		resolvers: map[string]map[string]graphResolve{
			"Query": {},
			"Sys": {
				"id": func(field graphField) (any, error) { return field.source.(store.Snapshot).ID, nil },
				"firstPublishedAt": func(field graphField) (any, error) {
					return graphTimestamp(field.source.(store.Snapshot).FirstPublishedAt), nil
				},
				"publishedAt": func(field graphField) (any, error) {
					return graphTimestamp(field.source.(store.Snapshot).PublishedAt), nil
				},
			},
			"Asset": {
				"sys":         resolveGraphSys,
				"title":       graphScalarField("title", stringValue),
				"description": graphScalarField("description", stringValue),
				"url":         resolveGraphAssetURL,
			},
		},
		entryNames: make(map[string]string, len(models)),
	}
	var types, root strings.Builder
	types.WriteString(`
		scalar DateTime
		scalar JSON
		type Sys { id: String! firstPublishedAt: DateTime publishedAt: DateTime }
		interface Entry { sys: Sys! }
		input SysFilter { id: String }
		type Asset {
			sys: Sys!
			title(locale: String): String
			description(locale: String): String
			url(locale: String): String
		}
	`)
	schema.addQueries(&types, &root, "asset", "Asset", store.Asset, seed.ContentType{})
	schema.addCollection(&types, "EntryCollection", "Entry")
	for _, model := range models {
		name := graphName(model.ID, true)
		if name == "" {
			return nil, fmt.Errorf("content type %q does not produce a GraphQL name", model.ID)
		}
		schema.entryNames[model.ID] = name
	}
	for _, model := range models {
		model = withoutOmitted(model)
		name := schema.entryNames[model.ID]
		if model.Description != "" {
			description, _ := json.Marshal(model.Description)
			fmt.Fprintln(&types, string(description))
		}
		fmt.Fprintf(&types, "type %s implements Entry { sys: Sys!\n", name)
		var extra strings.Builder
		fields := map[string]graphResolve{"sys": resolveGraphSys}
		names := map[string]string{"sys": "the built-in sys field"}
		var richText []string
		for _, field := range model.Fields {
			output, args, resolve := schema.modelField(name, field)
			fieldName := graphName(field.ID, false)
			if field.Type == "Array" {
				output, args, resolve = schema.arrayField(&extra, name, field)
				if output != graphSymbolList {
					fieldName += "Collection"
				}
			}
			if resolve == nil {
				continue
			}
			if graphName(field.ID, false) == "" {
				return nil, fmt.Errorf("field %q on %q does not produce a GraphQL name", field.ID, model.ID)
			}
			if original, used := names[fieldName]; used {
				return nil, fmt.Errorf("field %q on %q conflicts with %s at GraphQL field %q", field.ID, model.ID, original, fieldName)
			}
			names[fieldName] = fmt.Sprintf("field %q", field.ID)
			fields[fieldName] = resolve
			if field.Type == "RichText" {
				richText = append(richText, output)
			}
			fmt.Fprintf(&types, "%s(%s): %s\n", fieldName, args, output)
		}
		types.WriteString("}\n")
		types.WriteString(extra.String())
		schema.resolvers[name] = fields
		for _, typeName := range richText {
			schema.addRichText(&types, typeName)
		}

		rootName := graphName(model.ID, false)
		for _, field := range []string{rootName, rootName + "Collection"} {
			if _, used := schema.resolvers["Query"][field]; used {
				return nil, fmt.Errorf("content type %q conflicts with GraphQL query field %q", model.ID, field)
			}
		}
		schema.addQueries(&types, &root, rootName, name, store.Entry, model)
	}

	fmt.Fprintf(&types, "type Query {\n%s}\n", root.String())
	var err error
	schema.document, err = gqlparser.LoadSchema(&ast.Source{Name: "seeded GraphQL schema", Input: types.String()})
	if err != nil {
		return nil, err
	}
	return schema, nil
}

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

func (schema *graphSchema) modelField(typeName string, field seed.FieldDefinition) (string, string, graphResolve) {
	const locale = "locale: String"
	const link = locale + ", preview: Boolean"
	switch {
	case field.Type == "Link" && field.LinkType == "Asset":
		return "Asset", link, graphLinkField(typeName, field.ID, store.Asset, nil)
	case field.Type == "Link" && field.LinkType == "Entry":
		output := "Entry"
		targets := graphLinkTargets(field.Validations)
		if len(targets) == 1 && schema.entryNames[targets[0]] != "" {
			output = schema.entryNames[targets[0]]
		}
		return output, link, graphLinkField(typeName, field.ID, store.Entry, targets)
	case field.Type == "RichText":
		return typeName + graphName(field.ID, true), locale, graphRichTextField(field.ID, typeName)
	case field.Type == "Text":
		return "String", locale, graphScalarField(field.ID, stringValue)
	default:
		kind := modelValueKind(field.Type)
		if scalar := graphScalarType(kind); scalar != "" {
			return scalar, locale, graphScalarField(field.ID, kind)
		}
		return "", "", nil
	}
}

const graphSymbolList = "[String]"

// arrayField describes an array field of the owner type. Links use the
// collection type of their only target type. Links to several types get a
// union and a collection of their own, which arrayField adds to types.
func (schema *graphSchema) arrayField(types *strings.Builder, owner string, field seed.FieldDefinition) (string, string, graphResolve) {
	if field.Items == nil {
		return "", "", nil
	}
	args := fmt.Sprintf("locale: String, preview: Boolean, skip: Int = 0, limit: Int = %d", collectionLimit)
	switch {
	case field.Items.Type == "Symbol":
		return graphSymbolList, "locale: String", graphSymbolsField(field.ID)
	case field.Items.Type == "Link" && field.Items.LinkType == "Asset":
		return "AssetCollection", args, graphLinksField(owner, field.ID, store.Asset, nil)
	case field.Items.Type == "Link" && field.Items.LinkType == "Entry":
		targets := graphLinkTargets(field.Items.Validations)
		var names []string
		for _, target := range targets {
			if name := schema.entryNames[target]; name != "" && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		switch {
		case len(names) == 0:
			return "EntryCollection", args, graphLinksField(owner, field.ID, store.Entry, targets)
		case len(targets) == 1:
			return names[0] + "Collection", args, graphLinksField(owner, field.ID, store.Entry, targets)
		}
		prefix := owner + graphName(field.ID, true)
		fmt.Fprintf(types, "union %sItem = %s\n", prefix, strings.Join(names, " | "))
		schema.addCollection(types, prefix+"Collection", prefix+"Item")
		return prefix + "Collection", args, graphLinksField(owner, field.ID, store.Entry, targets)
	default:
		return "", "", nil
	}
}

// graphLinkTargets returns the content types that an entry link accepts. An
// empty list accepts every content type.
func graphLinkTargets(validations []json.RawMessage) []string {
	for _, raw := range validations {
		var validation struct {
			Types []string `json:"linkContentType"`
		}
		if json.Unmarshal(raw, &validation) == nil && len(validation.Types) != 0 {
			return validation.Types
		}
	}
	return nil
}

func graphScalarType(kind valueKind) string {
	switch kind {
	case stringValue:
		return "String"
	case integerValue:
		return "Int"
	case numberValue:
		return "Float"
	case dateValue:
		return "DateTime"
	case booleanValue:
		return "Boolean"
	default:
		return ""
	}
}

func (schema *graphSchema) addQueries(types, root *strings.Builder, name, item string, kind store.Kind, model seed.ContentType) {
	fmt.Fprintf(root, "%s(id: String!, locale: String, preview: Boolean): %s\n", name, item)
	fmt.Fprintf(root, "%sCollection(locale: String, preview: Boolean, where: %sFilter, order: [%sOrder!], skip: Int = 0, limit: Int = %d): %sCollection\n",
		name, item, item, collectionLimit, item)
	schema.addCollection(types, item+"Collection", item)

	var order strings.Builder
	order.WriteString("sys_id_ASC sys_id_DESC\n")
	fmt.Fprintf(types, "input %sFilter { sys: SysFilter\n", item)
	for _, field := range model.Fields {
		kind := modelValueKind(field.Type)
		fieldName := graphName(field.ID, false)
		if kind.isText() {
			fmt.Fprintf(types, "%s_contains: String\n", fieldName)
		}
		scalar := graphScalarType(kind)
		if scalar == "" {
			continue
		}
		fmt.Fprintf(types, "%s: %s\n", fieldName, scalar)
		fmt.Fprintf(&order, "%s_ASC %s_DESC\n", fieldName, fieldName)
	}
	fmt.Fprintf(types, "}\nenum %sOrder { %s}\n", item, order.String())

	schema.resolvers["Query"][name] = resolveGraphEntry(kind, model.ID)
	schema.resolvers["Query"][name+"Collection"] = resolveGraphCollection(kind, model)
}

func (schema *graphSchema) addCollection(types *strings.Builder, name, item string) {
	fmt.Fprintf(types, "type %s { total: Int!, skip: Int!, limit: Int!, items: [%s]! }\n", name, item)
	schema.resolvers[name] = map[string]graphResolve{
		"total": func(field graphField) (any, error) { return field.source.(graphCollection).total, nil },
		"skip":  func(field graphField) (any, error) { return field.source.(graphCollection).skip, nil },
		"limit": func(field graphField) (any, error) { return field.source.(graphCollection).limit, nil },
		"items": func(field graphField) (any, error) { return field.source.(graphCollection).items, nil },
	}
}

func resolveGraphSys(field graphField) (any, error) {
	return field.source.(graphNode).data, nil
}

func graphTimestamp(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return systime.Format(value)
}
