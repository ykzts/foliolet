package webhook

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ykzts/foliolet/internal/store"
)

const deliveryTimeout = 2 * time.Second

// Dispatcher consumes committed events in order and can pause between attempts.
type Dispatcher struct {
	ctx    context.Context
	db     *store.Store
	config Config
	logger *log.Logger

	mu     sync.Mutex
	cancel context.CancelFunc
	done   <-chan struct{}
	after  int64
	next   int
}

func Start(ctx context.Context, db *store.Store, config Config, stderr io.Writer) *Dispatcher {
	dispatcher := &Dispatcher{ctx: ctx, db: db, config: config, logger: log.New(stderr, "foliolet: ", 0)}
	dispatcher.resume()
	return dispatcher
}

// WithPaused waits for the current attempt, then runs work before allowing
// further attempts. Work clears the outbox on success. Event sequences stay
// monotonic across resets, so the cursor remains valid.
func (d *Dispatcher) WithPaused(work func() error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pause()
	defer d.resume()

	if err := work(); err != nil {
		return err
	}
	d.next = 0
	return nil
}

func (d *Dispatcher) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pause()
}

func (d *Dispatcher) resume() {
	if len(d.config.subscriptions) == 0 || d.ctx.Err() != nil {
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
	client := newHTTPClient()
	defer client.CloseIdleConnections()

	for ctx.Err() == nil {
		event, err := d.db.NextEvent(ctx, d.after)
		if errors.Is(err, sql.ErrNoRows) {
			select {
			case <-ctx.Done():
				return
			case <-d.db.EventReady():
				continue
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				d.logger.Print("could not read the webhook event queue")
			}
			return
		}

		key := d.db.EventID(event.Sequence)
		for d.next < len(d.config.subscriptions) {
			if ctx.Err() != nil {
				return
			}
			subscription := d.config.subscriptions[d.next]
			if subscription.topics[event.Topic] {
				// Pausing stops dequeuing. The server context lets the active
				// receiver finish and still cancels it during process shutdown.
				result := deliver(d.ctx, client, subscription, event, key)
				recordDelivery(d.ctx, d.db, d.logger, result)
			}
			d.next++
		}
		d.after, d.next = event.Sequence, 0
	}
}

func newHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: deliveryTimeout}
	return &http.Client{
		Timeout: deliveryTimeout,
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
				local := net.Dialer{Timeout: deliveryTimeout / 2}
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

func deliver(ctx context.Context, client *http.Client, subscription subscription, event store.Event, key string) store.Delivery {
	result := store.Delivery{Sequence: event.Sequence, Subscription: subscription.name, Outcome: "failed"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, subscription.target.String(), bytes.NewReader(event.Payload))
	if err != nil {
		return result
	}
	req.Header.Set("Content-Type", "application/vnd.contentful.management.v1+json")
	req.Header.Set("X-Contentful-Topic", event.Topic)
	req.Header.Set("X-Contentful-Idempotency-Key", key)
	response, err := client.Do(req)
	if err != nil {
		return result
	}
	defer response.Body.Close()
	result.HTTPStatus = response.StatusCode
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		result.Outcome = "success"
	}
	return result
}

func recordDelivery(ctx context.Context, db *store.Store, logger *log.Logger, result store.Delivery) {
	if ctx.Err() != nil {
		return
	}
	if err := db.RecordDelivery(ctx, result); err != nil {
		logger.Printf("could not record webhook delivery for event %d", result.Sequence)
	}
	if result.Outcome == "failed" {
		if result.HTTPStatus == 0 {
			logger.Printf("webhook %q event %d failed: request error", result.Subscription, result.Sequence)
		} else {
			logger.Printf("webhook %q event %d failed: HTTP %d", result.Subscription, result.Sequence, result.HTTPStatus)
		}
	}
}
