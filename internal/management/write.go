package management

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const (
	versionHeader     = "X-Contentful-Version"
	contentTypeHeader = "X-Contentful-Content-Type"
)

func (api management) writeEntry(w http.ResponseWriter, r *http.Request) {
	fields, err := decodeFields(r.Body)
	if err != nil {
		writeError(w, err)
		return
	}
	version, err := requestVersion(r.Header)
	if err != nil {
		writeError(w, err)
		return
	}
	id := r.PathValue("id")
	if r.Method == http.MethodPost {
		if version != 0 {
			writeError(w, invalid(versionHeader+" is not used when creating an entry."))
			return
		}
		id = rand.Text()
	}
	if !seed.ValidID(id) {
		writeError(w, invalid("Invalid entry ID."))
		return
	}
	contentType := r.Header.Get(contentTypeHeader)

	api.run(w, r, func(tx *store.Tx, scope store.Scope, catalog store.Catalog) (int, any, error) {
		key := entryKey(scope, id)
		resource, err := tx.Get(key)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, nil, err
		}
		found := err == nil
		now := time.Now().UTC()
		var status int
		switch {
		case version != 0:
			if !found {
				return 0, nil, sql.ErrNoRows
			}
			if err := checkVersion(resource.Version, version); err != nil {
				return 0, nil, err
			}
			if contentType != "" && contentType != resource.ContentType {
				return 0, nil, invalid("An entry's content type cannot be changed.")
			}
			resource.Version++
			if now.After(resource.UpdatedAt) {
				resource.UpdatedAt = now
			}
			status = http.StatusOK
		case found:
			if contentType == "" {
				return 0, nil, invalid(versionHeader + " is required when updating an entry.")
			}
			return 0, nil, conflict("An entry with that ID already exists.")
		default:
			if !hasContentType(catalog, contentType) {
				return 0, nil, invalid(contentTypeHeader + " must identify a seeded content type.")
			}
			resource = seed.Resource{
				ID: id, ContentType: contentType, Version: 1, CreatedAt: now, UpdatedAt: now,
			}
			status = http.StatusCreated
		}
		if err := validateFieldLocales(fields, catalog.Locales); err != nil {
			return 0, nil, err
		}
		resource.Draft = fields
		if err := tx.Save(scope, store.Entry, resource); err != nil {
			return 0, nil, err
		}
		response := describeEntry(scope, resource)
		event := "save"
		if status == http.StatusCreated {
			event = "create"
		}
		if err := enqueueEntryEvent(tx, key, event, response); err != nil {
			return 0, nil, err
		}
		return status, response, nil
	})
}

func (api management) deleteEntry(w http.ResponseWriter, r *http.Request) {
	version, err := requestVersion(r.Header)
	if err != nil {
		writeError(w, err)
		return
	}
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		key := entryKey(scope, r.PathValue("id"))
		resource, err := tx.Get(key)
		if err != nil {
			return 0, nil, err
		}
		if version != 0 {
			if err := checkVersion(resource.Version, version); err != nil {
				return 0, nil, err
			}
		}
		if resource.Published != nil {
			return 0, nil, conflict("Unpublish the entry before deleting it.")
		}
		if err := tx.Delete(key); err != nil {
			return 0, nil, err
		}
		tombstone := describeEntry(scope, resource).Sys
		tombstone.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if err := enqueueEntryEvent(tx, key, "delete", entryTombstone(tombstone)); err != nil {
			return 0, nil, err
		}
		return http.StatusNoContent, nil, nil
	})
}

func decodeFields(body io.Reader) (seed.Fields, error) {
	var payload struct {
		Fields seed.Fields     `json:"fields"`
		Sys    json.RawMessage `json:"sys"`
	}
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil, invalid(fmt.Sprintf("Invalid entry payload: %v", err))
	}
	if payload.Fields == nil {
		return nil, invalid("The entry payload must contain a fields object.")
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, invalid("The entry payload must contain one JSON object.")
	}
	return payload.Fields, nil
}

func requestVersion(header http.Header) (int, error) {
	values := header.Values(versionHeader)
	if len(values) == 0 {
		return 0, nil
	}
	version, err := strconv.Atoi(values[0])
	if len(values) != 1 || err != nil || version < 1 {
		return 0, invalid(versionHeader + " must contain a positive integer.")
	}
	return version, nil
}

func checkVersion(current, supplied int) error {
	if supplied == current {
		return nil
	}
	return &apiError{
		status: http.StatusConflict, kind: "VersionMismatch", message: "The entry version has changed.",
		details: map[string]int{"expected": current, "provided": supplied},
	}
}

func hasContentType(catalog store.Catalog, id string) bool {
	for _, model := range catalog.ContentTypes {
		if model.ID == id {
			return true
		}
	}
	return false
}

func validateFieldLocales(fields seed.Fields, locales []seed.Locale) error {
	codes := make(map[string]bool, len(locales))
	for _, locale := range locales {
		codes[locale.Code] = true
	}
	for field, translations := range fields {
		if !seed.ValidID(field) || translations == nil {
			return invalid(fmt.Sprintf("Field %q must be an object keyed by locale.", field))
		}
		for code := range translations {
			if !codes[code] {
				return invalid(fmt.Sprintf("Field %q uses unknown locale %q.", field, code))
			}
		}
	}
	return nil
}
