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

// FileOptions permits OpenFile to change what an existing database stores.
type FileOptions struct {
	// Reset replaces the contents of any database created by Foliolet with the
	// fixtures. It takes precedence over Upgrade.
	Reset bool
	// Upgrade converts an earlier schema or applies newly imported field
	// settings while keeping local edits.
	Upgrade bool
}

// OpenFile opens the database at path and holds it exclusively until Close.
// An empty database is bootstrapped from the fixtures. An existing one keeps
// its resources if it was created from the same fixtures and schema version,
// and is left unchanged otherwise unless the options permit a change. Every
// change is part of one transaction, so a failure or an interruption leaves the
// previous contents.
//
// Events and deliveries belong to one process. Reopening discards them so that
// unfinished webhook jobs never resume. It also restores the webhooks and the
// signing secret of the fixtures, which can differ between processes.
func OpenFile(ctx context.Context, path string, options FileOptions, fixtures ...*seed.Seed) (*Store, error) {
	return openPath(ctx, path, "rwc", func(tx *Tx) error {
		return tx.prepareFile(options, fixtures)
	})
}

// openPath creates a missing file only if the SQLite open mode is "rwc".
func openPath(ctx context.Context, path, mode string, prepare func(*Tx) error) (*Store, error) {
	dsn, err := fileDSN(path, mode)
	if err != nil {
		return nil, fmt.Errorf("open database %q: %w", path, err)
	}
	store, err := open(ctx, dsn, true, prepare)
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

// versionError describes the options for a file of another schema version.
func (header fileHeader) versionError() error {
	if upgradable(header.version) {
		return fmt.Errorf("the database uses schema version %d, but this build requires version %d; "+
			"back up the file and pass --upgrade-database to keep its contents, "+
			"or pass --reset-database to replace them", header.version, schemaVersion)
	}
	return fmt.Errorf("the database uses schema version %d, but this build requires version %d; "+
		"use a matching build or pass --reset-database to replace its contents", header.version, schemaVersion)
}

func (tx *Tx) prepareFile(options FileOptions, fixtures []*seed.Seed) error {
	header, err := tx.inspectFile()
	if err != nil {
		return err
	}
	upgrade := upgradable(header.version) && options.Upgrade
	switch {
	case header.empty():
		return tx.bootstrapFile(fixtures)
	case header.application != applicationID:
		return errNotFoliolet
	case options.Reset:
		if err := tx.dropTables(); err != nil {
			return err
		}
		return tx.bootstrapFile(fixtures)
	case header.version != schemaVersion && !upgrade:
		return header.versionError()
	}
	exportUpgrades, err := tx.checkSeeds(fixtures, options.Upgrade)
	if err != nil {
		return err
	}
	if upgrade {
		// checkSeeds confirmed that the fixtures cover every stored catalog.
		if err := tx.upgradeFile(header.version, fixtures); err != nil {
			return err
		}
	}
	for _, migration := range exportUpgrades {
		if err := tx.upgradeExportFields(migration, !upgrade); err != nil {
			return err
		}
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

func (tx *Tx) checkSeeds(fixtures []*seed.Seed, allowUpgrade bool) ([]exportUpgrade, error) {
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
		migration, err := checkSeed(scope, digest, want[scope], allowUpgrade)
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

func checkSeed(scope Scope, digest string, fixture *seed.Seed, allowUpgrade bool) (*exportUpgrade, error) {
	if fixture != nil {
		current, err := seedDigest(fixture)
		if err != nil {
			return nil, err
		}
		if current == digest {
			return nil, nil
		}
		for _, beforeOmissions := range []bool{false, true} {
			legacy := fixture.BeforeExportFieldSettings(beforeOmissions)
			if legacy == nil {
				continue
			}
			previous, err := seedDigest(legacy)
			if err != nil {
				return nil, err
			}
			if previous == digest {
				if !allowUpgrade {
					return nil, fmt.Errorf("the database was created before all export field settings were imported for space %q and environment %q; "+
						"back up the file and pass --upgrade-database to keep its contents", scope.Space, scope.Environment)
				}
				return &exportUpgrade{scope: scope, fixture: fixture, legacy: legacy, digest: current}, nil
			}
		}
	}
	return nil, fmt.Errorf("the database was created from a different seed for space %q and environment %q; "+
		"use the original seed or pass --reset-database to replace its contents", scope.Space, scope.Environment)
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
