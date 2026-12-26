package management

import (
	"encoding/json"

	"github.com/ykzts/foliolet/internal/store"
)

func enqueueEvent(tx *store.Tx, key store.Key, action string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Enqueue(key, "ContentManagement."+string(key.Kind)+"."+action, data)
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
