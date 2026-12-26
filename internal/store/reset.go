package store

import (
	"context"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
)

// Reset replaces resources, webhooks, and event history with the startup
// fixtures in a single transaction. Callers must quiesce mutations and the dispatcher first.
func (s *Store) Reset(ctx context.Context, fixtures ...*seed.Seed) error {
	return s.Transact(ctx, func(tx *Tx) error {
		if _, err := tx.sql.ExecContext(ctx, `
			DELETE FROM deliveries;
			DELETE FROM events;
			DELETE FROM resources;
			DELETE FROM webhooks;
			DELETE FROM catalogs;
		`); err != nil {
			return fmt.Errorf("clear runtime state: %w", err)
		}
		for _, fixture := range fixtures {
			if err := tx.importSeed(fixture); err != nil {
				return err
			}
		}
		return nil
	})
}
