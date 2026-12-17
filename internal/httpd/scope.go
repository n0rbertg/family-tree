package httpd

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
)

// RealIPHeader carries the address of the browser. nginx sets it from the
// connection it accepted and overwrites whatever the client sent
// (deploy/nginx/snippets/familytree-proxy.conf). The application never sees
// a client directly, so the peer address of its own connections is always
// nginx on loopback and says nothing.
const RealIPHeader = "X-Real-IP"

type scopeKey struct{}

// scope is what the middleware learns about a request and handlers may ask
// for. One is attached to the request's context at the outermost layer and
// filled in on the way in, so that all layers and the router work on the
// same *http.Request (the router records the matched pattern on it, which
// the panic log reads).
type scope struct {
	clientIP netip.Addr
}

// requestScope attaches an empty scope to the request.
func requestScope(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), scopeKey{}, &scope{})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// clientIP reads X-Real-IP into the scope. It runs after the proxy-secret
// check: only then is it certain that nginx wrote the header. An address
// that is missing, sent twice or not an IP address is left unknown rather
// than guessed.
func clientIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sc, ok := r.Context().Value(scopeKey{}).(*scope); ok {
			sc.clientIP = parseRealIP(r.Header.Values(RealIPHeader))
		}
		next.ServeHTTP(w, r)
	})
}

func parseRealIP(values []string) netip.Addr {
	if len(values) != 1 {
		return netip.Addr{}
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(values[0]))
	if err != nil {
		return netip.Addr{}
	}
	// One form per address: an IPv4 address written as IPv6 is the IPv4
	// address, and a zone means nothing off the host it came from.
	return addr.Unmap().WithZone("")
}

// ClientIP returns the address of the browser that made the request, as
// nginx reported it. ok is false when it is not known (a request that did
// not pass through the middleware, or a header nginx did not write); such a
// request must be limited as one anonymous client, never let through
// unlimited.
//
// The address is for rate limits and the admin's list of devices. It is
// personal data: it is written down only where a record needs it, and
// never into a URL.
func ClientIP(ctx context.Context) (addr netip.Addr, ok bool) {
	sc, _ := ctx.Value(scopeKey{}).(*scope)
	if sc == nil || !sc.clientIP.IsValid() {
		return netip.Addr{}, false
	}
	return sc.clientIP, true
}

// WithClientIP returns a context that carries addr as the client's address,
// for tests of handlers that are called without the middleware.
func WithClientIP(ctx context.Context, addr netip.Addr) context.Context {
	return context.WithValue(ctx, scopeKey{}, &scope{clientIP: addr.Unmap().WithZone("")})
}
