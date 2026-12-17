package httpd

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"familytree/internal/auth"
)

// What does not come from nginx is answered and hung up on: a caller on the
// host that talks to the published port must not be able to park
// connections in the server for the whole idle timeout.
func TestRefusalsInFrontOfTheSiteCloseTheConnection(t *testing.T) {
	srv, _ := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	addr := ts.Listener.Addr().String()

	// exchange sends one request on a new connection and reports the
	// status, whether the answer announced the close, and whether the
	// server then closed the connection.
	exchange := func(request string) (status int, announced, closed bool) {
		t.Helper()
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := io.WriteString(conn, request); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatalf("reading the answer: %v", err)
		}
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			t.Fatalf("reading the body: %v", err)
		}
		_ = resp.Body.Close()
		// A server that keeps the connection says nothing more until the
		// next request; one that has closed it ends the stream.
		_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		_, err = br.ReadByte()
		var timeout net.Error
		switch {
		case errors.Is(err, io.EOF):
			closed = true
		case errors.As(err, &timeout) && timeout.Timeout():
		default:
			t.Fatalf("after the answer: %v", err)
		}
		return resp.StatusCode, resp.Close, closed
	}

	for name, c := range map[string]struct {
		request string
		status  int
		closes  bool
	}{
		"no proxy secret":    {"GET /healthz HTTP/1.1\r\nHost: " + testHost + "\r\n\r\n", 403, true},
		"a wrong secret":     {"GET /api/tree HTTP/1.1\r\nHost: " + testHost + "\r\n" + ProxySecretHeader + ": nope\r\n\r\n", 403, true},
		"no secret, a POST":  {"POST /api/join HTTP/1.1\r\nHost: " + testHost + "\r\nContent-Length: 2\r\n\r\n{}", 403, true},
		"another host":       {"GET / HTTP/1.1\r\nHost: evil.example\r\n" + ProxySecretHeader + ": " + testSecret + "\r\n\r\n", 421, true},
		"the way nginx asks": {"GET /healthz HTTP/1.1\r\nHost: " + testHost + "\r\n" + ProxySecretHeader + ": " + testSecret + "\r\n\r\n", 200, false},
		"a page that is not": {"GET /api/nothing HTTP/1.1\r\nHost: " + testHost + "\r\n" + ProxySecretHeader + ": " + testSecret + "\r\n\r\n", 404, false},
	} {
		status, announced, closed := exchange(c.request)
		if status != c.status || announced != c.closes || closed != c.closes {
			t.Errorf("%s: status %d, Connection: close %v, connection closed %v; want %d, %v, %v",
				name, status, announced, closed, c.status, c.closes, c.closes)
		}
	}
}

// Account data that cannot be read is not a site without accounts: the
// page must not be told "this site is not set up yet".
func TestPublicIsUnavailableWhenTheAccountsCannotBeRead(t *testing.T) {
	e := newAPIEnv(t, envOptions{authState: `{"version":999,"accounts":[]}`})
	if st := e.auth.Status(); st.Unavailable == "" {
		t.Fatalf("the test expects a state file of a newer format to make the accounts unavailable: %+v", st)
	}
	anon := e.browser(uaWindows)
	r := anon.get("/api/public").refused(http.StatusServiceUnavailable, CodeUnavailable)
	if strings.Contains(r.raw, "initialised") || r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("GET /api/public without account data: %s (Cache-Control %q)", r.raw, r.header.Get("Cache-Control"))
	}
	anon.post("/api/join", map[string]string{"token": strings.Repeat("A", 43)}).refused(http.StatusServiceUnavailable, CodeUnavailable)

	// A site that merely has no accounts yet says so.
	fresh := newAPIEnv(t, envOptions{})
	if m := fresh.browser(uaWindows).get("/api/public").ok().obj(); m["initialised"] != false {
		t.Errorf("public on a new site: %v", m)
	}
}

// The list of accounts, an account's devices, the settings and the audit log
// are behind the admin password like the actions on them. The notices are
// not: they are the warning that must reach every device of an
// administrator.
func TestAdminReadsNeedTheAdminWindow(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	target, _ := e.invite(admin, "Kiss Mária", auth.RoleViewer)
	reads := []string{"/api/admin/accounts", "/api/admin/accounts/" + target, "/api/admin/settings", "/api/admin/audit?limit=5"}
	for _, path := range reads {
		admin.get(path).ok()
	}
	admin.post("/api/admin/stepup/end", map[string]any{}).ok()
	for _, path := range reads {
		r := admin.get(path).refused(http.StatusForbidden, CodeStepUpRequired)
		if strings.Contains(r.raw, "Kiss") || strings.Contains(r.raw, target) {
			t.Errorf("GET %s without the admin window: %s", path, r.raw)
		}
	}
	var notices map[string]any
	admin.get("/api/admin/notices").ok().into(&notices)
	if list, _ := notices["notices"].([]any); len(list) == 0 {
		t.Errorf("the notices without the admin window: %v", notices)
	}
	admin.get("/api/admin/stepup").ok()
	admin.post("/api/admin/notices/read", map[string]any{"all": true}).refused(http.StatusForbidden, CodeStepUpRequired)
	admin.unlock(adminPassword)
	for _, path := range reads {
		admin.get(path).ok()
	}
}

// Signing somebody's device out ends the invite it came in with, and the
// answer says so: the administrator has to know that the account needs a
// new link for another device.
func TestSigningADeviceOutEndsItsInvite(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	account, token := e.invite(admin, "Kiss Mária", auth.RoleViewer)
	phone := e.join(token, uaPixel)
	tablet := e.join(token, uaIPhone)
	detail := admin.accountDetail(account)
	if len(detail.Devices) != 2 {
		t.Fatalf("devices: %+v", detail.Devices)
	}
	device := ""
	for _, d := range detail.Devices {
		if strings.Contains(d.Label, "Android") {
			device = d.ID
		}
	}
	var out deviceSignedOutJSON
	admin.post("/api/admin/accounts/"+account+"/devices/"+device+"/signout", nil).ok().into(&out)
	if !out.OK || !out.InviteEnded {
		t.Errorf("signing out a device whose invite still works: %+v", out)
	}
	phone.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	tablet.get("/api/me").ok()
	// The link is dead and says nothing.
	if got, r := e.browser(uaPixel).press(token); got.Outcome != "unknown" || got.Name != "" || r.setCookie != nil {
		t.Errorf("the link of the device that was signed out: %s", r.raw)
	}
	if !e.audited(auth.EventInviteEnd, auth.OutcomeOK, "reason", "device-signed-out") {
		t.Error("no audit entry for the invite that ended with the device")
	}
	after := admin.accountDetail(account)
	if after.Account.Invite == nil || after.Account.Invite.State != auth.InviteEnded || after.Account.Devices != 1 {
		t.Errorf("the account afterwards: %+v / %+v", after.Account, after.Account.Invite)
	}
	// Nothing left to end for the second device.
	out = deviceSignedOutJSON{}
	for _, d := range after.Devices {
		admin.post("/api/admin/accounts/"+account+"/devices/"+d.ID+"/signout", nil).ok().into(&out)
	}
	if !out.OK || out.InviteEnded {
		t.Errorf("signing out a device whose invite had ended: %+v", out)
	}
}
