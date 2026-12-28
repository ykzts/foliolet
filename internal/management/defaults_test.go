package management

import (
	"encoding/json"
	"testing"

	"github.com/ykzts/foliolet/internal/seed"
)

func TestDefaultsFillInMissingFields(t *testing.T) {
	locales := []seed.Locale{{Code: "en-US", Default: true}, {Code: "de", Fallback: "en-US"}, {Code: "fr"}}
	const both = `"defaultValue": {"en-US": "A", "de": "B"}`

	for name, tc := range map[string]struct{ field, supplied, want string }{
		"localized":                {`"type": "Symbol", "localized": true, ` + both, `{}`, `{"a":{"de":"B","en-US":"A"}}`},
		"not localized":            {`"type": "Symbol", ` + both, `{}`, `{"a":{"en-US":"A"}}`},
		"not localized, no value":  {`"type": "Symbol", "defaultValue": {"de": "B"}`, `{}`, `{}`},
		"null":                     {`"type": "Text", "localized": true, "defaultValue": {"en-US": "A", "de": null}`, `{}`, `{"a":{"de":null,"en-US":"A"}}`},
		"unknown locale":           {`"type": "Symbol", "localized": true, "defaultValue": {"ja": "A"}`, `{}`, `{}`},
		"no default":               {`"type": "Symbol"`, `{}`, `{}`},
		"supplied":                 {`"type": "Symbol", "localized": true, ` + both, `{"a":{"en-US":"C","de":"D"}}`, `{"a":{"de":"D","en-US":"C"}}`},
		"supplied for one locale":  {`"type": "Symbol", "localized": true, ` + both, `{"a":{"de":"D"}}`, `{"a":{"de":"D"}}`},
		"supplied null":            {`"type": "Symbol", ` + both, `{"a":{"en-US":null}}`, `{"a":{"en-US":null}}`},
		"supplied without locales": {`"type": "Symbol", ` + both, `{"a":{}}`, `{"a":{}}`},
		"zero values":              {`"type": "Boolean", "defaultValue": {"en-US": false}`, `{}`, `{"a":{"en-US":false}}`},
		"integer":                  {`"type": "Integer", "defaultValue": {"en-US": 0}`, `{}`, `{"a":{"en-US":0}}`},
		"number":                   {`"type": "Number", "defaultValue": {"en-US": 1.50}`, `{}`, `{"a":{"en-US":1.50}}`},
		"date":                     {`"type": "Date", "defaultValue": {"en-US": "2024-01-01"}`, `{}`, `{"a":{"en-US":"2024-01-01"}}`},
		"symbols":                  {`"type": "Array", "items": {"type": "Symbol"}, "defaultValue": {"en-US": ["A"]}`, `{}`, `{"a":{"en-US":["A"]}}`},
		"links":                    {`"type": "Array", "items": {"type": "Link", "linkType": "Entry"}, "defaultValue": {"en-US": []}`, `{}`, `{}`},
		"array without items":      {`"type": "Array", "defaultValue": {"en-US": ["A"]}`, `{}`, `{}`},
		"unsupported type":         {`"type": "Object", "defaultValue": {"en-US": {}}`, `{}`, `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			var model seed.ContentType
			var fields seed.Fields
			if err := json.Unmarshal([]byte(`{"fields": [{"id": "a", `+tc.field+`}]}`), &model); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.supplied), &fields); err != nil {
				t.Fatal(err)
			}
			applyDefaults(fields, model, locales)
			got, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("fields = %s, want %s", got, tc.want)
			}
		})
	}
}
