// Package server starts the Foliolet HTTP server after its application is initialized.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Application is an initialized handler and its optional resource cleanup.
// Preview serves the preview address and is required if there is one.
type Application struct {
	Handler http.Handler
	Preview http.Handler
	Close   func() error
}

// Options configures one server instance. An empty preview address disables
// the second listener.
type Options struct {
	Addr        string
	PreviewAddr string
	Initialize  func(context.Context) (Application, error)
	Ready       io.Writer
}

// Run serves until the context is canceled or the HTTP server fails.
func Run(ctx context.Context, options Options) (err error) {
	app, err := options.Initialize(ctx)
	if err != nil {
		return fmt.Errorf("initialize application: %w", err)
	}
	if app.Close != nil {
		defer func() {
			if closeErr := app.Close(); closeErr != nil {
				err = errors.Join(err, fmt.Errorf("close application: %w", closeErr))
			}
		}()
	}
	if app.Handler == nil || (options.PreviewAddr != "" && app.Preview == nil) {
		return errors.New("initialize application: missing HTTP handler")
	}

	// Clients can wait for FOLIOLET_ADDR, so its line comes last.
	endpoints := []endpoint{{variable: "FOLIOLET_ADDR", addr: options.Addr, handler: app.Handler}}
	if options.PreviewAddr != "" {
		preview := endpoint{variable: "FOLIOLET_PREVIEW_ADDR", addr: options.PreviewAddr, handler: app.Preview}
		endpoints = append([]endpoint{preview}, endpoints...)
	}
	var config net.ListenConfig
	var ready strings.Builder
	listeners := make([]net.Listener, 0, len(endpoints))
	for _, endpoint := range endpoints {
		listener, err := config.Listen(ctx, "tcp", endpoint.addr)
		if err != nil {
			return fmt.Errorf("listen on %q: %w", endpoint.addr, err)
		}
		defer listener.Close()
		listeners = append(listeners, listener)
		fmt.Fprintf(&ready, "%s=%s\n", endpoint.variable, listener.Addr())
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := io.WriteString(options.Ready, ready.String()); err != nil {
		return fmt.Errorf("report readiness: %w", err)
	}

	servers := make([]*http.Server, 0, len(endpoints))
	serveResult := make(chan error, len(endpoints))
	for i, endpoint := range endpoints {
		httpServer := &http.Server{
			Handler:           endpoint.handler,
			ReadHeaderTimeout: 5 * time.Second,
		}
		servers = append(servers, httpServer)
		go func() {
			serveResult <- httpServer.Serve(listeners[i])
		}()
	}

	select {
	case err := <-serveResult:
		for _, httpServer := range servers {
			_ = httpServer.Close()
		}
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		if err := shutDown(servers); err != nil {
			return err
		}
		for range servers {
			if err := <-serveResult; !errors.Is(err, http.ErrServerClosed) {
				return fmt.Errorf("serve HTTP: %w", err)
			}
		}
		return nil
	}
}

type endpoint struct {
	variable string
	addr     string
	handler  http.Handler
}

// shutDown stops all servers at the same time and waits for their requests.
func shutDown(servers []*http.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results := make(chan error, len(servers))
	for _, httpServer := range servers {
		go func() {
			err := httpServer.Shutdown(ctx)
			if err != nil {
				_ = httpServer.Close()
				err = fmt.Errorf("shut down HTTP server: %w", err)
			}
			results <- err
		}()
	}
	var err error
	for range servers {
		err = errors.Join(err, <-results)
	}
	return err
}
