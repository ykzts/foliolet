package seed

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const manifestJSON = `{"version":1,"space":"fixtures","environment":"main","locales":[{"code":"en-US","default":true}],"contentTypes":[{"id":"article"}]}`

func TestLoadFixtures(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "seeds")
	empty, _, err := Load(filepath.Join(root, "empty"))
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Entries) != 0 || len(empty.Assets) != 0 {
		t.Fatal("empty fixture has content")
	}

	populated, _, err := Load(filepath.Join(root, "populated"))
	if err != nil {
		t.Fatal(err)
	}
	if len(populated.Entries) != 2 || len(populated.Assets) != 1 {
		t.Fatalf("unexpected fixture size: %d entries, %d assets", len(populated.Entries), len(populated.Assets))
	}
	draft, intro := populated.Entries[0], populated.Entries[1]
	if draft.Published != nil || intro.Version != 2 || intro.Published == nil || populated.Assets[0].ID != intro.ID {
		t.Fatalf("unexpected publication or namespace: %+v, %+v, %+v", draft, intro, populated.Assets)
	}
	intro.Draft["title"]["en-US"][1] = 'X'
	if got := string(intro.Published.Fields["title"]["en-US"]); got != `"A tiny catalog"` {
		t.Fatalf("draft mutation changed the snapshot: %s", got)
	}

	changed, _, err := Load(filepath.Join(root, "unpublished-edits"))
	if err != nil {
		t.Fatal(err)
	}
	if len(changed.Entries) != 1 {
		t.Fatalf("unexpected unpublished-edits fixture size: %d entries", len(changed.Entries))
	}
	entry := changed.Entries[0]
	if entry.Version != 3 || entry.Published == nil ||
		string(entry.Published.Fields["title"]["en-US"]) != `"Original title"` ||
		string(entry.Draft["title"]["en-US"]) != `"Edited title"` {
		t.Fatalf("unexpected published-with-edits entry: %+v", entry)
	}
}

func TestLoadDeterministic(t *testing.T) {
	one := `{"id":"a","contentType":"article","status":"published"}`
	two := `{"id":"b","contentType":"article"}`
	build := func(first, second string, modifiedAt time.Time) *Seed {
		dir := t.TempDir()
		writeFile(t, dir, "seed.json", manifestJSON)
		writeFile(t, dir, "entries/01.json", first)
		writeFile(t, dir, "entries/02.json", second)
		for _, name := range []string{"seed.json", "entries/01.json", "entries/02.json"} {
			if err := os.Chtimes(filepath.Join(dir, name), modifiedAt, modifiedAt); err != nil {
				t.Fatal(err)
			}
		}
		data, _, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	first, second := build(one, two, time.Unix(1000, 0)), build(two, one, time.Unix(2000, 0))
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("load depends on enumeration order or file timestamps: %+v vs %+v", first, second)
	}
	entry := first.Entries[0]
	want := time.Unix(0, 0).UTC()
	if entry.ID != "a" || entry.CreatedAt != want || entry.UpdatedAt != want || entry.Published == nil || entry.Published.PublishedAt != want {
		t.Fatalf("unexpected defaults: %+v (%+v)", entry, entry.Published)
	}
}

func TestLoadRejectsInvalidFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, manifest, extra, diagnostic string
	}{
		{"bad JSON", manifestJSON, "{", "bad.json: unexpected EOF"},
		{"trailing JSON", manifestJSON, `{}{}`, "bad.json: expected a single JSON value"},
		{"unknown content type", manifestJSON, `{"id":"bad","contentType":"unknown"}`, "bad.json: contentType:"},
		{"unknown field locale", manifestJSON, `{"id":"bad","contentType":"article","fields":{"title":{"de-DE":"Beispiel"}}}`, "bad.json: fields.title.de-DE:"},
		{"missing snapshot", manifestJSON, `{"id":"bad","contentType":"article","status":"changed"}`, "bad.json: publishedFields:"},
		{"invalid date", manifestJSON, `{"id":"bad","contentType":"article","status":"published","sys":{"publishedAt":"not-a-date"}}`, "bad.json: sys.publishedAt:"},
		{"inconsistent version", manifestJSON, `{"id":"bad","contentType":"article","status":"published","sys":{"version":4}}`, "bad.json: sys.version:"},
		{"duplicate ID", manifestJSON, `{"id":"good","contentType":"article"}`, "good.json: id \"good\" duplicates"},
		{"duplicate locale", strings.Replace(manifestJSON, `"default":true}`, `"default":true},{"code":"en-US"}`, 1), "", "seed.json: locales[1].code:"},
		{"duplicate locale with different case", strings.Replace(manifestJSON, `"default":true}`, `"default":true},{"code":"en-us"}`, 1), "", "seed.json: locales[1].code:"},
		{"fallback cycle", strings.Replace(manifestJSON, `"default":true}`, `"default":true},{"code":"fr","fallback":"es"},{"code":"es","fallback":"fr"}`, 1), "", "seed.json: locales[1].fallback: cycle"},
		{"unknown fallback", strings.Replace(manifestJSON, `"default":true}`, `"default":true},{"code":"fr","fallback":"es"}`, 1), "", "seed.json: locales[1].fallback: unknown"},
		{"multiple defaults", strings.Replace(manifestJSON, `"default":true}`, `"default":true},{"code":"fr","default":true}`, 1), "", "seed.json: locales: expected exactly one default locale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "seed.json", tc.manifest)
			writeFile(t, dir, "entries/good.json", `{"id":"good","contentType":"article","status":"published"}`)
			if tc.extra != "" {
				writeFile(t, dir, "entries/bad.json", tc.extra)
			}
			result, _, err := Load(dir)
			if result != nil || err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("Load() = %+v, %v, want no seed and diagnostic %q", result, err, tc.diagnostic)
			}
		})
	}
}

func TestLoadRejectsInvalidAssetAfterValidEntry(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "seed.json", manifestJSON)
	writeFile(t, dir, "entries/good.json", `{"id":"good","contentType":"article"}`)
	writeFile(t, dir, "assets/bad.json", `{"id":"bad","fields":{"title":{"unknown":"Invalid locale"}}}`)

	result, _, err := Load(dir)
	if result != nil || err == nil || !strings.Contains(err.Error(), "bad.json: fields.title.unknown:") {
		t.Fatalf("Load() = %+v, %v, want no seed and a diagnostic for the invalid asset", result, err)
	}
}

func writeFile(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
