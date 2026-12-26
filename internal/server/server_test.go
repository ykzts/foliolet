package server

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRunStartupFailures(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()

	for _, tc := range []struct {
		name    string
		address string
		preview string
		initErr error
		want    string
	}{
		{"initialization", "127.0.0.1:0", "", errors.New("invalid seed"), "invalid seed"},
		{"bind", busy.Addr().String(), "", nil, "listen on"},
		{"bind with a preview address", busy.Addr().String(), "127.0.0.1:0", nil, "listen on"},
		{"bind the preview address", "127.0.0.1:0", busy.Addr().String(), nil, "listen on"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output strings.Builder
			closed := false
			err := Run(t.Context(), Options{
				Addr:        tc.address,
				PreviewAddr: tc.preview,
				Ready:       &output,
				Initialize: func(context.Context) (Application, error) {
					if tc.initErr != nil {
						return Application{}, tc.initErr
					}
					return Application{
						Handler: http.NotFoundHandler(),
						Preview: http.NotFoundHandler(),
						Close:   func() error { closed = true; return nil },
					}, nil
				},
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Run() error = %v, want %q", err, tc.want)
			}
			if output.Len() != 0 {
				t.Fatalf("startup failure printed readiness: %q", output.String())
			}
			if tc.initErr == nil && !closed {
				t.Fatal("application was not closed after bind failure")
			}
		})
	}
}

func TestRunGracefulShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ready, report := io.Pipe()
	defer ready.Close()
	defer report.Close()
	started, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	result := make(chan error, 1)
	go func() {
		result <- Run(ctx, Options{
			Addr:  "127.0.0.1:0",
			Ready: report,
			Initialize: func(context.Context) (Application, error) {
				return Application{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					close(started)
					<-release
					w.WriteHeader(http.StatusNoContent)
				})}, nil
			},
		})
		report.Close()
	}()
	line, err := bufio.NewReader(ready).ReadString('\n')
	addr, ok := strings.CutPrefix(strings.TrimSpace(line), "FOLIOLET_ADDR=")
	if err != nil || !ok {
		t.Fatalf("readiness = %q, error = %v", line, err)
	}

	request := make(chan error, 1)
	go func() {
		client := http.Client{Timeout: 5 * time.Second}
		response, err := client.Get("http://" + addr)
		if err == nil {
			response.Body.Close()
			if response.StatusCode != http.StatusNoContent {
				err = errors.New(response.Status)
			}
		}
		request <- err
	}()
	select {
	case <-started:
	case err := <-request:
		t.Fatalf("request did not reach the handler: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	close(release)
	if err := <-request; err != nil {
		t.Fatalf("in-flight request failed: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestRunServesThePreviewAddressSeparately(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ready, report := io.Pipe()
	defer ready.Close()
	respond := func(status int) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
	}
	result := make(chan error, 1)
	go func() {
		result <- Run(ctx, Options{
			Addr:        "127.0.0.1:0",
			PreviewAddr: "127.0.0.1:0",
			Ready:       report,
			Initialize: func(context.Context) (Application, error) {
				return Application{Handler: respond(http.StatusNoContent), Preview: respond(http.StatusAccepted)}, nil
			},
		})
		report.Close()
	}()

	lines := bufio.NewScanner(ready)
	var addresses []string
	for _, endpoint := range []struct {
		prefix string
		status int
	}{
		{"FOLIOLET_PREVIEW_ADDR=", http.StatusAccepted},
		{"FOLIOLET_ADDR=", http.StatusNoContent},
	} {
		lines.Scan()
		address, found := strings.CutPrefix(lines.Text(), endpoint.prefix)
		if !found {
			t.Fatalf("readiness line = %q, want prefix %q", lines.Text(), endpoint.prefix)
		}
		response, err := http.Get("http://" + address)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != endpoint.status {
			t.Errorf("%s = %d, want %d", lines.Text(), response.StatusCode, endpoint.status)
		}
		addresses = append(addresses, address)
	}
	cancel()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		if conn, err := net.Dial("tcp", address); err == nil {
			conn.Close()
			t.Errorf("%s accepts connections after shutdown", address)
		}
	}
}
