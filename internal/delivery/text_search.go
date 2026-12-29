package delivery

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

func compileTextSearch(terms []matchTerm, contentType string, catalog store.Catalog, locale localeSelection) func(string, seed.Fields) bool {
	models := make(map[string][]seed.FieldDefinition)
	for _, model := range catalog.ContentTypes {
		if contentType != "" && model.ID != contentType {
			continue
		}
		for _, field := range model.Fields {
			if field.Omitted {
				continue
			}
			switch field.Type {
			case "Symbol", "Text", "RichText":
				models[model.ID] = append(models[model.ID], field)
			case "Array":
				if field.Items != nil && field.Items.Type == "Symbol" {
					models[model.ID] = append(models[model.ID], field)
				}
			}
		}
	}
	return func(contentType string, fields seed.Fields) bool {
		snapshot := store.Snapshot{ContentType: contentType, Fields: fields}
		remaining := slices.Clone(terms)
		for _, field := range models[contentType] {
			raw, found := locale.value(snapshot, field.ID)
			if !found {
				continue
			}
			for _, text := range searchableText(field.Type, raw) {
				words := splitWords(text)
				remaining = slices.DeleteFunc(remaining, func(term matchTerm) bool { return term.occursIn(words) })
				if len(remaining) == 0 {
					return true
				}
			}
		}
		return false
	}
}

func searchableText(fieldType string, raw json.RawMessage) []string {
	switch fieldType {
	case "RichText":
		var doc richTextSearchNode
		if err := json.Unmarshal(raw, &doc); err == nil && doc.Type == "document" {
			var text strings.Builder
			doc.writeText(&text)
			return []string{text.String()}
		}
	case "Array":
		var values []string
		if err := json.Unmarshal(raw, &values); err == nil {
			return values
		}
	default:
		var value string
		if err := json.Unmarshal(raw, &value); err == nil {
			return []string{value}
		}
	}
	return nil
}

type richTextSearchNode struct {
	Type    string               `json:"nodeType"`
	Value   string               `json:"value"`
	Content []richTextSearchNode `json:"content"`
}

func (node richTextSearchNode) writeText(text *strings.Builder) {
	switch node.Type {
	case "text":
		text.WriteString(node.Value)
	case "hyperlink", "entry-hyperlink", "asset-hyperlink", "resource-hyperlink":
		for _, child := range node.Content {
			child.writeText(text)
		}
	default:
		// Separate blocks and embeds while keeping adjacent inline text intact.
		text.WriteByte(' ')
		for _, child := range node.Content {
			child.writeText(text)
		}
		text.WriteByte(' ')
	}
}
