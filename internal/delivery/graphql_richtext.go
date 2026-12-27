package delivery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ykzts/foliolet/internal/store"
)

// graphRichText is a document with the locale and view that its linked
// resources inherit.
type graphRichText struct {
	parent   graphNode
	typeName string
	field    string
	raw      json.RawMessage
	document map[string]any
}

// addRichText declares the types behind a Rich Text field. Links to resources
// in other spaces are only available through json.
func (schema *graphSchema) addRichText(types *strings.Builder, name string) {
	fmt.Fprintf(types, `
		type %[1]s { json: JSON!, links: %[1]sLinks! }
		type %[1]sLinks { entries: %[1]sEntries!, assets: %[1]sAssets! }
		type %[1]sEntries { inline: [Entry]!, hyperlink: [Entry]!, block: [Entry]! }
		type %[1]sAssets { hyperlink: [Asset]!, block: [Asset]! }
	`, name)
	same := func(field graphField) (any, error) { return field.source, nil }
	schema.resolvers[name] = map[string]graphResolve{
		"json":  func(field graphField) (any, error) { return field.source.(graphRichText).raw, nil },
		"links": same,
	}
	schema.resolvers[name+"Links"] = map[string]graphResolve{"entries": same, "assets": same}
	schema.resolvers[name+"Entries"] = map[string]graphResolve{
		"inline":    graphRichTextLinks("embedded-entry-inline", store.Entry),
		"hyperlink": graphRichTextLinks("entry-hyperlink", store.Entry),
		"block":     graphRichTextLinks("embedded-entry-block", store.Entry),
	}
	schema.resolvers[name+"Assets"] = map[string]graphResolve{
		"hyperlink": graphRichTextLinks("asset-hyperlink", store.Asset),
		"block":     graphRichTextLinks("embedded-asset-block", store.Asset),
	}
}

func graphRichTextField(id, typeName string) graphResolve {
	return func(field graphField) (any, error) {
		node := field.source.(graphNode)
		locale, err := field.read.locale(field, node.locale)
		if err != nil {
			return nil, err
		}
		raw, _ := locale.value(node.data, id)
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var document map[string]any
		if decoder.Decode(&document) != nil || document["nodeType"] != "document" {
			return nil, nil
		}
		return graphRichText{
			parent:   graphNode{data: node.data, locale: locale, view: node.view},
			typeName: typeName, field: graphName(id, false), raw: raw, document: document,
		}, nil
	}
}

// graphRichTextLinks resolves the targets of one node type. A target that is
// not in the selected view leaves null in its position and reports an error.
func graphRichTextLinks(nodeType string, kind store.Kind) graphResolve {
	return func(field graphField) (any, error) {
		text := field.source.(graphRichText)
		ids := richTextTargets(text.document, nodeType, kind)
		items := make([]graphDeferred, len(ids))
		for i, id := range ids {
			items[i] = func() (any, error) {
				data, found, err := field.read.snapshot(text.parent.view, kind, id)
				if err != nil {
					return nil, err
				}
				if !found {
					return nil, &graphLinkError{
						code: "UNRESOLVABLE_LINK", reason: "cannot be resolved",
						typeName: text.typeName, field: text.field,
						linkType: string(kind), linkID: id, linkingEntryID: text.parent.data.ID,
					}
				}
				return graphNode{data: data, locale: text.parent.locale, view: text.parent.view}, nil
			}
		}
		return items, nil
	}
}

// richTextTargets lists the distinct targets of a node type in document order.
// Publication does not check nested nodes, so malformed ones are skipped.
func richTextTargets(document map[string]any, nodeType string, kind store.Kind) []string {
	var ids []string
	seen := make(map[string]bool)
	var visit func(map[string]any)
	visit = func(node map[string]any) {
		if node["nodeType"] == nodeType {
			data, _ := node["data"].(map[string]any)
			target, _ := data["target"].(map[string]any)
			sys, _ := target["sys"].(map[string]any)
			id, _ := sys["id"].(string)
			if sys["type"] == "Link" && sys["linkType"] == string(kind) && id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		content, _ := node["content"].([]any)
		for _, child := range content {
			if child, ok := child.(map[string]any); ok {
				visit(child)
			}
		}
	}
	visit(document)
	return ids
}
