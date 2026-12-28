package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

const testTopic = "ContentManagement.Entry.publish"

type request struct {
	at        time.Duration
	key, body string
}

// receiver answers requests in memory with scripted statuses, then 204.
type receiver struct {
	started  time.Time
	statuses []int
	requests []request
	headers  []http.Header
}

func (r *receiver) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	status := http.StatusNoContent
	if len(r.requests) < len(r.statuses) {
		status = r.statuses[len(r.requests)]
	}
	r.requests = append(r.requests, request{
		at: time.Since(r.started), key: req.Header.Get("X-Contentful-Idempotency-Key"), body: string(body),
	})
	r.headers = append(r.headers, req.Header)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
}

// startTest runs a dispatcher against an in-memory receiver. Inside a synctest
// bubble, the dispatcher's delays use the bubble's virtual clock.
func startTest(t *testing.T, target seed.Webhook, statuses ...int) (*Dispatcher, *receiver) {
	t.Helper()
	target.ID, target.Name, target.URL, target.Timeout = "test", "Test", "http://127.0.0.1:9000", DefaultTimeout
	db, err := store.Open(t.Context(), &seed.Seed{Space: "fixtures", Environment: "main", Webhooks: []seed.Webhook{target}})
	if err != nil {
		t.Fatal(err)
	}
	received := &receiver{started: time.Now(), statuses: statuses}
	dispatcher := start(t.Context(), db, &http.Client{Transport: received}, io.Discard)
	t.Cleanup(func() {
		dispatcher.Close()
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return dispatcher, received
}

func enqueue(t *testing.T, db *store.Store, payload string) int64 {
	t.Helper()
	var sequence int64
	if err := db.Transact(t.Context(), func(tx *store.Tx) error {
		key := store.Key{Scope: store.Scope{Space: "fixtures", Environment: "main"}, Kind: store.Entry, ID: "entry"}
		targets, err := tx.Webhooks(key.Space)
		if err != nil {
			return err
		}
		sequence, err = tx.Enqueue(key, testTopic, json.RawMessage(payload), targets...)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return sequence
}

func TestContentfulPolicyRetriesWithoutHoldingBackLaterEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		policy := seed.Webhook{Retries: contentfulRetries, RetryDelay: contentfulRetryDelay}
		dispatcher, received := startTest(t, policy, 500, 204, 429, 200)
		first := dispatcher.db.EventID(enqueue(t, dispatcher.db, `{"event":1}`))
		synctest.Wait()
		time.Sleep(time.Second)
		second := dispatcher.db.EventID(enqueue(t, dispatcher.db, `{"event":2}`))
		time.Sleep(time.Hour)
		synctest.Wait()

		want := []request{
			{0, first, `{"event":1}`},
			{time.Second, second, `{"event":2}`},
			{30 * time.Second, first, `{"event":1}`},
			{60 * time.Second, first, `{"event":1}`},
		}
		if !slices.Equal(received.requests, want) {
			t.Errorf("requests = %+v, want %+v", received.requests, want)
		}
	})
}

func TestDelayedRetriesAreSignedWhenTheyAreSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		policy := seed.Webhook{Retries: contentfulRetries, RetryDelay: contentfulRetryDelay}
		dispatcher, received := startTest(t, policy, 500, 429, 200)
		if err := dispatcher.db.Transact(t.Context(), func(tx *store.Tx) error {
			return tx.SaveSigningSecret("fixtures", seed.SigningSecret{Value: strings.Repeat("0", signingSecretLength)})
		}); err != nil {
			t.Fatal(err)
		}
		enqueue(t, dispatcher.db, `{}`)
		time.Sleep(time.Hour)
		synctest.Wait()

		signatures := make(map[string]bool)
		for i, header := range received.headers {
			sent := received.started.Add(received.requests[i].at).UnixMilli()
			if got := header.Get(timestampHeader); got != strconv.FormatInt(sent, 10) {
				t.Errorf("attempt %d has the timestamp %s, want %d", i+1, got, sent)
			}
			signatures[header.Get(signatureHeader)] = true
		}
		if len(signatures) != 3 || signatures[""] {
			t.Errorf("signatures = %v, want one for each of 3 attempts", signatures)
		}
	})
}

func TestDuplicatesHaveTheirOwnRetryAllowance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		policy := seed.Webhook{Retries: 1, RetryDelay: time.Second, Duplicates: 2}
		dispatcher, _ := startTest(t, policy, 500, 200, 500, 200, 400)
		sequence := enqueue(t, dispatcher.db, `{}`)
		time.Sleep(time.Hour)
		synctest.Wait()

		_, got, err := dispatcher.db.Deliveries(t.Context(), sequence)
		if err != nil {
			t.Fatal(err)
		}
		var want []store.Delivery
		for i, step := range []struct {
			outcome   string
			status    int
			duplicate bool
			scheduled bool
		}{
			{"failed", 500, false, true},
			{"success", 200, false, true},
			{"failed", 500, true, true},
			{"success", 200, true, true},
			{"failed", 400, true, false},
		} {
			want = append(want, store.Delivery{
				Sequence: sequence, WebhookID: "test", Attempt: i + 1, Duplicate: step.duplicate,
				Outcome: step.outcome, HTTPStatus: step.status, Scheduled: step.scheduled,
			})
		}
		if !slices.Equal(got, want) {
			t.Errorf("deliveries = %+v, want %+v", got, want)
		}
	})
}

func TestPausedWorkDiscardsScheduledRetriesOnlyOnSuccess(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"success", nil, 1},
		{"failure", errors.New("reset failed"), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				policy := seed.Webhook{Retries: contentfulRetries, RetryDelay: contentfulRetryDelay}
				dispatcher, received := startTest(t, policy, 503)
				enqueue(t, dispatcher.db, `{}`)
				synctest.Wait()
				if len(received.requests) != 1 {
					t.Fatalf("expected one attempt before pausing, got %d", len(received.requests))
				}

				before := time.Now()
				if err := dispatcher.WithPaused(func() error { return tc.err }); !errors.Is(err, tc.err) {
					t.Fatalf("WithPaused() = %v, want %v", err, tc.err)
				}
				if elapsed := time.Since(before); elapsed != 0 {
					t.Errorf("pausing waited %v for a scheduled retry", elapsed)
				}
				time.Sleep(time.Hour)
				synctest.Wait()
				if len(received.requests) != tc.want {
					t.Errorf("receiver got %d attempts, want %d", len(received.requests), tc.want)
				}
			})
		})
	}
}

func TestDeliverDistinguishesTimeoutsFromOtherErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "timeout"},
		{errors.New("connection refused"), "failed"},
	} {
		client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, tc.err })}
		target := seed.Webhook{URL: "http://127.0.0.1:9000", Timeout: DefaultTimeout}
		got := deliver(t.Context(), client, "", target, store.Event{}, "key")
		if got.Outcome != tc.want || got.HTTPStatus != 0 || retryable(got) {
			t.Errorf("deliver with %v = %+v, want a final %s", tc.err, got, tc.want)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
