package auth

import (
	"context"
	"time"
)

// stepUpDelay is the wait after the n-th wrong password in a row: 1 s, 2 s,
// 4 s, … doubling up to StepUpMaxDelay (15 minutes, from the 11th on).
func stepUpDelay(failures int) time.Duration {
	switch {
	case failures <= 0:
		return 0
	case failures > 10:
		return StepUpMaxDelay
	}
	return time.Second << (failures - 1)
}

// remaining is how much of a delay that started at from is left at now. It
// can never exceed StepUpMaxDelay, also not when the clock was set back.
func remaining(from time.Time, delay time.Duration, now time.Time) time.Duration {
	w := from.Add(delay).Sub(now)
	if w <= 0 {
		return 0
	}
	return min(w, StepUpMaxDelay)
}

// failures is the device's count of wrong passwords in a row as it stands
// at now: nothing after StepUpForget without a failure.
func (r *sessionRec) failures(now time.Time) int {
	if r.Failures <= 0 || now.Sub(r.LastFailure) >= StepUpForget {
		return 0
	}
	return r.Failures
}

// failures is the same for the account as a whole.
func (a *accountRec) failures(now time.Time) int {
	if a.Failures <= 0 || now.Sub(a.LastFailure) >= StepUpForget {
		return 0
	}
	return a.Failures
}

// stepUpWait returns how long the device must still wait before a password
// is looked at again.
//
// The delay is the device's own: it doubles with every wrong password in a
// row entered on that device. A device that has not failed is never made
// to wait, so whoever knows the password gets in from their own device
// whatever another device of the account is doing. The account as a whole
// has a cap on top: from StepUpAccountCap failures in a row on all its
// devices together, every device that has itself failed waits the longest
// delay after each further failure, also one that has only just started
// guessing.
func stepUpWait(r *sessionRec, a *accountRec, now time.Time) time.Duration {
	own := r.failures(now)
	if own == 0 {
		return 0
	}
	w := remaining(r.LastFailure, stepUpDelay(own), now)
	if a.failures(now) >= StepUpAccountCap {
		w = max(w, remaining(a.LastFailure, StepUpMaxDelay, now))
	}
	return w
}

// clearFailures forgets the wrong passwords of the account and of all its
// devices.
func (tx *tx) clearFailures(rec *accountRec) {
	rec.Failures, rec.LastFailure = 0, time.Time{}
	for _, r := range tx.w().sessions {
		if r.Account == rec.ID {
			r.Failures, r.LastFailure = 0, time.Time{}
		}
	}
}

// clearPassword removes the account's admin password, its failure counts and
// every admin window it has open.
func (tx *tx) clearPassword(rec *accountRec) {
	rec.Password, rec.PasswordSet, rec.SetupInvite = "", time.Time{}, ""
	tx.clearFailures(rec)
	for _, r := range tx.w().sessions {
		if r.Account == rec.ID {
			r.StepUpUntil = time.Time{}
		}
	}
}

// maySetPassword reports whether the device may set the first admin
// password of its account: the account is an administrator without one,
// the device signed in with the invite that was issued for exactly that
// (the newest invite issued while the account was an administrator without
// a password), and no more than InviteWindow (24 hours) have passed since
// that invite was first used.
//
// Being signed in to the account is not enough. A device that was signed in
// before the account became an administrator, one that stayed behind after
// a password was removed, or one that comes back months after an
// administrator never set a password would otherwise own the account's
// admin rights with nothing but its cookie.
func (st *state) maySetPassword(r *sessionRec, a *accountRec, now time.Time) bool {
	if a.Role != RoleAdmin || a.Disabled || a.Password != "" || r.Invite == "" || r.Invite != a.SetupInvite {
		return false
	}
	inv := st.invite(r.Invite)
	return inv != nil && inv.Account == a.ID && !inv.FirstUsed.IsZero() && now.Before(inv.FirstUsed.Add(InviteWindow))
}

// check is what beginCheck found out about the session that wants a
// password looked at.
type check struct {
	account string // account id
	device  string // device id
	hash    string // the stored password hash at that moment; empty if none
	name    string // the account's display name, context for CheckPassword
	actor   Actor
}

// beginCheck is the gate in front of every password check: the cookie value
// must belong to a live session of an enabled administrator, the device
// must not be inside the delay after a wrong password, and no other check
// may be running for the account. Only then is the account marked as being
// checked; the caller must call endCheck. Nothing anonymous, and nobody but
// an administrator, gets past this to a password hash.
func (s *Service) beginCheck(token, event string, needPassword bool) (check, error) {
	var c check
	err := s.run(soft, func(tx *tx) error {
		st := tx.r()
		sess, _ := st.lookup(token, tx.now)
		if sess == nil {
			return ErrNoSession
		}
		acc := st.account(sess.Account)
		c = check{account: acc.ID, device: sess.ID, hash: acc.Password, name: acc.Name,
			actor: Actor{account: acc.ID, session: sess.ID, device: sess.Device}}
		if acc.Role != RoleAdmin {
			tx.audit(c.actor, event, OutcomeRefused, acc.ID, "reason", "not-admin")
			return ErrForbidden
		}
		switch {
		case acc.Password == "" && needPassword:
			return ErrNoPassword
		case acc.Password == "":
			if !st.maySetPassword(sess, acc, tx.now) {
				tx.audit(c.actor, event, OutcomeRefused, acc.ID, "reason", "fresh-link-required")
				return ErrFreshLinkRequired
			}
		default:
			if w := stepUpWait(sess, acc, tx.now); w > 0 {
				// Not looked at, not counted, and the wait is not extended:
				// hammering during the delay gains and costs nothing.
				return &RetryError{Err: ErrTooSoon, After: w}
			}
		}
		if s.checking[acc.ID] {
			return &RetryError{Err: ErrTooSoon, After: time.Second}
		}
		s.checking[acc.ID] = true
		return nil
	})
	return c, err
}

func (s *Service) endCheck(c check) {
	s.mu.Lock()
	delete(s.checking, c.account)
	s.mu.Unlock()
}

// recheck finds the session and account of a check again inside the change
// that records its result. The session may have ended, the role or the
// password changed while the hash was being computed; then the result is
// not used.
func (tx *tx) recheck(c check) (*sessionRec, *accountRec, error) {
	st := tx.w()
	sess, acc := st.session(c.device), st.account(c.account)
	switch {
	case sess == nil || acc == nil || sess.Account != acc.ID || !st.live(sess, tx.now):
		return nil, nil, ErrNoSession
	case acc.Role != RoleAdmin:
		return nil, nil, ErrForbidden
	case acc.Password != c.hash:
		return nil, nil, &RetryError{Err: ErrTooSoon, After: time.Second}
	}
	return sess, acc, nil
}

// wrongPassword records a failed check, on the device and on the account,
// and returns the error for it. The administrators are told when a device
// has failed StepUpNoticeAt times in a row.
func (tx *tx) wrongPassword(c check, sess *sessionRec, acc *accountRec, event string) error {
	sess.Failures = sess.failures(tx.now) + 1
	sess.LastFailure = tx.now
	acc.Failures = acc.failures(tx.now) + 1
	acc.LastFailure = tx.now
	tx.audit(c.actor, event, OutcomeFailed, acc.ID, "failures", itoa(sess.Failures))
	if sess.Failures == StepUpNoticeAt {
		tx.notice(Notice{Kind: NoticeWrongPassword, Account: acc.ID, Device: sess.Device, Session: sess.ID})
	}
	return &RetryError{Err: ErrWrongPassword, After: stepUpWait(sess, acc, tx.now)}
}

// StepUp checks the admin password for the session of a cookie value and,
// if it is right, unlocks admin actions for that session for StepUpWindow
// (30 minutes). Only the session it was entered in is unlocked.
//
// The password is looked at only for a live session of an enabled
// administrator: ErrNoSession and ErrForbidden come before any hashing, and
// so does ErrNoPassword (no password set yet; see SetPassword).
//
// A wrong password gives a *RetryError (ErrWrongPassword) and starts a
// delay for the device it was entered on that doubles with every further
// failure there, from one second up to StepUpMaxDelay (15 minutes). During
// the delay every attempt from that device, right or wrong, is refused
// unseen with a *RetryError (ErrTooSoon) and does not prolong the delay.
// The count is the device's own (see stepUpWait): another device of the
// account, a forwarded invite or a copied cookie, cannot keep the
// administrator out by guessing, because the right password entered on a
// device that has not failed is always looked at. The account as a whole
// has a cap on top (StepUpAccountCap). The counts are stored, so they
// survive a restart; a device's count starts again after a right password
// on it and after StepUpForget (24 hours) without a failure, and all of
// them when the command line issues a recovery invite. The delay is never a
// lock: the longest anyone waits is 15 minutes, and the command line always
// gets an administrator back in.
//
// The administrators get a notice (NoticeWrongPassword) when a device has
// failed StepUpNoticeAt times in a row; with the admin window open they
// can sign that device out (SignOutDevice).
//
// ctx bounds the wait for the one hashing slot.
func (s *Service) StepUp(ctx context.Context, token, password string) (*Identity, error) {
	c, err := s.beginCheck(token, EventStepUp, true)
	if err != nil {
		return nil, err
	}
	defer s.endCheck(c)

	ok := false
	if password != "" && len(password) <= 4*MaxPasswordLen {
		pw := normalizePassword(password)
		if err := s.argonDo(ctx, func() { ok = verifyPassword(c.hash, pw) }); err != nil {
			return nil, err
		}
	}
	var id *Identity
	var failed error
	err = s.run(soft, func(tx *tx) error {
		sess, acc, err := tx.recheck(c)
		if err != nil {
			return err
		}
		if !ok {
			// The failure is recorded by this change; the error goes to
			// the caller afterwards.
			failed = tx.wrongPassword(c, sess, acc, EventStepUp)
			return nil
		}
		sess.Failures, sess.LastFailure = 0, time.Time{}
		acc.Failures, acc.LastFailure = 0, time.Time{}
		sess.StepUpUntil = tx.now.Add(StepUpWindow)
		tx.audit(c.actor, EventStepUp, OutcomeOK, acc.ID)
		id = tx.w().identity(sess, tx.now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if failed != nil {
		return nil, failed
	}
	return id, nil
}

// SetPassword sets or changes the admin password of the administrator
// signed in with the cookie value, and opens the admin window for that
// session (other devices of the account lose theirs).
//
// If the account has a password, oldPassword must be it; a wrong one counts
// and delays exactly as in StepUp.
//
// If it has none (a new administrator, an account that was just made one,
// or after a reset), oldPassword is ignored, and what stands in for it is a
// fresh sign-in: only a device that signed in with the invite issued for
// the purpose, within 24 hours of that invite's first use, may set the
// first password (maySetPassword; Identity.CanSetPassword tells the page).
// Every other device of the account gets ErrFreshLinkRequired, however long
// it has been signed in: another administrator (NewInvite) or the command
// line issues a new invite. The administrators get a notice whenever a
// password is set.
//
// The new password must pass CheckPassword, with the account's name as
// context.
func (s *Service) SetPassword(ctx context.Context, token, oldPassword, newPassword string) (*Identity, error) {
	c, err := s.beginCheck(token, EventPasswordSet, false)
	if err != nil {
		return nil, err
	}
	defer s.endCheck(c)
	if err := CheckPassword(newPassword, c.name); err != nil {
		return nil, err
	}

	oldOK, hash := c.hash == "", ""
	var hashErr error
	err = s.argonDo(ctx, func() {
		if c.hash != "" && oldPassword != "" && len(oldPassword) <= 4*MaxPasswordLen {
			oldOK = verifyPassword(c.hash, normalizePassword(oldPassword))
		}
		if oldOK {
			hash, hashErr = hashPassword(s.rand, s.argon, normalizePassword(newPassword))
		}
	})
	if err != nil {
		return nil, err
	}
	if hashErr != nil {
		return nil, hashErr
	}
	if !oldOK {
		var failed error
		err = s.run(soft, func(tx *tx) error {
			sess, acc, err := tx.recheck(c)
			if err != nil {
				return err
			}
			failed = tx.wrongPassword(c, sess, acc, EventPasswordSet)
			return nil
		})
		if err != nil {
			return nil, err
		}
		return nil, failed
	}

	var id *Identity
	err = s.run(hard, func(tx *tx) error {
		sess, acc, err := tx.recheck(c)
		if err != nil {
			return err
		}
		changed := acc.Password != ""
		if !changed && !tx.w().maySetPassword(sess, acc, tx.now) {
			// The invite was replaced, or its 24 hours ran out, while the
			// hash was being computed.
			tx.audit(c.actor, EventPasswordSet, OutcomeRefused, acc.ID, "reason", "fresh-link-required")
			return ErrFreshLinkRequired
		}
		acc.Password, acc.PasswordSet, acc.SetupInvite = hash, tx.now, ""
		tx.clearFailures(acc)
		for _, r := range tx.w().sessions {
			if r.Account == acc.ID {
				r.StepUpUntil = time.Time{}
			}
		}
		sess.StepUpUntil = tx.now.Add(StepUpWindow)
		detail := "set"
		if changed {
			detail = "changed"
		}
		tx.audit(c.actor, EventPasswordSet, OutcomeOK, acc.ID, "what", detail)
		tx.notice(Notice{Kind: NoticePasswordSet, Account: acc.ID, Device: sess.Device, Session: sess.ID})
		id = tx.w().identity(sess, tx.now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return id, nil
}

// EndStepUp closes the admin window of the session of a cookie value
// ("lock"). A session without an open window, or no session, is not an
// error.
func (s *Service) EndStepUp(token string) error {
	return s.run(soft, func(tx *tx) error {
		sess, _ := tx.r().lookup(token, tx.now)
		if sess == nil || sess.StepUpUntil.IsZero() {
			return nil
		}
		tx.w().session(sess.ID).StepUpUntil = time.Time{}
		return nil
	})
}

// PasswordReset is what ResetPassword did.
type PasswordReset struct {
	Account Account
	// Invite is the fresh invite: the only way back into the account, and
	// the one whose devices may set the new password.
	Invite Invite
	// HadPassword: there was a password to remove.
	HadPassword bool
	// SignedOut is the number of devices that were signed out.
	SignedOut int
}

// startAfresh signs the account out everywhere and issues a fresh invite,
// which ends its earlier ones. It is how an account becomes an
// administrator without a password, and how an administrator's password is
// removed: from then on the only way into the account, and so to its first
// password, is the link that is returned to whoever asked.
func (tx *tx) startAfresh(by Actor, rec *accountRec) (Invite, int, error) {
	id := rec.ID
	gone := tx.w().dropSessions(func(r *sessionRec) bool { return r.Account == id })
	inv, err := tx.addInvite(by, id)
	if err != nil {
		return Invite{}, 0, err
	}
	return inv, len(gone), nil
}

// ResetPassword removes an administrator's admin password, for one who has
// forgotten it. In the same change the account is signed out on all its
// devices and its invites end, and a fresh invite is returned: its link is
// the one way back in, and whoever opens it sets the new password. Nothing
// less would do: an account without a password that kept its devices would
// hand its admin rights to whichever of them asked first.
//
// An administrator cannot reset their own password this way (ErrForbidden):
// changing it takes the old one (SetPassword). The account must be an
// enabled administrator (ErrNotAdmin, ErrAccountDisabled). Another
// administrator with the admin window open, or the command line.
func (s *Service) ResetPassword(by Actor, accountID string) (PasswordReset, error) {
	var out PasswordReset
	err := s.run(hard, func(tx *tx) error {
		if err := tx.requireAdmin(by, EventPasswordClear, accountID); err != nil {
			return err
		}
		if by.system == "" && by.account == accountID {
			tx.audit(by, EventPasswordClear, OutcomeRefused, accountID, "reason", "own-password")
			return ErrForbidden
		}
		switch cur := tx.r().account(accountID); {
		case cur == nil:
			return ErrNotFound
		case cur.Role != RoleAdmin:
			return ErrNotAdmin
		case cur.Disabled:
			return ErrAccountDisabled
		}
		rec := tx.w().account(accountID)
		out.HadPassword = rec.Password != ""
		tx.clearPassword(rec)
		var err error
		if out.Invite, out.SignedOut, err = tx.startAfresh(by, rec); err != nil {
			return err
		}
		out.Account = rec.Account
		tx.audit(by, EventPasswordClear, OutcomeOK, accountID, "devices", itoa(out.SignedOut), "invite", out.Invite.ID)
		return nil
	})
	if err != nil {
		return PasswordReset{}, err
	}
	return out, nil
}
