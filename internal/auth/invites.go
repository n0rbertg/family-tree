package auth

import (
	"slices"
	"strings"
	"time"
)

// What state an invite can be in.
const (
	// InviteUnused: waiting for its first use: an administrator's for at
	// most InviteTTL, a family link until FamilyInviteTTL after it was made.
	InviteUnused = "unused"
	// InviteOpen: used, and still signing in further devices.
	InviteOpen = "open"
	// InviteSpent: an administrator's invite that was used and is done
	// (three devices, or 24 hours have passed). A family link is never
	// spent.
	InviteSpent = "spent"
	// InviteExpired: an administrator's invite never used within InviteTTL,
	// or a family link FamilyInviteTTL after it was made, used or not.
	InviteExpired = "expired"
	// InviteEnded: ended by an administrator, replaced by a newer invite,
	// or its account was disabled or crossed the line between administrator
	// and family member.
	InviteEnded = "ended"
)

// Why an invite was ended.
const (
	endAdmin    = "admin"             // an administrator ended it ("end the link")
	endReplaced = "replaced"          // a newer invite was issued for the account
	endDisabled = "disabled"          // the account was disabled
	endDevice   = "device-signed-out" // a device that came in with it was signed out from elsewhere
	endRole     = "role-changed"      // the account became an administrator or stopped being one
)

// InviteInfo describes an invite without its token.
type InviteInfo struct {
	ID        string    `json:"id"`
	Account   string    `json:"account"`
	State     string    `json:"state"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"createdBy"`
	// Expires is when the invite stops working by itself. An
	// administrator's: 30 days after it was made while unused, 24 hours
	// after its first use while open. A family link's: 180 days after it
	// was made, unused or open. Zero for an invite that no longer works.
	Expires   time.Time `json:"expires,omitzero"`
	FirstUsed time.Time `json:"firstUsed,omitzero"`
	Uses      int       `json:"uses"`
	Ended     time.Time `json:"ended,omitzero"`
}

// Invite is a newly issued invite. Token is the secret that goes into the
// link (JoinLink); this is the only time it exists outside the link, since
// the state keeps only its hash. It is left out of JSON on purpose.
type Invite struct {
	InviteInfo
	Token string `json:"-"`
}

// JoinLink builds the link the administrator sends. publicURL is the
// configured origin of the site (FT_PUBLIC_URL), never the Host header of a
// request. The token travels in the fragment, which browsers do not send to
// servers and which therefore reaches no log.
func JoinLink(publicURL, token string) string {
	return strings.TrimRight(publicURL, "/") + "/join#" + token
}

// familyRule reports whether the invites of an account with this role
// follow the family rule (FamilyInviteTTL, any number of devices) rather
// than the administrator's (InviteTTL, then InviteDevices within
// InviteWindow). Anything that is not plainly an editor or a viewer gets
// the administrator's rule, the shorter one.
func familyRule(role Role) bool { return role == RoleEditor || role == RoleViewer }

// inviteState is the one place that says how long an invite works. The
// rule goes by the role the account has now, not by anything stored with
// the invite: nothing about it is written to state/auth.json, an older
// version of the application reading the same file applies its own, shorter
// rule to every invite, and an invite issued before this rule existed
// follows it from the moment the server starts.
//
//   - An administrator's invite waits InviteTTL for its first use and then
//     signs in InviteDevices devices within InviteWindow of that use.
//   - A family link (familyRule) works from the moment it is made until
//     FamilyInviteTTL later, however often it is opened. Only the newest
//     invite of the account can work: an older one that the
//     administrator's rule had let run out, and that a newer invite
//     therefore did not end when it was issued, counts as replaced (it
//     must not come back to life under the longer rule).
//
// An invite that was ended (Ended set) stays ended under either rule.
func (st *state) inviteState(r *inviteRec, now time.Time) string {
	if !r.Ended.IsZero() {
		return InviteEnded
	}
	if acc := st.account(r.Account); acc != nil && familyRule(acc.Role) {
		switch {
		case st.newestInvite(r.Account) != r:
			return InviteEnded // replaced; answered as such (revoked is false)
		case !now.Before(r.Created.Add(FamilyInviteTTL)):
			return InviteExpired
		case r.FirstUsed.IsZero():
			return InviteUnused
		}
		return InviteOpen
	}
	switch {
	case r.FirstUsed.IsZero():
		if now.Before(r.Created.Add(InviteTTL)) {
			return InviteUnused
		}
		return InviteExpired
	case r.Uses < InviteDevices && now.Before(r.FirstUsed.Add(InviteWindow)):
		return InviteOpen
	}
	return InviteSpent
}

// revoked reports whether the invite was ended on purpose, to shut out
// whoever holds the link: by an administrator, with a device that was
// signed out, or with the account being disabled. Such a link is answered
// like one that never existed. An invite that merely ran out, was used up,
// was replaced by a newer one or ended with a change of role is not
// revoked: its holder is the invited person with an old message, and is
// greeted by name.
func (r *inviteRec) revoked() bool {
	return !r.Ended.IsZero() && r.EndReason != endReplaced && r.EndReason != endRole
}

// inviteWorks reports whether the invite can sign a device in now.
func (st *state) inviteWorks(r *inviteRec, now time.Time) bool {
	s := st.inviteState(r, now)
	return s == InviteUnused || s == InviteOpen
}

func (st *state) inviteInfo(r *inviteRec, now time.Time) InviteInfo {
	out := InviteInfo{
		ID: r.ID, Account: r.Account, State: st.inviteState(r, now), Created: r.Created, CreatedBy: r.CreatedBy,
		FirstUsed: r.FirstUsed, Uses: r.Uses, Ended: r.Ended,
	}
	acc := st.account(r.Account)
	switch {
	case out.State != InviteUnused && out.State != InviteOpen:
	case acc != nil && familyRule(acc.Role):
		out.Expires = r.Created.Add(FamilyInviteTTL)
	case out.State == InviteUnused:
		out.Expires = r.Created.Add(InviteTTL)
	default:
		out.Expires = r.FirstUsed.Add(InviteWindow)
	}
	return out
}

// inviteByToken finds the invite of a token. Every stored hash is compared,
// in constant time and without stopping at a match, so the time taken does
// not depend on the token.
func (st *state) inviteByToken(token string) *inviteRec {
	if !validToken(token) {
		return nil
	}
	h := hashToken(kindInvite, token)
	var found *inviteRec
	for _, inv := range st.invites {
		if sameHash(inv.Hash, h) {
			found = inv
		}
	}
	return found
}

// newestInvite returns the account's invite issued last. That goes by the
// order of st.invites (addInvite appends, loading and trimming keep the
// order), not by Created: a clock stepped back must not make the link
// issued now look older than the one before it.
func (st *state) newestInvite(account string) *inviteRec {
	for i := len(st.invites) - 1; i >= 0; i-- {
		if inv := st.invites[i]; inv.Account == account {
			return inv
		}
	}
	return nil
}

// endInvites ends the account's invites that still work and returns how
// many there were.
func (tx *tx) endInvites(account, reason string) int {
	st, n := tx.w(), 0
	for _, inv := range st.invites {
		if inv.Account == account && st.inviteWorks(inv, tx.now) {
			inv.Ended, inv.EndReason = tx.now, reason
			n++
		}
	}
	return n
}

// endEveryInvite ends every invite of the account that has not been ended,
// whether it works under the account's present rule or not, and returns how
// many it ended. A change of role across the line between administrator and
// family member uses it: an invite that one rule calls run out may work
// under the other (inviteState), and must not.
func (tx *tx) endEveryInvite(account, reason string) int {
	n := 0
	for _, inv := range tx.w().invites {
		if inv.Account == account && inv.Ended.IsZero() {
			inv.Ended, inv.EndReason = tx.now, reason
			n++
		}
	}
	return n
}

// addInvite issues an invite for the account. An account has one working
// invite at a time: earlier ones end. Of the invites that no longer work
// only the newest few are kept. For an administrator without an admin
// password the new invite becomes the one whose devices may set it
// (accountRec.SetupInvite).
func (tx *tx) addInvite(by Actor, account string) (Invite, error) {
	token, err := tx.s.newToken()
	if err != nil {
		return Invite{}, err
	}
	st := tx.w()
	id, err := tx.s.freshID("i", 6, func(id string) bool { return st.invite(id) != nil })
	if err != nil {
		return Invite{}, err
	}
	if acc := st.account(account); acc != nil && familyRule(acc.Role) {
		// Under the family rule an invite the administrator's rule let run
		// out may still be within its 180 days: it ends now too, so that
		// whether it works never hangs on newestInvite alone.
		tx.endEveryInvite(account, endReplaced)
	} else {
		tx.endInvites(account, endReplaced)
	}
	rec := &inviteRec{ID: id, Hash: hashToken(kindInvite, token), Account: account, Created: tx.now, CreatedBy: by.who()}
	st.invites = append(st.invites, rec)
	if acc := st.account(account); acc != nil && acc.Role == RoleAdmin && acc.Password == "" {
		acc.SetupInvite = id
	}

	own := 0
	for _, inv := range st.invites {
		if inv.Account == account {
			own++
		}
	}
	if own > keptInvites {
		kept := st.invites[:0:0]
		for _, inv := range st.invites {
			if inv.Account == account && own > keptInvites {
				own--
				continue // the oldest come first
			}
			kept = append(kept, inv)
		}
		st.invites = kept
	}
	return Invite{InviteInfo: st.inviteInfo(rec, tx.now), Token: token}, nil
}

// familyIdle is how long, by its recorded LastSeen, a device must look
// unused before it gives way under step 4 of givesWay: FamilyDeviceIdle plus
// the touch interval, since LastSeen lags real use by up to that much.
func (s *Service) familyIdle() time.Duration { return FamilyDeviceIdle + s.touch }

// NewInvite issues a fresh invite for an account (a lost link, a new phone,
// a fourth device). The account's earlier invites stop working; its signed-in
// devices are not affected. Administrator with the admin window open, or the
// command line.
func (s *Service) NewInvite(by Actor, accountID string) (Invite, error) {
	var inv Invite
	err := s.run(hard, func(tx *tx) error {
		if err := tx.requireAdmin(by, EventInviteCreate, accountID); err != nil {
			return err
		}
		rec := tx.r().account(accountID)
		switch {
		case rec == nil:
			return ErrNotFound
		case rec.Disabled:
			return ErrAccountDisabled
		}
		var err error
		if inv, err = tx.addInvite(by, accountID); err != nil {
			return err
		}
		tx.audit(by, EventInviteCreate, OutcomeOK, accountID, "invite", inv.ID)
		return nil
	})
	if err != nil {
		return Invite{}, err
	}
	return inv, nil
}

// FamilyLink issues a fresh invite for an enabled account that is not an
// administrator, from the command line ("familytree admin family-link"),
// for when nobody can get into the admin area. It is what NewInvite does
// for such an account: the account's role makes it a family link
// (FamilyInviteTTL), earlier invites of the account stop working, and its
// signed-in devices stay signed in. Refused: an unknown account
// (ErrNotFound), an administrator (ErrIsAdmin: their way in is
// RecoveryInvite, under the administrator's rule), a disabled account
// (ErrAccountDisabled).
func (s *Service) FamilyLink(accountID string) (Account, Invite, error) {
	var acc Account
	var inv Invite
	err := s.run(hard, func(tx *tx) error {
		rec := tx.r().account(accountID)
		switch {
		case rec == nil:
			return ErrNotFound
		case !familyRule(rec.Role):
			tx.audit(CLI(), EventInviteCreate, OutcomeRefused, accountID, "reason", "admin")
			return ErrIsAdmin
		case rec.Disabled:
			return ErrAccountDisabled
		}
		var err error
		if inv, err = tx.addInvite(CLI(), accountID); err != nil {
			return err
		}
		acc = rec.Account
		tx.audit(CLI(), EventInviteCreate, OutcomeOK, accountID, "invite", inv.ID)
		return nil
	})
	if err != nil {
		return Account{}, Invite{}, err
	}
	return acc, inv, nil
}

// EndInvite ends the account's invite, if one is still working, and reports
// whether there was one. Devices that are already signed in stay signed in.
// It is in effect even when it cannot be written to disk (*UnsavedError).
// Administrator with the admin window open, or the command line.
func (s *Service) EndInvite(by Actor, accountID string) (bool, error) {
	ended := 0
	err := s.run(revoke, func(tx *tx) error {
		if err := tx.requireAdmin(by, EventInviteEnd, accountID); err != nil {
			return err
		}
		if tx.r().account(accountID) == nil {
			return ErrNotFound
		}
		for _, inv := range tx.r().invites {
			if inv.Account == accountID && tx.r().inviteWorks(inv, tx.now) {
				ended++
			}
		}
		if ended == 0 {
			return nil
		}
		tx.endInvites(accountID, endAdmin)
		tx.audit(by, EventInviteEnd, OutcomeOK, accountID)
		return nil
	})
	return ended > 0, err
}

// --- redeeming ----------------------------------------------------------------------

// RedeemInput is one press of the button on the join page.
type RedeemInput struct {
	// Token is what the page read from the link's fragment.
	Token string
	// UserAgent is the browser's User-Agent header; only a label made of
	// fixed words is kept of it (DeviceLabel).
	UserAgent string
	// Current is the value of the session cookie the browser sent along,
	// if any.
	Current string
}

// RedeemOutcome is what became of a redemption.
type RedeemOutcome string

const (
	// RedeemOK: the device is signed in.
	RedeemOK RedeemOutcome = "ok"
	// RedeemUnknown: no such invite, or one that was ended on purpose (by
	// an administrator, with a device that was signed out, or with the
	// account being disabled): whoever holds a revoked link learns nothing
	// from it. The page says only "ask the person who invited you".
	RedeemUnknown RedeemOutcome = "unknown"
	// RedeemExpired: the invite is known but no longer works because it
	// ran out (never used in 30 days), was used up, or was replaced by a
	// newer one. The result carries the account's display name so that the
	// page can greet the person, and nothing else about the account.
	RedeemExpired RedeemOutcome = "expired"
	// RedeemDisabled: the invite's account is disabled.
	RedeemDisabled RedeemOutcome = "disabled"
	// RedeemDeviceLimit: the invite works, but the account has MaxDevices
	// devices that were all used in the last 24 hours. Nothing was used
	// up; the administrator can sign one of the devices out. The result
	// carries the display name, as for RedeemExpired.
	RedeemDeviceLimit RedeemOutcome = "device-limit"
)

// RedeemResult is the answer to a redemption.
type RedeemResult struct {
	Outcome RedeemOutcome
	// Identity is set for RedeemOK.
	Identity *Identity
	// Token is the value for the session cookie of a new session. It is
	// empty when Reused is set.
	Token string
	// Reused: the browser was signed in already and simply stays so; no
	// device slot of the invite was used.
	Reused bool
	// Name is the account's display name, for RedeemExpired and
	// RedeemDeviceLimit only.
	Name string
}

// Redeem signs a device in with an invite token. It is the only thing an
// anonymous visitor can do, and it never comes near a password.
//
// How long an invite works goes by the account's role (inviteState): an
// administrator's invite works for InviteTTL (30 days) until its first use,
// and from then on for InviteDevices (3) devices within InviteWindow (24
// hours); the invite of an editor or a viewer (a family link) works from the
// moment it is made until FamilyInviteTTL (180 days) later, on any number of
// devices one after another. The outcome tells the cases apart; an error is returned only when the
// state cannot be read or written (ErrUnavailable, a full disk), and then
// nothing was used up.
//
// A browser that is signed in already (in.Current is a live session) is
// never signed in twice: the outcome is RedeemOK with Reused set and
// nothing changes, which is what "opening the old message again just opens
// the tree" needs. There are two exceptions, both with a working invite,
// and in both the device signs in with the invite like a new one (a device
// slot of the invite is used, the browser gets a new session cookie and
// its old session ends):
//   - the invite is for another account: the device changes over to it;
//   - the invite is the set-up invite of the device's own account, an
//     administrator without an admin password, and the device did not come
//     in with it (setsUp): the device then may set the password, as any
//     device that opens the new link may.
//
// At the device cap (MaxDevices) one device may give way to the new one
// (givesWay): it is signed out (not "from elsewhere": the invite it came in
// with does not end), and the administrators' notice about the new device
// names it. If none may, the sign-in is refused with RedeemDeviceLimit,
// nothing is used up and the administrators get a notice. For an
// administrator only a device unused for DeviceIdle (24 hours) gives way,
// so a device in use is never signed out by somebody else signing in. A
// family link is also opened, again and again, by browsers that keep no
// cookie (the one inside a messaging app): each opening is a new device,
// and the one before it, with the same link and the same kind of browser,
// gives way to it; so does a leftover duplicate of such a browser when
// the person comes in on another kind of device.
//
// Every new device raises a notice for the administrators, and every
// redemption that was refused is written to the audit log (rate limited,
// and in a file of its own, so that a flood cannot push real entries out).
func (s *Service) Redeem(in RedeemInput) (RedeemResult, error) {
	var res RedeemResult
	label := DeviceLabel(in.UserAgent)
	err := s.run(hard, func(tx *tx) error {
		st := tx.r()
		cur, _ := st.lookup(in.Current, tx.now)
		inv := st.inviteByToken(in.Token)
		var acc *accountRec
		if inv != nil {
			acc = st.account(inv.Account)
		}

		reason := ""
		switch {
		case inv == nil || acc == nil:
			reason = "unknown"
		case acc.Disabled:
			reason = "disabled"
		case !st.inviteWorks(inv, tx.now):
			reason = st.inviteState(inv, tx.now) // expired, spent or ended
		}
		// The device signs in afresh with the account's set-up invite (see
		// setsUp) in place of its session; otherwise a signed-in browser
		// stays as it is, unless the invite is a working one of another
		// account.
		setUp := cur != nil && reason == "" && cur.Account == acc.ID && setsUp(cur, acc, inv)
		if cur != nil && (reason != "" || cur.Account == acc.ID) && !setUp {
			// Signed in already: stay as you are.
			res = RedeemResult{Outcome: RedeemOK, Reused: true, Identity: st.identity(cur, tx.now)}
			return nil
		}
		anon := Actor{device: label}
		switch reason {
		case "":
		case "unknown":
			tx.auditJoinUnknown(anon)
			res = RedeemResult{Outcome: RedeemUnknown}
			return nil
		case "disabled":
			tx.auditJoinRefused(anon, acc.ID, reason, inv.ID)
			res = RedeemResult{Outcome: RedeemDisabled}
			return nil
		default:
			if inv.revoked() {
				// Recorded for the administrators, answered as if the link
				// had never existed: no name, no contact.
				tx.auditJoinRefused(anon, acc.ID, reason, inv.ID, "why", inv.EndReason)
				res = RedeemResult{Outcome: RedeemUnknown}
				return nil
			}
			tx.auditJoinRefused(anon, acc.ID, reason, inv.ID)
			res = RedeemResult{Outcome: RedeemExpired, Name: acc.Name}
			return nil
		}

		// The invite works. Is there room for another device?
		var replaced *sessionRec
		live := st.liveSessions(acc.ID, tx.now)
		if setUp {
			// The device takes the place of its own session: it needs no
			// room of its own.
			live = slices.DeleteFunc(slices.Clone(live), func(r *sessionRec) bool { return r.ID == cur.ID })
		}
		if len(live) >= MaxDevices {
			if replaced = givesWay(live, familyRule(acc.Role), inv.ID, label, tx.now, tx.s.familyIdle()); replaced == nil {
				tx.auditJoinRefused(anon, acc.ID, "device-limit", inv.ID)
				tx.notice(Notice{Kind: NoticeDeviceLimit, Account: acc.ID, Device: label})
				res = RedeemResult{Outcome: RedeemDeviceLimit, Name: acc.Name}
				return nil
			}
		}

		token, err := tx.s.newToken()
		if err != nil {
			return err
		}
		st = tx.w()
		id, err := tx.s.freshID("d", 6, func(id string) bool { return st.session(id) != nil })
		if err != nil {
			return err
		}
		inv, acc = st.inviteByToken(in.Token), st.account(acc.ID)
		if inv.FirstUsed.IsZero() {
			inv.FirstUsed = tx.now
		}
		inv.Uses++
		if acc.FirstSignIn.IsZero() {
			acc.FirstSignIn = tx.now
		}
		acc.LastSeen = tx.now

		// Sessions of the account that have expired go now, so the state
		// stays small also where Maintain is never called.
		drop := map[string]bool{}
		for _, r := range st.sessions {
			if r.Account == acc.ID && r.expired(tx.now) {
				drop[r.ID] = true
			}
		}
		if replaced != nil {
			drop[replaced.ID] = true
			tx.audit(Actor{account: acc.ID, session: replaced.ID, device: replaced.Device},
				EventSessionEnd, OutcomeOK, acc.ID, "reason", "device-limit")
		}
		if cur != nil {
			why := "changed-account"
			if setUp {
				why = "new-invite"
			}
			drop[cur.ID] = true
			tx.audit(Actor{account: cur.Account, session: cur.ID, device: cur.Device},
				EventSignOut, OutcomeOK, cur.Account, "reason", why)
		}
		if len(drop) > 0 {
			st.dropSessions(func(r *sessionRec) bool { return drop[r.ID] })
		}
		sess := &sessionRec{
			ID: id, Hash: hashToken(kindSession, token), Account: acc.ID, Device: label, Invite: inv.ID,
			Created: tx.now, LastSeen: tx.now,
		}
		st.sessions = append(st.sessions, sess)
		st.index()

		tx.audit(Actor{account: acc.ID, session: id, device: label}, EventSignIn, OutcomeOK, acc.ID,
			"invite", inv.ID, "use", itoa(inv.Uses))
		n := Notice{Kind: NoticeNewDevice, Account: acc.ID, Device: label, Session: id, Invite: inv.ID}
		if replaced != nil {
			n.Replaced = replaced.Device
			if n.Replaced == "" {
				n.Replaced = "?"
			}
		}
		tx.notice(n)
		res = RedeemResult{Outcome: RedeemOK, Token: token, Identity: st.identity(sess, tx.now)}
		return nil
	})
	if err != nil {
		return RedeemResult{}, err
	}
	return res, nil
}

// givesWay picks the device that makes room at the device cap for a new one
// signing in with the invite inviteID from a browser labelled label, or
// returns nil when none may. Among several candidates the one unused the
// longest goes (the first in live on a tie).
//
// For an administrator (family false) that is the device unused the
// longest, and only if it has been unused for DeviceIdle.
//
// For a family account, in this order:
//  1. a device that came in with the same link and has the same label,
//     however recently it was used: almost certainly the very browser that
//     opens the link again because it kept no cookie. Whoever else holds
//     the link could sign in with it anyway; what this adds is that such a
//     holder can push out a device of the same kind that came in with the
//     same link, and that device gets back in with the same link.
//  2. a device that came in with the same link and has the same label as
//     another device that came in with it, however recently it was used: a
//     duplicate left behind by a browser that keeps no cookie (the browser
//     inside a messaging app opened the link several times before the cap
//     was reached). Taking the idlest of all such devices always leaves the
//     newest device of every label signed in, so the person keeps one of
//     each kind of browser; a holder of the link gains nothing over step 1
//     but the choice of the kind it pushes out, and that device gets back
//     in with the same link;
//  3. as for an administrator: the device unused the longest, if unused
//     for DeviceIdle;
//  4. a device that came in with the same link, if unused for
//     FamilyDeviceIdle (10 minutes): the same person on another kind of
//     browser, or a browser whose label changed. A session's LastSeen
//     moves only once every TouchEvery (Authenticate), so a device in use
//     can look up to TouchEvery idler than it is: familyIdle is
//     FamilyDeviceIdle plus TouchEvery (Service.familyIdle), and a device
//     used within the last FamilyDeviceIdle never goes this way.
//
// A device that came in with another link, or one that is in use, stays,
// as for an administrator.
func givesWay(live []*sessionRec, family bool, inviteID, label string, now time.Time, familyIdle time.Duration) *sessionRec {
	idlest := func(keep func(*sessionRec) bool) *sessionRec {
		var out *sessionRec
		for _, r := range live {
			if keep(r) && (out == nil || r.LastSeen.Before(out.LastSeen)) {
				out = r
			}
		}
		return out
	}
	sameLink := func(r *sessionRec) bool { return r.Invite == inviteID }
	if family {
		if r := idlest(func(r *sessionRec) bool { return sameLink(r) && r.Device == label }); r != nil {
			return r
		}
		labels := map[string]int{}
		for _, r := range live {
			if sameLink(r) {
				labels[r.Device]++
			}
		}
		if r := idlest(func(r *sessionRec) bool { return sameLink(r) && labels[r.Device] > 1 }); r != nil {
			return r
		}
	}
	if r := idlest(func(*sessionRec) bool { return true }); r != nil && now.Sub(r.LastSeen) >= DeviceIdle {
		return r
	}
	if family {
		if r := idlest(sameLink); r != nil && now.Sub(r.LastSeen) >= familyIdle {
			return r
		}
	}
	return nil
}

// setsUp reports whether opening the invite on a device that is signed in
// to the invite's own account changes something: the account is an
// administrator without an admin password, the invite is the one whose
// devices may set it (accountRec.SetupInvite), and the device came in with
// another one. That is the device of an administrator who was given a new
// link because the day for setting the password ran out (or the old link
// was replaced): opening the new link there must do what it does on any
// other device. The same link opened again on a device that came in with
// it changes nothing.
func setsUp(cur *sessionRec, acc *accountRec, inv *inviteRec) bool {
	return acc.Role == RoleAdmin && acc.Password == "" && inv.ID == acc.SetupInvite && cur.Invite != inv.ID
}
