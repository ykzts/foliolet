package delivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const maxSelectedProperties = 100

var (
	selectableSys = []string{
		"id", "type", "space", "environment", "locale",
		"createdAt", "updatedAt", "revision", "publishedVersion",
	}
	selectableAssetFields = []string{"title", "description", "file"}
	selectableMetadata    = []string{"tags", "concepts"}
)

// propertySet names the selected properties of a top-level object.
type propertySet struct {
	all   bool
	names map[string]bool
}

func (set *propertySet) add(name string) {
	if set.names == nil {
		set.names = make(map[string]bool)
	}
	set.names[name] = true
}

// selection narrows the items of a collection. Included resources stay whole.
type selection struct {
	sys      propertySet
	fields   propertySet
	metadata propertySet
}

type selectedResource struct {
	Sys      any `json:"sys,omitempty"`
	Fields   any `json:"fields,omitempty"`
	Metadata any `json:"metadata,omitempty"`
}

type selectedCollection struct {
	collection
	Items []selectedResource `json:"items"`
}

// compileSelection returns nil if the query selects whole resources.
func compileSelection(query deliveryQuery, kind store.Kind, catalog store.Catalog) (*selection, error) {
	if len(query.selected) == 0 {
		return nil, nil
	}
	if len(query.selected) > maxSelectedProperties {
		return nil, fmt.Errorf("select expects at most %d properties", maxSelectedProperties)
	}
	sysNames, fieldNames := selectableSys, selectableAssetFields
	if kind == store.Entry {
		sysNames = append(slices.Clone(sysNames), "contentType")
		fieldNames = nil
		model, err := searchModel(catalog, query.contentType)
		if err != nil {
			return nil, err
		}
		for _, field := range model.Fields {
			fieldNames = append(fieldNames, field.ID)
		}
	}

	var result selection
	for _, path := range query.selected {
		object, name, nested := strings.Cut(path, ".")
		var set *propertySet
		var known []string
		switch object {
		case "sys":
			set, known = &result.sys, sysNames
		case "fields":
			if nested && kind == store.Entry && query.contentType == "" {
				return nil, errors.New("selecting individual entry fields requires content_type")
			}
			set, known = &result.fields, fieldNames
		case "metadata":
			set, known = &result.metadata, selectableMetadata
		default:
			return nil, fmt.Errorf("select does not support the property %q", path)
		}
		switch {
		case !nested:
			set.all = true
		case slices.Contains(known, name):
			set.add(name)
		default:
			return nil, fmt.Errorf("select does not support the property %q", path)
		}
	}
	return &result, nil
}

// narrowFields drops unselected fields so that their links are not followed.
func (s *selection) narrowFields(items []resource) {
	if s == nil || s.fields.all {
		return
	}
	for i := range items {
		switch fields := items[i].Fields.(type) {
		case seed.Fields:
			items[i].Fields = pick(fields, s.fields.names)
		case map[string]json.RawMessage:
			items[i].Fields = pick(fields, s.fields.names)
		}
	}
}

// apply builds the response for a page whose fields are already narrowed.
func (s *selection) apply(page collection) (any, error) {
	if s == nil {
		return page, nil
	}
	result := selectedCollection{collection: page, Items: make([]selectedResource, 0, len(page.Items))}
	for _, item := range page.Items {
		selected := selectedResource{Fields: item.Fields}
		if s.metadata.all {
			selected.Metadata = item.Metadata
		} else if len(s.metadata.names) > 0 {
			selected.Metadata = pick(map[string][]json.RawMessage{
				"tags": item.Metadata.Tags, "concepts": item.Metadata.Concepts,
			}, s.metadata.names)
		}
		if s.sys.all {
			selected.Sys = item.Sys
		} else if len(s.sys.names) > 0 {
			data, err := json.Marshal(item.Sys)
			if err != nil {
				return nil, fmt.Errorf("encode sys for %q: %w", item.Sys.ID, err)
			}
			var properties map[string]json.RawMessage
			if err := json.Unmarshal(data, &properties); err != nil {
				return nil, fmt.Errorf("decode sys for %q: %w", item.Sys.ID, err)
			}
			selected.Sys = pick(properties, s.sys.names)
		}
		result.Items = append(result.Items, selected)
	}
	return result, nil
}

// pick returns nil instead of an empty object so that the response omits it.
func pick[Map ~map[string]Value, Value any](source Map, names map[string]bool) any {
	picked := make(Map, len(names))
	for name := range names {
		if value, exists := source[name]; exists {
			picked[name] = value
		}
	}
	if len(picked) == 0 {
		return nil
	}
	return picked
}
