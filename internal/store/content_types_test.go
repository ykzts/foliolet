package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestContentTypesSurviveReopeningUntilReset(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
	path := filepath.Join(t.TempDir(), "state.db")
	now := time.Unix(2000000000, 5).UTC()
	activated := seed.ContentType{ID: "note", Name: "Note", Fields: []seed.FieldDefinition{{ID: "body", Name: "Body", Type: "Text"}}}
	draft := activated
	draft.Name = "Renamed"
	draft.Fields = []seed.FieldDefinition{{ID: "text", Name: "Body", Type: "Text"}}
	created := ContentType{
		Draft: draft, Activated: &activated, Version: 3, PublishedVersion: 1, PublishedCounter: 1,
		CreatedAt: now, UpdatedAt: now, FirstPublishedAt: now, PublishedAt: now,
		RenamedFields: map[string]string{"body": "text"},
	}
	unactivated := ContentType{Draft: seed.ContentType{ID: "idea", Name: "Idea"}, Version: 1, CreatedAt: now, UpdatedAt: now}

	db := openFile(t, path, false, fixture)
	seeded := listContentTypes(t, db, scope)
	if len(seeded) != len(fixture.ContentTypes) || seeded[0].Version != 2 || seeded[0].PublishedVersion != 1 {
		t.Fatalf("unexpected seeded content types %+v", seeded)
	}
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		return errors.Join(tx.SaveContentType(scope, created), tx.SaveContentType(scope, unactivated))
	}); err != nil {
		t.Fatal(err)
	}
	closeStore(t, db)

	db = openFile(t, path, false, fixture)
	want := append(append([]ContentType{}, seeded...), created, unactivated)
	if got := listContentTypes(t, db, scope); !reflect.DeepEqual(got, want) {
		t.Errorf("reopened content types:\ngot  %+v\nwant %+v", got, want)
	}
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		catalog, err := tx.Catalog(scope)
		if wantTypes := append(append([]seed.ContentType{}, fixture.ContentTypes...), activated); !reflect.DeepEqual(catalog.ContentTypes, wantTypes) {
			t.Errorf("catalog has %+v, want only the activated definitions %+v", catalog.ContentTypes, wantTypes)
		}
		if err := tx.DeleteContentType(scope, "missing"); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("deleting a missing content type returned %v", err)
		}
		return errors.Join(err, tx.DeleteContentType(scope, "idea"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Reset(t.Context(), fixture); err != nil {
		t.Fatal(err)
	}
	if got := listContentTypes(t, db, scope); !reflect.DeepEqual(got, seeded) {
		t.Errorf("content types after the reset are %+v, want %+v", got, seeded)
	}
	closeStore(t, db)
}

// Decoding every entry of a large environment would block other requests.
func TestConvertEntryFieldsReadsOnlyAffectedEntries(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	other := fixture.Entries[0]
	other.ID, other.ContentType = "other", "other"
	fixture.ContentTypes = append(fixture.ContentTypes, seed.ContentType{ID: "other"})
	fixture.Entries = append(fixture.Entries, other)
	db, err := Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	scope := entryKey(fixture).Scope
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		if _, err := tx.sql.ExecContext(tx.ctx, "UPDATE resources SET draft = 'unreadable' WHERE id = 'other'"); err != nil {
			return err
		}
		if err := tx.ConvertEntryFields(scope, "other", nil, nil); err != nil {
			t.Errorf("entries were read without a field to convert: %v", err)
		}
		if err := tx.ConvertEntryFields(scope, fixture.Entries[0].ContentType, []string{"title"}, nil); err != nil {
			t.Errorf("entries of another content type were read: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveEntryFieldsKeepsVersions(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	entry := &fixture.Entries[0]
	other := *entry
	other.ID, other.ContentType = "other", "other"
	fixture.ContentTypes = append(fixture.ContentTypes, seed.ContentType{ID: "other"})
	fixture.Entries = append(fixture.Entries, other)
	db, err := Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key := entryKey(fixture)
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		before, err := tx.Changes(key.Scope, ChangeFilter{Published: true}, 0, 100, 100)
		if err != nil {
			return err
		}
		if err := tx.ConvertEntryFields(key.Scope, entry.ContentType, []string{"title", "unknown"}, nil); err != nil {
			return err
		}
		after, err := tx.Changes(key.Scope, ChangeFilter{Published: true}, 0, 100, 100)
		if !reflect.DeepEqual(after, before) {
			t.Errorf("removing a field changed the synchronization state from %+v to %+v", before, after)
		}
		got, getErr := tx.Get(key)
		want := *entry
		want.Draft, want.Published = entry.Draft.Clone(), &seed.Publication{}
		*want.Published = *entry.Published
		want.Published.Fields = entry.Published.Fields.Clone()
		delete(want.Draft, "title")
		delete(want.Published.Fields, "title")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got entry %+v, want %+v", got, want)
		}
		key.ID = "other"
		untouched, otherErr := tx.Get(key)
		if string(untouched.Draft["title"]["en-US"]) != string(entry.Draft["title"]["en-US"]) {
			t.Errorf("an entry of another content type lost its value: %+v", untouched)
		}
		return errors.Join(err, getErr, otherErr)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestConvertEntryFieldsMovesRenamedValues(t *testing.T) {
	value := func(text string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"en-US": json.RawMessage(`"` + text + `"`)}
	}
	fixture := loadFixture(t, "unpublished-edits")
	entry := &fixture.Entries[0]
	entry.Draft = seed.Fields{"title": value("draft"), "gone": value("gone"), "empty": value("undeclared"), "kept": value("kept")}
	entry.Published.Fields = seed.Fields{"title": value("published"), "headline": value("undeclared")}
	db, err := Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key := entryKey(fixture)
	want := *entry
	want.Draft = seed.Fields{"headline": value("draft"), "kept": value("kept")}
	published := *entry.Published
	published.Fields = seed.Fields{"headline": value("published")}
	want.Published = &published
	if err := db.Transact(t.Context(), func(tx *Tx) error {
		if err := tx.ConvertEntryFields(key.Scope, entry.ContentType, []string{"gone"}, map[string]string{
			"title": "headline", "unset": "empty",
		}); err != nil {
			return err
		}
		got, err := tx.Get(key)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got entry %+v, want %+v", got, want)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func listContentTypes(t *testing.T, db *Store, scope Scope) (contentTypes []ContentType) {
	t.Helper()
	if err := db.Transact(t.Context(), func(tx *Tx) (err error) {
		contentTypes, err = tx.ContentTypes(scope)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return contentTypes
}
