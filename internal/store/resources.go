package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

const insertResource = `
INSERT INTO resources (
	space, environment, kind, id, content_type, draft, published, version,
	created_at, updated_at, published_version, published_counter, revision, first_published_at, published_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

const updateResource = insertResource + `
ON CONFLICT (space, environment, kind, id) DO UPDATE SET
	content_type = excluded.content_type,
	draft = excluded.draft,
	published = excluded.published,
	version = excluded.version,
	created_at = excluded.created_at,
	updated_at = excluded.updated_at,
	published_version = excluded.published_version,
	published_counter = excluded.published_counter,
 revision = excluded.revision,
	first_published_at = excluded.first_published_at,
	published_at = excluded.published_at`

const resourceColumns = `
	id, content_type, draft, published, version, created_at, updated_at,
	published_version, published_counter, revision, first_published_at, published_at, draft_tags, published_tags`

// Save creates or replaces a record within its scope and resource namespace.
// Use SavePublication if the published snapshot changes.
func (tx *Tx) Save(scope Scope, kind Kind, resource seed.Resource) error {
	return tx.save(updateResource, scope, kind, resource)
}

func (tx *Tx) Delete(key Key) error {
	result, err := tx.sql.ExecContext(tx.ctx, `
		DELETE FROM resources WHERE space = ? AND environment = ? AND kind = ? AND id = ?`,
		key.Space, key.Environment, key.Kind, key.ID)
	if err != nil {
		return fmt.Errorf("delete %s %q: %w", key.Kind, key.ID, err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count deleted %s records: %w", key.Kind, err)
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (tx *Tx) save(query string, scope Scope, kind Kind, resource seed.Resource) error {
	draft, err := encodeFields(resource.Draft)
	if err != nil {
		return fmt.Errorf("encode draft for %s %q: %w", kind, resource.ID, err)
	}
	var snapshot, publishedVersion, firstPublishedAt, publishedAt any
	if !resource.History.FirstPublishedAt.IsZero() {
		firstPublishedAt = resource.History.FirstPublishedAt.Format(time.RFC3339Nano)
	}
	if publication := resource.Published; publication != nil {
		snapshot, err = encodeFields(publication.Fields)
		if err != nil {
			return fmt.Errorf("encode publication for %s %q: %w", kind, resource.ID, err)
		}
		publishedVersion = publication.PublishedVersion
		publishedAt = publication.PublishedAt.Format(time.RFC3339Nano)
	}
	_, err = tx.sql.ExecContext(tx.ctx, query,
		scope.Space, scope.Environment, kind, resource.ID, resource.ContentType,
		draft, snapshot, resource.Version, resource.CreatedAt.Format(time.RFC3339Nano),
		resource.UpdatedAt.Format(time.RFC3339Nano), publishedVersion, resource.History.Counter, resource.History.Revision, firstPublishedAt, publishedAt)
	if err != nil {
		return fmt.Errorf("save %s %q in %q/%q: %w", kind, resource.ID, scope.Space, scope.Environment, err)
	}
	if err := tx.saveResourceTags(scope, kind, resource, query == insertResource); err != nil {
		return fmt.Errorf("save tags of %s %q in %q/%q: %w", kind, resource.ID, scope.Space, scope.Environment, err)
	}
	return nil
}

func encodeFields(fields seed.Fields) (string, error) {
	if fields == nil {
		fields = seed.Fields{}
	}
	data, err := json.Marshal(fields)
	return string(data), err
}

func (tx *Tx) Get(key Key) (seed.Resource, error) {
	row := tx.sql.QueryRowContext(tx.ctx, "SELECT "+resourceColumns+" FROM resources"+joinResourceTags+`
		WHERE space = ? AND environment = ? AND kind = ? AND id = ?`,
		key.Space, key.Environment, key.Kind, key.ID)
	resource, err := readResource(row)
	if err != nil {
		return seed.Resource{}, fmt.Errorf("read %s %q in %q/%q: %w", key.Kind, key.ID, key.Space, key.Environment, err)
	}
	return resource, nil
}

func (tx *Tx) List(scope Scope, kind Kind) ([]seed.Resource, error) {
	return tx.list(scope, kind, "")
}

// list returns the resources of every content type if contentType is empty.
func (tx *Tx) list(scope Scope, kind Kind, contentType string) ([]seed.Resource, error) {
	rows, err := tx.sql.QueryContext(tx.ctx, "SELECT "+resourceColumns+" FROM resources"+joinResourceTags+`
		WHERE space = ? AND environment = ? AND kind = ? AND (? = '' OR content_type = ?) ORDER BY id`,
		scope.Space, scope.Environment, kind, contentType, contentType)
	if err != nil {
		return nil, fmt.Errorf("list %s in %q/%q: %w", kind, scope.Space, scope.Environment, err)
	}
	defer rows.Close()

	resources := make([]seed.Resource, 0)
	for rows.Next() {
		resource, err := readResource(rows)
		if err != nil {
			return nil, fmt.Errorf("decode stored %s: %w", kind, err)
		}
		resources = append(resources, resource)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stored %s: %w", kind, err)
	}
	return resources, nil
}

// EntryContentTypes maps the IDs of the entries that exist, published or not, to
// their content types.
func (tx *Tx) EntryContentTypes(scope Scope, ids []string) (map[string]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encode entry IDs: %w", err)
	}
	rows, err := tx.sql.QueryContext(tx.ctx, `
		SELECT id, content_type FROM resources
		WHERE space = ? AND environment = ? AND kind = ? AND id IN (SELECT value FROM json_each(?))`,
		scope.Space, scope.Environment, Entry, string(list))
	if err != nil {
		return nil, fmt.Errorf("list content types in %q/%q: %w", scope.Space, scope.Environment, err)
	}
	defer rows.Close()
	contentTypes := make(map[string]string, len(ids))
	for rows.Next() {
		var id, contentType string
		if err := rows.Scan(&id, &contentType); err != nil {
			return nil, fmt.Errorf("read content type of an entry: %w", err)
		}
		contentTypes[id] = contentType
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate content types of entries: %w", err)
	}
	return contentTypes, nil
}

func readResource(row interface{ Scan(...any) error }) (resource seed.Resource, err error) {
	var draft, createdAt, updatedAt string
	var snapshot, firstPublishedAt, publishedAt, draftTags, publishedTags *string
	var publishedVersion *int
	if err := row.Scan(
		&resource.ID, &resource.ContentType, &draft, &snapshot, &resource.Version,
		&createdAt, &updatedAt, &publishedVersion, &resource.History.Counter, &resource.History.Revision, &firstPublishedAt, &publishedAt,
		&draftTags, &publishedTags,
	); err != nil {
		return seed.Resource{}, err
	}
	if err := json.Unmarshal([]byte(draft), &resource.Draft); err != nil {
		return seed.Resource{}, fmt.Errorf("decode draft: %w", err)
	}
	if resource.DraftTags, err = decodeTags(draftTags); err != nil {
		return seed.Resource{}, err
	}
	if resource.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt); err != nil {
		return seed.Resource{}, fmt.Errorf("decode created_at: %w", err)
	}
	if resource.UpdatedAt, err = time.Parse(time.RFC3339Nano, updatedAt); err != nil {
		return seed.Resource{}, fmt.Errorf("decode updated_at: %w", err)
	}
	if firstPublishedAt != nil {
		if resource.History.FirstPublishedAt, err = time.Parse(time.RFC3339Nano, *firstPublishedAt); err != nil {
			return seed.Resource{}, fmt.Errorf("decode first_published_at: %w", err)
		}
	}
	if snapshot != nil {
		// The schema requires all publication columns to accompany a snapshot.
		publication := &seed.Publication{PublishedVersion: *publishedVersion}
		if err := json.Unmarshal([]byte(*snapshot), &publication.Fields); err != nil {
			return seed.Resource{}, fmt.Errorf("decode publication: %w", err)
		}
		if publication.Tags, err = decodeTags(publishedTags); err != nil {
			return seed.Resource{}, err
		}
		if publication.PublishedAt, err = time.Parse(time.RFC3339Nano, *publishedAt); err != nil {
			return seed.Resource{}, fmt.Errorf("decode published_at: %w", err)
		}
		resource.Published = publication
	}
	return resource, nil
}
