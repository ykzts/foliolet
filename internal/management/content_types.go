package management

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const maxContentTypeFields = 50

// fieldTypes and itemTypes are the types that Contentful accepts. Seeds can
// also use others, whose values are not checked.
var (
	fieldTypes = []string{
		"Symbol", "Text", "Integer", "Number", "Date", "Boolean", "Location", "Object",
		"RichText", "Link", "ResourceLink", "Array",
	}
	itemTypes = []string{"Symbol", "Link", "ResourceLink"}
	linkTypes = []string{string(store.Asset), string(store.Entry)}
)

// newFieldIDPattern follows the validation of the contentful-migration package,
// which is stricter for the new ID of a field than for existing IDs.
var newFieldIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

func (api management) listContentTypes(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery, "skip", "limit")
	if err != nil {
		writeError(w, err)
		return
	}
	api.transact(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		contentTypes, err := tx.ContentTypes(scope)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, paginate(query, contentTypes, func(contentType store.ContentType) contentTypeResponse {
			return describeContentType(scope, contentType)
		}), nil
	})
}

func (api management) listActivatedContentTypes(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery, "skip", "limit")
	if err != nil {
		writeError(w, err)
		return
	}
	api.transact(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		contentTypes, err := tx.ContentTypes(scope)
		if err != nil {
			return 0, nil, err
		}
		contentTypes = slices.DeleteFunc(contentTypes, func(contentType store.ContentType) bool {
			return contentType.Activated == nil
		})
		return http.StatusOK, paginate(query, contentTypes, func(contentType store.ContentType) contentTypeResponse {
			return describeActivatedContentType(scope, contentType)
		}), nil
	})
}

func (api management) getContentType(w http.ResponseWriter, r *http.Request) {
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		contentType, err := tx.ContentType(scope, r.PathValue("id"))
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, describeContentType(scope, contentType), nil
	})
}

func (api management) writeContentType(w http.ResponseWriter, r *http.Request) {
	input, err := decodeContentType(r.Body)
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
			writeError(w, invalid(versionHeader+" is not used when creating a content type."))
			return
		}
		// GraphQL names cannot start with a digit.
		id = "c" + rand.Text()
	}
	if !seed.ValidID(id) {
		writeError(w, invalid("Invalid content type ID."))
		return
	}

	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		contentType, err := tx.ContentType(scope, id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, nil, err
		}
		found := err == nil
		now := time.Now().UTC()
		status := http.StatusOK
		switch {
		case version != 0:
			if !found {
				return 0, nil, sql.ErrNoRows
			}
			if err := checkVersion("content type", contentType.Version, version); err != nil {
				return 0, nil, err
			}
			contentType.Version++
			if now.After(contentType.UpdatedAt) {
				contentType.UpdatedAt = now
			}
		case found:
			return 0, nil, conflict("A content type with that ID already exists.")
		default:
			contentType = store.ContentType{
				Draft: seed.ContentType{ID: id}, Version: 1, CreatedAt: now, UpdatedAt: now,
			}
			status = http.StatusCreated
		}
		if err := validationFailure("ValidationFailed", input.check(contentType, found)); err != nil {
			return 0, nil, err
		}
		contentType.RenamedFields = input.renamedFields(contentType)
		contentType.Draft = input.definition(id)
		if err := tx.SaveContentType(scope, contentType); err != nil {
			return 0, nil, err
		}
		return status, describeContentType(scope, contentType), nil
	})
}

func (api management) deleteContentType(w http.ResponseWriter, r *http.Request) {
	version, err := requestVersion(r.Header)
	if err != nil {
		writeError(w, err)
		return
	}
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		id := r.PathValue("id")
		contentType, err := tx.ContentType(scope, id)
		if err != nil {
			return 0, nil, err
		}
		if version != 0 {
			if err := checkVersion("content type", contentType.Version, version); err != nil {
				return 0, nil, err
			}
		}
		if contentType.Activated != nil {
			return 0, nil, invalid("Cannot delete published")
		}
		if err := tx.DeleteContentType(scope, id); err != nil {
			return 0, nil, err
		}
		return http.StatusNoContent, nil, nil
	})
}

// changeActivation activates the current draft or withdraws the activated
// definition. The status and message of a rejected deactivation or deletion are
// those of Contentful.
func (api management) changeActivation(w http.ResponseWriter, r *http.Request) {
	activating := r.Method == http.MethodPut
	version, err := requestVersion(r.Header)
	if err != nil {
		writeError(w, err)
		return
	}
	if activating && version == 0 {
		writeError(w, invalid(versionHeader+" is required when activating a content type."))
		return
	}
	if err := validatePublicationBody("ContentType", r.Body); err != nil {
		writeError(w, err)
		return
	}
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		id := r.PathValue("id")
		contentType, err := tx.ContentType(scope, id)
		if err != nil {
			return 0, nil, err
		}
		if version != 0 {
			if err := checkVersion("content type", contentType.Version, version); err != nil {
				return 0, nil, err
			}
		}
		if now := time.Now().UTC(); now.After(contentType.UpdatedAt) {
			contentType.UpdatedAt = now
		}
		if activating {
			if err := tx.ConvertEntryFields(scope, id, removedFields(contentType), contentType.RenamedFields); err != nil {
				return 0, nil, err
			}
			contentType.RenamedFields = nil
			definition := contentType.Draft
			contentType.Activated = &definition
			contentType.PublishedVersion, contentType.PublishedAt = contentType.Version, contentType.UpdatedAt
			if contentType.PublishedCounter == 0 {
				contentType.FirstPublishedAt = contentType.UpdatedAt
			}
			contentType.PublishedCounter++
		} else {
			if contentType.Activated == nil {
				return 0, nil, invalid("Not published")
			}
			used, err := tx.HasEntries(scope, id)
			if err != nil {
				return 0, nil, err
			}
			if used {
				return 0, nil, invalid("Content Type has entries")
			}
			contentType.Activated, contentType.RenamedFields = nil, nil
		}
		contentType.Version++
		if err := tx.SaveContentType(scope, contentType); err != nil {
			return 0, nil, err
		}
		return http.StatusOK, describeContentType(scope, contentType), nil
	})
}

// removedFields lists the activated fields that the draft no longer has.
func removedFields(contentType store.ContentType) []string {
	if contentType.Activated == nil {
		return nil
	}
	var removed []string
	for _, field := range contentType.Activated.Fields {
		if _, kept := findField(&contentType.Draft, contentType.DraftFieldID(field.ID)); !kept {
			removed = append(removed, field.ID)
		}
	}
	return removed
}

// activatedField finds the activated definition of a field in the draft.
func activatedField(contentType store.ContentType, id string) (seed.FieldDefinition, bool) {
	if contentType.Activated != nil {
		for _, field := range contentType.Activated.Fields {
			if contentType.DraftFieldID(field.ID) == id {
				return field, true
			}
		}
	}
	return seed.FieldDefinition{}, false
}

// findField accepts a missing definition.
func findField(definition *seed.ContentType, id string) (seed.FieldDefinition, bool) {
	if definition != nil {
		for _, field := range definition.Fields {
			if field.ID == id {
				return field, true
			}
		}
	}
	return seed.FieldDefinition{}, false
}

type contentTypeInput struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	DisplayField string          `json:"displayField"`
	Fields       []fieldInput    `json:"fields"`
	Sys          json.RawMessage `json:"sys"`
}

// fieldInput marks a field for removal with Deleted. As in Contentful, the
// saved draft does not contain the field. NewID replaces the ID of a field.
type fieldInput struct {
	seed.FieldDefinition
	NewID   *string `json:"newId"`
	Deleted bool    `json:"deleted"`
}

// savedID is the ID of the field in the saved draft.
func (field fieldInput) savedID() string {
	if field.NewID != nil {
		return *field.NewID
	}
	return field.ID
}

func decodeContentType(body io.Reader) (contentTypeInput, error) {
	var input contentTypeInput
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return contentTypeInput{}, invalid(fmt.Sprintf("Invalid content type payload: %v", err))
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return contentTypeInput{}, invalid("The content type payload must contain one JSON object.")
	}
	return input, nil
}

func (input contentTypeInput) definition(id string) seed.ContentType {
	definition := seed.ContentType{
		ID: id, Name: input.Name, Description: input.Description, DisplayField: input.DisplayField,
	}
	for _, field := range input.Fields {
		if field.Deleted {
			continue
		}
		saved := field.FieldDefinition
		saved.ID = field.savedID()
		definition.Fields = append(definition.Fields, saved)
		if field.ID == input.DisplayField {
			definition.DisplayField = saved.ID
		}
	}
	return definition
}

// renamedFields maps activated IDs to those of the new draft, including fields
// that an earlier update has renamed since the last activation.
func (input contentTypeInput) renamedFields(current store.ContentType) map[string]string {
	var renamed map[string]string
	for _, field := range input.Fields {
		activated, active := activatedField(current, field.ID)
		if !active || field.Deleted || activated.ID == field.savedID() {
			continue
		}
		if renamed == nil {
			renamed = make(map[string]string)
		}
		renamed[activated.ID] = field.savedID()
	}
	return renamed
}

// check reports why the input cannot replace the draft of a content type. Seeds
// can leave out properties that Contentful requires. To keep such a content type
// editable, properties that the current draft lacks as well are accepted.
// A draft already over the field limit can be edited without growing it.
func (input contentTypeInput) check(current store.ContentType, exists bool) []validationError {
	var problems []validationError
	if strings.TrimSpace(input.Name) == "" && !(exists && current.Draft.Name == "") {
		problems = append(problems, missingProperty(nil, "name"))
	}
	if input.Fields == nil {
		return append(problems, missingProperty(nil, "fields"))
	}

	supplied := make(map[string]bool, len(input.Fields))
	for _, field := range input.Fields {
		supplied[field.ID] = true
	}
	ids := make(map[string]bool, len(input.Fields))
	newIDs := make(map[string]bool)
	for i, field := range input.Fields {
		path := []any{"fields", i}
		if ids[field.ID] {
			problems = append(problems, usedFieldID(path, "id", field.ID, "Field IDs must be unique"))
			continue
		}
		ids[field.ID] = true
		activated, active := activatedField(current, field.ID)
		if field.Deleted {
			if active && !activated.Omitted {
				problems = append(problems, notOmitted(path, field.ID))
			}
			continue
		}
		problems = append(problems, checkFieldDefinition(path, field.FieldDefinition, current.Draft)...)
		id, property := field.savedID(), "id"
		if field.NewID != nil {
			property = "newId"
		}
		_, reserved := findField(current.Activated, id)
		switch {
		case field.NewID != nil && !newFieldIDPattern.MatchString(id):
			problems = append(problems, validationError{
				Name: "regexp", Path: within(path, property), Value: jsonString(id),
				Details: "The new field ID must start with a letter and have 1 to 64 letters, digits, or underscores",
			})
		case field.NewID != nil && (supplied[id] || newIDs[id]):
			problems = append(problems, usedFieldID(path, property, id, "Field IDs must be unique"))
		case reserved && !(active && activated.ID == id):
			// Until the next activation, the values of entries use the activated IDs.
			problems = append(problems, usedFieldID(path, property, id,
				fmt.Sprintf("The ID %q belongs to another field until the content type is activated", id)))
		}
		if field.NewID != nil {
			newIDs[id] = true
		}
		if active && !keepsType(activated, field.FieldDefinition) {
			problems = append(problems, validationError{
				Name: "fieldTypeChange", Path: within(path, "type"), Value: jsonString(field.Type),
				Details: fmt.Sprintf("The type of the activated field %q cannot be changed", field.ID),
			})
		}
	}
	if current.Activated != nil {
		for _, field := range current.Activated.Fields {
			if id := current.DraftFieldID(field.ID); !ids[id] && !field.Omitted {
				problems = append(problems, notOmitted([]any{"fields"}, id))
			}
		}
	}

	definition := input.definition("")
	limit := max(maxContentTypeFields, len(current.Draft.Fields))
	if count := len(definition.Fields); count > limit {
		problems = append(problems, outsideLimits("size", "The number of fields", []any{"fields"}, jsonNumber(count), nil, jsonNumber(limit)))
	}
	if id := definition.DisplayField; id != "" {
		_, found := findField(&definition, id)
		_, known := findField(&current.Draft, id)
		if !found && (known || id != current.Draft.DisplayField) {
			problems = append(problems, validationError{
				Name: "unknown", Path: []any{"displayField"}, Value: jsonString(id),
				Details: fmt.Sprintf("The display field %q does not exist", id),
			})
		}
	}
	return problems
}

func checkFieldDefinition(path []any, field seed.FieldDefinition, current seed.ContentType) []validationError {
	var problems []validationError
	if !seed.ValidID(field.ID) {
		problems = append(problems, validationError{
			Name: "regexp", Path: within(path, "id"), Value: jsonString(field.ID),
			Details: "The field ID must have 1 to 64 letters, digits, dashes, underscores, or periods",
		})
	}
	stored, exists := findField(&current, field.ID)
	if strings.TrimSpace(field.Name) == "" && !(exists && stored.Name == "") {
		problems = append(problems, missingProperty(path, "name"))
	}
	if !(exists && keepsType(stored, field) && keepsType(field, stored)) {
		problems = append(problems, checkType(path, field.Type, field.LinkType, fieldTypes)...)
		if field.Type == "Array" && field.Items == nil {
			problems = append(problems, missingProperty(path, "items"))
		} else if field.Type != "Array" && field.Items != nil {
			problems = append(problems, unexpectedProperty(path, "items", field.Type))
		} else if field.Items != nil {
			problems = append(problems, checkType(within(path, "items"), field.Items.Type, field.Items.LinkType, itemTypes)...)
		}
	}
	if _, _, err := field.Constraints(); err != nil {
		problems = append(problems, malformedValidations(path, err))
	}
	if field.Items != nil {
		if _, _, err := field.Items.Constraints(); err != nil {
			problems = append(problems, malformedValidations(within(path, "items"), err))
		}
	}
	return problems
}

func checkType(path []any, name, linkType string, supported []string) []validationError {
	if name == "" {
		return []validationError{missingProperty(path, "type")}
	}
	if !slices.Contains(supported, name) {
		return []validationError{unexpectedValue(within(path, "type"), jsonString(name), jsonStrings(supported)...)}
	}
	switch {
	case name == "Link" && linkType == "":
		return []validationError{missingProperty(path, "linkType")}
	case name == "Link" && !slices.Contains(linkTypes, linkType):
		return []validationError{unexpectedValue(within(path, "linkType"), jsonString(linkType), jsonStrings(linkTypes)...)}
	case name != "Link" && name != "ResourceLink" && linkType != "":
		return []validationError{unexpectedProperty(path, "linkType", name)}
	}
	return nil
}

// keepsType reports whether stored values still have the declared type. A seed
// can leave out parts of a type, which an update can add.
func keepsType(before, after seed.FieldDefinition) bool {
	keeps := func(before, after string) bool { return before == "" || before == after }
	if !keeps(before.Type, after.Type) || !keeps(before.LinkType, after.LinkType) {
		return false
	}
	return before.Items == nil || (after.Items != nil &&
		keeps(before.Items.Type, after.Items.Type) && keeps(before.Items.LinkType, after.Items.LinkType))
}

func usedFieldID(path []any, property, id, details string) validationError {
	return validationError{Name: "uniqueFieldIds", Path: within(path, property), Value: jsonString(id), Details: details}
}

func notOmitted(path []any, id string) validationError {
	return validationError{
		Name: "omittedBeforeDeleted", Path: path, Value: jsonString(id),
		Details: fmt.Sprintf("The field %q must be omitted and the content type activated before the field can be deleted", id),
	}
}

func malformedValidations(path []any, err error) validationError {
	return validationError{Name: "validations", Path: within(path, "validations"), Details: err.Error()}
}

func unexpectedProperty(path []any, property, fieldType string) validationError {
	return validationError{
		Name: "unexpected", Path: within(path, property),
		Details: fmt.Sprintf("The property %q is not expected for the type %q", property, fieldType),
	}
}

func jsonStrings(values []string) []json.RawMessage {
	encoded := make([]json.RawMessage, len(values))
	for i, value := range values {
		encoded[i] = jsonString(value)
	}
	return encoded
}
