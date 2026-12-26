package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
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
	Sequence     int64  `json:"-"`
	Subscription string `json:"subscription"`
	Outcome      string `json:"outcome"`
	HTTPStatus   int    `json:"httpStatus,omitempty"`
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

// EventSequence is the last event written in this transaction, or zero if
// none was recorded. It is valid for clients only after a successful commit.
func (tx *Tx) EventSequence() int64 {
	return tx.eventSequence
}

func (s *Store) EventID(sequence int64) string {
	return s.eventPrefix + "-" + strconv.FormatInt(sequence, 10)
}

func (s *Store) ParseEventID(id string) (int64, bool) {
	value, found := strings.CutPrefix(id, s.eventPrefix+"-")
	if !found {
		return 0, false
	}
	sequence, err := strconv.ParseInt(value, 10, 64)
	return sequence, err == nil && sequence > 0 && id == s.EventID(sequence)
}

// Deliveries reads the topic and completed attempts for an event in one
// snapshot. It omits the event payload and all request metadata.
func (s *Store) Deliveries(ctx context.Context, sequence int64) (string, []Delivery, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT events.topic, deliveries.subscription, deliveries.outcome, deliveries.http_status
		FROM events LEFT JOIN deliveries USING (sequence)
		WHERE events.sequence = ? ORDER BY deliveries.subscription`, sequence)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()

	var topic string
	var deliveries []Delivery
	for rows.Next() {
		var subscription, outcome *string
		var status *int
		if err := rows.Scan(&topic, &subscription, &outcome, &status); err != nil {
			return "", nil, err
		}
		if subscription != nil {
			deliveries = append(deliveries, Delivery{
				Sequence: sequence, Subscription: *subscription, Outcome: *outcome, HTTPStatus: *status,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	if topic == "" {
		return "", nil, sql.ErrNoRows
	}
	return topic, deliveries, nil
}
