package store

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

// oldestUpgradableVersion was written by v0.1.0 to v0.1.2.
const oldestUpgradableVersion = 2

// upgradable reports whether this build can convert an earlier format.
func upgradable(version int) bool {
	return version >= oldestUpgradableVersion && version < schemaVersion
}

// The following statements describe a schema version as of its release. Keep
// them unchanged when the current schema moves on.

// syncSchema leads from version 2 to 3, which was written by v0.1.3 and v0.1.4
// and adds the synchronization state. SQLite requires a default for a column
// that is added to existing rows, but every catalog receives its own key.
const syncSchema = `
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

// contentTypeSchema leads from version 3 to 4, which stores content types with
// their drafts instead of a list in the catalog.
const contentTypeSchema = `
CREATE TABLE content_types (
	position INTEGER PRIMARY KEY,
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	id TEXT NOT NULL,
	draft TEXT NOT NULL,
	published TEXT,
	version INTEGER NOT NULL CHECK (version >= 1),
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	published_version INTEGER,
	published_counter INTEGER NOT NULL,
	first_published_at TEXT,
	published_at TEXT,
	UNIQUE (space, environment, id),
	FOREIGN KEY (space, environment) REFERENCES catalogs (space, environment),
	CHECK ((published_counter = 0) = (first_published_at IS NULL)),
	CHECK ((published IS NULL AND published_version IS NULL AND published_at IS NULL) OR
		(published IS NOT NULL AND published_version IS NOT NULL AND published_at IS NOT NULL AND
			first_published_at IS NOT NULL))
) STRICT;

ALTER TABLE catalogs DROP COLUMN content_types;

PRAGMA user_version = 4;
`

// upgradeFile converts a file of an upgradable version one version at a time.
// It does not touch the stored resources.
func (tx *Tx) upgradeFile(version int, fixtures []*seed.Seed) error {
	if version < 3 {
		if err := tx.addSyncState(fixtures); err != nil {
			return err
		}
	}
	return tx.addContentTypes(fixtures)
}

// addSyncState starts synchronization with the published view, as it does for
// a new catalog, because earlier deletions are unknown.
func (tx *Tx) addSyncState(fixtures []*seed.Seed) error {
	if _, err := tx.sql.ExecContext(tx.ctx, syncSchema); err != nil {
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

// addContentTypes takes the content types from the fixtures. Earlier versions
// could not change them, and the seed digest covers them.
func (tx *Tx) addContentTypes(fixtures []*seed.Seed) error {
	if _, err := tx.sql.ExecContext(tx.ctx, contentTypeSchema); err != nil {
		return fmt.Errorf("upgrade SQLite schema: %w", err)
	}
	for _, fixture := range fixtures {
		if err := tx.importContentTypes(fixture); err != nil {
			return err
		}
	}
	return nil
}

type exportUpgrade struct {
	scope   Scope
	fixture *seed.Seed
	legacy  *seed.Seed
	digest  string
}

// upgradeExportFields changes the seeded definitions and records the new
// identity. A schema upgrade has already installed the current definitions.
func (tx *Tx) upgradeExportFields(migration exportUpgrade, updateModels bool) error {
	scope := migration.scope
	if updateModels {
		for i, model := range migration.fixture.ContentTypes {
			legacyFields := migration.legacy.ContentTypes[i].Fields
			if slices.EqualFunc(model.Fields, legacyFields, func(current, previous seed.FieldDefinition) bool {
				return current.Omitted == previous.Omitted && len(current.DefaultValue) == len(previous.DefaultValue)
			}) {
				continue
			}
			definition, err := json.Marshal(model)
			if err != nil {
				return fmt.Errorf("encode imported content type %q: %w", model.ID, err)
			}
			// An unmodified seeded row is at version 2 and was created at the
			// epoch. A locally recreated type can also be at version 2.
			if _, err := tx.sql.ExecContext(tx.ctx, `
				UPDATE content_types SET draft = ?, published = ?
				WHERE space = ? AND environment = ? AND id = ? AND version = 2 AND created_at = ?`,
				string(definition), string(definition), scope.Space, scope.Environment, model.ID,
				time.Unix(0, 0).UTC().Format(time.RFC3339Nano)); err != nil {
				return fmt.Errorf("upgrade imported content type %q: %w", model.ID, err)
			}
		}
	}
	if _, err := tx.sql.ExecContext(tx.ctx, `
		UPDATE catalogs SET seed_digest = ? WHERE space = ? AND environment = ?`,
		migration.digest, scope.Space, scope.Environment); err != nil {
		return fmt.Errorf("record upgraded seed identity for %q/%q: %w", scope.Space, scope.Environment, err)
	}
	return nil
}
