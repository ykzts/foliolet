package store

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestChangesFollowCommittedPublicationsOfTheirScope(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	preview := *fixture
	preview.Environment = "preview"
	db := openStore(t, fixture, &preview)
	scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
	other := Scope{Space: preview.Space, Environment: preview.Environment}
	otherKey, otherLatest, otherChanges := readChanges(t, db, other)

	key, seeded, changes := readChanges(t, db, scope)
	if key == "" || key == otherKey {
		t.Errorf("expected a separate key for each scope, got %q and %q", key, otherKey)
	}
	if len(changes) != 1 || changes[0].ID != fixture.Entries[0].ID || !changes[0].DeletedAt.IsZero() {
		t.Fatalf("expected the seeded publication, got %+v", changes)
	}

	removed := fixture.Entries[0]
	removed.Published = nil
	removed.Version++
	removed.UpdatedAt = time.Unix(500, 0).UTC()
	rejected := errors.New("reject write")
	for _, result := range []error{rejected, nil} {
		if err := db.Transact(t.Context(), func(tx *Tx) error {
			if err := tx.SavePublication(scope, Entry, removed); err != nil {
				return err
			}
			return result
		}); !errors.Is(err, result) {
			t.Fatalf("Transact() = %v, want %v", err, result)
		}
		_, latest, got := readChanges(t, db, scope)
		if result != nil {
			if latest != seeded || !reflect.DeepEqual(got, changes) {
				t.Errorf("a rolled back publication left changes %+v up to %d", got, latest)
			}
			continue
		}
		if latest <= seeded || len(got) != 1 || got[0].Sequence != latest || !got[0].DeletedAt.Equal(removed.UpdatedAt) {
			t.Errorf("expected only the deletion after %d, got %+v up to %d", seeded, got, latest)
		}
	}

	if _, latest, got := readChanges(t, db, other); latest != otherLatest || !reflect.DeepEqual(got, otherChanges) {
		t.Errorf("a publication changed another scope: %+v up to %d", got, latest)
	}

	if err := db.Reset(t.Context(), fixture); err != nil {
		t.Fatal(err)
	}
	resetKey, _, got := readChanges(t, db, scope)
	if resetKey == key {
		t.Error("reset kept the key of earlier sync tokens")
	}
	if len(got) != 1 || !got[0].DeletedAt.IsZero() {
		t.Errorf("expected the seeded publication after a reset, got %+v", got)
	}
}

func TestDraftsAreNotChanges(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	fixture.Entries = append(fixture.Entries, seed.Resource{
		ID: "unpublished", ContentType: fixture.Entries[0].ContentType, Version: 1,
	})
	db := openStore(t, fixture)
	scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
	_, _, before := readChanges(t, db, scope)
	editEntry(t, db, fixture)
	if _, _, after := readChanges(t, db, scope); len(after) != 1 || !reflect.DeepEqual(after, before) {
		t.Errorf("drafts changed the published view from %+v to %+v", before, after)
	}
}

func readChanges(t *testing.T, db *Store, scope Scope) (key string, latest int64, changes []Change) {
	t.Helper()
	if err := db.Transact(t.Context(), func(tx *Tx) (err error) {
		if key, latest, err = tx.SyncState(scope); err != nil {
			return err
		}
		changes, err = tx.Changes(scope, ChangeFilter{Published: true, Deleted: true}, 0, latest, 100)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return key, latest, changes
}
