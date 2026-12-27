package store

import (
	"crypto/rand"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
)

// upgradableVersion is the only earlier format that this build can convert. It
// was written by v0.1.0 to v0.1.2 and lacks the synchronization state.
const upgradableVersion = 2

// upgradeSchema describes schema version 3 as of its release. Keep it unchanged
// when the current schema moves on. SQLite requires a default for a column that
// is added to existing rows, but every catalog receives its own key.
const upgradeSchema = `
ALTER TABLE catalogs ADD COLUMN sync_key TEXT NOT NULL DEFAULT '';

CREATE TABLE changes (
	sequence INTEGER PRIMARY KEY AUTOINCREMENT,
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('Entry', 'Asset')),
	id TEXT NOT NULL,
	content_type TEXT NOT NULL,
	revision INTEGER NOT NULL,
	first_published_at TEXT NOT NULL,
	deleted_at TEXT,
	UNIQUE (space, environment, kind, id),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment)
) STRICT;

PRAGMA user_version = 3;
`

// upgradeFile converts a file of the upgradable version. It does not touch the
// stored resources. Earlier deletions are unknown, so synchronization starts
// with the published view, as it does for a new catalog.
func (tx *Tx) upgradeFile(fixtures []*seed.Seed) error {
	if _, err := tx.sql.ExecContext(tx.ctx, upgradeSchema); err != nil {
		return fmt.Errorf("upgrade SQLite schema: %w", err)
	}
	for _, fixture := range fixtures {
		scope := Scope{Space: fixture.Space, Environment: fixture.Environment}
		if _, err := tx.sql.ExecContext(tx.ctx, `
			UPDATE catalogs SET sync_key = ? WHERE space = ? AND environment = ?`,
			rand.Text(), scope.Space, scope.Environment); err != nil {
			return fmt.Errorf("initialize sync state of %q/%q: %w", scope.Space, scope.Environment, err)
		}
		if err := tx.recordPublished(scope); err != nil {
			return err
		}
	}
	return nil
}
