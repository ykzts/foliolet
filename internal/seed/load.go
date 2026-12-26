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
	if err := readJSON(manifestPath, &input, true); err != nil {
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
	return input.seed(entries, assets), nil
}

func (input manifest) seed(entries, assets []Resource) *Seed {
	return &Seed{
		Space: input.Space, Environment: input.Environment,
		Locales: input.Locales, ContentTypes: input.ContentTypes,
		Entries: entries, Assets: assets,
	}
}

func readJSON(path string, destination any, strict bool) error {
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
	if strict {
		decoder.DisallowUnknownFields()
	}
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

// resourceSet validates the resources of one kind and rejects repeated IDs.
type resourceSet struct {
	scope     validationScope
	entries   bool
	resources []Resource
	sources   map[string]string
}

func newResourceSet(scope validationScope, collection string) *resourceSet {
	return &resourceSet{
		scope: scope, entries: collection == "entries",
		resources: []Resource{}, sources: make(map[string]string),
	}
}

func (set *resourceSet) add(document resourceDocument, source string) error {
	resource, err := set.scope.validateResource(document, set.entries)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	if original, duplicate := set.sources[resource.ID]; duplicate {
		return fmt.Errorf("%s: id %q duplicates %s", source, resource.ID, original)
	}
	set.sources[resource.ID] = source
	set.resources = append(set.resources, resource)
	return nil
}

func (set *resourceSet) sorted() []Resource {
	slices.SortFunc(set.resources, func(a, b Resource) int {
		return strings.Compare(a.ID, b.ID)
	})
	return set.resources
}

func loadResources(root, collection string, inline []resourceDocument, scope validationScope) ([]Resource, error) {
	set := newResourceSet(scope, collection)
	for i, document := range inline {
		source := fmt.Sprintf("%s: %s[%d]", filepath.Join(root, "seed.json"), collection, i)
		if err := set.add(document, source); err != nil {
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
		if err := readJSON(source, &document, true); err != nil {
			return nil, err
		}
		if err := set.add(document, source); err != nil {
			return nil, err
		}
	}
	return set.sorted(), nil
}
