package files

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestOpenRejectsUnavailableFiles(t *testing.T) {
	parent := t.TempDir()
	directory := filepath.Join(parent, "files")
	for _, dir := range []string{directory, filepath.Join(directory, "nested")} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(parent, "secret.png"), filepath.Join(directory, "a.png")} {
		if err := os.WriteFile(path, []byte("content"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"inside.png": "a.png", "outside.png": "../secret.png", "absolute.png": filepath.Join(parent, "secret.png"), "up": "..",
	} {
		if err := os.Symlink(target, filepath.Join(directory, link)); err != nil {
			t.Skip("symbolic links are not available:", err)
		}
	}
	open := func(directory, name string) error {
		library, err := Open(directory, map[string]seed.LocalFile{
			"/files/a/0/a.png": {Name: name, ContentType: "image/png", Source: "a.json: fields.file.en-US.localFile"},
		}, "", io.Discard)
		if err == nil {
			err = library.Close()
		}
		return err
	}
	for _, name := range []string{"a.png", "inside.png"} {
		if err := open(directory, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, diagnostic := range map[string]string{
		"missing.png": "no such file", "nested": "expected a regular file",
		"outside.png": "escapes", "absolute.png": "escapes", "up/secret.png": "escapes",
	} {
		err := open(directory, name)
		if err == nil || !strings.Contains(err.Error(), "a.json: fields.file.en-US.localFile: ") || !strings.Contains(err.Error(), diagnostic) {
			t.Errorf("%s: got %v, want %q", name, err, diagnostic)
		}
	}
	if err := open(filepath.Join(parent, "missing"), "a.png"); err == nil {
		t.Error("a missing directory was accepted")
	}
	if _, err := Open(filepath.Join(parent, "missing"), nil, "", io.Discard); err != nil {
		t.Errorf("a seed without local files needs the directory: %v", err)
	}
}

func TestCheckDownload(t *testing.T) {
	directory := t.TempDir()
	for name, content := range map[string]string{"a.png": "content", "empty.png": ""} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := CheckDownload(root.FS(), "a.png"); err != nil {
		t.Error(err)
	}
	for name, diagnostic := range map[string]string{
		"empty.png": "the file is empty", "missing.png": "missing.png", ".": "expected a regular file", "../a.png": "invalid",
	} {
		if err := CheckDownload(root.FS(), name); err == nil || !strings.Contains(err.Error(), diagnostic) {
			t.Errorf("%s: got %v, want %q", name, err, diagnostic)
		}
	}
}

func TestURLsFollowTheClientOrThePublicAddress(t *testing.T) {
	const path = "/files/a/0/a%20b.png"
	files := map[string]seed.LocalFile{"/files/a/0/a b.png": {Name: "a b.png"}}
	library := &Library{files: files}
	request := httptest.NewRequest(http.MethodGet, "http://foliolet:8080/", nil)
	value := func(url string) json.RawMessage { return json.RawMessage(`{"url":"` + url + `"}`) }

	base := library.Base(request)
	if got := string(library.Expand(base, value(path))); got != string(value("http://foliolet:8080"+path)) {
		t.Errorf("unexpected URL %s", got)
	}
	public := &Library{files: files, publicURL: "https://cms.example"}
	if got := string(public.Expand(public.Base(request), value(path))); got != string(value("https://cms.example"+path)) {
		t.Errorf("unexpected public URL %s", got)
	}
	for _, address := range []string{"http://localhost:1", "https://cms.example", "//foliolet"} {
		if got := string(library.Collapse(value(address + path))); got != string(value(path)) {
			t.Errorf("%s was stored as %s", address, got)
		}
	}
	for _, url := range []string{"//example.invalid/a.png", "/files/a/1/a.png", path + "?w=1", ""} {
		if got := string(library.Expand(base, library.Collapse(value(url)))); got != string(value(url)) {
			t.Errorf("%q changed to %s", url, got)
		}
	}
	for _, other := range []string{`null`, `"text"`, `{}`, `{"url":1}`} {
		if got := string(library.Expand(base, json.RawMessage(other))); got != other {
			t.Errorf("%s changed to %s", other, got)
		}
	}

	fields := seed.Fields{"file": {"en-US": value(path), "en-GB": json.RawMessage(`null`)}}
	expanded := library.ExpandFields(base, fields)
	if string(fields["file"]["en-US"]) != string(value(path)) || string(expanded["file"]["en-US"]) == string(value(path)) {
		t.Errorf("unexpected fields after expansion: %s, %s", fields, expanded)
	}
}
