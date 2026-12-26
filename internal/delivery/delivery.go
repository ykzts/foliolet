// Package delivery serves published Contentful Delivery API resources.
package delivery

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const (
	collectionLimit     = 100
	defaultIncludeDepth = 1
	maxIncludeDepth     = 10
)

// Register adds entry and asset routes with the startup environment as the
// shorthand for paths that omit an environment.
func Register(mux *http.ServeMux, database *store.Store, defaultEnvironment string) {
	api := delivery{database: database, defaultEnvironment: defaultEnvironment}
	for _, route := range []struct {
		path string
		kind store.Kind
	}{
		{"entries", store.Entry},
		{"assets", store.Asset},
	} {
		for _, prefix := range []string{"/spaces/{space}/", "/spaces/{space}/environments/{environment}/"} {
			handler := api.handler(route.kind)
			mux.HandleFunc("GET "+prefix+route.path, handler)
			mux.HandleFunc("GET "+prefix+route.path+"/{id}", handler)
		}
	}
}

type delivery struct {
	database           *store.Store
	defaultEnvironment string
}

func (api delivery) handler(kind store.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scope := store.Scope{Space: r.PathValue("space"), Environment: r.PathValue("environment")}
		if scope.Environment == "" {
			scope.Environment = api.defaultEnvironment
		}
		id := r.PathValue("id")
		query, err := parseQuery(r.URL.RawQuery, id == "" && kind == store.Entry)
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
			locale, err := selectLocale(catalog.Locales, query.locale)
			if err != nil {
				return err
			}
			if id != "" {
				item, err := readPublished(tx, scope, kind, id, locale)
				if err != nil {
					return err
				}
				result = item
				return nil
			}
			items, err := listPublished(tx, scope, kind, query.id, locale)
			if err != nil {
				return err
			}
			page := collection{
				Sys: responseSys{Type: "Array"}, Total: len(items), Skip: 0,
				Limit: collectionLimit, Items: items[:min(len(items), collectionLimit)],
			}
			page.Includes, page.Errors, err = collectIncludes(tx, scope, page.Items, query.include, locale)
			if err != nil {
				return err
			}
			result = page
			return nil
		})
		switch {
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

type deliveryQuery struct {
	id      string
	locale  string
	include int
}

func parseQuery(raw string, entryCollection bool) (deliveryQuery, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return deliveryQuery{}, fmt.Errorf("malformed query parameters: %w", err)
	}
	var parsed deliveryQuery
	if entryCollection {
		parsed.include = defaultIncludeDepth
	}
	for _, name := range slices.Sorted(maps.Keys(query)) {
		values := query[name]
		switch {
		case name == "access_token":
			// Local credentials are accepted as a transport option.
		case name == "sys.id" && entryCollection:
			if len(values) != 1 || !seed.ValidID(values[0]) {
				return deliveryQuery{}, errors.New("sys.id expects one resource ID")
			}
			parsed.id = values[0]
		case name == "locale":
			if len(values) != 1 || values[0] == "" {
				return deliveryQuery{}, errors.New("locale expects one locale code")
			}
			parsed.locale = values[0]
		case name == "include" && entryCollection:
			if len(values) != 1 {
				return deliveryQuery{}, errors.New("include expects one depth")
			}
			depth, err := strconv.Atoi(values[0])
			if err != nil || depth < 0 || depth > maxIncludeDepth {
				return deliveryQuery{}, fmt.Errorf("include expects an integer from 0 to %d", maxIncludeDepth)
			}
			parsed.include = depth
		default:
			return deliveryQuery{}, fmt.Errorf("unsupported query option %q", name)
		}
	}
	return parsed, nil
}

func readPublished(tx *store.Tx, scope store.Scope, kind store.Kind, id string, locale localeSelection) (resource, error) {
	data, err := tx.Get(store.Key{Scope: scope, Kind: kind, ID: id})
	if err != nil {
		return resource{}, err
	}
	if data.Published == nil {
		return resource{}, sql.ErrNoRows
	}
	return publishedResource(scope, kind, data, locale), nil
}

func listPublished(tx *store.Tx, scope store.Scope, kind store.Kind, filter string, locale localeSelection) ([]resource, error) {
	items := make([]resource, 0)
	if filter != "" {
		item, err := readPublished(tx, scope, kind, filter, locale)
		if errors.Is(err, sql.ErrNoRows) {
			return items, nil
		}
		if err != nil {
			return nil, err
		}
		return append(items, item), nil
	}
	resources, err := tx.List(scope, kind)
	if err != nil {
		return nil, err
	}
	for _, data := range resources {
		if data.Published != nil {
			items = append(items, publishedResource(scope, kind, data, locale))
		}
	}
	return items, nil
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
