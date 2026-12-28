package delivery

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"

	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const (
	maxGraphQLRequest = 1 << 20
	maxGraphQLCost    = 100_000
)

// RegisterGraphQL serves the activated content types and executes each query in
// a single transaction over the published Delivery data. It rejects
// selections of drafts, because its clients can be on any site.
func RegisterGraphQL(mux *http.ServeMux, database *store.Store, library *files.Library, fixture *seed.Seed) {
	registerGraphQL(mux, database, library, fixture, anyOrigin, false)
}

// registerGraphQL lets queries select drafts if allowPreview is set. Fields
// without a preview argument still read the published data.
func registerGraphQL(mux *http.ServeMux, database *store.Store, library *files.Library, fixture *seed.Seed, origins originPolicy, allowPreview bool) {
	scope := store.Scope{Space: fixture.Space, Environment: fixture.Environment}
	var schemas graphSchemaCache
	handle := func(w http.ResponseWriter, r *http.Request) {
		origins.allow(w, r)
		switch r.Method {
		case http.MethodOptions:
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
			w.Header().Set("Access-Control-Allow-Headers", allowedHeaders)
			w.WriteHeader(http.StatusNoContent)
			return
		case http.MethodGet, http.MethodPost:
		default:
			w.Header().Set("Allow", "GET, POST, OPTIONS")
			writeGraphQLError(w, http.StatusMethodNotAllowed, "GraphQL accepts GET and POST requests")
			return
		}

		environment := r.PathValue("environment")
		if r.PathValue("space") != scope.Space || (environment != "" && environment != scope.Environment) {
			writeGraphQLError(w, http.StatusNotFound, "GraphQL space or environment not found")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxGraphQLRequest)
		request, status, err := readGraphQLRequest(r)
		if err != nil {
			writeGraphQLError(w, status, err.Error())
			return
		}

		var response graphResponse
		err = database.Transact(r.Context(), func(tx *store.Tx) error {
			catalog, err := tx.Catalog(scope)
			if err != nil {
				return err
			}
			schema, err := schemas.get(catalog.ContentTypes)
			if err != nil {
				response.Errors = gqlerror.List{gqlerror.Errorf("Cannot build GraphQL schema: %s", err)}
				return nil
			}
			operation, validationErrors := request.prepare(schema.document)
			if len(validationErrors) != 0 {
				response.Errors = validationErrors
				return nil
			}
			read := &graphRead{
				tx: tx, scope: scope, catalog: catalog, library: library, assetBase: library.Base(r),
				locales: make(map[string]localeSelection), allowPreview: allowPreview,
			}
			execution := graphExecution{schema: schema, operation: operation, read: read, remaining: maxGraphQLCost}
			data := execution.object("Query", nil, operation.Operation.SelectionSet, nil)
			response = graphResponse{Data: &data, Errors: execution.errors}
			return nil
		})
		if err != nil {
			writeGraphQLError(w, http.StatusInternalServerError, "The GraphQL request could not be completed")
			return
		}
		writeGraphQL(w, http.StatusOK, &response)
	}

	const path = "/content/v1/spaces/{space}"
	mux.HandleFunc(path, handle)
	mux.HandleFunc(path+"/environments/{environment}", handle)
}

// graphSchemaCache keeps the schema of the latest content types, because most
// queries follow each other without a change of the model.
type graphSchemaCache struct {
	mutex  sync.Mutex
	built  bool
	models []seed.ContentType
	schema *graphSchema
	err    error
}

func (cache *graphSchemaCache) get(models []seed.ContentType) (*graphSchema, error) {
	cache.mutex.Lock()
	defer cache.mutex.Unlock()
	if !cache.built || !reflect.DeepEqual(models, cache.models) {
		cache.schema, cache.err = buildGraphQLSchema(models)
		cache.built, cache.models = true, models
	}
	return cache.schema, cache.err
}

func readGraphQLRequest(r *http.Request) (*graphRequest, int, error) {
	if len(r.URL.RawQuery) > maxGraphQLRequest {
		return nil, http.StatusRequestURITooLong, errors.New("GraphQL request is too large")
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("Malformed GraphQL query parameters")
	}
	for _, preview := range params["preview"] {
		if preview != "false" {
			return nil, http.StatusBadRequest, errors.New("The preview query parameter is unsupported. Set the preview argument of a GraphQL field")
		}
	}

	var body graphRequest
	if r.Method == http.MethodPost {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			return nil, http.StatusUnsupportedMediaType, errors.New("GraphQL POST requires application/json")
		}
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		err = decoder.Decode(&body)
		if err == nil {
			if err = decoder.Decode(new(json.RawMessage)); err == io.EOF {
				err = nil
			} else if err == nil {
				err = errors.New("expected a single JSON object")
			}
		}
		if err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				return nil, http.StatusRequestEntityTooLarge, errors.New("GraphQL request is too large")
			}
			return nil, http.StatusBadRequest, errors.New("Malformed GraphQL request body")
		}
	} else {
		body.Query = params.Get("query")
		body.OperationName = params.Get("operationName")
		if variables := params.Get("variables"); variables != "" {
			decoder := json.NewDecoder(strings.NewReader(variables))
			decoder.UseNumber()
			if err := decoder.Decode(&body.Variables); err != nil || !json.Valid([]byte(variables)) {
				return nil, http.StatusBadRequest, errors.New("Malformed GraphQL variables")
			}
		}
	}
	if strings.TrimSpace(body.Query) == "" {
		return nil, http.StatusBadRequest, errors.New("A GraphQL query is required")
	}
	return &body, http.StatusOK, nil
}

func writeGraphQLError(w http.ResponseWriter, status int, message string) {
	writeGraphQL(w, status, &graphResponse{Errors: gqlerror.List{gqlerror.Errorf("%s", message)}})
}

func writeGraphQL(w http.ResponseWriter, status int, response *graphResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}
