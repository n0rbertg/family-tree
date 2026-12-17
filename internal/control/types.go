package control

import (
	"time"
)

// DefaultAdminName is the display name of the first administrator when the
// command line gives none. The administrator changes it in the admin area.
const DefaultAdminName = "Adminisztrátor"

// Account is an account as the command line shows it.
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Role is "admin", "editor" or "viewer".
	Role     string `json:"role"`
	Disabled bool   `json:"disabled,omitempty"`
	// HasPassword: an admin password is set (administrators only).
	HasPassword bool `json:"hasPassword,omitempty"`
	// Devices is the number of signed-in devices, LastSeen the last time
	// one of them was used (zero: never signed in).
	Devices  int       `json:"devices"`
	LastSeen time.Time `json:"lastSeen,omitzero"`
}

// Admin reports whether the account is an administrator that can sign in.
func (a Account) Admin() bool { return a.Role == "admin" && !a.Disabled }

// Listing answers GET /v1/accounts: every account, oldest first.
type Listing struct {
	Accounts []Account `json:"accounts"`
}

// InviteRequest asks for an admin link.
type InviteRequest struct {
	// Account is the administrator the link is for. Empty: the first
	// administrator of a new site, or the only administrator there is.
	Account string `json:"account,omitempty"`
	// Name and Lang ("hu" or "en") are used only when the first
	// administrator is created.
	Name string `json:"name,omitempty"`
	Lang string `json:"lang,omitempty"`
}

// InviteResult is a fresh admin link.
type InviteResult struct {
	// Link is the complete invite link, built from the public URL.
	Link    string  `json:"link"`
	Account Account `json:"account"`
	// Created: the account is the first one of a new site and was made by
	// this request.
	Created bool `json:"created,omitempty"`
	// Promoted: the site had accounts but no administrator who could sign
	// in, and this account was made one (enabled, role admin).
	Promoted bool `json:"promoted,omitempty"`
	// Expires is until when the link waits for its first use.
	Expires time.Time `json:"expires,omitzero"`
}

// FamilyLinkRequest asks for a sign-in link for a member of the family who
// is not an administrator ("familytree admin family-link").
type FamilyLinkRequest struct {
	Account string `json:"account"`
}

// FamilyLinkResult is a fresh family link: it works until Expires (180
// days), on several devices, until a new link is made for the account or an
// administrator ends it.
type FamilyLinkResult struct {
	Link    string    `json:"link"`
	Account Account   `json:"account"`
	Expires time.Time `json:"expires,omitzero"`
}

// ResetRequest asks for an administrator's admin password to be removed.
type ResetRequest struct {
	Account string `json:"account"`
}

// ResetResult says what a password reset did. The account is signed out
// everywhere, so Link is the only way back in: whoever sets the new
// password has the link.
type ResetResult struct {
	Link    string  `json:"link"`
	Account Account `json:"account"`
	// HadPassword: there was a password to remove.
	HadPassword bool `json:"hadPassword,omitempty"`
	// SignedOut is the number of devices that were signed out.
	SignedOut int       `json:"signedOut"`
	Expires   time.Time `json:"expires,omitzero"`
}

// Error codes.
const (
	// CodeChooseAccount: there are several administrators; say which
	// (Accounts lists them).
	CodeChooseAccount = "choose-account"
	// CodeNoAdmin: there are accounts but no administrator who can sign
	// in; say which account is to become one (Accounts lists them all).
	CodeNoAdmin = "no-admin"
	// CodeNoAccounts: an account was named but the site has none yet.
	CodeNoAccounts = "no-accounts"
	// CodeNotFound: no account has that id.
	CodeNotFound = "not-found"
	// CodeNotAdmin: the account is not an administrator.
	CodeNotAdmin = "not-admin"
	// CodeIsAdmin: a family link was asked for an administrator, whose
	// link is "admin invite".
	CodeIsAdmin = "is-admin"
	// CodeDisabled: the account is disabled.
	CodeDisabled = "disabled"
	// CodeInvalidInput: Field names what was refused ("name", "lang",
	// "account").
	CodeInvalidInput = "invalid-input"
	// CodeInvalidJSON: the request was not what this protocol sends.
	CodeInvalidJSON = "invalid-json"
	// CodeUnavailable: the account data could not be read at start; the
	// server log says why.
	CodeUnavailable = "unavailable"
	// CodeStorageFull: the change could not be written (quota or disk
	// floor).
	CodeStorageFull = "storage-full"
	// CodeInternal: anything else; the server log has it.
	CodeInternal = "internal"
	// CodeBusy: a backup bundle is being written already.
	CodeBusy = "busy"
	// CodeNoBundle: "backup --record ok", but the server has written no
	// bundle in the last 48 hours (backup.ErrNoBundle); nothing recorded.
	CodeNoBundle = "no-bundle"
)

// RecordRequest tells the server how the host's backup run went
// ("familytree backup --record"); the answer is backup.Status.
type RecordRequest struct {
	// Outcome is "ok" or "failed", Offsite "ok", "failed" or "none" (""
	// means "none"). Detail is free text for the administrator.
	Outcome string `json:"outcome"`
	Offsite string `json:"offsite,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// Error is a refusal of the control channel.
type Error struct {
	Code  string `json:"code"`
	Field string `json:"field,omitempty"`
	// Accounts is set for CodeChooseAccount (the administrators),
	// CodeNoAdmin (all accounts), and for a family link refused with
	// CodeNotFound or CodeDisabled (the accounts that can have one: enabled
	// and not administrators).
	Accounts []Account `json:"accounts,omitempty"`
}

func (e *Error) Error() string {
	if e.Field != "" {
		return "control: " + e.Code + " (" + e.Field + ")"
	}
	return "control: " + e.Code
}

type errorBody struct {
	Error *Error `json:"error"`
}
