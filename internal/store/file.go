package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/ykzts/foliolet/internal/seed"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	// applicationID marks SQLite files created by Foliolet ("FOLI").
	applicationID = 0x464f4c49

	// schemaVersion identifies the stored format. Increase it when the schema,
	// the encoding of stored values, or the JSON encoding of seed.Seed changes.
	// A new seed property that is omitted when empty does not require this. The
	// seed digest rejects files whose seed has the property. Without a seed, such
	// a file opens and lacks the property.
	schemaVersion = 4
)

// FileOptions controls how OpenFile prepares an existing database.
type FileOptions struct {
	// Reset replaces the contents of any database created by Foliolet with the
	// fixtures instead of migrating it.
	Reset bool
	// OnBackup reports the completed backup before a migration begins.
	OnBackup func(path string)
}

// OpenFile opens the database at path and holds it exclusively until Close.
// An empty database is bootstrapped from the fixtures. An existing one keeps
// its resources if it was created from compatible fixtures. Supported
// migrations make a backup and apply changes in one transaction.
//
// Events and deliveries belong to one process. Reopening discards them so that
// unfinished webhook jobs never resume. It also restores the webhooks and the
// signing secret of the fixtures, which can differ between processes.
func OpenFile(ctx context.Context, path string, options FileOptions, fixtures ...*seed.Seed) (*Store, error) {
	return openPath(path, "rwc", func(store *Store) error {
		var migration fileMigration
		if err := store.initialize(ctx, func(tx *Tx) error {
			var err error
			migration, err = tx.planFile(options.Reset, fixtures)
			return err
		}); err != nil || !migration.needed() {
			return err
		}
		// The single SQLite connection retains its exclusive lock across
		// transactions, including while VACUUM copies the validated database.
		if err := store.backupFile(ctx, path, options.OnBackup); err != nil {
			return err
		}
		return store.Transact(ctx, func(tx *Tx) error {
			return tx.migrateFile(migration, fixtures)
		})
	})
}

// openPath creates a missing file only if the SQLite open mode is "rwc".
func openPath(path, mode string, initialize func(*Store) error) (*Store, error) {
	dsn, err := fileDSN(path, mode)
	if err != nil {
		return nil, fmt.Errorf("open database %q: %w", path, err)
	}
	store, err := openSQLite(dsn, true, initialize)
	var failure *sqlite.Error
	if errors.As(err, &failure) && failure.Code()&0xff == sqlite3.SQLITE_BUSY {
		err = errors.New("the file is in use by another process")
	}
	if err != nil {
		return nil, fmt.Errorf("open database %q: %w", path, err)
	}
	return store, nil
}

// fileDSN keeps the first transaction's lock for the life of the connection,
// so a second process fails at startup instead of sharing the file.
func fileDSN(path, mode string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	absolute = filepath.ToSlash(absolute)
	if !strings.HasPrefix(absolute, "/") {
		absolute = "/" + absolute // A Windows drive letter follows the root in a file URI.
	}
	location := url.URL{Scheme: "file", Path: absolute, RawQuery: url.Values{
		"_pragma": {"foreign_keys(1)", "locking_mode(exclusive)", "temp_store(memory)"},
		"_txlock": {"exclusive"},
		"mode":    {mode},
	}.Encode()}
	return location.String(), nil
}

var errNotFoliolet = errors.New("the file is not a Foliolet database")

type fileHeader struct {
	application, version, objects int
}

func (tx *Tx) inspectFile() (header fileHeader, err error) {
	if err := tx.sql.QueryRowContext(tx.ctx, `
		SELECT application_id, user_version, (SELECT count(*) FROM sqlite_schema)
		FROM pragma_application_id, pragma_user_version`,
	).Scan(&header.application, &header.version, &header.objects); err != nil {
		return fileHeader{}, fmt.Errorf("inspect SQLite file: %w", err)
	}
	return header, nil
}

func (header fileHeader) empty() bool {
	return header == fileHeader{}
}

func (header fileHeader) versionError() error {
	if upgradable(header.version) {
		return fmt.Errorf("the database uses schema version %d, but this build requires version %d; "+
			"pass the original --seed or --import to migrate it on startup", header.version, schemaVersion)
	}
	return fmt.Errorf("the database uses schema version %d, but this build requires version %d; "+
		"use a matching build or pass --reset-database with --seed or --import to replace its contents", header.version, schemaVersion)
}

type fileMigration struct {
	version int
	exports []exportUpgrade
}

func (migration fileMigration) needed() bool {
	return upgradable(migration.version) || len(migration.exports) != 0
}

// planFile prepares databases that don't need migration and validates all
// inputs for ones that do, before the backup or any migration writes.
func (tx *Tx) planFile(reset bool, fixtures []*seed.Seed) (fileMigration, error) {
	header, err := tx.inspectFile()
	if err != nil {
		return fileMigration{}, err
	}
	switch {
	case header.empty():
		return fileMigration{}, tx.bootstrapFile(fixtures)
	case header.application != applicationID:
		return fileMigration{}, errNotFoliolet
	case reset:
		if err := tx.dropTables(); err != nil {
			return fileMigration{}, err
		}
		return fileMigration{}, tx.bootstrapFile(fixtures)
	case header.version != schemaVersion && (!upgradable(header.version) || len(fixtures) == 0):
		return fileMigration{}, header.versionError()
	}
	exports, err := tx.checkSeeds(fixtures)
	if err != nil {
		return fileMigration{}, err
	}
	migration := fileMigration{version: header.version, exports: exports}
	if migration.needed() {
		return migration, nil
	}
	return fileMigration{}, tx.finishFile(fixtures)
}

func (store *Store) backupFile(ctx context.Context, path string, report func(string)) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("locate pre-migration backup: %w", err)
	}
	backup, err := os.CreateTemp(filepath.Dir(absolute), filepath.Base(absolute)+".backup-*")
	if err != nil {
		return fmt.Errorf("create pre-migration backup next to the database (the directory must be writable): %w", err)
	}
	destination := backup.Name()
	if err := backup.Close(); err != nil {
		return fmt.Errorf("prepare pre-migration backup %q: %w", destination, errors.Join(err, os.Remove(destination)))
	}
	if _, err := store.db.ExecContext(context.WithoutCancel(ctx), "VACUUM main INTO ?", destination); err != nil {
		return fmt.Errorf("write pre-migration backup %q: %w", destination, errors.Join(err, os.Remove(destination)))
	}
	if report != nil {
		report(destination)
	}
	return nil
}

func (tx *Tx) migrateFile(migration fileMigration, fixtures []*seed.Seed) error {
	upgrade := upgradable(migration.version)
	if upgrade {
		// checkSeeds confirmed that the fixtures cover every stored catalog.
		if err := tx.upgradeFile(migration.version, fixtures); err != nil {
			return err
		}
	}
	for _, export := range migration.exports {
		if err := tx.upgradeExportFields(export, !upgrade); err != nil {
			return err
		}
	}
	return tx.finishFile(fixtures)
}

func (tx *Tx) finishFile(fixtures []*seed.Seed) error {
	if err := tx.ensureResourceTags(); err != nil {
		return err
	}
	if err := tx.recordAssetFiles(fixtures); err != nil {
		return err
	}
	if err := tx.clearEvents(); err != nil {
		return err
	}
	return tx.restoreWebhooks(fixtures)
}

func (tx *Tx) bootstrapFile(fixtures []*seed.Seed) error {
	if _, err := tx.sql.ExecContext(tx.ctx, fmt.Sprintf(
		"PRAGMA application_id = %d; PRAGMA user_version = %d", applicationID, schemaVersion)); err != nil {
		return fmt.Errorf("mark SQLite file: %w", err)
	}
	if err := tx.bootstrap(fixtures); err != nil {
		return err
	}
	return tx.recordAssetFiles(fixtures)
}

// dropTables also removes tables of other schema versions, whose names and
// references this build does not know.
func (tx *Tx) dropTables() error {
	rows, err := tx.sql.QueryContext(tx.ctx, `
		SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`)
	if err != nil {
		return fmt.Errorf("list stored tables: %w", err)
	}
	defer rows.Close()
	// Tables can reference each other, so check the references on commit.
	statements := []string{"PRAGMA defer_foreign_keys = ON"}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return fmt.Errorf("list stored tables: %w", err)
		}
		statements = append(statements, `DROP TABLE "`+strings.ReplaceAll(name, `"`, `""`)+`"`)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("list stored tables: %w", err)
	}
	for _, statement := range statements {
		if _, err := tx.sql.ExecContext(tx.ctx, statement); err != nil {
			return fmt.Errorf("drop stored tables: %w", err)
		}
	}
	return nil
}

func (tx *Tx) checkSeeds(fixtures []*seed.Seed) ([]exportUpgrade, error) {
	want := make(map[Scope]*seed.Seed, len(fixtures))
	for _, fixture := range fixtures {
		want[Scope{Space: fixture.Space, Environment: fixture.Environment}] = fixture
	}
	rows, err := tx.sql.QueryContext(tx.ctx, "SELECT space, environment, seed_digest FROM catalogs")
	if err != nil {
		return nil, fmt.Errorf("read stored seed identity: %w", err)
	}
	defer rows.Close()
	var migrations []exportUpgrade
	matched := 0
	for rows.Next() {
		var scope Scope
		var digest string
		if err := rows.Scan(&scope.Space, &scope.Environment, &digest); err != nil {
			return nil, fmt.Errorf("read stored seed identity: %w", err)
		}
		migration, err := checkSeed(scope, digest, want[scope])
		if err != nil {
			return nil, err
		}
		if migration != nil {
			migrations = append(migrations, *migration)
		}
		matched++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read stored seed identity: %w", err)
	}
	if matched != len(want) {
		return nil, errors.New("the database does not contain every seed; pass --reset-database to replace its contents")
	}
	return migrations, nil
}

func checkSeed(scope Scope, digest string, fixture *seed.Seed) (*exportUpgrade, error) {
	if fixture != nil {
		current, err := seedDigest(fixture)
		if err != nil {
			return nil, err
		}
		if current == digest {
			return nil, nil
		}
		// Older imports discarded assignments. Accept their seed identity
		// without adding tags to resources that may have been edited since.
		beforeTags := fixture.BeforeExportTags()
		var beforeTagsDigest string
		if beforeTags != nil {
			beforeTagsDigest, err = seedDigest(beforeTags)
			if err != nil {
				return nil, err
			}
			if beforeTagsDigest == digest {
				return nil, nil
			}
		}
		for _, source := range []*seed.Seed{fixture, beforeTags} {
			if source == nil {
				continue
			}
			for _, beforeOmissions := range []bool{false, true} {
				legacy := source.BeforeExportFieldSettings(beforeOmissions)
				if legacy == nil {
					continue
				}
				previous, err := seedDigest(legacy)
				if err != nil {
					return nil, err
				}
				if previous == digest {
					upgraded := current
					if source == beforeTags {
						upgraded = beforeTagsDigest
					}
					return &exportUpgrade{scope: scope, fixture: fixture, legacy: legacy, digest: upgraded}, nil
				}
			}
		}
	}
	return nil, fmt.Errorf("the database was created from a different seed for space %q and environment %q; "+
		"use the original --seed or --import, or pass --reset-database to replace its contents", scope.Space, scope.Environment)
}

// seedDigest identifies a seed by its validated content. JSON formatting, file
// layout, and resource order do not affect it.
func seedDigest(fixture *seed.Seed) (string, error) {
	data, err := json.Marshal(fixture)
	if err != nil {
		return "", fmt.Errorf("encode seed identity: %w", err)
	}
	// Field values keep their source JSON. Decode them to normalize key order
	// and string escapes without losing number precision.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var content any
	if err := decoder.Decode(&content); err != nil {
		return "", fmt.Errorf("decode seed identity: %w", err)
	}
	if data, err = json.Marshal(content); err != nil {
		return "", fmt.Errorf("encode seed identity: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
