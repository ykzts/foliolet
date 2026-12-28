// Foliolet is an independent local emulator for Contentful workflows. It serves
// content from a seed directory or a Contentful export file through local
// versions of the Contentful APIs.
//
// Usage:
//
//	foliolet serve (--seed <path> | --import <file>) [options]
//	foliolet serve --database <path> [options]
//	foliolet healthcheck [--addr <host:port>] [--timeout <duration>]
//	foliolet licenses
//
// The commands are:
//
//   - serve starts the emulator, by default on 127.0.0.1:8080. An existing
//     database file does not need the seed or export that created it.
//   - healthcheck exits with status 0 if a running instance is ready.
//   - licenses prints the third-party notices.
//
// Run foliolet --help for the options of serve. The [README] describes them, the
// seed format and the supported parts of the APIs.
//
// [README]: https://github.com/ykzts/foliolet#readme
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ykzts/foliolet/internal/control"
	"github.com/ykzts/foliolet/internal/delivery"
	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/management"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/server"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/webhook"
)

const defaultAddr = "127.0.0.1:8080"

// signingSecretEnv is not a command-line option, because other users can read
// the arguments of a process.
const signingSecretEnv = "FOLIOLET_WEBHOOK_SIGNING_SECRET"

const usage = `Usage: foliolet serve (--seed <path> | --import <file>) [--addr <host:port>]
                      [--preview-addr <host:port>]
                      [--asset-files <directory>] [--public-url <url>]
                      [--database <path> [--upgrade-database | --reset-database]]
                      [--webhooks <file>] [--allow-external-webhooks]
                      [--allow-external-controls] [--allow-host <name>]...
       foliolet serve --database <path> [options]
       foliolet healthcheck [--addr <host:port>] [--timeout <duration>]
       foliolet licenses

The second form of "serve" opens an existing database file without its seed. It
accepts the other options except --upgrade-database and --reset-database.

Set ` + signingSecretEnv + ` to sign the requests of "serve" to webhooks.`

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
	if len(args) > 0 && args[0] == "healthcheck" {
		return healthcheck(ctx, args[1:], stdout)
	}
	if len(args) == 0 || args[0] != "serve" {
		return errors.New(usage)
	}

	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", defaultAddr, "HTTP listen address")
	previewAddr := flags.String("preview-addr", "", "additional HTTP listen address that serves drafts through the Preview API")
	seedPath := flags.String("seed", "", "path to the seed directory")
	importFile := flags.String("import", "", "path to a Contentful export JSON file")
	assetFiles := flags.String("asset-files", "", "directory of the local asset files (default: files in the seed directory), or of the files that contentful-export downloaded")
	var publicURL string
	flags.Func("public-url", "address in the URLs of local asset files instead of the request's Host", func(value string) (err error) {
		publicURL, err = parsePublicURL(value)
		return err
	})
	databasePath := flags.String("database", "", "path to a SQLite file that keeps state across restarts")
	upgradeDatabase := flags.Bool("upgrade-database", false, "convert a database file with an earlier schema version and keep its contents")
	resetDatabase := flags.Bool("reset-database", false, "replace the contents of the database file with the seed")
	webhookFile := flags.String("webhooks", "", "JSON file of webhook subscriptions")
	allowExternal := flags.Bool("allow-external-webhooks", false, "allow webhooks outside loopback")
	allowExternalControls := flags.Bool("allow-external-controls", false, "allow test controls from clients outside loopback")
	var allowedHosts []string
	flags.Func("allow-host", "additional Host name accepted by the Management API, the Preview API, and external test controls", func(name string) error {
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
	withoutSeed := !set["seed"] && !set["import"]
	if !withoutSeed && *seedPath == "" && *importFile == "" {
		return fmt.Errorf("--seed or --import must have a nonempty value\n%s", usage)
	}
	if set["asset-files"] && *assetFiles == "" {
		return fmt.Errorf("--asset-files must have a nonempty value\n%s", usage)
	}
	if *assetFiles == "" && *seedPath != "" {
		*assetFiles = filepath.Join(*seedPath, "files")
	}
	if *addr == "" {
		return fmt.Errorf("--addr must have a nonempty value\n%s", usage)
	}
	if set["preview-addr"] && *previewAddr == "" {
		return fmt.Errorf("--preview-addr must have a nonempty value\n%s", usage)
	}
	if set["database"] && *databasePath == "" {
		return fmt.Errorf("--database must have a nonempty value\n%s", usage)
	}
	if withoutSeed && *databasePath == "" {
		return fmt.Errorf("--seed or --import is required without an existing --database file\n%s", usage)
	}
	if *upgradeDatabase && *resetDatabase {
		return fmt.Errorf("--upgrade-database and --reset-database cannot be used together\n%s", usage)
	}
	if *upgradeDatabase && *databasePath == "" {
		return fmt.Errorf("--upgrade-database requires --database\n%s", usage)
	}
	if *resetDatabase && *databasePath == "" {
		return fmt.Errorf("--reset-database requires --database\n%s", usage)
	}
	if withoutSeed && *upgradeDatabase {
		return fmt.Errorf("--upgrade-database requires --seed or --import\n%s", usage)
	}
	if withoutSeed && *resetDatabase {
		return fmt.Errorf("--reset-database requires --seed or --import\n%s", usage)
	}

	var webhooks []seed.Webhook
	if *webhookFile != "" {
		var err error
		webhooks, err = webhook.Load(*webhookFile, *allowExternal)
		if err != nil {
			return err
		}
	}

	signingSecret, err := loadSigningSecret()
	if err != nil {
		return err
	}

	return server.Run(ctx, server.Options{
		Addr:        *addr,
		PreviewAddr: *previewAddr,
		Ready:       stdout,
		Initialize: func(ctx context.Context) (server.Application, error) {
			instance := instance{
				allowExternalWebhooks: *allowExternal, allowExternalControls: *allowExternalControls,
				allowedHosts: allowedHosts, stderr: stderr,
			}
			var err error
			if withoutSeed {
				err = instance.openExisting(ctx, *databasePath, *assetFiles, publicURL, webhooks, signingSecret)
			} else {
				if instance.startup, err = loadFixture(*seedPath, *importFile, *assetFiles, stderr); err != nil {
					return server.Application{}, err
				}
				instance.startup.Webhooks, instance.startup.SigningSecret = webhooks, signingSecret
				err = instance.open(ctx, *databasePath, *assetFiles, publicURL, store.FileOptions{Reset: *resetDatabase, Upgrade: *upgradeDatabase})
			}
			if err != nil {
				return server.Application{}, err
			}
			return instance.application(ctx), nil
		},
	})
}

// loadSigningSecret returns nil if the variable is not set. An empty variable is
// an error, because a missing value would otherwise turn signatures off.
func loadSigningSecret() (*seed.SigningSecret, error) {
	value, found := os.LookupEnv(signingSecretEnv)
	if !found {
		return nil, nil
	}
	if err := webhook.CheckSigningSecret(value); err != nil {
		return nil, fmt.Errorf("%s %w", signingSecretEnv, err)
	}
	created := time.Unix(0, 0).UTC()
	return &seed.SigningSecret{Value: value, Version: 1, CreatedAt: created, UpdatedAt: created}, nil
}

// parsePublicURL returns a URL that ends with the host and port.
func parsePublicURL(value string) (string, error) {
	address, err := url.Parse(value)
	if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.Hostname() == "" ||
		*address != (url.URL{Scheme: address.Scheme, Host: address.Host, Path: address.Path}) || strings.Trim(address.Path, "/") != "" {
		return "", errors.New("expected an http or https URL with only a host and an optional port")
	}
	return address.Scheme + "://" + address.Host, nil
}

func report(stderr io.Writer, warnings []string) {
	for _, warning := range warnings {
		fmt.Fprintf(stderr, "foliolet: warning: %s\n", warning)
	}
}

func loadFixture(seedPath, importFile, assetFiles string, stderr io.Writer) (*seed.Seed, error) {
	if importFile == "" {
		fixture, warnings, err := seed.Load(seedPath)
		report(stderr, warnings)
		return fixture, err
	}
	var checkDownload func(name string) error
	if assetFiles != "" {
		root, err := files.OpenRoot(assetFiles)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		checkDownload = func(name string) error { return files.CheckDownload(root.FS(), name) }
	}
	fixture, warnings, err := seed.LoadExport(importFile, checkDownload)
	report(stderr, warnings)
	return fixture, err
}

// instance is the state behind the HTTP handlers of one process.
type instance struct {
	database *store.Store
	library  *files.Library
	// model has the scope, locales, and content types that the APIs serve.
	model *seed.Seed
	// startup is what a reset restores. It is nil without a seed.
	startup *seed.Seed

	allowExternalWebhooks bool
	allowExternalControls bool
	allowedHosts          []string
	stderr                io.Writer
}

// open prepares the files and the database for the startup seed.
func (instance *instance) open(ctx context.Context, databasePath, assetFiles, publicURL string, options store.FileOptions) error {
	library, err := files.Open(assetFiles, instance.startup.Files, publicURL)
	if err != nil {
		return err
	}
	var database *store.Store
	if databasePath == "" {
		database, err = store.Open(ctx, instance.startup)
	} else {
		database, err = store.OpenFile(ctx, databasePath, options, instance.startup)
	}
	if err != nil {
		return errors.Join(err, library.Close())
	}
	instance.model, instance.library, instance.database = instance.startup, library, database
	return nil
}

// openExisting takes everything that a seed would provide from the database.
func (instance *instance) openExisting(ctx context.Context, databasePath, assetFiles, publicURL string, webhooks []seed.Webhook, secret *seed.SigningSecret) error {
	database, stored, err := store.OpenExistingFile(ctx, databasePath, webhooks, secret)
	if err != nil {
		return err
	}
	library, warnings, err := files.OpenExisting(assetFiles, stored.Files, publicURL)
	if err != nil {
		return errors.Join(err, database.Close())
	}
	report(instance.stderr, warnings)
	instance.model, instance.library, instance.database = stored, library, database
	return nil
}

func (instance *instance) application(ctx context.Context) server.Application {
	database, library, model := instance.database, instance.library, instance.model
	mux := http.NewServeMux()
	library.Register(mux)
	delivery.Register(mux, database, library, model.Environment)
	delivery.RegisterGraphQL(mux, database, library, model)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := management.Handler(mux, database, library, model.Environment, instance.allowExternalWebhooks, instance.allowedHosts...)
	dispatcher := webhook.Start(ctx, database, instance.stderr)
	scope := store.Scope{Space: model.Space, Environment: model.Environment}
	return server.Application{
		Handler: control.Handler(handler, database, scope, instance.startup, dispatcher, instance.allowExternalControls, instance.allowedHosts...),
		Preview: delivery.PreviewHandler(database, library, model, instance.allowedHosts...),
		Close: func() error {
			dispatcher.Close()
			return errors.Join(database.Close(), library.Close())
		},
	}
}
