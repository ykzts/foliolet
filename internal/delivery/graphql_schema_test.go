package delivery

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/introspection"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func TestGraphQLSchemaNames(t *testing.T) {
	schema, err := buildGraphQLSchema([]seed.ContentType{{
		ID: "press-release", Fields: []seed.FieldDefinition{{ID: "entry-title", Type: "Symbol"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if schema.document.Query.Fields.ForName("pressRelease") == nil || schema.document.Query.Fields.ForName("pressReleaseCollection") == nil {
		t.Fatalf("unexpected GraphQL query fields: %v", schema.document.Query.Fields)
	}

	for _, tc := range []struct {
		name   string
		models []seed.ContentType
		want   string
	}{
		{"normalized names", []seed.ContentType{{ID: "press-release"}, {ID: "press_release"}}, "pressRelease"},
		{"built-in root", []seed.ContentType{{ID: "asset"}}, "asset"},
		{"collection root", []seed.ContentType{{ID: "article"}, {ID: "article-collection"}}, "articleCollection"},
		{"generated type", []seed.ContentType{{ID: "article"}, {ID: "article-filter"}}, "ArticleFilter"},
		{"rich text type", []seed.ContentType{{ID: "article", Fields: []seed.FieldDefinition{{ID: "body", Type: "RichText"}}}, {ID: "article-body"}}, "ArticleBody"},
		{"built-in field", []seed.ContentType{{ID: "article", Fields: []seed.FieldDefinition{{ID: "sys", Type: "Symbol"}}}}, "sys"},
		{"link array field", []seed.ContentType{{ID: "article", Fields: []seed.FieldDefinition{
			linkArray("related"), {ID: "related-collection", Type: "Symbol"},
		}}}, "relatedCollection"},
		{"link array type", []seed.ContentType{
			{ID: "article", Fields: []seed.FieldDefinition{linkArray("sections", "article", "article-sections")}},
			{ID: "article-sections"},
		}, "ArticleSectionsCollection"},
		{"invalid array field", []seed.ContentType{{ID: "article", Fields: []seed.FieldDefinition{linkArray("1related")}}}, "1related"},
		{"invalid field", []seed.ContentType{{ID: "article", Fields: []seed.FieldDefinition{{ID: "1title", Type: "Symbol"}}}}, "1title"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildGraphQLSchema(tc.models)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("buildGraphQLSchema error = %v, want a conflict mentioning %q", err, tc.want)
			}
		})
	}
}

func linkArray(id string, contentTypes ...string) seed.FieldDefinition {
	field := seed.FieldDefinition{ID: id, Type: "Array", Items: &seed.FieldType{Type: "Link", LinkType: "Entry"}}
	if len(contentTypes) != 0 {
		validation, _ := json.Marshal(map[string][]string{"linkContentType": contentTypes})
		field.Items.Validations = []json.RawMessage{validation}
	}
	return field
}

func TestGraphQLArrayFields(t *testing.T) {
	schema, err := buildGraphQLSchema([]seed.ContentType{
		{ID: "author"},
		{ID: "article", Fields: []seed.FieldDefinition{
			linkArray("any"),
			linkArray("one", "author"),
			linkArray("several", "author", "article", "author"),
			linkArray("partly-unknown", "author", "missing"),
			linkArray("unknown", "missing"),
			{ID: "untyped", Type: "Array"},
			{ID: "external", Type: "Array", Items: &seed.FieldType{Type: "ResourceLink"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]string)
	for _, field := range schema.document.Types["Article"].Fields {
		got[field.Name] = field.Type.String()
	}
	want := map[string]string{
		"sys":                     "Sys!",
		"anyCollection":           "EntryCollection",
		"oneCollection":           "AuthorCollection",
		"severalCollection":       "ArticleSeveralCollection",
		"partlyUnknownCollection": "ArticlePartlyUnknownCollection",
		"unknownCollection":       "EntryCollection",
	}
	if !maps.Equal(got, want) {
		t.Errorf("array fields = %v, want %v", got, want)
	}
	if types := schema.document.Types["ArticleSeveralItem"].Types; !slices.Equal(types, []string{"Author", "Article"}) {
		t.Errorf("union members = %v", types)
	}
}

func TestGraphQLSymbolsUseFieldLimit(t *testing.T) {
	node := graphNode{
		data: store.Snapshot{Fields: seed.Fields{
			"tags": {"en-US": json.RawMessage(`["a", 1, "b"]`)},
		}},
		locale: localeSelection{code: "en-US", chain: []string{"en-US"}},
	}
	symbols, err := graphSymbolsField("tags")(graphField{read: &graphRead{}, source: node})
	if err != nil {
		t.Fatal(err)
	}
	list := ast.ListType(ast.NamedType("String", nil), nil)
	path := ast.Path{ast.PathName("tags")}

	execution := graphExecution{remaining: 3}
	got := execution.complete(graphql.CollectedField{}, list, symbols, path)
	if !reflect.DeepEqual(got, []any{"a", nil, "b"}) || len(execution.errors) != 0 {
		t.Errorf("complete = %v with errors %v", got, execution.errors)
	}
	execution = graphExecution{remaining: 2}
	if got := execution.complete(graphql.CollectedField{}, list, symbols, path); got != nil {
		t.Errorf("complete returned %v past the field limit", got)
	}
	if len(execution.errors) != 1 || execution.errors[0].Path.String() != "tags[2]" {
		t.Errorf("errors = %v", execution.errors)
	}
}

func TestGraphQLFullIntrospection(t *testing.T) {
	schema, err := buildGraphQLSchema([]seed.ContentType{{ID: "article"}})
	if err != nil {
		t.Fatal(err)
	}
	request := graphRequest{Query: introspection.NewQuery(introspection.QueryOptions{OneOf: true})}
	operation, errs := request.prepare(schema.document)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	execution := graphExecution{schema: schema, operation: operation, remaining: maxGraphQLCost}
	result := execution.object("Query", nil, operation.Operation.SelectionSet, nil)
	if len(execution.errors) > 0 || result["__schema"] == nil {
		t.Fatalf("introspection failed: %v", execution.errors)
	}
}
