package httpd

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"familytree/internal/auth"
)

// unlock enters the admin password again (the admin window closes after 30
// minutes of the test's clock).
func (c *client) unlock(password string) {
	c.e.t.Helper()
	c.post("/api/admin/stepup", map[string]string{"password": password}).ok()
}

func (c *client) me() meJSON {
	c.e.t.Helper()
	var me meJSON
	c.get("/api/me").ok().into(&me)
	return me
}

func (c *client) accountDetail(id string) accountDetailJSON {
	c.e.t.Helper()
	var out accountDetailJSON
	c.get("/api/admin/accounts/" + id).ok().into(&out)
	return out
}

// press presses the join button and returns the answer.
func (c *client) press(token string) (joinJSON, *reply) {
	c.e.t.Helper()
	var out joinJSON
	r := c.post("/api/join", map[string]string{"token": token}).ok().into(&out)
	return out, r
}

func TestPublicSaysNothingButLanguageAndWhetherThereIsASite(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	anon := e.browser(uaWindows)
	m := anon.get("/api/public").ok().obj()
	if len(m) != 3 || m["initialised"] != false || m["lang"] != "hu" {
		t.Errorf("public on a new site: %v", m)
	}
	for header, want := range map[string]string{
		"":                               "hu",
		"en-GB,en;q=0.9,hu;q=0.5":        "en",
		"hu-HU,hu;q=0.9,en;q=0.8":        "hu",
		"de, hu;q=0.3, en;q=0.2":         "hu",
		"de-DE, en;q=0.4":                "en",
		"de, fr;q=0.8":                   "hu",
		"en;q=0, hu;q=0":                 "hu",
		"EN-us":                          "en",
		"en;q=nonsense, hu;q=0.1":        "hu",
		strings.Repeat("xx,", 40) + "en": "hu",
	} {
		var out publicJSON
		anon.get("/api/public", header2("Accept-Language", header)).ok().into(&out)
		if out.Lang != want {
			t.Errorf("Accept-Language %q: lang %q, want %q", header, out.Lang, want)
		}
	}
	e.bootstrap("Kovács Géza")
	if m := anon.get("/api/public").ok().obj(); m["initialised"] != true {
		t.Errorf("public after the first account: %v", m)
	}
	// Nothing else is there for somebody who is not signed in.
	for _, target := range []string{"/api/me", "/api/tree", "/api/people/I1", "/api/admin/accounts", "/api/admin/stepup"} {
		anon.get(target).refused(http.StatusUnauthorized, CodeNotSignedIn)
	}
	// A cookie that is not a session is nobody too.
	anon.cookie = strings.Repeat("A", 43)
	anon.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	anon.cookie = "x"
	anon.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
}

// header2 sets a header unless the value is empty.
func header2(k, v string) reqOpt {
	return func(r *http.Request) {
		if v != "" {
			r.Header.Set(k, v)
		}
	}
}

// The invite window of an administrator's link through HTTP: 30 days until
// the first use, then three devices within 24 hours; the personal "expired"
// answer; the old link on a signed-in device. A family link's is in
// TestFamilyLinkThroughHTTP.
func TestInviteWindow(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()

	// A token nobody issued, and things that are no token at all: the
	// answer names nobody.
	anon := e.browser(uaWindows)
	for _, token := range []string{strings.Repeat("A", 43), "", "x", strings.Repeat("é", 43)} {
		out, r := anon.press(token)
		if out.Outcome != "unknown" || out.Name != "" || out.Contact != nil || out.Me != nil || r.setCookie != nil {
			t.Errorf("token %q: %s", token, r.raw)
		}
	}

	// An invite that was replaced by a newer one, before a contact is
	// set: the person is greeted by name, and there is nobody to call.
	ended, replacedToken := e.invite(admin, "Varga Pál", auth.RoleViewer)
	var renewed invitedJSON
	admin.post("/api/admin/accounts/"+ended+"/invite", nil).ok().into(&renewed)
	endedToken := e.tokenOf(renewed.Invite.Link)
	if out, r := e.browser(uaPixel).press(replacedToken); out.Outcome != "expired" || out.Name != "Varga Pál" || out.Contact != nil || r.setCookie != nil {
		t.Errorf("a replaced invite: %s", r.raw)
	}
	// An invite the administrator ended says nothing to whoever holds the
	// link: the answer is the one for a token that never existed.
	var endOut endInviteJSON
	admin.post("/api/admin/accounts/"+ended+"/invite/end", nil).ok().into(&endOut)
	if !endOut.Ended || endOut.Account.Invite == nil || endOut.Account.Invite.State != auth.InviteEnded {
		t.Errorf("ending an invite: %+v", endOut)
	}
	if out, r := e.browser(uaPixel).press(endedToken); out.Outcome != "unknown" || out.Name != "" || out.Contact != nil || r.setCookie != nil {
		t.Errorf("an ended invite: %s", r.raw)
	}
	admin.post("/api/admin/accounts/"+ended+"/invite/end", nil).ok().into(&endOut)
	if endOut.Ended {
		t.Errorf("ending an invite twice: %+v", endOut)
	}

	contact := map[string]any{"contact": map[string]string{"name": "Kovács Géza", "phone": "+36 30 123 4567"}}
	admin.post("/api/admin/settings", contact).ok()

	account, token := e.invite(admin, "Kiss Mária", auth.RoleAdmin)
	if st := admin.accountDetail(account).Account; st.State != auth.StateNeverOpened || st.Invite == nil || st.Invite.State != auth.InviteUnused ||
		!st.Invite.Expires.Equal(e.clock.Now().Add(30*day)) {
		t.Errorf("a new account: %+v", st)
	}

	// One second before the 30 days are over the invite still works.
	e.clock.Add(30*day - time.Second)
	d1 := e.join(token, uaWindows)
	if me := d1.me(); me.Account.Name != "Kiss Mária" || me.Account.Role != auth.RoleAdmin || me.Device.Label != "Chrome · Windows" {
		t.Errorf("me after joining: %+v", me)
	}
	// One second before the 24 hours are over: devices two and three.
	e.clock.Add(24*time.Hour - time.Second)
	d2 := e.join(token, uaPixel)
	d3 := e.join(token, uaIPhone)
	if d1.cookie == d2.cookie || d2.cookie == d3.cookie || d1.me().Device.ID == d2.me().Device.ID {
		t.Errorf("devices share a session")
	}
	// A fourth device: the invite is spent. The answer is personal.
	out, r := e.browser(uaWindows).press(token)
	if out.Outcome != "expired" || out.Name != "Kiss Mária" || out.Contact == nil || out.Contact.Phone != "+36 30 123 4567" ||
		out.Contact.Name != "Kovács Géza" || out.Me != nil || r.setCookie != nil {
		t.Errorf("a spent invite: %s", r.raw)
	}

	// The old message opened again on a signed-in device just opens the
	// tree: no new session, nothing used up, whatever the invite's state.
	before := d1.cookie
	out, r = d1.press(token)
	if out.Outcome != "ok" || out.Me == nil || out.Me.Account.ID != account || r.setCookie != nil || d1.cookie != before {
		t.Errorf("the old link on a signed-in device: %s (cookie set: %v)", r.raw, r.setCookie != nil)
	}
	out, r = d1.press(strings.Repeat("B", 43))
	if out.Outcome != "ok" || r.setCookie != nil {
		t.Errorf("an unknown link on a signed-in device: %s", r.raw)
	}
	admin.unlock(adminPassword)
	if st := admin.accountDetail(account); st.Account.Devices != 3 || len(st.Devices) != 3 || st.Account.Invite.Uses != 3 ||
		st.Account.Invite.State != auth.InviteSpent || st.Account.State != auth.StateSignedIn {
		t.Errorf("after three devices: %+v", st)
	}

	// An invite nobody used for 30 days.
	late, lateToken := e.invite(admin, "Fekete Zsolt", auth.RoleAdmin)
	e.clock.Add(30 * day)
	if out, r := e.browser(uaPixel).press(lateToken); out.Outcome != "expired" || out.Name != "Fekete Zsolt" || out.Contact == nil || r.setCookie != nil {
		t.Errorf("an invite after 30 days: %s", r.raw)
	}
	admin.unlock(adminPassword)
	if st := admin.accountDetail(late).Account; st.State != auth.StateNeverOpened || st.Invite.State != auth.InviteExpired {
		t.Errorf("the account of an expired invite: %+v", st)
	}

	// None of the tokens is in the audit log or the server's log.
	for _, secret := range []string{token, lateToken, endedToken, d1.cookie, d2.cookie} {
		if strings.Contains(e.logs.String(), secret) {
			t.Errorf("a token or cookie value is in the server log")
		}
		for name, content := range e.dataFiles() {
			if strings.Contains(content, secret) {
				t.Errorf("a token or cookie value is in %s", name)
			}
		}
	}
}

func TestJoinIsRateLimitedPerAddress(t *testing.T) {
	e := newAPIEnv(t, envOptions{limits: auth.Limits{Join: auth.Rate{Burst: 3, Every: 10 * time.Second}}})
	anon := e.browser(uaWindows)
	body := map[string]string{"token": strings.Repeat("A", 43)}
	for i := 0; i < 3; i++ {
		anon.post("/api/join", body).ok()
	}
	r := anon.post("/api/join", body).refused(http.StatusTooManyRequests, CodeRateLimited)
	if _, fields := r.errCode(); r.header.Get("Retry-After") != "10" || fields["retryAfter"] != float64(10) {
		t.Errorf("429: Retry-After %q, body %s", r.header.Get("Retry-After"), r.raw)
	}
	// Another address has its own budget; so has this one, a little later.
	e.browser(uaPixel).post("/api/join", body).ok()
	e.clock.Add(10 * time.Second)
	anon.post("/api/join", body).ok()
	// A request whose address nginx did not say shares one budget with
	// all such requests, it is not let through unlimited.
	unknown := e.browser(uaWindows)
	for i := 0; i < 3; i++ {
		unknown.post("/api/join", body, without(RealIPHeader)).ok()
	}
	e.browser(uaWindows).post("/api/join", body, without(RealIPHeader)).refused(http.StatusTooManyRequests, CodeRateLimited)
}

func TestDeviceCap(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	account, token := e.invite(admin, "Kiss Mária", auth.RoleEditor)
	devices := []*client{e.join(token, uaWindows), e.join(token, uaPixel), e.join(token, uaIPhone)}

	newInvite := func() string {
		t.Helper()
		var out invitedJSON
		admin.post("/api/admin/accounts/"+account+"/invite", nil).ok().into(&out)
		return e.tokenOf(out.Invite.Link)
	}
	token2 := newInvite()
	// The earlier invite stopped working when the new one was made.
	if out, _ := e.browser(uaWindows).press(token); out.Outcome != "expired" {
		t.Errorf("the replaced invite: %+v", out)
	}
	devices = append(devices, e.join(token2, uaWindows), e.join(token2, uaPixel))
	if n := admin.accountDetail(account).Account.Devices; n != auth.MaxDevices {
		t.Fatalf("%d devices, want %d", n, auth.MaxDevices)
	}

	// Five devices, all used today: a sixth is refused, nothing is used
	// up, nobody is signed out, and the administrators are told.
	sixth := e.browser(uaIPhone)
	out, r := sixth.press(token2)
	if out.Outcome != "device-limit" || out.Name != "Kiss Mária" || out.Me != nil || r.setCookie != nil {
		t.Errorf("a sixth device: %s", r.raw)
	}
	for i, d := range devices {
		if d.me().Account.ID != account {
			t.Errorf("device %d was signed out by the refused sixth", i+1)
		}
	}
	var notices noticesJSON
	admin.get("/api/admin/notices").ok().into(&notices)
	kinds := map[string]int{}
	for _, n := range notices.Notices {
		if n.Account == account {
			kinds[n.Kind]++
			if n.Name != "Kiss Mária" {
				t.Errorf("notice without the account's name: %+v", n)
			}
		}
	}
	if kinds[auth.NoticeNewDevice] != 5 || kinds[auth.NoticeDeviceLimit] != 1 {
		t.Errorf("notices about the account: %v", kinds)
	}

	// More than a day later four of the devices are in use and one is
	// not: a new sign-in takes the place of that one.
	e.clock.Add(25 * time.Hour)
	for _, d := range devices[:4] {
		d.me()
	}
	admin.unlock(adminPassword)
	token3 := newInvite()
	newcomer := e.join(token3, uaIPhone)
	if newcomer.me().Account.ID != account {
		t.Errorf("the sixth device is not signed in")
	}
	devices[4].get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	for i, d := range devices[:4] {
		if d.me().Account.ID != account {
			t.Errorf("device %d, in use, was signed out", i+1)
		}
	}
	detail := admin.accountDetail(account)
	if detail.Account.Devices != auth.MaxDevices || len(detail.Devices) != auth.MaxDevices {
		t.Errorf("devices after the replacement: %+v", detail)
	}
	admin.get("/api/admin/notices?limit=1").ok().into(&notices)
	if len(notices.Notices) != 1 || notices.Notices[0].Kind != auth.NoticeNewDevice || notices.Notices[0].Replaced != "Chrome · Android" {
		t.Errorf("the notice about the replacement: %+v", notices.Notices)
	}

	// The administrator signs one device out; its cookie is dead at once.
	victim := devices[0]
	id := victim.me().Device.ID
	admin.post("/api/admin/accounts/"+account+"/devices/"+id+"/signout", nil).ok()
	victim.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	admin.post("/api/admin/accounts/"+account+"/devices/"+id+"/signout", nil).refused(http.StatusNotFound, CodeNotFound)
	if n := admin.accountDetail(account).Account.Devices; n != auth.MaxDevices-1 {
		t.Errorf("%d devices after signing one out", n)
	}
}

func TestDisableAccount(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	account, token := e.invite(admin, "Kiss Mária", auth.RoleEditor)
	phone, pc := e.join(token, uaPixel), e.join(token, uaWindows)
	phone.me()

	var out accountOnlyJSON
	admin.post("/api/admin/accounts/"+account+"/disable", nil).ok().into(&out)
	if !out.Account.Disabled || out.Account.Devices != 0 {
		t.Errorf("the disabled account: %+v", out.Account)
	}
	// Every device is out at once, for reading and for writing.
	for _, d := range []*client{phone, pc} {
		d.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
		d.get("/api/tree").refused(http.StatusUnauthorized, CodeNotSignedIn)
		d.post("/api/people/"+homePerson, map[string]any{"rev": e.rev(), "facts": map[string]any{"given": "X"}}).
			refused(http.StatusUnauthorized, CodeNotSignedIn)
	}
	// The invite is dead, and the answer does not even say whose it was.
	if got, r := e.browser(uaIPhone).press(token); got.Outcome != "disabled" || got.Name != "" || got.Contact != nil || r.setCookie != nil {
		t.Errorf("the invite of a disabled account: %s", r.raw)
	}
	admin.post("/api/admin/accounts/"+account+"/invite", nil).refused(http.StatusConflict, CodeAccountDisabled)
	if !e.audited(auth.EventAccountDisable, auth.OutcomeOK, "devices", "2") {
		t.Errorf("no audit entry for the disabling: %+v", e.audit())
	}

	// The last administrator cannot be disabled or demoted.
	admin.post("/api/admin/accounts/"+admin.account+"/disable", nil).refused(http.StatusConflict, CodeLastAdmin)
	admin.post("/api/admin/accounts/"+admin.account+"/role", map[string]string{"role": "editor"}).refused(http.StatusConflict, CodeLastAdmin)

	// Enabling brings nothing back: the account needs a new invite.
	admin.post("/api/admin/accounts/"+account+"/enable", nil).ok().into(&out)
	if out.Account.Disabled || out.Account.Devices != 0 {
		t.Errorf("the enabled account: %+v", out.Account)
	}
	phone.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	if got, _ := e.browser(uaIPhone).press(token); got.Outcome != "unknown" || got.Name != "" {
		t.Errorf("the old invite after enabling: %+v", got)
	}
	var inv invitedJSON
	admin.post("/api/admin/accounts/"+account+"/invite", nil).ok().into(&inv)
	back := e.join(e.tokenOf(inv.Invite.Link), uaPixel)
	if back.me().Account.ID != account {
		t.Errorf("not signed in after the new invite")
	}
	admin.post("/api/admin/accounts/a0000000000/disable", nil).refused(http.StatusNotFound, CodeNotFound)
}

// Enabling an account issues no invite, also when it was made
// an administrator while it was disabled (that answer carries none either).
// docs/API.md, Accounts, says so; the link comes from POST …/invite.
func TestEnableIssuesNoInvite(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	account, token := e.invite(admin, "Fehér Klára", auth.RoleEditor)
	e.join(token, uaPixel)
	admin.post("/api/admin/accounts/"+account+"/disable", nil).ok()
	promoted := admin.post("/api/admin/accounts/"+account+"/role", map[string]string{"role": "admin"}).ok()
	var out roleChangedJSON
	promoted.into(&out)
	if out.Invite != nil || strings.Contains(promoted.raw, "/join#") {
		t.Errorf("promoting a disabled account issued an invite: %s", promoted.raw)
	}
	enabled := admin.post("/api/admin/accounts/"+account+"/enable", nil).ok()
	var acc accountOnlyJSON
	enabled.into(&acc)
	if acc.Account.Disabled || acc.Account.Role != "admin" || strings.Contains(enabled.raw, "/join#") ||
		(acc.Account.Invite != nil && acc.Account.Invite.Expires.After(e.clock.Now())) {
		t.Errorf("enabling issued or revived an invite: %s", enabled.raw)
	}
	if got, r := e.browser(uaIPhone).press(token); got.Me != nil || r.setCookie != nil {
		t.Errorf("the old link works after enabling: %+v", got)
	}
	var inv invitedJSON
	admin.post("/api/admin/accounts/"+account+"/invite", nil).ok().into(&inv)
	if !strings.Contains(inv.Invite.Link, "/join#") {
		t.Errorf("no link from POST …/invite: %+v", inv)
	}
}

func TestRoleChangeRotatesSessions(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	account, token := e.invite(admin, "Kiss Mária", auth.RoleEditor)
	member := e.join(token, uaPixel)
	edit := func(c *client) *reply {
		return c.post("/api/people/"+homePerson, map[string]any{"rev": e.rev(), "facts": map[string]any{"note": "x" + e.clock.Now().String()}})
	}
	edit(member).ok()
	old := member.cookie

	var out accountOnlyJSON
	admin.post("/api/admin/accounts/"+account+"/role", map[string]string{"role": "viewer"}).ok().into(&out)
	if out.Account.Role != auth.RoleViewer || out.Account.Devices != 1 {
		t.Errorf("after the role change: %+v", out.Account)
	}
	admin.post("/api/admin/accounts/"+account+"/role", map[string]string{"role": "owner"}).refused(http.StatusBadRequest, CodeInvalidInput)

	// The device's next request: the new role holds, the device stays
	// signed in, and it is handed a new session id.
	var me meJSON
	r := member.get("/api/me").ok().into(&me)
	if me.Account.Role != auth.RoleViewer {
		t.Errorf("role at the next request: %q", me.Account.Role)
	}
	if r.setCookie == nil || r.setCookie.Value == old || member.cookie == old {
		t.Fatalf("no new session id after the role change")
	}
	fresh := member.cookie

	// A response that got lost costs nothing: until the browser comes
	// back with the new value the old one is still good, has the new
	// role too, and is offered the same new value again.
	stale := &client{e: e, cookie: old, ua: uaPixel, ip: member.ip}
	r = stale.get("/api/me").ok().into(&me)
	if me.Account.Role != auth.RoleViewer || r.setCookie == nil || r.setCookie.Value != fresh {
		t.Errorf("the old cookie value before the new one was used: role %q, cookie set %v", me.Account.Role, r.setCookie != nil)
	}
	edit(&client{e: e, cookie: old, ua: uaPixel, ip: member.ip}).refused(http.StatusForbidden, CodeForbidden)

	// Once the browser has come back with the new value, the old one has
	// two minutes left.
	member.cookie = fresh
	member.get("/api/me").ok()
	edit(member).refused(http.StatusForbidden, CodeForbidden)
	(&client{e: e, cookie: old, ua: uaPixel, ip: member.ip}).get("/api/me").ok()
	e.clock.Add(2*time.Minute + time.Second)
	(&client{e: e, cookie: old, ua: uaPixel, ip: member.ip}).get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	member.get("/api/me").ok()
	if n := admin.accountDetail(account).Account.Devices; n != 1 {
		t.Errorf("%d devices after the rotation, want 1", n)
	}

	// Promoted to administrator: the account is signed out on all its
	// devices, and the answer carries the link its owner signs in with
	// again. A device that was signed in to the editor's account does not
	// become an administrator's device, and cannot set the admin password.
	var promoted roleChangedJSON
	admin.post("/api/admin/accounts/"+account+"/role", map[string]string{"role": "admin"}).ok().into(&promoted)
	if promoted.Invite == nil || promoted.SignedOut != 1 || promoted.Account.Role != auth.RoleAdmin || promoted.Account.Devices != 0 ||
		!strings.HasPrefix(promoted.Invite.Link, "https://"+testHost+"/join#") {
		t.Fatalf("the answer to a promotion: %+v", promoted)
	}
	member.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	member.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).refused(http.StatusUnauthorized, CodeNotSignedIn)
	member = e.join(e.tokenOf(promoted.Invite.Link), uaPixel)
	// The role alone opens nothing that needs the admin password.
	var su stepUpJSON
	member.get("/api/admin/stepup").ok().into(&su)
	if su.Active || su.HasPassword || !su.CanSetPassword {
		t.Errorf("a fresh administrator: %+v", su)
	}
	member.get("/api/admin/accounts").refused(http.StatusForbidden, CodeStepUpRequired)
	member.post("/api/admin/accounts", map[string]string{"name": "Valaki Más"}).refused(http.StatusForbidden, CodeStepUpRequired)
	su = stepUpJSON{}
	member.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).ok().into(&su)
	if !su.Active || su.CanSetPassword {
		t.Errorf("after setting a password: %+v", su)
	}
	member.get("/api/admin/accounts").ok()
	member.post("/api/admin/accounts", map[string]string{"name": "Valaki Más"}).ok()

	// Demoted again: the admin window is closed at once, on the very next
	// request, and stays closed after a new promotion.
	promoted = roleChangedJSON{}
	admin.post("/api/admin/accounts/"+account+"/role", map[string]string{"role": "editor"}).ok().into(&promoted)
	if promoted.Invite != nil || promoted.SignedOut != 0 {
		t.Errorf("the answer to a demotion: %+v", promoted)
	}
	member.post("/api/admin/accounts", map[string]string{"name": "Még Valaki"}).refused(http.StatusForbidden, CodeForbidden)
	member.get("/api/admin/accounts").refused(http.StatusForbidden, CodeForbidden)
	promoted = roleChangedJSON{}
	admin.post("/api/admin/accounts/"+account+"/role", map[string]string{"role": "admin"}).ok().into(&promoted)
	member.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	member = e.join(e.tokenOf(promoted.Invite.Link), uaPixel)
	su = stepUpJSON{}
	member.get("/api/admin/stepup").ok().into(&su)
	if su.Active || !su.HasPassword || su.CanSetPassword {
		t.Errorf("promoted again: %+v", su)
	}
	member.post("/api/admin/accounts", map[string]string{"name": "Még Valaki"}).refused(http.StatusForbidden, CodeStepUpRequired)

	if !e.audited(auth.EventRoleChange, auth.OutcomeOK, "from", "editor", "to", "viewer") {
		t.Errorf("no audit entry for the role change")
	}
	if !e.audited(auditEventRefused, auth.OutcomeRefused, auditDetailRoute, "POST /api/people/{id}", auditDetailReason, CodeForbidden) {
		t.Errorf("no audit entry for the viewer's refused edit: %+v", e.audit())
	}
	if !e.audited(auditEventRefused, auth.OutcomeRefused, auditDetailRoute, "POST /api/admin/accounts", auditDetailReason, CodeStepUpRequired) {
		t.Errorf("no audit entry for the administrator without the admin window")
	}
}

func TestStepUp(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	_, token := e.bootstrap("Kovács Géza")
	a := e.join(token, uaWindows)
	newAccount := map[string]string{"name": "Kiss Mária"}

	// Right after joining: an administrator, no password, nothing open.
	if me := a.me(); me.StepUp.Active || me.StepUp.HasPassword || me.Account.Role != auth.RoleAdmin || me.UnreadNotices == nil {
		t.Errorf("me of the first administrator: %+v", me)
	}
	a.post("/api/admin/accounts", newAccount).refused(http.StatusForbidden, CodeStepUpRequired)
	a.post("/api/admin/stepup", map[string]string{"password": adminPassword}).refused(http.StatusConflict, CodeNoPassword)

	// Passwords that are refused.
	for pw, code := range map[string]string{
		"":                            CodePasswordTooShort,
		"rövid jelszó":                CodePasswordTooShort,
		"aaaaaaaaaaaaaaaaaaaaaa":      CodePasswordWeak,
		"jelszo jelszo jelszo 12345":  CodePasswordWeak,
		strings.Repeat("kék ló ", 40): CodePasswordTooLong,
	} {
		a.post("/api/admin/stepup/password", map[string]string{"new": pw}).refused(http.StatusBadRequest, code)
	}
	if me := a.me(); me.StepUp.HasPassword {
		t.Fatalf("a refused password was set")
	}

	// The first password needs no other proof, and opens the window.
	var su stepUpJSON
	a.post("/api/admin/stepup/password", map[string]string{"new": adminPassword}).ok().into(&su)
	if !su.Active || !su.HasPassword || su.Remaining != 1800 || su.Until == nil || !su.Until.Equal(e.clock.Now().Add(30*time.Minute)) {
		t.Errorf("after setting the first password: %+v", su)
	}
	a.post("/api/admin/accounts", newAccount).ok()
	if me := a.me(); !me.StepUp.Active || !me.StepUp.HasPassword || me.StepUp.Remaining != 1800 {
		t.Errorf("me with the window open: %+v", me.StepUp)
	}

	// A second device of the same administrator has no window.
	b := e.join(token, uaPixel)
	if me := b.me(); me.StepUp.Active || !me.StepUp.HasPassword {
		t.Errorf("the second device: %+v", me.StepUp)
	}
	b.post("/api/admin/accounts", newAccount).refused(http.StatusForbidden, CodeStepUpRequired)

	// Lock.
	a.post("/api/admin/stepup/end", nil).ok().into(&su)
	if su.Active || !su.HasPassword {
		t.Errorf("after locking: %+v", su)
	}
	a.post("/api/admin/accounts", newAccount).refused(http.StatusForbidden, CodeStepUpRequired)

	// A wrong password, then the wait: during it even the right password
	// is not looked at.
	r := a.post("/api/admin/stepup", map[string]string{"password": otherPassword}).refused(http.StatusForbidden, CodeWrongPassword)
	if _, f := r.errCode(); r.header.Get("Retry-After") != "1" || f["retryAfter"] != float64(1) {
		t.Errorf("wrong password: Retry-After %q, %s", r.header.Get("Retry-After"), r.raw)
	}
	r = a.post("/api/admin/stepup", map[string]string{"password": adminPassword}).refused(http.StatusTooManyRequests, CodeTooManyAttempts)
	if r.header.Get("Retry-After") != "1" {
		t.Errorf("during the wait: Retry-After %q", r.header.Get("Retry-After"))
	}
	if a.me().StepUp.Active {
		t.Fatalf("the window opened during the wait")
	}
	e.clock.Add(time.Second)
	a.post("/api/admin/stepup", map[string]string{"password": ""}).refused(http.StatusForbidden, CodeWrongPassword)
	e.clock.Add(2 * time.Second)
	a.post("/api/admin/stepup", map[string]string{"password": adminPassword}).ok().into(&su)
	if !su.Active {
		t.Errorf("after the right password: %+v", su)
	}
	a.post("/api/admin/accounts", newAccount).ok()

	// The window closes by itself after 30 minutes.
	e.clock.Add(30*time.Minute - time.Second)
	a.post("/api/admin/accounts", newAccount).ok()
	e.clock.Add(time.Second)
	a.post("/api/admin/accounts", newAccount).refused(http.StatusForbidden, CodeStepUpRequired)
	if me := a.me(); me.StepUp.Active || me.StepUp.Until != nil || me.StepUp.Remaining != 0 {
		t.Errorf("after 30 minutes: %+v", me.StepUp)
	}

	// Changing the password takes the current one.
	a.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).refused(http.StatusForbidden, CodeWrongPassword)
	e.clock.Add(time.Minute)
	a.post("/api/admin/stepup/password", map[string]string{"current": otherPassword, "new": otherPassword}).refused(http.StatusForbidden, CodeWrongPassword)
	e.clock.Add(time.Minute)
	a.post("/api/admin/stepup/password", map[string]string{"current": adminPassword, "new": otherPassword}).ok().into(&su)
	if !su.Active {
		t.Errorf("after changing the password: %+v", su)
	}
	a.post("/api/admin/stepup/end", nil).ok()
	a.post("/api/admin/stepup", map[string]string{"password": adminPassword}).refused(http.StatusForbidden, CodeWrongPassword)
	e.clock.Add(time.Minute)
	a.unlock(otherPassword)

	// Nobody but an administrator comes near a password check.
	ed := e.member(a, "Nagy Réka", auth.RoleEditor, uaPixel)
	vi := e.member(a, "Tóth Bence", auth.RoleViewer, uaIPhone)
	for _, c := range []*client{ed, vi} {
		c.get("/api/admin/stepup").refused(http.StatusForbidden, CodeForbidden)
		c.post("/api/admin/stepup", map[string]string{"password": otherPassword}).refused(http.StatusForbidden, CodeForbidden)
		c.post("/api/admin/stepup/password", map[string]string{"new": adminPassword}).refused(http.StatusForbidden, CodeForbidden)
		c.post("/api/admin/stepup/end", nil).refused(http.StatusForbidden, CodeForbidden)
		if me := c.me(); me.StepUp.Active || me.StepUp.HasPassword || me.UnreadNotices != nil {
			t.Errorf("me of a member: %+v", me)
		}
	}
	anon := e.browser(uaWindows)
	anon.post("/api/admin/stepup", map[string]string{"password": otherPassword}).refused(http.StatusUnauthorized, CodeNotSignedIn)

	if !e.audited(auth.EventStepUp, auth.OutcomeFailed) || !e.audited(auth.EventPasswordSet, auth.OutcomeOK, "what", "changed") {
		t.Errorf("the audit log lacks the failed step-up or the password change: %+v", e.audit())
	}
	for name, content := range e.dataFiles() {
		if strings.Contains(content, adminPassword) || strings.Contains(content, otherPassword) {
			t.Errorf("a password is in %s", name)
		}
	}
	if logs := e.logs.String(); strings.Contains(logs, adminPassword) || strings.Contains(logs, otherPassword) {
		t.Errorf("a password is in the server log")
	}
}

func TestSessionCookieSlidesAndEnds(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	m := e.member(admin, "Kiss Mária", auth.RoleViewer, uaPixel)
	value := m.cookie

	// Within ten minutes nothing is written and no cookie is sent.
	if r := m.get("/api/me").ok(); r.setCookie != nil {
		t.Errorf("a cookie was sent again within ten minutes")
	}
	// After that the cookie's own lifetime slides along with the session.
	e.clock.Add(11 * time.Minute)
	r := m.get("/api/me").ok()
	if r.setCookie == nil || r.setCookie.Value != value || r.setCookie.MaxAge != int(auth.SessionIdle/time.Second) ||
		!r.setCookie.Expires.Equal(e.clock.Now().Add(auth.SessionIdle)) {
		t.Errorf("the refreshed cookie: %v", r.setCookie)
	}
	if !strings.HasPrefix(r.header.Get("Set-Cookie"), "__Host-ft_session=") {
		t.Errorf("Set-Cookie: %q", r.header.Get("Set-Cookie"))
	}

	// Used every hundred days, the session ends 400 days after it began.
	for i := 0; i < 3; i++ {
		e.clock.Add(100 * day)
		m.get("/api/me").ok()
	}
	e.clock.Add(99 * day)
	r = m.get("/api/me").ok()
	if r.setCookie == nil || r.setCookie.MaxAge > int(day/time.Second) {
		t.Errorf("one day before the absolute end: cookie %v", r.setCookie)
	}
	e.clock.Add(day)
	m.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)

	// Unused for 180 days, a session ends as well.
	admin2 := e.browser(uaWindows)
	admin2.cookie = admin.cookie
	admin2.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
}

func TestSignOutAndPreferences(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	m := e.member(admin, "Kiss Mária", auth.RoleViewer, uaPixel)

	var me meJSON
	m.post("/api/me", map[string]string{"lang": "en", "textSize": "large"}).ok().into(&me)
	if me.Account.Lang != "en" || me.Account.TextSize != "large" {
		t.Errorf("after changing both: %+v", me.Account)
	}
	m.post("/api/me", map[string]string{"lang": "hu"}).ok().into(&me)
	if me.Account.Lang != "hu" || me.Account.TextSize != "large" {
		t.Errorf("after changing the language only: %+v", me.Account)
	}
	if got := m.me().Account; got.Lang != "hu" || got.TextSize != "large" {
		t.Errorf("preferences were not kept: %+v", got)
	}
	r := m.post("/api/me", map[string]string{"lang": "de"}).refused(http.StatusBadRequest, CodeInvalidInput)
	if _, f := r.errCode(); f["field"] != "lang" {
		t.Errorf("invalid language: %s", r.raw)
	}
	r = m.post("/api/me", map[string]string{"textSize": "huge"}).refused(http.StatusBadRequest, CodeInvalidInput)
	if _, f := r.errCode(); f["field"] != "textSize" {
		t.Errorf("invalid text size: %s", r.raw)
	}
	// A member changes nothing else about themselves.
	m.post("/api/me", map[string]string{"role": "admin"}).refused(http.StatusBadRequest, CodeInvalidJSON)
	m.post("/api/me", map[string]string{"name": "Más Valaki"}).refused(http.StatusBadRequest, CodeInvalidJSON)

	value := m.cookie
	r = m.post("/api/signout", nil).ok()
	if r.setCookie == nil || r.setCookie.MaxAge >= 0 || r.setCookie.Value != "" || m.cookie != "" {
		t.Errorf("signing out did not clear the cookie: %v", r.setCookie)
	}
	m.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	m.cookie = value
	m.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	m.post("/api/signout", nil).refused(http.StatusUnauthorized, CodeNotSignedIn)
	if got := admin.accountDetail(me.Account.ID).Account; got.State != auth.StateSignedOut || got.Devices != 0 {
		t.Errorf("the account after signing out: %+v", got)
	}
}

// A family link through HTTP: an editor's invite works for 180 days from
// the moment it was made, on more than three devices; the invite object
// says so (state and expires); at 180 days the personal "expired" answer.
func TestFamilyLinkThroughHTTP(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	made := e.clock.Now()
	account, token := e.invite(admin, "Kiss Mária", auth.RoleEditor)
	if inv := admin.accountDetail(account).Account.Invite; inv == nil || inv.State != auth.InviteUnused || !inv.Expires.Equal(made.Add(180*day)) {
		t.Errorf("a new family link: %+v", inv)
	}
	e.join(token, uaWindows)
	e.clock.Add(2 * day)
	for _, ua := range []string{uaPixel, uaIPhone, uaWindows} {
		if me := e.join(token, ua).me(); me.Account.ID != account || me.Account.Role != auth.RoleEditor {
			t.Errorf("me after joining: %+v", me)
		}
	}
	admin.unlock(adminPassword)
	if st := admin.accountDetail(account); st.Account.Devices != 4 || st.Account.Invite.State != auth.InviteOpen ||
		st.Account.Invite.Uses != 4 || !st.Account.Invite.Expires.Equal(made.Add(180*day)) {
		t.Errorf("after four devices in two days: %+v / %+v", st.Account, st.Account.Invite)
	}
	e.clock.Add(made.Add(180 * day).Sub(e.clock.Now()))
	if out, r := e.browser(uaPixel).press(token); out.Outcome != "expired" || out.Name != "Kiss Mária" || r.setCookie != nil {
		t.Errorf("a family link at 180 days: %s", r.raw)
	}
	admin.unlock(adminPassword)
	if inv := admin.accountDetail(account).Account.Invite; inv.State != auth.InviteExpired || !inv.Expires.IsZero() {
		t.Errorf("a family link at 180 days: %+v", inv)
	}
}

// Links are built from FT_PUBLIC_URL, never from the Host of the request.
func TestInviteLinkComesFromThePublicURL(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	var out invitedJSON
	other := "family.example.org"
	admin.post("/api/admin/accounts", map[string]string{"name": "Kiss Mária"}, host(other), header("Origin", "https://"+other)).ok().into(&out)
	if !strings.HasPrefix(out.Invite.Link, "https://"+testHost+"/join#") {
		t.Errorf("an invite made through %s has the link %q", other, out.Invite.Link[:40])
	}
	token := e.tokenOf(out.Invite.Link)
	if !out.Invite.Expires.Equal(e.clock.Now().Add(auth.FamilyInviteTTL)) {
		t.Errorf("invite expires %s", out.Invite.Expires)
	}
	// The link is shown once: no later answer has the token.
	for _, target := range []string{"/api/admin/accounts", "/api/admin/accounts/" + out.Account.ID, "/api/admin/audit", "/api/admin/notices"} {
		if r := admin.get(target).ok(); strings.Contains(r.raw, token) {
			t.Errorf("%s shows the invite's token", target)
		}
	}
}

func TestAccountsNoticesAndSettings(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()

	// An account linked to a person of the tree, by id.
	var inv invitedJSON
	admin.post("/api/admin/accounts", map[string]any{"name": "  Kiss   Mária ", "role": "viewer", "lang": "en", "textSize": "large", "person": homePerson}).ok().into(&inv)
	acc := inv.Account
	if acc.Name != "Kiss Mária" || acc.Role != auth.RoleViewer || acc.Lang != "en" || acc.TextSize != "large" || acc.Person == nil || *acc.Person != homePerson ||
		acc.State != auth.StateNeverOpened || acc.CreatedBy != admin.account || acc.Disabled || acc.HasPassword {
		t.Errorf("the new account: %+v", acc)
	}
	mari := e.join(e.tokenOf(inv.Invite.Link), uaPixel)
	if me := mari.me(); me.Person == nil || *me.Person != homePerson || me.Account.Lang != "en" || me.Tree.State != "ready" {
		t.Errorf("me of a linked account: %+v", me)
	}
	// Defaults: an editor, in Hungarian, normal text, nobody in the tree.
	admin.post("/api/admin/accounts", map[string]any{"name": "Nagy Réka"}).ok().into(&inv)
	reka := inv.Account
	if reka.Role != auth.RoleEditor || reka.Lang != "hu" || reka.TextSize != "normal" || reka.Person != nil {
		t.Errorf("defaults of a new account: %+v", reka)
	}

	// Refused: nobody, somebody else's person, a bad name or role.
	bad := func(body map[string]any, status int, code, field string) {
		t.Helper()
		r := admin.post("/api/admin/accounts", body).refused(status, code)
		if _, f := r.errCode(); field != "" && f["field"] != field {
			t.Errorf("%v: %s, want field %s", body, r.raw, field)
		}
	}
	bad(map[string]any{"name": "Valaki", "person": "I99999"}, 400, CodeInvalidInput, "person")
	bad(map[string]any{"name": ""}, 400, CodeInvalidInput, "name")
	bad(map[string]any{"name": "Rossz‮Név"}, 400, CodeInvalidInput, "name")
	bad(map[string]any{"name": "Valaki", "role": "owner"}, 400, CodeInvalidInput, "role")
	bad(map[string]any{"name": "Valaki", "lang": "de"}, 400, CodeInvalidInput, "lang")
	r := admin.post("/api/admin/accounts", map[string]any{"name": "Valaki", "person": homePerson}).refused(http.StatusConflict, CodePersonTaken)
	if _, f := r.errCode(); f["account"] != acc.ID {
		t.Errorf("person-taken: %s", r.raw)
	}

	// Changing an account.
	var one accountOnlyJSON
	admin.post("/api/admin/accounts/"+reka.ID, map[string]any{"name": "Nagyné Kiss Réka", "textSize": "large", "person": "I27"}).ok().into(&one)
	if one.Account.Name != "Nagyné Kiss Réka" || one.Account.TextSize != "large" || one.Account.Lang != "hu" || one.Account.Person == nil || *one.Account.Person != "I27" {
		t.Errorf("the changed account: %+v", one.Account)
	}
	admin.post("/api/admin/accounts/"+reka.ID, map[string]any{"person": homePerson}).refused(http.StatusConflict, CodePersonTaken)
	admin.post("/api/admin/accounts/"+reka.ID, map[string]any{"person": "F1"}).refused(http.StatusBadRequest, CodeInvalidInput)
	admin.post("/api/admin/accounts/"+reka.ID, map[string]any{"person": ""}).ok().into(&one)
	if one.Account.Person != nil || one.Account.Name != "Nagyné Kiss Réka" {
		t.Errorf("after removing the link: %+v", one.Account)
	}
	// A member's own link may be set again to the same person.
	admin.post("/api/admin/accounts/"+acc.ID, map[string]any{"person": homePerson}).ok()
	admin.post("/api/admin/accounts/a0000000000", map[string]any{"name": "Senki"}).refused(http.StatusNotFound, CodeNotFound)
	admin.post("/api/admin/accounts/a0000000000", map[string]any{"person": homePerson}).refused(http.StatusNotFound, CodeNotFound)
	admin.get("/api/admin/accounts/a0000000000").refused(http.StatusNotFound, CodeNotFound)
	admin.get("/api/admin/accounts/"+strings.Repeat("x", 300)).refused(http.StatusNotFound, CodeNotFound)

	// The list: everybody, oldest first, with their state.
	var list accountsJSON
	admin.get("/api/admin/accounts").ok().into(&list)
	if len(list.Accounts) != 3 || list.Accounts[0].ID != admin.account || !list.Accounts[0].HasPassword || list.Accounts[0].CreatedBy != "cli" ||
		list.Accounts[1].State != auth.StateSignedIn || list.Accounts[1].Devices != 1 || list.Accounts[2].State != auth.StateNeverOpened {
		t.Errorf("the list of accounts: %+v", list.Accounts)
	}
	detail := admin.accountDetail(admin.account)
	if len(detail.Devices) != 1 || !detail.Devices[0].Current || detail.Devices[0].Label != "Chrome · Windows" {
		t.Errorf("the administrator's own devices: %+v", detail.Devices)
	}
	if d := admin.accountDetail(acc.ID).Devices; len(d) != 1 || d[0].Current || d[0].Label != "Chrome · Android" {
		t.Errorf("a member's devices: %+v", d)
	}

	// The linked person is deleted: the account stays, the link is shown
	// as broken.
	admin.post("/api/people/"+homePerson+"/delete", map[string]any{"rev": e.rev()}).ok()
	if got := admin.accountDetail(acc.ID).Account; got.Person != nil || !got.PersonMissing {
		t.Errorf("the account of a deleted person: %+v", got)
	}
	if me := mari.me(); me.Person != nil {
		t.Errorf("me after the person was deleted: %+v", me)
	}

	// Notices: one per new device, shared between the administrators.
	var notices noticesJSON
	admin.get("/api/admin/notices").ok().into(&notices)
	if len(notices.Notices) != 3 || notices.Unread != 3 || notices.Notices[0].Kind != auth.NoticeNewDevice || notices.Notices[0].Account != acc.ID ||
		notices.Notices[0].Name != "Kiss Mária" || notices.Notices[0].Device != "Chrome · Android" {
		t.Errorf("notices: %+v", notices)
	}
	if n := admin.me().UnreadNotices; n == nil || *n != 3 {
		t.Errorf("unread notices in me: %v", n)
	}
	var marked markedJSON
	admin.post("/api/admin/notices/read", map[string]any{"ids": []int64{notices.Notices[0].ID}}).ok().into(&marked)
	if marked.Marked != 1 || marked.Unread != 2 {
		t.Errorf("marking one notice: %+v", marked)
	}
	admin.post("/api/admin/notices/read", map[string]any{"all": true}).ok().into(&marked)
	if marked.Marked != 2 || marked.Unread != 0 {
		t.Errorf("marking all notices: %+v", marked)
	}
	admin.post("/api/admin/notices/read", map[string]any{}).refused(http.StatusBadRequest, CodeInvalidInput)
	admin.post("/api/admin/notices/read", map[string]any{"all": true, "ids": []int64{1}}).refused(http.StatusBadRequest, CodeInvalidInput)
	admin.get("/api/admin/notices?limit=0").refused(http.StatusBadRequest, CodeInvalidInput)
	admin.get("/api/admin/notices?limit=x").refused(http.StatusBadRequest, CodeInvalidInput)
	admin.get("/api/admin/notices").ok().into(&notices)
	if notices.Unread != 0 || notices.Notices[0].Read.IsZero() || notices.Notices[0].ReadBy != admin.account {
		t.Errorf("notices after reading: %+v", notices.Notices[0])
	}

	// Settings: the contact of the expired-invite page.
	var settings settingsJSON
	admin.get("/api/admin/settings").ok().into(&settings)
	if !settings.Contact.IsZero() {
		t.Errorf("the contact of a new site: %+v", settings)
	}
	admin.post("/api/admin/settings", map[string]any{"contact": map[string]string{"name": "Kovács Géza", "phone": "hívj fel"}}).refused(http.StatusBadRequest, CodeInvalidInput)
	admin.post("/api/admin/settings", map[string]any{}).refused(http.StatusBadRequest, CodeInvalidInput)
	admin.post("/api/admin/settings", map[string]any{"contact": map[string]string{"name": "Kovács Géza", "phone": "+36 30 123 4567"}}).ok().into(&settings)
	admin.get("/api/admin/settings").ok().into(&settings)
	if settings.Contact.Name != "Kovács Géza" || settings.Contact.Phone != "+36 30 123 4567" {
		t.Errorf("the contact: %+v", settings)
	}
	admin.post("/api/admin/settings", map[string]any{"contact": map[string]string{"name": "", "phone": ""}}).ok().into(&settings)
	if !settings.Contact.IsZero() {
		t.Errorf("the contact after removing it: %+v", settings)
	}

	// A second administrator's forgotten password. Removing it signs the
	// account out everywhere and answers with a fresh link: a device that
	// stayed signed in could otherwise set the new password.
	admin.post("/api/admin/accounts/"+acc.ID+"/password/clear", nil).refused(http.StatusConflict, CodeNotAdmin)
	var promoted roleChangedJSON
	admin.post("/api/admin/accounts/"+reka.ID+"/role", map[string]string{"role": "admin"}).ok().into(&promoted)
	second := e.join(e.tokenOf(promoted.Invite.Link), uaWindows)
	second.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).ok()
	var cleared passwordClearedJSON
	admin.post("/api/admin/accounts/"+reka.ID+"/password/clear", nil).ok().into(&cleared)
	if cleared.Account.HasPassword || cleared.Account.Devices != 0 || cleared.SignedOut != 1 ||
		!strings.HasPrefix(cleared.Invite.Link, "https://"+testHost+"/join#") || cleared.Invite.Expires.IsZero() {
		t.Errorf("after clearing the password: %+v", cleared)
	}
	second.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	second.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).refused(http.StatusUnauthorized, CodeNotSignedIn)
	if got, _ := e.browser(uaWindows).press(e.tokenOf(promoted.Invite.Link)); got.Outcome != "expired" {
		t.Errorf("the earlier link after the clearing: %+v", got)
	}
	second = e.join(e.tokenOf(cleared.Invite.Link), uaWindows)
	var su stepUpJSON
	second.get("/api/admin/stepup").ok().into(&su)
	if su.Active || su.HasPassword || !su.CanSetPassword {
		t.Errorf("the second administrator after the clearing: %+v", su)
	}
	// A day after that link was opened the chance is gone: the device is
	// still signed in, and it takes a new link to set the password.
	e.clock.Add(auth.InviteWindow)
	su = stepUpJSON{}
	second.get("/api/admin/stepup").ok().into(&su)
	if su.Active || su.HasPassword || su.CanSetPassword {
		t.Errorf("the second administrator a day later: %+v", su)
	}
	second.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).refused(http.StatusForbidden, CodeFreshLinkRequired)
	second.post("/api/admin/stepup", map[string]string{"password": otherPassword}).refused(http.StatusConflict, CodeNoPassword)
	admin.unlock(adminPassword)
	admin.post("/api/admin/accounts/"+admin.account+"/password/clear", nil).refused(http.StatusForbidden, CodeForbidden)

	// The audit log: what the administrator did, by ids, newest first.
	var audit auditJSON
	admin.get("/api/admin/audit?event=account-create").ok().into(&audit)
	if len(audit.Entries) != 2 || audit.Entries[0].Target != reka.ID || audit.Entries[1].Target != acc.ID || audit.Entries[0].Actor != admin.account {
		t.Errorf("audit entries of account-create: %+v", audit.Entries)
	}
	admin.get("/api/admin/audit?limit=2&account=" + acc.ID).ok().into(&audit)
	if len(audit.Entries) != 2 {
		t.Errorf("audit entries about one account: %+v", audit.Entries)
	}
	admin.get("/api/admin/audit").ok().into(&audit)
	events := map[string]bool{}
	for _, en := range audit.Entries {
		events[en.Event] = true
	}
	for _, want := range []string{auth.EventBootstrap, auth.EventSignIn, auth.EventPasswordSet, auth.EventAccountCreate, auth.EventInviteCreate,
		auth.EventAccountUpdate, auth.EventRoleChange, auth.EventContactSet, auth.EventPasswordClear} {
		if !events[want] {
			t.Errorf("the audit log has no %q entry", want)
		}
	}
	for _, q := range []string{"limit=0", "limit=5000", "before=-1", "account=Kiss", "event=Account%20Create", "account=" + strings.Repeat("a", 500)} {
		admin.get("/api/admin/audit?"+q).refused(http.StatusBadRequest, CodeInvalidInput)
	}
	// No display name and no name from the tree is in the audit log.
	raw := admin.get("/api/admin/audit?limit=1000").ok().raw
	for _, name := range []string{"Kiss", "Mária", "Réka", "Géza", "Kovács"} {
		if strings.Contains(raw, name) {
			t.Errorf("the audit log contains the name %q", name)
		}
	}
}
