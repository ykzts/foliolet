package seed

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/ykzts/foliolet/internal/metadata"
)

// exportDocument lists the parts of a contentful-export file that Foliolet
// reads. Every other section, including webhooks and roles, is discarded while
// decoding.
type exportDocument struct {
	Locales      []exportLocale      `json:"locales"`
	ContentTypes []exportContentType `json:"contentTypes"`
	Entries      []exportResource    `json:"entries"`
	Assets       []exportResource    `json:"assets"`
	Tags         []json.RawMessage   `json:"tags"`
}

type exportLink struct {
	Sys struct {
		ID string `json:"id"`
	} `json:"sys"`
}

type exportScope struct {
	Space       exportLink `json:"space"`
	Environment exportLink `json:"environment"`
}

type exportLocale struct {
	Sys                exportScope `json:"sys"`
	Code               string      `json:"code"`
	Default            bool        `json:"default"`
	FallbackCode       string      `json:"fallbackCode"`
	Optional           bool        `json:"optional"`
	ContentDeliveryAPI *bool       `json:"contentDeliveryApi"`
}

type exportContentType struct {
	Sys struct {
		exportScope
		ID string `json:"id"`
	} `json:"sys"`
	Name         string            `json:"name"`
	Description  string            `json:"description"`
	DisplayField string            `json:"displayField"`
	Fields       []FieldDefinition `json:"fields"`
}

type exportResource struct {
	Sys      exportResourceSys `json:"sys"`
	Fields   Fields            `json:"fields"`
	Metadata struct {
		Tags     []json.RawMessage `json:"tags"`
		Concepts []json.RawMessage `json:"concepts"`
	} `json:"metadata"`
}

type exportTag struct {
	Sys struct {
		exportScope
		ID         string `json:"id"`
		Visibility string `json:"visibility"`
	} `json:"sys"`
}

type exportResourceSys struct {
	exportScope
	resourceMetadata
	ID              string     `json:"id"`
	ContentType     exportLink `json:"contentType"`
	ArchivedVersion *int       `json:"archivedVersion"`
	// FieldStatus holds per-locale publication states under the "*" key in
	// environments with locale-based publishing.
	FieldStatus map[string]map[string]string `json:"fieldStatus"`
}

// LoadExport converts a contentful-export JSON file to a fixture through the
// native validation. The warnings describe exported state that the fixture
// cannot represent.
//
// With checkDownload, asset URLs refer to the files that contentful-export
// saved for them. It reports why the file with a slash-separated name, relative
// to the export directory, cannot be served. Such an asset keeps its URL.
func LoadExport(path string, checkDownload func(name string) error) (*Seed, []string, error) {
	var input exportDocument
	if err := readJSON(path, &input, false); err != nil {
		return nil, nil, err
	}
	if len(input.Locales) == 0 {
		return nil, nil, fmt.Errorf("%s: locales: missing from the export; include the content model", path)
	}
	var warnings []string
	warn := func(format string, args ...any) {
		warnings = append(warnings, path+": "+fmt.Sprintf(format, args...))
	}

	converted := manifest{Version: 1}
	var err error
	if converted.Space, converted.Environment, err = input.scope(); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	converted.Tags = input.tagDefinitions(converted.Space, converted.Environment)
	for i, locale := range input.Locales {
		if locale.ContentDeliveryAPI != nil && !*locale.ContentDeliveryAPI {
			warn("locales[%d] %q: disabled for Delivery in Contentful, but Foliolet serves it", i, locale.Code)
		}
		converted.Locales = append(converted.Locales, Locale{
			Code: locale.Code, Default: locale.Default, Fallback: locale.FallbackCode, Optional: locale.Optional,
		})
	}
	var hasOmissions, hasDefaults, hasTags bool
	for _, contentType := range input.ContentTypes {
		for i, field := range contentType.Fields {
			hasOmissions = hasOmissions || field.Omitted
			hasDefaults = hasDefaults || len(field.DefaultValue) > 0
			field.Disabled, field.AllowedResources = false, nil
			contentType.Fields[i] = field
		}
		converted.ContentTypes = append(converted.ContentTypes, ContentType{
			ID: contentType.Sys.ID, Name: contentType.Name, Description: contentType.Description,
			DisplayField: contentType.DisplayField, Fields: contentType.Fields,
		})
	}
	scope, err := validateManifest(converted)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, warning := range scope.warnings {
		warn("%s", warning)
	}

	files := make(localFiles)
	convert := func(collection string, resources []exportResource) ([]Resource, error) {
		set := newResourceSet(scope, collection)
		for i, resource := range resources {
			source := fmt.Sprintf("%s[%d]", collection, i)
			if resource.Sys.ArchivedVersion != nil {
				warn("%s %q: skipped because it is archived", source, resource.Sys.ID)
				continue
			}
			document, ambiguity := resource.document()
			document.Tags = importTags(resource.Metadata.Tags, scope.tags)
			hasTags = hasTags || len(document.Tags) != 0
			if tags, concepts := len(resource.Metadata.Tags)-len(document.Tags), len(resource.Metadata.Concepts); tags > 0 || concepts > 0 {
				warn("%s %q: dropped metadata assignments (tags: %d, concepts: %d)", source, resource.Sys.ID, tags, concepts)
			}
			if ambiguity != "" {
				warn("%s %q: %s; imported as a draft that Delivery does not serve", source, resource.Sys.ID, ambiguity)
			}
			if collection == "assets" && checkDownload != nil {
				location := path + ": " + source
				for _, problem := range files.resolveDownloads(document.ID, document.Fields, location, checkDownload) {
					warn("%s %q: %s; the exported URL is kept", source, resource.Sys.ID, problem)
				}
			}
			if err := set.add(document, path+": "+source); err != nil {
				return nil, err
			}
		}
		return set.sorted(), nil
	}
	entries, err := convert("entries", input.Entries)
	if err != nil {
		return nil, nil, err
	}
	assets, err := convert("assets", input.Assets)
	if err != nil {
		return nil, nil, err
	}
	fixture := converted.seed(entries, assets)
	fixture.Files = files
	fixture.hasExportOmissions = hasOmissions
	fixture.hasExportDefaults = hasDefaults
	fixture.hasExportTags = hasTags
	return fixture, warnings, nil
}

func (input exportDocument) tagDefinitions(space, environment string) []tagDefinition {
	visibility := make(map[string]string)
	for _, raw := range input.Tags {
		var tag exportTag
		if json.Unmarshal(raw, &tag) != nil || !ValidID(tag.Sys.ID) {
			continue
		}
		sys := tag.Sys
		if id := sys.Space.Sys.ID; id != "" && id != space {
			continue
		}
		if id := sys.Environment.Sys.ID; id != "" && id != environment {
			continue
		}
		// Only positive evidence that agrees across definitions permits exposure.
		if previous, exists := visibility[sys.ID]; sys.Visibility != "public" || exists && previous != "public" {
			visibility[sys.ID] = "private"
		} else {
			visibility[sys.ID] = "public"
		}
	}
	var tags []tagDefinition
	for id, value := range visibility {
		tags = append(tags, tagDefinition{ID: id, Visibility: value})
	}
	return tags
}

func importTags(links []json.RawMessage, visibility map[string]string) []string {
	var ids []string
	seen := make(map[string]bool, len(links))
	for _, raw := range links {
		var link metadata.TagLink
		if json.Unmarshal(raw, &link) != nil || link.Sys.Type != "Link" || link.Sys.LinkType != "Tag" {
			continue
		}
		id := link.Sys.ID
		if visibility[id] == "public" && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids
}

// BeforeExportTags returns the identity of an export from before tag support.
func (fixture *Seed) BeforeExportTags() *Seed {
	if !fixture.hasExportTags {
		return nil
	}
	strip := func(resources []Resource) []Resource {
		result := slices.Clone(resources)
		for i := range result {
			result[i].DraftTags = nil
			if publication := result[i].Published; publication != nil {
				copy := *publication
				copy.Tags = nil
				result[i].Published = &copy
			}
		}
		return result
	}
	legacy := *fixture
	legacy.hasExportTags = false
	legacy.Entries, legacy.Assets = strip(fixture.Entries), strip(fixture.Assets)
	return &legacy
}

// BeforeExportFieldSettings returns the fixture without imported defaults.
// When beforeOmissions is true it also removes imported omission flags, as
// builds before omission support did. A nil result means the requested step
// does not change the fixture's identity.
func (fixture *Seed) BeforeExportFieldSettings(beforeOmissions bool) *Seed {
	if beforeOmissions && !fixture.hasExportOmissions || !beforeOmissions && !fixture.hasExportDefaults {
		return nil
	}
	legacy := *fixture
	legacy.hasExportDefaults = false
	legacy.hasExportOmissions = fixture.hasExportOmissions && !beforeOmissions
	legacy.ContentTypes = slices.Clone(fixture.ContentTypes)
	for i, model := range legacy.ContentTypes {
		legacy.ContentTypes[i].Fields = slices.Clone(model.Fields)
		for j := range model.Fields {
			field := &legacy.ContentTypes[i].Fields[j]
			field.DefaultValue = nil
			if beforeOmissions {
				field.Omitted = false
			}
		}
	}
	return &legacy
}

// scope finds the one space and environment that the exported resources name.
func (input exportDocument) scope() (space, environment string, err error) {
	merge := func(found *string, id, source string) error {
		if *found == "" {
			*found = id
		}
		if id != "" && id != *found {
			return fmt.Errorf("%s: %q conflicts with %q elsewhere in the export", source, id, *found)
		}
		return nil
	}
	check := func(collection string, index int, scope exportScope) error {
		source := fmt.Sprintf("%s[%d].sys", collection, index)
		if err := merge(&space, scope.Space.Sys.ID, source+".space"); err != nil {
			return err
		}
		return merge(&environment, scope.Environment.Sys.ID, source+".environment")
	}
	for i, locale := range input.Locales {
		if err := check("locales", i, locale.Sys); err != nil {
			return "", "", err
		}
	}
	for i, contentType := range input.ContentTypes {
		if err := check("contentTypes", i, contentType.Sys.exportScope); err != nil {
			return "", "", err
		}
	}
	for i, entry := range input.Entries {
		if err := check("entries", i, entry.Sys.exportScope); err != nil {
			return "", "", err
		}
	}
	for i, asset := range input.Assets {
		if err := check("assets", i, asset.Sys.exportScope); err != nil {
			return "", "", err
		}
	}
	if space == "" {
		return "", "", errors.New("sys.space: no exported resource identifies its space")
	}
	if environment == "" {
		environment = "master"
	}
	return space, environment, nil
}

// document maps a resource to the native format. An export holds one set of
// field values per resource, so a nonempty ambiguity explains why those values
// cannot be trusted as the published snapshot.
func (resource exportResource) document() (document resourceDocument, ambiguity string) {
	sys := resource.Sys
	document = resourceDocument{
		ID: sys.ID, ContentType: sys.ContentType.Sys.ID, Fields: resource.Fields,
		Status: "published", Sys: sys.resourceMetadata,
	}

	if sys.Version == nil && sys.Revision != nil {
		// Delivery resources have a revision and no version. Their timestamps
		// describe the first and the latest publication.
		document.Sys.FirstPublishedAt = sys.CreatedAt
		document.Sys.PublishedAt = sys.UpdatedAt
		return document, ""
	}

	switch {
	case sys.PublishedVersion == nil:
	case sys.Version == nil:
		ambiguity = "sys.version is missing, so the fields may be newer than the published version"
	case *sys.Version-1 > *sys.PublishedVersion:
		ambiguity = fmt.Sprintf("version %d has changes after published version %d, whose fields are not in the export", *sys.Version, *sys.PublishedVersion)
	default:
		if locale := unpublishedLocale(resource); locale != "" {
			ambiguity = fmt.Sprintf("locale %q has unpublished changes that the export does not separate from the published fields", locale)
			break
		}
		if sys.Revision == nil {
			document.Sys.Revision = sys.PublishedCounter
		}
		return document, ""
	}
	document.Status = "draft"
	document.Sys = resourceMetadata{Version: sys.Version, CreatedAt: sys.CreatedAt, UpdatedAt: sys.UpdatedAt}
	return document, ambiguity
}

// unpublishedLocale returns a locale whose exported values are not published.
// A draft locale without values does not affect the snapshot.
func unpublishedLocale(resource exportResource) string {
	statuses := resource.Sys.FieldStatus["*"]
	for _, locale := range slices.Sorted(maps.Keys(statuses)) {
		switch statuses[locale] {
		case "published":
			continue
		case "changed":
			return locale
		}
		for _, translations := range resource.Fields {
			if _, exists := translations[locale]; exists {
				return locale
			}
		}
	}
	return ""
}
