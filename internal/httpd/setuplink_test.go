package httpd

import (
	"net/http"
	"testing"

	"familytree/internal/auth"
)

// An administrator whose day for setting the admin password ran out opens a
// new link on the device that is still signed in: the device signs in afresh
// (a new session cookie) and may set the password. Until then the
// administrator without a password does not count for the last-administrator
// rule.
func TestNewLinkOnTheDeviceOfAnAdministratorWithoutAPassword(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	panna, token := e.invite(admin, "Példa Panna", auth.RoleAdmin)
	device := e.join(token, uaPixel)
	if su := device.me().StepUp; !su.CanSetPassword || su.HasPassword {
		t.Fatalf("the new administrator's device: %+v", su)
	}
	// The same link pressed again on this device: nothing changes.
	if out, r := device.press(token); out.Outcome != "ok" || r.setCookie != nil || out.Me == nil || !out.Me.StepUp.CanSetPassword {
		t.Fatalf("the same link pressed twice: %s", r.raw)
	}

	e.clock.Add(auth.InviteWindow)
	device.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).refused(http.StatusForbidden, CodeFreshLinkRequired)

	// Panna is signed in but can open no admin window: the only
	// administrator with a password may not let go.
	admin.unlock(adminPassword)
	admin.post("/api/admin/accounts/"+admin.account+"/role", map[string]string{"role": "editor"}).refused(http.StatusConflict, CodeLastAdmin)
	admin.post("/api/admin/accounts/"+admin.account+"/disable", nil).refused(http.StatusConflict, CodeLastAdmin)

	var renewed invitedJSON
	admin.post("/api/admin/accounts/"+panna+"/invite", nil).ok().into(&renewed)
	fresh := e.tokenOf(renewed.Invite.Link)

	before := *device
	oldDevice := device.me().Device.ID
	out, r := device.press(fresh)
	if out.Outcome != "ok" || out.Me == nil || r.setCookie == nil || device.cookie == before.cookie {
		t.Fatalf("the new link on the signed-in device: %s (cookie set: %v)", r.raw, r.setCookie != nil)
	}
	if out.Me.Account.ID != panna || out.Me.Device.ID == oldDevice || !out.Me.StepUp.CanSetPassword || out.Me.StepUp.HasPassword {
		t.Fatalf("after the new link: %+v", out.Me)
	}
	before.get("/api/me").refused(http.StatusUnauthorized, CodeNotSignedIn)
	if d := admin.accountDetail(panna); d.Account.Devices != 1 || d.Account.Invite == nil || d.Account.Invite.Uses != 1 {
		t.Fatalf("the account after the new link: %+v", d.Account)
	}
	// Pressed once more: nothing changes.
	if again, r := device.press(fresh); again.Outcome != "ok" || r.setCookie != nil || !again.Me.StepUp.CanSetPassword {
		t.Fatalf("the new link pressed twice: %s", r.raw)
	}
	if !e.audited(auth.EventSignOut, auth.OutcomeOK, "reason", "new-invite") {
		t.Error("the old session's end is not in the audit log")
	}

	var su stepUpJSON
	device.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).ok().into(&su)
	if !su.Active || !su.HasPassword {
		t.Fatalf("after setting the password: %+v", su)
	}
	// Now there is another administrator who can do admin work.
	admin.unlock(adminPassword)
	admin.post("/api/admin/accounts/"+admin.account+"/role", map[string]string{"role": "editor"}).ok()
}
