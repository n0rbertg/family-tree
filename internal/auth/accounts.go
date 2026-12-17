package auth

import (
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// NewAccount is what the administrator enters for a new member.
type NewAccount struct {
	Name string
	// Role: empty means editor, the default for invited relatives.
	Role Role
	// Lang: empty means Hungarian. TextSize: empty means normal.
	Lang     string
	TextSize string
	// PersonUID is the _UID of the person in the tree, or empty.
	PersonUID string
}

// AccountPatch changes an account; nil fields stay as they are. Role and
// the disabled flag have their own methods because they end or replace the
// account's sessions.
type AccountPatch struct {
	Name      *string
	Lang      *string
	TextSize  *string
	PersonUID *string
}

// Preferences are the two things members change for themselves.
type Preferences struct {
	Lang     *string
	TextSize *string
}

// What an account's sign-in state can be in the administrator's list.
const (
	// StateNeverOpened: no invite of the account has been used yet.
	StateNeverOpened = "never-opened"
	// StateSignedIn: at least one device is signed in.
	StateSignedIn = "signed-in"
	// StateSignedOut: was signed in once, has no device now.
	StateSignedOut = "signed-out"
)

// AccountStatus is an account as the administrator's list shows it.
type AccountStatus struct {
	Account
	State   string `json:"state"`
	Devices int    `json:"devices"`
	// FirstSignIn and LastSeen are zero for an account that was never
	// opened. LastSeen is accurate to about ten minutes.
	FirstSignIn time.Time `json:"firstSignIn,omitzero"`
	LastSeen    time.Time `json:"lastSeen,omitzero"`
	// Invite is the account's newest invite, if it has one.
	Invite *InviteInfo `json:"invite,omitempty"`
	// HasPassword: an admin password is set (administrators only).
	HasPassword bool `json:"hasPassword,omitempty"`
}

// cleanName normalises a display name: NFC, outer blanks removed, inner
// runs of blanks folded to one space. It refuses an empty name, one longer
// than MaxNameLen and one with control or formatting characters (which
// could reorder or hide text where the name is shown).
func cleanName(name, field string) (string, error) {
	if !utf8.ValidString(name) {
		return "", invalid(field)
	}
	name = strings.Join(strings.Fields(norm.NFC.String(name)), " ")
	if name == "" || utf8.RuneCountInString(name) > MaxNameLen {
		return "", invalid(field)
	}
	for _, r := range name {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return "", invalid(field)
		}
	}
	return name, nil
}

func cleanLang(lang string) (string, error) {
	switch lang {
	case "":
		return LangHU, nil
	case LangHU, LangEN:
		return lang, nil
	}
	return "", invalid("lang")
}

func cleanTextSize(size string) (string, error) {
	switch size {
	case "":
		return TextNormal, nil
	case TextNormal, TextLarge:
		return size, nil
	}
	return "", invalid("textSize")
}

// cleanUID accepts an empty value (no link) or a _UID as a tree can hold
// it: up to 128 bytes of printable characters without blanks.
func cleanUID(uid string) (string, error) {
	if uid == "" {
		return "", nil
	}
	if len(uid) > 128 || !utf8.ValidString(uid) {
		return "", invalid("personUid")
	}
	for _, r := range uid {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return "", invalid("personUid")
		}
	}
	return uid, nil
}

func (in NewAccount) clean() (NewAccount, error) {
	var err error
	if in.Name, err = cleanName(in.Name, "name"); err != nil {
		return in, err
	}
	if in.Role == "" {
		in.Role = RoleEditor
	}
	if !in.Role.Valid() {
		return in, invalid("role")
	}
	if in.Lang, err = cleanLang(in.Lang); err != nil {
		return in, err
	}
	if in.TextSize, err = cleanTextSize(in.TextSize); err != nil {
		return in, err
	}
	if in.PersonUID, err = cleanUID(in.PersonUID); err != nil {
		return in, err
	}
	return in, nil
}

// --- who may ------------------------------------------------------------------------

// actorSession returns the live session and account an actor stands for.
func (tx *tx) actorSession(by Actor) (*sessionRec, *accountRec, error) {
	st := tx.r()
	r := st.session(by.session)
	if by.session == "" || r == nil || r.Account != by.account || !st.live(r, tx.now) {
		return nil, nil, ErrNoSession
	}
	return r, st.account(r.Account), nil
}

// requireAdmin lets the command line through, and a device only when, at
// this moment, it is signed in to an enabled administrator's account with
// the admin window open. The handlers check the same on the way in; this is
// the second lock, and the one that cannot be raced. A refusal is recorded
// under the name of the event that was attempted.
func (tx *tx) requireAdmin(by Actor, event, target string) error {
	if by.system != "" {
		return nil
	}
	r, acc, err := tx.actorSession(by)
	switch {
	case err != nil:
		return err
	case acc.Role != RoleAdmin:
		tx.audit(by, event, OutcomeRefused, target, "reason", "not-admin")
		return ErrForbidden
	case !tx.now.Before(r.StepUpUntil):
		tx.audit(by, event, OutcomeRefused, target, "reason", "step-up-required")
		return ErrStepUpRequired
	}
	return nil
}

// requireSelfOrAdmin lets a signed-in device act on its own account, and
// otherwise asks for requireAdmin.
func (tx *tx) requireSelfOrAdmin(by Actor, event, account string) error {
	if by.system == "" && by.account == account {
		_, _, err := tx.actorSession(by)
		return err
	}
	return tx.requireAdmin(by, event, account)
}

// --- creating -----------------------------------------------------------------------

// addAccount appends a new account to the state being written.
func (tx *tx) addAccount(by Actor, in NewAccount) (*accountRec, error) {
	st := tx.w()
	if len(st.accounts) >= MaxAccounts {
		return nil, ErrTooMany
	}
	id, err := tx.s.freshID("a", 5, func(id string) bool { return st.account(id) != nil })
	if err != nil {
		return nil, err
	}
	acc := &accountRec{Account: Account{
		ID: id, Name: in.Name, Role: in.Role, Lang: in.Lang, TextSize: in.TextSize,
		PersonUID: in.PersonUID, Created: tx.now, CreatedBy: by.who(),
	}}
	st.accounts = append(st.accounts, acc)
	return acc, nil
}

// Bootstrap creates the first account, an administrator, together with its
// invite. It is refused with ErrInitialised once any account exists. It is
// what "familytree admin invite" does on a new site; the role in the input
// is ignored.
func (s *Service) Bootstrap(in NewAccount) (Account, Invite, error) {
	in.Role = RoleAdmin
	in, err := in.clean()
	if err != nil {
		return Account{}, Invite{}, err
	}
	var acc Account
	var inv Invite
	err = s.run(hard, func(tx *tx) error {
		if len(tx.r().accounts) > 0 {
			return ErrInitialised
		}
		rec, err := tx.addAccount(CLI(), in)
		if err != nil {
			return err
		}
		if inv, err = tx.addInvite(CLI(), rec.ID); err != nil {
			return err
		}
		acc = rec.Account
		tx.audit(CLI(), EventBootstrap, OutcomeOK, rec.ID, "invite", inv.ID)
		return nil
	})
	if err != nil {
		return Account{}, Invite{}, err
	}
	return acc, inv, nil
}

// RecoveryInvite issues a fresh invite for an existing administrator: the
// way back in for an administrator who has no signed-in device left. It is
// for the command line only and asks for no session. Earlier invites of the
// account stop working, and the wait after wrong passwords is cleared.
//
// With resetPassword the account's admin password is removed as well (for a
// forgotten password). The account is then signed out on all its devices in
// the same change, exactly as by ResetPassword: the invite returned is the
// only way back in, and whoever opens it sets the new password.
func (s *Service) RecoveryInvite(accountID string, resetPassword bool) (Account, Invite, error) {
	var acc Account
	var inv Invite
	err := s.run(hard, func(tx *tx) error {
		rec := tx.w().account(accountID)
		switch {
		case rec == nil:
			return ErrNotFound
		case rec.Role != RoleAdmin:
			return ErrNotAdmin
		case rec.Disabled:
			return ErrAccountDisabled
		}
		tx.clearFailures(rec)
		var detail []string
		var err error
		if resetPassword && rec.Password != "" {
			tx.clearPassword(rec)
			var gone int
			if inv, gone, err = tx.startAfresh(CLI(), rec); err != nil {
				return err
			}
			detail = []string{"invite", inv.ID, "password", "cleared", "devices", itoa(gone)}
		} else {
			if inv, err = tx.addInvite(CLI(), rec.ID); err != nil {
				return err
			}
			detail = []string{"invite", inv.ID}
		}
		acc = rec.Account
		tx.audit(CLI(), EventRecovery, OutcomeOK, rec.ID, detail...)
		return nil
	})
	if err != nil {
		return Account{}, Invite{}, err
	}
	return acc, inv, nil
}

// CreateAccount adds a member and issues their invite. The actor must be an
// administrator with the admin window open, or the command line.
func (s *Service) CreateAccount(by Actor, in NewAccount) (Account, Invite, error) {
	in, err := in.clean()
	if err != nil {
		return Account{}, Invite{}, err
	}
	var acc Account
	var inv Invite
	err = s.run(hard, func(tx *tx) error {
		if err := tx.requireAdmin(by, EventAccountCreate, ""); err != nil {
			return err
		}
		rec, err := tx.addAccount(by, in)
		if err != nil {
			return err
		}
		if inv, err = tx.addInvite(by, rec.ID); err != nil {
			return err
		}
		acc = rec.Account
		tx.audit(by, EventAccountCreate, OutcomeOK, rec.ID, "role", string(rec.Role))
		tx.audit(by, EventInviteCreate, OutcomeOK, rec.ID, "invite", inv.ID)
		return nil
	})
	if err != nil {
		return Account{}, Invite{}, err
	}
	return acc, inv, nil
}

// --- changing -----------------------------------------------------------------------

// UpdateAccount changes an account's name, language, text size or link to a
// person. Administrator with the admin window open, or the command line.
func (s *Service) UpdateAccount(by Actor, id string, p AccountPatch) (Account, error) {
	var out Account
	err := s.run(hard, func(tx *tx) error {
		if err := tx.requireAdmin(by, EventAccountUpdate, id); err != nil {
			return err
		}
		if tx.r().account(id) == nil {
			return ErrNotFound
		}
		rec := tx.w().account(id)
		var changed []string
		if p.Name != nil {
			name, err := cleanName(*p.Name, "name")
			if err != nil {
				return err
			}
			if name != rec.Name {
				rec.Name, changed = name, append(changed, "name")
			}
		}
		if p.Lang != nil {
			lang, err := cleanLang(*p.Lang)
			if err != nil {
				return err
			}
			if lang != rec.Lang {
				rec.Lang, changed = lang, append(changed, "lang")
			}
		}
		if p.TextSize != nil {
			size, err := cleanTextSize(*p.TextSize)
			if err != nil {
				return err
			}
			if size != rec.TextSize {
				rec.TextSize, changed = size, append(changed, "textSize")
			}
		}
		if p.PersonUID != nil {
			uid, err := cleanUID(*p.PersonUID)
			if err != nil {
				return err
			}
			if uid != rec.PersonUID {
				rec.PersonUID, changed = uid, append(changed, "personUid")
			}
		}
		out = rec.Account
		if len(changed) == 0 {
			tx.next = nil // nothing to save
			return nil
		}
		// Which fields, never their values: a name is not for the log.
		tx.audit(by, EventAccountUpdate, OutcomeOK, id, "fields", strings.Join(changed, ","))
		return nil
	})
	return out, err
}

// SetPreferences changes the language and text size of the actor's own
// account. Any signed-in device may.
func (s *Service) SetPreferences(by Actor, p Preferences) (Account, error) {
	var out Account
	err := s.run(hard, func(tx *tx) error {
		if _, _, err := tx.actorSession(by); err != nil {
			return err
		}
		rec := tx.w().account(by.account)
		if p.Lang != nil {
			lang, err := cleanLang(*p.Lang)
			if err != nil {
				return err
			}
			rec.Lang = lang
		}
		if p.TextSize != nil {
			size, err := cleanTextSize(*p.TextSize)
			if err != nil {
				return err
			}
			rec.TextSize = size
		}
		out = rec.Account
		if *rec == *tx.cur.account(by.account) {
			tx.next = nil
		}
		return nil
	})
	return out, err
}

// RoleChange is what SetRole did.
type RoleChange struct {
	Account
	// Invite is set when the account was made an administrator: the fresh
	// invite its owner signs in with again. Nil for every other change,
	// and for a disabled account (which gets its invite when it is
	// enabled).
	Invite *Invite
	// SignedOut is the number of devices that were signed out because the
	// account was made an administrator.
	SignedOut int
}

// SetRole changes an account's role. It takes effect at once on all the
// account's devices.
//
// Between viewer and editor, and when an administrator is demoted, the
// devices stay signed in: the role is read from the account at every
// request, every open admin window of the account is closed, and each of
// its sessions gets a new id the next time its device shows up (see
// Authenticate). A demoted administrator's invites end (the holder of the
// old link is greeted by name, as for a replaced one): a link issued under
// the administrator's rule does not turn into a family link
// (FamilyInviteTTL); if the person needs a link, a new invite is made.
//
// Making an account an administrator is more than a role: the account is
// signed out on all its devices, its invites end, and a fresh invite is
// returned for its owner (RoleChange.Invite). Whoever was signed in to the
// account as an editor, on a device its owner may have forgotten or with a
// link that was passed on, does not become an administrator along with it;
// the new administrator signs in again and, if the account has no admin
// password, sets one from that sign-in (see SetPassword).
//
// The last administrator who can get in cannot be demoted (ErrLastAdmin):
// there must be another enabled administrator with a signed-in device or a
// working invite. Administrator with the admin window open, or the command
// line.
func (s *Service) SetRole(by Actor, id string, role Role) (RoleChange, error) {
	var out RoleChange
	err := s.run(hard, func(tx *tx) error {
		if err := tx.requireAdmin(by, EventRoleChange, id); err != nil {
			return err
		}
		if !role.Valid() {
			return invalid("role")
		}
		cur := tx.r().account(id)
		if cur == nil {
			return ErrNotFound
		}
		out.Account = cur.Account
		if cur.Role == role {
			return nil
		}
		if cur.Role == RoleAdmin && !cur.Disabled && !tx.r().adminBeside(id, tx.now) {
			tx.audit(by, EventRoleChange, OutcomeRefused, id, "reason", "last-admin")
			return ErrLastAdmin
		}
		st := tx.w()
		rec := st.account(id)
		from := rec.Role
		rec.Role = role
		detail := []string{"from", string(from), "to", string(role)}
		// An administrator's invite and a family link follow different rules
		// (inviteState), and the rule goes by the role: across that line
		// every invite of the account ends, so that no administrator ever
		// holds a link under the family rule, and a link an administrator's
		// rule had let run out does not come back as a family link.
		if (from == RoleAdmin) != (role == RoleAdmin) {
			if n := tx.endEveryInvite(id, endRole); n > 0 && role != RoleAdmin {
				detail = append(detail, "invites", itoa(n))
			}
		}
		if role == RoleAdmin {
			if rec.Disabled {
				// No devices and no working invite to begin with.
				rec.SetupInvite = ""
			} else {
				inv, gone, err := tx.startAfresh(by, rec)
				if err != nil {
					return err
				}
				out.Invite, out.SignedOut = &inv, gone
				detail = append(detail, "devices", itoa(gone), "invite", inv.ID)
			}
		} else {
			rec.SetupInvite = ""
			for _, r := range st.sessions {
				if r.Account == id {
					r.StepUpUntil = time.Time{}
					r.Rotate = true
				}
			}
		}
		out.Account = rec.Account
		tx.audit(by, EventRoleChange, OutcomeOK, id, detail...)
		return nil
	})
	if err != nil {
		return RoleChange{Account: out.Account}, err
	}
	return out, nil
}

// SetDisabled disables an account everywhere, or enables it again.
//
// Disabling signs out all the account's devices at once and ends its
// invites; it is in effect even when it cannot be written to disk (the
// error is then an *UnsavedError). The last administrator who can get in
// cannot be disabled (ErrLastAdmin; see SetRole). Enabling brings nothing
// back: the account needs a new invite. Administrator with the admin window
// open, or the command line.
func (s *Service) SetDisabled(by Actor, id string, disabled bool) (Account, error) {
	var out Account
	event, m := EventAccountEnable, hard
	if disabled {
		event, m = EventAccountDisable, revoke
	}
	err := s.run(m, func(tx *tx) error {
		if err := tx.requireAdmin(by, event, id); err != nil {
			return err
		}
		cur := tx.r().account(id)
		if cur == nil {
			return ErrNotFound
		}
		out = cur.Account
		if cur.Disabled == disabled {
			return nil
		}
		if disabled && cur.Role == RoleAdmin && !tx.r().adminBeside(id, tx.now) {
			tx.audit(by, event, OutcomeRefused, id, "reason", "last-admin")
			return ErrLastAdmin
		}
		st := tx.w()
		rec := st.account(id)
		rec.Disabled = disabled
		out = rec.Account
		if !disabled {
			tx.audit(by, event, OutcomeOK, id)
			return nil
		}
		gone := st.dropSessions(func(r *sessionRec) bool { return r.Account == id })
		ended := tx.endInvites(id, endDisabled)
		tx.audit(by, event, OutcomeOK, id, "devices", itoa(len(gone)), "invites", itoa(ended))
		return nil
	})
	return out, err
}

// --- reading ------------------------------------------------------------------------

// Account returns one account.
func (s *Service) Account(id string) (Account, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec := s.st.account(id); rec != nil {
		return rec.Account, true
	}
	return Account{}, false
}

func (st *state) status(rec *accountRec, now time.Time) AccountStatus {
	out := AccountStatus{
		Account:     rec.Account,
		State:       StateNeverOpened,
		FirstSignIn: rec.FirstSignIn,
		LastSeen:    rec.LastSeen,
		HasPassword: rec.Role == RoleAdmin && rec.Password != "",
	}
	if !rec.Disabled {
		for _, r := range st.liveSessions(rec.ID, now) {
			out.Devices++
			if r.LastSeen.After(out.LastSeen) {
				out.LastSeen = r.LastSeen
			}
		}
	}
	switch {
	case out.Devices > 0:
		out.State = StateSignedIn
	case !rec.FirstSignIn.IsZero():
		out.State = StateSignedOut
	}
	if inv := st.newestInvite(rec.ID); inv != nil {
		info := st.inviteInfo(inv, now)
		out.Invite = &info
	}
	return out
}

// Accounts lists all accounts for the administrator, oldest first, each
// with its sign-in state (never opened, signed in, last seen) and newest
// invite.
func (s *Service) Accounts() []AccountStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	out := make([]AccountStatus, 0, len(s.st.accounts))
	for _, rec := range s.st.accounts {
		out = append(out, s.st.status(rec, now))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// AccountStatus returns one account as Accounts lists it.
func (s *Service) AccountStatus(id string) (AccountStatus, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.st.account(id)
	if rec == nil {
		return AccountStatus{}, false
	}
	return s.st.status(rec, s.clock()), true
}
