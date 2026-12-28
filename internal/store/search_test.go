package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestSearchNarrowsCandidatesWithoutLosingMatches(t *testing.T) {
	fixture := loadFixture(t, "search")
	scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
	slug := Property{Field: "slug", Locales: []string{"en-GB", "en-US"}}
	database := openStore(t, fixture)
	for _, tc := range []struct {
		name   string
		search Search
		want   []string
	}{
		{"published", Search{}, []string{"alpha", "beta", "delta", "different-type", "gamma"}},
		{"content type", Search{ContentType: "other"}, []string{"different-type"}},
		{"ID", Search{Properties: []Property{{Column: IDColumn}}, Equalities: []Equality{{Texts: []string{"beta"}}}}, []string{"beta"}},
		{"preview", Search{View: PreviewView, ContentType: "article"}, []string{"alpha", "beta", "delta", "draft", "gamma"}},
		{"draft ID", Search{Properties: []Property{{Column: IDColumn}}, Equalities: []Equality{{Texts: []string{"draft"}}}}, nil},
		{"fallback", Search{Properties: []Property{slug}, Equalities: []Equality{{Texts: []string{"catalogue", "guide"}}}}, []string{"beta", "delta"}},
		{"replaced translation", Search{Properties: []Property{slug}, Equalities: []Equality{{Texts: []string{"catalog"}}}}, nil},
		{"text SQLite decodes differently", Search{ContentType: "article", Properties: []Property{slug}, Equalities: []Equality{{Texts: []string{"\uFFFD"}}}},
			[]string{"alpha", "beta", "delta", "gamma"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			if err := database.Transact(t.Context(), func(tx *Tx) error {
				candidates, err := tx.Search(scope, Entry, tc.search)
				for _, candidate := range candidates {
					got = append(got, candidate.ID)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			checkJSON(t, "candidates", got, tc.want)
		})
	}
}

func TestSnapshotsFollowTheView(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	key := entryKey(fixture)
	if err := openStore(t, fixture).Transact(t.Context(), func(tx *Tx) error {
		resource, err := tx.Get(key)
		if err != nil {
			return err
		}
		published := Snapshot{
			ID: resource.ID, ContentType: resource.ContentType, Fields: resource.Published.Fields,
			CreatedAt: resource.History.FirstPublishedAt, UpdatedAt: resource.Published.PublishedAt,
			FirstPublishedAt: resource.History.FirstPublishedAt, PublishedAt: resource.Published.PublishedAt,
			Revision: resource.History.Revision, PublishedVersion: resource.Published.PublishedVersion,
		}
		preview := published
		preview.Fields, preview.CreatedAt, preview.UpdatedAt = resource.Draft, resource.CreatedAt, resource.UpdatedAt
		check := func(name string, view View, want Snapshot) error {
			single, err := tx.GetSnapshot(view, key)
			if err != nil {
				return err
			}
			checkJSON(t, name+" snapshot", single, want)
			listed, err := tx.ListSnapshots(view, key.Scope, key.Kind, []string{key.ID})
			if err != nil {
				return err
			}
			checkJSON(t, "listed "+name+" snapshots", listed, []Snapshot{want})
			return nil
		}
		if err := errors.Join(check("published", PublishedView, published), check("preview", PreviewView, preview)); err != nil {
			return err
		}

		resource.Published = nil
		if err := tx.Save(key.Scope, key.Kind, resource); err != nil {
			return err
		}
		if _, err := tx.GetSnapshot(PublishedView, key); !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("published snapshot of an unpublished entry: %v", err)
		}
		preview.PublishedVersion = 0
		preview.PublishedAt = time.Time{}
		return check("unpublished preview", PreviewView, preview)
	}); err != nil {
		t.Fatal(err)
	}
}
