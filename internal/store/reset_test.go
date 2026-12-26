package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
)

func TestResetRestoresSeedAndClearsEventHistory(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	db := openStore(t, fixture)
	ctx := t.Context()
	scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
	original := fixture.Entries[0]
	key := Key{Scope: scope, Kind: Entry, ID: original.ID}

	for run := range 2 {
		draft := original
		draft.Draft = original.Draft.Clone()
		draft.Draft["title"]["en-US"] = json.RawMessage(`"Edited again"`)
		draft.Version++
		if err := db.Transact(ctx, func(tx *Tx) error {
			if err := tx.Save(scope, Entry, draft); err != nil {
				return err
			}
			_, err := tx.Enqueue(key, "ContentManagement.Entry.save", json.RawMessage(`{"title":"Edited again"}`))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		event, err := db.NextEvent(ctx, 0)
		if err != nil || event.Sequence != int64(run+1) {
			t.Fatalf("run %d: expected a new event sequence, got %+v (%v)", run+1, event, err)
		}
		if err := db.RecordDelivery(ctx, Delivery{Sequence: event.Sequence, WebhookID: "unavailable", Attempt: 1, Outcome: "failed"}); err != nil {
			t.Fatal(err)
		}

		if err := db.Reset(ctx, fixture, fixture); err == nil {
			t.Fatal("expected conflicting fixtures to fail reset")
		}
		checkResourceAndEvents(t, db, key, draft, 1)

		if err := db.Reset(ctx, fixture); err != nil {
			t.Fatal(err)
		}
		checkResourceAndEvents(t, db, key, original, 0)
		if _, err := db.NextEvent(ctx, 0); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("expected empty outbox after reset, got %v", err)
		}
		var count int
		if err := db.db.QueryRowContext(ctx, "SELECT count(*) FROM deliveries").Scan(&count); err != nil || count != 0 {
			t.Fatalf("expected empty delivery history after reset, got %d (%v)", count, err)
		}
	}
}

func TestInMemoryDatabaseSkipsTheSeedDigest(t *testing.T) {
	fixture := loadFixture(t, "populated")
	db := openStore(t, fixture)
	check := func(step string) {
		t.Helper()
		var digest string
		if err := db.db.QueryRowContext(t.Context(), "SELECT seed_digest FROM catalogs").Scan(&digest); err != nil {
			t.Fatal(err)
		}
		if digest != "" {
			t.Errorf("%s computed the seed digest %q", step, digest)
		}
	}
	check("opening")
	if err := db.Reset(t.Context(), fixture); err != nil {
		t.Fatal(err)
	}
	check("resetting")
}
