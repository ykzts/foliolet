package management

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestFieldValuesMatchTheirDeclaredType(t *testing.T) {
	link := func(kind, linkType, id string) string {
		return fmt.Sprintf(`{"sys":{"type":%q,"linkType":%q,"id":%q}}`, kind, linkType, id)
	}
	const resource = `{"sys":{"type":"ResourceLink","linkType":"Contentful:Entry","urn":"crn:contentful:::content:spaces/a/entries/b"}}`
	text := func(length int) string { return `"` + strings.Repeat("é", length) + `"` }
	field := func(kind string) seed.FieldDefinition { return seed.FieldDefinition{Type: kind} }
	linked := func(kind, linkType string) seed.FieldDefinition {
		return seed.FieldDefinition{Type: kind, LinkType: linkType}
	}
	list := func(kind, linkType string) seed.FieldDefinition {
		return seed.FieldDefinition{Type: "Array", Items: &seed.FieldType{Type: kind, LinkType: linkType}}
	}

	for _, tc := range []struct {
		field seed.FieldDefinition
		value string
		// want lists the name and the path below the locale of each error.
		want string
	}{
		{field("Symbol"), `""`, ""},
		{field("Symbol"), `null`, ""},
		{field("Symbol"), text(256), ""},
		{field("Symbol"), text(257), "size[]"},
		{field("Symbol"), `1`, "type[]"},
		{field("Text"), text(50000), ""},
		{field("Text"), text(50001), "size[]"},
		{field("Text"), `{}`, "type[]"},
		{field("Integer"), `-9007199254740992`, ""},
		{field("Integer"), `1.0`, ""},
		{field("Integer"), `9007199254740993`, "range[]"},
		{field("Integer"), `9007199254740992.0`, ""},
		{field("Integer"), `9007199254740993.0`, "range[]"},
		{field("Integer"), `9007199254740993E0`, "range[]"},
		{field("Integer"), `90071992547409920e-1`, ""},
		{field("Integer"), `1e999`, "range[]"},
		{field("Integer"), `1e99999999999999999999`, "range[]"},
		{field("Integer"), `0e99999999999999999999`, ""},
		{field("Integer"), `-0.0`, ""},
		{field("Integer"), `1.50e+1`, ""},
		{field("Integer"), `1.00000000000000000001`, "type[]"},
		{field("Integer"), `1.5`, "type[]"},
		{field("Integer"), `"1"`, "type[]"},
		{field("Number"), `1.5`, ""},
		{field("Number"), `0.001`, ""},
		{field("Number"), `1e-99999999999999999999`, ""},
		{field("Number"), `9007199254740992.1`, "range[]"},
		{field("Number"), `-1e17`, "range[]"},
		{field("Number"), `true`, "type[]"},
		{field("Boolean"), `false`, ""},
		{field("Boolean"), `"yes"`, "type[]"},
		{field("Date"), `"2024-01-01"`, ""},
		{field("Date"), `"2024-01-01T10:00+09:00"`, ""},
		{field("Date"), `"2024-02-30"`, "type[]"},
		{field("Date"), `20240101`, "type[]"},
		{field("Object"), `{"a":1}`, ""},
		{field("Object"), `[1]`, ""},
		{field("Object"), `"{}"`, "type[]"},
		{field("Location"), `{"lat":-90,"lon":180}`, ""},
		{field("Location"), `{"lat":90.5,"lon":"1"}`, "range[lat] type[lon]"},
		{field("Location"), `{"lat":9.0e1,"lon":180.00000000000000001}`, "range[lon]"},
		{field("Location"), `{"lon":1}`, "required[lat]"},
		{field("Location"), `[1,2]`, "type[]"},
		{field("RichText"), `{"nodeType":"document","data":{},"content":[]}`, ""},
		{field("RichText"), `{"nodeType":"paragraph","data":[]}`, "in[nodeType] type[data] required[content]"},
		{field("RichText"), `"text"`, "type[]"},
		{linked("Link", "Entry"), link("Link", "Entry", "missing"), ""},
		{linked("Link", "Entry"), link("Link", "Asset", "a"), "in[sys linkType]"},
		{linked("Link", "Entry"), link("Entry", "Entry", "a"), "type[]"},
		{linked("Link", "Entry"), link("Link", "Entry", "a/b"), "regexp[sys id]"},
		{linked("Link", "Entry"), `{"sys":{"type":"Link","id":1}}`, "required[sys linkType] type[sys id]"},
		{linked("Link", "Entry"), `{"SYS":{"type":"Link","linkType":"Entry","id":"a"}}`, "type[]"},
		{linked("Link", "Entry"), `"a"`, "type[]"},
		{field("Link"), link("Link", "Asset", "a"), ""},
		{field("Link"), link("Link", "Tag", "a"), "in[sys linkType]"},
		{linked("ResourceLink", "Contentful:Entry"), resource, ""},
		{field("ResourceLink"), resource, ""},
		{linked("ResourceLink", "Contentful:Entry"), link("ResourceLink", "Contentful:Entry", "a"), "required[sys urn]"},
		{list("Symbol", ""), `[]`, ""},
		{list("Symbol", ""), `["a",1,null]`, "type[1] type[2]"},
		{list("Symbol", ""), `"a"`, "type[]"},
		{list("Link", "Asset"), `[` + link("Link", "Asset", "a") + `,` + link("Link", "Entry", "b") + `]`, "in[1 sys linkType]"},
		{field("Array"), `["a",1]`, ""},
		{field("Array"), `{}`, "type[]"},
		{field(""), `1`, ""},
		{field("Custom"), `1`, ""},
	} {
		tc.field.ID = "value"
		name := tc.field.Type + " " + tc.value[:min(len(tc.value), 40)]
		t.Run(name, func(t *testing.T) {
			fields := seed.Fields{"value": {"en-US": json.RawMessage(tc.value)}}
			var got []string
			for _, problem := range checkFieldValues(fields, seed.ContentType{Fields: []seed.FieldDefinition{tc.field}}) {
				if prefix := fmt.Sprint(problem.Path[:3]); prefix != "[fields value en-US]" {
					t.Errorf("unexpected path %v", problem.Path)
				}
				got = append(got, problem.Name+fmt.Sprint(problem.Path[3:]))
			}
			if strings.Join(got, " ") != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestContentTypeWithoutFieldsAcceptsEveryField(t *testing.T) {
	fields := seed.Fields{"anything": {"en-US": json.RawMessage(`1`)}}
	if err := validateEntryDraft(fields, seed.ContentType{ID: "minimal"}); err != nil {
		t.Fatal(err)
	}
}
