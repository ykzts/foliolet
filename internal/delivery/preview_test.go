package delivery

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func TestPreviewSearchSelectsDraftValues(t *testing.T) {
	eachStore(t, func(t *testing.T, database *store.Store, fixture *seed.Seed) {
		preview := PreviewHandler(database, &files.Library{}, fixture)
		for _, tc := range []struct {
			query string
			total int
			ids   string
		}{
			{"", 7, "a b c d deep draft z"},
			{"sys.id=draft", 1, "draft"},
			{"sys.revision=0", 1, "draft"},
			{"content_type=article&fields.slug=guide", 3, "a b draft"},
			{"content_type=article&fields.slug=unpublished", 1, "c"},
			{"content_type=article&fields.slug=R%26D <1>", 0, ""},
			{"content_type=article&fields.slug=guide&locale=en-GB", 2, "deep draft"},
			{"content_type=article&fields.next.sys.contentType.sys.id=article&fields.next.fields.slug=guide", 2, "a b"},
			{"content_type=article&order=-fields.rank", 6, "deep b a draft c d"},
			{"content_type=article&order=-fields.rank&limit=2&skip=3", 6, "draft c"},
		} {
			page := requestPage(t, preview, tc.query)
			if page.Total != tc.total || page.ids() != tc.ids {
				t.Errorf("%s: got %d entries [%s], want %d [%s]", tc.query, page.Total, page.ids(), tc.total, tc.ids)
			}
		}
		page := requestPage(t, preview, "sys.id=b")
		if len(page.Errors) != 0 || len(page.Includes.Entry) != 1 || page.Includes.Entry[0].Sys.ID != "draft" {
			t.Errorf("linked draft: got includes %v and errors %v", page.Includes, page.Errors)
		}
	})
}

func TestPreviewRejectsForeignHostsAndOrigins(t *testing.T) {
	const secret = "Unreleased"
	fixture := &seed.Seed{
		Space: "fixtures", Environment: "main", Locales: []seed.Locale{{Code: "en-US", Default: true}},
		Assets: []seed.Resource{{ID: "draft", Version: 1, Draft: seed.Fields{"title": {"en-US": []byte(`"` + secret + `"`)}}}},
	}
	database, err := store.Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	preview := PreviewHandler(database, &files.Library{}, fixture, "foliolet.example")

	const graph = "/content/v1/spaces/fixtures"
	const query = `{"query": "{ asset(id: \"draft\", preview: true) { title } }"}`
	for _, tc := range []struct {
		host, origin string
		allowed      bool
	}{
		{"127.0.0.1:8081", "", true},
		{"foliolet:8081", "", true},
		{"foliolet.example:8081", "", true},
		{"attacker.example:8081", "", false},
		{"127.0.0.1:8081", "http://localhost:3000", true},
		{"127.0.0.1:8081", "https://attacker.example", false},
		{"127.0.0.1:8081", "null", false},
		{"attacker.example:8081", "http://attacker.example:8081", false},
	} {
		for _, target := range []struct{ method, path, read string }{
			{http.MethodGet, "/spaces/fixtures/assets/draft", http.MethodGet},
			{http.MethodOptions, "/spaces/fixtures/assets/draft", http.MethodGet},
			{http.MethodPost, graph, http.MethodPost},
			{http.MethodOptions, graph, http.MethodPost},
		} {
			request := httptest.NewRequest(target.method, target.path, strings.NewReader(query))
			request.Host = tc.host
			request.Header.Set("Content-Type", "application/json")
			if tc.origin != "" {
				request.Header.Set("Origin", tc.origin)
			}
			request.Header.Set("Access-Control-Request-Method", target.read)
			response := httptest.NewRecorder()
			preview.ServeHTTP(response, request)

			status, origin := http.StatusForbidden, ""
			if tc.allowed {
				origin = tc.origin
				status = http.StatusOK
				if target.method == http.MethodOptions {
					status = http.StatusNoContent
				}
			}
			label := target.method + " " + target.path + " on " + tc.host + " from " + tc.origin
			if response.Code != status {
				t.Errorf("%s = %d, want %d: %s", label, response.Code, status, response.Body)
			}
			if got := response.Header().Get("Access-Control-Allow-Origin"); got != origin {
				t.Errorf("%s allows the origin %q, want %q", label, got, origin)
			}
			if got := response.Header().Get("Vary"); got != "Origin" {
				t.Errorf("%s varies by %q", label, got)
			}
			if visible := strings.Contains(response.Body.String(), secret); visible != (status == http.StatusOK) {
				t.Errorf("%s: draft visible = %t", label, visible)
			}
		}
	}
}
