package store

import (
	"fmt"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

// Change is the latest change to the published view of one resource. A newer
// change to the same resource replaces it and takes the next sequence.
type Change struct {
	Sequence         int64
	Kind             Kind
	ID               string
	Revision         int
	FirstPublishedAt time.Time
	// DeletedAt is zero while the resource is published.
	DeletedAt time.Time
}

// ChangeFilter limits changes by empty or exact values and by their state.
type ChangeFilter struct {
	Kind        Kind
	ContentType string
	Published   bool
	Deleted     bool
}

// SavePublication saves a resource whose snapshot was published or removed and
// records the change in the same transaction.
func (tx *Tx) SavePublication(scope Scope, kind Kind, resource seed.Resource) error {
	if err := tx.Save(scope, kind, resource); err != nil {
		return err
	}
	var deletedAt any
	if resource.Published == nil {
		deletedAt = resource.UpdatedAt.Format(time.RFC3339Nano)
	}
	if _, err := tx.sql.ExecContext(tx.ctx, `
		INSERT OR REPLACE INTO changes (
			space, environment, kind, id, content_type, revision, first_published_at, deleted_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		scope.Space, scope.Environment, kind, resource.ID, resource.ContentType, resource.History.Revision,
		resource.History.FirstPublishedAt.Format(time.RFC3339Nano), deletedAt); err != nil {
		return fmt.Errorf("record change of %s %q: %w", kind, resource.ID, err)
	}
	return nil
}

// recordPublished records the published resources of a new catalog.
func (tx *Tx) recordPublished(scope Scope) error {
	if _, err := tx.sql.ExecContext(tx.ctx, `
		INSERT INTO changes (space, environment, kind, id, content_type, revision, first_published_at)
		SELECT space, environment, kind, id, content_type, revision, first_published_at FROM resources
		WHERE space = ? AND environment = ? AND published IS NOT NULL ORDER BY kind, id`,
		scope.Space, scope.Environment); err != nil {
		return fmt.Errorf("record published resources: %w", err)
	}
	return nil
}

// SyncState returns the key that authenticates the sync tokens of a scope and
// the sequence of its last change, or zero without changes. The key lasts until
// the seed is imported again, which also replaces the recorded changes.
func (tx *Tx) SyncState(scope Scope) (key string, latest int64, err error) {
	err = tx.sql.QueryRowContext(tx.ctx, `
		SELECT sync_key, (
			SELECT coalesce(max(sequence), 0) FROM changes
			WHERE changes.space = catalogs.space AND changes.environment = catalogs.environment
		) FROM catalogs WHERE space = ? AND environment = ?`,
		scope.Space, scope.Environment).Scan(&key, &latest)
	if err != nil {
		return "", 0, fmt.Errorf("read sync state of %q/%q: %w", scope.Space, scope.Environment, err)
	}
	return key, latest, nil
}

// Changes lists up to limit changes after one sequence and up to another in the
// order in which they were committed.
func (tx *Tx) Changes(scope Scope, filter ChangeFilter, after, until int64, limit int) ([]Change, error) {
	rows, err := tx.sql.QueryContext(tx.ctx, `
		SELECT sequence, kind, id, revision, first_published_at, deleted_at FROM changes
		WHERE sequence > ? AND sequence <= ? AND space = ? AND environment = ?
			AND (? = '' OR kind = ?) AND (? = '' OR content_type = ?)
			AND CASE WHEN deleted_at IS NULL THEN ? ELSE ? END
		ORDER BY sequence LIMIT ?`,
		after, until, scope.Space, scope.Environment,
		filter.Kind, filter.Kind, filter.ContentType, filter.ContentType,
		filter.Published, filter.Deleted, limit)
	if err != nil {
		return nil, fmt.Errorf("list changes in %q/%q: %w", scope.Space, scope.Environment, err)
	}
	defer rows.Close()

	var changes []Change
	for rows.Next() {
		var change Change
		var firstPublishedAt string
		var deletedAt *string
		if err := rows.Scan(&change.Sequence, &change.Kind, &change.ID, &change.Revision, &firstPublishedAt, &deletedAt); err != nil {
			return nil, fmt.Errorf("read stored change: %w", err)
		}
		if change.FirstPublishedAt, err = time.Parse(time.RFC3339Nano, firstPublishedAt); err != nil {
			return nil, fmt.Errorf("decode first_published_at: %w", err)
		}
		if deletedAt != nil {
			if change.DeletedAt, err = time.Parse(time.RFC3339Nano, *deletedAt); err != nil {
				return nil, fmt.Errorf("decode deleted_at: %w", err)
			}
		}
		changes = append(changes, change)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stored changes: %w", err)
	}
	return changes, nil
}
