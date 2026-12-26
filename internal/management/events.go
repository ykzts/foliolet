package management

import (
	"encoding/json"

	"github.com/ykzts/foliolet/internal/store"
)

func enqueueEntryEvent(tx *store.Tx, key store.Key, action string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Enqueue(key, "ContentManagement.Entry."+action, data)
	return err
}

func entryTombstone(sys system) any {
	return struct {
		Sys system `json:"sys"`
	}{Sys: system{
		ID: sys.ID, Type: "DeletedEntry", Version: sys.Version,
		Space: sys.Space, Environment: sys.Environment, UpdatedAt: sys.UpdatedAt,
	}}
}
