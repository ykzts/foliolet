package management

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/webhook"
)

type webhookResponse struct {
	Sys     system            `json:"sys"`
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Topics  []string          `json:"topics"`
	Filters []json.RawMessage `json:"filters"`
	Headers []json.RawMessage `json:"headers"`
	Active  bool              `json:"active"`
}

func describeWebhook(space string, definition seed.Webhook) webhookResponse {
	return webhookResponse{
		Sys: system{
			Type: "WebhookDefinition", ID: definition.ID, Version: definition.Version, Space: resourceLink("Space", space),
			CreatedAt: definition.CreatedAt.Format(time.RFC3339Nano), UpdatedAt: definition.UpdatedAt.Format(time.RFC3339Nano),
		},
		Name: definition.Name, URL: definition.URL, Topics: definition.Topics, Filters: definition.Filters,
		Headers: []json.RawMessage{}, Active: definition.Active,
	}
}

func (api management) listWebhooks(w http.ResponseWriter, r *http.Request) {
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		definitions, err := tx.Webhooks(scope.Space)
		if err != nil {
			return 0, nil, err
		}
		const limit = 100
		items := make([]webhookResponse, 0, min(limit, len(definitions)))
		for _, definition := range definitions[:min(limit, len(definitions))] {
			items = append(items, describeWebhook(scope.Space, definition))
		}
		return http.StatusOK, collection[webhookResponse]{
			Sys: system{Type: "Array"}, Total: len(definitions), Limit: limit, Items: items,
		}, nil
	})
}

func (api management) getWebhook(w http.ResponseWriter, r *http.Request) {
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		definition, err := tx.Webhook(scope.Space, r.PathValue("id"))
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, describeWebhook(scope.Space, definition), nil
	})
}

func (api management) writeWebhook(w http.ResponseWriter, r *http.Request) {
	input, err := api.decodeWebhook(r.Body)
	if err != nil {
		writeError(w, err)
		return
	}
	version, err := requestVersion(r.Header)
	if err != nil {
		writeError(w, err)
		return
	}
	id := r.PathValue("id")
	if r.Method == http.MethodPost {
		if version != 0 {
			writeError(w, invalid(versionHeader+" is not used when creating a webhook."))
			return
		}
		id = rand.Text()
	}
	if !seed.ValidID(id) {
		writeError(w, invalid("Invalid webhook ID."))
		return
	}

	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		definition, err := tx.Webhook(scope.Space, id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, nil, err
		}
		found := err == nil
		now := time.Now().UTC()
		status := http.StatusOK
		switch {
		case version != 0:
			if !found {
				return 0, nil, sql.ErrNoRows
			}
			if err := checkVersion("webhook", definition.Version, version); err != nil {
				return 0, nil, err
			}
			definition.Version++
			if now.After(definition.UpdatedAt) {
				definition.UpdatedAt = now
			}
		case found:
			return 0, nil, conflict("A webhook with that ID already exists.")
		default:
			definition = seed.Webhook{
				ID: id, Active: true, Version: 1, CreatedAt: now, UpdatedAt: now, Timeout: webhook.DefaultTimeout,
			}
			status = http.StatusCreated
		}
		definition.Name, definition.URL = input.Name, input.URL
		definition.Topics, definition.Filters = input.Topics, input.Filters
		// An update without the property must not reactivate a webhook.
		if input.Active != nil {
			definition.Active = *input.Active
		}
		if err := tx.SaveWebhook(scope.Space, definition); err != nil {
			return 0, nil, err
		}
		return status, describeWebhook(scope.Space, definition), nil
	})
}

func (api management) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	version, err := requestVersion(r.Header)
	if err != nil {
		writeError(w, err)
		return
	}
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		id := r.PathValue("id")
		definition, err := tx.Webhook(scope.Space, id)
		if err != nil {
			return 0, nil, err
		}
		if version != 0 {
			if err := checkVersion("webhook", definition.Version, version); err != nil {
				return 0, nil, err
			}
		}
		if err := tx.DeleteWebhook(scope.Space, id); err != nil {
			return 0, nil, err
		}
		return http.StatusNoContent, nil, nil
	})
}

type webhookInput struct {
	Name              string                     `json:"name"`
	URL               string                     `json:"url"`
	Topics            []string                   `json:"topics"`
	Filters           []json.RawMessage          `json:"filters"`
	Active            *bool                      `json:"active"`
	Headers           []json.RawMessage          `json:"headers"`
	Transformation    map[string]json.RawMessage `json:"transformation"`
	HTTPBasicUsername string                     `json:"httpBasicUsername"`
	HTTPBasicPassword string                     `json:"httpBasicPassword"`
	Sys               json.RawMessage            `json:"sys"`
}

// decodeWebhook accepts the supported subset. It rejects settings that would
// change a request or narrow delivery, because ignoring them would send
// events that the definition does not describe.
func (api management) decodeWebhook(body io.Reader) (webhookInput, error) {
	var input webhookInput
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return webhookInput{}, invalid(fmt.Sprintf("Invalid webhook payload: %v", err))
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return webhookInput{}, invalid("The webhook payload must contain one JSON object.")
	}
	switch {
	case len(input.Headers) != 0:
		return webhookInput{}, invalid("Custom webhook headers are not supported.")
	case len(input.Transformation) != 0:
		return webhookInput{}, invalid("Webhook transformations are not supported.")
	case input.HTTPBasicUsername != "" || input.HTTPBasicPassword != "":
		return webhookInput{}, invalid("Webhook credentials are not supported.")
	case strings.TrimSpace(input.Name) == "":
		return webhookInput{}, invalid("The webhook must have a nonempty name.")
	case strings.ContainsAny(input.URL, "{}"):
		return webhookInput{}, invalid("Webhook URL templates are not supported.")
	case len(input.Topics) == 0:
		return webhookInput{}, invalid("The webhook must select at least one topic.")
	}
	if err := webhook.CheckURL(input.URL, api.allowExternalWebhooks); err != nil {
		return webhookInput{}, invalid(fmt.Sprintf("The webhook %v.", err))
	}
	for _, topic := range input.Topics {
		if !webhook.ValidTopic(topic) {
			return webhookInput{}, invalid(fmt.Sprintf("Unsupported webhook topic %q.", topic))
		}
	}
	for i, filter := range input.Filters {
		if err := webhook.CheckFilter(filter); err != nil {
			return webhookInput{}, invalid(fmt.Sprintf("Unsupported webhook filter %d. It %v.", i+1, err))
		}
	}
	return input, nil
}

func rejectWebhookSettings(w http.ResponseWriter, _ *http.Request) {
	writeError(w, invalid("Webhook signing secrets and retry policies are not supported."))
}

func rejectWebhookCalls(w http.ResponseWriter, _ *http.Request) {
	writeError(w, invalid("Webhook call logs are not supported. Use the local delivery controls."))
}
