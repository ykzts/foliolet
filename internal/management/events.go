package management

import (
	"encoding/json"

	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/webhook"
)

// enqueueEvent selects the matching webhooks in the transaction that commits the
// event. Later changes to a webhook do not affect the event.
func enqueueEvent(tx *store.Tx, key store.Key, action string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	webhooks, err := tx.Webhooks(key.Space)
	if err != nil {
		return err
	}
	topic := string(key.Kind) + "." + action
	_, err = tx.Enqueue(key, webhook.TopicPrefix+topic, data, webhook.Match(webhooks, key.Environment, topic)...)
	return err
}

func tombstone(sys system) any {
	return struct {
		Sys system `json:"sys"`
	}{Sys: system{
		ID: sys.ID, Type: "Deleted" + sys.Type, Version: sys.Version,
		Space: sys.Space, Environment: sys.Environment, UpdatedAt: sys.UpdatedAt,
	}}
}
