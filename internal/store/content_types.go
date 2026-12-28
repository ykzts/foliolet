package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

// ContentType is a content type with its latest draft and, while it is
// activated, the definition that applies to entries. FirstPublishedAt is zero
// before the first activation.
type ContentType struct {
	Draft            seed.ContentType
	Activated        *seed.ContentType
	Version          int
	PublishedVersion int
	PublishedCounter int
	CreatedAt        time.Time
	UpdatedAt        time.Time
	FirstPublishedAt time.Time
	PublishedAt      time.Time
}

const contentTypeColumns = `
	draft, published, version, created_at, updated_at,
	published_version, published_counter, first_published_at, published_at`

// ContentTypes lists the content types of a scope in creation order, whether
// they are activated or not.
func (tx *Tx) ContentTypes(scope Scope) ([]ContentType, error) {
	rows, err := tx.sql.QueryContext(tx.ctx, "SELECT "+contentTypeColumns+`
		FROM content_types WHERE space = ? AND environment = ? ORDER BY position`, scope.Space, scope.Environment)
	if err != nil {
		return nil, fmt.Errorf("list content types in %q/%q: %w", scope.Space, scope.Environment, err)
	}
	defer rows.Close()

	var contentTypes []ContentType
	for rows.Next() {
		contentType, err := readContentType(rows)
		if err != nil {
			return nil, fmt.Errorf("decode stored content type: %w", err)
		}
		contentTypes = append(contentTypes, contentType)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stored content types: %w", err)
	}
	return contentTypes, nil
}

// activatedContentTypes skips the drafts, because every API request needs the
// catalog.
func (tx *Tx) activatedContentTypes(scope Scope) ([]seed.ContentType, error) {
	rows, err := tx.sql.QueryContext(tx.ctx, `
		SELECT published FROM content_types
		WHERE space = ? AND environment = ? AND published IS NOT NULL ORDER BY position`, scope.Space, scope.Environment)
	if err != nil {
		return nil, fmt.Errorf("list activated content types in %q/%q: %w", scope.Space, scope.Environment, err)
	}
	defer rows.Close()

	var definitions []seed.ContentType
	for rows.Next() {
		var published string
		if err := rows.Scan(&published); err != nil {
			return nil, fmt.Errorf("read activated content type: %w", err)
		}
		var definition seed.ContentType
		if err := json.Unmarshal([]byte(published), &definition); err != nil {
			return nil, fmt.Errorf("decode activated content type: %w", err)
		}
		definitions = append(definitions, definition)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate activated content types: %w", err)
	}
	return definitions, nil
}

// ContentType reads one content type. If it is missing, the error wraps
// sql.ErrNoRows.
func (tx *Tx) ContentType(scope Scope, id string) (ContentType, error) {
	contentType, err := readContentType(tx.sql.QueryRowContext(tx.ctx, "SELECT "+contentTypeColumns+`
		FROM content_types WHERE space = ? AND environment = ? AND id = ?`, scope.Space, scope.Environment, id))
	if err != nil {
		return ContentType{}, fmt.Errorf("read content type %q in %q/%q: %w", id, scope.Space, scope.Environment, err)
	}
	return contentType, nil
}

// SaveContentType creates or replaces a content type. A replacement keeps its
// order.
func (tx *Tx) SaveContentType(scope Scope, contentType ContentType) error {
	id := contentType.Draft.ID
	draft, err := json.Marshal(contentType.Draft)
	if err != nil {
		return fmt.Errorf("encode content type %q: %w", id, err)
	}
	var published, publishedVersion, firstPublishedAt, publishedAt any
	if !contentType.FirstPublishedAt.IsZero() {
		firstPublishedAt = contentType.FirstPublishedAt.Format(time.RFC3339Nano)
	}
	if contentType.Activated != nil {
		activated, err := json.Marshal(contentType.Activated)
		if err != nil {
			return fmt.Errorf("encode activated content type %q: %w", id, err)
		}
		published = string(activated)
		publishedVersion = contentType.PublishedVersion
		publishedAt = contentType.PublishedAt.Format(time.RFC3339Nano)
	}
	if _, err := tx.sql.ExecContext(tx.ctx, `
		INSERT INTO content_types (space, environment, id, `+contentTypeColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (space, environment, id) DO UPDATE SET
			draft = excluded.draft,
			published = excluded.published,
			version = excluded.version,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at,
			published_version = excluded.published_version,
			published_counter = excluded.published_counter,
			first_published_at = excluded.first_published_at,
			published_at = excluded.published_at`,
		scope.Space, scope.Environment, id, string(draft), published, contentType.Version,
		contentType.CreatedAt.Format(time.RFC3339Nano), contentType.UpdatedAt.Format(time.RFC3339Nano),
		publishedVersion, contentType.PublishedCounter, firstPublishedAt, publishedAt); err != nil {
		return fmt.Errorf("save content type %q in %q/%q: %w", id, scope.Space, scope.Environment, err)
	}
	return nil
}

// DeleteContentType does not check whether entries use the content type.
func (tx *Tx) DeleteContentType(scope Scope, id string) error {
	result, err := tx.sql.ExecContext(tx.ctx, `
		DELETE FROM content_types WHERE space = ? AND environment = ? AND id = ?`, scope.Space, scope.Environment, id)
	if err != nil {
		return fmt.Errorf("delete content type %q: %w", id, err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count deleted content types: %w", err)
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// HasEntries reports whether any entry, published or not, has the content type.
func (tx *Tx) HasEntries(scope Scope, contentType string) (found bool, err error) {
	err = tx.sql.QueryRowContext(tx.ctx, `
		SELECT EXISTS (SELECT 1 FROM resources
			WHERE space = ? AND environment = ? AND kind = ? AND content_type = ?)`,
		scope.Space, scope.Environment, Entry, contentType).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("look for entries of content type %q: %w", contentType, err)
	}
	return found, nil
}

// RemoveEntryFields discards the values of fields from the drafts and the
// published snapshots of all entries of a content type. It is not a change of
// the entries, so their versions and timestamps stay the same.
func (tx *Tx) RemoveEntryFields(scope Scope, contentType string, fields []string) error {
	entries, err := tx.List(scope, Entry)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.ContentType != contentType {
			continue
		}
		removed := removeFields(entry.Draft, fields)
		if entry.Published != nil {
			removed = removeFields(entry.Published.Fields, fields) || removed
		}
		if !removed {
			continue
		}
		if err := tx.Save(scope, Entry, entry); err != nil {
			return err
		}
	}
	return nil
}

func removeFields(values seed.Fields, fields []string) (removed bool) {
	for _, field := range fields {
		if _, exists := values[field]; exists {
			delete(values, field)
			removed = true
		}
	}
	return removed
}

// importContentTypes stores the content types of a seed as activated.
func (tx *Tx) importContentTypes(data *seed.Seed) error {
	created := time.Unix(0, 0).UTC()
	for _, definition := range data.ContentTypes {
		if err := tx.SaveContentType(Scope{Space: data.Space, Environment: data.Environment}, ContentType{
			Draft: definition, Activated: &definition, Version: 2, PublishedVersion: 1, PublishedCounter: 1,
			CreatedAt: created, UpdatedAt: created, FirstPublishedAt: created, PublishedAt: created,
		}); err != nil {
			return fmt.Errorf("import SQLite seed: %w", err)
		}
	}
	return nil
}

func readContentType(row interface{ Scan(...any) error }) (contentType ContentType, err error) {
	var draft, createdAt, updatedAt string
	var published, firstPublishedAt, publishedAt *string
	var publishedVersion *int
	if err := row.Scan(&draft, &published, &contentType.Version, &createdAt, &updatedAt,
		&publishedVersion, &contentType.PublishedCounter, &firstPublishedAt, &publishedAt); err != nil {
		return ContentType{}, err
	}
	if err := json.Unmarshal([]byte(draft), &contentType.Draft); err != nil {
		return ContentType{}, fmt.Errorf("decode draft: %w", err)
	}
	if published != nil {
		// The schema requires all publication columns to accompany a definition.
		if err := json.Unmarshal([]byte(*published), &contentType.Activated); err != nil {
			return ContentType{}, fmt.Errorf("decode activated definition: %w", err)
		}
		contentType.PublishedVersion = *publishedVersion
	}
	for _, column := range []struct {
		name   string
		value  *string
		target *time.Time
	}{
		{"created_at", &createdAt, &contentType.CreatedAt},
		{"updated_at", &updatedAt, &contentType.UpdatedAt},
		{"first_published_at", firstPublishedAt, &contentType.FirstPublishedAt},
		{"published_at", publishedAt, &contentType.PublishedAt},
	} {
		if column.value == nil {
			continue
		}
		if *column.target, err = time.Parse(time.RFC3339Nano, *column.value); err != nil {
			return ContentType{}, fmt.Errorf("decode %s: %w", column.name, err)
		}
	}
	return contentType, nil
}
