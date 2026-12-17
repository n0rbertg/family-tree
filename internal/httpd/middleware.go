package httpd

import (
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"familytree/internal/config"
)

// ProxySecretHeader is the request header nginx adds from a root-only file.
// Anything on the same machine can connect to the published loopback port, so a
// request without the right value did not come through nginx.
const ProxySecretHeader = "X-FT-Proxy-Secret"

// ContentSecurityPolicy is the strict policy sent on every response: only
// the application's own files, nothing from elsewhere, no framing. No inline script or style is allowed
// anywhere; the frontend build is checked against this in the tests.
const ContentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' blob:; font-src 'self'; connect-src 'self'; form-action 'self'; " +
	"base-uri 'none'; frame-ancestors 'none'"

// securityHeaders sets the fixed response headers on every response,
// including errors produced by the middleware below it. HSTS is added by
// nginx, which is where TLS ends.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", ContentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		// Nothing is cacheable unless a handler says so (hashed assets do).
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// recoverPanics turns a handler panic into a 500: JSON with the code
// "internal" under /api, plain text elsewhere. The panic value and the stack
// are logged with the route pattern only: paths and values may carry names
// of people, and those stay out of the logs.
//
// When the handler had already started its response there is nothing left to
// answer with. The connection is then cut (http.ErrAbortHandler), so that
// the client sees a failed request and not the first half of a good one.
func recoverPanics(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tw := &startedWriter{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			log.Error("handler panic", "method", r.Method, "route", r.Pattern, "panic", v,
				"responseStarted", tw.started, "stack", string(debug.Stack()))
			if tw.started {
				panic(http.ErrAbortHandler)
			}
			fail(w, r, http.StatusInternalServerError, CodeInternal)
		}()
		next.ServeHTTP(tw, r)
	})
}

// startedWriter notes whether a response has been started.
type startedWriter struct {
	http.ResponseWriter
	started bool
}

func (w *startedWriter) WriteHeader(code int) {
	w.started = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *startedWriter) Write(p []byte) (int, error) {
	w.started = true
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection (deadlines,
// Flush).
func (w *startedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// requireProxy rejects (403) every request that does not carry exactly one
// X-FT-Proxy-Secret header with the configured value. Both sides are hashed
// first, so the comparison is constant-time and independent of length. The
// header is removed afterwards so nothing downstream can log or echo it.
//
// The refusal closes the connection ("Connection: close"). Whoever gets it
// is not nginx but something on the same machine talking to the published port,
// and a connection it could keep open would sit in memory for the whole
// idle timeout; a few thousand of them are a real share of the container's
// memory. So is the 421 of requireHost.
func requireProxy(secret config.Secret, log *slog.Logger, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(secret.Reveal()))
	var rejected rejectLog
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vals := r.Header.Values(ProxySecretHeader)
		var presented string
		if len(vals) == 1 {
			presented = vals[0]
		}
		got := sha256.Sum256([]byte(presented))
		match := subtle.ConstantTimeCompare(got[:], want[:]) == 1
		if len(vals) != 1 || !match {
			rejected.note(log)
			w.Header().Set("Connection", "close")
			plainError(w, http.StatusForbidden)
			return
		}
		r.Header.Del(ProxySecretHeader)
		next.ServeHTTP(w, r)
	})
}

// requireHost answers 421 unless the Host header is exactly one of the
// configured names. Links are built from config.PublicURL, never from Host.
func requireHost(cfg config.Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cfg.HostAllowed(r.Host) {
			w.Header().Set("Connection", "close")
			plainError(w, http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// cleanPaths answers 404 to request paths that mean different things to
// different readers:
//
//   - an encoded slash or backslash (%2F, %5C). nginx decodes them before it
//     chooses a location, Go's mux keeps them inside one path segment, and a
//     handler that reads r.URL.Path or r.PathValue sees a real separator. Left
//     alone, "/api%2fx" is not under /api/ for the mux but is for everything
//     else, and "/api/people/I1%2f..%2fx" would put "I1/../x" in a path value.
//   - a literal backslash, a control character or DEL in the decoded path.
//     No page or API route of this site contains one.
//
// Other escapes (accented letters, spaces) are untouched.
func cleanPaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !pathIsPlain(r.URL) {
			fail(w, r, http.StatusNotFound, CodeNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func pathIsPlain(u *url.URL) bool {
	for i := 0; i < len(u.Path); i++ {
		if c := u.Path[i]; c < 0x20 || c == 0x7f || c == '\\' {
			return false
		}
	}
	if u.RawPath == "" {
		// The path's standard encoding is what was sent: a slash in it is a
		// real separator and nothing else was hidden behind an escape.
		return true
	}
	raw := u.RawPath
	for i := 0; i+2 < len(raw); i++ {
		if raw[i] != '%' {
			continue
		}
		switch strings.ToLower(raw[i+1 : i+3]) {
		case "2f", "5c":
			return false
		}
	}
	return true
}

// rejectLog reports requests that failed the proxy-secret check at most once
// a minute, with a count and nothing from the request. That is enough to
// notice a misconfigured nginx without letting a local process flood the log.
type rejectLog struct {
	count atomic.Int64
	last  atomic.Int64 // unix seconds of the last log line
}

func (l *rejectLog) note(log *slog.Logger) {
	l.count.Add(1)
	now := time.Now().Unix()
	last := l.last.Load()
	if now-last < 60 || !l.last.CompareAndSwap(last, now) {
		return
	}
	log.Warn("rejected requests without a valid proxy secret (direct access, or nginx is not sending the header)",
		"count", l.count.Swap(0))
}
