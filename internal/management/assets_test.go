package management

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func TestAssetWritesAcceptOnlyAvailableFileMetadata(t *testing.T) {
	fixture, _, err := seed.Load(filepath.Join("..", "..", "testdata", "seeds", "populated"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	handler := Handler(http.NotFoundHandler(), db, &files.Library{}, fixture.Environment, false)
	file := func(properties string) string {
		return `{"fields":{"file":{"en-US":{"url":"//example.invalid/a.png","fileName":"a.png","contentType":"image/png"` + properties + `}}}}`
	}
	for _, tc := range []struct {
		name, body string
		status     int
		message    string
	}{
		{"complete", file(`,"details":{"size":67,"image":{"width":1,"height":1}}`), http.StatusCreated, ""},
		{"without details", file(""), http.StatusCreated, ""},
		{"without a file", `{"fields":{"title":{"en-US":"A","fr-CA":null},"description":{"en-US":""}}}`, http.StatusCreated, ""},
		{"upload", file(`,"upload":"https://example.invalid/a.png"`), http.StatusBadRequest, "file.en-US.upload"},
		{"upload link", file(`,"uploadFrom":{"sys":{"type":"Link","linkType":"Upload","id":"a"}}`), http.StatusBadRequest, "file.en-US.uploadFrom"},
		{"missing url", `{"fields":{"file":{"en-US":{"fileName":"a.png","contentType":"image/png"}}}}`, http.StatusBadRequest, "file.en-US.url"},
		{"file is not an object", `{"fields":{"file":{"en-US":"a.png"}}}`, http.StatusBadRequest, "file.en-US"},
		{"unknown file property", file(`,"width":1`), http.StatusBadRequest, "file.en-US.width"},
		{"invalid size", file(`,"details":{"size":"67"}`), http.StatusBadRequest, "file.en-US.details.size"},
		{"negative width", file(`,"details":{"image":{"width":-1}}`), http.StatusBadRequest, "file.en-US.details.image.width"},
		{"null details", file(`,"details":null`), http.StatusBadRequest, "file.en-US.details"},
		{"unknown field", `{"fields":{"alt":{}}}`, http.StatusBadRequest, "alt"},
		{"title is not a string", `{"fields":{"title":{"en-US":1}}}`, http.StatusBadRequest, "title.en-US"},
		{"unknown locale", `{"fields":{"title":{"de-DE":"A"}}}`, http.StatusBadRequest, "de-DE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := strings.ReplaceAll(tc.name, " ", "-")
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPut,
				"/spaces/fixtures/environments/main/assets/"+id, strings.NewReader(tc.body))
			req.Host = "localhost"
			req.Header.Set("Accept", mediaType)
			result := httptest.NewRecorder()
			handler.ServeHTTP(result, req)
			if result.Code != tc.status || !strings.Contains(result.Body.String(), tc.message) {
				t.Fatalf("got %d, want %d with %q: %s", result.Code, tc.status, tc.message, result.Body)
			}
		})
	}
}
