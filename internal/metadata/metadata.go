// Package metadata describes the Contentful metadata object on entries and assets.
package metadata

import "encoding/json"

// Resource contains the tag and taxonomy concept links on a resource. Foliolet
// reads assignments to detect unsupported input, but only serves empty lists.
type Resource struct {
	Tags     []json.RawMessage `json:"tags"`
	Concepts []json.RawMessage `json:"concepts"`
}

func Empty() Resource {
	return Resource{Tags: []json.RawMessage{}, Concepts: []json.RawMessage{}}
}
