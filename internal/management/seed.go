package management

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

// CheckPublishedSeed applies Management publication rules to the published
// snapshots of a loaded fixture. The isolated store gives rules such as unique
// and linkContentType the same view of other entries as a Management request.
func CheckPublishedSeed(ctx context.Context, fixture *seed.Seed) (err error) {
	database, err := store.Open(ctx, fixture)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, database.Close()) }()
	scope := store.Scope{Space: fixture.Space, Environment: fixture.Environment}
	return database.Transact(ctx, func(tx *store.Tx) error {
		catalog, err := tx.Catalog(scope)
		if err != nil {
			return err
		}
		var failures []error
		for _, entry := range fixture.Entries {
			if entry.Published == nil {
				continue
			}
			entry.Draft = entry.Published.Fields
			problems, err := entryPublicationProblems(tx, scope, entry, catalog)
			if err != nil {
				return fmt.Errorf("entry %q published snapshot: %w", entry.ID, err)
			}
			for _, problem := range problems {
				// The path contains only field names, locale codes, and indexes.
				path, _ := json.Marshal(problem.Path)
				failures = append(failures, fmt.Errorf("entry %q published snapshot at %s: %s: %s", entry.ID, path, problem.Name, problem.Details))
			}
		}
		return errors.Join(failures...)
	})
}
