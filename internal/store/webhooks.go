package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/ykzts/foliolet/internal/seed"
)

// Webhooks lists the subscriptions of a space in creation order.
func (tx *Tx) Webhooks(space string) ([]seed.Webhook, error) {
	rows, err := tx.sql.QueryContext(tx.ctx, `
		SELECT definition FROM webhooks WHERE space = ? ORDER BY position`, space)
	if err != nil {
		return nil, fmt.Errorf("list webhooks in %q: %w", space, err)
	}
	defer rows.Close()

	var webhooks []seed.Webhook
	for rows.Next() {
		webhook, err := readWebhook(rows)
		if err != nil {
			return nil, fmt.Errorf("list webhooks in %q: %w", space, err)
		}
		webhooks = append(webhooks, webhook)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list webhooks in %q: %w", space, err)
	}
	return webhooks, nil
}

// Webhook reads one subscription. If it is missing, the error wraps sql.ErrNoRows.
func (tx *Tx) Webhook(space, id string) (seed.Webhook, error) {
	webhook, err := readWebhook(tx.sql.QueryRowContext(tx.ctx, `
		SELECT definition FROM webhooks WHERE space = ? AND id = ?`, space, id))
	if err != nil {
		return seed.Webhook{}, fmt.Errorf("read webhook %q in %q: %w", id, space, err)
	}
	return webhook, nil
}

// SaveWebhook creates or replaces a subscription. A replacement keeps its order.
func (tx *Tx) SaveWebhook(space string, webhook seed.Webhook) error {
	definition, err := json.Marshal(webhook)
	if err != nil {
		return fmt.Errorf("encode webhook %q: %w", webhook.ID, err)
	}
	if _, err := tx.sql.ExecContext(tx.ctx, `
		INSERT INTO webhooks (space, id, definition) VALUES (?, ?, ?)
		ON CONFLICT (space, id) DO UPDATE SET definition = excluded.definition`,
		space, webhook.ID, string(definition)); err != nil {
		return fmt.Errorf("save webhook %q in %q: %w", webhook.ID, space, err)
	}
	return nil
}

// restoreWebhooks replaces every definition and signing secret with those of
// the fixtures.
func (tx *Tx) restoreWebhooks(fixtures []*seed.Seed) error {
	if _, err := tx.sql.ExecContext(tx.ctx, "DELETE FROM webhooks; DELETE FROM signing_secrets"); err != nil {
		return fmt.Errorf("clear webhooks: %w", err)
	}
	for _, fixture := range fixtures {
		for _, webhook := range fixture.Webhooks {
			if err := tx.SaveWebhook(fixture.Space, webhook); err != nil {
				return err
			}
		}
		if fixture.SigningSecret != nil {
			if err := tx.SaveSigningSecret(fixture.Space, *fixture.SigningSecret); err != nil {
				return err
			}
		}
	}
	return nil
}

func (tx *Tx) DeleteWebhook(space, id string) error {
	result, err := tx.sql.ExecContext(tx.ctx, "DELETE FROM webhooks WHERE space = ? AND id = ?", space, id)
	if err != nil {
		return fmt.Errorf("delete webhook %q in %q: %w", id, space, err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count deleted webhooks: %w", err)
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func readWebhook(row interface{ Scan(...any) error }) (webhook seed.Webhook, err error) {
	var definition string
	if err := row.Scan(&definition); err != nil {
		return seed.Webhook{}, err
	}
	err = json.Unmarshal([]byte(definition), &webhook)
	return webhook, err
}

// SigningSecret reads the secret for the webhook requests of a space. If the
// requests are not signed, the error wraps sql.ErrNoRows.
func (s *Store) SigningSecret(ctx context.Context, space string) (secret seed.SigningSecret, err error) {
	err = s.Transact(ctx, func(tx *Tx) error {
		secret, err = tx.SigningSecret(space)
		return err
	})
	return secret, err
}

func (tx *Tx) SigningSecret(space string) (seed.SigningSecret, error) {
	var secret seed.SigningSecret
	var encoded string
	err := tx.sql.QueryRowContext(tx.ctx, "SELECT secret FROM signing_secrets WHERE space = ?", space).Scan(&encoded)
	if err == nil {
		err = json.Unmarshal([]byte(encoded), &secret)
	}
	if err != nil {
		return seed.SigningSecret{}, fmt.Errorf("read webhook signing secret of %q: %w", space, err)
	}
	return secret, nil
}

// SaveSigningSecret creates or replaces the secret of a space.
func (tx *Tx) SaveSigningSecret(space string, secret seed.SigningSecret) error {
	encoded, err := json.Marshal(secret)
	if err != nil {
		return fmt.Errorf("encode webhook signing secret of %q: %w", space, err)
	}
	if _, err := tx.sql.ExecContext(tx.ctx, `
		INSERT INTO signing_secrets (space, secret) VALUES (?, ?)
		ON CONFLICT (space) DO UPDATE SET secret = excluded.secret`, space, string(encoded)); err != nil {
		return fmt.Errorf("save webhook signing secret of %q: %w", space, err)
	}
	return nil
}

func (tx *Tx) DeleteSigningSecret(space string) error {
	if _, err := tx.sql.ExecContext(tx.ctx, "DELETE FROM signing_secrets WHERE space = ?", space); err != nil {
		return fmt.Errorf("delete webhook signing secret of %q: %w", space, err)
	}
	return nil
}
