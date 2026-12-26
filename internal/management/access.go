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
	host := hostname(r.Host)
	if !localName(host) && !slices.ContainsFunc(api.allowedHosts, func(allowed string) bool {
		return strings.EqualFold(allowed, host)
	}) {
		return forbidden("The Management API does not accept this Host. Start Foliolet with --allow-host to allow it.")
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return nil
	}
	page, err := url.Parse(origin)
	if err != nil || (page.Scheme != "http" && page.Scheme != "https") ||
		(!loopbackName(page.Hostname()) && !strings.EqualFold(page.Host, r.Host)) {
		return forbidden("The Management API does not accept requests from this Origin.")
	}
	return nil
}

func hostname(host string) string {
	return (&url.URL{Host: host}).Hostname()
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
