package auth

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --- the first admin password takes a fresh link -------------------------------------

// An account that is made an administrator is signed out everywhere: a
// device that was signed in to it as an editor must not become an
// administrator's device, and must not be the one that sets the password.
func TestPromotionSignsTheAccountOutAndIssuesAFreshInvite(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, old := e.join("Minta Mária", RoleEditor, uaPixel)
	forgotten := e.signIn(old.Token, uaIPhone) // a second device, say one the link was passed on to

	res, err := e.svc.SetRole(admin.actor(), maria.acc.ID, RoleAdmin)
	if err != nil || res.Role != RoleAdmin || res.Invite == nil || res.SignedOut != 2 || !validToken(res.Invite.Token) {
		t.Fatalf("SetRole = %+v, %v", res, err)
	}
	e.noSession(maria.cookie)
	e.noSession(forgotten)
	_, err = e.svc.SetPassword(ctx, forgotten, "", testPassword)
	wantErr(t, err, ErrNoSession)
	// The link the old devices came in with is spent as well.
	wantOutcome(t, e.redeem(old.Token, uaIPhone, ""), RedeemExpired)
	if a := e.lastAudit(EventRoleChange); a.Detail["to"] != "admin" || a.Detail["devices"] != "2" || a.Detail["invite"] != res.Invite.ID {
		t.Fatalf("audit: %+v", a)
	}

	// The new administrator signs in again and sets the password there.
	fresh := e.signIn(res.Invite.Token, uaPixel)
	if id := e.auth(fresh); id.Account.Role != RoleAdmin || id.HasPassword || !id.CanSetPassword {
		t.Fatalf("after signing in with the fresh invite: %+v", id)
	}
	if _, err := e.svc.SetPassword(ctx, fresh, "", wrongPassword); err != nil {
		t.Fatal(err)
	}
	if id := e.auth(fresh); !id.HasPassword || id.CanSetPassword || !id.StepUp() {
		t.Fatalf("after setting the password: %+v", id)
	}

	// Down and up again: the devices stay on the way down, go on the way
	// up, and the password that was set still stands, so no device gets to
	// set a new one.
	if res, err := e.svc.SetRole(admin.actor(), maria.acc.ID, RoleViewer); err != nil || res.Invite != nil || res.SignedOut != 0 {
		t.Fatalf("demotion = %+v, %v", res, err)
	}
	if id := e.auth(fresh); id.Account.Role != RoleViewer || id.StepUp() || id.CanSetPassword {
		t.Fatalf("after the demotion: %+v", id)
	}
	res, err = e.svc.SetRole(admin.actor(), maria.acc.ID, RoleAdmin)
	if err != nil || res.Invite == nil || res.SignedOut != 1 {
		t.Fatalf("second promotion = %+v, %v", res, err)
	}
	e.noSession(fresh)
	again := e.signIn(res.Invite.Token, uaPixel)
	if id := e.auth(again); !id.HasPassword || id.CanSetPassword {
		t.Fatalf("after the second promotion: %+v", id)
	}
	_, err = e.svc.SetPassword(ctx, again, "", testPassword)
	retryAfter(t, err, ErrWrongPassword)

	// A disabled account that is made an administrator gets no invite.
	peter, _ := e.join("Próba Péter", RoleViewer, uaPixel)
	if _, err := e.svc.SetDisabled(admin.actor(), peter.acc.ID, true); err != nil {
		t.Fatal(err)
	}
	if res, err := e.svc.SetRole(admin.actor(), peter.acc.ID, RoleAdmin); err != nil || res.Invite != nil {
		t.Fatalf("promotion of a disabled account = %+v, %v", res, err)
	}
	// No change, no invite, nobody signed out.
	if res, err := e.svc.SetRole(admin.actor(), maria.acc.ID, RoleAdmin); err != nil || res.Invite != nil || res.SignedOut != 0 {
		t.Fatalf("SetRole to the same role = %+v, %v", res, err)
	}
	e.auth(again)
}

// An administrator who never set a password does not leave the account open
// to whichever of its devices asks first, months later.
func TestFirstPasswordOnlyFromAFreshSignIn(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	panna, inv := e.join("Példa Panna", RoleAdmin, uaPixel)
	if !panna.id.CanSetPassword || panna.id.HasPassword {
		t.Fatalf("a new administrator on the device that opened the invite: %+v", panna.id)
	}
	// It is the device's sign-in that counts, across a restart too.
	e.clock.Add(InviteWindow - time.Minute)
	e.reopen()
	if id := e.auth(panna.cookie); !id.CanSetPassword {
		t.Fatalf("23 hours 59 minutes after the invite was opened: %+v", id)
	}

	// A day after the invite was first opened it is over, for this device
	// and for every other one of the account.
	e.clock.Add(time.Minute)
	if id := e.auth(panna.cookie); id.CanSetPassword || id.HasPassword {
		t.Fatalf("a day after the invite was opened: %+v", id)
	}
	before := e.stateBytes()
	_, err := e.svc.SetPassword(ctx, panna.cookie, "", wrongPassword)
	wantErr(t, err, ErrFreshLinkRequired)
	if a := e.lastAudit(EventPasswordSet); a.Outcome != OutcomeRefused || a.Detail["reason"] != "fresh-link-required" || a.Actor != panna.acc.ID {
		t.Fatalf("audit of the refusal: %+v", a)
	}
	_, err = e.svc.StepUp(ctx, panna.cookie, wrongPassword)
	wantErr(t, err, ErrNoPassword)
	if !bytes.Equal(before, e.stateBytes()) {
		t.Fatal("the refusal changed the state")
	}
	wantOutcome(t, e.redeem(inv.Token, uaIPhone, ""), RedeemExpired)

	// Another administrator issues a new invite. The device that has been
	// signed in all along still may not; the one that opens the new link
	// may.
	e.stepUp(&admin)
	fresh, err := e.svc.NewInvite(admin.actor(), panna.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.SetPassword(ctx, panna.cookie, "", wrongPassword)
	wantErr(t, err, ErrFreshLinkRequired)
	phone := e.signIn(fresh.Token, uaIPhone)
	if id := e.auth(panna.cookie); id.CanSetPassword {
		t.Fatalf("the old device after a new invite: %+v", id)
	}
	id, err := e.svc.SetPassword(ctx, phone, "", wrongPassword)
	if err != nil || !id.StepUp() || !id.HasPassword || id.CanSetPassword {
		t.Fatalf("SetPassword on the freshly signed-in device = %+v, %v", id, err)
	}
	// From now on it is the password that counts, on every device.
	if _, err := e.svc.StepUp(ctx, panna.cookie, wrongPassword); err != nil {
		t.Fatal(err)
	}

	// A newer invite takes the right from the devices of the one before.
	rozi, first := e.join("Kis Rozália", RoleAdmin, uaPixel)
	if _, err := e.svc.NewInvite(admin.actor(), rozi.acc.ID); err != nil {
		t.Fatal(err)
	}
	if id := e.auth(rozi.cookie); id.CanSetPassword {
		t.Fatalf("a device of a replaced invite: %+v (invite %s)", id, first.ID)
	}
	// And a member is never asked.
	maria, _ := e.join("Minta Mária", "", uaPixel)
	if maria.id.CanSetPassword {
		t.Fatalf("a member: %+v", maria.id)
	}
	_, err = e.svc.SetPassword(ctx, maria.cookie, "", wrongPassword)
	wantErr(t, err, ErrForbidden)
}

// --- the delay after a wrong password is the device's own ---------------------------

func TestStepUpDelayIsPerDevice(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	e.clock.Add(time.Hour)
	// A second device of the account: a link that was passed on, a cookie
	// that was copied.
	other := e.signInAgain(admin.acc.ID, uaPixel)
	otherID := e.auth(other).Device.ID
	read := len(e.svc.Notices(0))

	wait := time.Duration(0)
	for n := 1; n <= 12; n++ {
		e.clock.Add(wait)
		_, err := e.svc.StepUp(ctx, other, wrongPassword)
		wait = retryAfter(t, err, ErrWrongPassword)
		if want := min(time.Second<<(n-1), StepUpMaxDelay); wait != want {
			t.Fatalf("wait of the guessing device after failure %d = %v; want %v", n, wait, want)
		}
	}
	// The administrators are told once, after the third.
	var told []Notice
	for _, n := range e.svc.Notices(0) {
		if n.Kind == NoticeWrongPassword {
			told = append(told, n)
		}
	}
	if len(told) != 1 || told[0].Account != admin.acc.ID || told[0].Session != otherID || told[0].Device != "Chrome · Android" {
		t.Fatalf("notices about the wrong passwords: %+v (of %d new)", told, len(e.svc.Notices(0))-read)
	}

	// The administrator's own device has not failed: the right password is
	// looked at there at once, in the middle of the other one's delay.
	if _, err := e.svc.StepUp(ctx, admin.cookie, testPassword); err != nil {
		t.Fatalf("the right password on a device that has not failed: %v", err)
	}
	// That does not let the guessing device off.
	_, err := e.svc.StepUp(ctx, other, testPassword)
	if got := retryAfter(t, err, ErrTooSoon); got != StepUpMaxDelay {
		t.Fatalf("the guessing device after the administrator got in: %v, wait %v", err, got)
	}
	// With the window open the administrator signs it out.
	admin.id = e.auth(admin.cookie)
	if _, err := e.svc.SignOutDevice(admin.actor(), admin.acc.ID, otherID); err != nil {
		t.Fatal(err)
	}
	e.noSession(other)

	// It survives a restart per device.
	second := e.signInAgain(admin.acc.ID, uaIPhone)
	for n := 1; n <= 3; n++ {
		_, err := e.svc.StepUp(ctx, second, wrongPassword)
		wait := retryAfter(t, err, ErrWrongPassword)
		if n == 3 {
			wait -= time.Second
		}
		e.clock.Add(wait)
	}
	e.reopen()
	_, err = e.svc.StepUp(ctx, second, testPassword)
	if got := retryAfter(t, err, ErrTooSoon); got != time.Second {
		t.Fatalf("after a restart: wait %v", got)
	}
	if _, err := e.svc.StepUp(ctx, admin.cookie, testPassword); err != nil {
		t.Fatalf("the other device after a restart: %v", err)
	}
}

// Many devices guessing a little each do not get around the delay: the
// account has a cap of its own.
func TestStepUpAccountCap(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	e.clock.Add(time.Hour)
	guesser := e.signInAgain(admin.acc.ID, uaPixel)
	wait := time.Duration(0)
	for n := 1; n <= StepUpAccountCap; n++ {
		e.clock.Add(wait)
		_, err := e.svc.StepUp(ctx, guesser, wrongPassword)
		wait = retryAfter(t, err, ErrWrongPassword)
	}
	if rec := e.svc.st.account(admin.acc.ID); rec.Failures != StepUpAccountCap {
		t.Fatalf("failures of the account: %d", rec.Failures)
	}
	// A further device starts at the longest delay, not at one second.
	fresh := e.signInAgain(admin.acc.ID, uaIPhone)
	_, err := e.svc.StepUp(ctx, fresh, wrongPassword)
	if got := retryAfter(t, err, ErrWrongPassword); got != StepUpMaxDelay {
		t.Fatalf("first failure of a new device above the cap: wait %v", got)
	}
	_, err = e.svc.StepUp(ctx, fresh, testPassword)
	retryAfter(t, err, ErrTooSoon)
	// Even then the administrator's own device is not kept out: it has
	// not failed.
	if _, err := e.svc.StepUp(ctx, admin.cookie, testPassword); err != nil {
		t.Fatalf("the right password on a device that has not failed, above the cap: %v", err)
	}
	// A right password ends the account's streak.
	if rec := e.svc.st.account(admin.acc.ID); rec.Failures != 0 {
		t.Fatalf("failures of the account after a right password: %d", rec.Failures)
	}
}

// --- signing a device out ends the invite it came in with ---------------------------

func TestSigningADeviceOutEndsItsInvite(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, inv := e.join("Minta Mária", "", uaPixel)
	tablet := e.signIn(inv.Token, uaIPhone)

	// The invite still works (first used a moment ago): without ending it
	// the device would be back with one press of the button.
	ended, err := e.svc.SignOutDevice(admin.actor(), maria.acc.ID, maria.id.Device.ID)
	if err != nil || !ended {
		t.Fatalf("SignOutDevice = %v, %v", ended, err)
	}
	e.noSession(maria.cookie)
	e.auth(tablet) // the account's other device stays
	res := e.redeem(inv.Token, uaPixel, "")
	if res.Outcome != RedeemUnknown || res.Name != "" || res.Token != "" {
		t.Fatalf("the link of a device that was signed out: %+v", res)
	}
	if a := e.lastAudit(EventInviteEnd); a.Actor != admin.acc.ID || a.Target != maria.acc.ID || a.Detail["reason"] != "device-signed-out" || a.Detail["invite"] != inv.ID {
		t.Fatalf("audit: %+v", a)
	}
	if st := e.status(maria.acc.ID); st.Invite.State != InviteEnded || st.Devices != 1 {
		t.Fatalf("status: %+v / %+v", st, st.Invite)
	}

	// Nothing to end when the invite no longer works anyway.
	ended, err = e.svc.SignOutDevice(admin.actor(), maria.acc.ID, e.auth(tablet).Device.ID)
	if err != nil || ended {
		t.Fatalf("SignOutDevice with the invite ended already = %v, %v", ended, err)
	}
	peter, pinv := e.join("Próba Péter", RoleAdmin, uaPixel)
	e.clock.Add(InviteWindow)
	e.stepUp(&admin)
	ended, err = e.svc.SignOutDevice(admin.actor(), peter.acc.ID, peter.id.Device.ID)
	if err != nil || ended {
		t.Fatalf("SignOutDevice a day after the invite was used = %v, %v", ended, err)
	}
	// That one merely ran out: its holder is still greeted by name.
	if res := e.redeem(pinv.Token, uaPixel, ""); res.Outcome != RedeemExpired || res.Name != "Próba Péter" {
		t.Fatalf("an invite that ran out: %+v", res)
	}
	// A device of an older invite does not end the newer one.
	vilma, _ := e.join("Valaki Vilma", "", uaPixel)
	newer, err := e.svc.NewInvite(admin.actor(), vilma.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ended, err := e.svc.SignOutDevice(admin.actor(), vilma.acc.ID, vilma.id.Device.ID); err != nil || ended {
		t.Fatalf("SignOutDevice of a device of a replaced invite = %v, %v", ended, err)
	}
	e.signIn(newer.Token, uaIPhone)
}

// --- an invite that was ended on purpose says nothing -------------------------------

func TestARevokedInviteAnswersLikeAnUnknownOne(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	if err := e.svc.SetContact(admin.actor(), Contact{Name: "Teszt Elek", Phone: "+36 30 123 4567"}); err != nil {
		t.Fatal(err)
	}
	maria, inv := e.invite("Minta Mária", "")
	if ended, err := e.svc.EndInvite(admin.actor(), maria.ID); err != nil || !ended {
		t.Fatalf("EndInvite = %v, %v", ended, err)
	}
	unknown, _ := e.svc.newToken()
	want := e.redeem(unknown, uaPixel, "")
	got := e.redeem(inv.Token, uaPixel, "")
	if got.Outcome != RedeemUnknown || got.Name != "" || got != want {
		t.Fatalf("a revoked invite = %+v; a token that never existed = %+v", got, want)
	}
	// The administrators still see whose link it was.
	if a := e.lastAudit(EventJoin); a.Target != maria.ID || a.Detail["reason"] != "ended" || a.Detail["why"] != "admin" || a.Detail["invite"] != inv.ID {
		t.Fatalf("audit: %+v", a)
	}

	// Disabled and enabled again: the old link stays dead and silent.
	peter, pinv := e.invite("Próba Péter", "")
	if _, err := e.svc.SetDisabled(admin.actor(), peter.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetDisabled(admin.actor(), peter.ID, false); err != nil {
		t.Fatal(err)
	}
	if res := e.redeem(pinv.Token, uaPixel, ""); res.Outcome != RedeemUnknown || res.Name != "" {
		t.Fatalf("the invite of an account that was disabled: %+v", res)
	}

	// An invite that was replaced by a newer one, or ran out, belongs to
	// the invited person with an old message: greeted by name.
	vilma, old := e.invite("Valaki Vilma", "")
	if _, err := e.svc.NewInvite(admin.actor(), vilma.ID); err != nil {
		t.Fatal(err)
	}
	if res := e.redeem(old.Token, uaPixel, ""); res.Outcome != RedeemExpired || res.Name != "Valaki Vilma" {
		t.Fatalf("a replaced invite: %+v", res)
	}
}

// --- the last administrator who can get in ------------------------------------------

func TestAnAdministratorOnPaperDoesNotCount(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	last := func(what string) {
		t.Helper()
		_, err := e.svc.SetRole(admin.actor(), admin.acc.ID, RoleEditor)
		if !errors.Is(err, ErrLastAdmin) {
			t.Fatalf("%s: demoting the only administrator who can get in: %v", what, err)
		}
		_, err = e.svc.SetDisabled(admin.actor(), admin.acc.ID, true)
		if !errors.Is(err, ErrLastAdmin) {
			t.Fatalf("%s: disabling the only administrator who can get in: %v", what, err)
		}
		_, err = e.svc.SetDisabled(CLI(), admin.acc.ID, true)
		if !errors.Is(err, ErrLastAdmin) {
			t.Fatalf("%s: disabling from the command line: %v", what, err)
		}
		e.auth(admin.cookie)
		if a := e.lastAudit(EventAccountDisable); a.Outcome != OutcomeRefused || a.Detail["reason"] != "last-admin" {
			t.Fatalf("%s: audit: %+v", what, a)
		}
	}

	// A second administrator who never opened the invite, and whose
	// invite was ended.
	second, inv := e.invite("Példa Panna", RoleAdmin)
	if _, err := e.svc.EndInvite(admin.actor(), second.ID); err != nil {
		t.Fatal(err)
	}
	last("the other administrator's invite was ended")

	// One whose invite ran out unopened.
	fresh, err := e.svc.NewInvite(admin.actor(), second.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Add(InviteTTL)
	e.stepUp(&admin)
	last("the other administrator's invite ran out")
	wantOutcome(t, e.redeem(fresh.Token, uaPixel, ""), RedeemExpired)
	_ = inv

	// One who was signed in once and no longer is.
	fresh, err = e.svc.NewInvite(admin.actor(), second.ID)
	if err != nil {
		t.Fatal(err)
	}
	phone := e.signIn(fresh.Token, uaPixel)
	e.clock.Add(InviteWindow)
	e.stepUp(&admin)
	if _, err := e.svc.EndAllSessions(admin.actor(), second.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.noSession(phone)
	last("the other administrator is signed out everywhere")

	// With a working invite for the other one it is allowed: somebody can
	// get in.
	if _, err := e.svc.NewInvite(admin.actor(), second.ID); err != nil {
		t.Fatal(err)
	}
	if res, err := e.svc.SetRole(admin.actor(), admin.acc.ID, RoleEditor); err != nil || res.Role != RoleEditor {
		t.Fatalf("demotion with another administrator who can get in = %+v, %v", res, err)
	}
}

// --- the audit log does not lose what was done ---------------------------------------

func TestAuditEntriesWaitForAFullDisk(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, _ := e.join("Minta Mária", "", uaPixel)
	peter, _ := e.join("Próba Péter", "", uaPixel)
	before := e.audit(AuditQuery{Limit: 1})[0].Seq

	e.diskFull(true)
	_, err := e.svc.SetDisabled(admin.actor(), maria.acc.ID, true)
	var unsaved *UnsavedError
	if !errors.As(err, &unsaved) {
		t.Fatalf("disabling on a full disk: %v", err)
	}
	e.noSession(maria.cookie)
	// Neither the change nor its entry is on disk, and the server says so.
	if len(e.audit(AuditQuery{Event: EventAccountDisable})) != 0 {
		t.Fatal("an entry was written to a full disk")
	}
	if st := e.svc.Status(); st.AuditPending == 0 || !st.Unsaved {
		t.Fatalf("status on a full disk: %+v", st)
	}
	if err := e.svc.Health(); !errors.Is(err, ErrUnsaved) {
		t.Fatalf("Health with a revocation and an audit entry in memory only: %v", err)
	}
	if err := e.svc.Flush(); !errors.As(err, &unsaved) {
		t.Fatalf("Flush on a full disk: %v", err)
	}
	// More happens meanwhile; the order is kept.
	if _, err := e.svc.EndAllSessions(admin.actor(), peter.acc.ID, ""); !errors.As(err, &unsaved) {
		t.Fatalf("signing out on a full disk: %v", err)
	}

	// Room again: the next flush writes it all, in order.
	e.diskFull(false)
	if err := e.svc.Flush(); err != nil {
		t.Fatalf("Flush with room again: %v", err)
	}
	if err := e.svc.Health(); err != nil {
		t.Fatalf("Health after the flush: %v", err)
	}
	if st := e.svc.Status(); st.AuditPending != 0 || st.Unsaved {
		t.Fatalf("status after the flush: %+v", st)
	}
	got := e.audit(AuditQuery{Limit: 2})
	if len(got) != 2 || got[1].Event != EventAccountDisable || got[1].Seq != before+1 || got[1].Target != maria.acc.ID ||
		got[0].Event != EventSignOutAll || got[0].Seq != before+2 || !got[1].Time.Equal(e.clock.Now()) {
		t.Fatalf("the entries after the flush: %+v", got)
	}
	// And nothing is reported missing at the next start.
	e.reopen()
	if got := e.audit(AuditQuery{Event: EventAuditGap}); len(got) != 0 {
		t.Fatalf("a gap was reported after a clean flush: %+v", got)
	}
	e.noSession(maria.cookie)

	// Close flushes too.
	e.diskFull(true)
	if _, err := e.svc.SetDisabled(CLI(), maria.acc.ID, false); err == nil {
		t.Fatal("enabling on a full disk worked")
	}
	if _, err := e.svc.EndAllSessions(CLI(), admin.acc.ID, ""); !errors.As(err, &unsaved) {
		t.Fatalf("signing out on a full disk: %v", err)
	}
	e.diskFull(false)
	e.reopen()
	if a := e.audit(AuditQuery{Limit: 1})[0]; a.Event != EventSignOutAll || a.Actor != "cli" {
		t.Fatalf("the newest entry after closing with entries waiting: %+v", a)
	}
	if got := e.audit(AuditQuery{Event: EventAuditGap}); len(got) != 0 {
		t.Fatalf("a gap was reported: %+v", got)
	}
}

// The server died between saving a change and recording it (or was stopped
// while the log could not be written): the next start says so.
func TestAChangeWithoutItsAuditEntryIsReported(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, _ := e.join("Minta Mária", "", uaPixel)
	if _, err := e.svc.SetRole(admin.actor(), maria.acc.ID, RoleViewer); err != nil {
		t.Fatal(err)
	}
	last := e.audit(AuditQuery{Limit: 1})[0]
	if last.Event != EventRoleChange {
		t.Fatalf("newest entry: %+v", last)
	}
	e.close()

	// Take the entry of the role change out of the log again, as if the
	// server had been killed before it was written.
	path := filepath.Join(e.dir, "logs", "audit.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cut := bytes.LastIndexByte(raw[:len(raw)-1], '\n') + 1
	if !bytes.Contains(raw[cut:], []byte(EventRoleChange)) {
		t.Fatalf("last line: %s", raw[cut:])
	}
	if err := os.WriteFile(path, raw[:cut], 0o600); err != nil {
		t.Fatal(err)
	}

	e.open()
	gap := e.audit(AuditQuery{Limit: 1})[0]
	if gap.Event != EventAuditGap || gap.Actor != "server" || gap.Outcome != OutcomeFailed || gap.Seq != last.Seq+1 ||
		gap.Detail["from"] != itoa(int(last.Seq)) || gap.Detail["to"] != itoa(int(last.Seq)) {
		t.Fatalf("after a start with the state ahead of the log: %+v (the lost entry was %d)", gap, last.Seq)
	}
	n := e.svc.Notices(1)[0]
	if n.Kind != NoticeUnrecorded || !n.Unread() || n.Account != "" {
		t.Fatalf("notice: %+v", n)
	}
	// Once, not at every start.
	e.reopen()
	if got := e.audit(AuditQuery{Event: EventAuditGap}); len(got) != 1 {
		t.Fatalf("%d gap entries after a second start", len(got))
	}
	// An ordinary start reports nothing.
	if _, err := e.svc.SetRole(CLI(), maria.acc.ID, RoleEditor); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if got := e.audit(AuditQuery{Event: EventAuditGap}); len(got) != 1 {
		t.Fatalf("%d gap entries after an ordinary restart", len(got))
	}
}

// Nothing that somebody who is not signed in can cause takes room in the log
// of what accounts did.
func TestAnonymousRefusalsCannotPushOutTheAuditLog(t *testing.T) {
	defer func(n int64) { refusedMaxBytes = n }(refusedMaxBytes)
	if refusedMaxBytes != 256<<10 || refusedKeep != 1 || (int64(auditKeep)+1)*auditMaxBytes+(int64(refusedKeep)+1)*refusedMaxBytes > 10<<20 {
		t.Fatalf("the two logs may take %d x %d + %d x %d bytes", auditKeep+1, auditMaxBytes, refusedKeep+1, refusedMaxBytes)
	}
	refusedMaxBytes = 2048
	e := newEnv(t)
	admin := e.admin()
	maria, inv := e.invite("Minta Mária", "")
	if _, err := e.svc.NewInvite(admin.actor(), maria.ID); err != nil { // ends inv
		t.Fatal(err)
	}
	mainLog := func() []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(e.dir, "logs", "audit.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := mainLog()
	top := e.audit(AuditQuery{Limit: 1})[0]

	// The administrators read both logs as one list, and page through it.
	first, _ := e.svc.newToken()
	e.redeem(first, uaPixel, "")
	page := e.audit(AuditQuery{Before: top.Seq + 2, Limit: 3})
	if len(page) != 3 || page[0].Seq != top.Seq+1 || page[1].Seq != top.Seq || page[0].Actor != "" || page[1].Actor == "" {
		t.Fatalf("a page across both logs: %+v", page)
	}

	// Weeks of it: made-up tokens, a real but ended invite, and requests
	// from another site (which the HTTP layer records without an actor).
	for range 100 {
		for range 10 {
			token, _ := e.svc.newToken()
			e.redeem(token, uaPixel, "")
			e.redeem(inv.Token, uaPixel, "")
		}
		if err := e.svc.Audit(Actor{}, "csrf-refused", OutcomeRefused, "", map[string]string{"route": "tree-edit"}); err != nil {
			t.Fatal(err)
		}
		e.clock.Add(3 * time.Hour)
	}
	if !bytes.Equal(before, mainLog()) {
		t.Fatal("refusals nobody signed in caused were written to the audit log of the accounts")
	}
	files := 0
	for name, content := range e.allFiles() {
		if strings.HasPrefix(name, "logs/refused.jsonl") {
			files++
			if int64(len(content)) > refusedMaxBytes {
				t.Errorf("%s is %d bytes", name, len(content))
			}
		}
	}
	if files != refusedKeep+1 {
		t.Fatalf("%d files of refusals", files)
	}

	// The administrators read both as one list, newest first, and what an
	// account did is still there.
	all := e.audit(AuditQuery{Limit: 1000})
	for i := 1; i < len(all); i++ {
		if all[i].Seq >= all[i-1].Seq {
			t.Fatalf("entries out of order: %d after %d", all[i].Seq, all[i-1].Seq)
		}
	}
	if all[0].Actor != "" || all[0].Seq <= top.Seq {
		t.Fatalf("newest entry: %+v", all[0])
	}
	kept := e.audit(AuditQuery{Account: admin.acc.ID, Limit: 1000})
	if len(kept) == 0 || kept[0].Seq != top.Seq {
		t.Fatalf("the entries of the administrator: %d, newest %+v; want %+v", len(kept), kept[0], top)
	}
	// The numbers go on after a restart, from the higher of the two.
	e.reopen()
	if err := e.svc.Audit(CLI(), "tick", OutcomeOK, "", nil); err != nil {
		t.Fatal(err)
	}
	if a := e.lastAudit("tick"); a.Seq != all[0].Seq+1 {
		t.Fatalf("after a restart: %d; the last number was %d", a.Seq, all[0].Seq)
	}
	if got := e.audit(AuditQuery{Event: EventAuditGap}); len(got) != 0 {
		t.Fatalf("a gap was reported: %+v", got)
	}
}
