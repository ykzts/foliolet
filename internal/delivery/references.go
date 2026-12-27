package delivery

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const (
	maxReferenceSearches = 2
	linkIDPath           = "sys.id"
	linkContentTypePath  = "sys.contentType.sys.id"
)

type referencePlan struct {
	filterPlan
	link             typedField
	targetIDProperty int
}

func (plan *queryPlan) compileReferences(filters []filterSpec, model seed.ContentType, catalog store.Catalog, locale localeSelection) error {
	type reference struct {
		link        typedField
		contentType string
		filters     []filterSpec
	}
	references := make(map[string]*reference)
	for _, filter := range filters {
		field, path := referencePath(model, filter.field)
		if path == "" {
			return fmt.Errorf("unknown field %q for content type %q", filter.field, model.ID)
		}
		name := "fields." + field.ID
		if field.Type != "Link" || field.LinkType != string(store.Entry) {
			return fmt.Errorf("%s must be a single entry link to filter on %q", name, filter.field)
		}
		link := typedField{name: filter.field, kind: stringValue, linkID: true, property: plan.property(name, locale)}
		if path == linkIDPath {
			if err := plan.addFilter(link, filter); err != nil {
				return err
			}
			continue
		}
		ref := references[name]
		if ref == nil {
			if len(references) == maxReferenceSearches {
				return fmt.Errorf("at most %d reference searches are supported", maxReferenceSearches)
			}
			ref = &reference{link: link}
			references[name] = ref
		}
		if path == linkContentTypePath {
			if filter.operator != "" || !seed.ValidID(filter.operand) {
				return fmt.Errorf("%s.%s expects one content type ID with equality", name, linkContentTypePath)
			}
			ref.contentType = filter.operand
			continue
		}
		filter.field = path
		ref.filters = append(ref.filters, filter)
	}
	for _, name := range slices.Sorted(maps.Keys(references)) {
		ref := references[name]
		if ref.contentType == "" {
			return fmt.Errorf("searching fields of %s requires %s.%s", name, name, linkContentTypePath)
		}
		target, err := searchModel(catalog, ref.contentType)
		if err != nil {
			return err
		}
		compiled := referencePlan{filterPlan: newFilterPlan(target.ID), link: ref.link}
		compiled.targetIDProperty = compiled.property("sys.id", locale)
		for _, filter := range ref.filters {
			id := strings.TrimPrefix(filter.field, "fields.")
			index := slices.IndexFunc(target.Fields, func(field seed.FieldDefinition) bool { return field.ID == id })
			if index < 0 {
				return fmt.Errorf("unknown field %q for content type %q", name+"."+filter.field, target.ID)
			}
			field := modelField(target.Fields[index])
			field.name, field.property = name+"."+filter.field, compiled.property(filter.field, locale)
			if err := compiled.addFilter(field, filter); err != nil {
				return err
			}
		}
		plan.references = append(plan.references, compiled)
	}
	return nil
}

// referencePath matches the longest declared source field prefix, since field
// IDs can contain dots. Target fields are resolved as whole IDs in their model.
func referencePath(model seed.ContentType, name string) (seed.FieldDefinition, string) {
	var source seed.FieldDefinition
	var path string
	for _, field := range model.Fields {
		suffix, ok := strings.CutPrefix(name, "fields."+field.ID+".")
		if ok && len(field.ID) > len(source.ID) &&
			(suffix == linkIDPath || suffix == linkContentTypePath || strings.HasPrefix(suffix, "fields.")) {
			source, path = field, suffix
		}
	}
	return source, path
}

func entryLinkID(raw string) string {
	var link struct {
		Sys linkDetails `json:"sys"`
	}
	if err := json.Unmarshal([]byte(raw), &link); err != nil ||
		link.Sys.Type != "Link" || link.Sys.Kind != store.Entry || !seed.ValidID(link.Sys.ID) {
		return ""
	}
	return link.Sys.ID
}

func (ref referencePlan) filter(tx *store.Tx, view store.View, scope store.Scope, sources []store.Candidate) ([]store.Candidate, error) {
	// Read the requested fields of the distinct entries linked by the
	// remaining candidates, in one search of the same view.
	targetIDs := make(map[string]bool)
	for _, source := range sources {
		if id, ok := ref.link.read(source); ok {
			targetIDs[id.text] = true
		}
	}
	if len(targetIDs) == 0 {
		return sources[:0], nil
	}
	ref.search.View = view
	ref.search.Equalities = append(ref.search.Equalities, store.Equality{
		Property: ref.targetIDProperty, Texts: slices.Sorted(maps.Keys(targetIDs)),
	})
	targets, err := tx.Search(scope, store.Entry, ref.search)
	if err != nil {
		return nil, err
	}
	matches := make(map[string]bool, len(targets))
	for _, target := range targets {
		if ref.matches(target) {
			matches[target.ID] = true
		}
	}
	return slices.DeleteFunc(sources, func(source store.Candidate) bool {
		id, ok := ref.link.read(source)
		return !ok || !matches[id.text]
	}), nil
}
