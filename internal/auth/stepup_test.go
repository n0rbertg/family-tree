package auth

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

// retryAfter returns the wait of a *RetryError that matches want.
func retryAfter(t *testing.T, err, want error) time.Duration {
	t.Helper()
	var re *RetryError
	if !errors.As(err, &re) || !errors.Is(err, want) {
		t.Fatalf("error = %v; want a RetryError with %v", err, want)
	}
	return re.After
}

func TestStepUpIsOnlyForSignedInAdministrators(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	maria, _ := e.join("Minta Mária", "", uaPixel)

	// No session, an ended session: 401 before anything else.
	_, err := e.svc.StepUp(ctx, "", testPassword)
	wantErr(t, err, ErrNoSession)
	other, _ := e.svc.newToken()
	_, err = e.svc.StepUp(ctx, other, testPassword)
	wantErr(t, err, ErrNoSession)
	_, err = e.svc.SetPassword(ctx, other, "", testPassword)
	wantErr(t, err, ErrNoSession)

	// An editor: forbidden, for step-up and for setting a password alike.
	_, err = e.svc.StepUp(ctx, maria.cookie, testPassword)
	wantErr(t, err, ErrForbidden)
	_, err = e.svc.SetPassword(ctx, maria.cookie, "", testPassword)
	wantErr(t, err, ErrForbidden)
	if a := e.lastAudit(EventPasswordSet); a.Outcome != OutcomeRefused || a.Actor != maria.acc.ID || a.Detail["reason"] != "not-admin" {
		t.Fatalf("audit: %+v", a)
	}

	// A demoted administrator who knows the password: still forbidden, and
	// the password is not even looked at (nothing is counted).
	second, _ := e.join("Példa Panna", RoleAdmin, uaPixel)
	if _, err := e.svc.SetPassword(ctx, second.cookie, "", wrongPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetRole(admin.actor(), second.acc.ID, RoleEditor); err != nil {
		t.Fatal(err)
	}
	for _, pw := range []string{wrongPassword, "something else entirely"} {
		_, err = e.svc.StepUp(ctx, second.cookie, pw)
		wantErr(t, err, ErrForbidden)
	}
	if rec := e.svc.st.account(second.acc.ID); rec.Failures != 0 {
		t.Fatalf("%d failures counted for an account that may not try", rec.Failures)
	}

	// A disabled administrator has no session to try with.
	if _, err := e.svc.SetRole(admin.actor(), second.acc.ID, RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetDisabled(admin.actor(), second.acc.ID, true); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.StepUp(ctx, second.cookie, wrongPassword)
	wantErr(t, err, ErrNoSession)

	// An administrator without a password is told so.
	third, _ := e.join("Valaki Vilma", RoleAdmin, uaPixel)
	_, err = e.svc.StepUp(ctx, third.cookie, testPassword)
	wantErr(t, err, ErrNoPassword)
	if id := e.auth(third.cookie); id.HasPassword || id.StepUp() {
		t.Fatalf("identity of an administrator without a password: %+v", id)
	}
}

func TestStepUpWindow(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	phone := e.signInAgain(admin.acc.ID, uaPixel)

	// The window belongs to the session the password was entered in.
	if id := e.auth(phone); id.StepUp() || !id.HasPassword {
		t.Fatalf("the other device: %+v", id)
	}
	e.clock.Add(time.Hour)
	if id := e.auth(admin.cookie); id.StepUp() {
		t.Fatal("window open an hour after the password was set")
	}
	id, err := e.svc.StepUp(ctx, admin.cookie, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	opened := e.clock.Now()
	if !id.StepUp() || !id.StepUpUntil.Equal(opened.Add(StepUpWindow)) {
		t.Fatalf("after StepUp: %+v", id)
	}
	if err := id.RequireStepUp(); err != nil {
		t.Fatal(err)
	}
	if e.auth(phone).StepUp() {
		t.Fatal("the password entered on one device opened the window on another")
	}
	if a := e.lastAudit(EventStepUp); a.Outcome != OutcomeOK || a.Actor != admin.acc.ID || a.Session != id.Device.ID {
		t.Fatalf("audit: %+v", a)
	}

	// Open until the last moment of the thirty minutes, also for the
	// service's own check; shut at thirty minutes sharp.
	e.clock.Set(opened.Add(StepUpWindow - time.Nanosecond))
	id = e.auth(admin.cookie)
	if !id.StepUp() {
		t.Fatal("window shut before thirty minutes")
	}
	if _, _, err := e.svc.CreateAccount(id.Actor(), NewAccount{Name: "Minta Mária"}); err != nil {
		t.Fatal(err)
	}
	e.clock.Set(opened.Add(StepUpWindow))
	id = e.auth(admin.cookie)
	if id.StepUp() || !id.StepUpUntil.IsZero() {
		t.Fatal("window open at thirty minutes")
	}
	wantErr(t, id.RequireStepUp(), ErrStepUpRequired)
	_, _, err = e.svc.CreateAccount(id.Actor(), NewAccount{Name: "Próba Péter"})
	wantErr(t, err, ErrStepUpRequired)
	if a := e.lastAudit(EventAccountCreate); a.Outcome != OutcomeRefused || a.Detail["reason"] != "step-up-required" {
		t.Fatalf("audit of the refusal: %+v", a)
	}

	// Locking by hand.
	e.stepUp(&admin)
	if err := e.svc.EndStepUp(admin.cookie); err != nil {
		t.Fatal(err)
	}
	if e.auth(admin.cookie).StepUp() {
		t.Fatal("window open after EndStepUp")
	}
	// The window survives a restart (it is part of the session).
	e.stepUp(&admin)
	e.reopen()
	if !e.auth(admin.cookie).StepUp() {
		t.Fatal("window lost in a restart")
	}
}

// signInAgain gives an account one more device through a fresh invite.
func (e *env) signInAgain(account, ua string) string {
	e.t.Helper()
	inv, err := e.svc.NewInvite(CLI(), account)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.signIn(inv.Token, ua)
}

func TestStepUpDelayGrowsAndSurvivesARestart(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	e.clock.Add(time.Hour)

	// 1 s, 2 s, 4 s … after each wrong password.
	wait := time.Duration(0)
	for n := 1; n <= 12; n++ {
		e.clock.Add(wait)
		_, err := e.svc.StepUp(ctx, admin.cookie, wrongPassword)
		wait = retryAfter(t, err, ErrWrongPassword)
		want := min(time.Second<<(n-1), StepUpMaxDelay)
		if wait != want {
			t.Fatalf("wait after failure %d = %v; want %v", n, wait, want)
		}
		if a := e.lastAudit(EventStepUp); a.Outcome != OutcomeFailed || a.Detail["failures"] != itoa(n) {
			t.Fatalf("audit of failure %d: %+v", n, a)
		}

		if n == 3 {
			// During the delay nothing is looked at: the right password
			// is refused like any other, the wait is not prolonged and
			// nothing is counted.
			e.clock.Add(wait - time.Second)
			for range 5 {
				_, err := e.svc.StepUp(ctx, admin.cookie, testPassword)
				if got := retryAfter(t, err, ErrTooSoon); got != time.Second {
					t.Fatalf("remaining wait = %v; want 1s", got)
				}
			}
			if rec := e.svc.st.account(admin.acc.ID); rec.Failures != 3 {
				t.Fatalf("attempts during the delay were counted: %d", rec.Failures)
			}
			wait = time.Second
		}
		if n == 6 {
			// A restart forgets nothing.
			e.reopen()
			_, err := e.svc.StepUp(ctx, admin.cookie, testPassword)
			if got := retryAfter(t, err, ErrTooSoon); got != wait {
				t.Fatalf("wait after a restart = %v; want %v", got, wait)
			}
		}
	}
	// It never gets longer than fifteen minutes, so nobody can lock the
	// administrator out for good: after the wait the right password works
	// and the count starts again.
	if wait != StepUpMaxDelay {
		t.Fatalf("longest wait = %v", wait)
	}
	e.clock.Add(wait - time.Nanosecond)
	_, err := e.svc.StepUp(ctx, admin.cookie, testPassword)
	retryAfter(t, err, ErrTooSoon)
	e.clock.Add(time.Nanosecond)
	if _, err := e.svc.StepUp(ctx, admin.cookie, testPassword); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.StepUp(ctx, admin.cookie, wrongPassword)
	if got := retryAfter(t, err, ErrWrongPassword); got != time.Second {
		t.Fatalf("wait after the first failure of a new round = %v", got)
	}

	// Failures are forgotten after a quiet day.
	e.clock.Add(time.Second)
	_, err = e.svc.StepUp(ctx, admin.cookie, wrongPassword)
	retryAfter(t, err, ErrWrongPassword) // second: 2 s
	e.clock.Add(StepUpForget)
	_, err = e.svc.StepUp(ctx, admin.cookie, wrongPassword)
	if got := retryAfter(t, err, ErrWrongPassword); got != time.Second {
		t.Fatalf("wait after a quiet day = %v; want to start at 1s again", got)
	}

	// A clock that was set back cannot stretch the wait.
	e.clock.Add(-30 * day)
	_, err = e.svc.StepUp(ctx, admin.cookie, testPassword)
	if got := retryAfter(t, err, ErrTooSoon); got > StepUpMaxDelay {
		t.Fatalf("wait with the clock set back = %v", got)
	}

	// Empty and absurdly long input counts as wrong, without hashing.
	e.clock.Add(31 * day)
	for _, pw := range []string{"", strings.Repeat("x", 4*MaxPasswordLen+1)} {
		_, err = e.svc.StepUp(ctx, admin.cookie, pw)
		e.clock.Add(retryAfter(t, err, ErrWrongPassword))
	}
}

func TestRecoveryInviteClearsTheDelay(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	for range 8 {
		_, err := e.svc.StepUp(ctx, admin.cookie, wrongPassword)
		e.clock.Add(retryAfter(t, err, ErrWrongPassword) - time.Second)
		e.clock.Add(time.Second)
	}
	_, err := e.svc.StepUp(ctx, admin.cookie, wrongPassword)
	if got := retryAfter(t, err, ErrWrongPassword); got != 256*time.Second {
		t.Fatalf("ninth failure: wait %v", got)
	}

	// Without a reset the password stays and the delay goes.
	acc, inv, err := e.svc.RecoveryInvite(admin.acc.ID, false)
	if err != nil || acc.ID != admin.acc.ID || !validToken(inv.Token) {
		t.Fatalf("RecoveryInvite = %+v, %v", acc, err)
	}
	phone := e.signIn(inv.Token, uaPixel)
	if _, err := e.svc.StepUp(ctx, phone, testPassword); err != nil {
		t.Fatalf("step-up after recovery: %v", err)
	}
	if a := e.lastAudit(EventRecovery); a.Actor != "cli" || a.Target != admin.acc.ID || a.Detail["password"] != "" {
		t.Fatalf("audit: %+v", a)
	}

	// With a reset the password is gone and so is every device of the
	// account: a device that stayed signed in could set the new password.
	// Whoever opens the new link sets it, without the old one.
	_, inv, err = e.svc.RecoveryInvite(admin.acc.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	e.noSession(phone)
	e.noSession(admin.cookie)
	tablet := e.signIn(inv.Token, uaIPhone)
	if id := e.auth(tablet); id.StepUp() || id.HasPassword || !id.CanSetPassword {
		t.Fatalf("after a reset: %+v", id)
	}
	_, err = e.svc.StepUp(ctx, tablet, testPassword)
	wantErr(t, err, ErrNoPassword)
	id, err := e.svc.SetPassword(ctx, tablet, "", wrongPassword)
	if err != nil || !id.StepUp() {
		t.Fatalf("new password after a reset: %+v, %v", id, err)
	}
	if a := e.lastAudit(EventRecovery); a.Detail["password"] != "cleared" || a.Detail["devices"] != "2" {
		t.Fatalf("audit: %+v", a)
	}

	// Only for administrators who are not disabled.
	maria, _ := e.invite("Minta Mária", "")
	_, _, err = e.svc.RecoveryInvite(maria.ID, false)
	wantErr(t, err, ErrNotAdmin)
	_, _, err = e.svc.RecoveryInvite("a0000000000", false)
	wantErr(t, err, ErrNotFound)
	second, _ := e.invite("Példa Panna", RoleAdmin)
	if _, err := e.svc.SetDisabled(CLI(), second.ID, true); err != nil {
		t.Fatal(err)
	}
	_, _, err = e.svc.RecoveryInvite(second.ID, false)
	wantErr(t, err, ErrAccountDisabled)
}

func TestSetAndChangePassword(t *testing.T) {
	e := newEnv(t)
	acc, inv, err := e.svc.Bootstrap(NewAccount{Name: "Teszt Elek"})
	if err != nil {
		t.Fatal(err)
	}
	pc := e.signIn(inv.Token, uaWindows)
	phone := e.signIn(inv.Token, uaPixel)

	// What is refused as a new password.
	for pw, want := range map[string]error{
		"tizennégy betű":              ErrPasswordTooShort,
		"":                            ErrPasswordTooShort,
		strings.Repeat("ab cd ", 50):  ErrPasswordTooLong,
		"aaaaaaaaaaaaaaaaaaaa":        ErrPasswordWeak,
		"jelszó123456789":             ErrPasswordWeak,
		"Teszt Elek 1946 teszt elek":  ErrPasswordWeak,
		"lila tehén\x00repül az égen": ErrInvalid,
	} {
		_, err := e.svc.SetPassword(ctx, pc, "", pw)
		wantErr(t, err, want)
	}
	if id := e.auth(pc); id.HasPassword {
		t.Fatal("a refused password was set")
	}

	// No password yet: the signed-in administrator sets one, and that
	// opens the window on this device only.
	id, err := e.svc.SetPassword(ctx, pc, "ignored when none is set", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if !id.StepUp() || !id.HasPassword || !id.StepUpUntil.Equal(t0.Add(StepUpWindow)) {
		t.Fatalf("after setting the password: %+v", id)
	}
	if id := e.auth(phone); id.StepUp() || !id.HasPassword {
		t.Fatalf("the other device: %+v", id)
	}
	if a := e.lastAudit(EventPasswordSet); a.Outcome != OutcomeOK || a.Detail["what"] != "set" || a.Actor != acc.ID {
		t.Fatalf("audit: %+v", a)
	}
	n := e.svc.Notices(1)[0]
	if n.Kind != NoticePasswordSet || n.Account != acc.ID || n.Device != "Chrome · Windows" {
		t.Fatalf("notice: %+v", n)
	}
	if st := e.status(acc.ID); !st.HasPassword {
		t.Fatalf("status: %+v", st)
	}

	// Changing it takes the old one, from whichever device.
	if _, err := e.svc.StepUp(ctx, phone, testPassword); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.SetPassword(ctx, phone, "", wrongPassword)
	if got := retryAfter(t, err, ErrWrongPassword); got != time.Second {
		t.Fatalf("wait after a wrong old password = %v", got)
	}
	_, err = e.svc.SetPassword(ctx, phone, testPassword, wrongPassword)
	retryAfter(t, err, ErrTooSoon) // the delay guards this door too
	e.clock.Add(time.Second)
	_, err = e.svc.SetPassword(ctx, phone, wrongPassword, wrongPassword)
	retryAfter(t, err, ErrWrongPassword)
	e.clock.Add(2 * time.Second)
	// A weak new password is refused without the old one being counted.
	_, err = e.svc.SetPassword(ctx, phone, "whatever it was", "password12345678")
	wantErr(t, err, ErrPasswordWeak)

	id, err = e.svc.SetPassword(ctx, phone, testPassword, wrongPassword)
	if err != nil || !id.StepUp() {
		t.Fatalf("changing the password: %+v, %v", id, err)
	}
	if a := e.lastAudit(EventPasswordSet); a.Detail["what"] != "changed" {
		t.Fatalf("audit: %+v", a)
	}
	// The window of the other device is shut, the old password is dead,
	// the new one works; also after a restart.
	if e.auth(pc).StepUp() {
		t.Fatal("the other device kept its admin window through a password change")
	}
	e.reopen()
	_, err = e.svc.StepUp(ctx, pc, testPassword)
	retryAfter(t, err, ErrWrongPassword)
	e.clock.Add(time.Second)
	if _, err := e.svc.StepUp(ctx, pc, wrongPassword); err != nil {
		t.Fatal(err)
	}

	// Neither password is in any file, and the hash is argon2id.
	state := e.stateBytes()
	if !bytes.Contains(state, []byte(`"password": "$argon2id$v=19$m=16,t=1,p=1$`)) {
		t.Fatal("no argon2id hash in the state file")
	}
	for name, content := range e.allFiles() {
		for _, pw := range []string{testPassword, wrongPassword} {
			if bytes.Contains(content, []byte(pw)) {
				t.Fatalf("a password is in %s", name)
			}
		}
	}
}

func TestResetPassword(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	second, old := e.join("Példa Panna", RoleAdmin, uaPixel)
	if _, err := e.svc.SetPassword(ctx, second.cookie, "", wrongPassword); err != nil {
		t.Fatal(err)
	}
	tablet := e.signIn(old.Token, uaIPhone)

	// Not one's own, not by a non-admin, not for somebody who is not an
	// administrator.
	maria, _ := e.join("Minta Mária", "", uaPixel)
	before := e.stateBytes()
	_, err := e.svc.ResetPassword(admin.actor(), admin.acc.ID)
	wantErr(t, err, ErrForbidden)
	_, err = e.svc.ResetPassword(maria.actor(), second.acc.ID)
	wantErr(t, err, ErrForbidden)
	_, err = e.svc.ResetPassword(admin.actor(), "a0000000000")
	wantErr(t, err, ErrNotFound)
	_, err = e.svc.ResetPassword(admin.actor(), maria.acc.ID)
	wantErr(t, err, ErrNotAdmin)
	if !bytes.Equal(before, e.stateBytes()) {
		t.Fatal("a refused reset changed something")
	}

	// The password goes, and with it every device of the account and its
	// invite: the one way back in is the link in the answer.
	res, err := e.svc.ResetPassword(admin.actor(), second.acc.ID)
	if err != nil || !res.HadPassword || res.SignedOut != 2 || res.Account.ID != second.acc.ID || !validToken(res.Invite.Token) {
		t.Fatalf("ResetPassword = %+v, %v", res, err)
	}
	e.noSession(second.cookie)
	e.noSession(tablet)
	wantOutcome(t, e.redeem(old.Token, uaPixel, ""), RedeemExpired)
	if a := e.lastAudit(EventPasswordClear); a.Actor != admin.acc.ID || a.Target != second.acc.ID || a.Detail["devices"] != "2" {
		t.Fatalf("audit: %+v", a)
	}
	if st := e.status(second.acc.ID); st.HasPassword || st.Devices != 0 {
		t.Fatalf("status after the reset: %+v", st)
	}

	fresh := e.signIn(res.Invite.Token, uaPixel)
	if id := e.auth(fresh); id.HasPassword || id.StepUp() || !id.CanSetPassword {
		t.Fatalf("after signing in with the new link: %+v", id)
	}
	if _, err := e.svc.SetPassword(ctx, fresh, "", testPassword); err != nil {
		t.Fatal(err)
	}
	e.auth(admin.cookie)

	// A disabled administrator has nothing to reset.
	if _, err := e.svc.SetDisabled(admin.actor(), second.acc.ID, true); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ResetPassword(admin.actor(), second.acc.ID)
	wantErr(t, err, ErrAccountDisabled)
}

func TestOnePasswordCheckAtATime(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	e.clock.Add(time.Hour)

	// Somebody holds the hashing slot. A first attempt waits for it...
	e.svc.argonSem <- struct{}{}
	waiting, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.StepUp(waiting, admin.cookie, testPassword)
		done <- err
	}()
	for {
		e.svc.mu.Lock()
		marked := e.svc.checking[admin.acc.ID]
		e.svc.mu.Unlock()
		if marked {
			break
		}
		time.Sleep(time.Millisecond)
	}
	// ...and while it does, a second guess for the same account is turned
	// away at the door.
	_, err := e.svc.StepUp(ctx, admin.cookie, wrongPassword)
	retryAfter(t, err, ErrTooSoon)
	_, err = e.svc.SetPassword(ctx, admin.cookie, wrongPassword, testPassword)
	retryAfter(t, err, ErrTooSoon)

	// A request that goes away stops waiting and leaves nothing behind.
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled StepUp: %v", err)
	}
	<-e.svc.argonSem
	if rec := e.svc.st.account(admin.acc.ID); rec.Failures != 0 {
		t.Fatalf("failures = %d", rec.Failures)
	}
	if _, err := e.svc.StepUp(ctx, admin.cookie, testPassword); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultArgon2Parameters(t *testing.T) {
	if DefaultArgon2.MemoryKiB != 64*1024 || DefaultArgon2.Time < 2 {
		t.Fatalf("default parameters: %+v", DefaultArgon2)
	}
	e := newEnv(t)
	hash, err := hashPassword(e.svc.rand, DefaultArgon2, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=3,p=1$") {
		t.Fatalf("hash = %s", hash)
	}
	if !verifyPassword(hash, testPassword) {
		t.Fatal("the right password does not verify")
	}
	if verifyPassword(hash, wrongPassword) {
		t.Fatal("a wrong password verifies")
	}

	// Hashes that cannot be read, or ask for absurd amounts of memory,
	// match nothing and are not computed.
	for _, bad := range []string{
		"", "plain", "$argon2i$v=19$m=65536,t=3,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
		"$argon2id$v=19$m=99999999,t=3,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
		"$argon2id$v=19$m=65536,t=999,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
		"$argon2id$v=19$m=65536,t=3,p=200$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
		"$argon2id$v=19$m=65536,t=3,p=1$c2FsdHNhbHQ$",
		"$argon2id$v=18$m=65536,t=3,p=1$c2FsdHNhbHQ$aGFzaGhhc2hoYXNoaGFzaA",
	} {
		start := time.Now()
		if verifyPassword(bad, testPassword) {
			t.Fatalf("%q verifies", bad)
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("%q was computed", bad)
		}
	}
	if _, err := Open(e.st, Options{Argon2: Argon2Params{Time: 1, MemoryKiB: 1 << 30, Threads: 1}}); err == nil {
		t.Fatal("absurd parameters accepted")
	}
}

func TestCheckPassword(t *testing.T) {
	good := []string{
		testPassword, wrongPassword,
		"Tizenöt-Betűs-Jelszó!",
		"Xk9#mQ2$vL7@pR4!",
		"a nagymama meggyes rétese",
	}
	for _, pw := range good {
		if err := CheckPassword(pw, "Teszt Elek"); err != nil {
			t.Errorf("%q refused: %v", pw, err)
		}
	}
	bad := map[string]error{
		"rövid":                              ErrPasswordTooShort,
		"tizennégy betű":                     ErrPasswordTooShort, // 14 characters
		"aaaaaaaaaaaaaaa":                    ErrPasswordWeak,
		"abababababababab":                   ErrPasswordWeak,
		"abcabcabcabcabcabc":                 ErrPasswordWeak,
		"jelszójelszójelszó":                 ErrPasswordWeak,
		"123456789012345":                    ErrPasswordWeak,
		"987654321098765":                    ErrPasswordWeak,
		"abcdefghijklmnopq":                  ErrPasswordWeak,
		"qwertzuiopasdfghjkl":                ErrPasswordWeak,
		"QWERTYUIOP1234567":                  ErrPasswordWeak,
		"password1234567":                    ErrPasswordWeak,
		"Password123456789!":                 ErrPasswordWeak,
		"családfa2026admin":                  ErrPasswordWeak,
		"adminadminadmin1":                   ErrPasswordWeak,
		"Teszt Elek jelszó12":                ErrPasswordWeak,
		"correct horse battery staple":       ErrPasswordWeak,
		"correct-horse-battery-staple-2":     ErrPasswordWeak,
		"correcthorsebatterystaple":          ErrPasswordWeak,
		"p-a-s-s-w-o-r-d-1-2-3-4":            ErrPasswordWeak,
		"tab\there is not allowed":           ErrInvalid,
		"\xff\xfe invalid utf-8 bytes":       ErrInvalid,
		strings.Repeat("hosszú jelszó ", 30): ErrPasswordTooLong,
	}
	for pw, want := range bad {
		if err := CheckPassword(pw, "Teszt Elek"); !errors.Is(err, want) {
			t.Errorf("%q: %v; want %v", pw, err, want)
		}
	}
	// Exactly fifteen characters, counted in characters, not bytes.
	if err := CheckPassword("öt szó, tizenöt"); err != nil {
		t.Errorf("15 characters refused: %v", err)
	}
	// The same password typed with composed and decomposed accents is one
	// password.
	if normalizePassword("tó és rét") != normalizePassword("tó és rét") {
		t.Error("passwords are not normalised")
	}
}
