package control

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func openControls(t *testing.T) (*controls, http.Handler) {
	t.Helper()
	fixture, _, err := seed.Load("../../testdata/seeds/populated")
	if err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	api := &controls{db: database, scope: store.Scope{Space: fixture.Space, Environment: fixture.Environment}}
	return api, api.handler(http.NotFoundHandler())
}

// probe sends a request from outside loopback with a Host that the controls reject.
func probe(handler http.Handler, method, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.RemoteAddr, r.Host = "192.0.2.1:2345", "attacker.example"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func expectProbe(t *testing.T, handler http.Handler, path string, want int) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if got := probe(handler, method, path).Code; got != want {
			t.Errorf("%s %s = %d, want %d", method, path, got, want)
		}
	}
}

func TestHealthChecksAcceptEveryClient(t *testing.T) {
	_, handler := openControls(t)
	expectProbe(t, handler, livezPath, http.StatusNoContent)
	expectProbe(t, handler, ReadyzPath, http.StatusNoContent)
	if got := probe(handler, http.MethodPost, ReadyzPath).Code; got != http.StatusMethodNotAllowed {
		t.Errorf("POST %s = %d, want %d", ReadyzPath, got, http.StatusMethodNotAllowed)
	}
	expectProbe(t, handler, "/__foliolet/deliveries/event", http.StatusNotFound)
}

func TestReadyzFailsWithoutDatabase(t *testing.T) {
	api, handler := openControls(t)
	if err := api.db.Close(); err != nil {
		t.Fatal(err)
	}
	expectProbe(t, handler, ReadyzPath, http.StatusServiceUnavailable)
	expectProbe(t, handler, livezPath, http.StatusNoContent)
	if got, want := probe(handler, http.MethodGet, ReadyzPath).Body.String(), "Not ready.\n"; got != want {
		t.Errorf("failure body = %q, want %q", got, want)
	}
}

func TestReadyzDoesNotWaitForBusyDatabase(t *testing.T) {
	api, handler := openControls(t)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- api.db.Transact(t.Context(), func(*store.Tx) error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	start := time.Now()
	got := probe(handler, http.MethodGet, ReadyzPath).Code
	elapsed := time.Since(start)
	live := probe(handler, http.MethodGet, livezPath).Code
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got != http.StatusServiceUnavailable || elapsed > 3*readyTimeout {
		t.Errorf("readiness of a busy database = %d after %v, want %d after %v", got, elapsed, http.StatusServiceUnavailable, readyTimeout)
	}
	if live != http.StatusNoContent {
		t.Errorf("liveness with a busy database = %d, want %d", live, http.StatusNoContent)
	}
	// The abandoned wait must not discard the in-memory database.
	expectProbe(t, handler, ReadyzPath, http.StatusNoContent)
}
