package delivery

import "net/http"

// allowedHeaders lists the request headers that browsers may send from another
// origin: those that the Delivery SDK sends, and the one that its applications
// set for cross-space references. A wildcard would not cover Authorization.
const allowedHeaders = "Authorization, Content-Type, X-Contentful-Locale-Based-Publishing, " +
	"X-Contentful-Resource-Resolution, X-Contentful-User-Agent"

// allowAnyOrigin lets web pages on any origin read a response. The origin does
// not affect the response, so it needs no Vary header.
func allowAnyOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next(w, r)
	}
}

// preflight permits cross-origin reads. The Management API shares these paths,
// and a preflight does not reveal which API the request will select, so other
// methods get no CORS headers. Listing only the read methods is not enough,
// because browsers do not require a preflight to list POST.
func preflight(w http.ResponseWriter, r *http.Request) {
	switch r.Header.Get("Access-Control-Request-Method") {
	case http.MethodGet, http.MethodHead:
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD")
		w.Header().Set("Access-Control-Allow-Headers", allowedHeaders)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	}
}
