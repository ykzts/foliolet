// Package seed loads and validates the native Foliolet fixture format and
// converts Contentful exports to it.
package seed

import (
	"encoding/json"
	"time"
)

// Seed is a validated startup fixture for one environment. Webhooks come from
// the --webhooks file and are not part of the native fixture format. Files maps
// the unescaped URL paths of local asset files, which also appear in the url
// properties of the assets. Neither is part of the JSON encoding, which
// identifies the fixture.
type Seed struct {
	Space        string
	Environment  string
	Locales      []Locale
	ContentTypes []ContentType
	Entries      []Resource
	Assets       []Resource
	Webhooks     []Webhook            `json:"-"`
	Files        map[string]LocalFile `json:"-"`
}

type Locale struct {
	Code     string `json:"code"`
	Default  bool   `json:"default,omitempty"`
	Fallback string `json:"fallback,omitempty"`
	Optional bool   `json:"optional,omitempty"`
}

type ContentType struct {
	ID           string            `json:"id"`
	Name         string            `json:"name,omitempty"`
	Description  string            `json:"description,omitempty"`
	DisplayField string            `json:"displayField,omitempty"`
	Fields       []FieldDefinition `json:"fields,omitempty"`
}

type FieldDefinition struct {
	ID        string     `json:"id"`
	Name      string     `json:"name,omitempty"`
	Type      string     `json:"type"`
	Required  bool       `json:"required,omitempty"`
	Localized bool       `json:"localized,omitempty"`
	LinkType  string     `json:"linkType,omitempty"`
	Items     *FieldType `json:"items,omitempty"`
	// LinkTarget is a single allowed entry type from the startup model. It
	// describes GraphQL links without changing the stored REST catalog.
	LinkTarget string `json:"-"`
}

type FieldType struct {
	Type     string `json:"type"`
	LinkType string `json:"linkType,omitempty"`
}

// Fields maps field IDs to locale codes and preserves the JSON values of each translation.
type Fields map[string]map[string]json.RawMessage

func (f Fields) Clone() Fields {
	clone := make(Fields, len(f))
	for name, translations := range f {
		clone[name] = make(map[string]json.RawMessage, len(translations))
		for code, value := range translations {
			clone[name][code] = append(json.RawMessage(nil), value...)
		}
	}
	return clone
}

type Resource struct {
	ID          string
	ContentType string
	Draft       Fields
	Published   *Publication
	History     PublicationHistory
	Version     int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Publication struct {
	Fields           Fields
	PublishedVersion int
	PublishedAt      time.Time
}

type PublicationHistory struct {
	Counter          int
	Revision         int
	FirstPublishedAt time.Time
}

// Webhook is a validated subscription of one space.
type Webhook struct {
	ID   string
	Name string
	URL  string
	// Topics have the form "Entry.publish". Either part can be a wildcard.
	Topics []string
	// Filters are Contentful filter expressions that must all match. Without
	// a list, only the master environment matches. An empty list matches all.
	Filters   []json.RawMessage
	Active    bool
	Version   int
	CreatedAt time.Time
	UpdatedAt time.Time

	// The remaining settings are specific to Foliolet.
	Timeout    time.Duration
	Retries    int
	RetryDelay time.Duration
	Duplicates int
}

type manifest struct {
	Version      int                   `json:"version"`
	Space        string                `json:"space"`
	Environment  string                `json:"environment"`
	Locales      []Locale              `json:"locales"`
	ContentTypes []contentTypeDocument `json:"contentTypes"`
	Entries      []resourceDocument    `json:"entries,omitempty"`
	Assets       []resourceDocument    `json:"assets,omitempty"`
}

type contentTypeDocument struct {
	ContentType
	Fields []fieldDocument `json:"fields,omitempty"`
}

type fieldDocument struct {
	FieldDefinition
	Validations []json.RawMessage `json:"validations,omitempty"`
}

type resourceDocument struct {
	ID              string           `json:"id"`
	ContentType     string           `json:"contentType,omitempty"`
	Fields          Fields           `json:"fields"`
	Status          string           `json:"status,omitempty"`
	PublishedFields Fields           `json:"publishedFields,omitempty"`
	Sys             resourceMetadata `json:"sys,omitempty"`
}

type resourceMetadata struct {
	Version          *int    `json:"version,omitempty"`
	CreatedAt        *string `json:"createdAt,omitempty"`
	UpdatedAt        *string `json:"updatedAt,omitempty"`
	PublishedVersion *int    `json:"publishedVersion,omitempty"`
	PublishedCounter *int    `json:"publishedCounter,omitempty"`
	Revision         *int    `json:"revision,omitempty"`
	FirstPublishedAt *string `json:"firstPublishedAt,omitempty"`
	PublishedAt      *string `json:"publishedAt,omitempty"`
}
