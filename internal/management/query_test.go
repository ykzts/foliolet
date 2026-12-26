package management

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func TestListsAcceptOnlySupportedQueryOptions(t *testing.T) {
	db, err := store.Open(t.Context(), &seed.Seed{
		Space: "fixtures", Environment: "main", ContentTypes: []seed.ContentType{{ID: "article"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	const (
		entries  = "/spaces/fixtures/environments/main/entries"
		assets   = "/spaces/fixtures/environments/main/assets"
		webhooks = "/spaces/fixtures/webhook_definitions"
	)
	check := func(target string, status int, message string) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		req.Host = "localhost"
		req.Header.Set("Accept", mediaType)
		result := httptest.NewRecorder()
		Handler(http.NotFoundHandler(), db, &files.Library{}, "main", false).ServeHTTP(result, req)
		if result.Code != status || !strings.Contains(result.Body.String(), message) {
			t.Errorf("GET %s: got %d, want %d with %q: %s", target, result.Code, status, message, result.Body)
		}
	}

	for _, list := range []string{entries, assets, webhooks} {
		for _, tc := range []struct {
			query   string
			status  int
			message string
		}{
			{"", http.StatusOK, `"total":0,"skip":0,"limit":100,"items":[]`},
			{"access_token=dummy&skip=9223372036854775807&limit=1000", http.StatusOK, `"total":0,"skip":9223372036854775807,"limit":1000,"items":[]`},
			{"limit=0", http.StatusOK, `"skip":0,"limit":0,"items":[]`},

			{"limit=1001", http.StatusBadRequest, "from 0 to 1000"},
			{"limit=-1", http.StatusBadRequest, "from 0 to 1000"},
			{"limit=", http.StatusBadRequest, "from 0 to 1000"},
			{"limit=1&limit=2", http.StatusBadRequest, "one value"},
			{"skip=-1", http.StatusBadRequest, "integer"},
			{"skip=1.5", http.StatusBadRequest, "integer"},
			{"skip=9223372036854775808", http.StatusBadRequest, "integer"},
			{"order=sys.id", http.StatusBadRequest, "Unsupported query option"},
			{"%zz", http.StatusBadRequest, "Malformed"},
		} {
			check(list+"?"+tc.query, tc.status, tc.message)
		}
	}

	check(entries+"?content_type=article", http.StatusOK, `"total":0`)
	check(entries+"?content_type=missing", http.StatusBadRequest, "Unknown content type")
	check(entries+"?content_type=", http.StatusBadRequest, "content type ID")
	check(assets+"?content_type=article", http.StatusBadRequest, "Unsupported query option")
	check(webhooks+"?content_type=article", http.StatusBadRequest, "Unsupported query option")
	check(entries+"/intro?limit=1", http.StatusBadRequest, "Unsupported query option")
}
