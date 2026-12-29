package management

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func (api management) changePublication(kind store.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		publishing := r.Method == http.MethodPut
		version, err := requestVersion(r.Header)
		if err != nil {
			writeError(w, err)
			return
		}
		if publishing && version == nil {
			writeError(w, invalid(versionHeader+" is required when publishing an "+noun(kind)+"."))
			return
		}
		if err := validatePublicationBody(string(kind), r.Body); err != nil {
			writeError(w, err)
			return
		}
		api.run(w, r, func(tx *store.Tx, scope store.Scope, catalog store.Catalog) (int, any, error) {
			key := store.Key{Scope: scope, Kind: kind, ID: r.PathValue("id")}
			resource, err := tx.Get(key)
			if err != nil {
				return 0, nil, err
			}
			if err := checkVersion(noun(kind), resource.Version, version); err != nil {
				return 0, nil, err
			}

			if now := time.Now().UTC(); now.After(resource.UpdatedAt) {
				resource.UpdatedAt = now
			}
			if publishing {
				if kind == store.Asset {
					err = validateAssetFiles(resource, catalog)
				} else {
					err = validateEntry(tx, scope, resource, catalog)
				}
				if err != nil {
					return 0, nil, err
				}
				resource.Published = &seed.Publication{
					Fields: resource.Draft.Clone(), Tags: resource.DraftTags,
					PublishedVersion: resource.Version, PublishedAt: resource.UpdatedAt,
				}
				if resource.History.Counter == 0 {
					resource.History.FirstPublishedAt = resource.UpdatedAt
				}
				resource.History.Counter++
				resource.History.Revision++
			} else {
				if resource.Published == nil {
					return 0, nil, sql.ErrNoRows
				}
				resource.Published = nil
			}
			resource.Version++
			if err := tx.SavePublication(scope, kind, resource); err != nil {
				return 0, nil, err
			}
			response := api.describeResource(r, scope, kind, resource)
			if publishing {
				err = enqueueEvent(tx, key, "publish", response)
			} else {
				err = enqueueEvent(tx, key, "unpublish", tombstone(response.Sys))
			}
			if err != nil {
				return 0, nil, err
			}
			return http.StatusOK, response, nil
		})
	}
}

func validatePublicationBody(resource string, body io.Reader) error {
	decoder := json.NewDecoder(body)
	var payload json.RawMessage
	err := decoder.Decode(&payload)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil && bytes.Equal(payload, []byte("null")) {
		if err := decoder.Decode(&payload); errors.Is(err, io.EOF) {
			return nil
		}
	}
	return invalid(resource + " publication only supports an empty request body.")
}

func emptyValue(value json.RawMessage) bool {
	switch string(bytes.TrimSpace(value)) {
	case "", "null", `""`:
		return true
	}
	if value := bytes.TrimSpace(value); len(value) >= 2 && value[0] == '[' {
		return len(bytes.TrimSpace(value[1:len(value)-1])) == 0
	}
	return false
}
