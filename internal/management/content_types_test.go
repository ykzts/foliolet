package management

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func TestContentTypeDefinitionChecks(t *testing.T) {
	const title = `{"id": "title", "name": "Title", "type": "Symbol"}`
	// Without names, a type, or an existing display field, as seeds allow.
	minimal := seed.ContentType{ID: "minimal", DisplayField: "gone", Fields: []seed.FieldDefinition{
		{ID: "raw"}, {ID: "place", Type: "Custom"}, {ID: "tags", Type: "Array"},
	}}
	activated := seed.ContentType{ID: "active", Name: "Active", DisplayField: "title", Fields: []seed.FieldDefinition{
		{ID: "title", Name: "Title", Type: "Symbol"},
		{ID: "old", Name: "Old", Type: "Symbol", Omitted: true},
		{ID: "links", Name: "Links", Type: "Array", Items: &seed.FieldType{Type: "Link", LinkType: "Entry"}},
	}}
	const links = `{"id": "links", "name": "Links", "type": "Array", "items": {"type": "Link", "linkType": "Entry"}}`

	for _, tc := range []struct {
		name    string
		current *seed.ContentType
		input   string
		want    []string // name of the error and its path
	}{
		{"minimal new content type", nil, `{"name": "New", "fields": []}`, nil},
		{"missing name and fields", nil, `{}`, []string{`required ["name"]`, `required ["fields"]`}},
		{"supported types", nil, `{"name": "New", "displayField": "title", "fields": [` + title + `,
			{"id": "entry", "name": "Entry", "type": "Link", "linkType": "Entry"},
			{"id": "other", "name": "Other", "type": "ResourceLink", "allowedResources": [{"type": "Contentful:Entry"}]},
			{"id": "tags", "name": "Tags", "type": "Array", "items": {"type": "Symbol", "validations": [{"in": ["go"]}]}, "defaultValue": {"en-US": ["go"]}}
		]}`, nil},
		{"field without properties", nil, `{"name": "New", "fields": [{}]}`,
			[]string{`regexp ["fields",0,"id"]`, `required ["fields",0,"name"]`, `required ["fields",0,"type"]`}},
		{"duplicate field", nil, `{"name": "New", "fields": [` + title + `,` + title + `]}`, []string{`uniqueFieldIds ["fields",1,"id"]`}},
		{"unknown types", nil, `{"name": "New", "fields": [
			{"id": "a", "name": "A", "type": "String"},
			{"id": "b", "name": "B", "type": "Link", "linkType": "Tag"},
			{"id": "c", "name": "C", "type": "Array", "items": {"type": "Text"}}
		]}`, []string{`in ["fields",0,"type"]`, `in ["fields",1,"linkType"]`, `in ["fields",2,"items","type"]`}},
		{"incomplete types", nil, `{"name": "New", "fields": [
			{"id": "a", "name": "A", "type": "Link"},
			{"id": "b", "name": "B", "type": "Array"},
			{"id": "c", "name": "C", "type": "Array", "items": {"type": "Link"}}
		]}`, []string{`required ["fields",0,"linkType"]`, `required ["fields",1,"items"]`, `required ["fields",2,"items","linkType"]`}},
		{"unexpected properties", nil, `{"name": "New", "fields": [
			{"id": "a", "name": "A", "type": "Symbol", "linkType": "Entry"},
			{"id": "b", "name": "B", "type": "Symbol", "items": {"type": "Symbol"}}
		]}`, []string{`unexpected ["fields",0,"linkType"]`, `unexpected ["fields",1,"items"]`}},
		{"malformed validations", nil, `{"name": "New", "fields": [
			{"id": "a", "name": "A", "type": "Symbol", "validations": [{"size": 3}]},
			{"id": "b", "name": "B", "type": "Array", "items": {"type": "Symbol", "validations": [{"in": "go"}]}},
			{"id": "c", "name": "C", "type": "Date", "validations": [{"dateRange": {"min": "2024-01-01"}}]}
		]}`, []string{`validations ["fields",0,"validations"]`, `validations ["fields",1,"items","validations"]`}},
		{"unknown display field", nil, `{"name": "New", "displayField": "missing", "fields": []}`, []string{`unknown ["displayField"]`}},

		{"unchanged seed", &minimal, `{"displayField": "gone", "fields": [{"id": "raw"}, {"id": "place", "type": "Custom"}, {"id": "tags", "type": "Array"}]}`, nil},
		{"completed seed", &minimal, `{"name": "Complete", "fields": [
			{"id": "raw", "name": "Raw", "type": "Text"}, {"id": "place", "type": "Custom"},
			{"id": "tags", "type": "Array", "items": {"type": "Symbol"}}
		]}`, nil},
		{"incomplete addition to a seed", &minimal, `{"displayField": "other", "fields": [
			{"id": "raw", "type": "Unknown"}, {"id": "place", "type": "Custom"}, {"id": "tags", "type": "Array"}, {"id": "new"}
		]}`, []string{`in ["fields",0,"type"]`, `required ["fields",3,"name"]`, `required ["fields",3,"type"]`, `unknown ["displayField"]`}},

		{"removed names", &activated, `{"fields": [{"id": "title", "type": "Symbol"}, ` + links + `]}`,
			[]string{`required ["name"]`, `required ["fields",0,"name"]`}},
		{"deleted after omission", &activated, `{"name": "Active", "fields": [` + title + `,
			{"id": "old", "name": "Old", "type": "Symbol", "omitted": true, "deleted": true}, ` + links + `]}`, nil},
		{"deleted without omission", &activated, `{"name": "Active", "fields": [` + title + `,
			{"id": "links", "name": "Links", "type": "Array", "omitted": true, "deleted": true}]}`, []string{`omittedBeforeDeleted ["fields",1]`}},
		{"left out without omission", &activated, `{"name": "Active", "fields": [` + title + `]}`, []string{`omittedBeforeDeleted ["fields"]`}},
		{"unknown deleted field", &activated, `{"name": "Active", "fields": [` + title + `, ` + links + `, {"id": "x", "deleted": true}]}`, nil},
		{"deleted display field", &activated, `{"name": "Active", "displayField": "title", "fields": [
			{"id": "title", "deleted": true}, ` + links + `]}`, []string{`omittedBeforeDeleted ["fields",0]`, `unknown ["displayField"]`}},
		{"changed types", &activated, `{"name": "Active", "fields": [
			{"id": "title", "name": "Title", "type": "Text"},
			{"id": "links", "name": "Links", "type": "Array", "items": {"type": "Link", "linkType": "Asset"}}
		]}`, []string{`fieldTypeChange ["fields",0,"type"]`, `fieldTypeChange ["fields",1,"type"]`}},

		{"renamed field", nil, `{"name": "New", "displayField": "title", "fields": [
			{"id": "title", "newId": "headline", "name": "Title", "type": "Symbol"}]}`, nil},
		{"display field with the new ID", nil, `{"name": "New", "displayField": "headline", "fields": [
			{"id": "title", "newId": "headline", "name": "Title", "type": "Symbol"}]}`, nil},
		{"renamed activated fields", &activated, `{"name": "Active", "displayField": "title", "fields": [
			{"id": "title", "newId": "headline", "name": "Title", "type": "Symbol"},
			{"id": "old", "newId": "older", "name": "Old", "type": "Symbol", "omitted": true}, ` + links + `]}`, nil},
		{"invalid new IDs", nil, `{"name": "New", "fields": [
			{"id": "a", "newId": "", "name": "A", "type": "Symbol"},
			{"id": "b", "newId": "1b", "name": "B", "type": "Symbol"},
			{"id": "c", "newId": "c-d", "name": "C", "type": "Symbol"},
			{"id": "d", "newId": "` + strings.Repeat("d", 65) + `", "name": "D", "type": "Symbol"}
		]}`, []string{`regexp ["fields",0,"newId"]`, `regexp ["fields",1,"newId"]`, `regexp ["fields",2,"newId"]`, `regexp ["fields",3,"newId"]`}},
		{"used new IDs", nil, `{"name": "New", "fields": [
			{"id": "a", "newId": "a", "name": "A", "type": "Symbol"},
			{"id": "b", "newId": "c", "name": "B", "type": "Symbol"},
			{"id": "c", "newId": "x", "name": "C", "type": "Symbol"},
			{"id": "d", "newId": "x", "name": "D", "type": "Symbol"}
		]}`, []string{`uniqueFieldIds ["fields",0,"newId"]`, `uniqueFieldIds ["fields",1,"newId"]`, `uniqueFieldIds ["fields",3,"newId"]`}},
		{"new ID of a deleted field", &activated, `{"name": "Active", "fields": [
			{"id": "title", "newId": "old", "name": "Title", "type": "Symbol"}, ` + links + `]}`, []string{`uniqueFieldIds ["fields",0,"newId"]`}},
		{"renamed field with another type", &activated, `{"name": "Active", "fields": [
			{"id": "title", "newId": "headline", "name": "Title", "type": "Text"}, ` + links + `]}`, []string{`fieldTypeChange ["fields",0,"type"]`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, err := decodeContentType(strings.NewReader(tc.input))
			if err != nil {
				t.Fatal(err)
			}
			var current store.ContentType
			if tc.current != nil {
				current = store.ContentType{Draft: *tc.current, Activated: tc.current}
			}
			got := problemPaths(t, input.check(current, tc.current != nil))
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// A draft that already renames the activated field title to headline.
func TestChangesAfterRenamingField(t *testing.T) {
	field := func(id string) seed.FieldDefinition {
		return seed.FieldDefinition{ID: id, Name: "Title", Type: "Symbol"}
	}
	current := store.ContentType{
		Draft:         seed.ContentType{ID: "active", Name: "Active", DisplayField: "headline", Fields: []seed.FieldDefinition{field("headline")}},
		Activated:     &seed.ContentType{ID: "active", Name: "Active", DisplayField: "title", Fields: []seed.FieldDefinition{field("title")}},
		RenamedFields: map[string]string{"title": "headline"},
	}
	for _, tc := range []struct {
		name, fields string
		want         []string
		renamed      map[string]string
	}{
		{"unchanged", `{"id": "headline", "name": "Title", "type": "Symbol"}`, nil, map[string]string{"title": "headline"}},
		{"renamed again", `{"id": "headline", "newId": "heading", "name": "Title", "type": "Symbol"}`, nil, map[string]string{"title": "heading"}},
		{"restored", `{"id": "headline", "newId": "title", "name": "Title", "type": "Symbol"}`, nil, nil},
		{"another type", `{"id": "headline", "name": "Title", "type": "Text"}`, []string{`fieldTypeChange ["fields",0,"type"]`}, nil},
		{"deleted", `{"id": "headline", "deleted": true}`, []string{`omittedBeforeDeleted ["fields",0]`}, nil},
		{"left out", ``, []string{`omittedBeforeDeleted ["fields"]`}, nil},
		{"previous ID for a new field", `{"id": "headline", "name": "Title", "type": "Symbol"}, {"id": "title", "name": "New", "type": "Text"}`,
			[]string{`uniqueFieldIds ["fields",1,"id"]`}, nil},
		{"previous ID for another field", `{"id": "headline", "name": "Title", "type": "Symbol"}, {"id": "body", "newId": "title", "name": "Body", "type": "Text"}`,
			[]string{`uniqueFieldIds ["fields",1,"newId"]`}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, err := decodeContentType(strings.NewReader(`{"name": "Active", "fields": [` + tc.fields + `]}`))
			if err != nil {
				t.Fatal(err)
			}
			if got := problemPaths(t, input.check(current, true)); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if len(tc.want) > 0 {
				return
			}
			if got := input.renamedFields(current); !maps.Equal(got, tc.renamed) {
				t.Errorf("got renamed fields %v, want %v", got, tc.renamed)
			}
		})
	}
}

// problemPaths formats the name of each problem with its path.
func problemPaths(t *testing.T, problems []validationError) (formatted []string) {
	t.Helper()
	for _, problem := range problems {
		path, err := json.Marshal(problem.Path)
		if err != nil {
			t.Fatal(err)
		}
		formatted = append(formatted, problem.Name+" "+string(path))
	}
	return formatted
}

func TestContentTypePayload(t *testing.T) {
	for _, payload := range []string{
		``, `[]`, `{"name": 1}`, `{"unknown": true}`, `{"fields": {}}`, `{"fields": [{"id": "a", "unknown": true}]}`,
		`{"fields": [{"id": "a", "defaultValue": "x"}]}`, `{"fields": [{"id": "a", "newId": 1}]}`, `{} {}`,
	} {
		if _, err := decodeContentType(strings.NewReader(payload)); err == nil {
			t.Errorf("accepted the payload %q", payload)
		}
	}
	input, err := decodeContentType(strings.NewReader(`{"sys": {"id": "x"}, "description": null, "displayField": "old", "fields": [
		{"id": "kept", "newId": null}, {"id": "old", "newId": "new"}, {"id": "gone", "deleted": true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if definition := input.definition("note"); definition.ID != "note" || definition.DisplayField != "new" ||
		len(definition.Fields) != 2 || definition.Fields[0].ID != "kept" || definition.Fields[1].ID != "new" {
		t.Errorf("unexpected definition %+v", definition)
	}
}
