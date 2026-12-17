package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"sort"
	"time"
)

// rotateGrace is how long the old cookie value is still accepted after the
// browser has used the new one, for requests that were already on their way.
const rotateGrace = 2 * time.Minute

// retrySave is how long after a failed save Authenticate waits before it
// tries again to save something that can wait (a pending new session id).
const retrySave = time.Minute

// identity builds the Identity of a live session.
func (st *state) identity(r *sessionRec, now time.Time) *Identity {
	acc := st.account(r.Account)
	id := &Identity{
		Account:        acc.Account,
		Device:         r.device(),
		Expires:        r.expires(),
		HasPassword:    acc.Role == RoleAdmin && acc.Password != "",
		CanSetPassword: st.maySetPassword(r, acc, now),
	}
	if acc.Role == RoleAdmin && now.Before(r.StepUpUntil) {
		id.StepUpUntil = r.StepUpUntil
	}
	return id
}

// rotated derives the replacement for a cookie value from the value itself
// and a random number kept with the session. Deriving it, instead of drawing
// a new random value, means every request that arrives with the old value
// while the replacement is pending is answered with the same new value, so
// it does not matter which of several parallel answers the browser keeps or
// whether one gets lost. Without the old value (256 random bits, stored
// only as a hash) the new one cannot be computed.
func rotated(token, nonce string) string {
	sum := sha256.Sum256([]byte(kindRotate + ":" + nonce + ":" + token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Authenticate returns who a session cookie value belongs to, or
// ErrNoSession. A session ends SessionIdle (180 days) after its last use
// and SessionMax (400 days) after it was created, whichever comes first,
// and at once when its device is signed out or its account disabled.
//
// The role, the disabled flag and the admin window are read from the state
// at every call, so a change takes effect with the next request.
//
// The last-seen time is written at most every ten minutes per device
// (Options.TouchEvery), not on every request, and never makes a request
// fail: on a full disk it is kept in memory. Identity.Refresh is set on
// those occasions so that the cookie's own lifetime slides too.
//
// After a role change the session id is replaced without signing the device
// out: Identity.Token carries the new cookie value. The old value stays
// good until the browser has come back with the new one (so a lost answer
// costs nothing), and for two more minutes after that.
func (s *Service) Authenticate(token string) (*Identity, error) {
	if !validToken(token) {
		return nil, ErrNoSession
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.unavailableErr(); err != nil {
		return nil, err
	}
	now := s.clock()
	sess, kind := s.st.lookup(token, now)
	if sess == nil {
		return nil, ErrNoSession
	}
	id := sess.ID

	newToken := ""
	if kind == hashCurrent && sess.Rotate {
		newToken = s.offerRotation(sess, token)
		sess = s.st.session(id)
	}
	refresh := newToken != ""
	if kind == hashNext || now.Sub(sess.LastSeen) >= s.touch {
		next := s.st.clone()
		r := next.session(id)
		if kind == hashNext {
			// The browser has the new value: it is the session's id now.
			r.Prev, r.PrevUntil = r.Hash, now.Add(rotateGrace)
			r.Hash, r.Next, r.Nonce, r.Rotate = r.Next, "", "", false
		}
		if now.After(r.LastSeen) {
			r.LastSeen = now
		}
		if acc := next.account(r.Account); now.After(acc.LastSeen) {
			acc.LastSeen = now
		}
		_ = s.install(next, soft)
		sess = s.st.session(id)
		refresh = true
	}
	out := s.st.identity(sess, now)
	out.Token, out.Refresh = newToken, refresh
	return out, nil
}

// offerRotation returns the replacement cookie value for a session whose id
// is to be replaced. The hash of the replacement must be on disk before the
// browser gets the value (after a restart the browser would otherwise hold
// a value nobody knows), so when it cannot be saved nothing is offered and
// the next request tries again. s.mu is held.
func (s *Service) offerRotation(sess *sessionRec, token string) string {
	if sess.Next != "" {
		return rotated(token, sess.Nonce)
	}
	if !s.failedAt.IsZero() && s.clock().Sub(s.failedAt) < retrySave {
		return "" // the disk has just refused; do not try with every request
	}
	nonce, err := s.newID("", 16)
	if err != nil {
		return ""
	}
	newToken := rotated(token, nonce)
	next := s.st.clone()
	r := next.session(sess.ID)
	r.Nonce, r.Next = nonce, hashToken(kindSession, newToken)
	if err := s.install(next, hard); err != nil {
		return ""
	}
	return newToken
}

// SignOut ends the session of a cookie value: "sign out" on the device
// itself. An unknown or ended session is not an error. The device is signed
// out even if that cannot be written to disk.
func (s *Service) SignOut(token string) error {
	return s.run(soft, func(tx *tx) error {
		sess, _ := tx.r().lookup(token, tx.now)
		if sess == nil {
			return nil
		}
		id := sess.ID
		tx.w().dropSessions(func(r *sessionRec) bool { return r.ID == id })
		tx.audit(Actor{account: sess.Account, session: id, device: sess.Device}, EventSignOut, OutcomeOK, sess.Account)
		return nil
	})
}

// SignOutDevice signs one device of an account out, by the device's id. A
// signed-in member may do this for their own devices; for somebody else's
// it takes an administrator with the admin window open (or the command
// line). It is in effect even when it cannot be written to disk
// (*UnsavedError).
//
// The invite the device came in with is ended as well if it still works,
// and inviteEnded says so: a device is signed out because it should not be
// there, and with the link still open it would be back with one press of
// the button. The account's other devices stay signed in; if its owner
// needs another device, a new invite is issued.
func (s *Service) SignOutDevice(by Actor, accountID, deviceID string) (inviteEnded bool, err error) {
	err = s.run(revoke, func(tx *tx) error {
		if err := tx.requireSelfOrAdmin(by, EventSessionEnd, accountID); err != nil {
			return err
		}
		sess := tx.r().session(deviceID)
		if sess == nil || sess.Account != accountID {
			return ErrNotFound
		}
		st := tx.w()
		st.dropSessions(func(r *sessionRec) bool { return r.ID == deviceID })
		tx.audit(by, EventSessionEnd, OutcomeOK, accountID, "device", deviceID, "label", sess.Device)
		if inv := st.invite(sess.Invite); inv != nil && inv.Account == accountID && st.inviteWorks(inv, tx.now) {
			inv.Ended, inv.EndReason = tx.now, endDevice
			inviteEnded = true
			tx.audit(by, EventInviteEnd, OutcomeOK, accountID, "invite", inv.ID, "reason", endDevice)
		}
		return nil
	})
	return inviteEnded, err
}

// EndSession is SignOutDevice for a caller that has no use for what became
// of the invite.
func (s *Service) EndSession(by Actor, accountID, deviceID string) error {
	_, err := s.SignOutDevice(by, accountID, deviceID)
	return err
}

// EndAllSessions signs an account out everywhere and returns the number of
// devices signed out. keepDevice, when not empty, is the id of one device
// that stays signed in ("sign out my other devices"). Who may: as for
// EndSession. The account's invites are not touched; to shut an account out
// completely use SetDisabled.
func (s *Service) EndAllSessions(by Actor, accountID, keepDevice string) (int, error) {
	n := 0
	err := s.run(revoke, func(tx *tx) error {
		if err := tx.requireSelfOrAdmin(by, EventSignOutAll, accountID); err != nil {
			return err
		}
		if tx.r().account(accountID) == nil {
			return ErrNotFound
		}
		drop := func(r *sessionRec) bool { return r.Account == accountID && r.ID != keepDevice }
		for _, r := range tx.r().sessions {
			if drop(r) {
				n++
			}
		}
		if n == 0 {
			return nil
		}
		tx.w().dropSessions(drop)
		tx.audit(by, EventSignOutAll, OutcomeOK, accountID, "devices", itoa(n))
		return nil
	})
	return n, err
}

// Devices lists the signed-in devices of an account, the most recently used
// first.
func (s *Service) Devices(accountID string) []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	acc := s.st.account(accountID)
	if acc == nil || acc.Disabled {
		return nil
	}
	var out []Device
	for _, r := range s.st.liveSessions(accountID, now) {
		out = append(out, r.device())
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out
}
