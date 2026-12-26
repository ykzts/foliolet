// Package webhook dispatches committed events to configured HTTP receivers.
package webhook

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	defaultTimeout = 2 * time.Second
	maxTimeout     = 30 * time.Second
	maxDuplicates  = 10

	// Contentful retries HTTP 429 and 5xx responses up to two more times,
	// about 30 seconds apart. It does not retry requests that time out.
	contentfulRetries    = 2
	contentfulRetryDelay = 30 * time.Second
)

type subscription struct {
	name       string
	target     *url.URL
	topics     map[string]bool
	timeout    time.Duration
	retries    int
	retryDelay time.Duration
	duplicates int
}

type Config struct {
	subscriptions []subscription
}

func Load(path string, allowExternal bool) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("open webhook configuration: %w", err)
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
		return Config{}, errors.New("webhook configuration must contain a JSON array of subscriptions")
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("unexpected data after webhook subscriptions")
	}

	var config Config
	names := make(map[string]bool, len(input))
	for i, entry := range input {
		if strings.TrimSpace(entry.Name) == "" || names[entry.Name] {
			return Config{}, fmt.Errorf("webhook subscription %d must have a unique, nonempty name", i+1)
		}
		target, err := url.Parse(entry.URL)
		if err != nil || !validTarget(target) {
			return Config{}, fmt.Errorf("webhook subscription %d must use an absolute HTTP or HTTPS URL without user credentials or a fragment", i+1)
		}
		if !allowExternal && !loopback(target.Hostname()) {
			return Config{}, fmt.Errorf("webhook subscription %d requires a loopback address or --allow-external-webhooks", i+1)
		}
		topics := make(map[string]bool, len(entry.Topics))
		for _, topic := range entry.Topics {
			switch topic {
			case "ContentManagement.Entry.create", "ContentManagement.Entry.save",
				"ContentManagement.Entry.publish", "ContentManagement.Entry.unpublish",
				"ContentManagement.Entry.delete",
				"ContentManagement.Asset.create", "ContentManagement.Asset.save",
				"ContentManagement.Asset.publish", "ContentManagement.Asset.unpublish",
				"ContentManagement.Asset.delete":
				topics[topic] = true
			default:
				return Config{}, fmt.Errorf("webhook subscription %d has an unsupported topic", i+1)
			}
		}
		if len(topics) == 0 {
			return Config{}, fmt.Errorf("webhook subscription %d must select at least one topic", i+1)
		}
		subscription := subscription{
			name: entry.Name, target: target, topics: topics,
			timeout: defaultTimeout, duplicates: entry.Duplicates,
		}
		switch entry.RetryPolicy {
		case "", "none":
			if entry.RetryDelayMS != nil {
				return Config{}, fmt.Errorf("webhook subscription %d sets retryDelayMs without a retry policy", i+1)
			}
		case "contentful":
			subscription.retries, subscription.retryDelay = contentfulRetries, contentfulRetryDelay
		default:
			return Config{}, fmt.Errorf("webhook subscription %d has an unsupported retryPolicy", i+1)
		}
		if delay := entry.RetryDelayMS; delay != nil {
			if *delay < 0 || *delay > contentfulRetryDelay.Milliseconds() {
				return Config{}, fmt.Errorf("webhook subscription %d must set retryDelayMs between 0 and %d", i+1, contentfulRetryDelay.Milliseconds())
			}
			subscription.retryDelay = time.Duration(*delay) * time.Millisecond
		}
		if timeout := entry.TimeoutMS; timeout != nil {
			if *timeout < 1 || *timeout > maxTimeout.Milliseconds() {
				return Config{}, fmt.Errorf("webhook subscription %d must set timeoutMs between 1 and %d", i+1, maxTimeout.Milliseconds())
			}
			subscription.timeout = time.Duration(*timeout) * time.Millisecond
		}
		if entry.Duplicates < 0 || entry.Duplicates > maxDuplicates {
			return Config{}, fmt.Errorf("webhook subscription %d must set duplicates between 0 and %d", i+1, maxDuplicates)
		}
		config.subscriptions = append(config.subscriptions, subscription)
		names[entry.Name] = true
	}
	return config, nil
}

func validTarget(target *url.URL) bool {
	return (target.Scheme == "http" || target.Scheme == "https") &&
		target.Hostname() != "" && target.User == nil && target.Fragment == ""
}

func loopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return (err == nil && ip.Zone() == "" && ip.Unmap().IsLoopback()) || strings.EqualFold(host, "localhost")
}

// Subscribers lists the configured receivers for a topic without their URLs.
func (config Config) Subscribers(topic string) []string {
	var subscribers []string
	for _, subscription := range config.subscriptions {
		if subscription.topics[topic] {
			subscribers = append(subscribers, subscription.name)
		}
	}
	return subscribers
}
