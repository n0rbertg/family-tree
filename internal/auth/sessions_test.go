package auth

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"familytree/internal/store"
)

func TestSessionSlidingAndAbsoluteExpiry(t *testing.T) {
	e := newEnv(t)
	_, inv := e.invite("Minta Mária", "")
	idle := e.signIn(inv.Token, uaPixel)   // never used again
	used := e.signIn(inv.Token, uaWindows) // used now and then
	if id := e.auth(used); !id.Expires.Equal(t0.Add(SessionIdle)) {
		t.Fatalf("expires %v; want 180 days after sign-in", id.Expires)
	}

	// One nanosecond before 180 idle days: still in, and using it slides
	// the end along.
	e.clock.Set(t0.Add(SessionIdle - time.Nanosecond))
	id := e.auth(used)
	if !id.Refresh || !id.Device.LastSeen.Equal(e.clock.Now()) {
		t.Fatalf("use after 180 days less a moment: %+v", id)
	}
	// Exactly 180 days without use: out.
	e.clock.Set(t0.Add(SessionIdle))
	e.noSession(idle)
	e.auth(used)

	// Used again and again, it lives on, but not past 400 days.
	e.clock.Set(t0.Add(2*SessionIdle - time.Hour))
	id = e.auth(used)
	if !id.Expires.Equal(t0.Add(SessionMax)) {
		t.Fatalf("expires %v; want the absolute end %v", id.Expires, t0.Add(SessionMax))
	}
	e.clock.Set(t0.Add(SessionMax - time.Nanosecond))
	e.auth(used)
	e.clock.Set(t0.Add(SessionMax))
	e.noSession(used)

	// Malformed cookie values are no session, and cost no lookup.
	for _, c := range []string{"", "x", strings.Repeat("a", 44), strings.Repeat("é", 43), inv.Token} {
		e.noSession(c)
	}
}

func TestLastSeenIsWrittenSparingly(t *testing.T) {
	e := newEnv(t)
	m, _ := e.join("Minta Mária", "", uaPixel)
	before := e.stateBytes()

	for range 100 {
		if id := e.auth(m.cookie); id.Refresh || !id.Device.LastSeen.Equal(t0) {
			t.Fatalf("a request right after sign-in: %+v", id)
		}
	}
	e.clock.Set(t0.Add(10*time.Minute - time.Second))
	if id := e.auth(m.cookie); id.Refresh {
		t.Fatal("refresh before ten minutes have passed")
	}
	if !bytes.Equal(before, e.stateBytes()) {
		t.Fatal("the state file was written for a request within ten minutes of the last write")
	}

	e.clock.Set(t0.Add(10 * time.Minute))
	id := e.auth(m.cookie)
	if !id.Refresh || !id.Device.LastSeen.Equal(e.clock.Now()) || !id.Expires.Equal(e.clock.Now().Add(SessionIdle)) {
		t.Fatalf("after ten minutes: %+v", id)
	}
	after := e.stateBytes()
	if bytes.Equal(before, after) {
		t.Fatal("the last-seen time was not written after ten minutes")
	}
	e.clock.Add(time.Second)
	e.auth(m.cookie)
	if !bytes.Equal(after, e.stateBytes()) {
		t.Fatal("written again one second later")
	}
	if st := e.status(m.acc.ID); !st.LastSeen.Equal(t0.Add(10 * time.Minute)) {
		t.Fatalf("account last seen %v", st.LastSeen)
	}
	// It is on disk: a restart knows it.
	e.reopen()
	if d := e.svc.Devices(m.acc.ID); len(d) != 1 || !d[0].LastSeen.Equal(t0.Add(10*time.Minute)) || !d[0].Created.Equal(t0) {
		t.Fatalf("devices after a restart: %+v", d)
	}
}

func TestSignOutOneDeviceAndEverywhere(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, inv := e.join("Minta Mária", "", uaPixel)
	c2 := e.signIn(inv.Token, uaWindows)
	c3 := e.signIn(inv.Token, uaIPhone)
	peter, _ := e.join("Próba Péter", RoleViewer, uaPixel)

	// Signing out on the device itself.
	if err := e.svc.SignOut(c3); err != nil {
		t.Fatal(err)
	}
	e.noSession(c3)
	if err := e.svc.SignOut(c3); err != nil {
		t.Fatalf("signing out twice: %v", err)
	}
	if err := e.svc.SignOut("nonsense"); err != nil {
		t.Fatalf("signing out without a session: %v", err)
	}
	if a := e.lastAudit(EventSignOut); a.Actor != maria.acc.ID || a.Device != "Safari · iPhone" || a.Outcome != OutcomeOK {
		t.Fatalf("audit: %+v", a)
	}

	// One's own other device, from the device list: no admin needed.
	devices := e.svc.Devices(maria.acc.ID)
	if len(devices) != 2 {
		t.Fatalf("devices: %+v", devices)
	}
	var other string
	for _, d := range devices {
		if d.ID != maria.id.Device.ID {
			other = d.ID
		}
	}
	// Somebody else's device: not for a member, not for an administrator
	// without the admin window.
	wantErr(t, e.svc.EndSession(peter.actor(), maria.acc.ID, other), ErrForbidden)
	e.clock.Add(StepUpWindow)
	wantErr(t, e.svc.EndSession(admin.actor(), maria.acc.ID, other), ErrStepUpRequired)
	e.auth(c2)

	if err := e.svc.EndSession(maria.actor(), maria.acc.ID, other); err != nil {
		t.Fatal(err)
	}
	e.noSession(c2)
	e.auth(maria.cookie)
	wantErr(t, e.svc.EndSession(maria.actor(), maria.acc.ID, other), ErrNotFound)
	// A device id of another account does not work through one's own.
	wantErr(t, e.svc.EndSession(maria.actor(), maria.acc.ID, peter.id.Device.ID), ErrNotFound)

	// Everywhere but here, then everywhere.
	fresh, err := e.svc.NewInvite(CLI(), maria.acc.ID) // the first is spent
	if err != nil {
		t.Fatal(err)
	}
	c4 := e.signIn(fresh.Token, uaWindows)
	n, err := e.svc.EndAllSessions(maria.actor(), maria.acc.ID, maria.id.Device.ID)
	if err != nil || n != 1 {
		t.Fatalf("EndAllSessions (keep this device) = %d, %v", n, err)
	}
	e.noSession(c4)
	e.auth(maria.cookie)

	e.stepUp(&admin)
	n, err = e.svc.EndAllSessions(admin.actor(), maria.acc.ID, "")
	if err != nil || n != 1 {
		t.Fatalf("EndAllSessions by the administrator = %d, %v", n, err)
	}
	e.noSession(maria.cookie)
	if st := e.status(maria.acc.ID); st.State != StateSignedOut || st.Devices != 0 || st.LastSeen.IsZero() {
		t.Fatalf("status after signing out everywhere: %+v", st)
	}
	// An actor whose own session is gone can do nothing any more.
	wantErr(t, e.svc.EndSession(maria.actor(), maria.acc.ID, other), ErrNoSession)
	// Peter was not touched by any of it.
	e.auth(peter.cookie)
	e.reopen()
	e.noSession(maria.cookie)
	e.auth(peter.cookie)
}

func TestDisableAccountEverywhere(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, inv := e.join("Minta Mária", "", uaPixel)
	c2 := e.signIn(inv.Token, uaWindows)
	// The invite is still open for a third device.

	got, err := e.svc.SetDisabled(admin.actor(), maria.acc.ID, true)
	if err != nil || !got.Disabled {
		t.Fatalf("SetDisabled = %+v, %v", got, err)
	}
	// All sessions die at once.
	e.noSession(maria.cookie)
	e.noSession(c2)
	// The invite stops working, and says nothing about the person.
	res := e.redeem(inv.Token, uaIPhone, "")
	if res != (RedeemResult{Outcome: RedeemDisabled}) {
		t.Fatalf("invite of a disabled account: %+v", res)
	}
	st := e.status(maria.acc.ID)
	if !st.Disabled || st.Devices != 0 || st.Invite.State != InviteEnded {
		t.Fatalf("status: %+v / %+v", st, st.Invite)
	}
	if d := e.svc.Devices(maria.acc.ID); len(d) != 0 {
		t.Fatalf("devices of a disabled account: %+v", d)
	}
	if a := e.lastAudit(EventAccountDisable); a.Actor != admin.acc.ID || a.Target != maria.acc.ID || a.Detail["devices"] != "2" || a.Detail["invites"] != "1" {
		t.Fatalf("audit: %+v", a)
	}
	// No new invite, no acting with the old identity.
	_, err = e.svc.NewInvite(admin.actor(), maria.acc.ID)
	wantErr(t, err, ErrAccountDisabled)
	_, err = e.svc.SetPreferences(maria.actor(), Preferences{})
	wantErr(t, err, ErrNoSession)

	// It holds across a restart.
	e.reopen()
	e.noSession(maria.cookie)
	wantOutcome(t, e.redeem(inv.Token, uaIPhone, ""), RedeemDisabled)

	// Enabling brings nothing back: not the sessions, not the invite.
	if _, err := e.svc.SetDisabled(admin.actor(), maria.acc.ID, false); err != nil {
		t.Fatal(err)
	}
	e.noSession(maria.cookie)
	e.noSession(c2)
	res = e.redeem(inv.Token, uaIPhone, "")
	if res.Outcome != RedeemUnknown || res.Name != "" {
		t.Fatalf("old invite after enabling: %+v", res)
	}
	fresh, err := e.svc.NewInvite(admin.actor(), maria.acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.signIn(fresh.Token, uaIPhone)

	if _, err := e.svc.SetDisabled(admin.actor(), "a0000000000", true); err != ErrNotFound {
		t.Fatalf("disabling nobody: %v", err)
	}
}

// The disabled flag alone shuts an account out, also if a session or an
// invite of it were still in the state (as after a crash between two
// versions of the file, or an edit by hand).
func TestDisabledFlagAloneIsEnough(t *testing.T) {
	e := newEnv(t)
	maria, inv := e.join("Minta Mária", "", uaPixel)
	e.svc.mu.Lock()
	e.svc.st.account(maria.acc.ID).Disabled = true
	e.svc.mu.Unlock()

	e.noSession(maria.cookie)
	if res := e.redeem(inv.Token, uaWindows, ""); res != (RedeemResult{Outcome: RedeemDisabled}) {
		t.Fatalf("invite of a disabled account: %+v", res)
	}
	if res := e.redeem(inv.Token, uaWindows, maria.cookie); res != (RedeemResult{Outcome: RedeemDisabled}) {
		t.Fatalf("invite of a disabled account, with its old cookie: %+v", res)
	}
	_, err := e.svc.SetPreferences(maria.actor(), Preferences{})
	wantErr(t, err, ErrNoSession)
	_, err = e.svc.StepUp(ctx, maria.cookie, testPassword)
	wantErr(t, err, ErrNoSession)
	if st := e.status(maria.acc.ID); st.Devices != 0 || len(e.svc.Devices(maria.acc.ID)) != 0 {
		t.Fatalf("devices of a disabled account: %+v", st)
	}
	if st := e.svc.Status(); st.Devices != 0 {
		t.Fatalf("status: %+v", st)
	}
}

func TestTheLastAdministratorStays(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	_, err := e.svc.SetDisabled(admin.actor(), admin.acc.ID, true)
	wantErr(t, err, ErrLastAdmin)
	_, err = e.svc.SetRole(admin.actor(), admin.acc.ID, RoleEditor)
	wantErr(t, err, ErrLastAdmin)
	_, err = e.svc.SetRole(CLI(), admin.acc.ID, RoleViewer)
	wantErr(t, err, ErrLastAdmin)
	e.auth(admin.cookie)

	// A second administrator who is disabled does not count.
	second, _ := e.join("Példa Panna", RoleAdmin, uaPixel)
	if _, err := e.svc.SetDisabled(admin.actor(), second.acc.ID, true); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.SetRole(admin.actor(), admin.acc.ID, RoleEditor)
	wantErr(t, err, ErrLastAdmin)
	if _, err := e.svc.SetDisabled(admin.actor(), second.acc.ID, false); err != nil {
		t.Fatal(err)
	}
	// Nor does one who is enabled again but has no device and no invite
	// (see TestAnAdministratorOnPaperDoesNotCount).
	_, err = e.svc.SetRole(admin.actor(), admin.acc.ID, RoleEditor)
	wantErr(t, err, ErrLastAdmin)
	if _, err := e.svc.NewInvite(admin.actor(), second.acc.ID); err != nil {
		t.Fatal(err)
	}
	// With two enabled administrators who can get in one may go.
	if acc, err := e.svc.SetRole(admin.actor(), admin.acc.ID, RoleEditor); err != nil || acc.Role != RoleEditor {
		t.Fatalf("SetRole = %+v, %v", acc, err)
	}
	// ...and has given up the right to do such things.
	_, err = e.svc.SetRole(admin.actor(), second.acc.ID, RoleEditor)
	wantErr(t, err, ErrForbidden)
	if st := e.svc.Status(); st.Admins != 1 || st.Accounts != 2 {
		t.Fatalf("status: %+v", st)
	}
}

func TestRoleChangeRotatesSessions(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, inv := e.join("Minta Mária", "", uaPixel)
	c1 := maria.cookie
	c2 := e.signIn(inv.Token, uaWindows)

	acc, err := e.svc.SetRole(admin.actor(), maria.acc.ID, RoleViewer)
	if err != nil || acc.Role != RoleViewer {
		t.Fatalf("SetRole = %+v, %v", acc, err)
	}
	if a := e.lastAudit(EventRoleChange); a.Detail["from"] != "editor" || a.Detail["to"] != "viewer" || a.Target != maria.acc.ID || a.Actor != admin.acc.ID {
		t.Fatalf("audit: %+v", a)
	}

	// The new role holds from the very next request, and the device is
	// handed a new session id.
	id := e.auth(c1)
	if id.Account.Role != RoleViewer || id.Device.ID != maria.id.Device.ID {
		t.Fatalf("identity after the role change: %+v", id)
	}
	n1 := id.Token
	if !validToken(n1) || n1 == c1 || !id.Refresh {
		t.Fatalf("no replacement cookie offered: %+v", id)
	}
	// The answer may get lost or arrive twice: the old value keeps
	// working and is always answered with the same new one.
	for range 3 {
		if again := e.auth(c1); again.Token != n1 {
			t.Fatal("a different replacement was offered the second time")
		}
	}
	// Also across a restart.
	e.reopen()
	if again := e.auth(c1); again.Token != n1 {
		t.Fatal("a different replacement was offered after a restart")
	}

	// The browser comes back with the new value: that is the session now.
	e.clock.Add(time.Minute)
	id = e.auth(n1)
	if id.Token != "" || id.Device.ID != maria.id.Device.ID || !id.Device.Created.Equal(t0) || id.Account.Role != RoleViewer {
		t.Fatalf("with the new cookie: %+v", id)
	}
	// Requests already on their way with the old value still pass for two
	// minutes, and are not offered anything.
	e.clock.Add(rotateGrace - time.Nanosecond)
	if id := e.auth(c1); id.Token != "" {
		t.Fatal("a replacement was offered to the old value after the change-over")
	}
	e.clock.Add(time.Nanosecond)
	e.noSession(c1)
	e.auth(n1)

	// The second device is rotated on its own, to a different value.
	id2 := e.auth(c2)
	if !validToken(id2.Token) || id2.Token == n1 || id2.Token == c2 {
		t.Fatalf("second device: %+v", id2)
	}
	e.auth(id2.Token)
	if again := e.auth(id2.Token); again.Token != "" {
		t.Fatal("rotation did not finish")
	}
	if st := e.status(maria.acc.ID); st.Devices != 2 {
		t.Fatalf("%d devices after rotating; nobody was to be signed out", st.Devices)
	}

	// The absolute lifetime is not reset by a new id.
	e.clock.Set(t0.Add(SessionIdle - time.Hour))
	e.auth(n1)
	e.clock.Set(t0.Add(2*SessionIdle - 2*time.Hour))
	e.auth(n1)
	e.clock.Set(t0.Add(SessionMax))
	e.noSession(n1)

	// Neither value is in the file.
	for _, secret := range []string{c1, n1, c2, id2.Token} {
		if bytes.Contains(e.stateBytes(), []byte(secret)) {
			t.Fatal("a cookie value is in the state file")
		}
	}
}

func TestRoleChangeClosesTheAdminWindow(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	second, _ := e.join("Példa Panna", RoleAdmin, uaPixel)
	id, err := e.svc.SetPassword(context.Background(), second.cookie, "", wrongPassword)
	if err != nil || !id.StepUp() {
		t.Fatalf("second administrator's password: %+v, %v", id, err)
	}
	second.id = id

	// Demoted and promoted again within the half hour: the window that
	// was open must not come back.
	if _, err := e.svc.SetRole(admin.actor(), second.acc.ID, RoleEditor); err != nil {
		t.Fatal(err)
	}
	id = e.auth(second.cookie)
	if id.StepUp() || id.Account.Role != RoleEditor || id.HasPassword {
		t.Fatalf("after demotion: %+v", id)
	}
	_, _, err = e.svc.CreateAccount(second.actor(), NewAccount{Name: "Valaki Vilma"})
	wantErr(t, err, ErrForbidden)
	_, err = e.svc.StepUp(context.Background(), second.cookie, wrongPassword)
	wantErr(t, err, ErrForbidden)

	// Made an administrator again, the account is signed out and gets a
	// fresh invite (TestPromotionSignsTheAccountOutAndIssuesAFreshInvite).
	promoted, err := e.svc.SetRole(admin.actor(), second.acc.ID, RoleAdmin)
	if err != nil || promoted.Invite == nil {
		t.Fatalf("promotion = %+v, %v", promoted, err)
	}
	e.noSession(second.cookie)
	second.cookie = e.signIn(promoted.Invite.Token, uaPixel)
	id = e.auth(second.cookie)
	if id.StepUp() || id.Account.Role != RoleAdmin || !id.HasPassword || id.CanSetPassword {
		t.Fatalf("after promotion: %+v", id)
	}
	second.id = id
	_, _, err = e.svc.CreateAccount(second.actor(), NewAccount{Name: "Valaki Vilma"})
	wantErr(t, err, ErrStepUpRequired)
	// The password they had still works; nobody else could have set one.
	if _, err := e.svc.StepUp(context.Background(), second.cookie, wrongPassword); err != nil {
		t.Fatal(err)
	}

	// SetRole to the role one has is nothing.
	before := e.stateBytes()
	if _, err := e.svc.SetRole(admin.actor(), second.acc.ID, RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, e.stateBytes()) {
		t.Fatal("a role change to the same role was written")
	}
	_, err = e.svc.SetRole(admin.actor(), second.acc.ID, "owner")
	wantErr(t, err, ErrInvalid)
}

func TestSignedInPeopleStaySignedInOnAFullDisk(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, inv := e.join("Minta Mária", "", uaPixel)
	c2 := e.signIn(inv.Token, uaWindows)
	peter, peterInv := e.invite("Próba Péter", "")

	e.diskFull(true)
	e.clock.Add(15 * time.Minute)

	// Authenticate works and remembers the last-seen time in memory.
	id := e.auth(maria.cookie)
	if !id.Refresh || !id.Device.LastSeen.Equal(e.clock.Now()) {
		t.Fatalf("on a full disk: %+v", id)
	}
	if st := e.svc.Status(); !st.Unsaved || st.SaveErrors == 0 || st.LastSaveError == "" {
		t.Fatalf("status on a full disk: %+v", st)
	}

	// Whatever grants something fails and changes nothing.
	_, err := e.svc.Redeem(RedeemInput{Token: peterInv.Token, UserAgent: uaPixel})
	wantErr(t, err, store.ErrDiskFloor)
	_, _, err = e.svc.CreateAccount(admin.actor(), NewAccount{Name: "Valaki Vilma"})
	wantErr(t, err, store.ErrDiskFloor)
	_, err = e.svc.SetRole(admin.actor(), maria.acc.ID, RoleViewer)
	wantErr(t, err, store.ErrDiskFloor)
	if got := len(e.svc.Accounts()); got != 3 {
		t.Fatalf("%d accounts; the failed creation must leave none behind", got)
	}
	if id := e.auth(maria.cookie); id.Account.Role != RoleEditor || id.Token != "" {
		t.Fatalf("a role change that could not be saved took effect: %+v", id)
	}
	if st := e.status(peter.ID); st.Invite.Uses != 0 || st.Devices != 0 {
		t.Fatalf("a sign-in that could not be saved used the invite up: %+v", st.Invite)
	}

	// Taking access away works at once and says that it is not on disk.
	err = e.svc.EndSession(admin.actor(), maria.acc.ID, e.auth(c2).Device.ID)
	wantErr(t, err, ErrUnsaved)
	wantErr(t, err, store.ErrDiskFloor)
	e.noSession(c2)
	// Signing oneself out works without complaint.
	if err := e.svc.SignOut(maria.cookie); err != nil {
		t.Fatal(err)
	}
	e.noSession(maria.cookie)
	var unsaved *UnsavedError
	if err := e.svc.Maintain(); !errors.As(err, &unsaved) {
		t.Fatalf("Maintain on a full disk: %v", err)
	}
	// A wrong admin password is counted all the same.
	_, err = e.svc.StepUp(context.Background(), admin.cookie, wrongPassword)
	wantErr(t, err, ErrWrongPassword)
	_, err = e.svc.StepUp(context.Background(), admin.cookie, testPassword)
	wantErr(t, err, ErrTooSoon)
	if st := e.svc.Status(); st.AuditErrors == 0 || st.LastAuditError == "" {
		t.Fatalf("audit entries that could not be written are to be counted: %+v", st)
	}

	// A new session id that is due (after a role change) waits for the
	// disk too, and does not make every request try to write.
	e.diskFull(false)
	if _, err := e.svc.SetRole(CLI(), admin.acc.ID, RoleAdmin); err != nil { // no change
		t.Fatal(err)
	}
	second, _ := e.join("Példa Panna", RoleAdmin, uaPixel)
	if _, err := e.svc.SetRole(CLI(), second.acc.ID, RoleEditor); err != nil {
		t.Fatal(err)
	}
	e.diskFull(true)
	if id := e.auth(second.cookie); id.Token != "" || id.Account.Role != RoleEditor {
		t.Fatalf("a new session id was handed out that is not on disk: %+v", id)
	}
	failures := e.svc.Status().SaveErrors
	for range 50 {
		if id := e.auth(second.cookie); id.Token != "" {
			t.Fatal("a new session id was handed out that is not on disk")
		}
	}
	if got := e.svc.Status().SaveErrors; got != failures {
		t.Fatalf("%d more failed saves for 50 requests on a full disk", got-failures)
	}

	// Room again: the next Maintain writes everything, and a restart agrees.
	e.diskFull(false)
	if err := e.svc.Maintain(); err != nil {
		t.Fatal(err)
	}
	if st := e.svc.Status(); st.Unsaved {
		t.Fatalf("still unsaved: %+v", st)
	}
	e.reopen()
	e.noSession(c2)
	e.noSession(maria.cookie)
	e.auth(admin.cookie)
	_, err = e.svc.StepUp(context.Background(), admin.cookie, testPassword)
	wantErr(t, err, ErrTooSoon) // the failure count was written too
	e.signIn(peterInv.Token, uaPixel)

	// The new session id is tried again a minute after the disk refused.
	e.diskFull(true)
	e.auth(second.cookie)
	e.diskFull(false)
	if id := e.auth(second.cookie); id.Token != "" {
		t.Fatal("saving was tried again within a minute of a failure")
	}
	e.clock.Add(retrySave)
	if id := e.auth(second.cookie); !validToken(id.Token) {
		t.Fatalf("no new session id once the disk has room: %+v", id)
	}
}

func TestMaintainDropsWhatHasExpired(t *testing.T) {
	e := newEnv(t)
	maria, _ := e.join("Minta Mária", "", uaPixel)
	peter, _ := e.join("Próba Péter", "", uaWindows)
	if err := e.svc.Maintain(); err != nil {
		t.Fatal(err)
	}
	before := e.stateBytes()
	if err := e.svc.Maintain(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, e.stateBytes()) {
		t.Fatal("Maintain wrote although there was nothing to do")
	}

	e.clock.Add(SessionIdle - time.Hour)
	e.auth(peter.cookie)
	e.clock.Add(2 * time.Hour)
	if err := e.svc.Maintain(); err != nil {
		t.Fatal(err)
	}
	state := string(e.stateBytes())
	if strings.Contains(state, maria.id.Device.ID) || !strings.Contains(state, peter.id.Device.ID) {
		t.Fatal("Maintain is to drop the expired session and keep the live one")
	}
	if st := e.svc.Status(); st.Devices != 1 {
		t.Fatalf("status: %+v", st)
	}
}
