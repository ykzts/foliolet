package store

import (
	"context"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
)

// Reset replaces content types, resources, their published changes, webhooks, their signing
// secret, and event history with the startup fixtures in a single transaction.
// Callers must quiesce mutations and the dispatcher first.
func (s *Store) Reset(ctx context.Context, fixtures ...*seed.Seed) error {
	return s.Transact(ctx, func(tx *Tx) error {
		if err := tx.clearEvents(); err != nil {
			return err
		}
		if _, err := tx.sql.ExecContext(tx.ctx, `
			DELETE FROM resources;
			DELETE FROM changes;
			DELETE FROM content_types;
			DELETE FROM catalogs;
		`); err != nil {
			return fmt.Errorf("clear runtime state: %w", err)
		}
		for _, fixture := range fixtures {
			if err := tx.importSeed(fixture); err != nil {
				return err
			}
		}
		return tx.restoreWebhooks(fixtures)
	})
}

func (tx *Tx) clearEvents() error {
	if _, err := tx.sql.ExecContext(tx.ctx, "DELETE FROM deliveries; DELETE FROM events"); err != nil {
		return fmt.Errorf("clear event history: %w", err)
	}
	return nil
}
