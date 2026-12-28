package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	signatureHeader     = "X-Contentful-Signature"
	signedHeadersHeader = "X-Contentful-Signed-Headers"
	timestampHeader     = "X-Contentful-Timestamp"

	signingSecretLength = 64
)

// CheckSigningSecret applies Contentful's format. Its error omits the value.
func CheckSigningSecret(secret string) error {
	if len(secret) != signingSecretLength || strings.ContainsFunc(secret, func(char rune) bool {
		return !alphanumeric(char) && !strings.ContainsRune("+/=_-", char)
	}) {
		return fmt.Errorf("must have exactly %d characters from A-Z, a-z, 0-9, and +/=_-", signingSecretLength)
	}
	return nil
}

// signingTransport signs every request on its way out, including those that
// follow a redirect to another path.
type signingTransport struct {
	next   http.RoundTripper
	secret string
	body   []byte
}

func (transport signingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// A RoundTripper must not modify the original request.
	signed := req.Clone(req.Context())
	// Receivers read bytes outside ASCII in different ways, so send and sign
	// the escaped form. The path is already escaped.
	signed.URL.RawQuery = escape(signed.URL.RawQuery, func(char byte) bool { return char > ' ' && char < 0x7f })
	sign(signed, transport.secret, transport.body, time.Now())
	return transport.next.RoundTrip(signed)
}

// sign adds the headers that verifyRequest of @contentful/node-apps-toolkit
// checks. It covers the headers that describe the event, but not those that
// the HTTP client or a proxy sets.
func sign(req *http.Request, secret string, body []byte, now time.Time) {
	// The names must be in lowercase and in alphabetical order.
	names := []string{
		"content-type", "x-contentful-idempotency-key", "x-contentful-signed-headers",
		"x-contentful-timestamp", "x-contentful-topic",
	}
	req.Header.Set(timestampHeader, strconv.FormatInt(now.UnixMilli(), 10))
	req.Header.Set(signedHeadersHeader, strings.Join(names, ","))

	headers := make([]string, len(names))
	for i, name := range names {
		headers[i] = name + ":" + strings.TrimSpace(req.Header.Get(name))
	}
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%s\n%s\n%s\n", req.Method, canonicalURI(req.URL.RequestURI()), strings.Join(headers, ";"))
	mac.Write(body)
	req.Header.Set(signatureHeader, hex.EncodeToString(mac.Sum(nil)))
}

// canonicalURI repeats the normalization of the toolkit. It escapes a request
// target that is already escaped once more, and the query twice. It ignores
// everything after a second question mark.
func canonicalURI(target string) string {
	parts := strings.SplitN(target, "?", 3)
	uri := parts[0]
	if len(parts) > 1 && parts[1] != "" {
		uri += "?" + escape(parts[1], func(char byte) bool { // querystring.escape
			return alphanumeric(rune(char)) || strings.IndexByte("-_.!~*'()", char) >= 0
		})
	}
	return escape(uri, func(char byte) bool { // encodeURI
		return alphanumeric(rune(char)) || strings.IndexByte("-_.!~*'();/?:@&=+$,#", char) >= 0
	})
}

func escape(value string, keep func(byte) bool) string {
	var escaped strings.Builder
	for i := range len(value) {
		if char := value[i]; keep(char) {
			escaped.WriteByte(char)
		} else {
			fmt.Fprintf(&escaped, "%%%02X", char)
		}
	}
	return escaped.String()
}

func alphanumeric(char rune) bool {
	return char >= '0' && char <= '9' || char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z'
}
