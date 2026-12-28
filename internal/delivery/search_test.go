package delivery

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

// searchSeed has values that SQLite and encoding/json read differently: escaped
// and invalid characters, and an entry beyond the nesting limit of SQLite. The
// ranks have several JSON notations of integers.
var searchSeed = `{
	"version": 1, "space": "fixtures", "environment": "main",
	"locales": [
		{"code": "en-US", "default": true},
		{"code": "en-GB", "fallback": "en-US"},
		{"code": "cy", "fallback": "en-GB"}
	],
	"contentTypes": [
		{"id": "article", "fields": [
			{"id": "slug", "type": "Symbol", "localized": true},
			{"id": "code", "type": "Symbol"},
			{"id": "rank", "type": "Integer", "localized": true},
			{"id": "score", "type": "Number"},
			{"id": "day.of-release", "type": "Date"},
			{"id": "featured", "type": "Boolean"},
			{"id": "data", "type": "Object"},
			{"id": "tags", "type": "Array", "items": {"type": "Symbol"}},
			{"id": "next", "type": "Link", "linkType": "Entry"}
		]},
		{"id": "other", "fields": [{"id": "slug", "type": "Symbol"}]}
	],
	"entries": [
		{"id": "a", "contentType": "article", "status": "published", "fields": {
			"slug": {"en-US": "guide", "en-GB": "manual"}, "code": {"en-US": "x", "cy": "ignored"},
			"rank": {"en-US": 9}, "score": {"en-US": 1e1}, "day.of-release": {"en-US": "2025-01-02"},
			"featured": {"en-US": true}, "tags": {"en-US": ["go", "R\u0026D"]},
			"next": {"en-US": {"sys": {"type": "Link", "linkType": "Entry", "id": "b"}}}}},
		{"id": "b", "contentType": "article", "status": "published", "fields": {
			"slug": {"en-US": "guide", "en-GB": null}, "rank": {"en-US": 1.0e1}, "score": {"en-US": 9.5},
			"day.of-release": {"en-US": "2025-01-01T23:00:00-05:00"}, "featured": {"en-US": false}, "tags": {"en-US": []},
			"next": {"en-US": {"sys": {"type": "Link", "linkType": "Entry", "id": "draft"}}}}},
		{"id": "c", "contentType": "article", "status": "changed",
			"fields": {"slug": {"en-US": "unpublished"}, "rank": {"en-US": 1}},
			"publishedFields": {"slug": {"en-US": "R\u0026D <1>"}, "rank": {"en-US": 1E+2, "en-GB": -5.0}}},
		{"id": "d", "contentType": "article", "status": "published", "fields": {
			"slug": {"en-US": "\ud800"}, "code": {"en-US": 5}, "rank": {"en-US": "9"}}},
		{"id": "deep", "contentType": "article", "status": "published", "fields": {
			"slug": {"en-US": "deep", "en-GB": "guide"}, "rank": {"en-US": 11.0},
			"data": {"en-US": ` + strings.Repeat("[", 1500) + strings.Repeat("]", 1500) + `}}},
		{"id": "draft", "contentType": "article", "fields": {"slug": {"en-US": "guide"}, "rank": {"en-US": 90e-1}}},
		{"id": "z", "contentType": "other", "status": "published", "fields": {"slug": {"en-US": "guide", "en-GB": "manual"}}}
	]
}`

type searchPage struct {
	Total int
	Items []struct {
		Sys    struct{ ID string }
		Fields map[string]json.RawMessage
	}
	Includes struct {
		Entry []struct{ Sys struct{ ID string } }
	}
	Errors []struct{ Details struct{ ID string } }
}

func (page searchPage) ids() string {
	ids := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		ids = append(ids, item.Sys.ID)
	}
	return strings.Join(ids, " ")
}

// eachStore runs the test with an in-memory and a file-backed store.
func eachStore(t *testing.T, test func(*testing.T, *store.Store, *seed.Seed)) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "seed.json"), []byte(searchSeed), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture, _, err := seed.Load(directory)
	if err != nil {
		t.Fatal(err)
	}
	for name, open := range map[string]func() (*store.Store, error){
		"memory": func() (*store.Store, error) { return store.Open(t.Context(), fixture) },
		"file": func() (*store.Store, error) {
			return store.OpenFile(t.Context(), filepath.Join(directory, "foliolet.db"), store.FileOptions{}, fixture)
		},
	} {
		t.Run(name, func(t *testing.T) {
			database, err := open()
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			test(t, database, fixture)
		})
	}
}

func getPage(t *testing.T, database *store.Store, query string) searchPage {
	t.Helper()
	mux := http.NewServeMux()
	Register(mux, database, &files.Library{}, "main")
	return requestPage(t, mux, query)
}

func requestPage(t *testing.T, handler http.Handler, query string) searchPage {
	t.Helper()
	return requestCollectionPage(t, handler, "entries", query)
}

func requestCollectionPage(t *testing.T, handler http.Handler, collection, query string) searchPage {
	t.Helper()
	parameters, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "http://127.0.0.1/spaces/fixtures/"+collection+"?"+parameters.Encode(), nil))
	var page searchPage
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || response.Code != http.StatusOK {
		t.Fatalf("%s: status %d, error %v: %.300s", query, response.Code, err, response.Body)
	}
	return page
}

func TestResourceIDOrder(t *testing.T) {
	fixture := &seed.Seed{
		Space: "fixtures", Environment: "main",
		Locales: []seed.Locale{{Code: "en-US", Default: true}},
		ContentTypes: []seed.ContentType{{ID: "article", Fields: []seed.FieldDefinition{
			{ID: "title", Type: "Symbol"},
		}}},
	}
	ids := []string{"a_", "Banana", "a.", "apple", "a0", "Apple", "a-"}
	publishedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range ids {
		fields := seed.Fields{"title": {"en-US": json.RawMessage(strconv.Quote(id))}}
		entry := seed.Resource{
			ID: id, ContentType: "article", Version: 2, Draft: fields,
			Published: &seed.Publication{Fields: fields, PublishedVersion: 1, PublishedAt: publishedAt},
			History:   seed.PublicationHistory{Counter: 1, Revision: 1, FirstPublishedAt: publishedAt},
			CreatedAt: publishedAt, UpdatedAt: publishedAt,
		}
		fixture.Entries = append(fixture.Entries, entry)
		entry.ContentType = ""
		fixture.Assets = append(fixture.Assets, entry)
	}
	database, err := store.Open(t.Context(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	delivery := http.NewServeMux()
	library := &files.Library{}
	Register(delivery, database, library, fixture.Environment)
	for api, handler := range map[string]http.Handler{
		"Delivery": delivery,
		"Preview":  PreviewHandler(database, library, fixture),
	} {
		t.Run(api, func(t *testing.T) {
			for _, collection := range []string{"entries", "assets"} {
				t.Run(collection, func(t *testing.T) {
					for _, order := range []struct {
						query string
						ids   string
					}{
						{"sys.id", "a- a. a0 a_ Apple apple Banana"},
						{"-sys.id", "Banana apple Apple a_ a0 a. a-"},
					} {
						want := strings.Fields(order.ids)
						for skip := 0; skip < len(want); skip += 5 {
							query := fmt.Sprintf("order=%s&skip=%d&limit=5", order.query, skip)
							page := requestCollectionPage(t, handler, collection, query)
							wantIDs := strings.Join(want[skip:min(skip+5, len(want))], " ")
							if page.Total != len(want) || page.ids() != wantIDs {
								t.Errorf("%s = %d items [%s], want total %d and page [%s]", query, page.Total, page.ids(), len(want), wantIDs)
							}
						}
					}
					page := requestCollectionPage(t, handler, collection, "sys.id=apple&order=sys.id")
					if page.Total != 1 || page.ids() != "apple" {
						t.Errorf("case-sensitive filter = %d items [%s], want only apple", page.Total, page.ids())
					}
				})
			}
			for _, query := range []string{"order=sys.revision", "content_type=article&order=fields.title"} {
				page := requestPage(t, handler, query)
				if want := "Apple Banana a- a. a0 a_ apple"; page.ids() != want {
					t.Errorf("%s = [%s], want [%s]", query, page.ids(), want)
				}
			}
		})
	}
}

func TestSearchSelectsPublishedValues(t *testing.T) {
	eachStore(t, func(t *testing.T, database *store.Store, _ *seed.Seed) {
		for _, tc := range []struct {
			query string
			total int
			ids   string
		}{
			{"", 6, "a b c d deep z"},
			{"content_type=other", 1, "z"},
			{"sys.id=a", 1, "a"},
			{"sys.id=draft", 0, ""},
			{"sys.id=a&content_type=other", 0, ""},
			{"sys.id[in]=z,draft,a,unknown", 2, "a z"},
			{"sys.id=a&sys.id[in]=b,c", 0, ""},

			// Locale fallback stops at null and skips unlocalized translations.
			{"content_type=article&fields.slug=guide", 2, "a b"},
			{"content_type=article&fields.slug=guide&locale=en-GB", 1, "deep"},
			{"content_type=article&fields.slug=guide&locale=cy", 1, "deep"},
			{"content_type=article&fields.slug=guide&locale=*", 2, "a b"},
			{"content_type=article&fields.slug[in]=manual,deep,guide&locale=cy", 2, "a deep"},
			{"content_type=article&fields.slug[exists]=true&locale=cy", 5, "a b c d deep"},
			{"content_type=article&fields.code=ignored&locale=cy", 0, ""},
			{"content_type=article&fields.code=x&locale=cy", 1, "a"},
			{"content_type=article&fields.code[exists]=false", 3, "b c deep"},
			{"content_type=article&fields.data[exists]=true", 1, "deep"},

			// Text is compared after decoding, and other JSON types never match.
			{"content_type=article&fields.slug=R%26D <1>", 1, "c"},
			{"content_type=article&fields.slug=\uFFFD", 1, "d"},
			{"content_type=article&fields.slug[in]=guide,\uFFFD", 3, "a b d"},
			{"content_type=article&fields.slug=unpublished", 0, ""},
			{"content_type=article&fields.slug=Guide", 0, ""},
			{"content_type=article&fields.slug=' OR 1=1 --", 0, ""},
			{"content_type=article&fields.code=5", 0, ""},

			{"content_type=article&fields.rank=9", 1, "a"},
			{"content_type=article&fields.rank[in]=10,11,100", 3, "b c deep"},
			{"content_type=article&fields.rank[gt]=9", 3, "b c deep"},
			{"content_type=article&fields.rank[lt]=9&locale=en-GB", 1, "c"},
			{"content_type=article&fields.score[lt]=10", 1, "b"},
			{"content_type=article&fields.score=10.0", 1, "a"},
			{"content_type=article&fields.day.of-release[gte]=2025-01-02T03:00:00Z", 1, "b"},
			{"content_type=article&fields.featured=false", 1, "b"},
			{"sys.revision=1&sys.createdAt[lte]=1970-01-01&sys.updatedAt[exists]=true", 6, "a b c d deep z"},

			// Exclusions also match resources without a value.
			{"content_type=article&fields.slug[ne]=guide", 3, "c d deep"},
			{"content_type=article&fields.slug[nin]=manual,\uFFFD&locale=en-GB", 3, "b c deep"},
			{"content_type=article&fields.code[ne]=x", 4, "b c d deep"},
			{"sys.id[ne]=a&sys.id[nin]=b,c,d", 2, "deep z"},
			{"content_type=article&fields.tags=go", 1, "a"},
			{"content_type=article&fields.tags[in]=news,R%26D", 1, "a"},
			{"content_type=article&fields.tags[all]=go,R%26D", 1, "a"},
			{"content_type=article&fields.tags[ne]=go", 4, "b c d deep"},
			{"content_type=article&fields.tags[nin]=go", 4, "a c d deep"},
			{"content_type=article&fields.data[exists]=false&order=-sys.updatedAt", 4, "a b c d"},

			// Missing and invalid values come last in both directions.
			{"content_type=article&order=fields.rank", 5, "a b deep c d"},
			{"content_type=article&order=-fields.rank", 5, "c deep b a d"},
			{"content_type=article&order=-fields.featured,-sys.id", 5, "a b deep d c"},
			{"content_type=article&order=-fields.rank&limit=2&skip=1", 5, "deep b"},
			{"limit=0", 6, ""},
			{"skip=6", 6, ""},
		} {
			page := getPage(t, database, tc.query)
			if page.Total != tc.total || page.ids() != tc.ids {
				t.Errorf("%s: got %d entries [%s], want %d [%s]", tc.query, page.Total, page.ids(), tc.total, tc.ids)
			}
		}
	})
}

func TestSearchFollowsPublications(t *testing.T) {
	eachStore(t, func(t *testing.T, database *store.Store, fixture *seed.Seed) {
		const query = "content_type=article&fields.slug=guide&include=2"
		scope := store.Scope{Space: "fixtures", Environment: "main"}
		check := func(state, ids, included, unresolved string) {
			t.Helper()
			page := getPage(t, database, query)
			var entries, failures []string
			for _, entry := range page.Includes.Entry {
				entries = append(entries, entry.Sys.ID)
			}
			for _, failure := range page.Errors {
				failures = append(failures, failure.Details.ID)
			}
			if page.ids() != ids || page.Total != len(page.Items) ||
				strings.Join(entries, " ") != included || strings.Join(failures, " ") != unresolved {
				t.Fatalf("%s: got %d entries [%s] with includes %v and unresolved links %v", state, page.Total, page.ids(), entries, failures)
			}
		}
		edit := func(id string, change func(*seed.Resource)) {
			t.Helper()
			if err := database.Transact(t.Context(), func(tx *store.Tx) error {
				entry, err := tx.Get(store.Key{Scope: scope, Kind: store.Entry, ID: id})
				if err != nil {
					return err
				}
				change(&entry)
				return tx.Save(scope, store.Entry, entry)
			}); err != nil {
				t.Fatal(err)
			}
		}
		publish := func(entry *seed.Resource) {
			now := time.Unix(1, 0).UTC()
			entry.Published = &seed.Publication{Fields: entry.Draft.Clone(), PublishedVersion: entry.Version, PublishedAt: now}
			entry.History = seed.PublicationHistory{Counter: 1, Revision: 1, FirstPublishedAt: now}
		}

		check("seed", "a b", "", "draft")
		edit("draft", publish)
		check("published", "draft a b", "", "")
		edit("draft", func(entry *seed.Resource) { entry.Draft["slug"]["en-US"] = json.RawMessage(`"edited"`) })
		check("edited", "draft a b", "", "")
		edit("draft", publish)
		check("republished", "a b", "draft", "")
		edit("b", func(entry *seed.Resource) { entry.Published = nil })
		check("unpublished", "a", "", "b")
		if err := database.Reset(t.Context(), fixture); err != nil {
			t.Fatal(err)
		}
		check("reset", "a b", "", "draft")
	})
}

func TestSearchReturnsWholePublications(t *testing.T) {
	eachStore(t, func(t *testing.T, database *store.Store, _ *seed.Seed) {
		page := getPage(t, database, "content_type=article&fields.slug=guide&order=-fields.rank&limit=1&include=0")
		if page.Total != 2 || page.ids() != "b" {
			t.Fatalf("got %d entries [%s]", page.Total, page.ids())
		}
		var names []string
		for name := range page.Items[0].Fields {
			names = append(names, name)
		}
		slices.Sort(names)
		if want := []string{"day.of-release", "featured", "next", "rank", "score", "slug", "tags"}; !slices.Equal(names, want) {
			t.Fatalf("got fields %v, want %v", names, want)
		}
	})
}
