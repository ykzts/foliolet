package store

import (
	"context"
	"encoding/json"
	"fmt"
)

type Event struct {
	Sequence int64
	Key      Key
	Topic    string
	Payload  json.RawMessage
}

// NextEvent returns the next committed event after the supplied sequence.
// If no event is available, the error wraps sql.ErrNoRows.
func (s *Store) NextEvent(ctx context.Context, after int64) (Event, error) {
	var event Event
	var payload string
	err := s.db.QueryRowContext(ctx, `
		SELECT sequence, space, environment, kind, resource_id, topic, payload
		FROM events WHERE sequence > ? ORDER BY sequence LIMIT 1`, after,
	).Scan(&event.Sequence, &event.Key.Space, &event.Key.Environment, &event.Key.Kind,
		&event.Key.ID, &event.Topic, &payload)
	if err != nil {
		return Event{}, fmt.Errorf("read event after %d: %w", after, err)
	}
	event.Payload = json.RawMessage(payload)
	return event, nil
}

// EventReady signals that a transaction committed at least one event.
// Signals can coalesce, so consumers must read until NextEvent is empty.
func (s *Store) EventReady() <-chan struct{} {
	return s.eventReady
}

// Delivery records the outcome of one dispatch attempt without request data.
type Delivery struct {
	Sequence     int64
	Subscription string
	Outcome      string
	HTTPStatus   int
}

func (s *Store) RecordDelivery(ctx context.Context, delivery Delivery) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO deliveries (sequence, subscription, outcome, http_status)
		VALUES (?, ?, ?, ?)`, delivery.Sequence, delivery.Subscription, delivery.Outcome, delivery.HTTPStatus)
	if err != nil {
		return fmt.Errorf("record delivery for event %d: %w", delivery.Sequence, err)
	}
	return nil
}
