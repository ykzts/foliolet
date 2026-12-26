// Package webhook dispatches committed events to configured HTTP receivers.
package webhook

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
)

const (
	DefaultTimeout = 2 * time.Second
	maxTimeout     = 30 * time.Second
	maxDuplicates  = 10

	// Contentful retries HTTP 429 and 5xx responses up to two more times,
	// about 30 seconds apart. It does not retry requests that time out.
	contentfulRetries    = 2
	contentfulRetryDelay = 30 * time.Second
)

// Load reads a static configuration file. The subscriptions apply to every
// environment and have IDs that depend only on their order.
func Load(path string, allowExternal bool) ([]seed.Webhook, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open webhook configuration: %w", err)
	}
	defer file.Close()

	var input []struct {
		Name         string   `json:"name"`
		URL          string   `json:"url"`
		Topics       []string `json:"topics"`
		TimeoutMS    *int64   `json:"timeoutMs"`
		RetryPolicy  string   `json:"retryPolicy"`
		RetryDelayMS *int64   `json:"retryDelayMs"`
		Duplicates   int      `json:"duplicates"`
	}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input == nil {
		return nil, errors.New("webhook configuration must contain a JSON array of subscriptions")
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after webhook subscriptions")
	}

	webhooks := make([]seed.Webhook, 0, len(input))
	names := make(map[string]bool, len(input))
	for i, entry := range input {
		if strings.TrimSpace(entry.Name) == "" || names[entry.Name] {
			return nil, fmt.Errorf("webhook subscription %d must have a unique, nonempty name", i+1)
		}
		if err := CheckURL(entry.URL, allowExternal); err != nil {
			return nil, fmt.Errorf("webhook subscription %d %w", i+1, err)
		}
		topics := make([]string, 0, len(entry.Topics))
		for _, topic := range entry.Topics {
			topic, found := strings.CutPrefix(topic, TopicPrefix)
			if !found || strings.Contains(topic, "*") || !ValidTopic(topic) {
				return nil, fmt.Errorf("webhook subscription %d has an unsupported topic", i+1)
			}
			topics = append(topics, topic)
		}
		if len(topics) == 0 {
			return nil, fmt.Errorf("webhook subscription %d must select at least one topic", i+1)
		}
		created := time.Unix(0, 0).UTC()
		subscription := seed.Webhook{
			ID: fmt.Sprintf("static-%d", i+1), Name: entry.Name, URL: entry.URL, Topics: topics,
			Filters: []json.RawMessage{}, Active: true, Version: 1, CreatedAt: created, UpdatedAt: created,
			Timeout: DefaultTimeout, Duplicates: entry.Duplicates,
		}
		switch entry.RetryPolicy {
		case "", "none":
			if entry.RetryDelayMS != nil {
				return nil, fmt.Errorf("webhook subscription %d sets retryDelayMs without a retry policy", i+1)
			}
		case "contentful":
			subscription.Retries, subscription.RetryDelay = contentfulRetries, contentfulRetryDelay
		default:
			return nil, fmt.Errorf("webhook subscription %d has an unsupported retryPolicy", i+1)
		}
		if delay := entry.RetryDelayMS; delay != nil {
			if *delay < 0 || *delay > contentfulRetryDelay.Milliseconds() {
				return nil, fmt.Errorf("webhook subscription %d must set retryDelayMs between 0 and %d", i+1, contentfulRetryDelay.Milliseconds())
			}
			subscription.RetryDelay = time.Duration(*delay) * time.Millisecond
		}
		if timeout := entry.TimeoutMS; timeout != nil {
			if *timeout < 1 || *timeout > maxTimeout.Milliseconds() {
				return nil, fmt.Errorf("webhook subscription %d must set timeoutMs between 1 and %d", i+1, maxTimeout.Milliseconds())
			}
			subscription.Timeout = time.Duration(*timeout) * time.Millisecond
		}
		if entry.Duplicates < 0 || entry.Duplicates > maxDuplicates {
			return nil, fmt.Errorf("webhook subscription %d must set duplicates between 0 and %d", i+1, maxDuplicates)
		}
		webhooks = append(webhooks, subscription)
		names[entry.Name] = true
	}
	return webhooks, nil
}
