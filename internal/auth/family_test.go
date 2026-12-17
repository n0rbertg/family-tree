package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// The family rule: the invite of an editor or a viewer works for
// FamilyInviteTTL from the moment it is made, on any number of devices one
// after another. The administrator's rule is in invites_test.go.

func TestFamilyLinkWorksForHalfAYear(t *testing.T) {
	for _, role := range []Role{RoleEditor, RoleViewer} {
		t.Run(string(role), func(t *testing.T) {
			e := newEnv(t)
			maria, inv := e.invite("Minta Mária", role)
			if inv.State != InviteUnused || !inv.Expires.Equal(t0.Add(FamilyInviteTTL)) {
				t.Fatalf("new family link: state %q, expires %v", inv.State, inv.Expires)
			}
			// Day 0, day 2, day 100 and a minute before the end, each on a
			// device of its own: more than three devices, long after 24 hours.
			uas := []string{uaPixel, uaWindows, uaIPhone, uaPixel}
			for i, at := range []time.Duration{0, 2 * day, 100 * day, FamilyInviteTTL - time.Minute} {
				e.clock.Set(t0.Add(at))
				res := e.redeem(inv.Token, uas[i], "")
				wantOutcome(t, res, RedeemOK)
				if res.Reused || res.Token == "" || res.Identity.Account.ID != maria.ID {
					t.Fatalf("sign-in %d: %+v", i+1, res)
				}
				st := e.status(maria.ID)
				if st.Invite.State != InviteOpen || st.Invite.Uses != i+1 || !st.Invite.Expires.Equal(t0.Add(FamilyInviteTTL)) {
					t.Fatalf("after sign-in %d: %+v", i+1, st.Invite)
				}
			}
			if got := e.status(maria.ID).Devices; got != 4 {
				t.Fatalf("%d devices; want the four that signed in", got)
			}
			// Exactly 180 days: the personal page, by name, and nothing else.
			e.clock.Set(t0.Add(FamilyInviteTTL))
			res := e.redeem(inv.Token, uaWindows, "")
			wantOutcome(t, res, RedeemExpired)
			if res.Name != "Minta Mária" || res.Token != "" || res.Identity != nil {
				t.Fatalf("at 180 days: %+v", res)
			}
			if a := e.lastAudit(EventJoin); a.Detail["reason"] != InviteExpired || a.Target != maria.ID {
				t.Fatalf("audit: %+v", a)
			}
			if st := e.status(maria.ID); st.Invite.State != InviteExpired || !st.Invite.Expires.IsZero() {
				t.Fatalf("status at 180 days: %+v", st.Invite)
			}
		})
	}
}

// What the administrator's list says about an invite, phase by phase, for
// both rules.
func TestInviteInfoByRole(t *testing.T) {
	type phase struct {
		at      time.Duration // since the invite was made
		use     bool          // a new device signs in at this moment
		state   string
		expires time.Duration // since t0; -1: none
	}
	firstUse := 3 * day
	for _, tc := range []struct {
		role   Role
		phases []phase
	}{
		{RoleEditor, []phase{
			{0, false, InviteUnused, FamilyInviteTTL},
			{firstUse, true, InviteOpen, FamilyInviteTTL},
			{firstUse + time.Minute, true, InviteOpen, FamilyInviteTTL},
			{firstUse + 2*time.Minute, true, InviteOpen, FamilyInviteTTL},
			{firstUse + InviteWindow, false, InviteOpen, FamilyInviteTTL}, // never "spent"
			{FamilyInviteTTL - time.Nanosecond, false, InviteOpen, FamilyInviteTTL},
			{FamilyInviteTTL, false, InviteExpired, -1},
		}},
		{RoleViewer, []phase{
			{FamilyInviteTTL - time.Nanosecond, false, InviteUnused, FamilyInviteTTL},
			{FamilyInviteTTL, false, InviteExpired, -1},
		}},
		{RoleAdmin, []phase{
			{0, false, InviteUnused, InviteTTL},
			{firstUse, true, InviteOpen, firstUse + InviteWindow},
			{firstUse + InviteWindow, false, InviteSpent, -1},
			{FamilyInviteTTL, false, InviteSpent, -1},
		}},
		{RoleAdmin, []phase{
			{InviteTTL - time.Nanosecond, false, InviteUnused, InviteTTL},
			{InviteTTL, false, InviteExpired, -1},
		}},
	} {
		t.Run(string(tc.role), func(t *testing.T) {
			e := newEnv(t)
			acc, inv := e.invite("Minta Mária", tc.role)
			for _, p := range tc.phases {
				e.clock.Set(t0.Add(p.at))
				if p.use {
					e.signIn(inv.Token, uaPixel)
				}
				got := e.status(acc.ID).Invite
				want := time.Time{}
				if p.expires >= 0 {
					want = t0.Add(p.expires)
				}
				if got.State != p.state || !got.Expires.Equal(want) {
					t.Errorf("%v after it was made: state %q, expires %v; want %q, %v", p.at, got.State, got.Expires, p.state, want)
				}
			}
		})
	}
}

// The case family links are made for: the browser inside a messaging app may keep no
// cookie, so every opening of the link is a new device.
func TestFamilyLinkOpenedAgainAndAgainWithoutACookie(t *testing.T) {
	e := newEnv(t)
	maria, older := e.invite("Minta Mária", "")
	// A phone of the same kind that came in with an earlier link, and a
	// computer that came in with the new one: both in use throughout.
	oldPhone := e.signIn(older.Token, uaPixel)
	inv, err := e.svc.NewInvite(CLI(), maria.ID)
	if err != nil {
		t.Fatal(err)
	}
	pc := e.signIn(inv.Token, uaWindows)

	var last string
	for i := 1; i <= 10; i++ {
		e.clock.Add(time.Minute)
		e.auth(pc)
		e.auth(oldPhone)
		res := e.redeem(inv.Token, uaPixel, "")
		if res.Outcome != RedeemOK || res.Reused || res.Token == "" {
			t.Fatalf("opening %d: %+v", i, res)
		}
		last = res.Token
		st := e.status(maria.ID)
		if st.Devices > MaxDevices {
			t.Fatalf("opening %d: %d devices", i, st.Devices)
		}
		if st.Invite.State != InviteOpen || st.Invite.ID != inv.ID {
			t.Fatalf("opening %d: the link is %+v", i, st.Invite)
		}
		n := e.svc.Notices(1)[0]
		if n.Kind != NoticeNewDevice || n.Session != res.Identity.Device.ID {
			t.Fatalf("opening %d: notice %+v", i, n)
		}
		// Two devices were there before; the fourth opening is the first
		// that finds the account full, and the browser's own earlier
		// opening gives way, named in the notice.
		if wantReplaced := i >= 4; (n.Replaced == "Chrome · Android") != wantReplaced || (n.Replaced != "") != wantReplaced {
			t.Fatalf("opening %d: notice names %q as the device that gave way", i, n.Replaced)
		}
	}
	e.auth(pc)
	e.auth(oldPhone)
	e.auth(last)
	if st := e.status(maria.ID); st.Devices != MaxDevices || st.Invite.Uses != 11 {
		t.Fatalf("after ten openings: %+v / %+v", st, st.Invite)
	}
	// The automatic sign-outs are not "signed out from elsewhere": the link
	// was not ended, and it still works.
	if rec := e.svc.st.invite(inv.ID); !rec.Ended.IsZero() || rec.EndReason != "" {
		t.Fatalf("the link was ended: %+v", rec)
	}
	if a := e.lastAudit(EventSessionEnd); a.Detail["reason"] != "device-limit" || a.Target != maria.ID {
		t.Fatalf("audit of the device that gave way: %+v", a)
	}
	if got := len(e.audit(AuditQuery{Event: EventInviteEnd})); got != 0 {
		t.Fatalf("%d invite-end entries", got)
	}
	e.clock.Add(time.Minute)
	wantOutcome(t, e.redeem(inv.Token, uaPixel, ""), RedeemOK)
}

// The same ten openings of an administrator's link behave as they always
// have: three devices within 24 hours, then the personal "expired" page.
func TestAdminLinkOpenedAgainAndAgainWithoutACookie(t *testing.T) {
	e := newEnv(t)
	adorjan, inv := e.invite("Admin Adorján", RoleAdmin)
	for i := 1; i <= 10; i++ {
		e.clock.Add(time.Minute)
		res := e.redeem(inv.Token, uaPixel, "")
		if i <= InviteDevices {
			wantOutcome(t, res, RedeemOK)
			continue
		}
		wantOutcome(t, res, RedeemExpired)
		if res.Name != "Admin Adorján" {
			t.Fatalf("opening %d: %+v", i, res)
		}
	}
	if st := e.status(adorjan.ID); st.Devices != InviteDevices || st.Invite.State != InviteSpent || st.Invite.Uses != InviteDevices {
		t.Fatalf("after ten openings: %+v / %+v", st, st.Invite)
	}
}

// At the device cap the role decides what gives way.
func TestDeviceCapByRole(t *testing.T) {
	// Five devices, all in use: three phones of one kind that came in with
	// a first link, a phone of that kind and a computer with the newer
	// one. The newer link is opened again by a browser of one kind or
	// another.
	setup := func(t *testing.T, role Role) (*env, Account, Invite, []string) {
		e := newEnv(t)
		acc, first := e.invite("Minta Mária", role)
		var cookies []string
		for range 3 {
			e.clock.Add(time.Minute)
			cookies = append(cookies, e.signIn(first.Token, uaPixel))
		}
		inv, err := e.svc.NewInvite(CLI(), acc.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, ua := range []string{uaPixel, uaWindows} {
			e.clock.Add(time.Minute)
			cookies = append(cookies, e.signIn(inv.Token, ua))
		}
		e.clock.Add(time.Minute)
		return e, acc, inv, cookies
	}

	t.Run("administrator", func(t *testing.T) {
		e, acc, inv, cookies := setup(t, RoleAdmin)
		res := e.redeem(inv.Token, uaPixel, "")
		wantOutcome(t, res, RedeemDeviceLimit)
		if res.Name != "Minta Mária" {
			t.Fatalf("%+v", res)
		}
		for _, c := range cookies {
			e.auth(c)
		}
		if st := e.status(acc.ID); st.Devices != MaxDevices || st.Invite.Uses != 2 {
			t.Fatalf("%+v / %+v", st, st.Invite)
		}
	})

	t.Run("family: the same link and kind of browser", func(t *testing.T) {
		e, acc, inv, cookies := setup(t, RoleEditor)
		res := e.redeem(inv.Token, uaPixel, "")
		wantOutcome(t, res, RedeemOK)
		// The idlest device of the same link and kind went: the fourth.
		e.noSession(cookies[3])
		for _, c := range append(cookies[:3:3], cookies[4], res.Token) {
			e.auth(c)
		}
		if st := e.status(acc.ID); st.Devices != MaxDevices || st.Invite.Uses != 3 {
			t.Fatalf("%+v / %+v", st, st.Invite)
		}
	})

	t.Run("family: the same link, another kind of browser", func(t *testing.T) {
		e, acc, inv, cookies := setup(t, RoleEditor)
		// Nothing of the same kind came in with the link, its two devices
		// are of different kinds (the three alike came in with the first
		// link: no duplicates of this one), every device was used within
		// ten minutes: refused, nothing used up.
		res := e.redeem(inv.Token, uaIPhone, "")
		wantOutcome(t, res, RedeemDeviceLimit)
		if st := e.status(acc.ID); st.Devices != MaxDevices || st.Invite.Uses != 2 {
			t.Fatalf("%+v / %+v", st, st.Invite)
		}
		// Ten minutes plus the touch interval (LastSeen lags use by up to
		// that) after its sign-in (the fourth minute), the idlest device of
		// the link gives way; the devices of the first link stay, although
		// they are idle longer.
		idle := FamilyDeviceIdle + 10*time.Minute
		e.clock.Set(t0.Add(4*time.Minute + idle - time.Nanosecond))
		wantOutcome(t, e.redeem(inv.Token, uaIPhone, ""), RedeemDeviceLimit)
		e.clock.Set(t0.Add(4*time.Minute + idle))
		res = e.redeem(inv.Token, uaIPhone, "")
		wantOutcome(t, res, RedeemOK)
		e.noSession(cookies[3])
		for _, c := range append(cookies[:3:3], cookies[4], res.Token) {
			e.auth(c)
		}
		if n := e.svc.Notices(1)[0]; n.Device != "Safari · iPhone" || n.Replaced != "Chrome · Android" {
			t.Fatalf("notice: %+v", n)
		}
	})

	t.Run("family: a duplicate of the same link gives way to another kind", func(t *testing.T) {
		// The browser inside WhatsApp keeps no cookie: three openings
		// there, then a phone browser and a computer, all within minutes,
		// fill the five places. A tablet a minute later gets in: the
		// oldest WhatsApp device goes, one of each kind stays.
		e := newEnv(t)
		acc, inv := e.invite("Minta Mária", RoleEditor)
		const uaWhatsApp = uaPixel + " WhatsApp/2.25.1"
		var cookies []string
		for _, ua := range []string{uaWhatsApp, uaWhatsApp, uaPixel, uaWhatsApp, uaWindows} {
			e.clock.Add(time.Minute)
			cookies = append(cookies, e.signIn(inv.Token, ua))
		}
		e.clock.Add(time.Minute)
		res := e.redeem(inv.Token, uaIPhone, "")
		wantOutcome(t, res, RedeemOK)
		e.noSession(cookies[0])
		for _, c := range append(cookies[1:5:5], res.Token) {
			e.auth(c)
		}
		if n := e.svc.Notices(1)[0]; n.Device != "Safari · iPhone" || n.Replaced != "WhatsApp · Android" {
			t.Fatalf("notice: %+v", n)
		}
		// Another kind again: the second WhatsApp device goes, the last one
		// stays; then no duplicate is left and a sixth kind waits (step 4).
		e.clock.Add(time.Minute)
		res = e.redeem(inv.Token, uaPixel+" FBAN/FB4A;", "")
		wantOutcome(t, res, RedeemOK)
		e.noSession(cookies[1])
		e.auth(cookies[3])
		e.clock.Add(time.Minute)
		wantOutcome(t, e.redeem(inv.Token, "Mozilla/5.0 (Macintosh; Intel Mac OS X 15_1) Firefox/146.0", ""), RedeemDeviceLimit)
		// Nothing of the link was ended: the link still signs in.
		if st := e.status(acc.ID); st.Devices != MaxDevices || st.Invite.State != "open" {
			t.Fatalf("%+v / %+v", st, st.Invite)
		}
	})

	t.Run("family: devices of another link", func(t *testing.T) {
		e, acc, _, cookies := setup(t, RoleEditor)
		// A third link: no device came in with it, all five are in use.
		third, err := e.svc.NewInvite(CLI(), acc.ID)
		if err != nil {
			t.Fatal(err)
		}
		// The idlest device signed in at the first minute.
		e.clock.Set(t0.Add(time.Minute + DeviceIdle - time.Nanosecond))
		wantOutcome(t, e.redeem(third.Token, uaPixel, ""), RedeemDeviceLimit)
		for _, c := range cookies {
			e.auth(c)
		}
		// As for anyone: a device unused for 24 hours gives way.
		e.clock.Add(DeviceIdle)
		for _, c := range cookies[1:] {
			e.auth(c)
		}
		wantOutcome(t, e.redeem(third.Token, uaPixel, ""), RedeemOK)
		e.noSession(cookies[0])
	})
}

// Many presses of a family link at once: every one signs in, and the
// account never holds more than five devices.
func TestConcurrentOpeningsOfAFamilyLink(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.invite("Minta Mária", "")
	const n = 24
	results := make([]RedeemResult, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i], errs[i] = e.svc.Redeem(RedeemInput{Token: inv.Token, UserAgent: uaPixel})
		}()
	}
	close(start)
	wg.Wait()
	for i, res := range results {
		if errs[i] != nil || res.Outcome != RedeemOK {
			t.Fatalf("press %d: %+v, %v", i, res, errs[i])
		}
	}
	if st := e.status(maria.ID); st.Devices != MaxDevices || st.Invite.Uses != n || st.Invite.State != InviteOpen {
		t.Fatalf("%+v / %+v", st, st.Invite)
	}
	e.reopen()
	if st := e.status(maria.ID); st.Devices != MaxDevices || st.Invite.Uses != n {
		t.Fatalf("after a restart: %+v / %+v", st, st.Invite)
	}
}

func TestFamilyLinkOnASignedInBrowserUsesNothing(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.join("Minta Mária", "", uaPixel)
	e.clock.Add(40 * day)
	e.auth(maria.cookie)
	before := e.stateBytes()
	res := e.redeem(inv.Token, uaPixel, maria.cookie)
	if res.Outcome != RedeemOK || !res.Reused || res.Token != "" || res.Identity.Device.ID != maria.id.Device.ID {
		t.Fatalf("%+v", res)
	}
	if !bytes.Equal(before, e.stateBytes()) {
		t.Fatal("re-opening the link on a signed-in browser changed the state")
	}
	if st := e.status(maria.acc.ID); st.Devices != 1 || st.Invite.Uses != 1 {
		t.Fatalf("%+v / %+v", st, st.Invite)
	}
}

// A family link ends as any invite does, and answers as today afterwards.
func TestFamilyLinkEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(e *env, admin member, maria member) error
		want RedeemOutcome
	}{
		{"a new invite", func(e *env, admin, maria member) error {
			_, err := e.svc.NewInvite(admin.actor(), maria.acc.ID)
			return err
		}, RedeemExpired},
		{"ended by an administrator", func(e *env, admin, maria member) error {
			_, err := e.svc.EndInvite(admin.actor(), maria.acc.ID)
			return err
		}, RedeemUnknown},
		{"the account disabled", func(e *env, admin, maria member) error {
			_, err := e.svc.SetDisabled(admin.actor(), maria.acc.ID, true)
			return err
		}, RedeemDisabled},
		{"the account disabled and enabled again", func(e *env, admin, maria member) error {
			if _, err := e.svc.SetDisabled(admin.actor(), maria.acc.ID, true); err != nil {
				return err
			}
			_, err := e.svc.SetDisabled(admin.actor(), maria.acc.ID, false)
			return err
		}, RedeemUnknown},
		{"a device signed out from elsewhere", func(e *env, admin, maria member) error {
			ended, err := e.svc.SignOutDevice(admin.actor(), maria.acc.ID, maria.id.Device.ID)
			if err == nil && !ended {
				e.t.Fatal("SignOutDevice did not end the link")
			}
			return err
		}, RedeemUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			admin := e.admin()
			maria, inv := e.join("Minta Mária", "", uaPixel)
			// Ten days on: under the administrator's rule this link would
			// be spent; under the family rule it still works.
			e.clock.Add(10 * day)
			e.stepUp(&admin)
			tablet := e.signIn(inv.Token, uaIPhone)
			if err := tc.end(e, admin, maria); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				res := e.redeem(inv.Token, uaWindows, "")
				wantOutcome(t, res, tc.want)
				if (res.Name != "") != (tc.want == RedeemExpired) || res.Token != "" {
					t.Fatalf("%+v", res)
				}
				e.reopen()
			}
			if tc.want == RedeemExpired || tc.want == RedeemUnknown && !strings.Contains(tc.name, "disabled") {
				e.auth(tablet) // the other device stays
			}
		})
	}
}

// What was dead before this rule stays dead, and what today's rule calls
// spent works again until 180 days after it was made.
func TestFamilyRuleAtDeploy(t *testing.T) {
	t.Run("ended, replaced, revoked", func(t *testing.T) {
		e := newEnv(t)
		admin := e.admin()
		ended, endedInv := e.join("Elek Ernő", "", uaPixel)
		replaced, replacedInv := e.join("Csere Csilla", "", uaPixel)
		gone, goneInv := e.join("Kilépett Kálmán", "", uaPixel)
		e.signIn(goneInv.Token, uaWindows)
		if _, err := e.svc.EndInvite(admin.actor(), ended.acc.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.NewInvite(admin.actor(), replaced.acc.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.SignOutDevice(admin.actor(), gone.acc.ID, gone.id.Device.ID); err != nil {
			t.Fatal(err)
		}
		e.clock.Add(2 * day)
		e.reopen()
		wantOutcome(t, e.redeem(endedInv.Token, uaIPhone, ""), RedeemUnknown)
		wantOutcome(t, e.redeem(replacedInv.Token, uaIPhone, ""), RedeemExpired)
		wantOutcome(t, e.redeem(goneInv.Token, uaIPhone, ""), RedeemUnknown)
	})

	t.Run("spent by the older rule", func(t *testing.T) {
		e := newEnv(t)
		maria, inv := e.invite("Minta Mária", "")
		for _, ua := range []string{uaPixel, uaWindows, uaIPhone} {
			e.signIn(inv.Token, ua)
		}
		e.clock.Add(2 * day)
		e.reopen()
		st := e.status(maria.ID)
		if st.Invite.State != InviteOpen || !st.Invite.Expires.Equal(t0.Add(FamilyInviteTTL)) {
			t.Fatalf("%+v", st.Invite)
		}
		wantOutcome(t, e.redeem(inv.Token, uaPixel, ""), RedeemOK)
	})

	// The older version ended only the invites that still worked when it
	// issued a new one; one it had let run out stayed as it was. Under the
	// family rule such an invite would work again; it counts as replaced.
	t.Run("run out and then replaced, as the older version left it", func(t *testing.T) {
		e := newEnv(t)
		maria, old := e.invite("Minta Mária", "")
		for _, ua := range []string{uaPixel, uaWindows, uaIPhone} {
			e.signIn(old.Token, ua)
		}
		e.clock.Add(2 * day)
		newer, err := e.svc.NewInvite(CLI(), maria.ID)
		if err != nil {
			t.Fatal(err)
		}
		e.close()
		var f fileState
		if err := json.Unmarshal(e.stateBytes(), &f); err != nil {
			t.Fatal(err)
		}
		for _, inv := range f.Invites {
			if inv.ID == old.ID {
				inv.Ended, inv.EndReason = time.Time{}, ""
			}
		}
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		e.plant("state/auth.json", string(raw))
		e.open()
		res := e.redeem(old.Token, uaPixel, "")
		wantOutcome(t, res, RedeemExpired)
		if res.Name != "Minta Mária" {
			t.Fatalf("%+v", res)
		}
		if st := e.status(maria.ID); st.Invite.ID != newer.ID || st.Invite.State != InviteUnused {
			t.Fatalf("%+v", st.Invite)
		}
		wantOutcome(t, e.redeem(newer.Token, uaPixel, ""), RedeemOK)
	})
}

// A state file whose role cannot be read makes the account a viewer (the
// closed side) and ends its links: an administrator's link must not turn
// into a family link through a damaged file.
func TestUnreadableRoleEndsTheLinks(t *testing.T) {
	e := newEnv(t)
	acc, inv := e.invite("Bodnár Ottó", RoleAdmin)
	e.close()
	var f fileState
	if err := json.Unmarshal(e.stateBytes(), &f); err != nil {
		t.Fatal(err)
	}
	for _, a := range f.Accounts {
		if a.ID == acc.ID {
			a.Role = "főnök"
		}
	}
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	e.plant("state/auth.json", string(raw))
	e.open()
	st := e.status(acc.ID)
	if st.Role != RoleViewer || st.Invite.State != InviteEnded {
		t.Fatalf("%+v / %+v", st, st.Invite)
	}
	wantOutcome(t, e.redeem(inv.Token, uaPixel, ""), RedeemExpired)
}

func TestRoleChangesAndFamilyLinks(t *testing.T) {
	t.Run("editor to administrator", func(t *testing.T) {
		e := newEnv(t)
		admin := e.admin()
		maria, inv := e.join("Minta Mária", "", uaPixel)
		e.clock.Add(2 * day)
		e.stepUp(&admin)
		change, err := e.svc.SetRole(admin.actor(), maria.acc.ID, RoleAdmin)
		if err != nil || change.Invite == nil || change.SignedOut != 1 {
			t.Fatalf("SetRole = %+v, %v", change, err)
		}
		e.noSession(maria.cookie)
		// The family link has ended; its holder is greeted by name.
		res := e.redeem(inv.Token, uaPixel, "")
		wantOutcome(t, res, RedeemExpired)
		if res.Name != "Minta Mária" {
			t.Fatalf("%+v", res)
		}
		// The new link follows the administrator's rule.
		if !change.Invite.Expires.Equal(e.clock.Now().Add(InviteTTL)) {
			t.Fatalf("the administrator's new link expires %v", change.Invite.Expires)
		}
		first := e.signIn(change.Invite.Token, uaPixel)
		e.clock.Add(InviteWindow)
		wantOutcome(t, e.redeem(change.Invite.Token, uaWindows, ""), RedeemExpired)
		if st := e.status(maria.acc.ID); st.Invite.State != InviteSpent {
			t.Fatalf("%+v", st.Invite)
		}
		// And the day for setting the admin password is not widened.
		_, err = e.svc.SetPassword(context.Background(), first, "", testPassword)
		wantErr(t, err, ErrFreshLinkRequired)
	})

	t.Run("administrator to editor", func(t *testing.T) {
		e := newEnv(t)
		admin := e.admin()
		bodnar, inv := e.invite("Bodnár Ottó", RoleAdmin)
		for _, ua := range []string{uaPixel, uaWindows, uaIPhone} {
			e.signIn(inv.Token, ua)
		}
		e.clock.Add(2 * day) // the administrator's link is spent
		e.stepUp(&admin)
		if _, err := e.svc.SetRole(admin.actor(), bodnar.ID, RoleEditor); err != nil {
			t.Fatal(err)
		}
		// It does not come back as a family link.
		st := e.status(bodnar.ID)
		if st.Invite.State != InviteEnded || st.Devices != 3 {
			t.Fatalf("%+v / %+v", st, st.Invite)
		}
		res := e.redeem(inv.Token, uaPixel, "")
		wantOutcome(t, res, RedeemExpired)
		if a := e.lastAudit(EventRoleChange); a.Detail["invites"] != "1" || a.Detail["to"] != "editor" {
			t.Fatalf("audit: %+v", a)
		}
		// A new invite for the editor is a family link.
		fresh, err := e.svc.NewInvite(admin.actor(), bodnar.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !fresh.Expires.Equal(e.clock.Now().Add(FamilyInviteTTL)) {
			t.Fatalf("%+v", fresh.InviteInfo)
		}
	})

	t.Run("an unused administrator's link, demoted", func(t *testing.T) {
		e := newEnv(t)
		admin := e.admin()
		bodnar, inv := e.invite("Bodnár Ottó", RoleAdmin)
		if _, err := e.svc.SetRole(admin.actor(), bodnar.ID, RoleViewer); err != nil {
			t.Fatal(err)
		}
		e.clock.Add(40 * day)
		wantOutcome(t, e.redeem(inv.Token, uaPixel, ""), RedeemExpired)
	})

	t.Run("editor to viewer", func(t *testing.T) {
		e := newEnv(t)
		admin := e.admin()
		maria, inv := e.join("Minta Mária", "", uaPixel)
		e.clock.Add(2 * day)
		e.stepUp(&admin)
		if _, err := e.svc.SetRole(admin.actor(), maria.acc.ID, RoleViewer); err != nil {
			t.Fatal(err)
		}
		if st := e.status(maria.acc.ID); st.Invite.State != InviteOpen || !st.Invite.Expires.Equal(t0.Add(FamilyInviteTTL)) {
			t.Fatalf("%+v", st.Invite)
		}
		wantOutcome(t, e.redeem(inv.Token, uaWindows, ""), RedeemOK)
	})
}

func TestFamilyLinkFromTheCommandLine(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, old := e.join("Minta Mária", "", uaPixel)
	e.clock.Add(3 * day)

	acc, inv, err := e.svc.FamilyLink(maria.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if acc.ID != maria.acc.ID || acc.Name != "Minta Mária" || inv.CreatedBy != "cli" || inv.State != InviteUnused ||
		!inv.Expires.Equal(e.clock.Now().Add(FamilyInviteTTL)) || inv.Token == "" {
		t.Fatalf("FamilyLink = %+v, %+v", acc, inv.InviteInfo)
	}
	e.auth(maria.cookie) // signed-in devices stay
	wantOutcome(t, e.redeem(old.Token, uaWindows, ""), RedeemExpired)
	wantOutcome(t, e.redeem(inv.Token, uaWindows, ""), RedeemOK)
	a := e.lastAudit(EventInviteCreate)
	if a.Actor != "cli" || a.Target != maria.acc.ID || a.Outcome != OutcomeOK || a.Detail["invite"] != inv.ID {
		t.Fatalf("audit: %+v", a)
	}

	// Refused: an administrator, an unknown and a disabled account.
	_, _, err = e.svc.FamilyLink(admin.acc.ID)
	wantErr(t, err, ErrIsAdmin)
	if a := e.lastAudit(EventInviteCreate); a.Outcome != OutcomeRefused || a.Target != admin.acc.ID || a.Detail["reason"] != "admin" {
		t.Fatalf("audit of the refusal: %+v", a)
	}
	_, _, err = e.svc.FamilyLink("a0000000000")
	wantErr(t, err, ErrNotFound)
	peter, _ := e.invite("Próba Péter", RoleViewer)
	if _, err := e.svc.SetDisabled(CLI(), peter.ID, true); err != nil {
		t.Fatal(err)
	}
	_, _, err = e.svc.FamilyLink(peter.ID)
	wantErr(t, err, ErrAccountDisabled)

	// No token anywhere in the data folder: state, audit, refusals, notices.
	for name, content := range e.allFiles() {
		for _, tok := range []string{inv.Token, old.Token} {
			if bytes.Contains(content, []byte(tok)) {
				t.Errorf("a token is in %s", name)
			}
		}
	}
}

// LastSeen moves only once every TouchEvery, so a device in
// use can look as idle as FamilyDeviceIdle. Someone holding the link on
// another kind of browser must not push it out.
func TestFamilyLinkDoesNotPushOutADeviceInUse(t *testing.T) {
	e := newEnv(t)
	maria, first := e.invite("Minta Mária", RoleEditor)
	var phones []string
	for range 4 {
		phones = append(phones, e.signIn(first.Token, uaPixel))
	}
	inv, err := e.svc.NewInvite(CLI(), maria.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Set(t0.Add(5 * time.Minute))
	pc := e.signIn(inv.Token, uaWindows)
	// The computer is in use: a request every minute, the last one a
	// second before the link is opened elsewhere.
	for m := 6; m <= 14; m++ {
		e.clock.Set(t0.Add(time.Duration(m) * time.Minute))
		e.auth(pc)
	}
	e.clock.Set(t0.Add(15*time.Minute - time.Second))
	e.auth(pc)
	e.clock.Set(t0.Add(15 * time.Minute))
	wantOutcome(t, e.redeem(inv.Token, uaIPhone, ""), RedeemDeviceLimit)
	e.auth(pc)
	for _, c := range phones {
		e.auth(c)
	}

	// Once the computer has really been unused for FamilyDeviceIdle it may
	// give way (its LastSeen is at most TouchEvery behind its last use).
	last := t0.Add(15 * time.Minute) // the e.auth(pc) above
	e.clock.Set(last.Add(FamilyDeviceIdle))
	wantOutcome(t, e.redeem(inv.Token, uaIPhone, ""), RedeemDeviceLimit)
	e.clock.Set(last.Add(FamilyDeviceIdle + 10*time.Minute))
	wantOutcome(t, e.redeem(inv.Token, uaIPhone, ""), RedeemOK)
	e.noSession(pc)
}

// A family link opened again and again by a browser without
// cookies (or by whoever else holds it) must not flood the notices and push
// out the administrators' other unread notices.
func TestFamilyLinkDoesNotFloodTheNotices(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	// An unread notice of another kind: a wrong admin password.
	e.svc.addNotices([]Notice{{Kind: NoticeWrongPassword, Account: admin.acc.ID, Session: "d000001", Device: "Chrome · Android"}})

	peter, inv := e.invite("Próba Péter", RoleViewer)
	uas := []string{uaPixel, uaWindows, uaIPhone}
	const openings = 400
	for i := range openings {
		e.clock.Add(10 * time.Second)
		wantOutcome(t, e.redeem(inv.Token, uas[i%len(uas)], ""), RedeemOK)
	}
	var wrong, about, count int
	for _, n := range e.svc.Notices(0) {
		switch {
		case n.Kind == NoticeWrongPassword:
			wrong++
		case n.Kind == NoticeNewDevice && n.Account == peter.ID:
			if n.Invite != inv.ID || !n.Unread() {
				t.Fatalf("notice %+v", n)
			}
			about++
			count += max(n.Count, 1)
		}
	}
	if wrong != 1 || about != newDeviceKept || count != openings {
		t.Fatalf("wrong-password notices %d, new-device notices %d standing for %d sign-ins; want 1, %d, %d",
			wrong, about, count, newDeviceKept, openings)
	}
	// The newest names the last sign-in.
	last := e.svc.Notices(1)[0]
	if last.Account != peter.ID || last.Device != "Chrome · Android" || last.Count != openings-newDeviceKept+1 {
		t.Fatalf("newest notice %+v", last)
	}

	// Once read, a further sign-in is a notice of its own again.
	e.stepUp(&admin)
	if _, err := e.svc.MarkNoticesRead(admin.actor()); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(10 * time.Second)
	wantOutcome(t, e.redeem(inv.Token, uaPixel, ""), RedeemOK)
	if n := e.svc.Notices(1)[0]; !n.Unread() || n.Count != 0 || n.Account != peter.ID {
		t.Fatalf("after reading: %+v", n)
	}
}

// When the list is full, new-device notices never push out an unread
// notice of another kind.
func TestFullNoticeListKeepsOtherKinds(t *testing.T) {
	e := newEnv(t)
	e.svc.addNotices([]Notice{{Kind: NoticeWrongPassword, Account: "a0000000001", Session: "d000001"}})
	for i := range maxNotices + 50 {
		e.svc.addNotices([]Notice{{Kind: NoticeNewDevice, Account: "a0000000002", Invite: "i" + itoa(i), Session: "d" + itoa(i)}})
	}
	all := e.svc.Notices(0)
	if len(all) != maxNotices {
		t.Fatalf("%d notices", len(all))
	}
	if n := all[len(all)-1]; n.Kind != NoticeWrongPassword || !n.Unread() {
		t.Fatalf("oldest kept: %+v", n)
	}
}

// The link made last is the one that works, even when the
// server's clock stepped back in between.
func TestFamilyLinkAfterTheClockSteppedBack(t *testing.T) {
	e := newEnv(t)
	maria, _ := e.invite("Minta Mária", RoleEditor)
	e.clock.Set(t0.Add(30 * day))
	future, err := e.svc.NewInvite(CLI(), maria.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Set(t0.Add(day))
	now, err := e.svc.NewInvite(CLI(), maria.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st := e.status(maria.ID); st.Invite == nil || st.Invite.ID != now.ID || st.Invite.State != InviteUnused {
		t.Fatalf("status: %+v", st.Invite)
	}
	wantOutcome(t, e.redeem(future.Token, uaPixel, ""), RedeemExpired)
	wantOutcome(t, e.redeem(now.Token, uaPixel, ""), RedeemOK)
	e.reopen()
	wantOutcome(t, e.redeem(now.Token, uaWindows, ""), RedeemOK)
}
