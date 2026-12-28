package control

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ykzts/foliolet/internal/store"
)

func TestControlRequiresLocalPeerAndHost(t *testing.T) {
	for _, tc := range []struct {
		peer, host string
		want       bool
	}{
		{"127.0.0.1:2345", "127.0.0.1:8080", true},
		{"[::1]:2345", "[::1]:8080", true},
		{"127.0.0.1:2345", "localhost:8080", true},
		{"192.0.2.1:2345", "localhost:8080", false},
		{"127.0.0.1:2345", "example.invalid:8080", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/__foliolet/deliveries/event", nil)
		r.RemoteAddr, r.Host = tc.peer, tc.host
		if got := new(controls).accepts(r); got != tc.want {
			t.Errorf("accepts for %q to %q = %v, want %v", tc.peer, tc.host, got, tc.want)
		}
	}
}

func TestExternalControlRequiresAcceptedHost(t *testing.T) {
	handler := Handler(http.NotFoundHandler(), nil, store.Scope{}, nil, nil, true, "foliolet.example")
	for _, tc := range []struct {
		peer, host string
		want       int
	}{
		{"127.0.0.1:2345", "localhost:8080", http.StatusForbidden},
		{"172.17.0.1:2345", "127.0.0.1:8080", http.StatusForbidden},
		{"172.18.0.3:2345", "foliolet:8080", http.StatusForbidden},
		{"172.17.0.1:2345", "foliolet.example:8080", http.StatusForbidden},
		{"172.17.0.1:2345", "attacker.example:8080", http.StatusNotFound},
		{"127.0.0.1:2345", "attacker.example:8080", http.StatusNotFound},
	} {
		// An accepted caller that omits the reset header gets 403 and changes no state.
		r := httptest.NewRequest(http.MethodPost, "/__foliolet/reset", nil)
		r.RemoteAddr, r.Host = tc.peer, tc.host
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("reset from %q to %q = %d, want %d", tc.peer, tc.host, w.Code, tc.want)
		}
	}
}

func TestResetRequiresSeed(t *testing.T) {
	handler := Handler(http.NotFoundHandler(), nil, store.Scope{}, nil, nil, false)
	r := httptest.NewRequest(http.MethodPost, "/__foliolet/reset", nil)
	r.RemoteAddr, r.Host = "127.0.0.1:2345", "localhost:8080"
	r.Header.Set("X-Foliolet-Control", "reset")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusNotImplemented {
		t.Errorf("reset without a seed = %d, want %d", w.Code, http.StatusNotImplemented)
	}
}
