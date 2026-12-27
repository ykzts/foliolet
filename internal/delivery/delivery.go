// Package delivery serves entries and assets like the Contentful Delivery API
// and their drafts like the Content Preview API.
package delivery

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const (
	collectionLimit     = 100
	defaultIncludeDepth = 1
	maxIncludeDepth     = 10
)

// prefixes are the paths of an environment. The first one is the shorthand.
var prefixes = []string{"/spaces/{space}/", "/spaces/{space}/environments/{environment}/"}

// Register adds entry, asset, and sync routes for published resources, with the
// startup environment as the shorthand for paths that omit an environment.
func Register(mux *http.ServeMux, database *store.Store, library *files.Library, defaultEnvironment string) {
	api := delivery{database: database, library: library, defaultEnvironment: defaultEnvironment}
	api.register(mux, anyOrigin)
	for _, prefix := range prefixes {
		mux.HandleFunc("GET "+prefix+"sync", originPolicy(anyOrigin).read(api.sync))
		mux.HandleFunc("OPTIONS "+prefix+"sync", originPolicy(anyOrigin).preflight)
	}
}

// PreviewHandler serves the drafts on the same entry and asset paths, and lets
// GraphQL queries select them. It must not share a listener with Register or
// RegisterGraphQL, because the clients of those can be on any site.
// Hosts that could be public domains must be listed in allowedHosts.
func PreviewHandler(database *store.Store, library *files.Library, fixture *seed.Seed, allowedHosts ...string) http.Handler {
	api := delivery{
		database: database, library: library, defaultEnvironment: fixture.Environment, view: store.PreviewView,
	}
	mux := http.NewServeMux()
	library.Register(mux)
	api.register(mux, requestOrigin)
	registerGraphQL(mux, database, library, fixture, requestOrigin, true)
	return limitPreview(mux, allowedHosts)
}

func (api delivery) register(mux *http.ServeMux, origins originPolicy) {
	for _, route := range []struct {
		path string
		kind store.Kind
	}{
		{"entries", store.Entry},
		{"assets", store.Asset},
	} {
		for _, prefix := range prefixes {
			handler := origins.read(api.handler(route.kind))
			for _, path := range []string{prefix + route.path, prefix + route.path + "/{id}"} {
				mux.HandleFunc("GET "+path, handler)
				mux.HandleFunc("OPTIONS "+path, origins.preflight)
			}
		}
	}
}

type delivery struct {
	database           *store.Store
	library            *files.Library
	defaultEnvironment string
	view               store.View
}

func (api delivery) scope(r *http.Request) store.Scope {
	scope := store.Scope{Space: r.PathValue("space"), Environment: r.PathValue("environment")}
	if scope.Environment == "" {
		scope.Environment = api.defaultEnvironment
	}
	return scope
}

func (api delivery) handler(kind store.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope := api.scope(r)
		id := r.PathValue("id")
		query, err := parseQuery(r.URL.RawQuery, kind, id == "")
		if err != nil {
			writeError(w, http.StatusBadRequest, "InvalidQuery", "The query was invalid.", errorDetails{Reason: err.Error()})
			return
		}

		var result any
		err = api.database.Transact(r.Context(), func(tx *store.Tx) error {
			catalog, err := tx.Catalog(scope)
			if err != nil {
				return err
			}
			locale, err := selectLocale(catalog, query.locale)
			if err != nil {
				return err
			}
			if id != "" {
				item, err := readResource(tx, api.view, scope, kind, id, locale)
				if err != nil {
					return err
				}
				items := []resource{item}
				api.expandFiles(r, items)
				result = items[0]
				return nil
			}
			page, err := selectPage(tx, api.view, scope, kind, query, catalog, locale)
			if err != nil {
				return err
			}
			selected, err := compileSelection(query, kind, catalog)
			if err != nil {
				return fmt.Errorf("%w: %s", errInvalidSearch, err)
			}
			selected.narrowFields(page.Items)
			page.Includes, page.Errors, err = collectIncludes(tx, api.view, scope, page.Items, query.include, locale)
			if err != nil {
				return err
			}
			api.expandFiles(r, page.Items)
			if page.Includes != nil {
				api.expandFiles(r, page.Includes.Assets)
			}
			result, err = selected.apply(page)
			return err
		})
		switch {
		case errors.Is(err, errInvalidSearch):
			writeError(w, http.StatusBadRequest, "InvalidQuery", "The query was invalid.", errorDetails{Reason: err.Error()})
		case errors.Is(err, errUnknownLocale):
			writeError(w, http.StatusBadRequest, "UnknownLocale", "The requested locale is not configured.",
				errorDetails{Locale: query.locale})
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "NotFound", "The resource could not be found.",
				errorDetails{Type: string(kind), ID: id, Space: scope.Space, Environment: scope.Environment})
		case err != nil:
			writeError(w, http.StatusInternalServerError, "ServerError", "The request could not be completed.", errorDetails{})
		default:
			writeJSON(w, http.StatusOK, result)
		}
	}
}

func readResource(tx *store.Tx, view store.View, scope store.Scope, kind store.Kind, id string, locale localeSelection) (resource, error) {
	data, err := tx.GetSnapshot(view, store.Key{Scope: scope, Kind: kind, ID: id})
	if err != nil {
		return resource{}, err
	}
	return describeResource(scope, kind, data, locale), nil
}

// expandFiles gives local asset files a URL that the client can fetch.
func (api delivery) expandFiles(r *http.Request, items []resource) {
	base := api.library.Base(r)
	for i := range items {
		if items[i].Sys.Type != store.Asset {
			continue
		}
		switch fields := items[i].Fields.(type) {
		case seed.Fields:
			items[i].Fields = api.library.ExpandFields(base, fields)
		case map[string]json.RawMessage:
			// The locale is resolved, so this map belongs to the response.
			if file, found := fields["file"]; found {
				fields["file"] = api.library.Expand(base, file)
			}
		}
	}
}

func writeError(w http.ResponseWriter, status int, id, message string, details errorDetails) {
	writeJSON(w, status, apiError{
		Sys: responseSys{Type: "Error", ID: id}, Message: message, Details: details,
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/vnd.contentful.delivery.v1+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
