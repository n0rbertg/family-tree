package auth

import (
	"errors"
	"fmt"
	"time"
)

// The fixed numbers of sign-in: how long links and sessions last, how many
// devices an account may have.
const (
	// InviteTTL is how long an administrator's invite waits for its first
	// use.
	InviteTTL = 30 * 24 * time.Hour
	// InviteWindow is how long after its first use an administrator's
	// invite still signs in further devices, and InviteDevices how many
	// devices in all.
	InviteWindow  = 24 * time.Hour
	InviteDevices = 3
	// FamilyInviteTTL is how long the invite of an account that is not an
	// administrator (an editor or a viewer: a family link) works, counted
	// from the moment it was made, however often it is opened and on how
	// many devices. See familyRule; the role decides, not the invite.
	FamilyInviteTTL = 180 * 24 * time.Hour
	// MaxDevices is the number of signed-in devices one account may have.
	MaxDevices = 5
	// DeviceIdle is how long a device must have been unused before a new
	// sign-in at the device cap may take its place. See Redeem.
	DeviceIdle = 24 * time.Hour
	// FamilyDeviceIdle is the shorter idle time after which, at the device
	// cap of a family account, a device that came in with the same link as
	// the new one gives way to it. See Redeem. LastSeen lags real use by up
	// to Options.TouchEvery, which is therefore added to it (givesWay).
	FamilyDeviceIdle = 10 * time.Minute
	// SessionIdle is the sliding lifetime of a session (it ends after this
	// long without a request), SessionMax the absolute one.
	SessionIdle = 180 * 24 * time.Hour
	SessionMax  = 400 * 24 * time.Hour
	// StepUpWindow is how long a correct admin password unlocks admin
	// actions for the session it was entered in.
	StepUpWindow = 30 * time.Minute
	// StepUpMaxDelay is the longest wait after a wrong admin password,
	// StepUpForget the quiet time after which earlier failures no longer
	// count.
	StepUpMaxDelay = 15 * time.Minute
	StepUpForget   = 24 * time.Hour
	// StepUpAccountCap is the number of wrong admin passwords in a row, on
	// all devices of an account together, from which a device that has
	// itself failed waits the longest delay whatever its own count. It is
	// five times what it takes one device to reach that delay.
	StepUpAccountCap = 50
	// StepUpNoticeAt is the number of wrong admin passwords in a row on
	// one device at which the administrators get a notice.
	StepUpNoticeAt = 3
	// DeleteWindow is how long an editor may delete a person they added.
	DeleteWindow = 24 * time.Hour
	// MaxAccounts bounds the number of accounts (and with it the size of
	// the state file).
	MaxAccounts = 500

	// MinPasswordLen and MaxPasswordLen bound the admin password, in
	// characters.
	MinPasswordLen = 15
	MaxPasswordLen = 256

	// MaxNameLen bounds an account's display name and the contact name,
	// in characters.
	MaxNameLen = 60
)

// Role is what an account may do. The zero value is not a role.
type Role string

// The roles, from least to most.
const (
	RoleViewer Role = "viewer"
	RoleEditor Role = "editor"
	RoleAdmin  Role = "admin"
)

func (r Role) rank() int {
	switch r {
	case RoleViewer:
		return 1
	case RoleEditor:
		return 2
	case RoleAdmin:
		return 3
	}
	return 0
}

// Valid reports whether r is one of the three roles.
func (r Role) Valid() bool { return r.rank() > 0 }

// AtLeast reports whether r includes everything need allows. An invalid
// role includes nothing and is included in nothing.
func (r Role) AtLeast(need Role) bool {
	return r.rank() > 0 && need.rank() > 0 && r.rank() >= need.rank()
}

// Languages and text sizes an account can have.
const (
	LangHU = "hu"
	LangEN = "en"

	TextNormal = "normal"
	TextLarge  = "large"
)

// Account is a member of the family who can sign in. The ID is random and
// never reused; it is also the "actor" of the tree's journal.
type Account struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Role     Role   `json:"role"`
	Lang     string `json:"lang"`
	TextSize string `json:"textSize"`
	// PersonUID is the _UID of the person in the tree this account is,
	// if the administrator said so.
	PersonUID string    `json:"personUid,omitempty"`
	Disabled  bool      `json:"disabled,omitempty"`
	Created   time.Time `json:"created"`
	// CreatedBy is the id of the account that created this one, or "cli".
	CreatedBy string `json:"createdBy"`
}

// Device is one signed-in browser of an account. The ID addresses it in the
// device list ("sign out this device"); it is not the session cookie and
// gives no access.
type Device struct {
	ID string `json:"id"`
	// Label is a short description from the browser's User-Agent, made
	// only of fixed words ("Chrome · Windows"); empty when unknown.
	Label    string    `json:"label"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"lastSeen"`
}

// Identity is who a request comes from: the result of Authenticate.
type Identity struct {
	Account Account
	Device  Device
	// Expires is when the session ends if it is not used again: the
	// expiry to give the cookie.
	Expires time.Time
	// StepUpUntil is the end of the open admin window; zero when the
	// account is not an administrator or has not entered the password
	// (recently enough) on this device.
	StepUpUntil time.Time
	// HasPassword says whether an admin password is set for the account.
	HasPassword bool
	// CanSetPassword: the account is an administrator without a password
	// and this device may set the first one (see SetPassword). False on a
	// device that has to ask for a fresh invite to do so.
	CanSetPassword bool
	// Token, when not empty, is a new value for the session cookie: the
	// session id is being replaced (after a role change). The old value
	// keeps working until the browser has used the new one.
	Token string
	// Refresh asks for the cookie to be sent again (with Token if set,
	// else with the value the browser sent) so that its lifetime in the
	// browser slides along with the session's.
	Refresh bool
}

// StepUp reports whether admin actions are unlocked.
func (id *Identity) StepUp() bool { return id != nil && !id.StepUpUntil.IsZero() }

// Actor returns the identity as the "who" of a change.
func (id *Identity) Actor() Actor {
	if id == nil {
		return Actor{}
	}
	return Actor{account: id.Account.ID, session: id.Device.ID, device: id.Device.Label}
}

// Actor is who makes a change: a signed-in device (from Identity.Actor) or
// the command line (CLI). The zero value is nobody and is refused.
type Actor struct {
	account string
	session string
	device  string
	system  string
}

// CLI is the actor of the command-line tool, which runs with the rights of
// whoever can start it inside the container.
func CLI() Actor { return Actor{system: "cli"} }

// Account returns the actor's account id; empty for the command line.
func (a Actor) Account() string { return a.account }

// who is the name written to the audit log and into "created by".
func (a Actor) who() string {
	if a.system != "" {
		return a.system
	}
	return a.account
}

// Errors. Test with errors.Is. The comments give the API answer the
// handlers are expected to map them to.
var (
	// ErrNoSession: no session, or one that has ended (signed out,
	// expired, account disabled). 401.
	ErrNoSession = errors.New("auth: not signed in")
	// ErrForbidden: the account's role does not allow it. 403.
	ErrForbidden = errors.New("auth: not allowed")
	// ErrNotYours: an editor tried to delete a person, or to undo a
	// change, that the rules reserve for its author. It is ErrForbidden.
	ErrNotYours = fmt.Errorf("%w: only its author or an administrator may do this", ErrForbidden)
	// ErrStepUpRequired: an administrator who has to enter the admin
	// password first. 403 with code step-up-required.
	ErrStepUpRequired = errors.New("auth: the admin password is needed")
	// ErrNotFound: no such account, device or notice. 404.
	ErrNotFound = errors.New("auth: not found")
	// ErrInvalid: input that is not acceptable; the error is an
	// *InvalidError naming the field. 400.
	ErrInvalid = errors.New("auth: invalid input")
	// ErrLastAdmin: the change would leave no enabled administrator. 409.
	ErrLastAdmin = errors.New("auth: the last administrator cannot be disabled or demoted")
	// ErrAccountDisabled: the account is disabled. 409 for admin actions.
	ErrAccountDisabled = errors.New("auth: the account is disabled")
	// ErrNotAdmin: a recovery invite was asked for an account that is not
	// an administrator.
	ErrNotAdmin = errors.New("auth: the account is not an administrator")
	// ErrIsAdmin: a family link (FamilyLink) was asked for an
	// administrator. An administrator's way in is RecoveryInvite.
	ErrIsAdmin = errors.New("auth: the account is an administrator")
	// ErrInitialised: Bootstrap on a site that already has accounts.
	ErrInitialised = errors.New("auth: there are accounts already")
	// ErrTooMany: MaxAccounts reached. 409.
	ErrTooMany = errors.New("auth: too many accounts")

	// ErrNoPassword: step-up asked for, but the account has no admin
	// password yet; the page offers to set one. 409.
	ErrNoPassword = errors.New("auth: no admin password is set")
	// ErrWrongPassword: the error is a *RetryError that says when the next
	// attempt is accepted. 403.
	ErrWrongPassword = errors.New("auth: wrong password")
	// ErrTooSoon: an attempt during the delay after a wrong password (the
	// password was not looked at). The error is a *RetryError. 429.
	ErrTooSoon = errors.New("auth: too many attempts, try again later")
	// ErrFreshLinkRequired: the account has no admin password and this
	// device is not one that may set the first one: that takes a device
	// signed in with the invite issued for it, within 24 hours of the
	// invite's first use. Another administrator, or the command line,
	// issues a new invite. 403 with code fresh-link-required.
	ErrFreshLinkRequired = errors.New("auth: setting the first admin password takes a fresh invite")
	// ErrPasswordTooShort, ErrPasswordTooLong, ErrPasswordWeak: the new
	// admin password is refused. 400.
	ErrPasswordTooShort = errors.New("auth: the password is too short")
	ErrPasswordTooLong  = errors.New("auth: the password is too long")
	ErrPasswordWeak     = errors.New("auth: the password is too easy to guess")

	// ErrUnavailable: the account data could not be read at start, so
	// nobody can sign in and nothing can be changed until an operator has
	// looked at it (Status says why). 503.
	ErrUnavailable = errors.New("auth: account data unavailable")
	// ErrUnsaved: the change is in effect but could not be written to
	// disk (full disk); it is written with the next change that can be.
	// Only revocations (sign out, disable, end an invite) behave like
	// this. The error is an *UnsavedError. 507.
	ErrUnsaved = errors.New("auth: in effect, but not saved yet")
)

// InvalidError names the input field that was refused.
type InvalidError struct {
	Field string // "name", "role", "lang", "textSize", "personUid", "phone", "password", "event"
}

func (e *InvalidError) Error() string        { return "auth: invalid " + e.Field }
func (e *InvalidError) Is(target error) bool { return target == ErrInvalid }

func invalid(field string) error { return &InvalidError{Field: field} }

// RetryError is ErrWrongPassword or ErrTooSoon together with the time to
// wait before the next attempt is looked at.
type RetryError struct {
	Err   error
	After time.Duration
}

func (e *RetryError) Error() string {
	return fmt.Sprintf("%v (next attempt in %s)", e.Err, e.After.Round(time.Second))
}
func (e *RetryError) Unwrap() error { return e.Err }

// UnsavedError wraps the store's error for a revocation that is in effect
// in memory only. errors.Is(err, ErrUnsaved) and errors.Is(err, the store's
// error) both hold.
type UnsavedError struct{ Err error }

func (e *UnsavedError) Error() string        { return ErrUnsaved.Error() + ": " + e.Err.Error() }
func (e *UnsavedError) Unwrap() error        { return e.Err }
func (e *UnsavedError) Is(target error) bool { return target == ErrUnsaved }
