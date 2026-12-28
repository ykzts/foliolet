package delivery

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ykzts/foliolet/internal/store"
)

type includedResources struct {
	Entries []resource `json:"Entry,omitempty"`
	Assets  []resource `json:"Asset,omitempty"`
}

type resourceReference struct {
	Kind store.Kind `json:"linkType"`
	ID   string     `json:"id"`
}

type linkDetails struct {
	Type string `json:"type"`
	resourceReference
}

type unresolvedLink struct {
	Sys     responseSys `json:"sys"`
	Details linkDetails `json:"details"`
}

func collectIncludes(tx *store.Tx, view store.View, scope store.Scope, page []resource, depth int, locale localeSelection) (*includedResources, []unresolvedLink, error) {
	if depth == 0 || len(page) == 0 {
		return nil, nil, nil
	}
	seen := make(map[resourceReference]bool, len(page))
	for _, item := range page {
		seen[resourceReference{Kind: item.Sys.Type, ID: item.Sys.ID}] = true
	}

	var includes includedResources
	var unresolved []unresolvedLink
	frontier := page
	for level := 0; level <= depth && len(frontier) > 0; level++ {
		var next []resource
		for _, source := range frontier {
			links, err := resourceLinks(source)
			if err != nil {
				return nil, nil, err
			}
			for _, target := range links {
				// Asset links are resolved even from entries at the last level.
				if seen[target] || (level == depth && target.Kind == store.Entry) {
					continue
				}
				seen[target] = true
				item, err := readResource(tx, view, scope, target.Kind, target.ID, locale)
				if errors.Is(err, sql.ErrNoRows) {
					unresolved = append(unresolved, unresolvedLink{
						Sys:     responseSys{Type: "error", ID: "notResolvable"},
						Details: linkDetails{Type: "Link", resourceReference: target},
					})
					continue
				}
				if err != nil {
					return nil, nil, err
				}
				switch target.Kind {
				case store.Entry:
					includes.Entries = append(includes.Entries, item)
					next = append(next, item)
				case store.Asset:
					includes.Assets = append(includes.Assets, item)
				}
			}
		}
		frontier = next
	}
	if len(includes.Entries) == 0 && len(includes.Assets) == 0 {
		return nil, unresolved, nil
	}
	return &includes, unresolved, nil
}

func resourceLinks(item resource) ([]resourceReference, error) {
	data, err := json.Marshal(item.Fields)
	if err != nil {
		return nil, fmt.Errorf("encode fields for %q: %w", item.Sys.ID, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var fields any
	if err := decoder.Decode(&fields); err != nil {
		return nil, fmt.Errorf("decode fields for %q: %w", item.Sys.ID, err)
	}
	return findLinks(nil, fields), nil
}

func findLinks(links []resourceReference, value any) []resourceReference {
	switch node := value.(type) {
	case map[string]any:
		if sys, ok := node["sys"].(map[string]any); ok && sys["type"] == "Link" {
			kind, _ := sys["linkType"].(string)
			id, _ := sys["id"].(string)
			if id != "" && (kind == string(store.Entry) || kind == string(store.Asset)) {
				return append(links, resourceReference{Kind: store.Kind(kind), ID: id})
			}
		}
		for _, key := range slices.Sorted(maps.Keys(node)) {
			links = findLinks(links, node[key])
		}
	case []any:
		for _, child := range node {
			links = findLinks(links, child)
		}
	}
	return links
}
