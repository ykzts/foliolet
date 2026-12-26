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

func TestManagementRejectsForeignHostsAndOrigins(t *testing.T) {
	db, err := store.Open(t.Context(), &seed.Seed{Space: "fixtures", Environment: "main"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	handler := Handler(http.NotFoundHandler(), db, &files.Library{}, "main", false, "foliolet.example")

	for _, tc := range []struct {
		host, origin string
		allowed      bool
	}{
		{"127.0.0.1:8080", "", true},
		{"[::1]:8080", "", true},
		{"localhost", "", true},
		{"cms.localhost:8080", "", true},
		{"192.0.2.1:8080", "", true},
		{"foliolet:8080", "", true},
		{"host.docker.internal:8080", "", true},
		{"FOLIOLET.example:8080", "", true},
		{"attacker.example:8080", "", false},
		{"sub.foliolet.example:8080", "", false},
		{"localhost.attacker.example:8080", "", false},
		{"127.0.0.1.attacker.example", "", false},

		{"127.0.0.1:8080", "http://localhost:3000", true},
		{"127.0.0.1:8080", "http://[::1]:3000", true},
		{"foliolet:8080", "http://foliolet:8080", true},
		{"foliolet:8080", "http://foliolet:9000", false},
		{"127.0.0.1:8080", "https://attacker.example", false},
		{"127.0.0.1:8080", "http://localhost.attacker.example", false},
		{"127.0.0.1:8080", "http://192.0.2.1", false},
		{"127.0.0.1:8080", "null", false},
		{"attacker.example:8080", "http://attacker.example:8080", false},
	} {
		t.Run(tc.host+" from "+tc.origin, func(t *testing.T) {
			for _, request := range []struct {
				method, path, body string
				success            int
			}{
				{http.MethodGet, "/spaces/fixtures/environments/main/entries", "", http.StatusOK},
				{http.MethodPost, "/spaces/fixtures/environments/main/assets", `{"fields":{}}`, http.StatusCreated},
				{http.MethodPost, "/spaces/fixtures/webhook_definitions",
					`{"name":"a","url":"http://127.0.0.1:9000","topics":["Entry.publish"]}`, http.StatusCreated},
			} {
				req := httptest.NewRequestWithContext(t.Context(), request.method, request.path, strings.NewReader(request.body))
				req.Host = tc.host
				// These headers do not cause a CORS preflight.
				req.Header.Set("Accept", mediaType)
				req.Header.Set("Content-Type", "text/plain")
				if tc.origin != "" {
					req.Header.Set("Origin", tc.origin)
				}
				before := storedCount(t, db)
				result := httptest.NewRecorder()
				handler.ServeHTTP(result, req)
				if tc.allowed {
					if result.Code != request.success {
						t.Errorf("%s %s = %d, want %d: %s", request.method, request.path, result.Code, request.success, result.Body)
					}
					continue
				}
				if result.Code != http.StatusForbidden || !strings.Contains(result.Body.String(), `"AccessDenied"`) {
					t.Errorf("%s %s = %d, want 403 AccessDenied: %s", request.method, request.path, result.Code, result.Body)
				}
				if after := storedCount(t, db); after != before {
					t.Errorf("%s %s changed the state after a rejection", request.method, request.path)
				}
			}
		})
	}
}

func storedCount(t *testing.T, db *store.Store) (count int) {
	t.Helper()
	if err := db.Transact(t.Context(), func(tx *store.Tx) error {
		assets, err := tx.List(store.Scope{Space: "fixtures", Environment: "main"}, store.Asset)
		if err != nil {
			return err
		}
		webhooks, err := tx.Webhooks("fixtures")
		count = len(assets) + len(webhooks)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return count
}
