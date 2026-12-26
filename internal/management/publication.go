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

func (api management) changePublication(w http.ResponseWriter, r *http.Request) {
	publishing := r.Method == http.MethodPut
	version, err := requestVersion(r.Header)
	if err != nil {
		writeError(w, err)
		return
	}
	if publishing && version == 0 {
		writeError(w, invalid(versionHeader+" is required when publishing an entry."))
		return
	}
	if err := validatePublicationBody(r.Body); err != nil {
		writeError(w, err)
		return
	}
	api.run(w, r, func(tx *store.Tx, scope store.Scope, catalog store.Catalog) (int, any, error) {
		key := entryKey(scope, r.PathValue("id"))
		entry, err := tx.Get(key)
		if err != nil {
			return 0, nil, err
		}
		if version != 0 {
			if err := checkVersion(entry.Version, version); err != nil {
				return 0, nil, err
			}
		}

		if now := time.Now().UTC(); now.After(entry.UpdatedAt) {
			entry.UpdatedAt = now
		}
		if publishing {
			if err := validateRequiredFields(entry, catalog); err != nil {
				return 0, nil, err
			}
			entry.Published = &seed.Publication{
				Fields: entry.Draft.Clone(), PublishedVersion: entry.Version, PublishedAt: entry.UpdatedAt,
			}
			if entry.History.Counter == 0 {
				entry.History.FirstPublishedAt = entry.UpdatedAt
			}
			entry.History.Counter++
			entry.History.Revision++
		} else {
			if entry.Published == nil {
				return 0, nil, sql.ErrNoRows
			}
			entry.Published = nil
		}
		entry.Version++
		if err := tx.Save(scope, store.Entry, entry); err != nil {
			return 0, nil, err
		}
		response := describeEntry(scope, entry)
		if publishing {
			err = enqueueEntryEvent(tx, key, "publish", response)
		} else {
			err = enqueueEntryEvent(tx, key, "unpublish", entryTombstone(response.Sys))
		}
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, response, nil
	})
}

func validatePublicationBody(body io.Reader) error {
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
	return invalid("Entry publication only supports an empty request body.")
}

type missingField struct {
	Name    string   `json:"name"`
	Path    []string `json:"path"`
	Details string   `json:"details"`
}

func validateRequiredFields(entry seed.Resource, catalog store.Catalog) error {
	var missing []missingField
	for _, model := range catalog.ContentTypes {
		if model.ID != entry.ContentType {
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
				if emptyValue(entry.Draft[field.ID][locale.Code]) {
					missing = append(missing, missingField{
						Name: "required", Path: []string{"fields", field.ID, locale.Code},
						Details: "The field is required.",
					})
				}
			}
		}
		break
	}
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
