package delivery

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/introspection"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/ykzts/foliolet/internal/seed"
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

// Null links and symbols resolve no fields of their own, so the limit has to
// count them separately.
func TestGraphQLArrayLimit(t *testing.T) {
	for _, tc := range []struct {
		name       string
		item       string
		value      any
		selections ast.SelectionSet
	}{
		{"symbols", "String", []any{"a", nil}, nil},
		{"links", "Entry", []any{graphLink{}, graphLink{}}, ast.SelectionSet{&ast.Field{Name: "sys"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var execution graphExecution
			list := &ast.Type{Elem: &ast.Type{NamedType: tc.item}}
			if value := execution.complete(list, tc.value, graphql.CollectedField{Selections: tc.selections}, nil); value != nil {
				t.Errorf("complete = %v, want nil", value)
			}
			if len(execution.errors) != 1 || execution.remaining >= 0 {
				t.Errorf("errors = %v, remaining = %d", execution.errors, execution.remaining)
			}
		})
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
