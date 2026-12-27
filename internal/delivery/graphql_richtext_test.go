package delivery

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/ykzts/foliolet/internal/store"
)

func TestRichTextTargets(t *testing.T) {
	var document map[string]any
	if err := json.Unmarshal([]byte(`{
		"nodeType": "document", "data": {}, "content": [
			null, "text", {}, {"nodeType": "embedded-entry-block"},
			{"nodeType": "embedded-entry-block", "data": {"target": {"sys": {"type": "Link", "linkType": "Entry"}}}},
			{"nodeType": "embedded-entry-block", "data": {"target": {"sys": {"type": "Link", "linkType": "Asset", "id": "asset"}}}},
			{"nodeType": "embedded-resource-block", "data": {"target": {"sys": {"type": "ResourceLink", "linkType": "Contentful:Entry", "urn": "urn"}}}},
			{"nodeType": "table", "data": {}, "content": [
				{"nodeType": "embedded-entry-block", "data": {"target": {"sys": {"type": "Link", "linkType": "Entry", "id": "b"}}}}
			]},
			{"nodeType": "embedded-entry-block", "data": {"target": {"sys": {"type": "Link", "linkType": "Entry", "id": "a"}}}},
			{"nodeType": "entry-hyperlink", "data": {"target": {"sys": {"type": "Link", "linkType": "Entry", "id": "c"}}}, "content": "text"},
			{"nodeType": "embedded-entry-block", "data": {"target": {"sys": {"type": "Link", "linkType": "Entry", "id": "b"}}}}
		]
	}`), &document); err != nil {
		t.Fatal(err)
	}
	for nodeType, want := range map[string][]string{
		"embedded-entry-block": {"b", "a"},
		"entry-hyperlink":      {"c"},
	} {
		if got := richTextTargets(document, nodeType, store.Entry); !slices.Equal(got, want) {
			t.Errorf("richTextTargets(%q) = %v, want %v", nodeType, got, want)
		}
	}
}

func TestGraphQLDeferredItemsUseFieldLimit(t *testing.T) {
	resolved := 0
	items := slices.Repeat([]graphDeferred{func() (any, error) {
		resolved++
		return nil, nil
	}}, 3)
	execution := graphExecution{remaining: 2}
	list := ast.NonNullListType(ast.NamedType("Asset", nil), nil)
	if value := execution.complete(graphql.CollectedField{}, list, items, ast.Path{ast.PathName("block")}); value != nil {
		t.Errorf("complete returned %v past the field limit", value)
	}
	if resolved != 2 || len(execution.errors) != 1 || execution.errors[0].Path.String() != "block[2]" {
		t.Errorf("resolved %d items with errors %v", resolved, execution.errors)
	}
}
