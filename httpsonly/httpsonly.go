// Package httpsonly keeps credentials off plain HTTP for a service that sits
// behind a TLS-terminating proxy, such as Heroku's router.
//
// The router accepts both http:// and https:// and forwards either, telling the
// service which one the client used in X-Forwarded-Proto. Without this
// middleware a request that arrived over plain HTTP is served like any other,
// so a client pointed at an http:// URL by mistake sends its password or token
// in the clear and works, and nobody notices.
package httpsonly

import (
	"net/http"
	"strings"

	"github.com/grupa-repo/go-kit/problem"
)

// HeaderForwardedProto is the header the proxy names the client's scheme in.
const HeaderForwardedProto = "X-Forwarded-Proto"

// HSTS is the Strict-Transport-Security value set on every HTTPS response: one
// year, and no includeSubDomains, since the service does not own its parent
// domain. Browsers honour it; native HTTP clients mostly do not, which is why
// plain-HTTP requests are refused rather than relying on it.
const HSTS = "max-age=31536000"

// New returns middleware that, for a request whose X-Forwarded-Proto says it
// arrived over plain HTTP:
//
//   - redirects a GET or HEAD to the same URL on https with 308, so a link or a
//     browser lands on the right scheme;
//   - refuses anything else, including a WebSocket upgrade, with 403 and a
//     problem body carrying errorCode. By the time such a request arrives its
//     body and Authorization header have already crossed the network in the
//     clear, and a redirect would hide that and invite the client to send them
//     again. Failing makes the misconfigured client visible instead.
//
// A request that arrived over HTTPS gets the HSTS header and passes through. A
// request with no X-Forwarded-Proto passes through untouched: that is a local
// run or a test, with no proxy in front, and plain HTTP is expected there.
//
// errorCode is the service's own, since each service keeps its error_code style
// (Grupa-Shared go/errors.md).
func New(errorCode string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch Scheme(r) {
			case "":
				next.ServeHTTP(w, r)
			case "https":
				w.Header().Set("Strict-Transport-Security", HSTS)
				next.ServeHTTP(w, r)
			default:
				if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isUpgrade(r) {
					http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusPermanentRedirect)
					return
				}
				problem.Write(w, http.StatusForbidden, problem.New(errorCode, "HTTPS required",
					"this API accepts requests over HTTPS only"))
			}
		})
	}
}

// Scheme returns the scheme the proxy says the client used, lower-cased, or ""
// when the request carries no X-Forwarded-Proto.
//
// When the header holds a list, the last entry wins: a proxy that appends
// rather than replaces puts its own observation last, and anything before it
// came from the client and can say whatever the client likes.
func Scheme(r *http.Request) string {
	values := r.Header.Values(HeaderForwardedProto)
	if len(values) == 0 {
		return ""
	}
	parts := strings.Split(values[len(values)-1], ",")
	return strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
}

// isUpgrade reports whether r asks to switch protocols, as a WebSocket
// handshake does. Such a client does not follow redirects, so it is refused
// like any other plain-HTTP request that carries credentials.
func isUpgrade(r *http.Request) bool {
	for _, v := range r.Header.Values("Connection") {
		for _, token := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return r.Header.Get("Upgrade") != ""
}
