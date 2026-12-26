package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestOpenImportsScopedResources(t *testing.T) {
	changed := loadFixture(t, "unpublished-edits")
	populated := loadFixture(t, "populated")

	// The same entry ID occurs across spaces and environments. An asset with
	// that ID also lives in the first entry's namespace.
	changed.Assets = populated.Assets
	entry := &changed.Entries[0]
	entry.Version = 7
	entry.CreatedAt = time.Unix(100, 0).UTC()
	entry.UpdatedAt = time.Unix(400, 456).UTC()
	entry.Published.PublishedVersion = 5
	entry.Published.Revision = 3
	entry.Published.FirstPublishedAt = time.Unix(200, 0).UTC()
	entry.Published.PublishedAt = time.Unix(300, 123).UTC()

	otherEnvironment := *populated
	otherEnvironment.Environment = "preview"
	otherSpace := *populated
	otherSpace.Space = "other"

	database := openStore(t, changed, &otherEnvironment, &otherSpace)
	fixtures := []*seed.Seed{changed, &otherEnvironment, &otherSpace}
	err := database.Transact(t.Context(), func(tx *Tx) error {
		for _, data := range fixtures {
			scope := Scope{Space: data.Space, Environment: data.Environment}
			catalog, err := tx.Catalog(scope)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(catalog, Catalog{Locales: data.Locales, ContentTypes: data.ContentTypes}) {
				t.Errorf("catalog in %+v did not preserve locales and content types", scope)
			}

			for _, group := range []struct {
				kind Kind
				want []seed.Resource
			}{
				{Entry, data.Entries},
				{Asset, data.Assets},
			} {
				got, err := tx.List(scope, group.kind)
				if err != nil {
					return err
				}
				checkJSON(t, fmt.Sprintf("list %s in %+v", group.kind, scope), got, group.want)
				for _, want := range group.want {
					key := Key{Scope: scope, Kind: group.kind, ID: want.ID}
					got, err := tx.Get(key)
					if err != nil {
						return err
					}
					checkJSON(t, fmt.Sprintf("read %+v", key), got, want)
				}
			}
		}
		unknown := Key{Scope: Scope{Space: changed.Space, Environment: "missing"}, Kind: Entry, ID: "intro"}
		if _, err := tx.Get(unknown); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("unknown environment returns %v, want sql.ErrNoRows", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if invalid, err := Open(t.Context(), changed, changed); invalid != nil || err == nil {
		if invalid != nil {
			invalid.Close()
		}
		t.Fatalf("opening duplicated catalogs returned store %v and error %v", invalid, err)
	}
}

func TestTransactRollsBackResourceAndEventTogether(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	database := openStore(t, fixture)
	scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
	original := fixture.Entries[0]
	key := Key{Scope: scope, Kind: Entry, ID: original.ID}
	draft := original
	draft.Draft = original.Draft.Clone()
	draft.Draft["title"]["en-US"] = json.RawMessage(`"Draft change"`)
	draft.Version++
	rejected := errors.New("reject write")

	if err := database.Transact(t.Context(), func(tx *Tx) error {
		if err := tx.Save(scope, Entry, draft); err != nil {
			return err
		}
		if _, err := tx.Enqueue(key, "ContentManagement.Entry.save", json.RawMessage(`{"draft":true}`)); err != nil {
			return err
		}
		return rejected
	}); !errors.Is(err, rejected) {
		t.Fatalf("rollback error = %v, want %v", err, rejected)
	}
	checkResourceAndEvents(t, database, key, original, 0)

	if err := database.Transact(t.Context(), func(tx *Tx) error {
		if err := tx.Save(scope, Entry, draft); err != nil {
			return err
		}
		id, err := tx.Enqueue(key, "ContentManagement.Entry.save", json.RawMessage(`{"draft":true}`))
		if err == nil && id != 1 {
			return fmt.Errorf("first committed event ID = %d, want 1", id)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	checkResourceAndEvents(t, database, key, draft, 1)
}

func checkResourceAndEvents(t *testing.T, database *Store, key Key, want seed.Resource, wantEvents int) {
	t.Helper()
	if err := database.Transact(t.Context(), func(tx *Tx) error {
		got, err := tx.Get(key)
		if err != nil {
			return err
		}
		checkJSON(t, "stored resource", got, want)
		var count int
		if err := tx.sql.QueryRowContext(tx.ctx, "SELECT count(*) FROM events").Scan(&count); err != nil {
			return err
		}
		if count != wantEvents {
			t.Errorf("stored event count = %d, want %d", count, wantEvents)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func checkJSON(t *testing.T, label string, got, want any) {
	t.Helper()
	actual, err := json.Marshal(got)
	if err != nil {
		t.Errorf("%s: encode actual value: %v", label, err)
		return
	}
	expected, err := json.Marshal(want)
	if err != nil {
		t.Errorf("%s: encode expected value: %v", label, err)
		return
	}
	if string(actual) != string(expected) {
		t.Errorf("%s = %s, want %s", label, actual, expected)
	}
}

func TestConcurrentRequestsAndIsolatedServers(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	key := Key{
		Scope: Scope{Space: fixture.Space, Environment: fixture.Environment},
		Kind:  Entry,
		ID:    fixture.Entries[0].ID,
	}
	first := startStoreServer(t, openStore(t, fixture), key)
	second := startStoreServer(t, openStore(t, fixture), key)

	const writes = 16
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, writes)
	for range writes {
		go func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, first.URL, nil)
			if err != nil {
				done <- err
				return
			}
			response, err := first.Client().Do(req)
			if err == nil {
				response.Body.Close()
				if response.StatusCode != http.StatusOK {
					err = fmt.Errorf("POST to first instance: %s", response.Status)
				}
			}
			done <- err
		}()
	}
	for range writes {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	original := fixture.Entries[0].Version
	if got := readVersion(t, first); got != original+writes {
		t.Errorf("first instance version = %d, want %d", got, original+writes)
	}
	if got := readVersion(t, second); got != original {
		t.Errorf("isolated second instance version = %d, want %d", got, original)
	}
}

func startStoreServer(t *testing.T, database *Store, key Key) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var version int
		err := database.Transact(r.Context(), func(tx *Tx) error {
			resource, err := tx.Get(key)
			if err != nil {
				return err
			}
			version = resource.Version
			if r.Method == http.MethodPost {
				resource.Version++
				version = resource.Version
				return tx.Save(key.Scope, key.Kind, resource)
			}
			return nil
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, strconv.Itoa(version))
	}))
	server.Client().Timeout = 5 * time.Second
	t.Cleanup(server.Close)
	return server
}

func readVersion(t *testing.T, server *httptest.Server) int {
	t.Helper()
	response, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var version int
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET returned %s", response.Status)
	}
	if _, err := fmt.Fscan(response.Body, &version); err != nil {
		t.Fatal(err)
	}
	return version
}

func loadFixture(t *testing.T, name string) *seed.Seed {
	t.Helper()
	fixture, err := seed.Load(filepath.Join("..", "..", "testdata", "seeds", name))
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func openStore(t *testing.T, fixtures ...*seed.Seed) *Store {
	t.Helper()
	database, err := Open(t.Context(), fixtures...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	return database
}
