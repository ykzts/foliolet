package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/ykzts/foliolet/internal/delivery"
	"github.com/ykzts/foliolet/internal/management"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/server"
	"github.com/ykzts/foliolet/internal/store"
)

const usage = "Usage: foliolet serve --seed <path> [--addr <host:port>]"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "foliolet: %v\n", err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(stdout, usage)
		return err
	}
	if len(args) == 0 || args[0] != "serve" {
		return errors.New(usage)
	}

	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", "127.0.0.1:8080", "HTTP listen address")
	seedPath := flags.String("seed", "", "path to the seed directory")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = fmt.Fprintln(stdout, usage)
			return err
		}
		return fmt.Errorf("%w\n%s", err, usage)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q\n%s", flags.Arg(0), usage)
	}
	if *seedPath == "" || *addr == "" {
		return fmt.Errorf("--seed and --addr must have nonempty values\n%s", usage)
	}

	return server.Run(ctx, server.Options{
		Addr:  *addr,
		Ready: stdout,
		Initialize: func(ctx context.Context) (server.Application, error) {
			return initialize(ctx, *seedPath)
		},
	})
}

func initialize(ctx context.Context, seedPath string) (server.Application, error) {
	fixture, err := seed.Load(seedPath)
	if err != nil {
		return server.Application{}, err
	}
	database, err := store.Open(ctx, fixture)
	if err != nil {
		return server.Application{}, err
	}

	mux := http.NewServeMux()
	delivery.Register(mux, database, fixture.Environment)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := management.Handler(mux, database, fixture.Environment)
	return server.Application{Handler: handler, Close: database.Close}, nil
}
