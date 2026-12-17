package httpd

import (
	"net/http"
	"strings"
)

// router is what the routes are registered on: the server's *http.ServeMux,
// or, in the tests, a recorder that lists every pattern, so that a route
// added outside the API's table cannot go unnoticed.
type router interface {
	Handle(pattern string, h http.Handler)
}

// routes registers every route: the fixed ones below and the API's table
// (api_routes.go).
//
// Everything is behind the proxy-secret and host checks. "Public" below means
// only that no session is needed.
func (s *Server) routes(mux router) {
	// Public: detail-free health probe (also used by "familytree healthcheck").
	mux.Handle("GET /healthz", s.health)

	// The JSON API: the table in api_routes.go, behind sessions and roles
	// (api.go). A route that takes something other than JSON or needs
	// other time limits than the server's is registered with s.handle
	// directly, for example
	//
	//	s.handle(mux, "POST /api/people/{id}/photos", s.upload,
	//		accepts("image/jpeg", "image/png", "image/webp"),
	//		within(Limits{Idle: 30 * time.Second, Total: 10 * time.Minute}))
	//
	// Whatever matches none of them is a JSON 404 and never falls through
	// to the single-page app. (A path that is under /api only after
	// decoding or in another letter case is refused before the router, by
	// cleanPaths and guardAPI, and once more by the static handler.)
	if s.auth != nil {
		s.registerAPI(mux)
	}
	mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, &Error{Status: http.StatusNotFound, Code: CodeNotFound})
	}))

	// Public: the embedded single-page app and its static files.
	mux.Handle("/", s.static)
}

// apiRoute is what guardAPI needs to know about a route before it runs.
type apiRoute struct {
	// bodyTypes are the exact Content-Type values a request that is not a
	// GET or HEAD may have; none means "application/json".
	bodyTypes []string
}

type routeOption func(*apiRoute, *Limits)

// accepts names the exact Content-Type values of a route that takes
// something other than JSON (a raw upload). The route then reads its body
// itself, with a size cap of its own.
func accepts(types ...string) routeOption {
	return func(rt *apiRoute, _ *Limits) { rt.bodyTypes = append(rt.bodyTypes, types...) }
}

// within gives a route its own time limits in place of the server's read
// and write timeouts: see Limits.
func within(l Limits) routeOption {
	return func(_ *apiRoute, lim *Limits) { *lim = l }
}

// handle registers an API route. The pattern names the method and a path
// under /api/ ("GET /api/tree"); a route that changes something answers
// only to requests that passed guardAPI (same origin, X-FT-Request, exact
// Content-Type). Registration mistakes are programming errors and panic at
// start.
func (s *Server) handle(mux router, pattern string, h http.Handler, opts ...routeOption) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok || method == "" || !strings.HasPrefix(path, "/api/") || strings.HasSuffix(path, "/") {
		panic("httpd: an API route is \"METHOD /api/...\" without a trailing slash, not " + pattern)
	}
	var (
		rt  apiRoute
		lim Limits
	)
	for _, o := range opts {
		o(&rt, &lim)
	}
	if !lim.isZero() {
		h = withLimits(lim, h)
	}
	if s.api == nil {
		s.api = map[string]apiRoute{}
	}
	s.api[pattern] = rt
	mux.Handle(pattern, h)
}
