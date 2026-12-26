package delivery

import (
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestGraphQLSchemaNames(t *testing.T) {
	schema, err := buildGraphQLSchema([]seed.ContentType{{
		ID: "press-release", Fields: []seed.FieldDefinition{{ID: "entry-title", Type: "Symbol"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if schema.QueryType().Fields["pressRelease"] == nil || schema.QueryType().Fields["pressReleaseCollection"] == nil {
		t.Fatalf("unexpected GraphQL query fields: %v", schema.QueryType().Fields)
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
