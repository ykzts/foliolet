// Package server starts the Foliolet HTTP server after its application is initialized.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// Application is an initialized handler and its optional resource cleanup.
type Application struct {
	Handler http.Handler
	Close   func() error
}

// Options configures one server instance.
type Options struct {
	Addr       string
	Initialize func(context.Context) (Application, error)
	Ready      io.Writer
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
	if app.Handler == nil {
		return errors.New("initialize application: missing HTTP handler")
	}

	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp", options.Addr)
	if err != nil {
		return fmt.Errorf("listen on %q: %w", options.Addr, err)
	}
	defer listener.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(options.Ready, "FOLIOLET_ADDR=%s\n", listener.Addr()); err != nil {
		return fmt.Errorf("report readiness: %w", err)
	}

	httpServer := &http.Server{
		Handler:           app.Handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	serveResult := make(chan error, 1)
	go func() {
		serveResult <- httpServer.Serve(listener)
	}()

	select {
	case err := <-serveResult:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			_ = httpServer.Close()
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		if err := <-serveResult; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", err)
		}
		return nil
	}
}
