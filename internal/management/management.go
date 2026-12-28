// Package management serves the entry, asset, and webhook subset of the
// Contentful CMA.
package management

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const mediaType = "application/vnd.contentful.management.v1+json"

// Handler selects CMA for Management SDK requests or an explicit CMA media
// type. Delivery shares the entry and asset GET paths and handles other requests.
// Hosts that could be public domains must be listed in allowedHosts.
func Handler(next http.Handler, database *store.Store, library *files.Library, defaultEnvironment string, allowExternalWebhooks bool, allowedHosts ...string) http.Handler {
	api := management{
		database: database, library: library, defaultEnvironment: defaultEnvironment,
		allowExternalWebhooks: allowExternalWebhooks, allowedHosts: allowedHosts,
	}
	mux := http.NewServeMux()
	const environment = "/spaces/{space}/environments/{environment}"
	mux.HandleFunc("GET /spaces/{space}", api.lookupSpace)
	mux.HandleFunc("GET "+environment, api.lookupEnvironment)
	mux.HandleFunc("GET "+environment+"/content_types/{id}", api.lookupContentType)
	for _, route := range []struct {
		path string
		kind store.Kind
	}{
		{environment + "/entries", store.Entry},
		{environment + "/assets", store.Asset},
	} {
		mux.HandleFunc("GET "+route.path, api.listResources(route.kind))
		mux.HandleFunc("GET "+route.path+"/{id}", api.getResource(route.kind))
		mux.HandleFunc("POST "+route.path, api.writeResource(route.kind))
		mux.HandleFunc("PUT "+route.path+"/{id}", api.writeResource(route.kind))
		mux.HandleFunc("DELETE "+route.path+"/{id}", api.deleteResource(route.kind))
		mux.HandleFunc("PUT "+route.path+"/{id}/published", api.changePublication(route.kind))
		mux.HandleFunc("DELETE "+route.path+"/{id}/published", api.changePublication(route.kind))
	}
	mux.HandleFunc("PUT "+environment+"/assets/{id}/files/{locale}/process", rejectProcessing)
	const definitions = "/spaces/{space}/webhook_definitions"
	mux.HandleFunc("GET "+definitions, api.listWebhooks)
	mux.HandleFunc("GET "+definitions+"/{id}", api.getWebhook)
	mux.HandleFunc("POST "+definitions, api.writeWebhook)
	mux.HandleFunc("PUT "+definitions+"/{id}", api.writeWebhook)
	mux.HandleFunc("DELETE "+definitions+"/{id}", api.deleteWebhook)
	const signingSecret = "/spaces/{space}/webhook_settings/signing_secret"
	mux.HandleFunc("GET "+signingSecret, api.getSigningSecret)
	mux.HandleFunc("PUT "+signingSecret, api.writeSigningSecret)
	mux.HandleFunc("DELETE "+signingSecret, api.deleteSigningSecret)
	mux.HandleFunc("/spaces/{space}/webhook_settings/retry_policy", rejectRetryPolicy)
	mux.HandleFunc("/spaces/{space}/webhooks/{id}/{report...}", rejectWebhookCalls)
	for _, scope := range []string{"/spaces/{space}", environment} {
		mux.HandleFunc(scope+"/uploads", rejectUpload)
		mux.HandleFunc(scope+"/uploads/{id}", rejectUpload)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sdk := r.Header.Get("X-Contentful-User-Agent")
		if strings.Contains(sdk, "sdk contentful-management.js/") ||
			strings.Contains(sdk, "sdk contentful-management-plain.js/") ||
			strings.Contains(r.Header.Get("Accept"), mediaType) ||
			strings.Contains(r.Header.Get("Content-Type"), mediaType) {
			if err := api.checkCaller(r); err != nil {
				writeError(w, err)
				return
			}
			mux.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type management struct {
	database              *store.Store
	library               *files.Library
	defaultEnvironment    string
	allowExternalWebhooks bool
	allowedHosts          []string
}

type action func(*store.Tx, store.Scope, store.Catalog) (int, any, error)

// run handles a request that has no query options.
func (api management) run(w http.ResponseWriter, r *http.Request, handle action) {
	if _, err := parseQuery(r.URL.RawQuery); err != nil {
		writeError(w, err)
		return
	}
	api.transact(w, r, handle)
}

func (api management) transact(w http.ResponseWriter, r *http.Request, handle action) {
	scope := store.Scope{Space: r.PathValue("space"), Environment: r.PathValue("environment")}
	if scope.Environment == "" {
		scope.Environment = api.defaultEnvironment
	}

	var status int
	var sequence int64
	var payload any
	err := api.database.Transact(r.Context(), func(tx *store.Tx) error {
		catalog, err := tx.Catalog(scope)
		if err != nil {
			return err
		}
		status, payload, err = handle(tx, scope, catalog)
		sequence = tx.EventSequence()
		return err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	if sequence != 0 {
		w.Header().Set("X-Foliolet-Event", api.database.EventID(sequence))
	}
	writeJSON(w, status, payload)
}

func (api management) lookupSpace(w http.ResponseWriter, r *http.Request) {
	api.run(w, r, func(_ *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		return http.StatusOK, namedResource{
			Sys: system{Type: "Space", ID: scope.Space, Version: 1}, Name: scope.Space,
		}, nil
	})
}

func (api management) lookupEnvironment(w http.ResponseWriter, r *http.Request) {
	api.run(w, r, func(_ *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		return http.StatusOK, namedResource{
			Sys:  system{Type: "Environment", ID: scope.Environment, Version: 1, Space: resourceLink("Space", scope.Space)},
			Name: scope.Environment,
		}, nil
	})
}

func (api management) lookupContentType(w http.ResponseWriter, r *http.Request) {
	api.run(w, r, func(_ *store.Tx, scope store.Scope, catalog store.Catalog) (int, any, error) {
		id := r.PathValue("id")
		for _, model := range catalog.ContentTypes {
			if model.ID == id {
				sys := scopedSystem(scope, "ContentType", id, 1)
				return http.StatusOK, contentTypeResponse{
					Sys: sys, Name: model.Name, Description: model.Description,
					DisplayField: model.DisplayField, Fields: append([]seed.FieldDefinition{}, model.Fields...),
				}, nil
			}
		}
		return 0, nil, sql.ErrNoRows
	})
}

func (api management) getResource(kind store.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
			resource, err := tx.Get(store.Key{Scope: scope, Kind: kind, ID: r.PathValue("id")})
			if err != nil {
				return 0, nil, err
			}
			return http.StatusOK, api.describeResource(r, scope, kind, resource), nil
		})
	}
}

func (api management) listResources(kind store.Kind) http.HandlerFunc {
	options := []string{"skip", "limit"}
	if kind == store.Entry {
		options = append(options, "content_type")
	}
	return func(w http.ResponseWriter, r *http.Request) {
		query, err := parseQuery(r.URL.RawQuery, options...)
		if err != nil {
			writeError(w, err)
			return
		}
		api.transact(w, r, func(tx *store.Tx, scope store.Scope, catalog store.Catalog) (int, any, error) {
			if query.contentType != "" && !slices.ContainsFunc(catalog.ContentTypes, func(model seed.ContentType) bool {
				return model.ID == query.contentType
			}) {
				return 0, nil, invalid(fmt.Sprintf("Unknown content type %q.", query.contentType))
			}
			resources, err := tx.List(scope, kind)
			if err != nil {
				return 0, nil, err
			}
			if query.contentType != "" {
				resources = slices.DeleteFunc(resources, func(resource seed.Resource) bool {
					return resource.ContentType != query.contentType
				})
			}
			return http.StatusOK, paginate(query, resources, func(resource seed.Resource) resourceResponse {
				return api.describeResource(r, scope, kind, resource)
			}), nil
		})
	}
}

// noun names a kind in error messages. Both nouns take the article "an".
func noun(kind store.Kind) string {
	return strings.ToLower(string(kind))
}

type apiError struct {
	status  int
	kind    string
	message string
	details any
}

func (err *apiError) Error() string { return err.message }

func invalid(message string) *apiError {
	return &apiError{status: http.StatusBadRequest, kind: "BadRequest", message: message}
}

func forbidden(message string) *apiError {
	return &apiError{status: http.StatusForbidden, kind: "AccessDenied", message: message}
}

func conflict(message string) *apiError {
	return &apiError{status: http.StatusConflict, kind: "Conflict", message: message}
}

func writeError(w http.ResponseWriter, err error) {
	var response *apiError
	if !errors.As(err, &response) {
		if errors.Is(err, sql.ErrNoRows) {
			response = &apiError{status: http.StatusNotFound, kind: "NotFound", message: "The resource could not be found."}
		} else {
			response = &apiError{status: http.StatusInternalServerError, kind: "ServerError", message: "The request could not be completed."}
		}
	}
	writeJSON(w, response.status, errorResponse{
		Sys: system{Type: "Error", ID: response.kind}, Message: response.message, Details: response.details,
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", mediaType)
	w.WriteHeader(status)
	if status != http.StatusNoContent {
		_ = json.NewEncoder(w).Encode(payload)
	}
}
