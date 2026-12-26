package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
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
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
}

// startTest runs a dispatcher against an in-memory receiver. Inside a synctest
// bubble, the dispatcher's delays use the bubble's virtual clock.
func startTest(t *testing.T, target subscription, statuses ...int) (*Dispatcher, *receiver) {
	t.Helper()
	db, err := store.Open(t.Context(), &seed.Seed{Space: "fixtures", Environment: "main"})
	if err != nil {
		t.Fatal(err)
	}
	target.name = "test"
	target.target = &url.URL{Scheme: "http", Host: "127.0.0.1:9000"}
	target.topics = map[string]bool{testTopic: true}
	target.timeout = defaultTimeout
	received := &receiver{started: time.Now(), statuses: statuses}
	dispatcher := start(t.Context(), db, Config{subscriptions: []subscription{target}}, &http.Client{Transport: received}, io.Discard)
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
		var err error
		sequence, err = tx.Enqueue(key, testTopic, json.RawMessage(payload))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return sequence
}

func TestContentfulPolicyRetriesWithoutHoldingBackLaterEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		policy := subscription{retries: contentfulRetries, retryDelay: contentfulRetryDelay}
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

func TestDuplicatesHaveTheirOwnRetryAllowance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		policy := subscription{retries: 1, retryDelay: time.Second, duplicates: 2}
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
				Sequence: sequence, Subscription: "test", Attempt: i + 1, Duplicate: step.duplicate,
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
				policy := subscription{retries: contentfulRetries, retryDelay: contentfulRetryDelay}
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
		target := subscription{target: &url.URL{Scheme: "http", Host: "127.0.0.1:9000"}, timeout: defaultTimeout}
		got := deliver(t.Context(), client, target, store.Event{}, "key")
		if got.Outcome != tc.want || got.HTTPStatus != 0 || retryable(got) {
			t.Errorf("deliver with %v = %+v, want a final %s", tc.err, got, tc.want)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
