package delivery

import (
	"net/http"

	"github.com/ykzts/foliolet/internal/management"
)

// allowedHeaders lists the request headers that browsers may send from another
// origin: those that the Delivery SDK sends, and the one that its applications
// set for cross-space references. A wildcard would not cover Authorization.
const allowedHeaders = "Authorization, Content-Type, X-Contentful-Locale-Based-Publishing, " +
	"X-Contentful-Resource-Resolution, X-Contentful-User-Agent"

// originPolicy returns the origin whose web pages can read a response, or an
// empty string for none.
type originPolicy func(*http.Request) string

// anyOrigin does not depend on the request, so responses need no Vary header.
func anyOrigin(*http.Request) string { return "*" }

// requestOrigin relies on limitPreview to reject the origins of other sites.
func requestOrigin(r *http.Request) string { return r.Header.Get("Origin") }

func (policy originPolicy) allow(w http.ResponseWriter, r *http.Request) {
	if origin := policy(r); origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
	}
}

func (policy originPolicy) read(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		policy.allow(w, r)
		next(w, r)
	}
}

// preflight permits cross-origin reads. The Management API shares these paths,
// and a preflight does not reveal which API the request will select, so other
// methods get no CORS headers. Listing only the read methods is not enough,
// because browsers do not require a preflight to list POST.
func (policy originPolicy) preflight(w http.ResponseWriter, r *http.Request) {
	switch r.Header.Get("Access-Control-Request-Method") {
	case http.MethodGet, http.MethodHead:
		policy.allow(w, r)
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD")
		w.Header().Set("Access-Control-Allow-Headers", allowedHeaders)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	}
}

// limitPreview keeps drafts away from web pages that the developer does not
// run. It accepts the same Host and Origin headers as the Management API.
func limitPreview(next http.Handler, allowedHosts []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Origin")
		switch {
		case !management.AcceptsHost(r.Host, allowedHosts):
			writeError(w, http.StatusForbidden, "AccessDenied",
				"The Preview API does not accept this Host. Start Foliolet with --allow-host to allow it.", errorDetails{})
		case !management.AcceptsOrigin(r):
			writeError(w, http.StatusForbidden, "AccessDenied",
				"The Preview API does not accept requests from this Origin.", errorDetails{})
		default:
			next.ServeHTTP(w, r)
		}
	})
}
