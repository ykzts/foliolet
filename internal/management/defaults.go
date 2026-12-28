package management

import (
	"encoding/json"

	"github.com/ykzts/foliolet/internal/seed"
)

// applyDefaults adds the default values of the fields that a new entry does not
// have. As in the reference of Contentful, a supplied field gets no defaults,
// even if it lacks some locales, and a field that is not localized only gets
// the value of the default locale. A null default is stored like a supplied
// null. Defaults for locales that no longer exist are ignored.
func applyDefaults(fields seed.Fields, model seed.ContentType, locales []seed.Locale) {
	for _, field := range model.Fields {
		if _, supplied := fields[field.ID]; supplied || !supportsDefault(field) {
			continue
		}
		translations := make(map[string]json.RawMessage)
		for _, locale := range locales {
			value, found := field.DefaultValue[locale.Code]
			if found && (locale.Default || field.Localized) {
				translations[locale.Code] = value
			}
		}
		if len(translations) > 0 {
			fields[field.ID] = translations
		}
	}
}

func supportsDefault(field seed.FieldDefinition) bool {
	switch field.Type {
	case "Symbol", "Text", "Integer", "Number", "Date", "Boolean":
		return true
	case "Array":
		return field.Items != nil && field.Items.Type == "Symbol"
	}
	return false
}
