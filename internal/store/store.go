// Package store owns the SQLite state of one Foliolet instance.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE catalogs (
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	locales TEXT NOT NULL,
	seed_digest TEXT NOT NULL,
	sync_key TEXT NOT NULL,
	PRIMARY KEY (space, environment)
) STRICT, WITHOUT ROWID;

CREATE TABLE content_types (
	position INTEGER PRIMARY KEY,
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	id TEXT NOT NULL,
	draft TEXT NOT NULL,
	published TEXT,
	version INTEGER NOT NULL CHECK (version >= 1),
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	published_version INTEGER,
	published_counter INTEGER NOT NULL,
	first_published_at TEXT,
	published_at TEXT,
	UNIQUE (space, environment, id),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment),
	CHECK ((published_counter = 0) = (first_published_at IS NULL)),
	CHECK ((published IS NULL AND published_version IS NULL AND published_at IS NULL) OR
		(published IS NOT NULL AND published_version IS NOT NULL AND published_at IS NOT NULL AND
			first_published_at IS NOT NULL))
) STRICT;

CREATE TABLE resources (
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('Entry', 'Asset')),
	id TEXT NOT NULL,
	content_type TEXT NOT NULL,
	draft TEXT NOT NULL,
	published TEXT,
	version INTEGER NOT NULL CHECK (version >= 1),
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	published_version INTEGER,
	published_counter INTEGER NOT NULL,
 revision INTEGER NOT NULL,
	first_published_at TEXT,
	published_at TEXT,
	PRIMARY KEY (space, environment, kind, id),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment),
	CHECK ((published_counter = 0 AND revision = 0 AND first_published_at IS NULL) OR
  (published_counter > 0 AND revision > 0 AND first_published_at IS NOT NULL)),
 CHECK ((published IS NULL AND published_version IS NULL AND published_at IS NULL) OR
  (published IS NOT NULL AND published_version IS NOT NULL AND published_at IS NOT NULL AND
   first_published_at IS NOT NULL))
) STRICT, WITHOUT ROWID;

CREATE TABLE changes (
	sequence INTEGER PRIMARY KEY AUTOINCREMENT,
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('Entry', 'Asset')),
	id TEXT NOT NULL,
	content_type TEXT NOT NULL,
	revision INTEGER NOT NULL,
	first_published_at TEXT NOT NULL,
	deleted_at TEXT,
	UNIQUE (space, environment, kind, id),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment)
) STRICT;

CREATE TABLE webhooks (
	position INTEGER PRIMARY KEY,
	space TEXT NOT NULL,
	id TEXT NOT NULL,
	definition TEXT NOT NULL CHECK (json_valid(definition)),
	UNIQUE (space, id)
) STRICT;

CREATE TABLE events (
	sequence INTEGER PRIMARY KEY AUTOINCREMENT,
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('Entry', 'Asset')),
	resource_id TEXT NOT NULL,
	topic TEXT NOT NULL CHECK (topic <> ''),
	payload TEXT NOT NULL CHECK (json_valid(payload)),
	targets TEXT NOT NULL CHECK (json_valid(targets)),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment)
) STRICT;

CREATE TABLE deliveries (
	sequence INTEGER NOT NULL,
	webhook_id TEXT NOT NULL,
	attempt INTEGER NOT NULL CHECK (attempt >= 1),
	duplicate INTEGER NOT NULL CHECK (duplicate IN (0, 1)),
	outcome TEXT NOT NULL CHECK (outcome IN ('success', 'failed', 'timeout')),
	http_status INTEGER NOT NULL,
	scheduled INTEGER NOT NULL CHECK (scheduled IN (0, 1)),
	PRIMARY KEY (sequence, webhook_id, attempt),
	FOREIGN KEY (sequence) REFERENCES events (sequence)
) STRICT, WITHOUT ROWID;
`

// memorySchema belongs to the connection. SQLite keeps it apart from the main
// database, and the temp_store option keeps it off the disk, so a database file
// never contains the secret.
const memorySchema = `
CREATE TEMP TABLE signing_secrets (
	space TEXT NOT NULL PRIMARY KEY,
	secret TEXT NOT NULL CHECK (json_valid(secret))
) STRICT, WITHOUT ROWID;
`

type Scope struct {
	Space       string
	Environment string
}

type Kind string

const (
	Entry Kind = "Entry"
	Asset Kind = "Asset"
)

type Key struct {
	Scope
	Kind Kind
	ID   string
}

// Catalog holds the locales and the activated content types, which apply to
// entries. The drafts of content types are only available from ContentTypes.
type Catalog struct {
	Locales      []seed.Locale
	ContentTypes []seed.ContentType
}

type Store struct {
	db          *sql.DB
	file        bool
	eventReady  chan struct{}
	eventPrefix string
}

type Tx struct {
	ctx           context.Context
	sql           *sql.Tx
	file          bool
	eventSequence int64
}

// Open creates an isolated database with all supplied seed data imported in one
// transaction. SQLite's private in-memory database belongs to one connection.
func Open(ctx context.Context, fixtures ...*seed.Seed) (*Store, error) {
	return open(ctx, ":memory:?_pragma=foreign_keys(1)&_pragma=temp_store(memory)", false, func(tx *Tx) error {
		return tx.bootstrap(fixtures)
	})
}

func open(ctx context.Context, dsn string, file bool, prepare func(*Tx) error) (*Store, error) {
	return openSQLite(dsn, file, func(store *Store) error {
		return store.initialize(ctx, prepare)
	})
}

func openSQLite(dsn string, file bool, initialize func(*Store) error) (*Store, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	store := &Store{db: db, file: file, eventReady: make(chan struct{}, 1), eventPrefix: rand.Text()}
	if err := initialize(store); err != nil {
		return nil, errors.Join(err, store.Close())
	}
	return store, nil
}

func (store *Store) initialize(ctx context.Context, prepare func(*Tx) error) error {
	return store.Transact(ctx, func(tx *Tx) error {
		if _, err := tx.sql.ExecContext(tx.ctx, memorySchema); err != nil {
			return fmt.Errorf("create SQLite memory schema: %w", err)
		}
		return prepare(tx)
	})
}

func (tx *Tx) bootstrap(fixtures []*seed.Seed) error {
	if _, err := tx.sql.ExecContext(tx.ctx, schema); err != nil {
		return fmt.Errorf("create SQLite schema: %w", err)
	}
	if err := tx.ensureResourceTags(); err != nil {
		return err
	}
	for _, fixture := range fixtures {
		if err := tx.importSeed(fixture); err != nil {
			return err
		}
	}
	return tx.restoreWebhooks(fixtures)
}

func (store *Store) Close() error {
	return store.db.Close()
}

// Transact gives reads, resource writes, and queued events a single transaction.
// Returning an error from work rolls back every write made by that callback.
//
// Cancellation is only observed before the transaction starts. The driver can
// discard an interrupted connection, which would release the lock on a file.
func (store *Store) Transact(ctx context.Context, work func(*Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin SQLite transaction: %w", err)
	}
	defer tx.Rollback()
	wrapped := &Tx{ctx: ctx, sql: tx, file: store.file}
	if err := work(wrapped); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit SQLite transaction: %w", err)
	}
	if wrapped.eventSequence != 0 {
		select {
		case store.eventReady <- struct{}{}:
		default:
		}
	}
	return nil
}

// Ping reads the catalog of a scope. While another transaction holds the
// connection, it waits until ctx ends. The read itself is not canceled, because
// the driver can discard an interrupted connection and its database.
func (store *Store) Ping(ctx context.Context, scope Scope) error {
	conn, err := store.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("wait for the SQLite connection: %w", err)
	}
	defer conn.Close()
	var found int
	if err := conn.QueryRowContext(context.WithoutCancel(ctx), `
		SELECT 1 FROM catalogs WHERE space = ? AND environment = ?`, scope.Space, scope.Environment).Scan(&found); err != nil {
		return fmt.Errorf("read catalog %q/%q: %w", scope.Space, scope.Environment, err)
	}
	return nil
}

func (tx *Tx) importSeed(data *seed.Seed) error {
	if data == nil {
		return errors.New("import SQLite seed: missing fixture")
	}
	scope := Scope{Space: data.Space, Environment: data.Environment}
	locales, err := json.Marshal(data.Locales)
	if err != nil {
		return fmt.Errorf("encode seed locales: %w", err)
	}
	// Only OpenFile compares the digest. It is expensive for large seeds, so
	// in-memory databases store an empty one.
	var digest string
	if tx.file {
		if digest, err = seedDigest(data); err != nil {
			return err
		}
	}
	if _, err := tx.sql.ExecContext(tx.ctx, `
		INSERT INTO catalogs (space, environment, locales, seed_digest, sync_key)
		VALUES (?, ?, ?, ?, ?)`, scope.Space, scope.Environment, string(locales), digest, rand.Text()); err != nil {
		return fmt.Errorf("import catalog %q/%q: %w", scope.Space, scope.Environment, err)
	}
	if err := tx.importContentTypes(data); err != nil {
		return err
	}
	for _, group := range []struct {
		kind      Kind
		resources []seed.Resource
	}{
		{Entry, data.Entries},
		{Asset, data.Assets},
	} {
		for _, resource := range group.resources {
			if err := tx.save(insertResource, scope, group.kind, resource); err != nil {
				return fmt.Errorf("import SQLite seed: %w", err)
			}
		}
	}
	return tx.recordPublished(scope)
}

func (tx *Tx) Catalog(scope Scope) (Catalog, error) {
	var locales string
	err := tx.sql.QueryRowContext(tx.ctx, `
		SELECT locales FROM catalogs
		WHERE space = ? AND environment = ?`, scope.Space, scope.Environment).Scan(&locales)
	if err != nil {
		return Catalog{}, fmt.Errorf("read catalog %q/%q: %w", scope.Space, scope.Environment, err)
	}
	var catalog Catalog
	if err := json.Unmarshal([]byte(locales), &catalog.Locales); err != nil {
		return Catalog{}, fmt.Errorf("decode stored locales: %w", err)
	}
	catalog.ContentTypes, err = tx.activatedContentTypes(scope)
	return catalog, err
}

// Enqueue records the event payload in the same transaction as the resource
// write. Events keep their resource IDs even when the resource is deleted, and
// their targets even when those webhooks change afterwards.
func (tx *Tx) Enqueue(key Key, topic string, payload json.RawMessage, targets ...seed.Webhook) (int64, error) {
	recipients, err := json.Marshal(targets)
	if err != nil {
		return 0, fmt.Errorf("encode %s event targets for %q: %w", key.Kind, key.ID, err)
	}
	result, err := tx.sql.ExecContext(tx.ctx, `
		INSERT INTO events (space, environment, kind, resource_id, topic, payload, targets)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		key.Space, key.Environment, key.Kind, key.ID, topic, string(payload), string(recipients))
	if err != nil {
		return 0, fmt.Errorf("enqueue %s event for %q: %w", key.Kind, key.ID, err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read enqueued event ID: %w", err)
	}
	tx.eventSequence = id
	return id, nil
}
