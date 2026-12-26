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

	"github.com/ykzts/foliolet/internal/server"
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
		Initialize: func(context.Context) (server.Application, error) {
			return initialize(*seedPath)
		},
	})
}

func initialize(seedPath string) (server.Application, error) {
	dir, err := os.Open(seedPath)
	if err != nil {
		return server.Application{}, fmt.Errorf("open seed: %w", err)
	}
	defer dir.Close()
	if _, err := dir.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return server.Application{}, fmt.Errorf("read seed directory: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return server.Application{Handler: mux}, nil
}
