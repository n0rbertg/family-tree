package auth

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// The administrator's rule. A family link's is in family_test.go.
func TestInviteWaitsThirtyDaysForItsFirstUse(t *testing.T) {
	e := newEnv(t)
	if klara, _ := e.invite("Kertész Klára", ""); klara.Role != RoleEditor {
		t.Fatalf("default role = %q; invited relatives are editors", klara.Role)
	}
	maria, inv := e.invite("Minta Mária", RoleAdmin)
	if inv.State != InviteUnused || !inv.Expires.Equal(t0.Add(InviteTTL)) {
		t.Fatalf("new invite: state %q, expires %v", inv.State, inv.Expires)
	}
	if st := e.status(maria.ID); st.State != StateNeverOpened || st.Devices != 0 || !st.LastSeen.IsZero() {
		t.Fatalf("status before first use: %+v", st)
	}

	// The last moment of the thirty days.
	e.clock.Set(t0.Add(InviteTTL - time.Nanosecond))
	if st := e.status(maria.ID); st.Invite.State != InviteUnused {
		t.Fatalf("invite state one nanosecond before the end: %q", st.Invite.State)
	}
	res := e.redeem(inv.Token, uaPixel, "")
	wantOutcome(t, res, RedeemOK)
	if res.Identity.Account.ID != maria.ID || res.Identity.Device.Label != "Chrome · Android" || res.Reused {
		t.Fatalf("identity after sign-in: %+v", res.Identity)
	}
	st := e.status(maria.ID)
	if st.State != StateSignedIn || st.Devices != 1 || !st.FirstSignIn.Equal(e.clock.Now()) || !st.LastSeen.Equal(e.clock.Now()) {
		t.Fatalf("status after first use: %+v", st)
	}
	if st.Invite.State != InviteOpen || st.Invite.Uses != 1 || !st.Invite.Expires.Equal(e.clock.Now().Add(InviteWindow)) {
		t.Fatalf("invite after first use: %+v", st.Invite)
	}

	// Exactly thirty days: too late.
	e.clock.Set(t0)
	peter, inv2 := e.invite("Próba Péter", RoleAdmin)
	e.clock.Set(t0.Add(InviteTTL))
	res = e.redeem(inv2.Token, uaPixel, "")
	wantOutcome(t, res, RedeemExpired)
	if res.Name != "Próba Péter" || res.Identity != nil || res.Token != "" || res.Reused {
		t.Fatalf("an expired invite gives the name and nothing else: %+v", res)
	}
	if st := e.status(peter.ID); st.State != StateNeverOpened || st.Invite.State != InviteExpired || st.Invite.Uses != 0 || !st.Invite.Expires.IsZero() {
		t.Fatalf("status of the expired invite: %+v / %+v", st, st.Invite)
	}
	if a := e.lastAudit(EventJoin); a.Outcome != OutcomeRefused || a.Target != peter.ID || a.Detail["reason"] != "expired" || a.Actor != "" {
		t.Fatalf("audit of the refusal: %+v", a)
	}
}

func TestInviteSignsInThreeDevicesWithinADay(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.invite("Minta Mária", RoleAdmin)

	e.clock.Set(t0.Add(5 * day))
	first := e.clock.Now()
	c1 := e.signIn(inv.Token, uaPixel)

	// The second device at the last moment of the 24 hours.
	e.clock.Set(first.Add(InviteWindow - time.Nanosecond))
	c2 := e.signIn(inv.Token, uaWindows)

	// The third exactly 24 hours after the first: too late, although a
	// slot is left.
	e.clock.Set(first.Add(InviteWindow))
	res := e.redeem(inv.Token, uaIPhone, "")
	wantOutcome(t, res, RedeemExpired)
	if res.Name != "Minta Mária" {
		t.Fatalf("name = %q", res.Name)
	}
	st := e.status(maria.ID)
	if st.Invite.State != InviteSpent || st.Invite.Uses != 2 || st.Devices != 2 {
		t.Fatalf("after the window: %+v / %+v", st, st.Invite)
	}
	if a := e.lastAudit(EventJoin); a.Detail["reason"] != "spent" {
		t.Fatalf("audit reason = %q", a.Detail["reason"])
	}
	// The devices that did sign in are not affected by the invite ending.
	e.auth(c1)
	e.auth(c2)

	// A fresh invite: three devices at once, the fourth is one too many.
	e.clock.Set(t0.Add(10 * day))
	peter, inv2 := e.invite("Próba Péter", RoleAdmin)
	for i, ua := range []string{uaPixel, uaWindows, uaIPhone} {
		e.clock.Add(time.Minute)
		res := e.redeem(inv2.Token, ua, "")
		wantOutcome(t, res, RedeemOK)
		if got := e.status(peter.ID).Invite.Uses; got != i+1 {
			t.Fatalf("uses after device %d = %d", i+1, got)
		}
	}
	e.clock.Add(time.Minute)
	res = e.redeem(inv2.Token, uaPixel, "")
	wantOutcome(t, res, RedeemExpired)
	if st := e.status(peter.ID); st.Invite.State != InviteSpent || st.Invite.Uses != 3 || st.Devices != 3 {
		t.Fatalf("after three devices: %+v / %+v", st, st.Invite)
	}
}

func TestInviteUsedOnItsLastDayStillOpensADay(t *testing.T) {
	e := newEnv(t)
	_, inv := e.invite("Minta Mária", RoleAdmin)
	e.clock.Set(t0.Add(InviteTTL - time.Second))
	e.signIn(inv.Token, uaPixel)
	// More than thirty days after it was made, but within 24 hours of its
	// first use.
	e.clock.Add(23 * time.Hour)
	e.signIn(inv.Token, uaWindows)
	e.clock.Add(time.Hour)
	wantOutcome(t, e.redeem(inv.Token, uaIPhone, ""), RedeemExpired)
}

func TestRedeemUnknownTokenSaysNothing(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.join("Minta Mária", "", uaPixel)

	other, err := e.svc.newToken()
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{
		"well-formed but unknown": other,
		"empty":                   "",
		"short":                   "abc",
		"long":                    strings.Repeat("A", 4096),
		"bad character":           inv.Token[:42] + "!",
		"padded":                  inv.Token + "=",
		"a session cookie":        maria.cookie,
		"the stored hash":         hashToken(kindInvite, inv.Token)[:43],
	} {
		res := e.redeem(token, uaWindows, "")
		if res != (RedeemResult{Outcome: RedeemUnknown}) {
			t.Errorf("%s: %+v; want only the outcome %q", name, res, RedeemUnknown)
		}
	}
	a := e.lastAudit(EventJoin)
	if a.Detail["reason"] != "unknown" || a.Target != "" || a.Actor != "" || a.Device != "Chrome · Windows" {
		t.Fatalf("audit of an unknown token: %+v", a)
	}
	if st := e.status(maria.acc.ID); st.Devices != 1 || st.Invite.Uses != 1 {
		t.Fatalf("an unknown token changed something: %+v", st)
	}
}

func TestNewInviteReplacesTheOldAndAdminCanEndOne(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, old := e.join("Minta Mária", "", uaPixel)

	// The old invite is still open (one device, same day). A new one ends it.
	fresh, err := e.svc.NewInvite(admin.actor(), maria.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Token == old.Token || fresh.ID == old.ID || fresh.CreatedBy != admin.acc.ID {
		t.Fatalf("new invite: %+v", fresh.InviteInfo)
	}
	res := e.redeem(old.Token, uaWindows, "")
	wantOutcome(t, res, RedeemExpired)
	if res.Name != "Minta Mária" {
		t.Fatalf("name = %q", res.Name)
	}
	if a := e.lastAudit(EventJoin); a.Detail["reason"] != "ended" || a.Detail["invite"] != old.ID {
		t.Fatalf("audit: %+v", a)
	}
	e.auth(maria.cookie) // the device that came in with the old invite stays
	c2 := e.signIn(fresh.Token, uaWindows)

	// The administrator ends the new one.
	ended, err := e.svc.EndInvite(admin.actor(), maria.acc.ID)
	if err != nil || !ended {
		t.Fatalf("EndInvite = %v, %v", ended, err)
	}
	// A link that was ended on purpose says nothing to whoever holds it.
	if res := e.redeem(fresh.Token, uaIPhone, ""); res.Outcome != RedeemUnknown || res.Name != "" {
		t.Fatalf("an invite the administrator ended: %+v", res)
	}
	if st := e.status(maria.acc.ID); st.Invite.State != InviteEnded || st.Invite.Ended.IsZero() || st.Devices != 2 {
		t.Fatalf("after EndInvite: %+v / %+v", st, st.Invite)
	}
	e.auth(c2)
	if ended, err := e.svc.EndInvite(admin.actor(), maria.acc.ID); err != nil || ended {
		t.Fatalf("second EndInvite = %v, %v", ended, err)
	}
	if a := e.lastAudit(EventInviteEnd); a.Actor != admin.acc.ID || a.Target != maria.acc.ID || a.Device != "Chrome · Windows" || a.Session != admin.id.Device.ID {
		t.Fatalf("audit of EndInvite: %+v", a)
	}

	// And a third works again, also after a restart.
	third, err := e.svc.NewInvite(admin.actor(), maria.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.reopen()
	e.signIn(third.Token, uaIPhone)
	wantOutcome(t, e.redeem(old.Token, uaIPhone, ""), RedeemExpired)
	wantOutcome(t, e.redeem(fresh.Token, uaIPhone, ""), RedeemUnknown)

	if _, err := e.svc.NewInvite(CLI(), "a0000000000"); err != ErrNotFound {
		t.Fatalf("invite for nobody: %v", err)
	}
}

func TestOldInvitesAreKeptOnlySoLong(t *testing.T) {
	e := newEnv(t)
	maria, first := e.invite("Minta Mária", "")
	tokens := []string{first.Token}
	for i := 0; i < keptInvites+2; i++ {
		inv, err := e.svc.NewInvite(CLI(), maria.ID)
		if err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, inv.Token)
	}
	// The newest works, the few before it are recognised, the oldest are
	// forgotten.
	n := len(tokens)
	wantOutcome(t, e.redeem(tokens[0], uaPixel, ""), RedeemUnknown)
	wantOutcome(t, e.redeem(tokens[n-keptInvites-1], uaPixel, ""), RedeemUnknown)
	wantOutcome(t, e.redeem(tokens[n-keptInvites], uaPixel, ""), RedeemExpired)
	wantOutcome(t, e.redeem(tokens[n-1], uaPixel, ""), RedeemOK)
	if got := len(e.svc.st.invites); got != keptInvites {
		t.Fatalf("%d invites kept; want %d", got, keptInvites)
	}

	// After 400 days Maintain forgets them altogether.
	e.clock.Add(SessionMax)
	if err := e.svc.Maintain(); err != nil {
		t.Fatal(err)
	}
	if got := len(e.svc.st.invites); got != 0 {
		t.Fatalf("%d invites left after 400 days", got)
	}
	wantOutcome(t, e.redeem(tokens[n-1], uaPixel, ""), RedeemUnknown)
}

func TestRedeemOnASignedInBrowser(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.join("Minta Mária", RoleAdmin, uaPixel)
	before := e.stateBytes()

	// Opening the old message again on the signed-in device: nothing is
	// used up, whatever the token.
	other, _ := e.svc.newToken()
	for name, token := range map[string]string{"own invite": inv.Token, "unknown": other, "garbage": "x"} {
		res := e.redeem(token, uaPixel, maria.cookie)
		wantOutcome(t, res, RedeemOK)
		if !res.Reused || res.Token != "" || res.Identity.Account.ID != maria.acc.ID || res.Identity.Device.ID != maria.id.Device.ID {
			t.Fatalf("%s: %+v", name, res)
		}
	}
	if string(e.stateBytes()) != string(before) {
		t.Fatal("re-opening the invite on a signed-in device changed the state")
	}

	// Also when the invite is long spent.
	e.clock.Add(3 * day)
	res := e.redeem(inv.Token, uaPixel, maria.cookie)
	if res.Outcome != RedeemOK || !res.Reused {
		t.Fatalf("spent invite on a signed-in device: %+v", res)
	}
	// Without the cookie the same invite is refused.
	wantOutcome(t, e.redeem(inv.Token, uaPixel, ""), RedeemExpired)
	// A cookie that is not a live session counts for nothing.
	wantOutcome(t, e.redeem(inv.Token, uaPixel, other), RedeemExpired)

	// A working invite for somebody else: the device changes over.
	peter, inv2 := e.invite("Próba Péter", RoleViewer)
	res = e.redeem(inv2.Token, uaPixel, maria.cookie)
	wantOutcome(t, res, RedeemOK)
	if res.Reused || res.Token == "" || res.Identity.Account.ID != peter.ID {
		t.Fatalf("changing over: %+v", res)
	}
	e.noSession(maria.cookie)
	e.auth(res.Token)
	if st := e.status(maria.acc.ID); st.Devices != 0 || st.State != StateSignedOut {
		t.Fatalf("the account the device left: %+v", st)
	}
	if a := e.lastAudit(EventSignOut); a.Actor != maria.acc.ID || a.Detail["reason"] != "changed-account" {
		t.Fatalf("audit of the change-over: %+v", a)
	}
}

func TestConcurrentRedemptionOfOneInvite(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.invite("Minta Mária", RoleAdmin)

	const n = 24
	results := make([]RedeemResult, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i], errs[i] = e.svc.Redeem(RedeemInput{Token: inv.Token, UserAgent: uaPixel})
		}()
	}
	close(start)
	wg.Wait()

	cookies := map[string]bool{}
	ok, expired := 0, 0
	for i, res := range results {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		switch res.Outcome {
		case RedeemOK:
			ok++
			cookies[res.Token] = true
			e.auth(res.Token)
		case RedeemExpired:
			expired++
		default:
			t.Fatalf("outcome %q", res.Outcome)
		}
	}
	if ok != InviteDevices || expired != n-InviteDevices || len(cookies) != InviteDevices {
		t.Fatalf("%d signed in (%d different cookies), %d refused; want %d and %d", ok, len(cookies), expired, InviteDevices, n-InviteDevices)
	}
	st := e.status(maria.ID)
	if st.Devices != InviteDevices || st.Invite.Uses != InviteDevices || st.Invite.State != InviteSpent {
		t.Fatalf("after the race: %+v / %+v", st, st.Invite)
	}
	// What is on disk agrees.
	e.reopen()
	if st := e.status(maria.ID); st.Devices != InviteDevices || st.Invite.Uses != InviteDevices {
		t.Fatalf("after a restart: %+v / %+v", st, st.Invite)
	}
	if got := len(e.svc.Notices(0)); got != InviteDevices {
		t.Fatalf("%d notices; want one per new device", got)
	}
}

func TestDeviceCap(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.invite("Minta Mária", "")
	var cookies []string
	for i := 0; i < MaxDevices; i++ {
		if i == InviteDevices {
			var err error
			if inv, err = e.svc.NewInvite(CLI(), maria.ID); err != nil {
				t.Fatal(err)
			}
		}
		cookies = append(cookies, e.signIn(inv.Token, uaWindows))
	}
	inv, err := e.svc.NewInvite(CLI(), maria.ID)
	if err != nil {
		t.Fatal(err)
	}

	// All five were used within the last 24 hours: the sixth is refused,
	// nobody is signed out and the invite is not used up.
	e.clock.Set(t0.Add(DeviceIdle - time.Nanosecond))
	for range 3 {
		res := e.redeem(inv.Token, uaIPhone, "")
		wantOutcome(t, res, RedeemDeviceLimit)
		if res.Name != "Minta Mária" || res.Token != "" || res.Identity != nil {
			t.Fatalf("at the cap: %+v", res)
		}
	}
	st := e.status(maria.ID)
	if st.Devices != MaxDevices || st.Invite.Uses != 0 || st.Invite.State != InviteUnused {
		t.Fatalf("after the refusal: %+v / %+v", st, st.Invite)
	}
	var limit []Notice
	for _, n := range e.svc.Notices(0) {
		if n.Kind == NoticeDeviceLimit {
			limit = append(limit, n)
		}
	}
	if len(limit) != 1 || limit[0].Account != maria.ID || limit[0].Device != "Safari · iPhone" || !limit[0].Unread() {
		t.Fatalf("notices about the cap: %+v (one unread per account is enough)", limit)
	}
	if a := e.lastAudit(EventJoin); a.Detail["reason"] != "device-limit" || a.Target != maria.ID {
		t.Fatalf("audit: %+v", a)
	}

	// Four devices are used again; the first has now been idle for 24
	// hours and gives way.
	for _, c := range cookies[1:] {
		e.auth(c)
	}
	e.clock.Set(t0.Add(DeviceIdle))
	res := e.redeem(inv.Token, uaIPhone, "")
	wantOutcome(t, res, RedeemOK)
	e.noSession(cookies[0])
	for _, c := range cookies[1:] {
		e.auth(c)
	}
	e.auth(res.Token)
	if st := e.status(maria.ID); st.Devices != MaxDevices || st.Invite.Uses != 1 {
		t.Fatalf("after making room: %+v / %+v", st, st.Invite)
	}
	n := e.svc.Notices(1)[0]
	if n.Kind != NoticeNewDevice || n.Device != "Safari · iPhone" || n.Replaced != "Chrome · Windows" || n.Session != res.Identity.Device.ID {
		t.Fatalf("notice about the new device: %+v", n)
	}
	if a := e.lastAudit(EventSessionEnd); a.Detail["reason"] != "device-limit" || a.Target != maria.ID {
		t.Fatalf("audit of the device that gave way: %+v", a)
	}

	// Right after that everything is fresh again: refused.
	wantOutcome(t, e.redeem(inv.Token, uaPixel, ""), RedeemDeviceLimit)
	// The administrator signs a device out; then there is room. The
	// invite that device came in with ends with it, so it takes a new one.
	if ended, err := e.svc.SignOutDevice(CLI(), maria.ID, e.svc.Devices(maria.ID)[0].ID); err != nil || !ended {
		t.Fatalf("SignOutDevice = %v, %v", ended, err)
	}
	wantOutcome(t, e.redeem(inv.Token, uaPixel, ""), RedeemUnknown)
	room, err := e.svc.NewInvite(CLI(), maria.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantOutcome(t, e.redeem(room.Token, uaPixel, ""), RedeemOK)
	// Sessions that have expired do not count against the cap.
	e.clock.Add(SessionIdle)
	if got := e.status(maria.ID).Devices; got != 0 {
		t.Fatalf("%d devices after 180 idle days", got)
	}
}

func TestJoinLink(t *testing.T) {
	if got := JoinLink("https://csaladfa.example.org/", "TOKEN"); got != "https://csaladfa.example.org/join#TOKEN" {
		t.Fatal(got)
	}
	if got := JoinLink("https://csaladfa.example.org", "TOKEN"); got != "https://csaladfa.example.org/join#TOKEN" {
		t.Fatal(got)
	}
}
