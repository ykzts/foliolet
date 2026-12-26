package seed

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Load returns a complete fixture, or an error with the source file and field.
func Load(path string) (*Seed, error) {
	manifestPath := filepath.Join(path, "seed.json")
	var input manifest
	if err := readJSON(manifestPath, &input); err != nil {
		return nil, err
	}
	scope, err := validateManifest(input)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", manifestPath, err)
	}
	entries, err := loadResources(path, "entries", input.Entries, scope)
	if err != nil {
		return nil, err
	}
	assets, err := loadResources(path, "assets", input.Assets, scope)
	if err != nil {
		return nil, err
	}
	return &Seed{
		Space: input.Space, Environment: input.Environment,
		Locales: input.Locales, ContentTypes: input.ContentTypes,
		Entries: entries, Assets: assets,
	}, nil
}

func readJSON(path string, destination any) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: expected a regular JSON file", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return jsonFileError(path, err)
	}
	var trailing json.RawMessage
	switch err := decoder.Decode(&trailing); {
	case errors.Is(err, io.EOF):
		return nil
	case err == nil:
		return fmt.Errorf("%s: expected a single JSON value", path)
	default:
		return jsonFileError(path, err)
	}
}

func jsonFileError(path string, err error) error {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fmt.Errorf("%s: %w (byte %d)", path, err, syntax.Offset)
	}
	return fmt.Errorf("%s: %w", path, err)
}

func loadResources(root, collection string, inline []resourceDocument, scope validationScope) ([]Resource, error) {
	resources := make([]Resource, 0, len(inline))
	sources := make(map[string]string)
	add := func(document resourceDocument, source string) error {
		resource, err := scope.validateResource(document, collection == "entries")
		if err != nil {
			return fmt.Errorf("%s: %w", source, err)
		}
		if original, duplicate := sources[resource.ID]; duplicate {
			return fmt.Errorf("%s: id %q duplicates %s", source, resource.ID, original)
		}
		sources[resource.ID] = source
		resources = append(resources, resource)
		return nil
	}

	for i, document := range inline {
		source := fmt.Sprintf("%s: %s[%d]", filepath.Join(root, "seed.json"), collection, i)
		if err := add(document, source); err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(root, collection)
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, file := range files {
		if file.IsDir() || filepath.Ext(file.Name()) != ".json" {
			continue
		}
		source := filepath.Join(dir, file.Name())
		var document resourceDocument
		if err := readJSON(source, &document); err != nil {
			return nil, err
		}
		if err := add(document, source); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(resources, func(a, b Resource) int {
		return strings.Compare(a.ID, b.ID)
	})
	return resources, nil
}
