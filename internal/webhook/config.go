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
)

type subscription struct {
	name   string
	target *url.URL
	topics map[string]bool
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
		Name   string   `json:"name"`
		URL    string   `json:"url"`
		Topics []string `json:"topics"`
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
		config.subscriptions = append(config.subscriptions, subscription{name: entry.Name, target: target, topics: topics})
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
