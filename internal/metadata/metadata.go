// Package metadata describes the Contentful metadata object on entries and assets.
package metadata

import "encoding/json"

// Resource contains the tag and taxonomy concept links on an API response.
type Resource struct {
	Tags     []TagLink         `json:"tags"`
	Concepts []json.RawMessage `json:"concepts"`
}

type TagLink struct {
	Sys struct {
		Type     string `json:"type"`
		LinkType string `json:"linkType"`
		ID       string `json:"id"`
	} `json:"sys"`
}

func Empty() Resource {
	return WithTags(nil)
}

func WithTags(ids []string) Resource {
	result := Resource{Tags: make([]TagLink, len(ids)), Concepts: []json.RawMessage{}}
	for i, id := range ids {
		result.Tags[i].Sys.Type = "Link"
		result.Tags[i].Sys.LinkType = "Tag"
		result.Tags[i].Sys.ID = id
	}
	return result
}
