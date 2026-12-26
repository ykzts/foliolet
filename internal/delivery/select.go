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
)

// propertySet names the selected properties of a sys or fields object.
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

func (set propertySet) empty() bool {
	return !set.all && len(set.names) == 0
}

// selection narrows the items of a collection. Included resources stay whole.
type selection struct {
	sys    propertySet
	fields propertySet
}

type selectedResource struct {
	Sys    any `json:"sys,omitempty"`
	Fields any `json:"fields,omitempty"`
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
		if query.contentType == "" {
			return nil, errors.New("select requires content_type")
		}
		sysNames = append(slices.Clone(sysNames), "contentType")
		fieldNames = nil
		for _, model := range catalog.ContentTypes {
			if model.ID == query.contentType {
				for _, field := range model.Fields {
					fieldNames = append(fieldNames, field.ID)
				}
				break
			}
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
			set, known = &result.fields, fieldNames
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
		var selected selectedResource
		if !s.fields.empty() {
			selected.Fields = item.Fields
		}
		if s.sys.all {
			selected.Sys = item.Sys
		} else if !s.sys.empty() {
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

func pick[Map ~map[string]Value, Value any](source Map, names map[string]bool) Map {
	picked := make(Map, len(names))
	for name := range names {
		if value, exists := source[name]; exists {
			picked[name] = value
		}
	}
	return picked
}
