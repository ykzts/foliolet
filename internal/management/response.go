package management

import (
	"net/http"
	"time"

	"github.com/ykzts/foliolet/internal/metadata"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

type system struct {
	Type             string `json:"type"`
	ID               string `json:"id,omitempty"`
	Version          int    `json:"version,omitempty"`
	Space            *link  `json:"space,omitempty"`
	Environment      *link  `json:"environment,omitempty"`
	ContentType      *link  `json:"contentType,omitempty"`
	CreatedAt        string `json:"createdAt,omitempty"`
	UpdatedAt        string `json:"updatedAt,omitempty"`
	PublishedVersion int    `json:"publishedVersion,omitempty"`
	PublishedAt      string `json:"publishedAt,omitempty"`
	FirstPublishedAt string `json:"firstPublishedAt,omitempty"`
	PublishedCounter int    `json:"publishedCounter,omitempty"`
	Revision         int    `json:"revision,omitempty"`
}

type link struct {
	Sys struct {
		Type     string `json:"type"`
		LinkType string `json:"linkType"`
		ID       string `json:"id"`
	} `json:"sys"`
}

func resourceLink(kind, id string) *link {
	var result link
	result.Sys.Type = "Link"
	result.Sys.LinkType = kind
	result.Sys.ID = id
	return &result
}

func scopedSystem(scope store.Scope, kind, id string, version int) system {
	return system{
		Type: kind, ID: id, Version: version,
		Space: resourceLink("Space", scope.Space), Environment: resourceLink("Environment", scope.Environment),
	}
}

type namedResource struct {
	Sys  system `json:"sys"`
	Name string `json:"name"`
}

type contentTypeResponse struct {
	Sys          system                 `json:"sys"`
	Name         string                 `json:"name"`
	Description  string                 `json:"description"`
	DisplayField string                 `json:"displayField"`
	Fields       []seed.FieldDefinition `json:"fields"`
}

func describeContentType(scope store.Scope, contentType store.ContentType) contentTypeResponse {
	sys := scopedSystem(scope, "ContentType", contentType.Draft.ID, contentType.Version)
	sys.CreatedAt = contentType.CreatedAt.Format(time.RFC3339Nano)
	sys.UpdatedAt = contentType.UpdatedAt.Format(time.RFC3339Nano)
	if contentType.PublishedCounter > 0 {
		sys.FirstPublishedAt = contentType.FirstPublishedAt.Format(time.RFC3339Nano)
		sys.PublishedCounter = contentType.PublishedCounter
	}
	if contentType.Activated != nil {
		sys.PublishedVersion = contentType.PublishedVersion
		sys.PublishedAt = contentType.PublishedAt.Format(time.RFC3339Nano)
	}
	return describeDefinition(sys, contentType.Draft)
}

// describeActivatedContentType requires an activated definition. As in
// Contentful, sys describes the activations and has no draft version.
func describeActivatedContentType(scope store.Scope, contentType store.ContentType) contentTypeResponse {
	sys := scopedSystem(scope, "ContentType", contentType.Activated.ID, 0)
	sys.CreatedAt = contentType.FirstPublishedAt.Format(time.RFC3339Nano)
	sys.UpdatedAt = contentType.PublishedAt.Format(time.RFC3339Nano)
	sys.Revision = contentType.PublishedCounter
	return describeDefinition(sys, *contentType.Activated)
}

func describeDefinition(sys system, definition seed.ContentType) contentTypeResponse {
	return contentTypeResponse{
		Sys: sys, Name: definition.Name, Description: definition.Description,
		DisplayField: definition.DisplayField, Fields: append([]seed.FieldDefinition{}, definition.Fields...),
	}
}

type resourceResponse struct {
	Metadata metadata.Resource `json:"metadata"`
	Sys      system            `json:"sys"`
	Fields   seed.Fields       `json:"fields"`
}

// describeResource gives local asset files a URL that this client can fetch.
// Webhook payloads contain the same response.
func (api management) describeResource(r *http.Request, scope store.Scope, kind store.Kind, resource seed.Resource) resourceResponse {
	sys := scopedSystem(scope, string(kind), resource.ID, resource.Version)
	if kind == store.Entry {
		sys.ContentType = resourceLink("ContentType", resource.ContentType)
	}
	sys.CreatedAt = resource.CreatedAt.Format(time.RFC3339Nano)
	sys.UpdatedAt = resource.UpdatedAt.Format(time.RFC3339Nano)
	if resource.History.Counter > 0 {
		sys.FirstPublishedAt = resource.History.FirstPublishedAt.Format(time.RFC3339Nano)
		sys.PublishedCounter = resource.History.Counter
	}
	if published := resource.Published; published != nil {
		sys.PublishedVersion = published.PublishedVersion
		sys.PublishedAt = published.PublishedAt.Format(time.RFC3339Nano)
	}
	fields := resource.Draft
	if kind == store.Asset {
		fields = api.library.ExpandFields(api.library.Base(r), fields)
	}
	return resourceResponse{Metadata: metadata.Empty(), Sys: sys, Fields: fields}
}

type collection[T any] struct {
	Sys   system `json:"sys"`
	Total int    `json:"total"`
	Skip  int    `json:"skip"`
	Limit int    `json:"limit"`
	Items []T    `json:"items"`
}

type errorResponse struct {
	Sys     system `json:"sys"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}
