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
	"strings"
	"syscall"

	"github.com/ykzts/foliolet/internal/control"
	"github.com/ykzts/foliolet/internal/delivery"
	"github.com/ykzts/foliolet/internal/management"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/server"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/webhook"
)

const usage = `Usage: foliolet serve (--seed <path> | --import <file>) [--addr <host:port>]
                      [--database <path> [--reset-database]] [--webhooks <file>] [--allow-external-webhooks]
                      [--allow-external-controls] [--allow-host <name>]...
       foliolet licenses`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "foliolet: %v\n", err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(stdout, usage)
		return err
	}
	if len(args) == 1 && args[0] == "licenses" {
		_, err := io.WriteString(stdout, thirdPartyNotices)
		return err
	}
	if len(args) == 0 || args[0] != "serve" {
		return errors.New(usage)
	}

	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", "127.0.0.1:8080", "HTTP listen address")
	seedPath := flags.String("seed", "", "path to the seed directory")
	importFile := flags.String("import", "", "path to a Contentful export JSON file")
	databasePath := flags.String("database", "", "path to a SQLite file that keeps state across restarts")
	resetDatabase := flags.Bool("reset-database", false, "replace the contents of the database file with the seed")
	webhookFile := flags.String("webhooks", "", "JSON file of webhook subscriptions")
	allowExternal := flags.Bool("allow-external-webhooks", false, "allow webhooks outside loopback")
	allowExternalControls := flags.Bool("allow-external-controls", false, "allow test controls from clients outside loopback")
	var allowedHosts []string
	flags.Func("allow-host", "additional Host name accepted by the Management API and external test controls", func(name string) error {
		if name == "" || strings.ContainsAny(name, ":/*") {
			return errors.New("expected a host name without a scheme, port, or wildcard")
		}
		allowedHosts = append(allowedHosts, name)
		return nil
	})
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
	set := make(map[string]bool)
	flags.Visit(func(option *flag.Flag) { set[option.Name] = true })
	if set["seed"] && set["import"] {
		return fmt.Errorf("--seed and --import cannot be used together\n%s", usage)
	}
	if *seedPath == "" && *importFile == "" {
		return fmt.Errorf("--seed or --import must have a nonempty value\n%s", usage)
	}
	if *addr == "" {
		return fmt.Errorf("--addr must have a nonempty value\n%s", usage)
	}
	if set["database"] && *databasePath == "" {
		return fmt.Errorf("--database must have a nonempty value\n%s", usage)
	}
	if *resetDatabase && *databasePath == "" {
		return fmt.Errorf("--reset-database requires --database\n%s", usage)
	}

	var webhooks []seed.Webhook
	if *webhookFile != "" {
		var err error
		webhooks, err = webhook.Load(*webhookFile, *allowExternal)
		if err != nil {
			return err
		}
	}

	return server.Run(ctx, server.Options{
		Addr:  *addr,
		Ready: stdout,
		Initialize: func(ctx context.Context) (server.Application, error) {
			fixture, err := loadFixture(*seedPath, *importFile, stderr)
			if err != nil {
				return server.Application{}, err
			}
			fixture.Webhooks = webhooks
			database, err := openStore(ctx, *databasePath, *resetDatabase, fixture)
			if err != nil {
				return server.Application{}, err
			}
			return initialize(ctx, database, fixture, *allowExternal, *allowExternalControls, allowedHosts, stderr), nil
		},
	})
}

func loadFixture(seedPath, importFile string, stderr io.Writer) (*seed.Seed, error) {
	if importFile == "" {
		return seed.Load(seedPath)
	}
	fixture, warnings, err := seed.LoadExport(importFile)
	for _, warning := range warnings {
		fmt.Fprintf(stderr, "foliolet: warning: %s\n", warning)
	}
	return fixture, err
}

func openStore(ctx context.Context, path string, reset bool, fixture *seed.Seed) (*store.Store, error) {
	if path == "" {
		return store.Open(ctx, fixture)
	}
	return store.OpenFile(ctx, path, reset, fixture)
}

func initialize(ctx context.Context, database *store.Store, fixture *seed.Seed, allowExternalWebhooks, allowExternalControls bool, allowedHosts []string, stderr io.Writer) server.Application {
	mux := http.NewServeMux()
	delivery.Register(mux, database, fixture.Environment)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := management.Handler(mux, database, fixture.Environment, allowExternalWebhooks, allowedHosts...)
	dispatcher := webhook.Start(ctx, database, stderr)
	return server.Application{
		Handler: control.Handler(handler, database, fixture, dispatcher, allowExternalControls, allowedHosts...),
		Close: func() error {
			dispatcher.Close()
			return database.Close()
		},
	}
}
