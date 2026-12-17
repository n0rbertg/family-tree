package httpd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"familytree/internal/config"
)

const (
	testSecret = "5ec2e7c0ffee5ec2e7c0ffee5ec2e7c0ffee5ec2e7c0ffee5ec2e7c0ffee0001"
	testHost   = "csaladfa.example.org"
)

const testIndex = `<!doctype html><html lang="hu"><head><meta charset="utf-8">` +
	`<script type="module" crossorigin src="/assets/index-B7dQp_2k.js"></script>` +
	`<link rel="stylesheet" crossorigin href="/assets/index-Dx3kP9aa.css"></head>` +
	`<body><div id="app"></div></body></html>`

func testWeb() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                {Data: []byte(testIndex)},
		"favicon.svg":               {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		"robots.txt":                {Data: []byte("User-agent: *\nDisallow: /\n")},
		"assets/index-B7dQp_2k.js":  {Data: []byte(`console.log("x")`)},
		"assets/index-Dx3kP9aa.css": {Data: []byte(`body{margin:0}`)},
		".placeholder":              {Data: []byte("kept in git")},
		".vite/manifest.json":       {Data: []byte("{}")},
	}
}

func testConfig() config.Config {
	return config.Config{
		Listen:      "127.0.0.1:0",
		DataDir:     "/data",
		ProxySecret: config.Secret(testSecret),
		Hosts:       []string{testHost, "family.example.org"},
		PublicURL:   "https://" + testHost,
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newTestServer(t *testing.T, checks ...Check) (*Server, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	srv, err := New(Options{
		Config: testConfig(),
		Web:    testWeb(),
		Checks: checks,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv, logs
}

type reqOpt func(*http.Request)

func noSecret(r *http.Request)  { r.Header.Del(ProxySecretHeader) }
func host(h string) reqOpt      { return func(r *http.Request) { r.Host = h } }
func header(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }
func secrets(vs ...string) reqOpt {
	return func(r *http.Request) {
		r.Header.Del(ProxySecretHeader)
		for _, v := range vs {
			r.Header.Add(ProxySecretHeader, v)
		}
	}
}

// do sends a request the way nginx would (right secret, allowed Host) unless
// the options change that.
func do(t *testing.T, h http.Handler, method, target string, opts ...reqOpt) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = testHost
	req.Header.Set(ProxySecretHeader, testSecret)
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Result()
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// wantSecurityHeaders is the fixed header set of every response.
var wantSecurityHeaders = map[string]string{
	"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; " +
		"font-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'",
	"X-Content-Type-Options":       "nosniff",
	"Referrer-Policy":              "no-referrer",
	"Cross-Origin-Opener-Policy":   "same-origin",
	"Cross-Origin-Resource-Policy": "same-origin",
	"X-Frame-Options":              "DENY",
	"X-Robots-Tag":                 "noindex, nofollow",
}

func checkSecurityHeaders(t *testing.T, resp *http.Response) {
	t.Helper()
	for k, want := range wantSecurityHeaders {
		if got := resp.Header.Values(k); len(got) != 1 || got[0] != want {
			t.Errorf("%s = %q, want exactly %q", k, got, want)
		}
	}
	if resp.Header.Get("Cache-Control") == "" {
		t.Error("no Cache-Control header")
	}
	if resp.Header.Get("Strict-Transport-Security") != "" {
		t.Error("HSTS must come from nginx, not from the app")
	}
}

func checkNoSecretEcho(t *testing.T, resp *http.Response, bodyText string) {
	t.Helper()
	if strings.Contains(bodyText, testSecret) {
		t.Error("response body contains the proxy secret")
	}
	for k, vs := range resp.Header {
		for _, v := range vs {
			if strings.Contains(v, testSecret) || strings.EqualFold(k, ProxySecretHeader) {
				t.Errorf("response header %s echoes the proxy secret", k)
			}
		}
	}
}

func TestProxySecretRequiredOnEveryRoute(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	paths := []string{"/", "/healthz", "/assets/index-B7dQp_2k.js", "/favicon.svg", "/api/tree", "/person/I1", "/nope.png"}
	variants := map[string]reqOpt{
		"missing":          noSecret,
		"empty":            secrets(""),
		"wrong":            secrets(strings.Repeat("0", len(testSecret))),
		"prefix":           secrets(testSecret[:len(testSecret)-1]),
		"longer":           secrets(testSecret + "0"),
		"upper-case":       secrets(strings.ToUpper(testSecret)),
		"padded":           secrets(" " + testSecret + " x"),
		"sent twice":       secrets(testSecret, testSecret),
		"right then wrong": secrets(testSecret, "nope"),
		"wrong then right": secrets("nope", testSecret),
	}
	for name, opt := range variants {
		for _, p := range paths {
			for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
				resp := do(t, h, method, p, opt)
				text := body(t, resp)
				if resp.StatusCode != http.StatusForbidden {
					t.Errorf("%s secret, %s %s: status %d, want 403", name, method, p, resp.StatusCode)
				}
				if method == http.MethodGet && text != "forbidden\n" {
					t.Errorf("%s secret, GET %s: body %q", name, p, text)
				}
				checkSecurityHeaders(t, resp)
				checkNoSecretEcho(t, resp, text)
				if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
					t.Errorf("403 Cache-Control = %q", cc)
				}
			}
		}
	}
}

func TestProxySecretCheckedBeforeHost(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := do(t, srv.Handler(), http.MethodGet, "/", noSecret, host("evil.example"))
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status %d, want 403 (nothing about hosts is revealed without the secret)", resp.StatusCode)
	}
}

func TestProxySecretIsNotPassedDownstream(t *testing.T) {
	var seen []string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Values(ProxySecretHeader)
	})
	h := requireProxy(config.Secret(testSecret), slog.New(slog.NewTextHandler(io.Discard, nil)), inner)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(ProxySecretHeader, testSecret)
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(seen) != 0 {
		t.Errorf("handlers behind the check still see the header: %q", seen)
	}
}

func TestRejectedRequestsAreLoggedWithoutDetails(t *testing.T) {
	srv, logs := newTestServer(t)
	for i := 0; i < 50; i++ {
		do(t, srv.Handler(), http.MethodGet, "/secret-path-name", secrets("attacker-value"))
	}
	out := logs.String()
	if n := strings.Count(out, "rejected requests"); n != 1 {
		t.Errorf("want exactly one rate-limited log line for 50 rejections, got %d:\n%s", n, out)
	}
	for _, leak := range []string{"attacker-value", "secret-path-name", testSecret} {
		if strings.Contains(out, leak) {
			t.Errorf("log contains %q:\n%s", leak, out)
		}
	}
}

func TestHostAllowList(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	for hostName, want := range map[string]int{
		"csaladfa.example.org":     http.StatusOK,
		"family.example.org":       http.StatusOK,
		"CSALADFA.EXAMPLE.ORG":     http.StatusOK,
		"csaladfa.example.org:443": http.StatusMisdirectedRequest,
		"csaladfa.example.org.":    http.StatusMisdirectedRequest,
		"evil.example.org":         http.StatusMisdirectedRequest,
		"example.org":              http.StatusMisdirectedRequest,
		"127.0.0.1:8787":           http.StatusMisdirectedRequest,
		"localhost":                http.StatusMisdirectedRequest,
		"":                         http.StatusMisdirectedRequest,
	} {
		for _, p := range []string{"/", "/healthz", "/assets/index-B7dQp_2k.js", "/api/x"} {
			resp := do(t, h, http.MethodGet, p, host(hostName))
			text := body(t, resp)
			wantCode := want
			if want == http.StatusOK && p == "/api/x" {
				wantCode = http.StatusNotFound
			}
			if resp.StatusCode != wantCode {
				t.Errorf("Host %q, GET %s: status %d, want %d", hostName, p, resp.StatusCode, wantCode)
			}
			if want == http.StatusMisdirectedRequest && text != "misdirected request\n" {
				t.Errorf("Host %q: body %q", hostName, text)
			}
			checkSecurityHeaders(t, resp)
			checkNoSecretEcho(t, resp, text)
		}
	}
	// X-Forwarded-Host must not be a way around the check.
	resp := do(t, h, http.MethodGet, "/", host("evil.example"), header("X-Forwarded-Host", testHost))
	if resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("X-Forwarded-Host honoured: status %d", resp.StatusCode)
	}
}

func TestHealthz(t *testing.T) {
	var fail error
	var mu sync.Mutex
	check := Check{Name: "toggle", Fn: func() error {
		mu.Lock()
		defer mu.Unlock()
		return fail
	}}
	srv, logs := newTestServer(t, check)
	h := srv.Handler()

	resp := do(t, h, http.MethodGet, "/healthz")
	if text := body(t, resp); resp.StatusCode != http.StatusOK || text != "ok" {
		t.Errorf("healthy: %d %q, want 200 \"ok\"", resp.StatusCode, text)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	checkSecurityHeaders(t, resp)

	mu.Lock()
	fail = errors.New("disk /srv/familytree/data is full: very detailed reason")
	mu.Unlock()
	for i := 0; i < 3; i++ {
		resp = do(t, h, http.MethodGet, "/healthz")
		text := body(t, resp)
		if resp.StatusCode != http.StatusServiceUnavailable || text != "unavailable" {
			t.Errorf("unhealthy: %d %q, want 503 \"unavailable\"", resp.StatusCode, text)
		}
		checkSecurityHeaders(t, resp)
	}
	if n := strings.Count(logs.String(), "very detailed reason"); n != 1 {
		t.Errorf("the reason should be logged once when the state changes, got %d times", n)
	}

	mu.Lock()
	fail = nil
	mu.Unlock()
	resp = do(t, h, http.MethodGet, "/healthz")
	if text := body(t, resp); resp.StatusCode != http.StatusOK || text != "ok" {
		t.Errorf("recovered: %d %q", resp.StatusCode, text)
	}
	if !strings.Contains(logs.String(), "health check recovered") {
		t.Error("recovery was not logged")
	}

	resp = do(t, h, http.MethodHead, "/healthz")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("HEAD /healthz: %d", resp.StatusCode)
	}
	resp = do(t, h, http.MethodPost, "/healthz")
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /healthz: %d, want 405", resp.StatusCode)
	}
	resp = do(t, h, http.MethodGet, "/healthz/x")
	if resp.StatusCode == http.StatusOK && body(t, resp) == "ok" {
		t.Error("/healthz/x must not be the health endpoint")
	}
}

func TestDataDirCheck(t *testing.T) {
	dir := t.TempDir()
	if err := DataDirCheck(dir).Fn(); err != nil {
		t.Errorf("writable dir: %v", err)
	}
	if err := DataDirCheck(filepath.Join(dir, "missing")).Fn(); err == nil {
		t.Error("missing dir: want an error")
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := DataDirCheck(file).Fn(); err == nil {
		t.Error("regular file: want an error")
	}
	if os.Geteuid() != 0 {
		ro := filepath.Join(dir, "ro")
		if err := os.Mkdir(ro, 0o500); err != nil {
			t.Fatal(err)
		}
		if err := DataDirCheck(ro).Fn(); err == nil {
			t.Error("read-only dir: want an error")
		}
	}
}

func TestStaticCachingAndTypes(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	const apiNotFound = `{"error":{"code":"not-found"}}`
	cases := []struct {
		path      string
		status    int
		ctype     string
		cache     string
		wantETag  bool
		bodyStart string
	}{
		{"/", 200, "text/html; charset=utf-8", "no-store", false, "<!doctype html>"},
		{"/index.html", 200, "text/html; charset=utf-8", "no-store", false, "<!doctype html>"},
		{"/assets/index-B7dQp_2k.js", 200, "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", true, "console.log"},
		{"/assets/index-Dx3kP9aa.css", 200, "text/css; charset=utf-8", "public, max-age=31536000, immutable", true, "body{"},
		// Files from web/public live outside assets/ and are revalidated.
		{"/favicon.svg", 200, "image/svg+xml", "no-cache", true, "<svg"},
		{"/robots.txt", 200, "text/plain; charset=utf-8", "no-cache", true, "User-agent"},
		// Client-side routes get the app shell.
		{"/person/I12", 200, "text/html; charset=utf-8", "no-store", false, "<!doctype html>"},
		{"/join", 200, "text/html; charset=utf-8", "no-store", false, "<!doctype html>"},
		// Ordinary escapes (a space, an accented letter) change nothing.
		{"/a%20b", 200, "text/html; charset=utf-8", "no-store", false, "<!doctype html>"},
		{"/szem%C3%A9ly/I12", 200, "text/html; charset=utf-8", "no-store", false, "<!doctype html>"},
		{"/szem%c3%a9ly/I12", 200, "text/html; charset=utf-8", "no-store", false, "<!doctype html>"},
		// Missing files are real 404s, never the app shell.
		{"/assets/index-OLDHASH1.js", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/assets/", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/assets", 200, "text/html; charset=utf-8", "no-store", false, "<!doctype html>"},
		{"/nope.png", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/wp-login.php", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/wp-admin/", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/.env", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/.git/config", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/.placeholder", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/.vite/manifest.json", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/api/", 404, "application/json", "no-store", false, apiNotFound},
		{"/api/tree", 404, "application/json", "no-store", false, apiNotFound},
		// /api is never the app shell, however the path is spelled, and
		// always answers in JSON. nginx decodes %2F before it picks a
		// location; the mux does not.
		{"/api%2fx", 404, "application/json", "no-store", false, apiNotFound},
		{"/api%2Fx", 404, "application/json", "no-store", false, apiNotFound},
		{"/api%2f", 404, "application/json", "no-store", false, apiNotFound},
		{"/%61pi/x", 404, "application/json", "no-store", false, apiNotFound},
		{"/%61pi%2fx", 404, "application/json", "no-store", false, apiNotFound},
		{"/API/x", 404, "application/json", "no-store", false, apiNotFound},
		{"/Api", 404, "application/json", "no-store", false, apiNotFound},
		// An encoded separator, a backslash or a control character anywhere.
		{"/person%2fI12", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/person/I12%2F..%2F..%2Fx", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/person%5cI12", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/person%5CI12", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/healthz%00", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/healthz%2f", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/person/I12%0d%0aX-Injected:1", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/person/I12%09", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/person/I12%7f", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/favicon.svg%00", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
		{"/assets%2findex-B7dQp_2k.js", 404, "text/plain; charset=utf-8", "no-store", false, "not found"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			resp := do(t, h, http.MethodGet, tc.path)
			text := body(t, resp)
			if resp.StatusCode != tc.status {
				t.Fatalf("status %d, want %d", resp.StatusCode, tc.status)
			}
			if got := resp.Header.Get("Content-Type"); got != tc.ctype {
				t.Errorf("Content-Type = %q, want %q", got, tc.ctype)
			}
			if got := resp.Header.Get("Cache-Control"); got != tc.cache {
				t.Errorf("Cache-Control = %q, want %q", got, tc.cache)
			}
			if got := resp.Header.Get("ETag"); (got != "") != tc.wantETag {
				t.Errorf("ETag = %q, want present=%v", got, tc.wantETag)
			}
			if !strings.HasPrefix(text, tc.bodyStart) {
				t.Errorf("body starts %.40q, want %q", text, tc.bodyStart)
			}
			checkSecurityHeaders(t, resp)

			// (The recorder keeps error bodies for HEAD; a real connection
			// drops them, see the smoke test.)
			head := do(t, h, http.MethodHead, tc.path)
			if head.StatusCode != tc.status {
				t.Errorf("HEAD: status %d, want %d", head.StatusCode, tc.status)
			}
			if tc.status == http.StatusOK && body(t, head) != "" {
				t.Error("HEAD: a body was sent")
			}
		})
	}
}

// A browser (Accept: text/html) that asks for an address the app does not
// have gets the app, which shows its friendly page; everything else keeps the
// plain 404 of TestStaticFiles.
func TestStaticMissingPageForBrowsers(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	browser := header("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")

	redirects := map[string]string{
		"/tree/I28/":           "/tree/I28",
		"/person/I12/?lang=en": "/person/I12?lang=en",
	}
	for from, to := range redirects {
		resp := do(t, h, http.MethodGet, from, browser)
		if resp.StatusCode != http.StatusPermanentRedirect || resp.Header.Get("Location") != to {
			t.Errorf("%s: status %d Location %q, want 308 %q", from, resp.StatusCode, resp.Header.Get("Location"), to)
		}
		checkSecurityHeaders(t, resp)
	}

	// Doubled slashes are cleaned up before this handler sees them; wherever
	// such a request is sent, it is a path of this site, never "//host".
	for _, p := range []string{"//evil.example/", "/a//b/", "/tree//I28/"} {
		resp := do(t, h, http.MethodGet, p, browser)
		if loc := resp.Header.Get("Location"); loc != "" && (!strings.HasPrefix(loc, "/") || strings.HasPrefix(loc, "//") || strings.Contains(loc, `\`)) {
			t.Errorf("%s: Location %q leaves the site", p, loc)
		}
	}

	// The app shell with 404: a dot in the last part and dotfiles.
	for _, p := range []string{"/person/I28.", "/nope.png", "/.env", "/wp-login.php", "/.git/"} {
		resp := do(t, h, http.MethodGet, p, browser)
		text := body(t, resp)
		if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(text, "<!doctype html>") {
			t.Errorf("%s: status %d body %.30q, want 404 with the app", p, resp.StatusCode, text)
		}
		if loc := resp.Header.Get("Location"); loc != "" {
			t.Errorf("%s: Location %q, want none", p, loc)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control %q", p, got)
		}
		if resp.Header.Get("ETag") != "" {
			t.Errorf("%s: an ETag on a 404", p)
		}
		checkSecurityHeaders(t, resp)
	}

	// Never a page for a missing asset or under /api, whatever Accept says.
	for _, p := range []string{"/assets/index-OLDHASH1.js", "/assets/", "/assets/x/"} {
		resp := do(t, h, http.MethodGet, p, browser)
		if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
			t.Errorf("%s: status %d type %q, want a plain 404", p, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	resp := do(t, h, http.MethodGet, "/api/nope/", browser)
	if resp.StatusCode != http.StatusNotFound || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Errorf("/api/nope/: status %d type %q, want the JSON 404", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestStaticConditionalAndMethods(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	first := do(t, h, http.MethodGet, "/favicon.svg")
	etag := first.Header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	again := do(t, h, http.MethodGet, "/favicon.svg", header("If-None-Match", etag))
	if again.StatusCode != http.StatusNotModified || body(t, again) != "" {
		t.Errorf("If-None-Match: status %d, want 304 without a body", again.StatusCode)
	}
	checkSecurityHeaders(t, again)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
		for _, p := range []string{"/", "/assets/index-B7dQp_2k.js", "/person/I1"} {
			resp := do(t, h, method, p)
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: status %d, want 405", method, p, resp.StatusCode)
			}
			if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
				t.Errorf("%s %s: Allow = %q", method, p, allow)
			}
			checkSecurityHeaders(t, resp)
		}
	}

	// Path tricks never reach a file outside the build.
	for _, p := range []string{"/../etc/passwd", "/assets/../../etc/passwd", "/assets/..%2f..%2fetc/passwd", "//etc/passwd"} {
		req := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/", nil)
		req.URL.Path = p
		req.Host = testHost
		req.Header.Set(ProxySecretHeader, testSecret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK && !strings.HasPrefix(rec.Body.String(), "<!doctype html>") {
			t.Errorf("%s: served %q", p, rec.Body.String())
		}
	}
}

func TestLoadStaticRejectsBadBuilds(t *testing.T) {
	if _, err := loadStatic(fstest.MapFS{".placeholder": {Data: []byte("x")}}); err == nil {
		t.Error("a build without index.html must be rejected")
	}
	withMap := testWeb()
	withMap["assets/index-B7dQp_2k.js.map"] = &fstest.MapFile{Data: []byte("{}")}
	if _, err := loadStatic(withMap); err == nil || !strings.Contains(err.Error(), ".map") {
		t.Errorf("a source map in the build must be rejected, got %v", err)
	}
	withExe := testWeb()
	withExe["tool.exe"] = &fstest.MapFile{Data: []byte("MZ")}
	if _, err := loadStatic(withExe); err == nil {
		t.Error("an unknown file type must be rejected")
	}
	// assets/ is served "immutable" for a year, so a file there whose name
	// has no content hash (something copied in from web/public) would be
	// stuck in the family's browsers. Such a build is refused outright.
	for _, name := range []string{
		"assets/logo.svg",
		"assets/family-background.png",
		"assets/noto-serif-latin-ext.woff2",
		"assets/app-icon-192x192.png",
		"assets/fonts/noto-serif.woff2",
		"assets/index-B7dQp_2k.min.js",
	} {
		withPlain := testWeb()
		withPlain[name] = &fstest.MapFile{Data: []byte("x")}
		if _, err := loadStatic(withPlain); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s (no content hash) under assets/ must be rejected, got %v", name, err)
		}
	}
	// The same names outside assets/ are fine and are revalidated.
	outside := testWeb()
	outside["icons/app-icon-192x192.png"] = &fstest.MapFile{Data: []byte("x")}
	outside["family-background.png"] = &fstest.MapFile{Data: []byte("x")}
	st, err := loadStatic(outside)
	if err != nil {
		t.Fatalf("hyphenated names outside assets/: %v", err)
	}
	for _, name := range []string{"icons/app-icon-192x192.png", "family-background.png"} {
		if got := st.files[name].cache; got != cacheRevalidate {
			t.Errorf("%s: Cache-Control %q, want %q", name, got, cacheRevalidate)
		}
	}
}

func TestHashedNameMatchesOnlyVitesShape(t *testing.T) {
	for name, want := range map[string]bool{
		"assets/index-B7dQp_2k.js":               true,
		"assets/index-Dx3kP9aa.css":              true,
		"assets/noto-serif-latin-h7HSLSXN.woff2": true,
		"assets/img/portrait-Cg9aGPsu.jpg":       true,
		"assets/a-b-c--_-_-_-_.svg":              true, // dashes and underscores are hash characters too
		"assets/logo.svg":                        false,
		"assets/family-background.png":           false,
		"assets/noto-serif-latin-ext.woff2":      false,
		"assets/app-icon-192x192.png":            false,
		"assets/index-B7dQp_2k.js.map":           false,
		"assets/index-B7dQp_2k":                  false,
		"assets/index-B7dQp_2.js":                false, // seven characters
		"assets/B7dQp_2k.js":                     false, // no dash before the hash
		"index-B7dQp_2k.js":                      false, // not under assets/
		"other/assets/index-B7dQp_2k.js":         false,
	} {
		if got := hashedName.MatchString(name); got != want {
			t.Errorf("hashedName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestPathIsPlain(t *testing.T) {
	for target, want := range map[string]bool{
		"/":                      true,
		"/person/I12":            true,
		"/a%20b":                 true,
		"/szem%C3%A9ly":          true,
		"/szem%c3%a9ly":          true,
		"/O'Brien":               true,
		"/x%41":                  true,
		"/a%2fb":                 false,
		"/a%2Fb":                 false,
		"/a%5cb":                 false,
		"/a%5Cb":                 false,
		"/a%00":                  false,
		"/a%1f":                  false,
		"/a%7F":                  false,
		"/a%0d%0ab":              false,
		"/%2e%2e%2f%2e%2e%2fetc": false,
		"/a%252fb":               true, // a literal "%2f" in the name, decoded once only
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if got := pathIsPlain(req.URL); got != want {
			t.Errorf("pathIsPlain(%q) = %v, want %v (Path %q, RawPath %q)", target, got, want, req.URL.Path, req.URL.RawPath)
		}
	}
	// A literal backslash, however it got into the decoded path.
	if pathIsPlain(&url.URL{Path: `/a\b`}) {
		t.Error("a path with a literal backslash passed")
	}
}

// The checks in front of the mux run before the path check, so an odd path
// tells a caller without the secret nothing.
func TestOddPathsAreCheckedAfterSecretAndHost(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	if resp := do(t, h, http.MethodGet, "/api%2fx", noSecret); resp.StatusCode != http.StatusForbidden {
		t.Errorf("no secret: status %d, want 403", resp.StatusCode)
	}
	if resp := do(t, h, http.MethodGet, "/api%2fx", host("evil.example")); resp.StatusCode != http.StatusMisdirectedRequest {
		t.Errorf("wrong host: status %d, want 421", resp.StatusCode)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		resp := do(t, h, method, "/api%2fx")
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s /api%%2fx: status %d, want 404", method, resp.StatusCode)
		}
		checkSecurityHeaders(t, resp)
	}
}

func TestNewValidatesOptions(t *testing.T) {
	good := Options{Config: testConfig(), Web: testWeb()}
	if _, err := New(good); err != nil {
		t.Fatalf("good options: %v", err)
	}
	noSecret := good
	noSecret.Config.ProxySecret = ""
	noHosts := good
	noHosts.Config.Hosts = nil
	noWeb := good
	noWeb.Web = nil
	emptyWeb := good
	emptyWeb.Web = fstest.MapFS{}
	for name, o := range map[string]Options{"no secret": noSecret, "no hosts": noHosts, "no web": noWeb, "empty web": emptyWeb} {
		if _, err := New(o); err == nil {
			t.Errorf("%s: want an error", name)
		} else if strings.Contains(err.Error(), testSecret) {
			t.Errorf("%s: error leaks the secret", name)
		}
	}
}

func TestPanicBecomesPlain500(t *testing.T) {
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	h := securityHeaders(recoverPanics(log, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom with internal detail")
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/people/Kovacs", nil))
	resp := rec.Result()
	text := body(t, resp)
	if resp.StatusCode != http.StatusInternalServerError || text != "internal server error\n" {
		t.Errorf("got %d %q", resp.StatusCode, text)
	}
	checkSecurityHeaders(t, resp)
	if !strings.Contains(logs.String(), "boom with internal detail") {
		t.Error("panic was not logged")
	}
	if strings.Contains(logs.String(), "Kovacs") {
		t.Error("the request path must not be logged")
	}
}

// startServer runs srv on a loopback port and returns its address, a cancel
// function standing in for SIGTERM, and the channel carrying Serve's result.
func startServer(t *testing.T, srv *Server, grace time.Duration) (addr string, stop context.CancelFunc, done <-chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan error, 1)
	go func() { ch <- srv.serve(ctx, ln, grace) }()
	t.Cleanup(cancel)
	return ln.Addr().String(), cancel, ch
}

func TestProbeAgainstRealListener(t *testing.T) {
	var mu sync.Mutex
	var fail error
	srv, _ := newTestServer(t, Check{Name: "toggle", Fn: func() error {
		mu.Lock()
		defer mu.Unlock()
		return fail
	}})
	addr, stop, done := startServer(t, srv, time.Second)

	cfg := testConfig()
	cfg.Listen = addr
	ctx := context.Background()
	if err := Probe(ctx, cfg); err != nil {
		t.Errorf("healthy server: %v", err)
	}

	wrong := cfg
	wrong.ProxySecret = config.Secret(strings.Repeat("0", 64))
	err := Probe(ctx, wrong)
	if err == nil {
		t.Error("wrong secret: want an error")
	} else if strings.Contains(err.Error(), strings.Repeat("0", 64)) {
		t.Errorf("error leaks the secret: %v", err)
	}

	badHost := cfg
	badHost.Hosts = []string{"other.example"}
	if err := Probe(ctx, badHost); err == nil {
		t.Error("host not on the allow-list: want an error")
	}

	mu.Lock()
	fail = errors.New("down")
	mu.Unlock()
	if err := Probe(ctx, cfg); err == nil {
		t.Error("unhealthy server: want an error")
	}

	stop()
	if err := <-done; err != nil {
		t.Errorf("Serve returned %v after a clean shutdown", err)
	}
	if err := Probe(ctx, cfg); err == nil {
		t.Error("stopped server: want an error")
	} else if strings.Contains(err.Error(), testSecret) {
		t.Errorf("error leaks the secret: %v", err)
	}
}

func TestGracefulShutdownLetsRequestsFinish(t *testing.T) {
	srv, _ := newTestServer(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	// Replace the chain with a slow handler; the shutdown logic is the same.
	srv.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = io.WriteString(w, "finished")
	})
	addr, stop, done := startServer(t, srv, 5*time.Second)

	type result struct {
		body string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/slow")
		if err != nil {
			got <- result{err: err}
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		got <- result{body: string(b), err: err}
	}()

	<-entered
	stop() // "SIGTERM" while the request is in flight
	select {
	case err := <-done:
		t.Fatalf("Serve returned (%v) before the in-flight request finished", err)
	case <-time.After(150 * time.Millisecond):
	}
	// New connections are refused while draining.
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		t.Error("listener still accepts connections during shutdown")
	}
	close(release)
	res := <-got
	if res.err != nil || res.body != "finished" {
		t.Errorf("in-flight request: body %q, err %v", res.body, res.err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the request finished")
	}
}

func TestShutdownGivesUpAfterGracePeriod(t *testing.T) {
	srv, _ := newTestServer(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	finished := make(chan struct{})
	srv.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
			// Cut off: what it does on the way out (an audit entry) happens
			// before Serve returns.
			time.Sleep(50 * time.Millisecond)
			close(finished)
		}
	})
	addr, stop, done := startServer(t, srv, 200*time.Millisecond)
	go func() {
		resp, err := http.Get("http://" + addr + "/stuck")
		if err == nil {
			resp.Body.Close()
		}
	}()
	<-entered
	start := time.Now()
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("a grace period that ran out is a normal stop: %v", err)
		}
		select {
		case <-finished:
		default:
			t.Error("Serve returned before the cut-off handler had finished")
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("shutdown took %v, grace was 200ms", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the grace period")
	}
}

func TestShutdownTimeoutFitsComposeGracePeriod(t *testing.T) {
	// compose.yaml: stop_grace_period: 20s. Keep a margin for process exit.
	if ShutdownTimeout+handlerWait > 17*time.Second {
		t.Errorf("ShutdownTimeout %v leaves no margin inside the 20s stop_grace_period", ShutdownTimeout)
	}
}

// rawRequest writes request bytes to a real listener and returns the status
// line and the whole response, for requests net/http would otherwise answer
// itself or that http.Client cannot send.
func rawRequest(t *testing.T, addr, request string) (statusLine, response string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(conn)
	response = string(raw)
	statusLine, _, _ = strings.Cut(response, "\r\n")
	return statusLine, response
}

func TestNothingBypassesTheChecksOnARealConnection(t *testing.T) {
	srv, _ := newTestServer(t)
	addr, _, _ := startServer(t, srv, time.Second)

	// "OPTIONS *" is normally answered by net/http itself with 200.
	status, resp := rawRequest(t, addr, "OPTIONS * HTTP/1.1\r\nHost: "+testHost+"\r\nConnection: close\r\n\r\n")
	if !strings.Contains(status, " 403 ") {
		t.Errorf("OPTIONS * without the secret: %q, want 403", status)
	}
	if !strings.Contains(resp, "Content-Security-Policy: default-src 'none'") {
		t.Error("OPTIONS * response lacks the security headers")
	}
	status, _ = rawRequest(t, addr, "OPTIONS * HTTP/1.1\r\nHost: "+testHost+"\r\n"+ProxySecretHeader+": "+testSecret+"\r\nConnection: close\r\n\r\n")
	if strings.Contains(status, " 200 ") {
		t.Errorf("OPTIONS * with the secret: %q, want an error status", status)
	}

	// Header names are case-insensitive, as nginx may send them in any case.
	status, _ = rawRequest(t, addr, "GET /healthz HTTP/1.1\r\nhost: "+testHost+"\r\nx-ft-proxy-secret: "+testSecret+"\r\nConnection: close\r\n\r\n")
	if !strings.Contains(status, " 200 ") {
		t.Errorf("lower-case header names: %q, want 200", status)
	}

	// HTTP/1.0 without a Host header cannot pass the host check.
	status, _ = rawRequest(t, addr, "GET / HTTP/1.0\r\n"+ProxySecretHeader+": "+testSecret+"\r\n\r\n")
	if !strings.Contains(status, " 421 ") {
		t.Errorf("no Host header: %q, want 421", status)
	}

	// An absolute-form request target overrides the Host header in net/http;
	// the allow-list applies to whichever name wins.
	status, _ = rawRequest(t, addr, "GET http://evil.example/ HTTP/1.1\r\nHost: "+testHost+"\r\n"+ProxySecretHeader+": "+testSecret+"\r\nConnection: close\r\n\r\n")
	if !strings.Contains(status, " 421 ") {
		t.Errorf("absolute-form target for another host: %q, want 421", status)
	}

	// A HEAD request for a missing file gets a status and no body.
	_, resp = rawRequest(t, addr, "HEAD /nope.png HTTP/1.1\r\nHost: "+testHost+"\r\n"+ProxySecretHeader+": "+testSecret+"\r\nConnection: close\r\n\r\n")
	if head, bodyText, _ := strings.Cut(resp, "\r\n\r\n"); !strings.Contains(head, " 404 ") || bodyText != "" {
		t.Errorf("HEAD /nope.png: %q", resp)
	}
}

// Verification, auth matrix: "direct curl 127.0.0.1:8787/api/… → 403". A
// client on the host that talks to the published port itself sends the
// address as Host and no proxy secret: refused before any route, for the
// API, its POSTs and a session cookie alike.
func TestDirectToPortIsForbidden(t *testing.T) {
	srv, _ := newTestServer(t)
	addr, _, _ := startServer(t, srv, time.Second)
	for _, req := range []string{
		"GET /api/tree HTTP/1.1\r\nHost: 127.0.0.1:8787\r\nConnection: close\r\n\r\n",
		"GET /api/admin/status HTTP/1.1\r\nHost: 127.0.0.1:8787\r\nCookie: __Host-ft_session=x\r\nConnection: close\r\n\r\n",
		"POST /api/undo HTTP/1.1\r\nHost: 127.0.0.1:8787\r\nContent-Type: application/json\r\nX-FT-Request: 1\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}",
		"GET /api/tree HTTP/1.1\r\nHost: " + testHost + "\r\nConnection: close\r\n\r\n",
		"GET /healthz HTTP/1.1\r\nHost: localhost:8787\r\nConnection: close\r\n\r\n",
	} {
		status, resp := rawRequest(t, addr, req)
		if !strings.Contains(status, " 403 ") {
			t.Errorf("%q: %q, want 403", strings.SplitN(req, "\r\n", 2)[0], status)
		}
		if _, text, _ := strings.Cut(resp, "\r\n\r\n"); !strings.HasSuffix(text, "forbidden\n") {
			t.Errorf("%q: body %q", strings.SplitN(req, "\r\n", 2)[0], text)
		}
	}
}

// nginx is the only client. It forwards at most a request line and header
// fields that fit its large_client_header_buffers (4 x 8 kB by default, one
// line per buffer) and adds a handful of short headers of its own. All of
// that must fit under this server's limit, because above the limit net/http
// answers by itself: a bare 431 without the security headers (the known limit
// described in server.go). So the limit may be raised but never lowered
// below what nginx sends.
func TestHeaderLimitIsAboveWhatNginxForwards(t *testing.T) {
	srv, _ := newTestServer(t)
	addr, _, _ := startServer(t, srv, time.Second)

	big := func(n int) string { return strings.Repeat("a", n) }
	// What nginx adds or rewrites (deploy/nginx/snippets/familytree-proxy.conf).
	fromNginx := "Host: " + testHost + "\r\n" +
		ProxySecretHeader + ": " + testSecret + "\r\n" +
		"X-Real-IP: 2001:db8:ffff:ffff:ffff:ffff:ffff:ffff\r\n" +
		"X-Forwarded-For: 2001:db8:ffff:ffff:ffff:ffff:ffff:ffff\r\n" +
		"X-Forwarded-Proto: https\r\n" +
		"Connection: close\r\n"
	// The most a client can get through nginx: an 8 kB request line and
	// three 8 kB header lines, plus the 1 kB first buffer.
	const line = 8192
	req := "GET /" + big(line-len("GET / HTTP/1.1\r\n")) + " HTTP/1.1\r\n" + fromNginx
	for _, name := range []string{"Cookie", "User-Agent", "Accept-Language"} {
		req += name + ": " + big(line-len(name)-len(": \r\n")) + "\r\n"
	}
	req += "Accept: " + big(1024-len("Accept: \r\n")) + "\r\n\r\n"
	if len(req) < 4*line+1024 {
		t.Fatalf("test request is only %d bytes", len(req))
	}
	status, resp := rawRequest(t, addr, req)
	if !strings.Contains(status, " 200 ") {
		t.Errorf("%d bytes of request line and headers (nginx's maximum): %q, want 200", len(req), status)
	}
	if !strings.Contains(resp, "Content-Security-Policy: default-src 'none'") {
		t.Error("response lacks the security headers")
	}

	// Far above the limit net/http refuses by itself. Nothing of the request
	// may come back, whatever else that bare answer lacks.
	req = "GET / HTTP/1.1\r\n" + fromNginx + "X-Big: " + big(64<<10) + "\r\n\r\n"
	status, resp = rawRequest(t, addr, req)
	if !strings.Contains(status, " 431 ") {
		t.Errorf("64 kB header: %q, want 431", status)
	}
	if strings.Contains(resp, testSecret) || strings.Contains(resp, "aaaa") {
		t.Errorf("the 431 answer echoes the request: %.200q", resp)
	}
}
