package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"familytree/internal/config"
	"familytree/internal/httpd"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// controlSocket returns a path for a control socket in a new, short folder
// (a unix socket path holds about a hundred bytes; t.TempDir can be longer).
// The server creates the last folder itself.
func controlSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ftc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "familytree", "control.sock")
}

// cli runs "familytree <args>" the way "docker compose exec" does: in the
// environment of the server's container.
func (i *instance) cli(args ...string) (code int, stdout, stderr string) {
	i.t.Helper()
	return cliWith(i.cfg.ControlSocket, args...)
}

func cliWith(socket string, args ...string) (code int, stdout, stderr string) {
	env := map[string]string{config.EnvControlSocket: socket}
	var out, errOut bytes.Buffer
	code = run(args, func(k string) string { return env[k] }, &out, &errOut)
	return code, out.String(), errOut.String()
}

var (
	linkLine  = regexp.MustCompile(`^https://csaladfa\.example\.org/join#([A-Za-z0-9_-]{43})\n$`)
	accountID = regexp.MustCompile(`\ba[0-9a-f]{10}\b`)
)

// link checks that standard output is the invite link and nothing else, and
// returns its token.
func link(t *testing.T, stdout string) string {
	t.Helper()
	m := linkLine.FindStringSubmatch(stdout)
	if m == nil {
		t.Fatalf("standard output is not exactly one https://csaladfa.example.org/join#<token> line: %q", stdout)
	}
	return m[1]
}

// browser is a device: it keeps the session cookie the server sets.
type browser struct {
	inst   *instance
	cookie *http.Cookie
}

// do sends a request the way the page would, through "nginx".
func (b *browser) do(method, path, body string) (int, map[string]any) {
	b.inst.t.Helper()
	req, err := http.NewRequest(method, "http://"+b.inst.cfg.LoopbackAddr()+path, strings.NewReader(body))
	if err != nil {
		b.inst.t.Fatal(err)
	}
	req.Host = b.inst.cfg.Hosts[0]
	req.Header.Set(httpd.ProxySecretHeader, b.inst.cfg.ProxySecret.Reveal())
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36")
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(httpd.RequestHeader, "1")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if b.cookie != nil {
		req.AddCookie(&http.Cookie{Name: b.cookie.Name, Value: b.cookie.Value})
	}
	client := &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		b.inst.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == httpd.SessionCookie {
			b.cookie = c
			if c.MaxAge < 0 || c.Value == "" {
				b.cookie = nil
			}
		}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		b.inst.t.Fatalf("%s %s: %d, not JSON: %.200s", method, path, resp.StatusCode, raw)
	}
	return resp.StatusCode, out
}

// join presses the join button with a token and returns the outcome and,
// when signed in, the account.
func (b *browser) join(token string) (outcome string, account map[string]any) {
	b.inst.t.Helper()
	status, out := b.do(http.MethodPost, "/api/join", `{"token":"`+token+`"}`)
	if status != http.StatusOK {
		b.inst.t.Fatalf("POST /api/join: %d %v", status, out)
	}
	outcome, _ = out["outcome"].(string)
	if me, ok := out["me"].(map[string]any); ok {
		account, _ = me["account"].(map[string]any)
	}
	return outcome, account
}

// dataHas reports whether a text is in any file of the data folder.
func dataHas(t *testing.T, dir, text string) (where string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(raw, []byte(text)) {
			where = path
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return where
}

func auditLog(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "logs", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The bootstrap of a new site: "admin invite" against the running server prints a
// link built from FT_PUBLIC_URL, and POST /api/join accepts it. A second
// run does not make a second first administrator.
func TestAdminInviteBootstrapsTheFirstAdministrator(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if !strings.Contains(inst.logs.String(), "control channel open") {
		t.Errorf("the log does not say that the control channel is open:\n%s", inst.logs)
	}

	code, stdout, stderr := inst.cli("admin", "list")
	if code != exitOK || stdout != "" || !strings.Contains(stderr, "no accounts yet") {
		t.Errorf("admin list on a new site: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if status, body := inst.api(http.MethodGet, "/api/public", ""); status != http.StatusOK || !strings.Contains(body, `"initialised":false`) {
		t.Fatalf("GET /api/public on a new site: %d %s", status, body)
	}

	code, stdout, stderr = inst.cli("admin", "invite", "--name", "Szabó Etelka")
	if code != exitOK {
		t.Fatalf("admin invite: exit %d\n%s", code, stderr)
	}
	first := link(t, stdout)
	id := accountID.FindString(stderr)
	if id == "" || !strings.Contains(stderr, "first administrator account has been created") || !strings.Contains(stderr, "Szabó Etelka") {
		t.Errorf("admin invite does not say what it did:\n%s", stderr)
	}
	if strings.Contains(stderr, first) {
		t.Errorf("the token is on standard error as well:\n%s", stderr)
	}
	if status, body := inst.api(http.MethodGet, "/api/public", ""); status != http.StatusOK || !strings.Contains(body, `"initialised":true`) {
		t.Errorf("GET /api/public after the bootstrap: %d %s", status, body)
	}

	// A second run: the same account, a new link, the old one dead.
	code, stdout, stderr = inst.cli("admin", "invite", "--name", "Bodnár Ottó", "--lang", "en")
	if code != exitOK {
		t.Fatalf("second admin invite: exit %d\n%s", code, stderr)
	}
	second := link(t, stdout)
	if second == first || accountID.FindString(stderr) != id || !strings.Contains(stderr, "A fresh sign-in link") ||
		!strings.Contains(stderr, "Szabó Etelka") || strings.Contains(stderr, "Bodnár") || !strings.Contains(stderr, "were ignored") {
		t.Errorf("the second admin invite:\n%s", stderr)
	}

	old := &browser{inst: inst}
	if outcome, _ := old.join(first); outcome != "expired" {
		t.Errorf("the replaced link: outcome %q, want expired", outcome)
	}
	pc := &browser{inst: inst}
	outcome, account := pc.join(second)
	if outcome != "ok" || account["id"] != id || account["role"] != "admin" || account["name"] != "Szabó Etelka" || account["lang"] != "hu" {
		t.Fatalf("POST /api/join with the link of admin invite: %q %v", outcome, account)
	}
	if pc.cookie == nil || !pc.cookie.Secure || !pc.cookie.HttpOnly {
		t.Fatalf("no session cookie after the join: %+v", pc.cookie)
	}
	status, me := pc.do(http.MethodGet, "/api/me", "")
	if status != http.StatusOK {
		t.Fatalf("GET /api/me as the new administrator: %d %v", status, me)
	}
	// The list of accounts is behind the admin password, which is not set
	// yet; that exactly one account exists is what "admin list" says below.
	if status, out := pc.do(http.MethodGet, "/api/admin/accounts", ""); status != http.StatusForbidden {
		t.Errorf("GET /api/admin/accounts without the admin window: %d %v, want 403", status, out)
	}

	code, stdout, stderr = inst.cli("admin", "list")
	if code != exitOK || !strings.Contains(stdout, id) || !strings.Contains(stdout, "Szabó Etelka") ||
		!strings.Contains(stdout, "not set") || len(strings.Split(strings.TrimSpace(stdout), "\n")) != 2 {
		t.Errorf("admin list: exit %d\n%s%s", code, stdout, stderr)
	}

	// The container's health check is not disturbed by any of this.
	if err := inst.healthy(); err != nil {
		t.Errorf("healthcheck: %v", err)
	}

	if code := inst.exit(); code != exitOK {
		t.Errorf("exit status %d\n%s", code, inst.logs)
	}
	// Stopping removes the socket, and a command then says what is wrong.
	if _, err := os.Lstat(inst.cfg.ControlSocket); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the control socket after the stop: %v, want it gone", err)
	}
	code, stdout, stderr = inst.cli("admin", "invite")
	if code != exitFailed || stdout != "" || !strings.Contains(stderr, "the server is not running here") ||
		!strings.Contains(stderr, "docker compose exec familytree /familytree admin invite") {
		t.Errorf("admin invite without a server: exit %d, stdout %q\n%s", code, stdout, stderr)
	}

	// Audited as the command line's doing; the tokens are nowhere on disk
	// and in no log, and the names are in no log.
	audit := auditLog(t, dir)
	for _, want := range []string{`"event":"bootstrap"`, `"event":"recovery-invite"`, `"actor":"cli"`, id} {
		if !strings.Contains(audit, want) {
			t.Errorf("the audit log has no %s:\n%s", want, audit)
		}
	}
	for _, tok := range []string{first, second} {
		if where := dataHas(t, dir, tok); where != "" {
			t.Errorf("a token is in %s", where)
		}
		if strings.Contains(inst.logs.String(), tok) {
			t.Error("a token is in the server log")
		}
	}
	for _, name := range []string{"Szabó", "Etelka", "Bodnár"} {
		if strings.Contains(inst.logs.String(), name) || strings.Contains(audit, name) {
			t.Errorf("the name %q is in a log", name)
		}
	}
}

// Many "admin invite" at once on a new site create one account.
func TestConcurrentAdminInvitesCreateOneAccount(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	const n = 8
	var wg sync.WaitGroup
	ids, outs := make([]string, n), make([]string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _, stderr := inst.cli("admin", "invite")
			if code != exitOK {
				t.Errorf("admin invite %d: exit %d\n%s", i, code, stderr)
			}
			ids[i], outs[i] = accountID.FindString(stderr), stderr
		}()
	}
	wg.Wait()
	created := 0
	for i := range n {
		if ids[i] == "" || ids[i] != ids[0] {
			t.Errorf("admin invite %d is about account %q, the first about %q", i, ids[i], ids[0])
		}
		if strings.Contains(outs[i], "first administrator account has been created") {
			created++
		}
	}
	if created != 1 {
		t.Errorf("%d of %d concurrent runs say they created the first administrator, want 1", created, n)
	}
	code, stdout, _ := inst.cli("admin", "list", "--all")
	if lines := strings.Split(strings.TrimSpace(stdout), "\n"); code != exitOK || len(lines) != 2 {
		t.Errorf("admin list --all after %d concurrent invites: exit %d\n%s", n, code, stdout)
	}
}

// Two administrators: the command asks which one; a forgotten password is
// removed together with the account's sessions.
func TestAdminCommandsWithTwoAdministrators(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	code, stdout, stderr := inst.cli("admin", "invite", "--name=Szabó Etelka")
	if code != exitOK {
		t.Fatalf("admin invite: exit %d\n%s", code, stderr)
	}
	firstID := accountID.FindString(stderr)
	pc := &browser{inst: inst}
	if outcome, _ := pc.join(link(t, stdout)); outcome != "ok" {
		t.Fatalf("join: %q", outcome)
	}
	// The first administrator sets the admin password (the real argon2id
	// parameters: this is the one slow step of the test) ...
	const password = "lila tehén repül az égen"
	if status, out := pc.do(http.MethodPost, "/api/admin/stepup/password", `{"new":"`+password+`"}`); status != http.StatusOK {
		t.Fatalf("setting the admin password: %d %v", status, out)
	}
	// ... and makes a second administrator and an editor.
	status, out := pc.do(http.MethodPost, "/api/admin/accounts", `{"name":"Bodnár Ottó","role":"admin"}`)
	if status != http.StatusOK {
		t.Fatalf("creating the second administrator: %d %v", status, out)
	}
	secondID, _ := out["account"].(map[string]any)["id"].(string)
	status, out = pc.do(http.MethodPost, "/api/admin/accounts", `{"name":"Vadász Ilka"}`)
	if status != http.StatusOK {
		t.Fatalf("creating an editor: %d %v", status, out)
	}
	editorID, _ := out["account"].(map[string]any)["id"].(string)

	code, stdout, stderr = inst.cli("admin", "list")
	if code != exitOK || !strings.Contains(stdout, firstID) || !strings.Contains(stdout, secondID) || strings.Contains(stdout, editorID) ||
		!strings.Contains(stdout, "Bodnár Ottó") || strings.Contains(stdout, "Vadász") {
		t.Errorf("admin list: exit %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, _ = inst.cli("admin", "list", "--all"); code != exitOK || !strings.Contains(stdout, editorID) || !strings.Contains(stdout, "Vadász Ilka") {
		t.Errorf("admin list --all: exit %d\n%s", code, stdout)
	}

	// Without --account nobody is chosen: no link, both administrators
	// listed by id and name, the editor not.
	code, stdout, stderr = inst.cli("admin", "invite")
	if code != exitUsage || stdout != "" || !strings.Contains(stderr, "--account") ||
		!strings.Contains(stderr, firstID) || !strings.Contains(stderr, "Szabó Etelka") ||
		!strings.Contains(stderr, secondID) || !strings.Contains(stderr, "Bodnár Ottó") || strings.Contains(stderr, editorID) {
		t.Errorf("admin invite with two administrators: exit %d, stdout %q\n%s", code, stdout, stderr)
	}
	for _, tc := range []struct{ account, want string }{
		{editorID, "is not an administrator"},
		{"a0000000000", "there is no account"},
	} {
		for _, sub := range []string{"invite", "reset-password"} {
			code, stdout, stderr = inst.cli("admin", sub, "--account", tc.account)
			if code != exitFailed || stdout != "" || !strings.Contains(stderr, tc.want) {
				t.Errorf("admin %s --account %s: exit %d, stdout %q\n%s", sub, tc.account, code, stdout, stderr)
			}
		}
	}

	code, stdout, stderr = inst.cli("admin", "invite", "--account", secondID)
	if code != exitOK || !strings.Contains(stderr, secondID) || !strings.Contains(stderr, "Bodnár Ottó") {
		t.Fatalf("admin invite --account: exit %d\n%s", code, stderr)
	}
	phone := &browser{inst: inst}
	if outcome, account := phone.join(link(t, stdout)); outcome != "ok" || account["id"] != secondID || account["role"] != "admin" {
		t.Errorf("the second administrator's link: %q %v", outcome, account)
	}

	// The first administrator forgot the password.
	code, stdout, stderr = inst.cli("admin", "reset-password", "--account", firstID)
	if code != exitOK || !strings.Contains(stderr, "has been removed") || !strings.Contains(stderr, "Devices signed out: 1") {
		t.Fatalf("admin reset-password: exit %d\n%s", code, stderr)
	}
	fresh := link(t, stdout)
	// The device that was signed in is out, on the tree as on the admin
	// routes, and cannot be the one that sets the new password.
	if status, out := pc.do(http.MethodGet, "/api/me", ""); status != http.StatusUnauthorized {
		t.Errorf("GET /api/me on the signed-out device: %d %v", status, out)
	}
	if status, out := pc.do(http.MethodPost, "/api/admin/stepup/password", `{"new":"zöld macska úszik a tóban"}`); status != http.StatusUnauthorized {
		t.Errorf("setting a password from the signed-out device: %d %v", status, out)
	}
	// The other administrator is not touched.
	if status, out := phone.do(http.MethodGet, "/api/me", ""); status != http.StatusOK {
		t.Errorf("the second administrator after the first one's reset: %d %v", status, out)
	}
	pc = &browser{inst: inst}
	if outcome, _ := pc.join(fresh); outcome != "ok" {
		t.Fatalf("the link of reset-password: %q", outcome)
	}
	status, me := pc.do(http.MethodGet, "/api/me", "")
	stepUp, _ := me["stepUp"].(map[string]any)
	if status != http.StatusOK || stepUp["hasPassword"] != false || stepUp["active"] != false {
		t.Errorf("after the reset the account still has a password or an open admin window: %d %v", status, me)
	}
	// The old password opens nothing.
	if status, out := pc.do(http.MethodPost, "/api/admin/stepup", `{"password":"`+password+`"}`); status == http.StatusOK {
		t.Errorf("the removed password still works: %v", out)
	}

	audit := auditLog(t, dir)
	for _, want := range []string{`"event":"password-clear"`} {
		found := false
		for _, line := range strings.Split(audit, "\n") {
			if strings.Contains(line, want) && strings.Contains(line, `"actor":"cli"`) && strings.Contains(line, firstID) {
				found = true
			}
		}
		if !found {
			t.Errorf("the audit log has no %s by the command line for %s:\n%s", want, firstID, audit)
		}
	}
	if strings.Contains(audit, password) || strings.Contains(inst.logs.String(), password) || dataHas(t, dir, password) != "" {
		t.Error("the password is written down somewhere")
	}
	if strings.Contains(audit, fresh) || strings.Contains(inst.logs.String(), fresh) || dataHas(t, dir, fresh) != "" {
		t.Error("the token of the reset is written down somewhere")
	}
}

// "admin family-link": a link for an editor or a viewer when nobody can get
// into the admin area. It is a family link (180 days, several devices); an
// administrator, an unknown and a disabled account are refused in words.
func TestAdminFamilyLink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	code, stdout, stderr := inst.cli("admin", "invite", "--name=Szabó Etelka")
	if code != exitOK {
		t.Fatalf("admin invite: exit %d\n%s", code, stderr)
	}
	adminID := accountID.FindString(stderr)
	pc := &browser{inst: inst}
	if outcome, _ := pc.join(link(t, stdout)); outcome != "ok" {
		t.Fatalf("join: %q", outcome)
	}
	if status, out := pc.do(http.MethodPost, "/api/admin/stepup/password", `{"new":"lila tehén repül az égen"}`); status != http.StatusOK {
		t.Fatalf("setting the admin password: %d %v", status, out)
	}
	status, out := pc.do(http.MethodPost, "/api/admin/accounts", `{"name":"Vadász Ilka"}`)
	if status != http.StatusOK {
		t.Fatalf("creating an editor: %d %v", status, out)
	}
	editorID, _ := out["account"].(map[string]any)["id"].(string)
	first := strings.TrimPrefix(out["invite"].(map[string]any)["link"].(string), "https://csaladfa.example.org/join#")
	status, out = pc.do(http.MethodPost, "/api/admin/accounts", `{"name":"Kardos Kata","role":"viewer"}`)
	if status != http.StatusOK {
		t.Fatalf("creating a viewer: %d %v", status, out)
	}
	viewerID, _ := out["account"].(map[string]any)["id"].(string)
	if status, out := pc.do(http.MethodPost, "/api/admin/accounts/"+viewerID+"/disable", `{}`); status != http.StatusOK {
		t.Fatalf("disabling the viewer: %d %v", status, out)
	}
	phone := &browser{inst: inst}
	if outcome, _ := phone.join(first); outcome != "ok" {
		t.Fatalf("the editor's first link: %q", outcome)
	}

	code, stdout, stderr = inst.cli("admin", "family-link", "--account", editorID)
	if code != exitOK {
		t.Fatalf("admin family-link: exit %d\n%s", code, stderr)
	}
	token := link(t, stdout)
	until := time.Now().UTC().Add(180 * 24 * time.Hour).Format("2006-01-02")
	for _, want := range []string{editorID, "Vadász Ilka", "(editor)", "It works until " + until, "on several devices",
		"ends when a new link is made", "Earlier links of this account no longer work", "with this person's rights"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("admin family-link does not say %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, token) {
		t.Errorf("the token is on standard error as well:\n%s", stderr)
	}
	t.Logf("familytree admin family-link --account %s\n--- standard output ---\n%s--- standard error ---\n%s",
		editorID, strings.ReplaceAll(stdout, token, "<token>"), stderr)

	// Four devices, one after another: the family rule.
	for i := range 4 {
		device := &browser{inst: inst}
		if outcome, account := device.join(token); outcome != "ok" || account["id"] != editorID || account["role"] != "editor" {
			t.Fatalf("device %d with the family link: %q %v", i+1, outcome, account)
		}
	}
	if outcome, _ := (&browser{inst: inst}).join(first); outcome != "expired" {
		t.Errorf("the editor's earlier link: %q, want expired", outcome)
	}
	if status, _ := phone.do(http.MethodGet, "/api/me", ""); status != http.StatusOK {
		t.Errorf("the device that came in with the earlier link: %d, want still signed in", status)
	}

	for _, tc := range []struct {
		account string
		want    []string
		not     []string
	}{
		{adminID, []string{"is an administrator", "familytree admin invite --account " + adminID}, nil},
		{"a0000000000", []string{"there is no account", "can have a family link", editorID, "Vadász Ilka"}, []string{adminID, viewerID}},
		{viewerID, []string{"is disabled", "can have a family link", editorID}, []string{adminID}},
	} {
		code, stdout, stderr = inst.cli("admin", "family-link", "--account", tc.account)
		t.Logf("familytree admin family-link --account %s\n--- exit %d, standard error ---\n%s", tc.account, code, stderr)
		if code != exitFailed || stdout != "" {
			t.Errorf("admin family-link --account %s: exit %d, stdout %q\n%s", tc.account, code, stdout, stderr)
		}
		for _, want := range tc.want {
			if !strings.Contains(stderr, want) {
				t.Errorf("admin family-link --account %s does not say %q:\n%s", tc.account, want, stderr)
			}
		}
		for _, not := range tc.not {
			if strings.Contains(stderr, not) {
				t.Errorf("admin family-link --account %s lists %s:\n%s", tc.account, not, stderr)
			}
		}
	}
	if code, stdout, stderr = inst.cli("admin", "family-link"); code != exitUsage || stdout != "" || !strings.Contains(stderr, "--account ID") {
		t.Errorf("admin family-link without --account: exit %d, stdout %q\n%s", code, stdout, stderr)
	}

	audit := auditLog(t, dir)
	found := false
	for _, line := range strings.Split(audit, "\n") {
		if strings.Contains(line, `"event":"invite-create"`) && strings.Contains(line, `"actor":"cli"`) &&
			strings.Contains(line, editorID) && strings.Contains(line, `"outcome":"ok"`) {
			found = true
		}
	}
	if !found {
		t.Errorf("the audit log has no invite-create by the command line for %s:\n%s", editorID, audit)
	}
	if strings.Contains(audit, token) || strings.Contains(inst.logs.String(), token) || dataHas(t, dir, token) != "" {
		t.Error("the token of the family link is written down somewhere")
	}
}

// Nothing of the control channel is reachable over TCP: not with the proxy
// secret (through nginx), not without it (the published loopback port).
func TestControlChannelIsNotReachableOverTCP(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	paths := []string{
		"/v1/accounts", "/v1/invite", "/v1/reset-password",
		"/api/v1/accounts", "/api/v1/invite", "/api/v1/reset-password",
		"/api/control/invite", "/api/admin/invite", "/api/admin/bootstrap", "/api/admin/recovery",
		"/control/v1/invite", "/admin/invite", "/familytree/control.sock",
	}
	for _, secret := range []bool{true, false} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for _, path := range paths {
				req, err := http.NewRequest(method, "http://"+inst.cfg.LoopbackAddr()+path, strings.NewReader(`{"name":"Szabó Etelka"}`))
				if err != nil {
					t.Fatal(err)
				}
				req.Host = inst.cfg.Hosts[0]
				if secret {
					req.Header.Set(httpd.ProxySecretHeader, inst.cfg.ProxySecret.Reveal())
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set(httpd.RequestHeader, "1")
				req.Header.Set("Sec-Fetch-Site", "same-origin")
				client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatalf("%s %s: %v", method, path, err)
				}
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
				resp.Body.Close()
				body := string(raw)
				what := method + " " + path
				switch {
				case !secret:
					if resp.StatusCode != http.StatusForbidden {
						t.Errorf("%s without the proxy secret: %d, want 403", what, resp.StatusCode)
					}
				case strings.HasPrefix(path, "/api/"):
					// No session: 401 where the public router has a route
					// of that shape, 404 where it has none.
					if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusUnauthorized {
						t.Errorf("%s: %d %s, want 404 or 401", what, resp.StatusCode, body)
					}
				case method == http.MethodGet:
					// The single-page app's index.html, as for any path
					// that could be one of its routes; 404 for the others.
					page := resp.StatusCode == http.StatusOK && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")
					if !page && resp.StatusCode != http.StatusNotFound {
						t.Errorf("%s: %d %s, want the page or 404", what, resp.StatusCode, resp.Header.Get("Content-Type"))
					}
				default:
					if resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotFound {
						t.Errorf("%s: %d %s, want 405 or 404", what, resp.StatusCode, body)
					}
				}
				for _, leak := range []string{`"link"`, `"accounts"`, "/join#", "choose-account", "no-accounts"} {
					if strings.Contains(body, leak) {
						t.Errorf("%s answers like the control channel: %s", what, body)
					}
				}
			}
		}
	}
	// Nothing happened: the site still has no account.
	if status, body := inst.api(http.MethodGet, "/api/public", ""); status != http.StatusOK || !strings.Contains(body, `"initialised":false`) {
		t.Errorf("GET /api/public after the attempts: %d %s", status, body)
	}
	if code, stdout, stderr := inst.cli("admin", "list"); code != exitOK || stdout != "" || !strings.Contains(stderr, "no accounts yet") {
		t.Errorf("admin list after the attempts: exit %d, %q, %q", code, stdout, stderr)
	}

	// The control channel is a unix socket for the server's user alone ...
	info, err := os.Lstat(inst.cfg.ControlSocket)
	if err != nil || info.Mode()&fs.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
		t.Errorf("the control socket: %v %v, want a socket with mode 0600", info, err)
	}
	if info, err := os.Lstat(filepath.Dir(inst.cfg.ControlSocket)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the control socket's folder: %v %v, want mode 0700", info, err)
	}
	// ... and it does not serve the website either.
	conn, err := net.Dial("unix", inst.cfg.ControlSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, "GET /api/public HTTP/1.1\r\nHost: csaladfa.example.org\r\n"+
		httpd.ProxySecretHeader+": "+inst.cfg.ProxySecret.Reveal()+"\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	answer, _ := io.ReadAll(io.LimitReader(conn, 1<<16))
	if !strings.HasPrefix(string(answer), "HTTP/1.1 404") || strings.Contains(string(answer), "initialised") {
		t.Errorf("GET /api/public over the control socket: %.300s", answer)
	}
}

// A socket file that a killed server left behind is cleaned up at start.
func TestServeCleansUpAStaleControlSocket(t *testing.T) {
	socket := controlSocket(t)
	if err := os.Mkdir(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	_ = ln.Close()
	if info, err := os.Lstat(socket); err != nil || info.Mode()&fs.ModeSocket == 0 {
		t.Fatalf("no stale socket to start over: %v", err)
	}
	// Before the start a command finds nobody behind the socket.
	if code, _, stderr := cliWith(socket, "admin", "list"); code != exitFailed || !strings.Contains(stderr, "the server is not running here") {
		t.Errorf("admin list on a stale socket: exit %d\n%s", code, stderr)
	}

	dir := filepath.Join(t.TempDir(), "data")
	inst := startOn(t, dir, socket, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start over a stale socket:\n%s", inst.logs)
	}
	if !strings.Contains(inst.logs.String(), "removed the socket an earlier run left behind") {
		t.Errorf("the log does not mention the stale socket:\n%s", inst.logs)
	}
	code, stdout, stderr := inst.cli("admin", "invite")
	if code != exitOK {
		t.Fatalf("admin invite after a start over a stale socket: exit %d\n%s", code, stderr)
	}
	link(t, stdout)
}

// A second "familytree serve" on the same data folder gives up before it
// comes near the first one's control socket.
func TestSecondInstanceLeavesTheControlSocketAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	first := start(t, dir, nil)
	if first.svc == nil {
		t.Fatalf("the first server did not start:\n%s", first.logs)
	}
	second := startOn(t, dir, first.cfg.ControlSocket, nil)
	if second.svc != nil {
		t.Fatal("a second instance started on the same data folder")
	}
	if code, stdout, stderr := first.cli("admin", "invite"); code != exitOK {
		t.Errorf("admin invite on the first instance after the second one's attempt: exit %d\n%s", code, stderr)
	} else {
		link(t, stdout)
	}
}

// When the control channel cannot be opened the site still comes up, the
// log says what is missing, and the commands say that nothing answers.
func TestServeRunsWithoutAControlChannelAndSaysSo(t *testing.T) {
	base := filepath.Dir(filepath.Dir(controlSocket(t)))
	if err := os.WriteFile(filepath.Join(base, "taken"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, socket := range map[string]string{
		"the folder's place is taken by a file": filepath.Join(base, "taken", "control.sock"),
		"the socket's place is taken by a file": filepath.Join(base, "taken"),
		"the folder's parent is missing":        filepath.Join(base, "missing", "familytree", "control.sock"),
	} {
		t.Run(name, func(t *testing.T) {
			inst := startOn(t, filepath.Join(t.TempDir(), "data"), socket, nil)
			if inst.svc == nil {
				t.Fatalf("the server did not start:\n%s", inst.logs)
			}
			if err := inst.healthy(); err != nil {
				t.Errorf("healthz: %v", err)
			}
			if !strings.Contains(inst.logs.String(), "the control channel could not be opened") || !strings.Contains(inst.logs.String(), "level=ERROR") {
				t.Errorf("the log does not say that the control channel is missing:\n%s", inst.logs)
			}
			code, stdout, stderr := inst.cli("admin", "invite")
			if code != exitFailed || stdout != "" || !strings.Contains(stderr, "the server is not running here") {
				t.Errorf("admin invite: exit %d, stdout %q\n%s", code, stdout, stderr)
			}
			if code := inst.exit(); code != exitOK {
				t.Errorf("exit status %d\n%s", code, inst.logs)
			}
			if raw, err := os.ReadFile(filepath.Join(base, "taken")); err != nil || string(raw) != "x" {
				t.Errorf("the file in the socket's way was touched: %q %v", raw, err)
			}
		})
	}
}

func TestAdminUsage(t *testing.T) {
	socket := filepath.Join(filepath.Dir(controlSocket(t)), "nobody.sock")
	for _, tc := range []struct {
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{[]string{"admin"}, exitUsage, "", "familytree admin invite"},
		{[]string{"admin", "help"}, exitOK, "familytree admin reset-password --account ID", ""},
		{[]string{"admin", "invite", "--help"}, exitOK, "familytree admin invite", ""},
		{[]string{"admin", "frobnicate"}, exitUsage, "", `unknown command "frobnicate"`},
		{[]string{"admin", "invite", "now"}, exitUsage, "", `unexpected argument "now"`},
		{[]string{"admin", "invite", "--role", "admin"}, exitUsage, "", "flag provided but not defined"},
		{[]string{"admin", "list", "--account", "a0123456789"}, exitUsage, "", "flag provided but not defined"},
		{[]string{"admin", "reset-password"}, exitUsage, "", "--account ID"},
		{[]string{"admin", "reset-password", "--name", "x"}, exitUsage, "", "flag provided but not defined"},
		{[]string{"admin", "help"}, exitOK, "familytree admin family-link --account ID", ""},
		{[]string{"admin", "family-link"}, exitUsage, "", "--account ID"},
		{[]string{"admin", "family-link", "--name", "x"}, exitUsage, "", "flag provided but not defined"},
		{[]string{"admin", "family-link", "--account", "a0123456789"}, exitFailed, "", "the server is not running here"},
		// Well-formed commands, but nothing listens.
		{[]string{"admin", "invite"}, exitFailed, "", "the server is not running here"},
		{[]string{"admin", "list"}, exitFailed, "", "the server is not running here"},
		{[]string{"admin", "reset-password", "--account", "a0123456789"}, exitFailed, "", "the server is not running here"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			code, stdout, stderr := cliWith(socket, tc.args...)
			if code != tc.wantCode {
				t.Errorf("exit status = %d, want %d", code, tc.wantCode)
			}
			if !strings.Contains(stdout, tc.wantStdout) || (tc.wantStdout == "" && stdout != "") {
				t.Errorf("stdout %q, want %q", stdout, tc.wantStdout)
			}
			if !strings.Contains(stderr, tc.wantStderr) {
				t.Errorf("stderr %q does not contain %q", stderr, tc.wantStderr)
			}
		})
	}
	// The admin commands need the socket's path and nothing else of the
	// configuration; a path that cannot be one is refused by name.
	if code, _, stderr := cliWith("127.0.0.1:9000", "admin", "list"); code != exitFailed || !strings.Contains(stderr, config.EnvControlSocket) {
		t.Errorf("admin list with a TCP address for a socket: exit %d\n%s", code, stderr)
	}
	// "familytree help" names the commands.
	var out, errOut bytes.Buffer
	if code := run([]string{"help"}, noEnv, &out, &errOut); code != exitOK || !strings.Contains(out.String(), "familytree admin invite") ||
		strings.Contains(out.String(), "admin ...     admin tasks") {
		t.Errorf("familytree help: exit %d\n%s", code, out.String())
	}
}

// The way out of "needs admin" that docs/OPERATIONS.md describes for this
// phase: stop the server, put the newest good snapshot in tree.ged's place,
// start again.
func TestNeedsAdminIsLeftByPuttingASnapshotBack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	seed(t, dir)
	// A run of the server takes the day's snapshot.
	snapped := make(chan tree.MaintainReport, 1)
	inst := start(t, dir, func(o *serveOptions) {
		o.maintained = func(rep tree.MaintainReport, err error) {
			select {
			case snapped <- rep:
			default:
			}
		}
	})
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	var snapshot string
	select {
	case rep := <-snapped:
		snapshot = rep.Snapshot
	case <-time.After(10 * time.Second):
		t.Fatal("no housekeeping run")
	}
	if snapshot == "" {
		t.Fatal("the first housekeeping run took no snapshot")
	}
	good, err := inst.svc.ReadSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if code := inst.exit(); code != exitOK {
		t.Fatalf("exit status %d", code)
	}

	// The file is damaged while the server is down.
	if err := os.WriteFile(filepath.Join(dir, "tree.ged"), []byte("ez nem családfa\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	inst = start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if st := inst.svc.Status(); st.State != tree.StateNeedsAdmin || st.Writable {
		t.Fatalf("status with a damaged tree.ged: %+v", st)
	}
	if !strings.Contains(inst.logs.String(), "READ-ONLY") {
		t.Errorf("the log does not say read-only:\n%s", inst.logs)
	}
	// The damaged file is kept aside, as the runbook says, and the
	// snapshot is still there (the housekeeping of a read-only tree
	// deletes nothing).
	if code := inst.exit(); code != exitOK {
		t.Fatalf("exit status %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "snapshots", snapshot)); err != nil {
		t.Fatalf("the snapshot is gone: %v", err)
	}

	// The runbook's step: gunzip the snapshot over tree.ged (here: the
	// bytes ReadSnapshot returned before, which is what zcat prints).
	if err := os.WriteFile(filepath.Join(dir, "tree.ged"), good, 0o600); err != nil {
		t.Fatal(err)
	}
	inst = start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	st := inst.svc.Status()
	if st.State != tree.StateReady || !st.Writable || st.People != 1 {
		t.Fatalf("status after the snapshot was put back: %+v\n%s", st, inst.logs)
	}
	// It is writable again.
	var home string
	for _, p := range inst.svc.ViewModel().Persons {
		home = p.ID
	}
	if _, err := inst.svc.Apply("anna", inst.svc.Rev(), func(tr *tree.Tree) (tree.ChangeSet, error) {
		return tr.EditPerson(home, tree.Facts{BirthPlace: tree.Str("Győr")})
	}); err != nil {
		t.Errorf("a change after the way out: %v", err)
	}
	if code := inst.exit(); code != exitOK {
		t.Errorf("exit status %d", code)
	}
	// And the data folder opens cleanly for whoever comes next.
	s, err := store.Open(dir, store.Options{MinFree: -1})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
}

// The last resort of docs/OPERATIONS.md, "Starting the accounts afresh":
// with state/auth.json moved away the site is a new one as far as accounts
// go, "admin invite" creates a first administrator again, and the tree is
// what it was.
func TestAccountsCanBeStartedAfresh(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	seed(t, dir)
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	code, stdout, stderr := inst.cli("admin", "invite", "--name", "Szabó Etelka")
	if code != exitOK {
		t.Fatalf("admin invite: exit %d\n%s", code, stderr)
	}
	oldID, oldToken := accountID.FindString(stderr), link(t, stdout)
	pc := &browser{inst: inst}
	if outcome, _ := pc.join(oldToken); outcome != "ok" {
		t.Fatalf("join: %q", outcome)
	}
	if code := inst.exit(); code != exitOK {
		t.Fatalf("exit status %d", code)
	}

	state := filepath.Join(dir, "state", "auth.json")
	if err := os.Rename(state, filepath.Join(filepath.Dir(dir), "auth.json.old")); err != nil {
		t.Fatal(err)
	}
	inst = start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start without auth.json:\n%s", inst.logs)
	}
	// Nobody is signed in any more ...
	pc.inst = inst
	if status, out := pc.do(http.MethodGet, "/api/me", ""); status != http.StatusUnauthorized {
		t.Errorf("the old session on the fresh accounts: %d %v", status, out)
	}
	if outcome, _ := (&browser{inst: inst}).join(oldToken); outcome != "unknown" {
		t.Errorf("the old link on the fresh accounts: %q, want unknown", outcome)
	}
	// ... and the command line makes a first administrator again, with an
	// id of its own.
	code, stdout, stderr = inst.cli("admin", "invite", "--name", "Szabó Etelka")
	if code != exitOK || !strings.Contains(stderr, "first administrator account has been created") {
		t.Fatalf("admin invite on the fresh accounts: exit %d\n%s", code, stderr)
	}
	if id := accountID.FindString(stderr); id == "" || id == oldID {
		t.Errorf("the new administrator's id %q (the old one was %q)", id, oldID)
	}
	fresh := &browser{inst: inst}
	if outcome, account := fresh.join(link(t, stdout)); outcome != "ok" || account["role"] != "admin" {
		t.Fatalf("join on the fresh accounts: %q %v", outcome, account)
	}
	// The tree was not touched.
	status, me := fresh.do(http.MethodGet, "/api/me", "")
	if tr, _ := me["tree"].(map[string]any); status != http.StatusOK || tr["state"] != "ready" {
		t.Errorf("the tree after the accounts were started afresh: %d %v", status, me)
	}
	if st := inst.svc.Status(); st.People != 1 {
		t.Errorf("people in the tree: %d, want 1", st.People)
	}
}
