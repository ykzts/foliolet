package store

import (
	"encoding/json"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
)

// Tag assignments are optional alongside resources in existing SQLite files.
// Keeping them in a separate table leaves untagged rows in their original format.
const tagsSchema = `
CREATE TABLE IF NOT EXISTS resource_tags (
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	kind TEXT NOT NULL,
	id TEXT NOT NULL,
	draft_tags TEXT,
	published_tags TEXT,
	PRIMARY KEY (space, environment, kind, id),
	FOREIGN KEY (space, environment, kind, id) REFERENCES resources (space, environment, kind, id) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;
`

const joinResourceTags = " LEFT JOIN resource_tags USING (space, environment, kind, id)"

func (tx *Tx) ensureResourceTags() error {
	if _, err := tx.sql.ExecContext(tx.ctx, tagsSchema); err != nil {
		return fmt.Errorf("prepare resource tags: %w", err)
	}
	return nil
}

func (tx *Tx) saveResourceTags(scope Scope, kind Kind, resource seed.Resource, inserting bool) error {
	draft := resource.DraftTags
	var published []string
	if resource.Published != nil {
		published = resource.Published.Tags
	}
	if len(draft) == 0 && len(published) == 0 {
		if inserting {
			return nil
		}
		_, err := tx.sql.ExecContext(tx.ctx, `
			DELETE FROM resource_tags WHERE space = ? AND environment = ? AND kind = ? AND id = ?`,
			scope.Space, scope.Environment, kind, resource.ID)
		return err
	}
	draftJSON, err := encodeTags(draft)
	if err != nil {
		return err
	}
	publishedJSON, err := encodeTags(published)
	if err != nil {
		return err
	}
	_, err = tx.sql.ExecContext(tx.ctx, `
		INSERT INTO resource_tags (space, environment, kind, id, draft_tags, published_tags)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (space, environment, kind, id) DO UPDATE SET
			draft_tags = excluded.draft_tags, published_tags = excluded.published_tags`,
		scope.Space, scope.Environment, kind, resource.ID, draftJSON, publishedJSON)
	return err
}

func encodeTags(ids []string) (any, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(ids)
	return string(data), err
}

func decodeTags(data *string) ([]string, error) {
	if data == nil {
		return nil, nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(*data), &ids); err != nil {
		return nil, fmt.Errorf("decode tag assignments: %w", err)
	}
	return ids, nil
}
