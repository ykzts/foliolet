package seed

import (
	"encoding/json"
	"errors"
	"path/filepath"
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
		fixture, _, err := Load(dir)
		return fixture, err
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

func TestDownloadNamesTheFileOfTheExporter(t *testing.T) {
	const host = "images.example.invalid"
	for location, want := range map[string]string{
		"//" + host + "/s/a/t/card.png":              host + "/s/a/t/card.png",
		"https://" + host + "/s/card.png?token=x#y":  host + "/s/card.png",
		"//Images.Example.INVALID/s/Card.PNG":        host + "/s/Card.PNG",
		"http://" + host + ":8080/s/card.png":        host + ":8080/s/card.png",
		"//" + host + "/s/a%20b%2Bc+d%3F%23%25.png":  host + "/s/a b+c+d?#%.png",
		"//" + host + "/s/%E7%94%BB%E5%83%8F.png":    host + "/s/画像.png",
		"//" + host + "/s/画像 1.png":                  host + "/s/画像 1.png",
		"//" + host + "/s/a%2Fb.png":                 host + "/s/a/b.png",
		"//" + host + "/s//card.png":                 host + "/s/card.png",
		"//" + host + "/../../secret.png":            host + "/secret.png",
		"//" + host + "/s/..%2F..%2F..%2Fsecret.png": host + "/secret.png",
		"//../secret.png":                            "",
		"//" + host + "/s/%FF.png":                   "",
		"//" + host + "/s/100%.png":                  "",
		"/s/card.png":                                "",
		"card.png":                                   "",
	} {
		file, err := download(location, json.RawMessage(`"image/png"`))
		if file.Name != want || (err == nil) != (want != "") {
			t.Errorf("download(%q) = %q, %v, want %q", location, file.Name, err, want)
		}
	}
}

func TestLoadExportResolvesDownloads(t *testing.T) {
	const export = `{
		"locales": [
			{"code": "en-US", "default": true, "sys": {"space": {"sys": {"id": "fixtures"}}}},
			{"code": "de"}
		],
		"assets": [
			{"sys": {"id": "a", "version": 2, "publishedVersion": 1}, "fields": {"file": {
				"en-US": {"url": "//h/a%20b.png", "contentType": "image/png", "details": {"size": 9007199254740993}},
				"de": {"url": "//h/missing.png", "contentType": "image/png"}
			}}},
			{"sys": {"id": "b"}, "fields": {"file": {
				"en-US": {"url": "//h/b.png", "contentType": "image/png\r\nX: y"},
				"de": {"url": "//h/b.png"}
			}}},
			{"sys": {"id": "c"}, "fields": {"title": {"en-US": "C"}, "file": {
				"en-US": {"upload": "https://h/c.png", "contentType": "image/png"}, "de": null
			}}},
			{"sys": {"id": "d", "version": 4, "archivedVersion": 3}, "fields": {"file": {
				"en-US": {"url": "//h/missing.png", "contentType": "image/png"}
			}}}
		]
	}`
	dir := t.TempDir()
	writeFile(t, dir, "export.json", export)
	var checked []string
	fixture, warnings, err := LoadExport(filepath.Join(dir, "export.json"), func(name string) error {
		checked = append(checked, name)
		if name == "h/missing.png" {
			return errors.New("not there")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(checked, " "); got != "h/missing.png h/a b.png" {
		t.Errorf("unexpected checks: %s", got)
	}
	if len(warnings) != 4 {
		t.Fatalf("unexpected warnings: %q", warnings)
	}
	for i, want := range []string{
		`assets[0] "a": locale "de": no usable downloaded file: not there; the exported URL is kept`,
		`assets[1] "b": locale "de": no usable downloaded file: contentType is missing`,
		`assets[1] "b": locale "en-US": no usable downloaded file: invalid contentType`,
		`assets[3] "d": skipped because it is archived`,
	} {
		if !strings.Contains(warnings[i], want) {
			t.Errorf("warning %q does not contain %q", warnings[i], want)
		}
	}

	if len(fixture.Files) != 1 {
		t.Fatalf("unexpected files: %v", fixture.Files)
	}
	for path, file := range fixture.Files {
		if !strings.HasPrefix(path, "/files/a/") || !strings.HasSuffix(path, "/a b.png") || file.Name != "h/a b.png" ||
			file.ContentType != "image/png" || !strings.Contains(file.Source, "assets[0]: fields.file.en-US.url") {
			t.Errorf("unexpected file %q: %+v", path, file)
		}
	}
	asset := fixture.Assets[0]
	for _, fields := range []Fields{asset.Draft, asset.Published.Fields} {
		english, german := string(fields["file"]["en-US"]), string(fields["file"]["de"])
		if !strings.Contains(english, `"url":"/files/a/`) || !strings.Contains(english, `{"size":9007199254740993}`) ||
			!strings.Contains(german, `"//h/missing.png"`) {
			t.Errorf("unexpected fields: %s, %s", english, german)
		}
	}
	if got := string(fixture.Assets[2].Draft["file"]["en-US"]); !strings.Contains(got, `"upload"`) || strings.Contains(got, `"url"`) {
		t.Errorf("unprocessed upload changed to %s", got)
	}
}
