package control

import (
	"net/http"
	"net/http/httptest"
	"testing"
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
		if got := localRequest(r); got != tc.want {
			t.Errorf("localRequest for %q to %q = %v, want %v", tc.peer, tc.host, got, tc.want)
		}
	}
}
