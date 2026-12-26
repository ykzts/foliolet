// Package control serves Foliolet's loopback-only test controls.
package control

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/webhook"
)

type controls struct {
	db         *store.Store
	fixture    *seed.Seed
	webhooks   webhook.Config
	dispatcher *webhook.Dispatcher
	mutations  sync.RWMutex
}

func Handler(next http.Handler, db *store.Store, fixture *seed.Seed, webhooks webhook.Config, dispatcher *webhook.Dispatcher) http.Handler {
	api := &controls{db: db, fixture: fixture, webhooks: webhooks, dispatcher: dispatcher}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /__foliolet/deliveries/{event}", api.deliveries)
	mux.HandleFunc("POST /__foliolet/reset", api.reset)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/__foliolet/") {
			w.Header().Set("Cache-Control", "no-store")
			if !localRequest(r) {
				http.NotFound(w, r)
				return
			}
			mux.ServeHTTP(w, r)
			return
		}

		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !api.mutations.TryRLock() {
				http.Error(w, "Reset in progress.", http.StatusServiceUnavailable)
				return
			}
			defer api.mutations.RUnlock()
		}
		next.ServeHTTP(w, r)
	})
}

func localRequest(r *http.Request) bool {
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !loopbackIP(remote) {
		return false
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.TrimPrefix(strings.TrimSuffix(r.Host, "]"), "[")
	}
	return strings.EqualFold(host, "localhost") || loopbackIP(host)
}

func loopbackIP(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

func (api *controls) reset(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Foliolet-Control") != "reset" || r.Header.Get("Origin") != "" {
		http.Error(w, "Reset requires the X-Foliolet-Control header and a local client.", http.StatusForbidden)
		return
	}
	if !api.mutations.TryLock() {
		http.Error(w, "A mutation or reset is in progress.", http.StatusConflict)
		return
	}
	defer api.mutations.Unlock()

	err := api.dispatcher.WithPaused(func() error {
		return api.db.Reset(r.Context(), api.fixture)
	})
	if err != nil {
		http.Error(w, "Could not reset Foliolet.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
