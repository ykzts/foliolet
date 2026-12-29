// Package seed loads and validates the native Foliolet fixture format and
// converts Contentful exports to it.
package seed

import (
	"encoding/json"
	"time"
)

// Seed is a validated startup fixture for one environment. Webhooks come from
// the --webhooks file and their signing secret from the environment of the
// process, so neither is part of the native fixture format. Files maps the
// unescaped URL paths of local asset files, which also appear in the url
// properties of the assets. None of them is part of the JSON encoding, which
// identifies the fixture.
type Seed struct {
	Space        string
	Environment  string
	Locales      []Locale
	ContentTypes []ContentType
	Entries      []Resource
	Assets       []Resource
	Webhooks     []Webhook `json:"-"`
	// SigningSecret is nil if Webhook requests are not signed.
	SigningSecret *SigningSecret       `json:"-"`
	Files         map[string]LocalFile `json:"-"`

	hasExportOmissions bool
	hasExportDefaults  bool
	hasExportTags      bool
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
	// Omitted fields are only available through the Management API.
	Omitted bool `json:"omitted,omitempty"`
	// DefaultValue maps locale codes to the values that new entries get from the
	// Management API. Entries of a seed or an export do not get them.
	DefaultValue map[string]json.RawMessage `json:"defaultValue,omitempty"`
	// The Management API returns these settings, but they have no effect here.
	// Contentful hides disabled fields from editors only and still serves them.
	Disabled         bool              `json:"disabled,omitempty"`
	AllowedResources []json.RawMessage `json:"allowedResources,omitempty"`
	// Validations keep their source JSON, including rules that are not
	// enforced. The Constraints method reads the others.
	Validations []json.RawMessage `json:"validations,omitempty"`
}

type FieldType struct {
	Type        string            `json:"type"`
	LinkType    string            `json:"linkType,omitempty"`
	Validations []json.RawMessage `json:"validations,omitempty"`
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
	DraftTags   []string `json:",omitempty"`
	Published   *Publication
	History     PublicationHistory
	Version     int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type Publication struct {
	Fields           Fields
	Tags             []string `json:",omitempty"`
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

// SigningSecret signs the requests of every webhook in one space.
type SigningSecret struct {
	Value     string
	Version   int
	CreatedAt time.Time
	UpdatedAt time.Time
}

type manifest struct {
	Schema       string             `json:"$schema,omitempty"` // Editor association.
	Version      int                `json:"version"`
	Space        string             `json:"space"`
	Environment  string             `json:"environment"`
	Locales      []Locale           `json:"locales"`
	ContentTypes []ContentType      `json:"contentTypes"`
	Tags         []tagDefinition    `json:"tags,omitempty"`
	Entries      []resourceDocument `json:"entries,omitempty"`
	Assets       []resourceDocument `json:"assets,omitempty"`
}

type tagDefinition struct {
	ID         string `json:"id"`
	Visibility string `json:"visibility"`
}

type resourceDocument struct {
	Schema          string           `json:"$schema,omitempty"` // Editor association.
	ID              string           `json:"id"`
	ContentType     string           `json:"contentType,omitempty"`
	Fields          Fields           `json:"fields"`
	Tags            []string         `json:"tags,omitempty"`
	Status          string           `json:"status,omitempty"`
	PublishedFields Fields           `json:"publishedFields,omitempty"`
	PublishedTags   []string         `json:"publishedTags,omitempty"`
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
