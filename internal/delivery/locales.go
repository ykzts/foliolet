package delivery

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

var errUnknownLocale = errors.New("unknown locale")

type localeSelection struct {
	code         string
	defaultCode  string
	chain        []string
	notLocalized map[fieldKey]bool
	omitted      map[fieldKey]bool
	all          bool
}

type fieldKey struct {
	contentType string
	field       string
}

func selectLocale(catalog store.Catalog, requested string) (localeSelection, error) {
	fallbacks := make(map[string]string, len(catalog.Locales))
	var defaultCode string
	for _, locale := range catalog.Locales {
		fallbacks[locale.Code] = locale.Fallback
		if locale.Default {
			defaultCode = locale.Code
		}
	}
	if defaultCode == "" {
		return localeSelection{}, errors.New("catalog has no default locale")
	}

	selection := localeSelection{defaultCode: defaultCode, notLocalized: make(map[fieldKey]bool), omitted: make(map[fieldKey]bool)}
	for _, model := range catalog.ContentTypes {
		for _, field := range model.Fields {
			key := fieldKey{contentType: model.ID, field: field.ID}
			if !field.Localized {
				selection.notLocalized[key] = true
			}
			if field.Omitted {
				selection.omitted[key] = true
			}
		}
	}
	if requested == "*" {
		selection.all = true
		return selection, nil
	}

	code := requested
	if code == "" {
		code = defaultCode
	}
	if _, found := fallbacks[code]; !found {
		return localeSelection{}, fmt.Errorf("%w %q", errUnknownLocale, code)
	}
	selection.code = code
	visited := make(map[string]bool, len(catalog.Locales))
	for current := code; current != ""; current = fallbacks[current] {
		if visited[current] {
			return localeSelection{}, fmt.Errorf("locale fallback cycle at %q", current)
		}
		if _, found := fallbacks[current]; !found {
			return localeSelection{}, fmt.Errorf("unknown fallback locale %q", current)
		}
		visited[current] = true
		selection.chain = append(selection.chain, current)
	}
	return selection, nil
}

// codes lists the locales that can provide the value of a field, in order.
// Fields that the content type does not localize only use the default locale.
func (locale localeSelection) codes(contentType, field string) []string {
	if locale.notLocalized[fieldKey{contentType: contentType, field: field}] {
		return []string{locale.defaultCode}
	}
	return locale.chain
}

// value resolves a single field by presence. An explicit null, empty
// string, zero, or false stops fallback just like any other stored translation.
func (locale localeSelection) value(data store.Snapshot, field string) (json.RawMessage, bool) {
	translations := data.Fields[field]
	for _, code := range locale.codes(data.ContentType, field) {
		if value, exists := translations[code]; exists {
			return value, true
		}
	}
	return nil, false
}

// fields returns the values for a response, without those of omitted fields.
func (locale localeSelection) fields(data store.Snapshot) any {
	if locale.all {
		return locale.translations(data)
	}
	selected := make(map[string]json.RawMessage, len(data.Fields))
	for name := range data.Fields {
		if locale.omitted[fieldKey{contentType: data.ContentType, field: name}] {
			continue
		}
		if value, exists := locale.value(data, name); exists {
			selected[name] = value
		}
	}
	return selected
}

// translations returns the stored locale maps. Fields that the content type
// does not localize keep only their default-locale value, and are left out
// without one.
func (locale localeSelection) translations(data store.Snapshot) seed.Fields {
	selected := make(seed.Fields, len(data.Fields))
	for name, translations := range data.Fields {
		key := fieldKey{contentType: data.ContentType, field: name}
		if locale.omitted[key] {
			continue
		}
		if !locale.notLocalized[key] {
			selected[name] = translations
		} else if value, exists := translations[locale.defaultCode]; exists {
			selected[name] = map[string]json.RawMessage{locale.defaultCode: value}
		}
	}
	return selected
}
