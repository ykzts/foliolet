package management

import (
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// checkCaller rejects requests that a web page could send without the consent
// of the developer. Browsers attach the Origin of the page to cross-origin
// writes. A page that rebinds its own domain to this server is same-origin,
// but its requests name that domain as the Host.
func (api management) checkCaller(r *http.Request) error {
	if !AcceptsHost(r.Host, api.allowedHosts) {
		return forbidden("The Management API does not accept this Host. Start Foliolet with --allow-host to allow it.")
	}
	if !AcceptsOrigin(r) {
		return forbidden("The Management API does not accept requests from this Origin.")
	}
	return nil
}

// AcceptsOrigin reports whether a request comes from a page on a loopback host
// or on this server, or from a client that is not a web page.
func AcceptsOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	page, err := url.Parse(origin)
	return err == nil && (page.Scheme == "http" || page.Scheme == "https") &&
		(loopbackName(page.Hostname()) || strings.EqualFold(page.Host, r.Host))
}

// AcceptsHost reports whether a Host header names this server in a way that a
// web page cannot imitate with its own domain, or matches an allowed name.
func AcceptsHost(header string, allowedHosts []string) bool {
	host := (&url.URL{Host: header}).Hostname()
	return localName(host) || slices.ContainsFunc(allowedHosts, func(allowed string) bool {
		return strings.EqualFold(allowed, host)
	})
}

// localName reports whether a Host cannot be a public domain controlled by
// someone else: an IP address, a loopback name, a name without a dot such as a
// container service, or Docker's name for its host.
func localName(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	return loopbackName(host) || !strings.Contains(host, ".") || strings.EqualFold(host, "host.docker.internal")
}

func loopbackName(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Unmap().IsLoopback()
	}
	host = strings.ToLower(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}
