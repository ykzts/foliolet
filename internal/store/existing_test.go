package store

import (
	"bytes"
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestOpenExistingFileKeepsStateAndRestoresProcessSettings(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	fixture.Webhooks = []seed.Webhook{{ID: "previous", Name: "previous"}}
	path := filepath.Join(t.TempDir(), "state 100%?#.db")
	db := openFile(t, path, false, fixture)
	edited := editEntry(t, db, fixture)
	closeStore(t, db)

	webhooks := []seed.Webhook{{ID: "current", Name: "current"}}
	secret := &seed.SigningSecret{Value: "secret", Version: 1, CreatedAt: time.Unix(0, 0).UTC(), UpdatedAt: time.Unix(0, 0).UTC()}
	db, stored := openExistingFile(t, path, webhooks, secret)
	checkResourceAndEvents(t, db, entryKey(fixture), edited, 0)
	if _, err := db.NextEvent(t.Context(), 0); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("expected no events after reopening, got %v", err)
	}
	if stored.Space != fixture.Space || stored.Environment != fixture.Environment ||
		!reflect.DeepEqual(stored.Locales, fixture.Locales) || !reflect.DeepEqual(stored.ContentTypes, fixture.ContentTypes) {
		t.Errorf("unexpected stored model %+v", stored)
	}
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		current, err := tx.Webhooks(fixture.Space)
		if len(current) != 1 || current[0].ID != "current" {
			t.Errorf("expected only the configured webhook, got %+v", current)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if current, err := db.SigningSecret(t.Context(), fixture.Space); err != nil || current != *secret {
		t.Errorf("expected the configured signing secret, got %+v, %v", current, err)
	}
	closeStore(t, db)

	// The digest of the seed stays in the file.
	db = openFile(t, path, false, fixture)
	checkResourceAndEvents(t, db, entryKey(fixture), edited, 0)
	closeStore(t, db)
}

func TestOpenExistingFileRejectsOtherFilesWithoutChangingThem(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	moved := *fixture
	moved.Environment = "preview"
	altered := func(statement string, fixtures ...*seed.Seed) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			db := openFile(t, path, false, fixtures...)
			if _, err := db.db.ExecContext(t.Context(), statement); err != nil {
				t.Fatal(err)
			}
			closeStore(t, db)
		}
	}
	content := func(data string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name       string
		create     func(*testing.T, string)
		diagnostic string
	}{
		{"missing", func(*testing.T, string) {}, "the file does not exist; pass --seed or --import"},
		{"empty", content(""), "the file is empty; pass --seed or --import"},
		{"other file", content(`{"version": 1}`), "file is not a database"},
		{"application", altered("PRAGMA application_id = 1", fixture), "not a Foliolet database"},
		{"upgradable version", altered("PRAGMA user_version = 2", fixture), "--upgrade-database to keep its contents, or pass --reset-database to replace them; an upgrade or a reset requires --seed or --import"},
		{"later version", altered("PRAGMA user_version = 99", fixture), "schema version 99"},
		{"several environments", altered("", fixture, &moved), "2 environments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "state.db")
			tc.create(t, path)
			before := readDirectory(t, directory)
			db, _, err := OpenExistingFile(t.Context(), path, nil, nil)
			if err == nil {
				db.Close()
				t.Fatalf("OpenExistingFile succeeded, want diagnostic %q", tc.diagnostic)
			}
			if !strings.Contains(err.Error(), tc.diagnostic) || !strings.Contains(err.Error(), "state.db") {
				t.Errorf("OpenExistingFile = %v, want diagnostic %q", err, tc.diagnostic)
			}
			if after := readDirectory(t, directory); !maps.EqualFunc(before, after, bytes.Equal) {
				t.Errorf("files changed from %v to %v", slices.Collect(maps.Keys(before)), slices.Collect(maps.Keys(after)))
			}
		})
	}
}

func TestOpenExistingFileIsExclusive(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	path := filepath.Join(t.TempDir(), "state.db")
	closeStore(t, openFile(t, path, false, fixture))
	openExistingFile(t, path, nil, nil)
	checkRejected(t, path, FileOptions{}, "in use by another process", fixture)
	if db, _, err := OpenExistingFile(t.Context(), path, nil, nil); err == nil {
		db.Close()
		t.Error("a second process opened the file")
	} else if !strings.Contains(err.Error(), "in use by another process") {
		t.Error(err)
	}
}

func TestOpenExistingFileReadsLocalFiles(t *testing.T) {
	fixture := loadFixture(t, "local-files")
	path := filepath.Join(t.TempDir(), "state.db")
	db := openFile(t, path, false, fixture)
	want := make(map[string]seed.LocalFile)
	unnamed := make(map[string]seed.LocalFile)
	for path, file := range fixture.Files {
		want[path] = seed.LocalFile{Name: file.Name, ContentType: file.ContentType}
		unnamed[path] = seed.LocalFile{}
	}
	if len(want) == 0 {
		t.Fatal("the fixture has no local files")
	}
	// A reset replaces the catalogs, but keeps the files.
	if err := db.Reset(t.Context(), fixture); err != nil {
		t.Fatal(err)
	}
	check := func(want map[string]seed.LocalFile) {
		t.Helper()
		db, stored := openExistingFile(t, path, nil, nil)
		if !reflect.DeepEqual(stored.Files, want) {
			t.Errorf("got files %+v, want %+v", stored.Files, want)
		}
		closeStore(t, db)
	}
	closeStore(t, db)
	check(want)

	// Earlier releases do not record the files.
	db = openFile(t, path, false, fixture)
	if _, err := db.db.ExecContext(t.Context(), "DROP TABLE asset_files"); err != nil {
		t.Fatal(err)
	}
	closeStore(t, db)
	check(unnamed)
	closeStore(t, openFile(t, path, false, fixture))
	check(want)
}

func openExistingFile(t *testing.T, path string, webhooks []seed.Webhook, secret *seed.SigningSecret) (*Store, *seed.Seed) {
	t.Helper()
	db, stored, err := OpenExistingFile(t.Context(), path, webhooks, secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, stored
}

func readDirectory(t *testing.T, directory string) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	contents := make(map[string][]byte)
	for _, entry := range entries {
		if contents[entry.Name()], err = os.ReadFile(filepath.Join(directory, entry.Name())); err != nil {
			t.Fatal(err)
		}
	}
	return contents
}
