package seed

import (
	"strings"
	"testing"
)

func TestLoadResolvesLocalFiles(t *testing.T) {
	const manifest = `{"version":1,"space":"fixtures","environment":"main","locales":[{"code":"en-US","default":true}],"contentTypes":[]}`
	load := func(t *testing.T, asset string) (*Seed, error) {
		t.Helper()
		dir := t.TempDir()
		writeFile(t, dir, "seed.json", manifest)
		writeFile(t, dir, "assets/a.json", asset)
		return Load(dir)
	}
	file := func(properties string) string {
		return `{"file":{"en-US":{"fileName":"a.png",` + properties + `}}}`
	}
	const png = `"contentType":"image/png",`

	fixture, err := load(t, `{"id":"a","status":"changed","fields":`+file(png+`"localFile":"new/a b.png"`)+
		`,"publishedFields":`+file(png+`"localFile":"old/a b.png"`)+`}`)
	if err != nil {
		t.Fatal(err)
	}
	asset := fixture.Assets[0]
	draft, published := string(asset.Draft["file"]["en-US"]), string(asset.Published.Fields["file"]["en-US"])
	if draft == published || strings.Contains(draft+published, "localFile") ||
		!strings.Contains(draft, `"url":"/files/a/`) || !strings.Contains(draft, `/a%20b.png"`) {
		t.Fatalf("unexpected urls: %s, %s", draft, published)
	}
	names := make(map[string]bool)
	for path, file := range fixture.Files {
		if !strings.HasPrefix(path, "/files/a/") || !strings.HasSuffix(path, "/a b.png") || file.ContentType != "image/png" {
			t.Fatalf("unexpected file %q: %+v", path, file)
		}
		names[file.Name] = true
	}
	if len(names) != 2 || !names["new/a b.png"] || !names["old/a b.png"] {
		t.Fatalf("unexpected files: %v", names)
	}

	for _, tc := range []struct{ name, properties, diagnostic string }{
		{"with a url", png + `"localFile":"a.png","url":"//example.invalid/a.png"`, ".url: cannot be combined with localFile"},
		{"not a string", png + `"localFile":1`, ".localFile: expected a nonempty string"},
		{"null", png + `"localFile":null`, ".localFile: expected a nonempty string"},
		{"without a content type", `"localFile":"a.png"`, ".contentType: expected a nonempty string"},
		{"invalid content type", `"contentType":"image/png\r\nX: y","localFile":"a.png"`, ".contentType: invalid media type"},
		{"parent directory", png + `"localFile":"../a.png"`, ".localFile: expected a relative path"},
		{"hidden parent directory", png + `"localFile":"b/../../a.png"`, ".localFile: expected a relative path"},
		{"absolute path", png + `"localFile":"/a.png"`, ".localFile: expected a relative path"},
		{"directory", png + `"localFile":"."`, ".localFile: expected a relative path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := load(t, `{"id":"a","fields":`+file(tc.properties)+`}`)
			if want := "a.json: fields.file.en-US" + tc.diagnostic; err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Load() = %v, want %q", err, want)
			}
		})
	}
}
