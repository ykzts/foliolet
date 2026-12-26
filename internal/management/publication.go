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
		if publishing && version == 0 {
			writeError(w, invalid(versionHeader+" is required when publishing an "+noun(kind)+"."))
			return
		}
		if err := validatePublicationBody(kind, r.Body); err != nil {
			writeError(w, err)
			return
		}
		api.run(w, r, func(tx *store.Tx, scope store.Scope, catalog store.Catalog) (int, any, error) {
			key := store.Key{Scope: scope, Kind: kind, ID: r.PathValue("id")}
			resource, err := tx.Get(key)
			if err != nil {
				return 0, nil, err
			}
			if version != 0 {
				if err := checkVersion(noun(kind), resource.Version, version); err != nil {
					return 0, nil, err
				}
			}

			if now := time.Now().UTC(); now.After(resource.UpdatedAt) {
				resource.UpdatedAt = now
			}
			if publishing {
				validate := validateRequiredFields
				if kind == store.Asset {
					validate = validateAssetFiles
				}
				if err := validate(resource, catalog); err != nil {
					return 0, nil, err
				}
				resource.Published = &seed.Publication{
					Fields: resource.Draft.Clone(), PublishedVersion: resource.Version, PublishedAt: resource.UpdatedAt,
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
			if err := tx.Save(scope, kind, resource); err != nil {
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

func validatePublicationBody(kind store.Kind, body io.Reader) error {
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
	return invalid(string(kind) + " publication only supports an empty request body.")
}

type missingField struct {
	Name    string   `json:"name"`
	Path    []string `json:"path"`
	Details string   `json:"details"`
}

func validateRequiredFields(resource seed.Resource, catalog store.Catalog) error {
	var missing []missingField
	for _, model := range catalog.ContentTypes {
		if model.ID != resource.ContentType {
			continue
		}
		for _, field := range model.Fields {
			if !field.Required {
				continue
			}
			for _, locale := range catalog.Locales {
				if !locale.Default && (!field.Localized || locale.Optional) {
					continue
				}
				if emptyValue(resource.Draft[field.ID][locale.Code]) {
					missing = append(missing, missingField{
						Name: "required", Path: []string{"fields", field.ID, locale.Code},
						Details: "The field is required.",
					})
				}
			}
		}
		break
	}
	return validationFailure(missing)
}

func validationFailure(missing []missingField) error {
	if len(missing) == 0 {
		return nil
	}
	return &apiError{
		status: http.StatusUnprocessableEntity, kind: "ValidationFailed",
		message: "Validation error", details: map[string][]missingField{"errors": missing},
	}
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
