package delivery

import (
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql/introspection"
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
		{"rich text type", []seed.ContentType{{ID: "article", Fields: []seed.FieldDefinition{{ID: "body", Type: "RichText"}}}, {ID: "article-body"}}, "ArticleBody"},
		{"built-in field", []seed.ContentType{{ID: "article", Fields: []seed.FieldDefinition{{ID: "sys", Type: "Symbol"}}}}, "sys"},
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
