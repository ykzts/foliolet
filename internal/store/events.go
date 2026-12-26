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
