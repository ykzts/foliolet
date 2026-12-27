package seed

import (
	"slices"
	"strings"
	"testing"
)

func validationManifest(field string) string {
	return strings.Replace(manifestJSON, `{"id":"article"}`, `{"id":"article","fields":[`+field+`]}`, 1)
}

func TestLoadReportsUnsupportedValidations(t *testing.T) {
	const prefix = `seed.json: contentTypes[0] "article": field "value"`
	for _, tc := range []struct {
		name, field string
		want        []string
	}{
		{"supported", `"type":"Symbol","validations":[{"size":{"min":1,"max":null},"message":"Too short"},{"in":["a"]},{"message":null}]`, nil},
		{"supported items", `"type":"Array","validations":[{"size":{"max":3}}],"items":{"type":"Integer","validations":[{"range":{"min":-1.5}}]}`, nil},
		{"stored entries", `"type":"Number","validations":[{"unique":true},{"unique":false}]`, nil},
		{"entry links", `"type":"Array","items":{"type":"Link","linkType":"Entry","validations":[{"linkContentType":["a","b"]},{"linkContentType":[]}]}`, nil},
		{"any links", `"type":"Link","validations":[{"linkContentType":["a"]}]`, nil},
		{"expressions", `"type":"Symbol","validations":[{"regexp":{"pattern":"^a"}},{"regexp":{"pattern":"b$","flags":null}},{"regexp":{"pattern":"c","flags":"gimsu"}}]`, nil},
		{"unsupported", `"type":"Symbol","validations":[{"prohibitRegexp":{"pattern":"^a"}},{"size":{"max":3}},{"regexp":{"pattern":"^(?=a)","flags":"i"}},{"regexp":{"pattern":"a","flags":"y"}}]`, []string{
			prefix + `: validation "prohibitRegexp" is not supported for type "Symbol"; publishing does not enforce it`,
			prefix + ": validation \"regexp\" has an unsupported expression: /^(?=a)/i: lookahead `(?=` is not supported; publishing does not enforce it",
			prefix + `: validation "regexp" has an unsupported expression: /a/y: flag 'y' is not supported; publishing does not enforce it`,
		}},
		{"unique text", `"type":"Text","validations":[{"unique":true}]`, []string{prefix + `: validation "unique" is not supported for type "Text"`}},
		{"unique items", `"type":"Array","items":{"type":"Symbol","validations":[{"unique":true}]}`, []string{prefix + ` items: validation "unique" is not supported for type "Symbol"`}},
		{"asset links", `"type":"Link","linkType":"Asset","validations":[{"linkContentType":["a"]}]`, []string{prefix + `: validation "linkContentType" is not supported for links to assets`}},
		{"other type", `"type":"Integer","validations":[{"size":{"max":3}}]`, []string{prefix + `: validation "size" is not supported for type "Integer"`}},
		{"no type", `"validations":[{"in":["a"]}]`, []string{prefix + `: validation "in" is not supported for type ""`}},
		{"items", `"type":"Array","validations":[{"in":["a"]}],"items":{"type":"ResourceLink","validations":[{"linkContentType":["a"]}]}`, []string{
			prefix + `: validation "in" is not supported for type "Array"`, prefix + ` items: validation "linkContentType" is not supported for type "ResourceLink"`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "seed.json", validationManifest(`{"id":"value",`+tc.field+`}`))
			_, warnings, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(warnings, tc.want, strings.Contains) {
				t.Errorf("got warnings %q, want %q", warnings, tc.want)
			}
		})
	}
}

func TestLoadRejectsMalformedValidations(t *testing.T) {
	for _, tc := range []struct{ validations, diagnostic string }{
		{`{"size":{"max":3}}`, "cannot unmarshal"},
		{`[null]`, "validations[0]: expected an object"},
		{`[{"size":{"max":3}},{"size":3}]`, "validations[1].size: expected an object with min or max"},
		{`[{"size":null}]`, "validations[0].size: expected an object with min or max"},
		{`[{"size":{"max":"3"}}]`, "validations[0].size: max: expected a number"},
		{`[{"size":{"maximum":3}}]`, `validations[0].size: unknown property "maximum"`},
		{`[{"in":"a"}]`, "validations[0].in: expected a list of values"},
		{`[{"in":null}]`, "validations[0].in: expected a list of values"},
		{`[{"regexp":"^a"}]`, "validations[0].regexp: expected an object with a pattern"},
		{`[{"regexp":{"flags":"i"}}]`, "validations[0].regexp: expected an object with a pattern"},
		{`[{"regexp":{"pattern":"a","flags":1}}]`, "validations[0].regexp: expected an object with a pattern"},
	} {
		t.Run(tc.validations, func(t *testing.T) {
			for source, field := range map[string]string{
				`field "value"`:       `{"id":"value","type":"Text","validations":` + tc.validations + `}`,
				`field "value" items`: `{"id":"value","type":"Array","items":{"type":"Symbol","validations":` + tc.validations + `}}`,
			} {
				dir := t.TempDir()
				writeFile(t, dir, "seed.json", validationManifest(field))
				_, _, err := Load(dir)
				if err == nil || !strings.Contains(err.Error(), tc.diagnostic) ||
					(tc.diagnostic != "cannot unmarshal" && !strings.Contains(err.Error(), source+": ")) {
					t.Errorf("Load() with %s = %v, want diagnostic %q", source, err, tc.diagnostic)
				}
			}
		})
	}
}

func TestLoadRejectsMalformedEntryRules(t *testing.T) {
	for _, tc := range []struct{ field, diagnostic string }{
		{`"type":"Symbol","validations":[{"unique":"true"}]`, "validations[0].unique: expected true or false"},
		{`"type":"Integer","validations":[{"unique":null}]`, "validations[0].unique: expected true or false"},
		{`"type":"Link","validations":[{"linkContentType":"a"}]`, "validations[0].linkContentType: expected a list of content type IDs"},
		{`"type":"Link","validations":[{"linkContentType":["a",null]}]`, "validations[0].linkContentType: expected a list of content type IDs"},
		{`"type":"Link","validations":[{"linkContentType":null}]`, "validations[0].linkContentType: expected a list of content type IDs"},
	} {
		dir := t.TempDir()
		writeFile(t, dir, "seed.json", validationManifest(`{"id":"value",`+tc.field+`}`))
		if _, _, err := Load(dir); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("Load() with %s = %v, want diagnostic %q", tc.field, err, tc.diagnostic)
		}
	}
}
