package delivery

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func TestGraphQLLinkContentTypes(t *testing.T) {
	for _, tc := range []struct {
		name, validations, code string
	}{
		{"no validations", `[]`, ""},
		{"empty list", `[{"linkContentType":[]}]`, ""},
		{"only type", `[{"linkContentType":["author"]}]`, ""},
		{"one of several types", `[{"linkContentType":["article","author"]}]`, ""},
		{"other type", `[{"linkContentType":["article"]}]`, "UNEXPECTED_LINKED_CONTENT_TYPE"},
		{"none of several types", `[{"linkContentType":["article","page"]}]`, "UNEXPECTED_LINKED_CONTENT_TYPE"},
		{"type outside the catalog", `[{"linkContentType":["missing"]}]`, "UNEXPECTED_LINKED_CONTENT_TYPE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{
				"version": 1, "space": "fixtures", "environment": "main", "locales": [{"code": "en-US", "default": true}],
				"contentTypes": [
					{"id": "article", "fields": [{"id": "written-by", "type": "Link", "linkType": "Entry", "validations": ` + tc.validations + `}]},
					{"id": "author"}, {"id": "page"}
				],
				"entries": [
					{"id": "guide", "contentType": "article", "status": "published", "fields": {
						"written-by": {"en-US": {"sys": {"type": "Link", "linkType": "Entry", "id": "ada"}}}
					}},
					{"id": "ada", "contentType": "author", "status": "published", "fields": {}}
				]
			}`
			directory := t.TempDir()
			if err := os.WriteFile(filepath.Join(directory, "seed.json"), []byte(manifest), 0o600); err != nil {
				t.Fatal(err)
			}
			fixture, _, err := seed.Load(directory)
			if err != nil {
				t.Fatal(err)
			}
			database, err := store.Open(t.Context(), fixture)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { database.Close() })
			mux := http.NewServeMux()
			RegisterGraphQL(mux, database, &files.Library{}, fixture)

			query := url.Values{"query": {`{ article(id: "guide") { sys { id } writtenBy { sys { id } } } }`}}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/content/v1/spaces/fixtures?"+query.Encode(), nil))
			var body struct {
				Data struct {
					Article struct {
						Sys       struct{ ID string }
						WrittenBy *struct{ Sys struct{ ID string } }
					}
				}
				Errors []struct {
					Path       []string
					Extensions struct {
						Contentful struct {
							Code    string
							Details map[string]string
						}
					}
				}
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || response.Code != http.StatusOK || body.Data.Article.Sys.ID != "guide" {
				t.Fatalf("got status %d, %v: %s", response.Code, err, response.Body)
			}
			if tc.code == "" {
				if len(body.Errors) != 0 || body.Data.Article.WrittenBy == nil || body.Data.Article.WrittenBy.Sys.ID != "ada" {
					t.Errorf("want the linked entry: %s", response.Body)
				}
				return
			}
			if len(body.Errors) != 1 || body.Data.Article.WrittenBy != nil {
				t.Fatalf("want null with one error: %s", response.Body)
			}
			reported := body.Errors[0].Extensions.Contentful
			if reported.Code != tc.code || reported.Details["type"] != "Article" || reported.Details["field"] != "writtenBy" ||
				reported.Details["linkingEntryId"] != "guide" || strings.Join(body.Errors[0].Path, ".") != "article.writtenBy" {
				t.Errorf("unexpected error: %s", response.Body)
			}
		})
	}
}
