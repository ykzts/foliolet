package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestUpgradeKeepsResourcesAndStartsSynchronization(t *testing.T) {
	fixture := loadUpgradeSeed(t)
	fixture.Webhooks = []seed.Webhook{{ID: "current", Name: "current"}}
	scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
	path := writeReleasedFile(t, "v0.1.2", "")
	stored := readTable(t, path, "resources")
	if len(stored) != 7 || len(readTable(t, path, "events")) == 0 || len(readTable(t, path, "deliveries")) == 0 {
		t.Fatal("expected resources, events, and deliveries in the original file")
	}

	db := openUpgraded(t, path, fixture)
	key, latest, changes := readChanges(t, db, scope)
	published := []string{"Asset:edited-image", "Entry:created", "Entry:edited", "Entry:untouched"}
	if key == "" || latest == 0 || !reflect.DeepEqual(changeNames(changes), published) {
		t.Errorf("expected the published view, got key %q and changes %+v up to %d", key, changes, latest)
	}
	var edited seed.Resource
	if err := db.Transact(t.Context(), func(tx *Tx) (err error) {
		if edited, err = tx.Get(Key{Scope: scope, Kind: Entry, ID: "edited"}); err != nil {
			return err
		}
		webhooks, err := tx.Webhooks(scope.Space)
		if len(webhooks) != 1 || webhooks[0].ID != "current" {
			t.Errorf("expected only the configured webhook, got %+v", webhooks)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if string(edited.Draft["title"]["en-US"]) != `"Unpublished edit"` ||
		string(edited.Published.Fields["title"]["en-US"]) != `"Published locally"` ||
		edited.Version != 5 || edited.Published.PublishedVersion != 3 || edited.History.Counter != 2 || edited.History.Revision != 2 {
		t.Errorf("unexpected upgraded entry %+v", edited)
	}
	if _, err := db.NextEvent(t.Context(), 0); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("expected no events after the upgrade, got %v", err)
	}
	closeStore(t, db)
	if upgraded := readTable(t, path, "resources"); !reflect.DeepEqual(upgraded, stored) {
		t.Errorf("the upgrade changed the resources from %v to %v", stored, upgraded)
	}

	db = openFile(t, path, false, fixture)
	if gotKey, _, got := readChanges(t, db, scope); gotKey != key || !reflect.DeepEqual(got, changes) {
		t.Errorf("reopening changed the synchronization state to %q and %+v", gotKey, got)
	}

	edited.Published = nil
	edited.UpdatedAt = time.Unix(2000000000, 0).UTC()
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		if err := tx.SavePublication(scope, Entry, edited); err != nil {
			return err
		}
		delta, err := tx.Changes(scope, ChangeFilter{Published: true, Deleted: true}, latest, latest+100, 100)
		if len(delta) != 1 || delta[0].ID != edited.ID || !delta[0].DeletedAt.Equal(edited.UpdatedAt) {
			t.Errorf("expected only the deletion after the upgrade, got %+v", delta)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	closeStore(t, db)
}

func TestUpgradeKeepsSynchronizationState(t *testing.T) {
	fixture := loadUpgradeSeed(t)
	scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
	path := writeReleasedFile(t, "v0.1.4", "")
	resources, changes := readTable(t, path, "resources"), readTable(t, path, "changes")
	keys := readTable(t, path, "(SELECT sync_key FROM catalogs)")

	db := openUpgraded(t, path, fixture)
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		catalog, err := tx.Catalog(scope)
		if !reflect.DeepEqual(catalog, Catalog{Locales: fixture.Locales, ContentTypes: fixture.ContentTypes}) {
			t.Errorf("unexpected upgraded catalog %+v", catalog)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	closeStore(t, db)
	for table, want := range map[string][]string{
		"resources": resources, "changes": changes, "(SELECT sync_key FROM catalogs)": keys,
	} {
		if got := readTable(t, path, table); len(got) == 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("the upgrade changed %s from %v to %v", table, want, got)
		}
	}
	closeStore(t, openFile(t, path, false, fixture))
}

// The upgrade cannot leave out the default of a new column. Everything else has
// to match, so that later versions can treat both kinds of files alike.
func TestUpgradedSchemaMatchesNewFile(t *testing.T) {
	fixture := loadUpgradeSeed(t)
	created := filepath.Join(t.TempDir(), "new.db")
	closeStore(t, openFile(t, created, false, fixture))

	const columns = `(SELECT tables.name AS "table", columns.cid, columns.name, columns.type, columns."notnull", columns.pk
		FROM pragma_table_list AS tables, pragma_table_info(tables.name) AS columns ORDER BY 1, 2)`
	const constraints = `(SELECT tables.name AS "table", tables.wr, tables.strict, keys."from", keys."table", keys."to", indexes.name, indexes."unique"
		FROM pragma_table_list AS tables LEFT JOIN pragma_foreign_key_list(tables.name) AS keys
			LEFT JOIN pragma_index_list(tables.name) AS indexes ORDER BY 1, 4, 7)`
	for _, release := range []string{"v0.1.2", "v0.1.4"} {
		upgraded := writeReleasedFile(t, release, "")
		closeStore(t, openUpgraded(t, upgraded, fixture))
		for _, table := range []string{
			columns, constraints, "content_types",
			"pragma_application_id", "pragma_user_version", "pragma_foreign_key_check", "pragma_integrity_check",
		} {
			if got, want := readTable(t, upgraded, table), readTable(t, created, table); !reflect.DeepEqual(got, want) {
				t.Errorf("%s of %s:\ngot  %v\nwant %v", table, release, got, want)
			}
		}
	}
}

func TestMigrationBackupKeepsOriginalDatabase(t *testing.T) {
	fixture := loadUpgradeSeed(t)
	for _, journal := range []string{"delete", "wal"} {
		t.Run(journal, func(t *testing.T) {
			path := writeReleasedFile(t, "v0.1.2", "PRAGMA journal_mode = "+journal)
			tables := []string{"pragma_application_id", "pragma_user_version", "pragma_integrity_check",
				"catalogs", "resources", "events", "deliveries"}
			original := make(map[string][]string)
			for _, table := range tables {
				original[table] = readTable(t, path, table)
			}
			options := FileOptions{
				OnBackup: func(backup string) {
					if filepath.Dir(backup) != filepath.Dir(path) {
						t.Errorf("backup is outside the database directory: %s", backup)
					}
					for _, table := range tables {
						if got := readTable(t, backup, table); !reflect.DeepEqual(got, original[table]) {
							t.Errorf("backup changed %s from %v to %v", table, original[table], got)
						}
					}
					other, _, err := OpenExistingFile(t.Context(), path, nil, nil)
					if other != nil {
						closeStore(t, other)
					}
					if err == nil || !strings.Contains(err.Error(), "in use by another process") {
						t.Errorf("the database must stay locked while making the backup, got %v", err)
					}
				},
			}
			for range 2 {
				db, err := OpenFile(t.Context(), path, options, fixture)
				if err != nil {
					t.Fatal(err)
				}
				closeStore(t, db)
			}
			backups, err := filepath.Glob(path + ".backup-*")
			if err != nil || len(backups) != 1 {
				t.Fatalf("expected one backup after two starts, got %v (%v)", backups, err)
			}
		})
	}
}

func TestRejectedUpgradeLeavesTheFileUnchanged(t *testing.T) {
	fixture := loadUpgradeSeed(t)
	changed := loadUpgradeSeed(t)
	changed.Entries[0].Draft["title"]["en-US"] = json.RawMessage(`"Another seed"`)
	moved := *fixture
	moved.Environment = "preview"

	for _, tc := range []struct {
		name       string
		release    string
		alter      string
		fixtures   []*seed.Seed
		diagnostic string
	}{
		{"seed content", "v0.1.2", "", []*seed.Seed{changed}, `different seed for space "fixtures" and environment "main"`},
		{"seed scope", "v0.1.2", "", []*seed.Seed{&moved}, "different seed"},
		{"additional seed", "v0.1.2", "", []*seed.Seed{fixture, &moved}, "does not contain every seed"},
		{"earlier version", "v0.1.2", "PRAGMA user_version = 1", []*seed.Seed{fixture}, "schema version 1"},
		{"later version", "v0.1.2", "PRAGMA user_version = 99", []*seed.Seed{fixture}, "schema version 99"},
		{"application", "v0.1.2", "PRAGMA application_id = 1", []*seed.Seed{fixture}, "not a Foliolet database"},
		{"failure during the upgrade", "v0.1.2", "CREATE TABLE changes (id)", []*seed.Seed{fixture}, "upgrade SQLite schema"},
		{"failure after the upgrade", "v0.1.2", "DROP TABLE webhooks", []*seed.Seed{fixture}, "clear webhooks"},
		{"schema 3 seed content", "v0.1.4", "", []*seed.Seed{changed}, "different seed"},
		{"failure during the upgrade of schema 3", "v0.1.4", "CREATE TABLE content_types (id)", []*seed.Seed{fixture}, "upgrade SQLite schema"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeReleasedFile(t, tc.release, tc.alter)
			checkRejected(t, path, FileOptions{}, tc.diagnostic, tc.fixtures...)
		})
	}

	t.Run("in use", func(t *testing.T) {
		path := writeReleasedFile(t, "v0.1.2", "")
		dsn, err := fileDSN(path, "rw")
		if err != nil {
			t.Fatal(err)
		}
		other, err := open(t.Context(), dsn, true, func(*Tx) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		checkRejected(t, path, FileOptions{}, "in use by another process", fixture)
		closeStore(t, other)
		closeStore(t, openUpgraded(t, path, fixture))
	})

	t.Run("backup unavailable", func(t *testing.T) {
		path := writeReleasedFile(t, "v0.1.2", "")
		directory := filepath.Dir(path)
		if err := os.Chmod(directory, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(directory, 0o700)
		probe, err := os.CreateTemp(directory, "probe-")
		if err == nil {
			probe.Close()
			t.Skip("directory permissions do not prevent creating a backup")
		}
		checkRejected(t, path, FileOptions{}, "create pre-migration backup", fixture)
	})
}

// A copy of the files during the transaction is what a killed process leaves.
func TestInterruptedUpgradeIsRecoverable(t *testing.T) {
	fixture := loadUpgradeSeed(t)
	path := writeReleasedFile(t, "v0.1.2", "")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stored := readTable(t, path, "resources")
	interrupted := filepath.Join(t.TempDir(), "state.db")

	dsn, err := fileDSN(path, "rw")
	if err != nil {
		t.Fatal(err)
	}
	db, err := open(t.Context(), dsn, true, func(tx *Tx) error {
		// With a minimal page cache, SQLite writes to the file before the commit.
		if _, err := tx.sql.ExecContext(tx.ctx, "PRAGMA cache_size = 1"); err != nil {
			return err
		}
		if err := tx.migrateFile(fileMigration{version: 2}, []*seed.Seed{fixture}); err != nil {
			return err
		}
		for _, suffix := range []string{"", "-journal"} {
			data, err := os.ReadFile(path + suffix)
			if err != nil {
				return err
			}
			if suffix == "" && bytes.Equal(data, original) {
				t.Error("the interrupted transaction did not write to the file")
			}
			if err := os.WriteFile(interrupted+suffix, data, 0o600); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	closeStore(t, db)

	if _, _, err := OpenExistingFile(t.Context(), interrupted, nil, nil); err == nil || !strings.Contains(err.Error(), "schema version 2") {
		t.Fatalf("expected the original schema version, got %v", err)
	}
	if recovered, err := os.ReadFile(interrupted); err != nil || !bytes.Equal(recovered, original) {
		t.Errorf("the recovered file differs from the original (%v)", err)
	}
	closeStore(t, openUpgraded(t, interrupted, fixture))
	if upgraded := readTable(t, interrupted, "resources"); !reflect.DeepEqual(upgraded, stored) {
		t.Errorf("the repeated upgrade changed the resources from %v to %v", stored, upgraded)
	}
}

func loadUpgradeSeed(t *testing.T) *seed.Seed {
	t.Helper()
	fixture, _, err := seed.Load(filepath.Join("..", "..", "testdata", "upgrades", "v0.1.2", "seed"))
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

// writeReleasedFile restores the database that a release wrote and alters it.
func writeReleasedFile(t *testing.T, release, alter string) string {
	t.Helper()
	dump, err := os.ReadFile(filepath.Join("..", "..", "testdata", "upgrades", release, "database.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "BEGIN;"+string(dump)+"COMMIT;"+alter); err != nil {
		t.Fatal(err)
	}
	return path
}

func openUpgraded(t *testing.T, path string, fixture *seed.Seed) *Store {
	t.Helper()
	db, err := OpenFile(t.Context(), path, FileOptions{}, fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// readTable returns the rows of a table that no store holds open.
func readTable(t *testing.T, path, table string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(t.Context(), "SELECT * FROM "+table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var result []string
	for rows.Next() {
		values := make([]any, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		result = append(result, fmt.Sprintf("%#v", values))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func changeNames(changes []Change) []string {
	names := make([]string, len(changes))
	for i, change := range changes {
		names[i] = string(change.Kind) + ":" + change.ID
	}
	return names
}
