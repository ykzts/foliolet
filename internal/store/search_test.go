package store

import "testing"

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

func TestPublishedReadsLeaveOutDrafts(t *testing.T) {
	fixture := loadFixture(t, "unpublished-edits")
	key := entryKey(fixture)
	if err := openStore(t, fixture).Transact(t.Context(), func(tx *Tx) error {
		want, err := tx.Get(key)
		if err != nil {
			return err
		}
		want.Draft = nil
		single, err := tx.GetPublished(key)
		if err != nil {
			return err
		}
		checkJSON(t, "single publication", single, want)
		listed, err := tx.ListPublished(key.Scope, key.Kind, []string{key.ID})
		if err != nil {
			return err
		}
		if len(listed) != 1 {
			t.Fatalf("listed %d publications", len(listed))
		}
		checkJSON(t, "listed publication", listed[0], want)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
