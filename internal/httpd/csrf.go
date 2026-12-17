package httpd

import (
	"net/http"
	"path"
	"strings"
)

// RequestHeader is the header every API request that is not a GET or HEAD
// must carry, with the value "1". A page of another site cannot add a header
// of its own to a request without the browser asking this server first (a
// CORS preflight, which is never answered with a permission).
const RequestHeader = "X-FT-Request"

// guardAPI is the layer between the checks every request passes and the
// router. Cookies alone prove nothing here: every site under the same
// registrable domain (a sibling such as evil.example.org next to
// csaladfa.example.org) is "same-site" for the browser, so SameSite cookies are sent along with a
// request that a page on a sibling site makes. What is checked instead:
//
// For every request with a method that changes something (not GET, HEAD or
// OPTIONS), wherever it goes:
//
//   - net/http's CrossOriginProtection: the browser's own statement
//     (Sec-Fetch-Site) must be "same-origin" or "none"; from browsers that
//     do not send it, the Origin header must name this host.
//
// For every request under /api:
//
//   - The path is plain: exactly "/api/...", lower case, no escapes, no
//     doubled or trailing slash, no dot segments. Anything else is a 404, so
//     the router never answers with a redirect and nothing reaches a route
//     under a second spelling. That includes a path that only becomes
//     "/api/..." when it is cleaned ("//api/x", "/./api/x", "/x/../api/x"),
//     which the router would answer with a redirect to the clean path.
//   - Sec-Fetch-Site, when sent, is "same-origin" or "none", also for GET:
//     the application's own pages are the only ones that read the API.
//
// And for every request under /api that is not a GET or HEAD:
//
//   - Origin, when sent, is exactly "https://" + the request's host. (TLS
//     ends at nginx and FT_PUBLIC_URL is always https, so a page loaded over
//     plain http from the same name is another origin.)
//   - "X-FT-Request: 1".
//   - Content-Type is exactly one of the types the route takes, which is
//     "application/json" unless the route was registered with others (raw
//     uploads). No parameters, no second header line.
//
// A refusal is 403 (404 for the path, 415 for the Content-Type) with a code
// and nothing else; under /api it is JSON like every other answer there.
func (s *Server) guardAPI(mux *http.ServeMux) http.Handler {
	cop := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// refuse turns a request away. When it is one that wanted to change
		// something through the API, that is worth a line in the audit log
		// (within a budget): it is what a page on a sibling site
		// trying its luck looks like. The line names the route's pattern,
		// never the path.
		refuse := func(code string) {
			if isAPIRequest(r) && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
				_, pattern := mux.Handler(r)
				s.auditCSRF(pattern, code)
			}
			fail(w, r, http.StatusForbidden, code)
		}
		if err := cop.Check(r); err != nil {
			refuse(CodeCrossOrigin)
			return
		}
		if !isAPIRequest(r) {
			mux.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		if r.URL.RawPath != "" || !strings.HasPrefix(p, "/api/") || p != path.Clean(p) {
			fail(w, r, http.StatusNotFound, CodeNotFound)
			return
		}
		if site := r.Header.Values("Sec-Fetch-Site"); len(site) > 1 ||
			len(site) == 1 && site[0] != "same-origin" && site[0] != "none" {
			refuse(CodeCrossOrigin)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			mux.ServeHTTP(w, r)
			return
		}
		if origin := r.Header.Values("Origin"); len(origin) > 1 ||
			len(origin) == 1 && origin[0] != "https://"+strings.ToLower(r.Host) {
			refuse(CodeCrossOrigin)
			return
		}
		if v := r.Header.Values(RequestHeader); len(v) != 1 || v[0] != "1" {
			refuse(CodeRequestHeader)
			return
		}
		_, pattern := mux.Handler(r)
		if !s.acceptsBody(pattern, r.Header.Values("Content-Type")) {
			fail(w, r, http.StatusUnsupportedMediaType, CodeUnsupportedMediaType)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// acceptsBody reports whether the Content-Type header lines of a request
// are what the route registered under pattern takes.
func (s *Server) acceptsBody(pattern string, contentType []string) bool {
	if len(contentType) != 1 {
		return false
	}
	types := s.api[pattern].bodyTypes
	if len(types) == 0 {
		return contentType[0] == jsonContentType
	}
	for _, t := range types {
		if contentType[0] == t {
			return true
		}
	}
	return false
}
