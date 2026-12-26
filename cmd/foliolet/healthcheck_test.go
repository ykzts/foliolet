package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHealthcheckReportsReadiness(t *testing.T) {
	status := http.StatusNoContent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/__foliolet/readyz" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	addr := server.Listener.Addr().String()
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")

	if err := run(t.Context(), []string{"healthcheck", "--addr", addr}, io.Discard, io.Discard); err != nil {
		t.Errorf("healthcheck of a ready instance: %v", err)
	}
	t.Setenv(healthcheckAddrEnv, addr)
	if err := run(t.Context(), []string{"healthcheck"}, io.Discard, io.Discard); err != nil {
		t.Errorf("healthcheck with an address from the environment: %v", err)
	}
	// Other servers can answer every path with 200.
	for _, status = range []int{http.StatusServiceUnavailable, http.StatusOK} {
		if err := run(t.Context(), []string{"healthcheck"}, io.Discard, io.Discard); err == nil {
			t.Errorf("healthcheck succeeded with HTTP %d", status)
		}
	}
	server.Close()
	if err := run(t.Context(), []string{"healthcheck"}, io.Discard, io.Discard); err == nil {
		t.Error("healthcheck succeeded without a server")
	}
}

func TestHealthcheckTimesOut(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)
	start := time.Now()
	args := []string{"healthcheck", "--addr", server.Listener.Addr().String(), "--timeout", "50ms"}
	if err := run(context.Background(), args, io.Discard, io.Discard); err == nil {
		t.Error("healthcheck succeeded without a response")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("healthcheck took %v", elapsed)
	}
}

func TestHealthcheckRejectsInvalidOptions(t *testing.T) {
	for _, tc := range []struct {
		args       []string
		diagnostic string
	}{
		{[]string{"--addr", ""}, "--addr must have a nonempty value"},
		{[]string{"--timeout", "0s"}, "--timeout must be positive"},
		{[]string{"extra"}, `unexpected argument "extra"`},
	} {
		err := run(t.Context(), append([]string{"healthcheck"}, tc.args...), io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("healthcheck %q = %v, want diagnostic %q", tc.args, err, tc.diagnostic)
		}
	}
}
