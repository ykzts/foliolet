package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"

	"github.com/ykzts/foliolet/internal/seed"
)

// filesSchema is created on demand, so that an upgraded file receives it as
// well. A reset deletes catalogs but keeps the files, so the table must not
// refer to them.
const filesSchema = `
CREATE TABLE IF NOT EXISTS asset_files (
	space TEXT NOT NULL,
	environment TEXT NOT NULL,
	path TEXT NOT NULL,
	name TEXT NOT NULL,
	content_type TEXT NOT NULL,
	PRIMARY KEY (space, environment, path)
) STRICT, WITHOUT ROWID;
`

// OpenExistingFile opens a database of the current schema version without the
// fixtures that created it. It never creates, resets, or converts a file.
//
// The returned seed describes the stored environment for the setup of the APIs.
// It has no entries or assets, so it cannot be used to reset the store. A local
// file without a name is one that the database does not identify, because an
// earlier release created the file and no fixture was passed since.
//
// Events are discarded and the webhooks and the signing secret are replaced as
// in OpenFile.
func OpenExistingFile(ctx context.Context, path string, webhooks []seed.Webhook, secret *seed.SigningSecret) (*Store, *seed.Seed, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("open database %q: the file does not exist; pass --seed or --import to create it", path)
	}
	var stored *seed.Seed
	store, err := openPath(path, "rw", func(store *Store) error {
		return store.initialize(ctx, func(tx *Tx) (err error) {
			if err := tx.checkExistingFile(); err != nil {
				return err
			}
			if err := tx.ensureResourceTags(); err != nil {
				return err
			}
			if stored, err = tx.storedSeed(); err != nil {
				return err
			}
			stored.Webhooks, stored.SigningSecret = webhooks, secret
			if err := tx.clearEvents(); err != nil {
				return err
			}
			return tx.restoreWebhooks([]*seed.Seed{stored})
		})
	})
	if err != nil {
		return nil, nil, err
	}
	return store, stored, nil
}

func (tx *Tx) checkExistingFile() error {
	header, err := tx.inspectFile()
	switch {
	case err != nil:
		return err
	case header.empty():
		return errors.New("the file is empty; pass --seed or --import to initialize it")
	case header.application != applicationID:
		return errNotFoliolet
	case header.version != schemaVersion:
		return header.versionError()
	}
	return nil
}

func (tx *Tx) storedSeed() (*seed.Seed, error) {
	scope, err := tx.onlyScope()
	if err != nil {
		return nil, err
	}
	catalog, err := tx.Catalog(scope)
	if err != nil {
		return nil, err
	}
	files, err := tx.assetFiles(scope)
	if err != nil {
		return nil, err
	}
	return &seed.Seed{
		Space: scope.Space, Environment: scope.Environment,
		Locales: catalog.Locales, ContentTypes: catalog.ContentTypes, Files: files,
	}, nil
}

// onlyScope returns the environment that the APIs use by default. The file does
// not record which one that is, so it must have exactly one.
func (tx *Tx) onlyScope() (Scope, error) {
	rows, err := tx.sql.QueryContext(tx.ctx, "SELECT space, environment FROM catalogs")
	if err != nil {
		return Scope{}, fmt.Errorf("read stored environments: %w", err)
	}
	defer rows.Close()
	var scopes []Scope
	for rows.Next() {
		var scope Scope
		if err := rows.Scan(&scope.Space, &scope.Environment); err != nil {
			return Scope{}, fmt.Errorf("read stored environments: %w", err)
		}
		scopes = append(scopes, scope)
	}
	if err := rows.Err(); err != nil {
		return Scope{}, fmt.Errorf("read stored environments: %w", err)
	}
	if len(scopes) != 1 {
		return Scope{}, fmt.Errorf("the database contains %d environments instead of one; pass --seed or --import", len(scopes))
	}
	return scopes[0], nil
}

// recordAssetFiles stores which local files the fixtures refer to. The stored
// assets only have their URL paths, which do not reveal the names.
func (tx *Tx) recordAssetFiles(fixtures []*seed.Seed) error {
	if _, err := tx.sql.ExecContext(tx.ctx, filesSchema+"DELETE FROM asset_files;"); err != nil {
		return fmt.Errorf("prepare local asset files: %w", err)
	}
	for _, fixture := range fixtures {
		for path, file := range fixture.Files {
			if _, err := tx.sql.ExecContext(tx.ctx, `
				INSERT INTO asset_files (space, environment, path, name, content_type) VALUES (?, ?, ?, ?, ?)`,
				fixture.Space, fixture.Environment, path, file.Name, file.ContentType); err != nil {
				return fmt.Errorf("record local asset file %q: %w", path, err)
			}
		}
	}
	return nil
}

func (tx *Tx) assetFiles(scope Scope) (map[string]seed.LocalFile, error) {
	var recorded bool
	if err := tx.sql.QueryRowContext(tx.ctx, `
		SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'asset_files')`,
	).Scan(&recorded); err != nil {
		return nil, fmt.Errorf("look up local asset files: %w", err)
	}
	if !recorded {
		return tx.referencedFiles(scope)
	}
	rows, err := tx.sql.QueryContext(tx.ctx, `
		SELECT path, name, content_type FROM asset_files WHERE space = ? AND environment = ?`,
		scope.Space, scope.Environment)
	if err != nil {
		return nil, fmt.Errorf("list local asset files: %w", err)
	}
	defer rows.Close()
	files := make(map[string]seed.LocalFile)
	for rows.Next() {
		var path string
		var file seed.LocalFile
		if err := rows.Scan(&path, &file.Name, &file.ContentType); err != nil {
			return nil, fmt.Errorf("list local asset files: %w", err)
		}
		files[path] = file
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list local asset files: %w", err)
	}
	return files, nil
}

// referencedFiles finds the URL paths of local files in the stored assets. The
// files have no name.
func (tx *Tx) referencedFiles(scope Scope) (map[string]seed.LocalFile, error) {
	assets, err := tx.List(scope, Asset)
	if err != nil {
		return nil, err
	}
	files := make(map[string]seed.LocalFile)
	collect := func(fields seed.Fields) {
		for _, value := range fields["file"] {
			var file struct {
				URL string `json:"url"`
			}
			if json.Unmarshal(value, &file) != nil {
				continue
			}
			location, err := url.Parse(file.URL)
			if err == nil && location.Host == "" && strings.HasPrefix(location.Path, seed.FilePrefix) {
				files[location.Path] = seed.LocalFile{}
			}
		}
	}
	for _, asset := range assets {
		collect(asset.Draft)
		if asset.Published != nil {
			collect(asset.Published.Fields)
		}
	}
	return files, nil
}
