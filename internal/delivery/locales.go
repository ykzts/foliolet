package delivery

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
)

var errUnknownLocale = errors.New("unknown locale")

type localeSelection struct {
	code  string
	chain []string
	all   bool
}

func selectLocale(locales []seed.Locale, requested string) (localeSelection, error) {
	if requested == "*" {
		return localeSelection{all: true}, nil
	}

	fallbacks := make(map[string]string, len(locales))
	code := requested
	for _, locale := range locales {
		fallbacks[locale.Code] = locale.Fallback
		if requested == "" && locale.Default {
			code = locale.Code
		}
	}
	if code == "" {
		return localeSelection{}, errors.New("catalog has no default locale")
	}
	if _, found := fallbacks[code]; !found {
		return localeSelection{}, fmt.Errorf("%w %q", errUnknownLocale, code)
	}

	selection := localeSelection{code: code}
	visited := make(map[string]bool, len(locales))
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

// value resolves a single field by presence. An explicit null, empty string,
// zero, or false stops fallback just like any other stored translation.
func (locale localeSelection) value(translations map[string]json.RawMessage) (json.RawMessage, bool) {
	for _, code := range locale.chain {
		if value, exists := translations[code]; exists {
			return value, true
		}
	}
	return nil, false
}

func (locale localeSelection) fields(fields seed.Fields) any {
	if locale.all {
		return fields
	}
	selected := make(map[string]json.RawMessage, len(fields))
	for name, translations := range fields {
		if value, exists := locale.value(translations); exists {
			selected[name] = value
		}
	}
	return selected
}
