package webhook

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
)

// Dispatcher consumes committed events in order and can pause between
// attempts. Retries wait in memory without holding back later events.
type Dispatcher struct {
	ctx    context.Context
	db     *store.Store
	client *http.Client
	logger *log.Logger

	mu     sync.Mutex
	cancel context.CancelFunc
	done   <-chan struct{}
	after  int64
	jobs   []job
}

// job is the next attempt to deliver one event to one webhook.
type job struct {
	due            time.Time
	event          store.Event
	target         seed.Webhook
	attempt        int
	duplicate      bool
	retriesLeft    int
	duplicatesLeft int
}

func Start(ctx context.Context, db *store.Store, stderr io.Writer) *Dispatcher {
	return start(ctx, db, newHTTPClient(), stderr)
}

func start(ctx context.Context, db *store.Store, client *http.Client, stderr io.Writer) *Dispatcher {
	dispatcher := &Dispatcher{ctx: ctx, db: db, client: client, logger: log.New(stderr, "foliolet: ", 0)}
	dispatcher.resume()
	return dispatcher
}

// WithPaused waits for the current attempt, then runs work before allowing
// further attempts. Work clears the outbox on success, and scheduled attempts
// are discarded with it. If work fails, they stay scheduled. Event sequences
// stay monotonic across resets, so the cursor remains valid.
func (d *Dispatcher) WithPaused(work func() error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pause()
	defer d.resume()

	if err := work(); err != nil {
		return err
	}
	d.jobs = nil
	return nil
}

func (d *Dispatcher) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pause()
}

func (d *Dispatcher) resume() {
	if d.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(d.ctx)
	done := make(chan struct{})
	d.cancel, d.done = cancel, done
	go func() {
		defer close(done)
		d.dispatch(ctx)
	}()
}

func (d *Dispatcher) pause() {
	if d.cancel != nil {
		d.cancel()
		<-d.done
		d.cancel, d.done = nil, nil
	}
}

func (d *Dispatcher) dispatch(ctx context.Context) {
	defer d.client.CloseIdleConnections()

	for ctx.Err() == nil {
		next := d.earliestJob()
		if next >= 0 && !d.jobs[next].due.After(time.Now()) {
			current := d.jobs[next]
			d.jobs = slices.Delete(d.jobs, next, next+1)
			d.attempt(current)
			continue
		}

		event, err := d.db.NextEvent(ctx, d.after)
		if errors.Is(err, sql.ErrNoRows) {
			var due <-chan time.Time
			if next >= 0 {
				due = time.After(time.Until(d.jobs[next].due))
			}
			select {
			case <-ctx.Done():
				return
			case <-d.db.EventReady():
			case <-due:
			}
			continue
		}
		if err != nil {
			if ctx.Err() == nil {
				d.logger.Print("could not read the webhook event queue")
			}
			return
		}

		now := time.Now()
		for _, target := range event.Targets {
			d.jobs = append(d.jobs, job{
				due: now, event: event, target: target, attempt: 1,
				retriesLeft: target.Retries, duplicatesLeft: target.Duplicates,
			})
		}
		d.after = event.Sequence
	}
}

// earliestJob returns the index of the first job with the earliest due time,
// or -1 if no job is scheduled.
func (d *Dispatcher) earliestJob() int {
	earliest := -1
	for i, job := range d.jobs {
		if earliest < 0 || job.due.Before(d.jobs[earliest].due) {
			earliest = i
		}
	}
	return earliest
}

// attempt delivers a job once and schedules the attempt that follows it.
func (d *Dispatcher) attempt(current job) {
	result := store.Delivery{Sequence: current.event.Sequence, WebhookID: current.target.ID, Outcome: "failed"}
	// Each attempt uses the current secret. If it cannot be read, an unsigned
	// request would hide the failure.
	secret, err := d.db.SigningSecret(d.ctx, current.event.Key.Space)
	if err == nil || errors.Is(err, sql.ErrNoRows) {
		// Pausing stops further attempts. The server context lets the active
		// receiver finish and still cancels it during process shutdown.
		result = deliver(d.ctx, d.client, secret.Value, current.target, current.event, d.db.EventID(current.event.Sequence))
	} else if d.ctx.Err() == nil {
		d.logger.Print("could not read the webhook signing secret")
	}
	result.Attempt, result.Duplicate = current.attempt, current.duplicate

	following := current
	following.attempt++
	switch {
	case result.Outcome == "success" && current.duplicatesLeft > 0:
		// Every duplicate starts with the full retry allowance.
		following.due = time.Now()
		following.duplicate = true
		following.duplicatesLeft--
		following.retriesLeft = current.target.Retries
		result.Scheduled = true
	case retryable(result) && current.retriesLeft > 0:
		following.due = time.Now().Add(current.target.RetryDelay)
		following.retriesLeft--
		result.Scheduled = true
	}
	recordDelivery(d.ctx, d.db, d.logger, current.target.Name, result)
	if result.Scheduled {
		d.jobs = append(d.jobs, following)
	}
}

func retryable(result store.Delivery) bool {
	return result.HTTPStatus == http.StatusTooManyRequests || (result.HTTPStatus >= 500 && result.HTTPStatus < 600)
}

func newHTTPClient() *http.Client {
	// Each request sets its own shorter deadline.
	dialer := &net.Dialer{Timeout: maxTimeout}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				if !strings.EqualFold(host, "localhost") {
					return dialer.DialContext(ctx, network, address)
				}
				// Resolve localhost only to loopback on either address family.
				local := net.Dialer{Timeout: DefaultTimeout / 2}
				conn, err := local.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
				if err == nil {
					return conn, nil
				}
				return local.DialContext(ctx, network, net.JoinHostPort("::1", port))
			},
			IdleConnTimeout: 10 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			first := via[0].URL
			// Only follow redirects that preserve the configured HTTP origin
			// and POST method. The client never forwards payloads to a new host.
			if !validTarget(req.URL) || req.URL.Scheme != first.Scheme ||
				!strings.EqualFold(req.URL.Host, first.Host) || req.Method != http.MethodPost || len(via) >= 4 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// deliver sends one request. Without a secret, the request is not signed.
func deliver(ctx context.Context, client *http.Client, secret string, target seed.Webhook, event store.Event, key string) store.Delivery {
	result := store.Delivery{Sequence: event.Sequence, WebhookID: target.ID, Outcome: "failed"}
	ctx, cancel := context.WithTimeout(ctx, target.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.URL, bytes.NewReader(event.Payload))
	if err != nil {
		return result
	}
	req.Header.Set("Content-Type", "application/vnd.contentful.management.v1+json")
	req.Header.Set("X-Contentful-Topic", event.Topic)
	req.Header.Set("X-Contentful-Idempotency-Key", key)
	if secret != "" {
		signing := *client
		signing.Transport = signingTransport{next: client.Transport, secret: secret, body: event.Payload}
		client = &signing
	}
	response, err := client.Do(req)
	if err != nil {
		var failure net.Error
		if errors.As(err, &failure) && failure.Timeout() {
			result.Outcome = "timeout"
		}
		return result
	}
	defer response.Body.Close()
	result.HTTPStatus = response.StatusCode
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		result.Outcome = "success"
	}
	return result
}

func recordDelivery(ctx context.Context, db *store.Store, logger *log.Logger, name string, result store.Delivery) {
	if ctx.Err() != nil {
		return
	}
	if err := db.RecordDelivery(ctx, result); err != nil {
		logger.Printf("could not record webhook delivery for event %d", result.Sequence)
	}
	if result.Outcome == "success" {
		return
	}
	reason := "request error"
	if result.Outcome == "timeout" {
		reason = "request timeout"
	} else if result.HTTPStatus != 0 {
		reason = fmt.Sprintf("HTTP %d", result.HTTPStatus)
	}
	if result.Scheduled {
		reason += ", retry scheduled"
	}
	logger.Printf("webhook %q event %d failed: %s", name, result.Sequence, reason)
}
