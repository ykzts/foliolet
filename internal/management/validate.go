package management

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

// Limits that Contentful documents for every field of a type.
const (
	maxSymbolLength = 256
	maxTextLength   = 50000
	maxNumber       = 1 << 53
)

// validationError follows the items of details.errors in Contentful responses.
// Path contains strings and, for array elements, integer indexes.
type validationError struct {
	Name     string          `json:"name"`
	Path     []any           `json:"path"`
	Details  string          `json:"details"`
	Type     string          `json:"type,omitempty"`
	Expected []string        `json:"expected,omitempty"`
	Min      *int            `json:"min,omitempty"`
	Max      *int            `json:"max,omitempty"`
	Value    json.RawMessage `json:"value,omitempty"`
}

func validationFailure(kind string, problems []validationError) error {
	if len(problems) == 0 {
		return nil
	}
	return &apiError{
		status: http.StatusUnprocessableEntity, kind: kind,
		message: "Validation error", details: map[string][]validationError{"errors": problems},
	}
}

func findContentType(catalog store.Catalog, id string) (seed.ContentType, bool) {
	for _, model := range catalog.ContentTypes {
		if model.ID == id {
			return model, true
		}
	}
	return seed.ContentType{}, false
}

// validateEntryDraft checks the supplied values when a draft is saved. Missing
// required values are left to validateEntry.
func validateEntryDraft(fields seed.Fields, model seed.ContentType) error {
	if err := validationFailure("UnknownField", checkFieldIDs(fields, model)); err != nil {
		return err
	}
	return validationFailure("InvalidEntry", checkFieldValues(fields, model))
}

// validateEntry checks a whole draft before publication. It repeats the draft
// checks because seeds and imported exports can contain any value.
func validateEntry(entry seed.Resource, catalog store.Catalog) error {
	model, _ := findContentType(catalog, entry.ContentType)
	return validationFailure("ValidationFailed", slices.Concat(
		checkFieldIDs(entry.Draft, model),
		checkFieldValues(entry.Draft, model),
		checkRequiredFields(entry.Draft, model, catalog.Locales),
	))
}

func checkRequiredFields(fields seed.Fields, model seed.ContentType, locales []seed.Locale) []validationError {
	var problems []validationError
	for _, field := range model.Fields {
		if !field.Required {
			continue
		}
		for _, locale := range locales {
			if !locale.Default && (!field.Localized || locale.Optional) {
				continue
			}
			if emptyValue(fields[field.ID][locale.Code]) {
				problems = append(problems, validationError{
					Name: "required", Path: []any{"fields", field.ID, locale.Code},
					Details: "The field is required.",
				})
			}
		}
	}
	return problems
}

// checkFieldIDs accepts every ID for a content type that defines no fields.
func checkFieldIDs(fields seed.Fields, model seed.ContentType) []validationError {
	if len(model.Fields) == 0 {
		return nil
	}
	var problems []validationError
	for _, id := range slices.Sorted(maps.Keys(fields)) {
		if !slices.ContainsFunc(model.Fields, func(field seed.FieldDefinition) bool { return field.ID == id }) {
			problems = append(problems, validationError{
				Name: "unknown", Path: []any{"fields", id},
				Details: fmt.Sprintf("No field with id %q found in content type %q.", id, model.ID),
			})
		}
	}
	return problems
}

// checkFieldValues accepts null, which leaves a translation without a value.
func checkFieldValues(fields seed.Fields, model seed.ContentType) []validationError {
	var problems []validationError
	for _, field := range model.Fields {
		translations := fields[field.ID]
		for _, code := range slices.Sorted(maps.Keys(translations)) {
			value := translations[code]
			if isNull(value) {
				continue
			}
			path := []any{"fields", field.ID, code}
			if field.Type != "Array" {
				problems = append(problems, checkValue(path, value, field.Type, field.LinkType)...)
				continue
			}
			var elements []json.RawMessage
			if json.Unmarshal(value, &elements) != nil {
				problems = append(problems, typeMismatch(path, "value", "Array", value))
				continue
			}
			if field.Items == nil {
				continue
			}
			for i, element := range elements {
				problems = append(problems, checkValue(within(path, i), element, field.Items.Type, field.Items.LinkType)...)
			}
		}
	}
	return problems
}

// checkValue accepts every value for a missing or unrecognized type.
func checkValue(path []any, value json.RawMessage, fieldType, linkType string) []validationError {
	valid := true
	switch fieldType {
	case "Symbol":
		return checkText(path, value, fieldType, maxSymbolLength)
	case "Text":
		return checkText(path, value, fieldType, maxTextLength)
	case "Integer", "Number":
		return checkNumber(path, value, fieldType)
	case "Location":
		return checkLocation(path, value)
	case "RichText":
		return checkRichText(path, value)
	case "Link", "ResourceLink":
		return checkLink(path, value, fieldType, linkType)
	case "Boolean":
		valid = string(value) == "true" || string(value) == "false"
	case "Date":
		var text string
		valid = isString(value) && json.Unmarshal(value, &text) == nil
		if valid {
			_, err := seed.ParseDate(text)
			valid = err == nil
		}
	case "Object":
		// The Contentful SDK types also allow an array here.
		valid = value[0] == '{' || value[0] == '['
	}
	if !valid {
		return []validationError{typeMismatch(path, "value", fieldType, value)}
	}
	return nil
}

func checkText(path []any, value json.RawMessage, fieldType string, limit int) []validationError {
	var text string
	if !isString(value) || json.Unmarshal(value, &text) != nil {
		return []validationError{typeMismatch(path, "value", fieldType, value)}
	}
	if utf8.RuneCountInString(text) > limit {
		return []validationError{{
			Name: "size", Path: path, Max: &limit, Value: value,
			Details: fmt.Sprintf("Size must be at most %d", limit),
		}}
	}
	return nil
}

func checkNumber(path []any, value json.RawMessage, fieldType string) []validationError {
	if !isNumber(value) {
		return []validationError{typeMismatch(path, "value", fieldType, value)}
	}
	number := parseDecimal(string(value))
	if fieldType == "Integer" && len(number.digits) > number.point {
		return []validationError{typeMismatch(path, "value", fieldType, value)}
	}
	if number.exceeds(maxNumber) {
		return []validationError{outOfRange(path, value, maxNumber)}
	}
	return nil
}

// decimal is the magnitude 0.<digits> * 10^point without leading or trailing
// zeros in digits. Converting to a float64 would round values near a limit.
type decimal struct {
	digits string
	point  int
}

// parseDecimal expects the literal of a JSON number and ignores its sign.
func parseDecimal(literal string) decimal {
	mantissa, exponent, _ := strings.Cut(strings.ToLower(strings.TrimPrefix(literal, "-")), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	// Atoi returns 0 without an exponent and the nearest int for a huge one.
	// The clamp prevents an overflow below.
	point, _ := strconv.Atoi(exponent)
	point = min(max(point, math.MinInt32/2), math.MaxInt32/2) + len(whole)

	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return decimal{}
	}
	point -= len(whole+fraction) - len(digits)
	return decimal{digits: strings.TrimRight(digits, "0"), point: point}
}

func (number decimal) exceeds(limit int) bool {
	other := parseDecimal(strconv.Itoa(limit))
	if number.point != other.point {
		return number.point > other.point
	}
	return number.digits > other.digits
}

func checkLocation(path []any, value json.RawMessage) []validationError {
	location, ok := asObject(value)
	if !ok {
		return []validationError{typeMismatch(path, "value", "Location", value)}
	}
	var problems []validationError
	for _, axis := range []struct {
		name  string
		limit int
	}{{"lat", 90}, {"lon", 180}} {
		coordinate, found := location[axis.name]
		if !found {
			problems = append(problems, missingProperty(path, axis.name))
		} else if !isNumber(coordinate) {
			problems = append(problems, typeMismatch(within(path, axis.name), axis.name, "Number", coordinate))
		} else if parseDecimal(string(coordinate)).exceeds(axis.limit) {
			problems = append(problems, outOfRange(within(path, axis.name), coordinate, axis.limit))
		}
	}
	return problems
}

// checkRichText checks the document node but not the nodes inside it.
func checkRichText(path []any, value json.RawMessage) []validationError {
	document, ok := asObject(value)
	if !ok {
		return []validationError{typeMismatch(path, "value", "RichText", value)}
	}
	var problems []validationError
	if nodeType, found := document["nodeType"]; !found {
		problems = append(problems, missingProperty(path, "nodeType"))
	} else if asString(nodeType) != "document" {
		problems = append(problems, unexpectedValue(within(path, "nodeType"), nodeType, "document"))
	}
	if data, found := document["data"]; !found {
		problems = append(problems, missingProperty(path, "data"))
	} else if data[0] != '{' {
		problems = append(problems, typeMismatch(within(path, "data"), "data", "Object", data))
	}
	if content, found := document["content"]; !found {
		problems = append(problems, missingProperty(path, "content"))
	} else if content[0] != '[' {
		problems = append(problems, typeMismatch(within(path, "content"), "content", "Array", content))
	}
	return problems
}

// checkLink checks the shape of a link and the kind of its target. It does not
// look up the target, because a link can refer to a missing or draft resource.
func checkLink(path []any, value json.RawMessage, fieldType, linkType string) []validationError {
	object, _ := asObject(value)
	sys, _ := asObject(object["sys"])
	if asString(sys["type"]) != fieldType {
		return []validationError{typeMismatch(path, "value", fieldType, value)}
	}

	path = within(path, "sys")
	var problems []validationError
	expected := []string{linkType}
	if linkType == "" && fieldType == "Link" {
		expected = []string{string(store.Asset), string(store.Entry)}
	}
	if kind, found := sys["linkType"]; !found {
		problems = append(problems, missingProperty(path, "linkType"))
	} else if !isString(kind) {
		problems = append(problems, typeMismatch(within(path, "linkType"), "linkType", "String", kind))
	} else if expected[0] != "" && !slices.Contains(expected, asString(kind)) {
		problems = append(problems, unexpectedValue(within(path, "linkType"), kind, expected...))
	}

	target := "id"
	if fieldType == "ResourceLink" {
		target = "urn"
	}
	if id, found := sys[target]; !found {
		problems = append(problems, missingProperty(path, target))
	} else if !isString(id) {
		problems = append(problems, typeMismatch(within(path, target), target, "String", id))
	} else if text := asString(id); text == "" || (target == "id" && !seed.ValidID(text)) {
		problems = append(problems, validationError{
			Name: "regexp", Path: within(path, target), Value: id,
			Details: fmt.Sprintf("The property %q does not identify a resource.", target),
		})
	}
	return problems
}

func typeMismatch(path []any, property, expected string, value json.RawMessage) validationError {
	return validationError{
		Name: "type", Path: path, Type: expected, Value: value,
		Details: fmt.Sprintf("The type of %q is incorrect, expected type: %s", property, expected),
	}
}

func missingProperty(path []any, property string) validationError {
	return validationError{
		Name: "required", Path: within(path, property),
		Details: fmt.Sprintf("The property %q is required here", property),
	}
}

func unexpectedValue(path []any, value json.RawMessage, expected ...string) validationError {
	return validationError{
		Name: "in", Path: path, Expected: expected, Value: value,
		Details: "Value must be one of expected values",
	}
}

func outOfRange(path []any, value json.RawMessage, limit int) validationError {
	minimum := -limit
	return validationError{
		Name: "range", Path: path, Min: &minimum, Max: &limit, Value: value,
		Details: fmt.Sprintf("Value must be between %d and %d", minimum, limit),
	}
}

// within returns a new path so that errors do not share a backing array.
func within(path []any, element any) []any {
	return append(slices.Clone(path), element)
}

func asObject(value json.RawMessage) (map[string]json.RawMessage, bool) {
	var object map[string]json.RawMessage
	err := json.Unmarshal(value, &object)
	return object, err == nil && object != nil
}

// asString returns an empty string for values of other types.
func asString(value json.RawMessage) string {
	var text string
	_ = json.Unmarshal(value, &text)
	return text
}

func isNumber(value json.RawMessage) bool {
	return len(value) > 0 && (value[0] == '-' || (value[0] >= '0' && value[0] <= '9'))
}
