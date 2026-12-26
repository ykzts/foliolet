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
	err := s.db.QueryRowContext(context.WithoutCancel(ctx), `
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
// Attempt counts from one for each event and subscription. Duplicate marks a
// deliberate replay after a success, including retries of that replay.
type Delivery struct {
	Sequence     int64
	Subscription string
	Attempt      int
	Duplicate    bool
	Outcome      string
	HTTPStatus   int
	// Scheduled reports that a further attempt follows this one.
	Scheduled bool
}

func (s *Store) RecordDelivery(ctx context.Context, delivery Delivery) error {
	_, err := s.db.ExecContext(context.WithoutCancel(ctx), `
		INSERT INTO deliveries (sequence, subscription, attempt, duplicate, outcome, http_status, scheduled)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, delivery.Sequence, delivery.Subscription, delivery.Attempt,
		delivery.Duplicate, delivery.Outcome, delivery.HTTPStatus, delivery.Scheduled)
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
// snapshot, ordered by attempt for each subscription. It omits the event payload and all request metadata.
func (s *Store) Deliveries(ctx context.Context, sequence int64) (string, []Delivery, error) {
	rows, err := s.db.QueryContext(context.WithoutCancel(ctx), `
		SELECT events.topic, deliveries.subscription, deliveries.attempt, deliveries.duplicate,
			deliveries.outcome, deliveries.http_status, deliveries.scheduled
		FROM events LEFT JOIN deliveries USING (sequence)
		WHERE events.sequence = ? ORDER BY deliveries.subscription, deliveries.attempt`, sequence)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()

	var topic string
	var deliveries []Delivery
	for rows.Next() {
		var subscription, outcome *string
		var attempt, status *int
		var duplicate, scheduled *bool
		if err := rows.Scan(&topic, &subscription, &attempt, &duplicate, &outcome, &status, &scheduled); err != nil {
			return "", nil, err
		}
		if subscription != nil {
			deliveries = append(deliveries, Delivery{
				Sequence: sequence, Subscription: *subscription, Attempt: *attempt, Duplicate: *duplicate,
				Outcome: *outcome, HTTPStatus: *status, Scheduled: *scheduled,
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
