package control

import (
	"context"
	"net/http"
	"time"
)

const (
	livezPath = "/__foliolet/livez"

	// ReadyzPath is the endpoint that reports whether the instance is ready.
	ReadyzPath = "/__foliolet/readyz"

	// readyTimeout limits how long a readiness check waits for the database.
	readyTimeout = time.Second
)

func (api *controls) livez(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// readyz fails during a reset without waiting for it, because mutations are
// rejected until it ends. The check does not take the mutation lock, which
// would make a concurrent reset fail.
func (api *controls) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
	defer cancel()
	if api.resetting.Load() || api.db.Ping(ctx, api.scope) != nil {
		http.Error(w, "Not ready.", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
