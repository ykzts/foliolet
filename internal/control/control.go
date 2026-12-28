// Package control serves Foliolet's health checks to every client and its test
// controls, by default only to loopback clients.
package control

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ykzts/foliolet/internal/management"
	"github.com/ykzts/foliolet/internal/seed"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/webhook"
)

type controls struct {
	db            *store.Store
	scope         store.Scope
	fixture       *seed.Seed
	dispatcher    *webhook.Dispatcher
	allowExternal bool
	allowedHosts  []string
	mutations     sync.RWMutex
	resetting     atomic.Bool
}

// Handler adds the controls to next. A reset restores the fixture and is
// rejected if there is none.
func Handler(next http.Handler, db *store.Store, scope store.Scope, fixture *seed.Seed, dispatcher *webhook.Dispatcher, allowExternal bool, allowedHosts ...string) http.Handler {
	api := &controls{
		db: db, scope: scope, fixture: fixture, dispatcher: dispatcher,
		allowExternal: allowExternal, allowedHosts: allowedHosts,
	}
	return api.handler(next)
}

func (api *controls) handler(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+livezPath, api.livez)
	mux.HandleFunc("GET "+ReadyzPath, api.readyz)
	mux.HandleFunc("GET /__foliolet/deliveries/{event}", api.deliveries)
	mux.HandleFunc("POST /__foliolet/reset", api.reset)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/__foliolet/") {
			w.Header().Set("Cache-Control", "no-store")
			if r.URL.Path != livezPath && r.URL.Path != ReadyzPath && !api.accepts(r) {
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

// accepts limits the controls to loopback clients unless other clients are
// allowed explicitly. The Host check still applies to them, because a page that
// rebinds its own domain to this server could otherwise read delivery outcomes.
func (api *controls) accepts(r *http.Request) bool {
	if api.allowExternal {
		return management.AcceptsHost(r.Host, api.allowedHosts)
	}
	return localRequest(r)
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
		http.Error(w, "Reset requires the X-Foliolet-Control header and no Origin header.", http.StatusForbidden)
		return
	}
	if api.fixture == nil {
		http.Error(w, "Foliolet was started without a seed. Restart it with --seed or --import to reset.", http.StatusNotImplemented)
		return
	}
	if !api.mutations.TryLock() {
		http.Error(w, "A mutation or reset is in progress.", http.StatusConflict)
		return
	}
	defer api.mutations.Unlock()
	api.resetting.Store(true)
	defer api.resetting.Store(false)

	err := api.dispatcher.WithPaused(func() error {
		return api.db.Reset(r.Context(), api.fixture)
	})
	if err != nil {
		http.Error(w, "Could not reset Foliolet.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
