package store

import (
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

// restoreWebhooks replaces every definition with those of the fixtures.
func (tx *Tx) restoreWebhooks(fixtures []*seed.Seed) error {
	if _, err := tx.sql.ExecContext(tx.ctx, "DELETE FROM webhooks"); err != nil {
		return fmt.Errorf("clear webhooks: %w", err)
	}
	for _, fixture := range fixtures {
		for _, webhook := range fixture.Webhooks {
			if err := tx.SaveWebhook(fixture.Space, webhook); err != nil {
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
