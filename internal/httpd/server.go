// Package httpd is the HTTP side of the server: routes, middleware and the
// handlers behind them. Only the standard library is used.
//
// Request path, outermost first:
//
//	securityHeaders   CSP, nosniff, noindex ... on every response, errors included
//	requestScope      a place in the request's context for what the layers below learn
//	recoverPanics     a handler bug becomes a 500 (JSON under /api), never a stack trace
//	requireProxy      403 unless nginx's secret header is present and correct
//	requireHost       421 unless Host is one of the configured names
//	clientIP          the browser's address, from nginx's X-Real-IP (see ClientIP)
//	cleanPaths        404 for paths with an encoded slash, backslash or control character
//	guardAPI          cross-origin and CSRF checks, one spelling per API path (csrf.go)
//	mux               routes (see routes.go)
//
// The API's routes are the table in api_routes.go. Sessions, roles, the
// admin window, rate limits and the strict reading of JSON bodies sit
// between the router and the handlers, in one function (Server.enforce in
// api.go). A new API route is a new row of that table.
//
// # The API
//
// Everything under /api/ speaks JSON, in both directions, and is never
// cached. Once a request is past the proxy-secret and host checks, every
// answer to a path under /api, refusals of the middleware and the router's
// 404 included, has the shape of WriteJSON and WriteError; errors are a code
// and no prose (respond.go). A request without the proxy secret or for
// another host name did not come through nginx and gets the same bare
// text/plain 403 or 421 whatever its path.
//
// Handlers read a JSON body with ReadJSON (strict: size, UTF-8, one object,
// no unknown fields) and answer with WriteJSON or WriteError. A route whose
// request or response does not fit the server-wide timeouts (an upload, a
// streamed download, an import) is registered with its own Limits; the
// server-wide ones stay tight for everything else, so slow headers and slow
// bodies are cut off (limits.go).
//
// Known limit: a request that net/http refuses before it has a Request (431
// for more than maxHeaderBytes of headers, 400 for a malformed request line or
// header, a missing or doubled Host) is answered by net/http itself, as bare
// text/plain with "Connection: close" and none of the headers above; the
// package offers no hook for it. Such a request never comes through nginx,
// which answers these itself and accepts less than this server does (see
// TestHeaderLimitIsAboveWhatNginxForwards and deploy/test/sandbox-test.sh).
package httpd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"familytree/internal/auth"
	"familytree/internal/backup"
	"familytree/internal/config"
	"familytree/internal/media"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// Server limits. The timeouts are in limits.go.
const (
	// maxHeaderBytes must stay above the most nginx will forward: a request
	// line and header fields of up to 4 x 8 kB (its large_client_header_buffers
	// default), plus the few headers nginx adds. net/http allows 4096 bytes on
	// top of this value. Above the limit net/http answers a bare 431 itself.
	maxHeaderBytes = 32 << 10

	// ShutdownTimeout is how long in-flight requests get to finish after
	// SIGTERM. It must stay below compose.yaml's stop_grace_period (20s).
	ShutdownTimeout = 15 * time.Second
)

// Options configures a Server.
type Options struct {
	Config config.Config
	// Web is the built frontend with index.html at its root (webui.FS()).
	Web fs.FS
	// Checks decide what /healthz answers. All must pass for "ok".
	Checks []Check
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// Auth and Tree are the services behind the API. Both or neither: a
	// server without them (the tests of the middleware) has no API routes,
	// and everything under /api answers 404.
	Auth *auth.Service
	Tree *tree.Service
	// Media is the photo store behind the photo routes. Without it (a
	// server with no API, or tests of other routes) those routes answer
	// 503 unavailable.
	Media *media.Library
	// Store is the data folder, for the storage meter
	// (GET /api/admin/storage answers 503 without it) and the status.
	Store *store.Store
	// Backup is the record of the host's backup runs, for the admin
	// status; nil leaves it out.
	Backup *backup.Service
	// Now is the clock for cookie lifetimes and the like; nil means
	// time.Now. Give the services the same one.
	Now func() time.Time
}

// Server is the configured HTTP application.
type Server struct {
	cfg     config.Config
	log     *slog.Logger
	static  *static
	health  *health
	handler http.Handler
	// api holds what guardAPI needs to know about each API route, by the
	// pattern it was registered with (see handle).
	api map[string]apiRoute
	// tm are the server-wide timeouts (defaultTimeouts; tests shorten them).
	tm timeouts

	// The API (api.go). auth and tree are nil together.
	auth   *auth.Service
	tree   *tree.Service
	media  *media.Library
	store  *store.Store
	backup *backup.Service
	now    func() time.Time
	// importing is held while an import is analysed: one at a time, it
	// holds the file in memory (api_admin_tree.go).
	importing sync.Mutex
	// uploading are the accounts with an upload in progress: one at a time
	// per account (api_media.go).
	uploading sync.Map
	// unattached are each account's recent uploads that are not attached
	// to anybody (api_media.go, unattached.go).
	unattached unattachedLedger
	// table is the route table as registered (apiRoutes).
	table []route
	// refusals bounds the audit entries about refused requests.
	refusals *auditBudget
	// boot tells this run of the server from earlier ones in the ETag of
	// the tree; view caches the tree's JSON for one revision.
	boot string
	view treeCache
	// started is when this server was made: the uptime on the admin page
	// (GET /api/admin/status, "started").
	started time.Time
}

// New validates the options and builds the handler chain.
func New(o Options) (*Server, error) {
	if o.Config.ProxySecret.IsZero() {
		return nil, errors.New("httpd: proxy secret is empty")
	}
	if len(o.Config.Hosts) == 0 {
		return nil, errors.New("httpd: no host names configured")
	}
	if o.Web == nil {
		return nil, errors.New("httpd: no frontend build given")
	}
	if (o.Auth == nil) != (o.Tree == nil) {
		return nil, errors.New("httpd: the API needs both the auth and the tree service")
	}
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	boot := make([]byte, 6)
	if _, err := rand.Read(boot); err != nil {
		return nil, fmt.Errorf("httpd: no random numbers: %w", err)
	}
	st, err := loadStatic(o.Web)
	if err != nil {
		return nil, fmt.Errorf("httpd: frontend build: %w", err)
	}
	s := &Server{
		cfg:    o.Config,
		log:    log,
		static: st,
		health: newHealth(o.Checks, log),
		tm:     defaultTimeouts,

		auth:     o.Auth,
		tree:     o.Tree,
		media:    o.Media,
		store:    o.Store,
		backup:   o.Backup,
		now:      now,
		refusals: newAuditBudget(now),
		boot:     hex.EncodeToString(boot),
		started:  now().UTC(),
	}

	mux := http.NewServeMux()
	s.routes(mux)
	s.handler = s.chain(mux)
	return s, nil
}

// chain puts the middleware in front of the router, in the order of the
// package documentation.
func (s *Server) chain(mux *http.ServeMux) http.Handler {
	h := s.guardAPI(mux)
	h = cleanPaths(h)
	h = clientIP(h)
	h = requireHost(s.cfg, h)
	h = requireProxy(s.cfg.ProxySecret, s.log, h)
	h = recoverPanics(s.log, h)
	h = requestScope(h)
	h = securityHeaders(h)
	return h
}

// Handler returns the complete handler chain (for tests and http.Server).
func (s *Server) Handler() http.Handler { return s.handler }

// Run listens on the configured address and serves until ctx is cancelled,
// then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Listen)
	if err != nil {
		return fmt.Errorf("httpd: listen: %w", err)
	}
	return s.Serve(ctx, ln)
}

// handlerWait is how long Serve waits, after the grace period, for the
// handlers whose requests it cut off. ShutdownTimeout plus this stays below
// compose.yaml's stop_grace_period.
const handlerWait = 2 * time.Second

// inFlight counts the running handlers.
type inFlight struct {
	mu sync.Mutex
	n  int
}

func (f *inFlight) add(d int) {
	f.mu.Lock()
	f.n += d
	f.mu.Unlock()
}

// wait waits up to d for the count to reach zero and returns what is left.
func (f *inFlight) wait(d time.Duration) int {
	end := time.Now().Add(d)
	for {
		f.mu.Lock()
		n := f.n
		f.mu.Unlock()
		if n == 0 || !time.Now().Before(end) {
			return n
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Serve serves on ln until ctx is cancelled. In-flight requests then get
// ShutdownTimeout to finish; after that their contexts are cancelled, the
// connections closed, and their handlers get handlerWait to return. Either
// way that is a clean stop (nil).
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	return s.serve(ctx, ln, ShutdownTimeout)
}

func (s *Server) serve(ctx context.Context, ln net.Listener, grace time.Duration) error {
	// Every request's context derives from base, so that the requests that
	// outlive the grace period are told to stop; running counts the
	// handlers, so that Serve returns only once they have (or after
	// handlerWait more), before the caller closes the services they use.
	base, stopRequests := context.WithCancel(context.Background())
	defer stopRequests()
	var running inFlight
	handler := s.handler
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			running.add(1)
			defer running.add(-1)
			handler.ServeHTTP(w, r)
		}),
		BaseContext:       func(net.Listener) context.Context { return base },
		ReadHeaderTimeout: s.tm.readHeader,
		ReadTimeout:       s.tm.read,
		WriteTimeout:      s.tm.write,
		IdleTimeout:       s.tm.idle,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
		// Without this net/http answers "OPTIONS *" itself with a 200,
		// before our handler chain and so before the proxy-secret check.
		DisableGeneralOptionsHandler: true,
	}

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	select {
	case err := <-served:
		return fmt.Errorf("httpd: serve: %w", err)
	case <-ctx.Done():
	}

	s.log.Info("shutting down", "grace", grace.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// The grace period is over: the remaining requests (a long
		// download, typically) are cut off. Their handlers are told to stop
		// and get a moment to finish what they do on the way out (the
		// audit entry of a download that broke off) while the services are
		// still open. That is a normal stop, not a failure.
		stopRequests()
		_ = srv.Close()
		left := running.wait(handlerWait)
		s.log.Warn("shutdown: requests were still running when the grace period ended and were cut off",
			"grace", grace.String(), "still_running", left)
		return nil
	}
	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("httpd: serve: %w", err)
	}
	return nil
}
