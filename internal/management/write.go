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
	"github.com/ykzts/foliolet/internal/systime"
)

const (
	versionHeader     = "X-Contentful-Version"
	contentTypeHeader = "X-Contentful-Content-Type"
)

func (api management) writeResource(kind store.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fields, err := decodeFields(kind, r.Body)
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
			if version != nil {
				writeError(w, invalid(versionHeader+" is not used when creating an "+noun(kind)+"."))
				return
			}
			id = rand.Text()
		}
		if !seed.ValidID(id) {
			writeError(w, invalid("Invalid "+noun(kind)+" ID."))
			return
		}
		var contentType string
		if kind == store.Entry {
			contentType = r.Header.Get(contentTypeHeader)
		} else {
			if err := validateAssetFields(fields); err != nil {
				writeError(w, err)
				return
			}
			fields = api.library.CollapseFields(fields)
		}

		api.run(w, r, func(tx *store.Tx, scope store.Scope, catalog store.Catalog) (int, any, error) {
			key := store.Key{Scope: scope, Kind: kind, ID: id}
			resource, err := tx.Get(key)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return 0, nil, err
			}
			found := err == nil
			now := time.Now().UTC()
			var status int
			switch {
			case version != nil:
				if !found {
					return 0, nil, sql.ErrNoRows
				}
				if err := checkVersion(noun(kind), resource.Version, version); err != nil {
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
				return 0, nil, missingVersion("An "+noun(kind), resource.Version)
			default:
				if _, activated := findContentType(catalog, contentType); kind == store.Entry && !activated {
					return 0, nil, invalid(contentTypeHeader + " must identify an activated content type.")
				}
				resource = seed.Resource{
					ID: id, ContentType: contentType, Version: 1, CreatedAt: now, UpdatedAt: now,
				}
				status = http.StatusCreated
			}
			if err := validateFieldLocales(fields, catalog.Locales); err != nil {
				return 0, nil, err
			}
			if kind == store.Entry {
				model, _ := findContentType(catalog, resource.ContentType)
				if err := validateEntryDraft(fields, model); err != nil {
					return 0, nil, err
				}
				if status == http.StatusCreated {
					// An invalid default prevents publication, not creation.
					applyDefaults(fields, model, catalog.Locales)
				}
			}
			resource.Draft = fields
			if err := tx.Save(scope, kind, resource); err != nil {
				return 0, nil, err
			}
			response := api.describeResource(r, scope, kind, resource)
			event := "save"
			if status == http.StatusCreated {
				event = "create"
			}
			if err := enqueueEvent(tx, key, event, response); err != nil {
				return 0, nil, err
			}
			return status, response, nil
		})
	}
}

func (api management) deleteResource(kind store.Kind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		version, err := requestVersion(r.Header)
		if err != nil {
			writeError(w, err)
			return
		}
		api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
			key := store.Key{Scope: scope, Kind: kind, ID: r.PathValue("id")}
			resource, err := tx.Get(key)
			if err != nil {
				return 0, nil, err
			}
			if err := checkVersion(noun(kind), resource.Version, version); err != nil {
				return 0, nil, err
			}
			if resource.Published != nil {
				return 0, nil, conflict("Unpublish the " + noun(kind) + " before deleting it.")
			}
			if err := tx.Delete(key); err != nil {
				return 0, nil, err
			}
			deleted := api.describeResource(r, scope, kind, resource).Sys
			deleted.UpdatedAt = systime.Format(time.Now().UTC())
			if err := enqueueEvent(tx, key, "delete", tombstone(deleted)); err != nil {
				return 0, nil, err
			}
			return http.StatusNoContent, nil, nil
		})
	}
}

func decodeFields(kind store.Kind, body io.Reader) (seed.Fields, error) {
	var payload struct {
		Fields   seed.Fields     `json:"fields"`
		Sys      json.RawMessage `json:"sys"`
		Metadata struct {
			Tags     []json.RawMessage `json:"tags"`
			Concepts []json.RawMessage `json:"concepts"`
		} `json:"metadata"`
	}
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil, invalid(fmt.Sprintf("Invalid %s payload: %v", noun(kind), err))
	}
	if payload.Fields == nil {
		return nil, invalid("The " + noun(kind) + " payload must contain a fields object.")
	}
	if len(payload.Metadata.Tags) > 0 || len(payload.Metadata.Concepts) > 0 {
		return nil, invalid("Assigning tags or concepts is not supported.")
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, invalid("The " + noun(kind) + " payload must contain one JSON object.")
	}
	return payload.Fields, nil
}

// requestVersion returns nil if the request does not specify a version. The
// Management SDK sends 0 for an update without one, which matches no resource.
func requestVersion(header http.Header) (*int, error) {
	values := header.Values(versionHeader)
	if len(values) == 0 {
		return nil, nil
	}
	version, err := strconv.Atoi(values[0])
	if len(values) != 1 || err != nil || version < 0 {
		return nil, invalid(versionHeader + " must contain a non-negative integer.")
	}
	return &version, nil
}

// checkVersion accepts requests that do not specify a version.
func checkVersion(resource string, current int, supplied *int) error {
	if supplied == nil || *supplied == current {
		return nil
	}
	return &apiError{
		status: http.StatusConflict, kind: "VersionMismatch", message: "The " + resource + " version has changed.",
		details: map[string]int{"expected": current, "provided": *supplied},
	}
}

// missingVersion rejects a PUT without a version for an ID that is in use.
// Contentful does not distinguish an update from a repeated creation either.
func missingVersion(resource string, current int) error {
	return &apiError{
		status: http.StatusConflict, kind: "VersionMismatch",
		message: resource + " with that ID already exists. Updating it requires " + versionHeader + ".",
		details: map[string]int{"expected": current},
	}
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
