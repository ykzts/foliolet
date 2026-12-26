package webhook

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ykzts/foliolet/internal/store"
)

const deliveryTimeout = 2 * time.Second

// Start consumes committed events in order. The returned stop function waits
// for the worker to exit, so the database can then be closed.
func Start(ctx context.Context, db *store.Store, config Config, stderr io.Writer) func() {
	if len(config.subscriptions) == 0 {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		dispatch(ctx, db, config, log.New(stderr, "foliolet: ", 0))
	}()
	return func() {
		cancel()
		<-done
	}
}

func dispatch(ctx context.Context, db *store.Store, config Config, logger *log.Logger) {
	client := newHTTPClient()
	defer client.CloseIdleConnections()
	instance := rand.Text()

	var after int64
	for ctx.Err() == nil {
		event, err := db.NextEvent(ctx, after)
		if errors.Is(err, sql.ErrNoRows) {
			select {
			case <-ctx.Done():
				return
			case <-db.EventReady():
				continue
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				logger.Print("could not read the webhook event queue")
			}
			return
		}

		after = event.Sequence
		key := instance + "-" + strconv.FormatInt(event.Sequence, 10)
		for _, subscription := range config.subscriptions {
			if ctx.Err() != nil {
				return
			}
			if subscription.topics[event.Topic] {
				result := deliver(ctx, client, subscription, event, key)
				recordDelivery(ctx, db, logger, result)
			}
		}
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
