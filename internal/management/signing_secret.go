package management

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/systime"
	"github.com/ykzts/foliolet/internal/webhook"
)

type signingSecretResponse struct {
	Sys           system `json:"sys"`
	RedactedValue string `json:"redactedValue"`
}

// describeSigningSecret reveals only the last four characters, as Contentful does.
func describeSigningSecret(space string, secret seed.SigningSecret) signingSecretResponse {
	return signingSecretResponse{
		Sys: system{
			Type: "WebhookSigningSecret", Version: secret.Version, Space: resourceLink("Space", space),
			CreatedAt: systime.Format(secret.CreatedAt), UpdatedAt: systime.Format(secret.UpdatedAt),
		},
		RedactedValue: secret.Value[len(secret.Value)-4:],
	}
}

func (api management) getSigningSecret(w http.ResponseWriter, r *http.Request) {
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		secret, err := tx.SigningSecret(scope.Space)
		if err != nil {
			return 0, nil, err
		}
		return http.StatusOK, describeSigningSecret(scope.Space, secret), nil
	})
}

func (api management) writeSigningSecret(w http.ResponseWriter, r *http.Request) {
	value, err := decodeSigningSecret(r.Body)
	if err != nil {
		writeError(w, err)
		return
	}
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		secret, err := tx.SigningSecret(scope.Space)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, nil, err
		}
		now := time.Now().UTC()
		if err != nil {
			secret.CreatedAt = now
		}
		secret.Value, secret.UpdatedAt = value, now
		secret.Version++
		if err := tx.SaveSigningSecret(scope.Space, secret); err != nil {
			return 0, nil, err
		}
		return http.StatusOK, describeSigningSecret(scope.Space, secret), nil
	})
}

func (api management) deleteSigningSecret(w http.ResponseWriter, r *http.Request) {
	api.run(w, r, func(tx *store.Tx, scope store.Scope, _ store.Catalog) (int, any, error) {
		if _, err := tx.SigningSecret(scope.Space); err != nil {
			return 0, nil, err
		}
		if err := tx.DeleteSigningSecret(scope.Space); err != nil {
			return 0, nil, err
		}
		return http.StatusNoContent, nil, nil
	})
}

// decodeSigningSecret does not repeat any part of the payload in its errors.
func decodeSigningSecret(body io.Reader) (string, error) {
	var input struct {
		Value string `json:"value"`
	}
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || !errors.Is(decoder.Decode(new(json.RawMessage)), io.EOF) {
		return "", invalid("The signing secret payload must be one JSON object with only a string value.")
	}
	if err := webhook.CheckSigningSecret(input.Value); err != nil {
		return "", invalid(fmt.Sprintf("The signing secret value %v.", err))
	}
	return input.Value, nil
}
