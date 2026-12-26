package management

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func rejectProcessing(w http.ResponseWriter, _ *http.Request) {
	writeError(w, invalid("Asset processing is not supported. Supply metadata for an available file with a url."))
}

func rejectUpload(w http.ResponseWriter, r *http.Request) {
	// Read the whole file so that the client receives the response instead of
	// a connection reset.
	_, _ = io.Copy(io.Discard, r.Body)
	writeError(w, invalid("Binary uploads are not supported. Supply metadata for an available file with a url."))
}

// validateAssetFields accepts metadata for files that are already available.
// URLs are stored as supplied and never requested.
func validateAssetFields(fields seed.Fields) error {
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		if field != "title" && field != "description" && field != "file" {
			return invalid(fmt.Sprintf("Unsupported asset field %q.", field))
		}
		translations := fields[field]
		for _, code := range slices.Sorted(maps.Keys(translations)) {
			value := translations[code]
			if isNull(value) {
				continue
			}
			path := field + "." + code
			if field == "file" {
				if err := validateAssetFile(path, value); err != nil {
					return err
				}
			} else if !isString(value) {
				return invalid(fmt.Sprintf("Asset field %q must be a string.", path))
			}
		}
	}
	return nil
}

func validateAssetFile(path string, value json.RawMessage) error {
	file, err := decodeObject(path, value)
	if err != nil {
		return err
	}
	for _, name := range []string{"upload", "uploadFrom"} {
		if _, found := file[name]; found {
			return invalid(fmt.Sprintf("Asset file property %q is not supported. Supply metadata for an available file with a url.", path+"."+name))
		}
	}
	if err := checkProperties(path, file, "url", "fileName", "contentType", "details"); err != nil {
		return err
	}
	for _, name := range []string{"url", "fileName", "contentType"} {
		if !isString(file[name]) || emptyValue(file[name]) {
			return invalid(fmt.Sprintf("Asset file property %q must be a nonempty string.", path+"."+name))
		}
	}
	if _, found := file["details"]; !found {
		return nil
	}

	path += ".details"
	details, err := decodeObject(path, file["details"])
	if err != nil {
		return err
	}
	if err := checkProperties(path, details, "size", "image"); err != nil {
		return err
	}
	if err := checkMeasurement(path, details, "size"); err != nil {
		return err
	}
	if _, found := details["image"]; !found {
		return nil
	}
	path += ".image"
	image, err := decodeObject(path, details["image"])
	if err != nil {
		return err
	}
	if err := checkProperties(path, image, "width", "height"); err != nil {
		return err
	}
	for _, name := range []string{"width", "height"} {
		if err := checkMeasurement(path, image, name); err != nil {
			return err
		}
	}
	return nil
}

// validateAssetFiles checks a draft before publication. Seeds and imported
// exports can contain assets without a file or with an unprocessed upload.
func validateAssetFiles(asset seed.Resource, catalog store.Catalog) error {
	var missing []validationError
	for _, locale := range catalog.Locales {
		value := asset.Draft["file"][locale.Code]
		path := []any{"fields", "file", locale.Code}
		if emptyValue(value) {
			if locale.Default {
				missing = append(missing, validationError{Name: "required", Path: path, Details: "A file is required."})
			}
			continue
		}
		// A value that is not an object leaves the map without a url.
		var file map[string]json.RawMessage
		_ = json.Unmarshal(value, &file)
		if !isString(file["url"]) || emptyValue(file["url"]) {
			missing = append(missing, validationError{
				Name: "required", Path: within(path, "url"), Details: "The file has no available URL.",
			})
		}
	}
	return validationFailure("ValidationFailed", missing)
}

func decodeObject(path string, value json.RawMessage) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(value, &object); err != nil || object == nil {
		return nil, invalid(fmt.Sprintf("Asset property %q must be an object.", path))
	}
	return object, nil
}

func checkProperties(path string, object map[string]json.RawMessage, supported ...string) error {
	for _, name := range slices.Sorted(maps.Keys(object)) {
		if !slices.Contains(supported, name) {
			return invalid(fmt.Sprintf("Unsupported asset file property %q.", path+"."+name))
		}
	}
	return nil
}

func checkMeasurement(path string, object map[string]json.RawMessage, name string) error {
	value, found := object[name]
	if !found {
		return nil
	}
	var number int64
	if isNull(value) || json.Unmarshal(value, &number) != nil || number < 0 {
		return invalid(fmt.Sprintf("Asset file property %q must be a nonnegative integer.", path+"."+name))
	}
	return nil
}

func isNull(value json.RawMessage) bool {
	return string(value) == "null"
}

func isString(value json.RawMessage) bool {
	return len(value) > 0 && value[0] == '"'
}
