package auth

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- rules that need the tree ---------------------------------------------------------

// fakeTree answers what the tree's journal would.
type fakeTree struct {
	created map[string]struct {
		by   string
		when time.Time
	}
	latest map[string]int64
	err    error
}

func (f *fakeTree) CreatedBy(xref string) (string, time.Time, bool, error) {
	c, ok := f.created[xref]
	return c.by, c.when, ok, f.err
}

func (f *fakeTree) LatestChange(actor string) (int64, bool, error) {
	seq, ok := f.latest[actor]
	return seq, ok, f.err
}

func TestRoles(t *testing.T) {
	for _, r := range []Role{RoleViewer, RoleEditor, RoleAdmin} {
		if !r.Valid() || !r.AtLeast(RoleViewer) || !RoleAdmin.AtLeast(r) {
			t.Errorf("role %q", r)
		}
	}
	if RoleViewer.AtLeast(RoleEditor) || RoleEditor.AtLeast(RoleAdmin) || Role("").Valid() || Role("root").AtLeast(RoleViewer) ||
		RoleAdmin.AtLeast("") || RoleAdmin.AtLeast("root") {
		t.Error("role order")
	}

	var nobody *Identity
	wantErr(t, nobody.Require(RoleViewer), ErrNoSession)
	wantErr(t, nobody.RequireStepUp(), ErrNoSession)
	if nobody.StepUp() || nobody.Actor() != (Actor{}) {
		t.Error("nil identity")
	}
	viewer := &Identity{Account: Account{ID: "a1", Role: RoleViewer}}
	editor := &Identity{Account: Account{ID: "a2", Role: RoleEditor}}
	admin := &Identity{Account: Account{ID: "a3", Role: RoleAdmin}}
	unlocked := &Identity{Account: Account{ID: "a3", Role: RoleAdmin}, StepUpUntil: t0}
	if viewer.Require(RoleViewer) != nil || editor.Require(RoleEditor) != nil || admin.Require(RoleAdmin) != nil || admin.Require(RoleViewer) != nil {
		t.Error("a role does not allow what it should")
	}
	wantErr(t, viewer.Require(RoleEditor), ErrForbidden)
	wantErr(t, editor.Require(RoleAdmin), ErrForbidden)
	wantErr(t, editor.RequireStepUp(), ErrForbidden)
	wantErr(t, admin.RequireStepUp(), ErrStepUpRequired)
	if err := unlocked.RequireStepUp(); err != nil {
		t.Error(err)
	}
	wantErr(t, (&Identity{Account: Account{Role: "root"}}).Require(RoleViewer), ErrForbidden)
}

func TestEditorsDeleteOnlyWhatTheyAddedInTheLastDay(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, _ := e.join("Minta Mária", "", uaPixel)
	peter, _ := e.join("Próba Péter", RoleViewer, uaPixel)
	other, _ := e.join("Példa Panna", "", uaPixel)

	e.clock.Set(t0.Add(3 * day))
	now := e.clock.Now()
	tree := &fakeTree{created: map[string]struct {
		by   string
		when time.Time
	}{
		"I1": {maria.acc.ID, now.Add(-DeleteWindow + time.Nanosecond)}, // Mária's, just inside the day
		"I2": {maria.acc.ID, now.Add(-DeleteWindow)},                   // Mária's, a day old
		"I3": {other.acc.ID, now.Add(-time.Hour)},                      // somebody else's
		"I4": {admin.acc.ID, now.Add(-time.Hour)},                      // the administrator's own
		// I5 came with an import: nobody's.
	}}
	mariaID, peterID, adminID := e.auth(maria.cookie), e.auth(peter.cookie), e.auth(admin.cookie)
	if adminID.StepUp() {
		t.Fatal("the test needs an administrator without the admin window")
	}

	check := func(id *Identity, xref string, want error) {
		t.Helper()
		if err := e.svc.MayDeletePerson(id, tree, xref); !errors.Is(err, want) {
			t.Errorf("%s deleting %s: %v; want %v", id.Account.Role, xref, err, want)
		}
	}
	check(mariaID, "I1", nil)
	check(mariaID, "I2", ErrNotYours)
	check(mariaID, "I2", ErrForbidden) // ErrNotYours is a kind of ErrForbidden
	check(mariaID, "I3", ErrNotYours)
	check(mariaID, "I5", ErrNotYours)
	for _, xref := range []string{"I1", "I2", "I3", "I4", "I5"} {
		check(peterID, xref, ErrForbidden)
		check(nil, xref, ErrNoSession)
	}
	// An administrator without the password is an editor; with it,
	// anything goes.
	check(adminID, "I4", nil)
	check(adminID, "I1", ErrStepUpRequired)
	check(adminID, "I5", ErrStepUpRequired)
	e.stepUp(&admin)
	for _, xref := range []string{"I1", "I2", "I3", "I4", "I5"} {
		check(admin.id, xref, nil)
	}
	// A journal that cannot be read is an error, not a yes.
	tree.err = errors.New("journal unreadable")
	if err := e.svc.MayDeletePerson(mariaID, tree, "I1"); err == nil || errors.Is(err, ErrForbidden) {
		t.Fatalf("journal error: %v", err)
	}
}

func TestEverybodyUndoesOnlyTheirOwnLatestChange(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, _ := e.join("Minta Mária", "", uaPixel)
	peter, _ := e.join("Próba Péter", RoleViewer, uaPixel)
	other, _ := e.join("Példa Panna", "", uaPixel)
	tree := ChangesFunc(func(actor string) (int64, bool, error) {
		switch actor {
		case maria.acc.ID:
			return 12, true, nil
		case admin.acc.ID:
			return 15, true, nil
		}
		return 0, false, nil
	})

	check := func(id *Identity, seq int64, want error) {
		t.Helper()
		if err := e.svc.MayUndo(id, tree, seq); !errors.Is(err, want) {
			t.Errorf("%s undoing %d: %v; want %v", id.Account.Role, seq, err, want)
		}
	}
	check(maria.id, 12, nil)
	check(maria.id, 0, nil)           // "my latest"
	check(maria.id, 11, ErrNotYours)  // her own, but not her latest
	check(maria.id, 15, ErrNotYours)  // the administrator's
	check(other.id, 12, ErrNotYours)  // has made no change at all
	check(other.id, 0, nil)           // the tree will say there is nothing to undo
	check(peter.id, 0, ErrForbidden)  // viewers change nothing, so undo nothing
	check(peter.id, 12, ErrForbidden) //
	check(nil, 12, ErrNoSession)
	// An administrator undoes like anybody else: their own latest. Taking
	// back other people's changes is a different, admin action.
	check(admin.id, 15, nil)
	check(admin.id, 12, ErrNotYours)

	failing := &fakeTree{err: errors.New("journal unreadable")}
	if err := e.svc.MayUndo(maria.id, failing, 12); err == nil || errors.Is(err, ErrForbidden) {
		t.Fatalf("journal error: %v", err)
	}
}

// --- limiters ---------------------------------------------------------------------------

func TestLimiter(t *testing.T) {
	clock := &fakeClock{t: t0}
	l := NewLimiter(Rate{Burst: 3, Every: 10 * time.Second}, 100, clock.Now)
	for i := 0; i < 3; i++ {
		if ok, wait := l.Allow("a"); !ok || wait != 0 {
			t.Fatalf("action %d of the burst refused", i+1)
		}
	}
	ok, wait := l.Allow("a")
	if ok || wait != 10*time.Second {
		t.Fatalf("fourth action: %v, wait %v; want refused for 10s", ok, wait)
	}
	// Another key has a budget of its own.
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("another key was refused")
	}
	clock.Add(4 * time.Second)
	if ok, wait := l.Allow("a"); ok || wait != 6*time.Second {
		t.Fatalf("after 4s: %v, wait %v; want refused for 6s", ok, wait)
	}
	clock.Add(6 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("one action back after 10s")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("only one")
	}
	// The budget never grows beyond the burst.
	clock.Add(time.Hour)
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("action %d after an hour refused", i+1)
		}
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("more than the burst after an hour")
	}
}

func TestLimiterRemembersABoundedNumberOfKeys(t *testing.T) {
	clock := &fakeClock{t: t0}
	l := NewLimiter(Rate{Burst: 2, Every: time.Minute}, 50, clock.Now)
	// "busy" has used its budget up and keeps asking.
	l.Allow("busy")
	l.Allow("busy")
	for i := 0; i < 10000; i++ {
		clock.Add(time.Millisecond)
		l.Allow(fmt.Sprintf("key-%d", i))
		if i%10 == 0 {
			if ok, _ := l.Allow("busy"); ok && i < 5000 {
				t.Fatalf("the busy key got a fresh budget after %d other keys", i)
			}
		}
		if l.Len() > 50 {
			t.Fatalf("%d keys remembered; the bound is 50", l.Len())
		}
	}
	// Keys whose budget is full again are forgotten first.
	clock.Add(time.Hour)
	l.Allow("new")
	if l.Len() != 1 {
		t.Fatalf("%d keys after an idle hour; want only the new one", l.Len())
	}
}

func TestLimiterConcurrently(t *testing.T) {
	l := NewLimiter(Rate{Burst: 100, Every: time.Hour}, 10, nil)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				if ok, _ := l.Allow("k"); ok {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if allowed != 100 {
		t.Fatalf("%d actions allowed; the budget was 100", allowed)
	}
}

func TestServiceLimits(t *testing.T) {
	e := newEnv(t)
	count := func(allow func(string) (bool, time.Duration), key string) (n int, wait time.Duration) {
		for {
			ok, w := allow(key)
			if !ok {
				return n, w
			}
			n++
			if n > 10000 {
				t.Fatal("no limit")
			}
		}
	}
	if n, wait := count(e.svc.AllowEdit, "a1"); n != 60 || wait != 2*time.Second {
		t.Errorf("edits: %d then wait %v", n, wait)
	}
	if n, wait := count(e.svc.AllowUpload, "a1"); n != 30 || wait != 30*time.Second {
		t.Errorf("uploads: %d then wait %v", n, wait)
	}
	if n, wait := count(e.svc.AllowJoin, "203.0.113.7"); n != 10 || wait != 10*time.Second {
		t.Errorf("joins: %d then wait %v", n, wait)
	}
	// Each account, and each address, has its own.
	if ok, _ := e.svc.AllowEdit("a2"); !ok {
		t.Error("another account's edits are limited by the first")
	}
	if ok, _ := e.svc.AllowJoin("203.0.113.8"); !ok {
		t.Error("another address is limited by the first")
	}
	// One IPv6 /64 is one address.
	if n, _ := count(e.svc.AllowJoin, "2001:db8:1:2::1"); n != 10 {
		t.Errorf("joins from an IPv6 address: %d", n)
	}
	if ok, _ := e.svc.AllowJoin("2001:db8:1:2:aaaa:bbbb:cccc:dddd"); ok {
		t.Error("another address of the same /64 has a budget of its own")
	}
	if ok, _ := e.svc.AllowJoin("2001:db8:1:3::1"); !ok {
		t.Error("another /64 is limited by the first")
	}
	// The clock is the service's.
	e.clock.Add(10 * time.Second)
	if ok, _ := e.svc.AllowJoin("203.0.113.7"); !ok {
		t.Error("no join back after ten seconds")
	}

	for in, want := range map[string]string{
		"203.0.113.7":           "203.0.113.7",
		" 203.0.113.7 ":         "203.0.113.7",
		"::ffff:203.0.113.7":    "203.0.113.7",
		"2001:db8:1:2:3:4:5:6":  "2001:db8:1:2::/64",
		"fe80::1%eth0":          "fe80::/64",
		"":                      "invalid",
		"not an address":        "invalid",
		"203.0.113.7, 10.0.0.1": "invalid",
	} {
		if got := IPKey(in); got != want {
			t.Errorf("IPKey(%q) = %q; want %q", in, got, want)
		}
	}
}

// --- device labels ----------------------------------------------------------------------

func TestDeviceLabel(t *testing.T) {
	for ua, want := range map[string]string{
		uaWindows: "Chrome · Windows",
		uaPixel:   "Chrome · Android",
		uaIPhone:  "Safari · iPhone",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15":                                               "Safari · Mac",
		"Mozilla/5.0 (iPad; CPU OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/143.0.0.0 Mobile/15E148 Safari/604.1":                                   "Chrome · iPad",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:146.0) Gecko/20100101 Firefox/146.0":                                                                                    "Firefox · Windows",
		"Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:146.0) Gecko/20100101 Firefox/146.0":                                                                                      "Firefox · Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0":                                       "Edge · Windows",
		"Mozilla/5.0 (Linux; Android 15; SM-A546B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/28.0 Chrome/130.0.0.0 Mobile Safari/537.36":                          "Samsung Internet · Android",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36 OPR/125.0.0.0":                                       "Opera · Windows",
		"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36":                                                      "Chrome · ChromeOS",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 [FBAN/MessengerForiOS;FBAV/500.0.0]":                   "Messenger · iPhone",
		"Mozilla/5.0 (Linux; Android 16; Pixel 7 Build/X; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/143.0 Mobile Safari/537.36 [FB_IAB/FB4A;FBAV/500.0;]": "Facebook · Android",
		"Mozilla/5.0 (Linux; Android 16; Pixel 7 Build/X; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/143.0.0.0 Mobile Safari/537.36":                       "WebView · Android",
		"curl/8.5.0":                        "",
		"":                                  "",
		"<script>alert(1)</script> Windows": "Windows",
		strings.Repeat("x", 5000) + " Chrome/1 Windows": "",
	} {
		if got := DeviceLabel(ua); got != want {
			t.Errorf("DeviceLabel(%.60q) = %q; want %q", ua, got, want)
		}
	}
}

// --- audit log --------------------------------------------------------------------------

func TestAuditByHandlers(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, _ := e.invite("Minta Mária", "")

	err := e.svc.Audit(admin.actor(), "tree-import", OutcomeOK, "", map[string]string{
		"people": "214", "file": "import\x00with\ncontrol‮chars", "long": strings.Repeat("ő", 500), "empty": "",
	})
	if err != nil {
		t.Fatal(err)
	}
	a := e.lastAudit("tree-import")
	if a.Actor != admin.acc.ID || a.Session != admin.id.Device.ID || a.Device != "Chrome · Windows" || a.Outcome != OutcomeOK || !a.Time.Equal(t0) {
		t.Fatalf("entry: %+v", a)
	}
	if a.Detail["people"] != "214" || a.Detail["file"] != "importwithcontrolchars" || a.Detail["long"] != strings.Repeat("ő", 120) {
		t.Fatalf("detail: %+v", a.Detail)
	}
	if _, has := a.Detail["empty"]; has {
		t.Fatalf("detail: %+v", a.Detail)
	}
	if err := e.svc.Audit(admin.actor(), "revert", OutcomeFailed, maria.ID, nil); err != nil {
		t.Fatal(err)
	}
	if a := e.lastAudit("revert"); a.Target != maria.ID || a.Outcome != OutcomeFailed || a.Detail != nil {
		t.Fatalf("entry: %+v", a)
	}

	many := map[string]string{}
	for i := 0; i < 9; i++ {
		many[fmt.Sprintf("k%d", i)] = "v"
	}
	for name, call := range map[string]func() error{
		"event with a blank": func() error { return e.svc.Audit(admin.actor(), "tree import", OutcomeOK, "", nil) },
		"event in capitals":  func() error { return e.svc.Audit(admin.actor(), "Import", OutcomeOK, "", nil) },
		"empty event":        func() error { return e.svc.Audit(admin.actor(), "", OutcomeOK, "", nil) },
		"unknown outcome":    func() error { return e.svc.Audit(admin.actor(), "import", "great", "", nil) },
		"a name as target":   func() error { return e.svc.Audit(admin.actor(), "import", OutcomeOK, "Minta Mária", nil) },
		"bad detail key": func() error {
			return e.svc.Audit(admin.actor(), "import", OutcomeOK, "", map[string]string{"File Name": "x"})
		},
		"too many details": func() error { return e.svc.Audit(admin.actor(), "import", OutcomeOK, "", many) },
	} {
		if err := call(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := e.audit(AuditQuery{Event: "import"}); len(got) != 0 {
		t.Fatalf("refused entries were written: %+v", got)
	}
}

func TestAuditLogPagesAndFilters(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, _ := e.join("Minta Mária", "", uaPixel)
	for i := 0; i < 250; i++ {
		if err := e.svc.Audit(admin.actor(), "tick", OutcomeOK, "", map[string]string{"n": itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	all := e.audit(AuditQuery{Limit: 1000})
	first := e.audit(AuditQuery{})
	if len(first) != 100 || first[0].Seq != all[0].Seq || first[0].Detail["n"] != "249" {
		t.Fatalf("the newest hundred: %d entries, first %+v", len(first), first[0])
	}
	second := e.audit(AuditQuery{Before: first[99].Seq})
	if len(second) != 100 || second[0].Seq != first[99].Seq-1 {
		t.Fatalf("second page: %d entries, first %+v after %+v", len(second), second[0], first[99])
	}
	var seen int
	for before := int64(0); ; {
		page := e.audit(AuditQuery{Before: before, Limit: 70})
		if len(page) == 0 {
			break
		}
		seen += len(page)
		before = page[len(page)-1].Seq
	}
	if seen != len(all) || all[len(all)-1].Seq != 1 {
		t.Fatalf("paging saw %d of %d entries", seen, len(all))
	}

	about := e.audit(AuditQuery{Account: maria.acc.ID, Limit: 1000})
	if len(about) != 3 { // account-create, invite-create (target), sign-in (actor and target)
		t.Fatalf("entries about one account: %+v", about)
	}
	for _, a := range about {
		if a.Actor != maria.acc.ID && a.Target != maria.acc.ID {
			t.Fatalf("not about the account: %+v", a)
		}
	}
	if got := e.audit(AuditQuery{Event: EventSignIn, Limit: 1000}); len(got) != 2 {
		t.Fatalf("sign-ins: %+v", got)
	}

	// The numbers carry on after a restart.
	e.reopen()
	if err := e.svc.Audit(CLI(), "tick", OutcomeOK, "", nil); err != nil {
		t.Fatal(err)
	}
	if a := e.lastAudit("tick"); a.Seq != all[0].Seq+1 || a.Actor != "cli" {
		t.Fatalf("after a restart: %+v; the last number was %d", a, all[0].Seq)
	}
}

func TestAuditLogRotatesAndStaysSmall(t *testing.T) {
	// Small files, so that the test does not have to write 10 MB.
	defer func(n int64) { auditMaxBytes = n }(auditMaxBytes)
	if auditMaxBytes != 1<<20 || auditKeep != 8 {
		t.Fatalf("the audit log may take %d x %d bytes; logs/ holds 15 MB", auditKeep+1, auditMaxBytes)
	}
	auditMaxBytes = 4096
	e := newEnv(t)
	detail := map[string]string{}
	for i := 0; i < 8; i++ {
		detail[fmt.Sprintf("k%d", i)] = strings.Repeat("x", 120)
	}
	// About 1.2 kB an entry, three to a file: 60 of them are more than
	// twice what nine files hold.
	const entries = 60
	for i := 0; i < entries; i++ {
		if err := e.svc.Audit(CLI(), "fill", OutcomeOK, "", detail); err != nil {
			t.Fatal(err)
		}
	}
	var total int64
	files := 0
	for name, content := range e.allFiles() {
		if strings.HasPrefix(name, "logs/") {
			files++
			total += int64(len(content))
			if int64(len(content)) > auditMaxBytes {
				t.Errorf("%s is %d bytes", name, len(content))
			}
		}
	}
	if files != auditKeep+1 || total > int64(auditKeep+1)*auditMaxBytes {
		t.Fatalf("%d log files, %d bytes", files, total)
	}
	if st := e.svc.Status(); st.AuditErrors != 0 {
		t.Fatalf("audit errors: %+v", st)
	}
	newest := e.audit(AuditQuery{Limit: 1})
	if len(newest) != 1 || newest[0].Seq != entries {
		t.Fatalf("newest entry: %+v", newest)
	}
}

func TestAFloodOfBadTokensCannotFloodTheAuditLog(t *testing.T) {
	e := newEnv(t)
	_, inv := e.invite("Minta Mária", "")
	if _, err := e.svc.NewInvite(CLI(), e.svc.Accounts()[0].ID); err != nil { // ends inv
		t.Fatal(err)
	}
	for i := 0; i < 500; i++ {
		token, _ := e.svc.newToken()
		e.redeem(token, uaPixel, "")
	}
	unknown := 0
	for _, a := range e.audit(AuditQuery{Event: EventJoin, Limit: 1000}) {
		if a.Detail["reason"] == "unknown" {
			unknown++
		}
	}
	if unknown != joinAuditBurst {
		t.Fatalf("%d entries for 500 unknown tokens; want the burst of %d", unknown, joinAuditBurst)
	}
	// An invite that is recognised is still logged: it has a budget of its
	// own.
	e.redeem(inv.Token, uaPixel, "")
	if a := e.lastAudit(EventJoin); a.Detail["reason"] != "ended" {
		t.Fatalf("the recognised invite was not logged: %+v", a)
	}
	// Later the log says how many it left out.
	e.clock.Add(joinAuditEvery)
	token, _ := e.svc.newToken()
	e.redeem(token, uaPixel, "")
	if a := e.lastAudit(EventJoin); a.Detail["reason"] != "unknown" || a.Detail["suppressed"] != itoa(500-joinAuditBurst) {
		t.Fatalf("entry after the flood: %+v", a)
	}
}

// --- notices ----------------------------------------------------------------------------

func TestNoticesForEveryNewDevice(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	// Bootstrap's own sign-in and password are the first two.
	first := e.svc.Notices(0)
	if len(first) != 2 || first[0].Kind != NoticePasswordSet || first[1].Kind != NoticeNewDevice || first[1].Account != admin.acc.ID {
		t.Fatalf("notices after the administrator came in: %+v", first)
	}
	maria, inv := e.join("Minta Mária", "", uaPixel)
	e.clock.Add(time.Minute)
	e.signIn(inv.Token, uaIPhone)

	list := e.svc.Notices(0)
	if len(list) != 4 || e.svc.UnreadNotices() != 4 {
		t.Fatalf("%d notices, %d unread", len(list), e.svc.UnreadNotices())
	}
	newest := list[0]
	if newest.Kind != NoticeNewDevice || newest.Account != maria.acc.ID || newest.Device != "Safari · iPhone" ||
		!newest.Time.Equal(e.clock.Now()) || !newest.Unread() || newest.ID != 4 || !deviceIDRE.MatchString(newest.Session) {
		t.Fatalf("newest notice: %+v", newest)
	}
	// The notice names the device, so the administrator can sign it out.
	if err := e.svc.EndSession(admin.actor(), maria.acc.ID, newest.Session); err != nil {
		t.Fatal(err)
	}
	if got := e.svc.Notices(2); len(got) != 2 || got[0].ID != 4 || got[1].ID != 3 {
		t.Fatalf("Notices(2): %+v", got)
	}

	// Read and unread.
	n, err := e.svc.MarkNoticesRead(admin.actor(), 3, 4, 999)
	if err != nil || n != 2 || e.svc.UnreadNotices() != 2 {
		t.Fatalf("MarkNoticesRead = %d, %v; %d unread", n, err, e.svc.UnreadNotices())
	}
	list = e.svc.Notices(0)
	if list[0].Unread() || list[0].ReadBy != admin.acc.ID || !list[0].Read.Equal(e.clock.Now()) || !list[2].Unread() {
		t.Fatalf("after marking two as read: %+v", list)
	}
	if n, err := e.svc.MarkNoticesRead(admin.actor(), 3); err != nil || n != 0 {
		t.Fatalf("marking a read notice again = %d, %v", n, err)
	}
	// Not for members.
	_, err = e.svc.MarkNoticesRead(maria.actor())
	wantErr(t, err, ErrForbidden)

	// It is all on disk.
	e.reopen()
	if got := e.svc.Notices(0); len(got) != 4 || e.svc.UnreadNotices() != 2 || got[0].ReadBy != admin.acc.ID {
		t.Fatalf("after a restart: %+v", got)
	}
	if n, err := e.svc.MarkNoticesRead(CLI()); err != nil || n != 2 || e.svc.UnreadNotices() != 0 {
		t.Fatalf("marking all as read = %d, %v", n, err)
	}
	// New ones continue the numbering.
	e.signInAgain(maria.acc.ID, uaWindows)
	if got := e.svc.Notices(1); got[0].ID != 5 || !got[0].Unread() {
		t.Fatalf("after a restart, a new notice: %+v", got)
	}
}

func TestNoticesAreBounded(t *testing.T) {
	e := newEnv(t)
	var batch []Notice
	for i := 0; i < maxNotices; i++ {
		batch = append(batch, Notice{Kind: NoticeNewDevice, Account: "a0000000001"})
	}
	e.svc.addNotices(batch)
	if _, err := e.svc.MarkNoticesRead(CLI(), 5, 6, 7); err != nil {
		t.Fatal(err)
	}
	// Over the bound, the oldest that were read go first, then the oldest.
	e.svc.addNotices(batch[:5])
	list := e.svc.Notices(0)
	if len(list) != maxNotices {
		t.Fatalf("%d notices kept", len(list))
	}
	left := map[int64]bool{}
	for _, n := range list {
		left[n.ID] = true
	}
	for _, id := range []int64{5, 6, 7, 1, 2} {
		if left[id] {
			t.Errorf("notice %d was kept", id)
		}
	}
	for _, id := range []int64{3, 4, 8, maxNotices + 5} {
		if !left[id] {
			t.Errorf("notice %d was dropped", id)
		}
	}
	// A full disk loses none: they stay in memory until they can be written.
	e.diskFull(true)
	e.svc.addNotices(batch[:1])
	if st := e.svc.Status(); !st.Unsaved {
		t.Fatalf("status: %+v", st)
	}
	e.diskFull(false)
	if err := e.svc.Maintain(); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if got := e.svc.Notices(1); got[0].ID != maxNotices+6 {
		t.Fatalf("newest notice after a restart: %+v", got[0])
	}
}

// --- settings ---------------------------------------------------------------------------

func TestContact(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	if !e.svc.Contact().IsZero() {
		t.Fatal("a contact before one was set")
	}
	for name, c := range map[string]Contact{
		"name":       {Name: "", Phone: "+36 30 123 4567"},
		"name ":      {Name: strings.Repeat("x", MaxNameLen+1), Phone: "+36 30 123 4567"},
		"phone":      {Name: "Teszt Elek", Phone: ""},
		"phone ":     {Name: "Teszt Elek", Phone: "call me"},
		"phone  ":    {Name: "Teszt Elek", Phone: "+36 30 123 4567;ext=1"},
		"phone   ":   {Name: "Teszt Elek", Phone: "12345"},
		"phone    ":  {Name: "Teszt Elek", Phone: "javascript:alert(1)"},
		"phone     ": {Name: "Teszt Elek", Phone: "+36 30 123 4567 89 01 23 45 67"},
	} {
		err := e.svc.SetContact(admin.actor(), c)
		var ie *InvalidError
		if !errors.As(err, &ie) || ie.Field != strings.TrimSpace(name) {
			t.Errorf("%+v: %v; want invalid %s", c, err, strings.TrimSpace(name))
		}
	}
	for _, phone := range []string{"+36 30 123 4567", "06-30/123-4567", "(06 1) 234 5678", "+3630.123.4567"} {
		if err := e.svc.SetContact(admin.actor(), Contact{Name: " Teszt  Elek ", Phone: phone}); err != nil {
			t.Errorf("%q refused: %v", phone, err)
		}
		if got := e.svc.Contact(); got.Name != "Teszt Elek" || got.Phone != phone {
			t.Errorf("contact = %+v", got)
		}
	}
	e.reopen()
	if got := e.svc.Contact(); got.Phone != "+3630.123.4567" {
		t.Fatalf("contact after a restart: %+v", got)
	}
	// A full disk: refused, and the old contact stays.
	e.diskFull(true)
	if err := e.svc.SetContact(CLI(), Contact{Name: "Példa Panna", Phone: "+36 1 234 5678"}); err == nil {
		t.Fatal("contact saved on a full disk")
	}
	if got := e.svc.Contact(); got.Name != "Teszt Elek" {
		t.Fatalf("contact after a failed save: %+v", got)
	}
	e.diskFull(false)
	// Removing it.
	if err := e.svc.SetContact(CLI(), Contact{}); err != nil {
		t.Fatal(err)
	}
	if !e.svc.Contact().IsZero() {
		t.Fatal("contact not removed")
	}
}
