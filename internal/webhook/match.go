package webhook

import (
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/ykzts/foliolet/internal/seed"
)

// TopicPrefix starts the topic of every delivered event. Definitions in the
// Management API omit it.
const TopicPrefix = "ContentManagement."

const (
	environmentDoc    = "sys.environment.sys.id"
	masterEnvironment = "master"
)

// Match returns the active webhooks that subscribe to a topic such as
// "Entry.publish" in an environment.
func Match(webhooks []seed.Webhook, environment, topic string) []seed.Webhook {
	var matching []seed.Webhook
	for _, webhook := range webhooks {
		if webhook.Active && matchesTopic(webhook.Topics, topic) && matchesEnvironment(webhook.Filters, environment) {
			matching = append(matching, webhook)
		}
	}
	return matching
}

func matchesTopic(patterns []string, topic string) bool {
	kind, action, _ := strings.Cut(topic, ".")
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		wantKind, wantAction, _ := strings.Cut(pattern, ".")
		return (wantKind == "*" || wantKind == kind) && (wantAction == "*" || wantAction == action)
	})
}

func matchesEnvironment(filters []json.RawMessage, environment string) bool {
	if filters == nil {
		return environment == masterEnvironment
	}
	for _, expression := range filters {
		filter, err := parseFilter(expression)
		if err != nil || slices.Contains(filter.environments, environment) == filter.negated {
			return false
		}
	}
	return true
}

// ValidTopic reports whether a topic names events that Foliolet can emit.
func ValidTopic(topic string) bool {
	kind, action, _ := strings.Cut(topic, ".")
	return slices.Contains([]string{"*", "Entry", "Asset"}, kind) &&
		slices.Contains([]string{"*", "create", "save", "publish", "unpublish", "delete"}, action)
}

// CheckURL applies the outbound destination restrictions. Its errors omit the
// URL, which can contain a secret.
func CheckURL(address string, allowExternal bool) error {
	target, err := url.Parse(address)
	if err != nil || !validTarget(target) {
		return errors.New("must use an absolute HTTP or HTTPS URL without user credentials or a fragment")
	}
	if !allowExternal && !loopback(target.Hostname()) {
		return errors.New("requires a loopback address or --allow-external-webhooks")
	}
	return nil
}

func validTarget(target *url.URL) bool {
	return (target.Scheme == "http" || target.Scheme == "https") &&
		target.Hostname() != "" && target.User == nil && target.Fragment == ""
}

func loopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return (err == nil && ip.Zone() == "" && ip.Unmap().IsLoopback()) || strings.EqualFold(host, "localhost")
}

// CheckFilter rejects every expression other than an equals or in constraint
// on the environment ID, optionally inside a not.
func CheckFilter(expression json.RawMessage) error {
	_, err := parseFilter(expression)
	return err
}

type environmentFilter struct {
	environments []string
	negated      bool
}

var errFilter = errors.New(`must be an "equals" or "in" constraint on "` + environmentDoc + `", or a "not" of one`)

func parseFilter(expression json.RawMessage) (environmentFilter, error) {
	name, operand, err := constraint(expression)
	if err != nil {
		return environmentFilter{}, err
	}
	var filter environmentFilter
	if name == "not" {
		filter.negated = true
		if name, operand, err = constraint(operand); err != nil {
			return environmentFilter{}, err
		}
	}
	var operands []json.RawMessage
	if json.Unmarshal(operand, &operands) != nil || len(operands) != 2 {
		return environmentFilter{}, errFilter
	}
	var doc map[string]string
	if json.Unmarshal(operands[0], &doc) != nil || len(doc) != 1 || doc["doc"] != environmentDoc {
		return environmentFilter{}, errFilter
	}
	switch name {
	case "equals":
		var environment string
		err = json.Unmarshal(operands[1], &environment)
		filter.environments = []string{environment}
	case "in":
		err = json.Unmarshal(operands[1], &filter.environments)
	default:
		return environmentFilter{}, errFilter
	}
	if err != nil || len(filter.environments) == 0 || slices.Contains(filter.environments, "") {
		return environmentFilter{}, errFilter
	}
	return filter, nil
}

// constraint reads an object with exactly one operator.
func constraint(expression json.RawMessage) (string, json.RawMessage, error) {
	var operators map[string]json.RawMessage
	if json.Unmarshal(expression, &operators) != nil || len(operators) != 1 {
		return "", nil, errFilter
	}
	for name, operand := range operators {
		return name, operand, nil
	}
	return "", nil, errFilter
}
