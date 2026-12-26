package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/ccbrown/api-fu/graphql"
	"github.com/ykzts/foliolet/internal/files"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const (
	maxGraphQLRequest = 1 << 20
	maxGraphQLCost    = 100_000
)

type graphReadKey struct{}

// RegisterGraphQL serves the immutable startup model and executes each query
// against a single transaction over the published Delivery data.
func RegisterGraphQL(mux *http.ServeMux, database *store.Store, library *files.Library, fixture *seed.Seed) {
	scope := store.Scope{Space: fixture.Space, Environment: fixture.Environment}
	catalog := store.Catalog{Locales: fixture.Locales, ContentTypes: fixture.ContentTypes}
	schema, schemaErr := buildGraphQLSchema(catalog.ContentTypes)
	handle := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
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
		if schemaErr != nil {
			writeGraphQLError(w, http.StatusOK, "Cannot build GraphQL schema: "+schemaErr.Error())
			return
		}

		request.Schema = schema
		document, validationErrors := graphql.ParseAndValidate(request.Query, schema, nil,
			request.ValidateCost(maxGraphQLCost, nil, graphql.FieldCost{Resolver: 1}))
		if len(validationErrors) != 0 {
			writeGraphQL(w, http.StatusOK, &graphql.Response{Errors: validationErrors})
			return
		}
		request.Document = document

		var response *graphql.Response
		err = database.Transact(r.Context(), func(tx *store.Tx) error {
			read := &graphRead{
				tx: tx, scope: scope, catalog: catalog, library: library, assetBase: library.Base(r),
				locales: make(map[string]localeSelection),
			}
			request.Context = context.WithValue(r.Context(), graphReadKey{}, read)
			response = graphql.Execute(request)
			return nil
		})
		if err != nil {
			writeGraphQLError(w, http.StatusInternalServerError, "The GraphQL request could not be completed")
			return
		}
		writeGraphQL(w, http.StatusOK, response)
	}

	const path = "/content/v1/spaces/{space}"
	mux.HandleFunc(path, handle)
	mux.HandleFunc(path+"/environments/{environment}", handle)
}

func readGraphQLRequest(r *http.Request) (*graphql.Request, int, error) {
	if len(r.URL.RawQuery) > maxGraphQLRequest {
		return nil, http.StatusRequestURITooLong, errors.New("GraphQL request is too large")
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, http.StatusBadRequest, errors.New("Malformed GraphQL query parameters")
	}
	for _, preview := range params["preview"] {
		if preview != "false" {
			return nil, http.StatusBadRequest, errGraphQLPreview
		}
	}

	var body struct {
		Query         string         `json:"query"`
		OperationName string         `json:"operationName"`
		Variables     map[string]any `json:"variables"`
	}
	if r.Method == http.MethodPost {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			return nil, http.StatusUnsupportedMediaType, errors.New("GraphQL POST requires application/json")
		}
		decoder := json.NewDecoder(r.Body)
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
			if err := json.Unmarshal([]byte(variables), &body.Variables); err != nil {
				return nil, http.StatusBadRequest, errors.New("Malformed GraphQL variables")
			}
		}
	}
	if strings.TrimSpace(body.Query) == "" {
		return nil, http.StatusBadRequest, errors.New("A GraphQL query is required")
	}
	return &graphql.Request{
		Query: body.Query, OperationName: body.OperationName, VariableValues: body.Variables,
	}, http.StatusOK, nil
}

func writeGraphQLError(w http.ResponseWriter, status int, message string) {
	writeGraphQL(w, status, &graphql.Response{Errors: []*graphql.Error{{Message: message}}})
}

func writeGraphQL(w http.ResponseWriter, status int, response *graphql.Response) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}
