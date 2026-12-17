package auth

import (
	"testing"
	"time"
)

// --- the new link of an administrator without a password -----------------------------

// An administrator whose day for setting the password ran out is given a new
// link and opens it on the device that is still signed in: that device signs
// in afresh with it and may set the password, as any other device that opens
// the link may. What the page's note and docs/OPERATIONS.md prescribe.
func TestTheNewLinkWorksOnTheDeviceThatIsStillSignedIn(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	panna, first := e.join("Példa Panna", RoleAdmin, uaPixel)

	// The same link opened again on the device that came in with it changes
	// nothing, also while the device may set the password.
	res := e.redeem(first.Token, uaPixel, panna.cookie)
	if res.Outcome != RedeemOK || !res.Reused || res.Token != "" || !res.Identity.CanSetPassword {
		t.Fatalf("the same link opened twice: %+v", res)
	}
	if st := e.status(panna.acc.ID); st.Devices != 1 || st.Invite.Uses != 1 {
		t.Fatalf("after the same link opened twice: %+v", st)
	}

	// The day runs out. The old link, opened again, changes nothing either.
	e.clock.Add(InviteWindow)
	if id := e.auth(panna.cookie); id.CanSetPassword {
		t.Fatalf("a day later: %+v", id)
	}
	res = e.redeem(first.Token, uaPixel, panna.cookie)
	if res.Outcome != RedeemOK || !res.Reused || res.Identity.CanSetPassword {
		t.Fatalf("the spent link on the signed-in device: %+v", res)
	}

	// Another administrator issues a new link; Panna opens it on the same
	// device.
	e.stepUp(&admin)
	fresh, err := e.svc.NewInvite(admin.actor(), panna.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	oldDevice := panna.id.Device.ID
	res = e.redeem(fresh.Token, uaPixel, panna.cookie)
	if res.Outcome != RedeemOK || res.Reused || res.Token == "" || res.Identity == nil {
		t.Fatalf("the new link on the signed-in device: %+v", res)
	}
	if id := res.Identity; !id.CanSetPassword || id.HasPassword || id.Account.ID != panna.acc.ID || id.Device.ID == oldDevice {
		t.Fatalf("identity after the new link: %+v", id)
	}
	e.noSession(panna.cookie)
	if st := e.status(panna.acc.ID); st.Devices != 1 || st.Invite == nil || st.Invite.ID != fresh.ID || st.Invite.Uses != 1 {
		t.Fatalf("after the new link on the signed-in device: %+v (invite %+v)", st, st.Invite)
	}
	if a := e.lastAudit(EventSignOut); a.Actor != panna.acc.ID || a.Detail["reason"] != "new-invite" {
		t.Fatalf("audit of the old session: %+v", a)
	}
	if a := e.lastAudit(EventSignIn); a.Actor != panna.acc.ID || a.Detail["invite"] != fresh.ID {
		t.Fatalf("audit of the sign-in: %+v", a)
	}
	cookie := res.Token

	// The new link opened once more on this device: nothing changes.
	res = e.redeem(fresh.Token, uaPixel, cookie)
	if res.Outcome != RedeemOK || !res.Reused || !res.Identity.CanSetPassword {
		t.Fatalf("the new link opened twice: %+v", res)
	}
	if st := e.status(panna.acc.ID); st.Devices != 1 || st.Invite.Uses != 1 {
		t.Fatalf("after the new link opened twice: %+v", st)
	}

	id, err := e.svc.SetPassword(ctx, cookie, "", testPassword)
	if err != nil || !id.HasPassword || !id.StepUp() {
		t.Fatalf("SetPassword after the new link = %+v, %v", id, err)
	}

	// With a password, a new link opened on a signed-in device is the old
	// rule again: stay as you are.
	e.stepUp(&admin)
	again, err := e.svc.NewInvite(admin.actor(), panna.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	res = e.redeem(again.Token, uaPixel, cookie)
	if res.Outcome != RedeemOK || !res.Reused || res.Token != "" {
		t.Fatalf("a new link once the password is set: %+v", res)
	}
	if st := e.status(panna.acc.ID); st.Invite.Uses != 0 {
		t.Fatalf("the link once the password is set was used: %+v", st.Invite)
	}
}

// The command line's link (admin invite --account) for an administrator
// without a password does the same on the device that is still signed in.
func TestTheRecoveryLinkWorksOnTheDeviceThatIsStillSignedIn(t *testing.T) {
	e := newEnv(t)
	acc, inv, err := e.svc.Bootstrap(NewAccount{Name: "Teszt Elek"})
	if err != nil {
		t.Fatal(err)
	}
	cookie := e.signIn(inv.Token, uaWindows)
	// The first administrator, right after bootstrap: the link opened again
	// changes nothing and the device still may set the password.
	res := e.redeem(inv.Token, uaWindows, cookie)
	if res.Outcome != RedeemOK || !res.Reused || !res.Identity.CanSetPassword {
		t.Fatalf("the first link opened twice: %+v", res)
	}

	e.clock.Add(InviteWindow + time.Hour)
	if id := e.auth(cookie); id.CanSetPassword {
		t.Fatalf("a day later: %+v", id)
	}
	_, err = e.svc.SetPassword(ctx, cookie, "", testPassword)
	wantErr(t, err, ErrFreshLinkRequired)

	_, rec, err := e.svc.RecoveryInvite(acc.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	res = e.redeem(rec.Token, uaWindows, cookie)
	if res.Outcome != RedeemOK || res.Reused || res.Token == "" || !res.Identity.CanSetPassword {
		t.Fatalf("the recovery link on the signed-in device: %+v", res)
	}
	e.noSession(cookie)
	if _, err := e.svc.SetPassword(ctx, res.Token, "", testPassword); err != nil {
		t.Fatal(err)
	}
}

// At the device cap the device that opens its account's new link takes the
// place of its own session: nothing is refused and no other device is
// signed out.
func TestTheNewLinkAtTheDeviceCap(t *testing.T) {
	e := newEnv(t)
	e.admin()
	rozi, first := e.join("Kis Rozália", RoleAdmin, uaPixel)
	cookies := []string{rozi.cookie, e.signIn(first.Token, uaIPhone), e.signIn(first.Token, uaWindows)}
	for len(cookies) < MaxDevices {
		cookies = append(cookies, e.signInAgain(rozi.acc.ID, uaPixel))
	}
	if st := e.status(rozi.acc.ID); st.Devices != MaxDevices {
		t.Fatalf("devices = %d; want %d", st.Devices, MaxDevices)
	}
	e.clock.Add(time.Hour) // every device has been used within the day
	for _, c := range cookies {
		e.auth(c)
	}
	fresh, err := e.svc.NewInvite(CLI(), rozi.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A sixth device is refused; the first one, opening the same link, is not.
	wantOutcome(t, e.redeem(fresh.Token, uaIPhone, ""), RedeemDeviceLimit)
	res := e.redeem(fresh.Token, uaPixel, cookies[0])
	if res.Outcome != RedeemOK || res.Reused || !res.Identity.CanSetPassword {
		t.Fatalf("the new link on a signed-in device at the cap: %+v", res)
	}
	e.noSession(cookies[0])
	for _, c := range cookies[1:] {
		e.auth(c)
	}
	if st := e.status(rozi.acc.ID); st.Devices != MaxDevices || st.Invite.Uses != 1 {
		t.Fatalf("after the new link at the cap: %+v", st)
	}
}

// Everybody else on a signed-in device stays as they are: a member or an
// editor with a new link, an administrator with an ended or run-out link,
// and a promoted editor whose old devices were signed out anyway.
func TestOnlyTheSetUpLinkSignsTheSameAccountInAfresh(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()

	maria, _ := e.join("Minta Mária", "", uaPixel)
	fresh, err := e.svc.NewInvite(admin.actor(), maria.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	res := e.redeem(fresh.Token, uaPixel, maria.cookie)
	if res.Outcome != RedeemOK || !res.Reused || res.Token != "" {
		t.Fatalf("a member's new link on the signed-in device: %+v", res)
	}
	if st := e.status(maria.acc.ID); st.Invite.Uses != 0 {
		t.Fatalf("the member's new link was used: %+v", st.Invite)
	}

	// An administrator without a password whose new link was ended, or ran
	// out unopened: stay as you are.
	panna, _ := e.join("Példa Panna", RoleAdmin, uaPixel)
	e.clock.Add(InviteWindow)
	e.stepUp(&admin)
	ended, err := e.svc.NewInvite(admin.actor(), panna.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EndInvite(admin.actor(), panna.acc.ID); err != nil {
		t.Fatal(err)
	}
	res = e.redeem(ended.Token, uaPixel, panna.cookie)
	if res.Outcome != RedeemOK || !res.Reused || res.Identity.CanSetPassword {
		t.Fatalf("an ended link on the signed-in device: %+v", res)
	}
	unopened, err := e.svc.NewInvite(admin.actor(), panna.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Add(InviteTTL - time.Hour) // the device stays signed in meanwhile
	e.auth(panna.cookie)
	e.clock.Add(time.Hour)
	e.auth(panna.cookie)
	res = e.redeem(unopened.Token, uaPixel, panna.cookie)
	if res.Outcome != RedeemOK || !res.Reused || res.Identity.CanSetPassword {
		t.Fatalf("a run-out link on the signed-in device: %+v", res)
	}

	// A promoted editor: the promotion signed the old device out, so its
	// cookie is nobody's and the new link signs it in like any device.
	e.stepUp(&admin)
	ede, _ := e.join("Szerkesztő Ede", RoleEditor, uaPixel)
	rc, err := e.svc.SetRole(admin.actor(), ede.acc.ID, RoleAdmin)
	if err != nil || rc.Invite == nil {
		t.Fatalf("SetRole = %+v, %v", rc, err)
	}
	e.noSession(ede.cookie)
	res = e.redeem(rc.Invite.Token, uaPixel, ede.cookie)
	if res.Outcome != RedeemOK || res.Reused || !res.Identity.CanSetPassword {
		t.Fatalf("the promoted editor's link: %+v", res)
	}
}

// --- the last administrator who can do admin work -----------------------------------

// An administrator who is signed in but has no admin password, and no device
// or link left that may set it, cannot open the admin window: they do not
// count for the last-administrator rule.
func TestAnAdministratorWhoCannotSetThePasswordDoesNotCount(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	refused := func(what string) {
		t.Helper()
		_, err := e.svc.SetRole(admin.actor(), admin.acc.ID, RoleEditor)
		wantErr(t, err, ErrLastAdmin)
		_, err = e.svc.SetDisabled(admin.actor(), admin.acc.ID, true)
		wantErr(t, err, ErrLastAdmin)
		_, err = e.svc.SetDisabled(CLI(), admin.acc.ID, true)
		wantErr(t, err, ErrLastAdmin)
		if a := e.lastAudit(EventAccountDisable); a.Outcome != OutcomeRefused || a.Detail["reason"] != "last-admin" {
			t.Fatalf("%s: audit: %+v", what, a)
		}
	}
	counts := func(what string, want bool) {
		t.Helper()
		e.svc.mu.Lock()
		got := e.svc.st.adminBeside(admin.acc.ID, e.clock.Now())
		e.svc.mu.Unlock()
		if got != want {
			t.Fatalf("%s: another administrator who can do admin work = %v; want %v", what, got, want)
		}
	}

	// Three devices use up the link; while the day lasts they may set the
	// password, and that counts even though the link no longer works.
	panna, first := e.join("Példa Panna", RoleAdmin, uaPixel)
	e.signIn(first.Token, uaIPhone)
	e.signIn(first.Token, uaWindows)
	if st := e.status(panna.acc.ID); st.Invite.State != InviteSpent {
		t.Fatalf("invite after three devices: %+v", st.Invite)
	}
	counts("devices that may set the password", true)

	// A day later the devices are still signed in, but none may.
	e.clock.Add(InviteWindow)
	e.stepUp(&admin)
	if id := e.auth(panna.cookie); id.CanSetPassword || id.HasPassword {
		t.Fatalf("a day later: %+v", id)
	}
	counts("signed in, without a password, and may not set it", false)
	refused("signed in, without a password, and may not set it")

	// A new link for her counts again: whoever opens it may set it.
	fresh, err := e.svc.NewInvite(admin.actor(), panna.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	counts("a working new link", true)
	if _, err := e.svc.EndInvite(admin.actor(), panna.acc.ID); err != nil {
		t.Fatal(err)
	}
	counts("the new link was ended", false)
	refused("the new link was ended")
	wantOutcome(t, e.redeem(fresh.Token, uaPixel, ""), RedeemUnknown)

	// Once she has set a password, being signed in is enough.
	fresh, err = e.svc.NewInvite(admin.actor(), panna.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	res := e.redeem(fresh.Token, uaPixel, panna.cookie)
	if _, err := e.svc.SetPassword(ctx, res.Token, "", testPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EndInvite(admin.actor(), panna.acc.ID); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(InviteWindow)
	e.stepUp(&admin)
	counts("signed in with a password", true)
	if rc, err := e.svc.SetRole(admin.actor(), admin.acc.ID, RoleEditor); err != nil || rc.Role != RoleEditor {
		t.Fatalf("demotion beside an administrator with a password = %+v, %v", rc, err)
	}
}
