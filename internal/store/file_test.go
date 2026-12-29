package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestOpenFileKeepsStateAndDiscardsEvents(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	path := filepath.Join(t.TempDir(), "state 100%?#.db")
	key := entryKey(fixture)

	db := openFile(t, path, false, fixture)
	checkResourceAndEvents(t, db, key, fixture.Entries[0], 0)
	edited := editEntry(t, db, fixture)
	event, err := db.NextEvent(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RecordDelivery(t.Context(), Delivery{Sequence: event.Sequence, WebhookID: "retrying", Attempt: 1, Outcome: "failed", Scheduled: true}); err != nil {
		t.Fatal(err)
	}
	id := db.EventID(event.Sequence)
	closeStore(t, db)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database is not stored at the requested path: %v", err)
	}

	db = openFile(t, path, false, loadFixture(t, "unpublished-edits"))
	checkResourceAndEvents(t, db, key, edited, 0)
	if _, err := db.NextEvent(t.Context(), 0); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("expected no events after reopening, got %v", err)
	}
	if _, known := db.ParseEventID(id); known {
		t.Errorf("event ID %q is still valid after reopening", id)
	}
	closeStore(t, db)

	db = openFile(t, path, true, fixture)
	checkResourceAndEvents(t, db, key, fixture.Entries[0], 0)
	closeStore(t, db)
}

func TestReopeningAnImportThatPredatesTags(t *testing.T) {
	directory := t.TempDir()
	exportPath := filepath.Join(directory, "export.json")
	if err := os.WriteFile(exportPath, []byte(`{
		"locales": [{"code":"en-US","default":true,"sys":{"space":{"sys":{"id":"fixtures"}}}}],
		"tags": [{"sys":{"type":"Tag","id":"nature","visibility":"public"}}],
		"contentTypes": [{"sys":{"id":"article"},"fields":[{"id":"title","type":"Symbol"}]}],
		"entries": [{
			"sys":{"id":"edited","contentType":{"sys":{"id":"article"}},"revision":1},
			"fields":{"title":{"en-US":"Original"}},
			"metadata":{"tags":[{"sys":{"type":"Link","linkType":"Tag","id":"nature"}}]}
		}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture, _, err := seed.LoadExport(exportPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	legacy := fixture.BeforeExportTags()
	if legacy == nil {
		t.Fatal("the export has no recognized tags")
	}
	path := filepath.Join(directory, "state.db")
	db := openFile(t, path, false, legacy)
	edited := editEntry(t, db, legacy)
	if _, err := db.db.ExecContext(t.Context(), "DROP TABLE resource_tags"); err != nil {
		t.Fatal(err)
	}
	closeStore(t, db)

	db, _ = openExistingFile(t, path, nil, nil)
	checkResourceAndEvents(t, db, entryKey(fixture), edited, 0)
	closeStore(t, db)
	db = openFile(t, path, false, fixture)
	checkResourceAndEvents(t, db, entryKey(fixture), edited, 0)
	closeStore(t, db)
}

func TestOpenFileReportsMismatchesWithoutChangingTheFile(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	changed := loadFixture(t, "unpublished-edits")
	changed.Entries[0].Draft["title"]["en-US"] = json.RawMessage(`"Another seed"`)
	moved := *fixture
	moved.Environment = "preview"

	for _, tc := range []struct {
		name       string
		alter      string
		fixtures   []*seed.Seed
		diagnostic string
		resettable bool
	}{
		{"seed content", "", []*seed.Seed{changed}, "different seed", true},
		{"seed scope", "", []*seed.Seed{&moved}, "different seed", true},
		{"additional seed", "", []*seed.Seed{fixture, &moved}, "does not contain every seed", true},
		{"schema version", "PRAGMA user_version = 99; CREATE TABLE \"later \"\"table\" (id REFERENCES catalogs)", []*seed.Seed{fixture}, "schema version 99", true},
		{"application", "PRAGMA application_id = 1", []*seed.Seed{fixture}, "not a Foliolet database", false},
		{"unmarked tables", "PRAGMA application_id = 0", []*seed.Seed{fixture}, "not a Foliolet database", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.db")
			db := openFile(t, path, false, fixture)
			editEntry(t, db, fixture)
			if _, err := db.db.ExecContext(t.Context(), tc.alter); err != nil {
				t.Fatal(err)
			}
			closeStore(t, db)

			checkRejected(t, path, FileOptions{}, tc.diagnostic, tc.fixtures...)
			if !tc.resettable {
				checkRejected(t, path, FileOptions{Reset: true}, tc.diagnostic, tc.fixtures...)
				return
			}
			db = openFile(t, path, true, tc.fixtures...)
			checkResourceAndEvents(t, db, entryKey(tc.fixtures[0]), tc.fixtures[0].Entries[0], 0)
			closeStore(t, db)
			closeStore(t, openFile(t, path, false, tc.fixtures...))
		})
	}

	t.Run("other file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "seed.json")
		if err := os.WriteFile(path, []byte(`{"version": 1}`), 0o600); err != nil {
			t.Fatal(err)
		}
		checkRejected(t, path, FileOptions{}, "file is not a database", fixture)
		checkRejected(t, path, FileOptions{Reset: true}, "file is not a database", fixture)
	})
}

func TestResetKeepsTheSeedIdentityOfTheFile(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	changed := loadFixture(t, "unpublished-edits")
	changed.Entries[0].Draft["title"]["en-US"] = json.RawMessage(`"Another seed"`)
	path := filepath.Join(t.TempDir(), "state.db")

	db := openFile(t, path, false, fixture)
	editEntry(t, db, fixture)
	if err := db.Reset(t.Context(), fixture); err != nil {
		t.Fatal(err)
	}
	closeStore(t, db)

	checkRejected(t, path, FileOptions{}, "different seed", changed)
	db = openFile(t, path, false, fixture)
	checkResourceAndEvents(t, db, entryKey(fixture), fixture.Entries[0], 0)
	closeStore(t, db)
}

func TestFailedBootstrapIsRetried(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	path := filepath.Join(t.TempDir(), "state.db")
	if db, err := OpenFile(t.Context(), path, FileOptions{}, fixture, fixture); err == nil {
		db.Close()
		t.Fatal("expected conflicting fixtures to fail")
	}
	db := openFile(t, path, false, fixture)
	checkResourceAndEvents(t, db, entryKey(fixture), fixture.Entries[0], 0)
	closeStore(t, db)
}

func TestOpenFileIsExclusive(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	path := filepath.Join(t.TempDir(), "state.db")
	db := openFile(t, path, false, fixture)
	closeStore(t, db)

	// Reopening an unedited database must take the lock as well.
	db = openFile(t, path, false, fixture)
	for _, reset := range []bool{false, true} {
		checkRejected(t, path, FileOptions{Reset: reset}, "in use by another process", fixture)
	}

	// Canceled requests must not release the lock or lose a committed write.
	ctx, cancel := context.WithCancel(t.Context())
	key := entryKey(fixture)
	edited := fixture.Entries[0]
	edited.Version++
	if err := db.Transact(ctx, func(tx *Tx) error {
		cancel()
		return tx.Save(key.Scope, Entry, edited)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Transact(ctx, func(*Tx) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("transaction after cancellation returned %v", err)
	}
	checkRejected(t, path, FileOptions{Reset: true}, "in use by another process", fixture)
	checkResourceAndEvents(t, db, key, edited, 0)
	closeStore(t, db)
	closeStore(t, openFile(t, path, false, fixture))
}

func entryKey(fixture *seed.Seed) Key {
	return Key{
		Scope: Scope{Space: fixture.Space, Environment: fixture.Environment},
		Kind:  Entry, ID: fixture.Entries[0].ID,
	}
}

func editEntry(t *testing.T, db *Store, fixture *seed.Seed) seed.Resource {
	t.Helper()
	key := entryKey(fixture)
	edited := fixture.Entries[0]
	edited.Draft = edited.Draft.Clone()
	edited.Draft["title"]["en-US"] = json.RawMessage(`"Kept edit"`)
	edited.Version++
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		if err := tx.Save(key.Scope, Entry, edited); err != nil {
			return err
		}
		_, err := tx.Enqueue(key, "ContentManagement.Entry.save", json.RawMessage(`{}`))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return edited
}

func openFile(t *testing.T, path string, reset bool, fixtures ...*seed.Seed) *Store {
	t.Helper()
	db, err := OpenFile(t.Context(), path, FileOptions{Reset: reset}, fixtures...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func closeStore(t *testing.T, db *Store) {
	t.Helper()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func checkRejected(t *testing.T, path string, options FileOptions, diagnostic string, fixtures ...*seed.Seed) {
	t.Helper()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	db, err := OpenFile(t.Context(), path, options, fixtures...)
	if err == nil {
		db.Close()
		t.Fatalf("OpenFile(%+v) succeeded, want diagnostic %q", options, diagnostic)
	}
	if !strings.Contains(err.Error(), diagnostic) || !strings.Contains(err.Error(), filepath.Base(path)) {
		t.Errorf("OpenFile(%+v) = %v, want diagnostic %q", options, err, diagnostic)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("OpenFile(%+v) changed the file", options)
	}
}

func TestSeedDigestIgnoresJSONFormatting(t *testing.T) {
	digest := func(value string) string {
		t.Helper()
		fixture := loadFixture(t, "populated")
		fixture.Assets[0].Draft["file"]["en-US"] = json.RawMessage(value)
		result, err := seedDigest(fixture)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	original := digest(`{"url":"//example.test/é","details":{"size":9007199254740993,"image":{"width":1,"height":2}}}`)
	if digest(`{ "details": {"image": {"height": 2, "width": 1}, "size": 9007199254740993}, "url": "//example.test/\u00e9" }`) != original {
		t.Error("key order, whitespace, or string escapes changed the digest")
	}
	if digest(`{"url":"//example.test/é","details":{"size":9007199254740992,"image":{"width":1,"height":2}}}`) == original {
		t.Error("a different number did not change the digest")
	}
}
