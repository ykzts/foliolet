package seed

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	localePattern = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)
)

func ValidID(id string) bool {
	return idPattern.MatchString(id) && id != "." && id != ".."
}

type validationScope struct {
	locales      map[string]Locale
	contentTypes map[string]struct{}
	tags         map[string]string
	warnings     []string
}

func validateManifest(input manifest) (validationScope, error) {
	scope := validationScope{
		locales:      make(map[string]Locale),
		contentTypes: make(map[string]struct{}),
		tags:         make(map[string]string),
	}
	if input.Version != 1 {
		return scope, fmt.Errorf("version: expected 1, got %d", input.Version)
	}
	if !ValidID(input.Space) {
		return scope, fmt.Errorf("space: invalid ID %q", input.Space)
	}
	if !ValidID(input.Environment) {
		return scope, fmt.Errorf("environment: invalid ID %q", input.Environment)
	}
	for i, tag := range input.Tags {
		if _, duplicate := scope.tags[tag.ID]; !ValidID(tag.ID) || duplicate {
			return scope, fmt.Errorf("tags[%d].id: invalid or duplicate tag ID %q", i, tag.ID)
		}
		if tag.Visibility != "public" && tag.Visibility != "private" {
			return scope, fmt.Errorf("tags[%d].visibility: expected public or private", i)
		}
		scope.tags[tag.ID] = tag.Visibility
	}

	defaults := 0
	localeCodes := make(map[string]struct{}, len(input.Locales))
	for i, locale := range input.Locales {
		if !localePattern.MatchString(locale.Code) {
			return scope, fmt.Errorf("locales[%d].code: invalid locale %q", i, locale.Code)
		}
		code := strings.ToLower(locale.Code)
		if _, duplicate := localeCodes[code]; duplicate {
			return scope, fmt.Errorf("locales[%d].code: duplicate locale %q", i, locale.Code)
		}
		localeCodes[code] = struct{}{}
		scope.locales[locale.Code] = locale
		if locale.Default {
			defaults++
			if locale.Fallback != "" {
				return scope, fmt.Errorf("locales[%d].fallback: the default locale cannot have a fallback", i)
			}
		}
	}
	if defaults != 1 {
		return scope, fmt.Errorf("locales: expected exactly one default locale, got %d", defaults)
	}
	for i, locale := range input.Locales {
		if _, ok := scope.locales[locale.Fallback]; locale.Fallback != "" && !ok {
			return scope, fmt.Errorf("locales[%d].fallback: unknown locale %q", i, locale.Fallback)
		}
		visited := make(map[string]bool)
		for code := locale.Code; code != ""; code = scope.locales[code].Fallback {
			if visited[code] {
				return scope, fmt.Errorf("locales[%d].fallback: cycle through locale %q", i, code)
			}
			visited[code] = true
		}
	}

	for i, contentType := range input.ContentTypes {
		path := fmt.Sprintf("contentTypes[%d]", i)
		if !ValidID(contentType.ID) {
			return scope, fmt.Errorf("%s.id: invalid ID %q", path, contentType.ID)
		}
		if _, duplicate := scope.contentTypes[contentType.ID]; duplicate {
			return scope, fmt.Errorf("%s.id: duplicate content type %q", path, contentType.ID)
		}
		scope.contentTypes[contentType.ID] = struct{}{}
		fields := make(map[string]bool)
		for j, field := range contentType.Fields {
			if !ValidID(field.ID) || fields[field.ID] {
				return scope, fmt.Errorf("%s.fields[%d].id: invalid or duplicate field ID %q", path, j, field.ID)
			}
			fields[field.ID] = true
			source := fmt.Sprintf("%s %q: field %q", path, contentType.ID, field.ID)
			if err := scope.checkValidations(source, field); err != nil {
				return scope, err
			}
			if field.Items != nil {
				if err := scope.checkValidations(source+" items", *field.Items); err != nil {
					return scope, err
				}
			}
		}
	}
	return scope, nil
}

func (scope *validationScope) checkValidations(source string, field interface {
	Constraints() ([]Constraint, []string, error)
}) error {
	_, unsupported, err := field.Constraints()
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	for _, reason := range unsupported {
		scope.warnings = append(scope.warnings, fmt.Sprintf("%s: %s; publishing does not enforce it", source, reason))
	}
	return nil
}

func (scope validationScope) validateFields(fields Fields, path string) error {
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		if !ValidID(field) {
			return fmt.Errorf("%s: invalid field ID %q", path, field)
		}
		translations := fields[field]
		if translations == nil {
			return fmt.Errorf("%s.%s: expected an object keyed by locale", path, field)
		}
		for _, code := range slices.Sorted(maps.Keys(translations)) {
			if _, ok := scope.locales[code]; !ok {
				return fmt.Errorf("%s.%s.%s: unknown locale", path, field, code)
			}
		}
	}
	return nil
}

func (scope validationScope) validateResource(document resourceDocument, entry bool) (Resource, error) {
	if !ValidID(document.ID) {
		return Resource{}, fmt.Errorf("id: invalid ID %q", document.ID)
	}
	if entry {
		if _, ok := scope.contentTypes[document.ContentType]; !ok {
			return Resource{}, fmt.Errorf("contentType: unknown content type %q", document.ContentType)
		}
	} else if document.ContentType != "" {
		return Resource{}, fmt.Errorf("contentType: assets do not have a content type")
	}
	if err := scope.validateFields(document.Fields, "fields"); err != nil {
		return Resource{}, err
	}
	tags, err := scope.publicTags(document.Tags, "tags")
	if err != nil {
		return Resource{}, err
	}

	sys := document.Sys
	createdAt, err := parseTimestamp(sys.CreatedAt, time.Unix(0, 0).UTC(), "sys.createdAt")
	if err != nil {
		return Resource{}, err
	}
	updatedAt, err := parseTimestamp(sys.UpdatedAt, createdAt, "sys.updatedAt")
	if err != nil {
		return Resource{}, err
	}
	if updatedAt.Before(createdAt) {
		return Resource{}, fmt.Errorf("sys.updatedAt: precedes sys.createdAt")
	}
	resource := Resource{
		ID: document.ID, ContentType: document.ContentType, Draft: document.Fields.Clone(), DraftTags: tags,
		Version: 1, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}

	if err := scope.setPublication(document, &resource); err != nil {
		return Resource{}, err
	}
	if sys.Version != nil {
		resource.Version = *sys.Version
	}
	if resource.Version < 1 {
		return Resource{}, fmt.Errorf("sys.version: must be positive")
	}
	if publication := resource.Published; publication != nil {
		expected := publication.PublishedVersion + 1
		if document.Status == "changed" {
			expected++
		}
		if resource.Version < expected ||
			(document.Status == "published" && resource.Version != expected) {
			return Resource{}, fmt.Errorf("sys.version: inconsistent with status and sys.publishedVersion")
		}
	}
	return resource, nil
}

func (scope validationScope) publicTags(ids []string, path string) ([]string, error) {
	var tags []string
	seen := make(map[string]bool, len(ids))
	for i, id := range ids {
		visibility, defined := scope.tags[id]
		if !defined || seen[id] {
			return nil, fmt.Errorf("%s[%d]: unknown or duplicate tag ID %q", path, i, id)
		}
		seen[id] = true
		if visibility == "public" {
			tags = append(tags, id)
		}
	}
	return tags, nil
}

func (scope validationScope) setPublication(document resourceDocument, resource *Resource) error {
	sys := document.Sys
	fields := document.Fields
	tags := resource.DraftTags
	if document.Status != "changed" && document.PublishedTags != nil {
		return fmt.Errorf("publishedTags: only valid with status changed")
	}
	switch document.Status {
	case "", "draft":
		if document.PublishedFields != nil {
			return fmt.Errorf("publishedFields: only valid with status changed")
		}
		if sys.PublishedVersion != nil || sys.PublishedCounter != nil || sys.Revision != nil || sys.FirstPublishedAt != nil || sys.PublishedAt != nil {
			return fmt.Errorf("sys: publication metadata requires a published snapshot")
		}
		return nil
	case "published":
		if document.PublishedFields != nil {
			return fmt.Errorf("publishedFields: only valid with status changed")
		}
	case "changed":
		if document.PublishedFields == nil {
			return fmt.Errorf("publishedFields: required with status changed")
		}
		fields = document.PublishedFields
		if err := scope.validateFields(fields, "publishedFields"); err != nil {
			return err
		}
		var err error
		tags, err = scope.publicTags(document.PublishedTags, "publishedTags")
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("status: expected draft, published, or changed, got %q", document.Status)
	}

	publishedAt, err := parseTimestamp(sys.PublishedAt, resource.UpdatedAt, "sys.publishedAt")
	if err != nil {
		return err
	}
	if publishedAt.Before(resource.CreatedAt) || publishedAt.After(resource.UpdatedAt) {
		return fmt.Errorf("sys.publishedAt: must be between sys.createdAt and sys.updatedAt")
	}
	firstPublishedAt, err := parseTimestamp(sys.FirstPublishedAt, publishedAt, "sys.firstPublishedAt")
	if err != nil {
		return err
	}
	if firstPublishedAt.Before(resource.CreatedAt) || firstPublishedAt.After(publishedAt) {
		return fmt.Errorf("sys.firstPublishedAt: must be between sys.createdAt and sys.publishedAt")
	}
	publication := &Publication{
		Fields: fields.Clone(), Tags: tags, PublishedVersion: 1, PublishedAt: publishedAt,
	}

	if sys.PublishedVersion != nil {
		publication.PublishedVersion = *sys.PublishedVersion
	}
	history := PublicationHistory{Revision: 1, FirstPublishedAt: firstPublishedAt}
	if sys.Revision != nil {
		history.Revision = *sys.Revision
	}
	history.Counter = history.Revision
	if sys.PublishedCounter != nil {
		history.Counter = *sys.PublishedCounter
	}
	if publication.PublishedVersion < 1 || publication.PublishedVersion > int(^uint(0)>>1)-2 {
		return fmt.Errorf("sys.publishedVersion: outside supported positive version range")
	}
	if history.Revision < 1 {
		return fmt.Errorf("sys.revision: must be positive")
	}
	if history.Counter < 1 {
		return fmt.Errorf("sys.publishedCounter: must be positive")
	}
	resource.History = history
	resource.Published = publication
	resource.Version = publication.PublishedVersion + 1
	if document.Status == "changed" {
		resource.Version++
	}
	return nil
}

func parseTimestamp(value *string, fallback time.Time, field string) (time.Time, error) {
	if value == nil {
		return fallback, nil
	}
	parsed, err := time.Parse(time.RFC3339, *value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: %w", field, err)
	}
	return parsed.UTC(), nil
}
