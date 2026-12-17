package httpd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"familytree/internal/auth"
	"familytree/internal/backup"
	"familytree/internal/media"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// The tests of the API run the whole handler chain (proxy secret, host,
// CSRF, sessions, roles) against real services on a data folder of their
// own, with a clock the test sets. People and accounts are invented.

const (
	fixtureDir = "../../testdata/fixtures/"

	// Passwords that pass auth.CheckPassword.
	adminPassword = "lila tehén repül az égen"
	otherPassword = "zöld macska úszik a tóban"

	uaWindows = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"
	uaPixel   = "Mozilla/5.0 (Linux; Android 16; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Mobile Safari/537.36"
	uaIPhone  = "Mozilla/5.0 (iPhone; CPU iPhone OS 26_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.1 Mobile/15E148 Safari/604.1"

	// The home person of the small fixture and what is around her.
	homePerson = "I28"

	day = 24 * time.Hour
)

var apiStart = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// apiEnv is a server with its services on a temporary data folder.
type apiEnv struct {
	t      *testing.T
	dir    string
	clock  *testClock
	store  *store.Store
	auth   *auth.Service
	tree   *tree.Service
	media  *media.Library
	backup *backup.Service
	srv    *Server
	logs   *syncBuffer
	// ips gives every client an address of its own.
	ips int
}

type envOptions struct {
	// limits are the budgets of the auth service's rate limiters.
	limits auth.Limits
	// treeGed, when set, is written to tree.ged before the services open.
	treeGed string
	// fixture imports testdata/fixtures/<fixture>.ged as the tree.
	fixture string
	// authState, when set, is written to state/auth.json before the
	// services open.
	authState string
}

func newAPIEnv(t *testing.T, opt envOptions) *apiEnv {
	t.Helper()
	e := &apiEnv{t: t, dir: filepath.Join(t.TempDir(), "data"), clock: &testClock{t: apiStart}, logs: &syncBuffer{}}
	log := slog.New(slog.NewTextHandler(e.logs, nil))
	if opt.treeGed != "" {
		if err := os.MkdirAll(e.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(e.dir, tree.TreeFile), []byte(opt.treeGed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if opt.authState != "" {
		file := filepath.Join(e.dir, filepath.FromSlash(auth.StateFile))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(opt.authState), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if e.store, err = store.Open(e.dir, store.Options{MinFree: -1}); err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = e.store.Close() })
	e.auth, err = auth.Open(e.store, auth.Options{
		Now:    e.clock.Now,
		Argon2: auth.Argon2Params{Time: 1, MemoryKiB: 16, Threads: 1},
		Logger: log,
		Limits: opt.limits,
	})
	if err != nil {
		t.Fatalf("open auth: %v", err)
	}
	t.Cleanup(func() { _ = e.auth.Close() })
	// The photo pipeline, with this test binary as its decode child; it
	// checks the photos of an imported ZIP, as in the server.
	if e.media, err = media.New(e.store, media.Options{Child: testChild(), Logger: log}); err != nil {
		t.Fatalf("open media: %v", err)
	}
	if e.tree, err = tree.Open(e.store, tree.ServiceOptions{Now: e.clock.Now, Logger: log, CheckMedia: e.media.CheckImported}); err != nil {
		t.Fatalf("open tree: %v", err)
	}
	t.Cleanup(func() { _ = e.tree.Close() })
	if opt.fixture != "" {
		raw, err := os.ReadFile(fixtureDir + opt.fixture + ".ged")
		if err != nil {
			t.Fatal(err)
		}
		plan, err := e.tree.AnalyzeImport("cli", opt.fixture+".ged", bytes.NewReader(raw), tree.ImportOptions{})
		if err != nil {
			t.Fatalf("analyse fixture: %v", err)
		}
		if _, err := e.tree.CommitImport("cli", plan.Token); err != nil {
			t.Fatalf("import fixture: %v", err)
		}
	}
	if e.backup, err = backup.Open(backup.Options{Store: e.store, Tree: e.tree, Auth: e.auth, Version: "test", Now: e.clock.Now, Logger: log}); err != nil {
		t.Fatalf("open backup: %v", err)
	}
	e.srv, err = New(Options{
		Config: testConfig(),
		Web:    testWeb(),
		Logger: log,
		Auth:   e.auth,
		Tree:   e.tree,
		Media:  e.media,
		Store:  e.store,
		Backup: e.backup,
		Now:    e.clock.Now,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return e
}

// client is one browser: a cookie jar for the session cookie, a User-Agent
// and an address.
type client struct {
	e      *apiEnv
	cookie string
	ua     string
	ip     string
	// account is the id of the account the browser is signed in to.
	account string
}

func (e *apiEnv) browser(ua string) *client {
	e.ips++
	return &client{e: e, ua: ua, ip: fmt.Sprintf("203.0.113.%d", e.ips)}
}

// reply is a response of the API.
type reply struct {
	t      *testing.T
	what   string
	status int
	header http.Header
	raw    string
	// setCookie is the session cookie the response set, nil for none.
	setCookie *http.Cookie
}

// call sends a request the way the application's page would, through nginx.
// body nil means none (a GET); anything else is sent as JSON, a string as
// it is.
func (c *client) call(method, target string, body any, opts ...reqOpt) *reply {
	c.e.t.Helper()
	var rd io.Reader
	var size int64
	if body != nil {
		var data []byte
		switch v := body.(type) {
		case string:
			data = []byte(v)
		case []byte:
			data = v
		default:
			var err error
			if data, err = json.Marshal(v); err != nil {
				c.e.t.Fatal(err)
			}
		}
		rd, size = bytes.NewReader(data), int64(len(data))
	}
	req := httptest.NewRequest(method, target, rd)
	req.ContentLength = size
	req.Host = testHost
	req.Header.Set(ProxySecretHeader, testSecret)
	req.Header.Set(RealIPHeader, c.ip)
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if method != http.MethodGet && method != http.MethodHead {
		fromApp(req)
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: c.cookie})
	}
	for _, o := range opts {
		o(req)
	}
	// (The middleware takes the secret off the request once it has checked
	// it, so this is looked at before.)
	viaNginx := req.Header.Get(ProxySecretHeader) == testSecret && testConfig().HostAllowed(req.Host)
	rec := httptest.NewRecorder()
	c.e.srv.Handler().ServeHTTP(rec, req)
	resp := rec.Result()
	raw, _ := io.ReadAll(resp.Body)
	r := &reply{t: c.e.t, what: method + " " + target, status: resp.StatusCode, header: resp.Header, raw: string(raw)}

	// What holds for every answer of the API.
	if resp.Header.Get(ProxySecretHeader) != "" || strings.Contains(r.raw, testSecret) {
		c.e.t.Errorf("%s: the proxy secret is in the response", r.what)
	}
	if hsts := resp.Header.Get("Strict-Transport-Security"); hsts != "" {
		c.e.t.Errorf("%s: the application sent its own HSTS header %q; that is nginx's", r.what, hsts)
	}
	// A photo and a download are the answers under /api that are not JSON
	// (docs/API.md, "Photos", "Export"): checked by their own tests.
	photo := isFileRoute(req.URL.Path) && (method == http.MethodGet || method == http.MethodHead) &&
		(resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusNotModified)
	if viaNginx && strings.HasPrefix(req.URL.Path, "/api/") && !photo {
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			c.e.t.Errorf("%s: Cache-Control %q, want no-store", r.what, cc)
		}
		if ct := resp.Header.Get("Content-Type"); resp.StatusCode != http.StatusNotModified && ct != "application/json" {
			c.e.t.Errorf("%s: status %d Content-Type %q, want application/json", r.what, resp.StatusCode, ct)
		}
		if resp.StatusCode != http.StatusNotModified && method != http.MethodHead && !json.Valid(raw) {
			c.e.t.Errorf("%s: status %d, body is not JSON: %.120q", r.what, resp.StatusCode, r.raw)
		}
	}
	for _, ck := range resp.Cookies() {
		if ck.Name != SessionCookie {
			c.e.t.Errorf("%s: unexpected cookie %q", r.what, ck.Name)
			continue
		}
		if r.setCookie != nil {
			c.e.t.Errorf("%s: the session cookie is set twice in one response", r.what)
		}
		r.setCookie = ck
		if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.Domain != "" {
			c.e.t.Errorf("%s: session cookie attributes: %s", r.what, ck.String())
		}
		if ck.MaxAge < 0 || ck.Value == "" {
			c.cookie = ""
		} else {
			if ck.MaxAge == 0 || ck.MaxAge > int(auth.SessionIdle/time.Second) {
				c.e.t.Errorf("%s: session cookie Max-Age %d, want 1..180 days", r.what, ck.MaxAge)
			}
			c.cookie = ck.Value
		}
	}
	return r
}

// raw sends a POST the way call does and returns only the status: for
// requests made from several goroutines at once (it checks nothing and
// leaves the cookie jar alone).
func (c *client) raw(method, target string, body any) int {
	data, err := json.Marshal(body)
	if err != nil {
		return -1
	}
	req := httptest.NewRequest(method, target, bytes.NewReader(data))
	req.Host = testHost
	req.Header.Set(ProxySecretHeader, testSecret)
	req.Header.Set(RealIPHeader, c.ip)
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	fromApp(req)
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: c.cookie})
	rec := httptest.NewRecorder()
	c.e.srv.Handler().ServeHTTP(rec, req)
	return rec.Code
}

// isFileRoute: the routes whose success is a file, not JSON.
func isFileRoute(p string) bool {
	return strings.HasPrefix(p, "/api/media/") || p == "/api/admin/export" ||
		strings.HasPrefix(p, "/api/admin/snapshots/") || strings.HasPrefix(p, "/api/admin/trash/")
}

func (c *client) get(target string, opts ...reqOpt) *reply {
	c.e.t.Helper()
	return c.call(http.MethodGet, target, nil, opts...)
}

func (c *client) post(target string, body any, opts ...reqOpt) *reply {
	c.e.t.Helper()
	if body == nil {
		body = "{}"
	}
	return c.call(http.MethodPost, target, body, opts...)
}

// ok fails the test unless the status is 200, and returns the reply.
func (r *reply) ok() *reply {
	r.t.Helper()
	if r.status != http.StatusOK {
		r.t.Fatalf("%s: status %d %s, want 200", r.what, r.status, strings.TrimSpace(r.raw))
	}
	return r
}

// into decodes the body.
func (r *reply) into(v any) *reply {
	r.t.Helper()
	if err := json.Unmarshal([]byte(r.raw), v); err != nil {
		r.t.Fatalf("%s: status %d, body %.200q: %v", r.what, r.status, r.raw, err)
	}
	return r
}

// obj returns the body as a JSON object.
func (r *reply) obj() map[string]any {
	r.t.Helper()
	var m map[string]any
	r.into(&m)
	return m
}

// errCode returns the code of an API error and its other fields.
func (r *reply) errCode() (string, map[string]any) {
	r.t.Helper()
	var doc struct {
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal([]byte(r.raw), &doc); err != nil || doc.Error == nil {
		return "", nil
	}
	code, _ := doc.Error["code"].(string)
	return code, doc.Error
}

// refused fails the test unless the reply is the API error with this
// status and code.
func (r *reply) refused(status int, code string) *reply {
	r.t.Helper()
	got, _ := r.errCode()
	if r.status != status || got != code {
		r.t.Errorf("%s: %d %s, want %d %s", r.what, r.status, strings.TrimSpace(r.raw), status, code)
	}
	return r
}

// --- people of the tests ---------------------------------------------------------

// bootstrap makes the first administrator the way the command line does and
// returns the token of their invite.
func (e *apiEnv) bootstrap(name string) (account, token string) {
	e.t.Helper()
	acc, inv, err := e.auth.Bootstrap(auth.NewAccount{Name: name})
	if err != nil {
		e.t.Fatalf("bootstrap: %v", err)
	}
	return acc.ID, inv.Token
}

// join presses the join button in a new browser and expects to be let in.
func (e *apiEnv) join(token, ua string) *client {
	e.t.Helper()
	c := e.browser(ua)
	var out joinJSON
	r := c.post("/api/join", map[string]string{"token": token}).ok().into(&out)
	if out.Outcome != "ok" || out.Me == nil || r.setCookie == nil || c.cookie == "" {
		e.t.Fatalf("join: %s (cookie set: %v)", r.raw, r.setCookie != nil)
	}
	c.account = out.Me.Account.ID
	return c
}

// firstAdmin bootstraps the site: an administrator who has joined and set
// the admin password, so the admin window of the returned browser is open.
func (e *apiEnv) firstAdmin() *client {
	e.t.Helper()
	_, token := e.bootstrap("Kovács Géza")
	c := e.join(token, uaWindows)
	c.post("/api/admin/stepup/password", map[string]string{"new": adminPassword}).ok()
	return c
}

// tokenOf cuts the token out of an invite link and checks the link.
func (e *apiEnv) tokenOf(link string) string {
	e.t.Helper()
	token, ok := strings.CutPrefix(link, "https://"+testHost+"/join#")
	if !ok || len(token) != 43 {
		e.t.Fatalf("invite link %q is not https://%s/join#<token>", link, testHost)
	}
	return token
}

// invite creates an account as the administrator and returns its id and
// the token of its invite.
func (e *apiEnv) invite(admin *client, name string, role auth.Role) (account, token string) {
	e.t.Helper()
	var out invitedJSON
	admin.post("/api/admin/accounts", map[string]string{"name": name, "role": string(role)}).ok().into(&out)
	return out.Account.ID, e.tokenOf(out.Invite.Link)
}

// member creates an account and signs a browser in to it.
func (e *apiEnv) member(admin *client, name string, role auth.Role, ua string) *client {
	e.t.Helper()
	_, token := e.invite(admin, name, role)
	return e.join(token, ua)
}

// rev is the revision of the tree.
func (e *apiEnv) rev() int64 { return e.tree.Rev() }

// auditEvents returns the audit log, oldest first.
func (e *apiEnv) audit() []auth.AuditEntry {
	e.t.Helper()
	entries, err := e.auth.AuditLog(auth.AuditQuery{Limit: 1000})
	if err != nil {
		e.t.Fatal(err)
	}
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	return entries
}

// audited reports whether the audit log has an entry for the event with
// the detail (key and value in turn).
func (e *apiEnv) audited(event, outcome string, kv ...string) bool {
	e.t.Helper()
next:
	for _, en := range e.audit() {
		if en.Event != event || en.Outcome != outcome {
			continue
		}
		for i := 0; i+1 < len(kv); i += 2 {
			if en.Detail[kv[i]] != kv[i+1] {
				continue next
			}
		}
		return true
	}
	return false
}

// dataFiles returns the content of every file under the data folder, for
// the checks that something is in no file.
func (e *apiEnv) dataFiles() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	err := filepath.Walk(e.dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(e.dir, p)
		out[rel] = string(b)
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}
