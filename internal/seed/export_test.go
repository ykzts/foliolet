package seed

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadExportMatchesNativeSeed(t *testing.T) {
	root := filepath.Join("..", "..", "testdata")
	const linkRule = `contentTypes[0] "article": field "related" items: validation "linkContentType" is not supported for type "Link"`
	for _, tc := range []struct {
		name     string
		warnings []string
	}{
		{"management", []string{linkRule, `entries[1] "edited": version 7 has changes after published version 4`}},
		{"delivery", []string{linkRule}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			native, nativeWarnings, err := Load(filepath.Join(root, "seeds", "exported-"+tc.name))
			if err != nil {
				t.Fatal(err)
			}
			imported, warnings, err := LoadExport(filepath.Join(root, "exports", tc.name+".json"), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := encodeSeed(t, imported), encodeSeed(t, native); got != want {
				t.Errorf("imported fixture differs from the native fixture:\n got %s\nwant %s", got, want)
			}
			if len(nativeWarnings) != 1 || !strings.Contains(nativeWarnings[0], linkRule) {
				t.Errorf("unexpected warnings for the native fixture: %q", nativeWarnings)
			}
			if len(warnings) != len(tc.warnings) {
				t.Fatalf("unexpected warnings: %q", warnings)
			}
			for i, want := range tc.warnings {
				if !strings.Contains(warnings[i], want) {
					t.Errorf("warning %q does not contain %q", warnings[i], want)
				}
			}
		})
	}
}

const exportJSON = `{
	"locales": [
		{"code": "en-US", "default": true, "fallbackCode": null, "sys": {"space": {"sys": {"id": "fixtures"}}}},
		{"code": "de", "fallbackCode": "en-US"}
	],
	"contentTypes": [{"sys": {"id": "article"}, "displayField": null, "fields": [{"id": "title", "type": "Symbol"}]}],
	"entries": [ENTRY]
}`

func TestLoadExportReadsGraphQLLinkTargets(t *testing.T) {
	const field = `{"id": "author", "type": "Link", "linkType": "Entry"}`
	const withValidation = `{"id": "author", "type": "Link", "linkType": "Entry",
		"validations": [{"linkContentType": ["author"]}]}`
	content := strings.Replace(exportJSON, `{"id": "title", "type": "Symbol"}`, field, 1)
	content = strings.Replace(content, "ENTRY", "", 1)
	original, _, err := loadExport(t, content)
	if err != nil {
		t.Fatal(err)
	}
	imported, _, err := loadExport(t, strings.Replace(content, field, withValidation, 1))
	if err != nil {
		t.Fatal(err)
	}
	if got := imported.ContentTypes[0].Fields[0].LinkTarget; got != "author" {
		t.Fatalf("LinkTarget = %q, want author", got)
	}
	if encodeSeed(t, imported) != encodeSeed(t, original) {
		t.Fatal("GraphQL link metadata changed the encoded seed used by existing database files")
	}
}

func TestLoadExportPublicationStates(t *testing.T) {
	const both = `{"title": {"en-US": "Title", "de": "Titel"}}`
	const english = `{"title": {"en-US": "Title"}}`
	for _, tc := range []struct {
		name, sys, fields string
		published         bool
		version, revision int
		warning           string
	}{
		{"published", `"version": 6, "publishedVersion": 5, "publishedCounter": 2`, both, true, 6, 2, ""},
		{"newer draft", `"version": 7, "publishedVersion": 5, "publishedCounter": 2`, both, false, 7, 0, "version 7 has changes after published version 5"},
		{"never published", `"version": 4, "publishedCounter": 0`, both, false, 4, 0, ""},
		{"unpublished", `"version": 8, "publishedCounter": 2, "firstPublishedAt": "2024-01-01T00:00:00Z"`, both, false, 8, 0, ""},
		{"no metadata", ``, both, false, 1, 0, ""},
		{"missing version", `"publishedVersion": 5`, both, false, 1, 0, "sys.version is missing"},
		{"delivery", `"publishedVersion": 5, "revision": 3`, both, true, 6, 3, ""},
		{"all locales published", `"version": 6, "publishedVersion": 5, "fieldStatus": {"*": {"en-US": "published", "de": "published"}}`, both, true, 6, 1, ""},
		{"empty draft locale", `"version": 6, "publishedVersion": 5, "fieldStatus": {"*": {"en-US": "published", "de": "draft"}}`, english, true, 6, 1, ""},
		{"draft locale", `"version": 6, "publishedVersion": 5, "fieldStatus": {"*": {"en-US": "published", "de": "draft"}}`, both, false, 6, 0, `locale "de" has unpublished changes`},
		{"cleared changed locale", `"version": 6, "publishedVersion": 5, "fieldStatus": {"*": {"en-US": "published", "de": "changed"}}`, english, false, 6, 0, `locale "de" has unpublished changes`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sys := `"id": "a", "contentType": {"sys": {"id": "article"}}`
			if tc.sys != "" {
				sys += ", " + tc.sys
			}
			result, warnings, err := loadExport(t, strings.Replace(exportJSON, "ENTRY", `{"sys": {`+sys+`}, "fields": `+tc.fields+`}`, 1))
			if err != nil {
				t.Fatal(err)
			}
			entry := result.Entries[0]
			if (entry.Published != nil) != tc.published || entry.Version != tc.version || entry.History.Revision != tc.revision {
				t.Errorf("unexpected entry: %+v", entry)
			}
			if tc.warning == "" && len(warnings) != 0 ||
				tc.warning != "" && (len(warnings) != 1 || !strings.Contains(warnings[0], `entries[0] "a": `+tc.warning)) {
				t.Errorf("unexpected warnings %q, want %q", warnings, tc.warning)
			}
			if result.Space != "fixtures" || result.Environment != "master" {
				t.Errorf("unexpected scope %q/%q", result.Space, result.Environment)
			}
		})
	}
}

func TestLoadExportWarnsAboutUnsupportedState(t *testing.T) {
	result, warnings, err := loadExport(t, `{
		"locales": [
			{"code": "en-US", "default": true, "sys": {"space": {"sys": {"id": "fixtures"}}}},
			{"code": "de", "contentDeliveryApi": false}
		],
		"contentTypes": [{"sys": {"id": "article"}, "fields": [{"id": "internal", "type": "Symbol", "omitted": true}]}],
		"assets": [{"sys": {"id": "old", "version": 5, "archivedVersion": 4}}]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Assets) != 0 {
		t.Errorf("archived asset was imported: %+v", result.Assets)
	}
	got := strings.Join(warnings, "\n")
	for _, want := range []string{`locales[1] "de": disabled for Delivery`, `field "internal" is omitted`, `assets[0] "old": skipped because it is archived`} {
		if !strings.Contains(got, want) {
			t.Errorf("warnings %q do not contain %q", warnings, want)
		}
	}
}

func TestLoadExportRejectsInvalidInput(t *testing.T) {
	entry := func(sys, fields string) string {
		return strings.Replace(exportJSON, "ENTRY", `{"sys": {"id": "a", "contentType": {"sys": {"id": "article"}}`+sys+`}, "fields": `+fields+`}`, 1)
	}
	for _, tc := range []struct{ name, content, diagnostic string }{
		{"bad JSON", `{`, "export.json: unexpected EOF"},
		{"trailing JSON", `{}{}`, "export.json: expected a single JSON value"},
		{"wrong shape", `[]`, "export.json: json: cannot unmarshal array"},
		{"no content model", `{"entries": []}`, "export.json: locales: missing"},
		{"no space", `{"locales": [{"code": "en-US", "default": true}]}`, "export.json: sys.space:"},
		{"mixed spaces", entry(`, "space": {"sys": {"id": "other"}}`, `{}`), `export.json: entries[0].sys.space: "other" conflicts with "fixtures"`},
		{"unknown content type", strings.Replace(entry("", `{}`), `{"sys": {"id": "article"}, "displayField"`, `{"sys": {"id": "page"}, "displayField"`, 1), "export.json: entries[0]: contentType:"},
		{"unknown locale", entry("", `{"title": {"fr": "Titre"}}`), "export.json: entries[0]: fields.title.fr:"},
		{"invalid date", entry(`, "createdAt": "yesterday"`, `{}`), "export.json: entries[0]: sys.createdAt:"},
		{"inconsistent version", entry(`, "version": 5, "publishedVersion": 5`, `{}`), "export.json: entries[0]: sys.version:"},
		{"duplicate ID", strings.Replace(exportJSON, "ENTRY", strings.Repeat(`{"sys": {"id": "a", "contentType": {"sys": {"id": "article"}}}},`, 2)+`{}`, 1), `entries[1]: id "a" duplicates`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, _, err := loadExport(t, tc.content)
			if result != nil || err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("LoadExport() = %+v, %v, want no seed and diagnostic %q", result, err, tc.diagnostic)
			}
		})
	}
}

func loadExport(t *testing.T, content string) (*Seed, []string, error) {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "export.json", content)
	return LoadExport(filepath.Join(dir, "export.json"), nil)
}

func encodeSeed(t *testing.T, data *Seed) string {
	t.Helper()
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
