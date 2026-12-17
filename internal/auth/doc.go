// Package auth is who may come in and what they may do: accounts, invite
// links, signed-in devices, the admin password, roles, the administrators'
// notices, the audit log and the rate limiters. It holds the rules and the
// state; internal/httpd turns them into cookies, routes and status codes.
//
// # How people get in
//
// Nobody has a password for signing in. An administrator creates an
// account (CreateAccount) and sends its invite link (JoinLink); the join
// page hands the token from the link's fragment to Redeem, which signs the
// device in and returns the value for the session cookie. Every later
// request shows the cookie to Authenticate and gets an Identity.
//
//	acc, inv, _ := svc.CreateAccount(admin.Actor(), auth.NewAccount{Name: "Kovács Mária"})
//	link := auth.JoinLink(cfg.PublicURL, inv.Token)          // shown once
//
//	if ok, wait := svc.AllowJoin(clientIP); !ok { ... 429, Retry-After: wait }
//	res, _ := svc.Redeem(auth.RedeemInput{Token: t, UserAgent: ua, Current: cookie})
//	switch res.Outcome { case auth.RedeemOK: setCookie(res.Token, res.Identity.Expires) ... }
//
//	id, err := svc.Authenticate(cookie)                      // ErrNoSession → 401
//	if id.Refresh { setCookie(orElse(id.Token, cookie), id.Expires) }
//
// The numbers are fixed by design and are constants here. How long an invite
// works goes by the role of its account at the moment it is used
// (inviteState): an administrator's invite waits 30 days for its first use
// and then signs in up to 3 devices within 24 hours; the invite of an editor
// or a viewer (a "family link") works for 180 days from the moment it is
// made, however often it is opened and on how many devices. Either ends
// when a new invite is made for the account, an administrator ends it, the
// account is disabled, a device that came in with it is signed out from
// elsewhere, or the account becomes an administrator or stops being one.
// An account has at most 5 devices; a session lasts 180 days from its last
// use and 400 days in all. Redeem documents what happens at the edges, in
// particular at the device cap.
//
// Tokens and cookie values are 256 random bits. The state holds only their
// SHA-256, so neither a backup nor somebody who can read the data folder
// can sign in with what is there. Invite hashes are compared in constant
// time.
//
// # Administrators
//
// Administrators sign in by invite like everybody else. Their password is
// a second step (StepUp) that only a signed-in administrator's session can
// take; it opens the "admin window" of that one session for 30 minutes.
// Nothing anonymous, and nobody without the admin role, ever reaches a
// password hash. The hash is argon2id; wrong passwords delay the device
// they were entered on with doubling waits that survive a restart and never
// exceed 15 minutes, so that one device of an account cannot keep the
// others out by guessing (StepUp).
//
// An administrator's account without a password (a new one, one that was
// just made an administrator, one whose password was removed) is not open
// to whichever of its devices asks first: only a device that signed in
// with the invite issued for the purpose, within 24 hours of that invite's
// first use, may set the first password (SetPassword). To that end an
// account that is made an administrator, or loses its password, is signed
// out everywhere and gets a fresh invite in the same change (SetRole,
// ResetPassword).
//
// An administrator without the window open has the rights of an editor.
// Everything in this package that changes somebody else's account
// (CreateAccount, UpdateAccount, SetRole, SetDisabled, NewInvite,
// EndInvite, ResetPassword, SetContact, MarkNoticesRead, and SignOutDevice
// or EndAllSessions for another account) checks, inside the change itself,
// that the Actor is a session of an enabled administrator whose window is
// open at that moment, and refuses with ErrForbidden or ErrStepUpRequired
// otherwise. The command line (CLI) is let through: whoever can run it in
// the container owns the data anyway. Reading (Accounts, Devices, Notices,
// AuditLog) is not checked here; the handlers decide with Identity.Require
// and Identity.RequireStepUp.
//
// The first administrator comes from the command line (Bootstrap), and so
// does the way back in for an administrator without a device
// (RecoveryInvite). The last administrator who can do admin work can be
// neither demoted nor disabled: there must be another enabled
// administrator somebody can open the admin window of (canDoAdminWork).
//
// # Rules that need the tree
//
// "An editor may delete only people they added in the last 24 hours" and
// "everybody undoes only their own latest change" are decided by
// MayDeletePerson and MayUndo, which ask the tree's journal through two
// one-method interfaces (Creators, Changes) so that this package does not
// import the tree. The journal knows people by account id: handlers pass
// Identity.Account.ID to the tree as the actor of every change.
//
// # State, and what happens when it cannot be written
//
//	state/auth.json      accounts, invites and sessions (one file, because
//	                     they change together and must agree)
//	state/notices.json   notices for the administrators
//	state/settings.json  the contact on the expired-invite page
//	logs/audit.jsonl     the audit log: what accounts and the command
//	                     line did (rotated; nine files of 1 MiB)
//	logs/refused.jsonl   audit entries without an actor: refusals that
//	                     somebody who is not signed in caused (rotated; two
//	                     files of 256 KiB). The two share one run of
//	                     numbers and AuditLog reads them as one list.
//
// Every change is made on a copy of the state under one lock and replaces
// the file atomically; readers never see half a change, and two devices
// redeeming one invite at the same moment get exactly the slots there are.
//
// The store refuses writes when the disk is nearly full. What then happens
// depends on the kind of change:
//
//   - Whatever grants something (an account, an invite, a sign-in, a role,
//     a password) fails with the store's error and changes nothing. 507.
//   - Whatever must keep working (Authenticate and its last-seen time, the
//     admin window, the count of wrong passwords, signing out one's own
//     device) takes effect in memory and is written with the next change
//     that can be. People who are signed in stay signed in on a full disk.
//   - An administrator taking access away (SetDisabled, SignOutDevice,
//     EndAllSessions, EndInvite) takes effect at once as well and returns
//     an *UnsavedError, so that the page can say it is not on disk yet.
//     Flush, which the server calls every few seconds, writes it as soon
//     as the disk allows; Status shows Unsaved and Health fails until then.
//
// An audit entry or a notice that cannot be written never fails the action
// it describes. It is kept in memory and written by the next Flush that
// can; Status counts what is waiting and Health fails meanwhile. Should the
// server stop with a change on disk and its audit entry not, the next start
// finds the account data ahead of the log, writes an "audit-gap" entry and
// raises a notice (reportAuditGap).
//
// A state file that is missing is a new site. One that is not valid JSON
// is moved aside (state/damaged-<time>-<name>) and the service starts
// without it; for auth.json that means no accounts, and the command line's
// Bootstrap gets the administrator back in (account ids are random, so a
// new account can never be taken for the author of an old change in the
// tree's journal). Entries that make no sense are dropped, towards the
// closed side. A file that cannot be read at all, or was written by a newer
// version, is left alone and the service reports ErrUnavailable. Nothing of
// this stops the server from starting; Status says what happened.
//
// # What is never written down
//
// Tokens, cookie values and passwords are in no file and no log. The audit
// log and the notices hold account ids and device labels, never a display
// name and never the name of a person in the tree; a device label is made
// of a fixed list of words (DeviceLabel), not of text the browser sent.
//
// # Errors and the API
//
// The handlers map errors to answers; the comments on the Err variables
// give the intended status. In short: ErrNoSession 401; ErrForbidden,
// ErrNotYours and ErrWrongPassword 403; ErrStepUpRequired 403 with code
// step-up-required; ErrNotFound 404; ErrInvalid and the password rules
// 400; ErrLastAdmin, ErrNoPassword, ErrTooMany 409; ErrTooSoon 429 with
// Retry-After from RetryError.After; ErrUnavailable 503; ErrUnsaved and
// the store's disk-floor and quota errors 507.
//
// Time comes from Options.Now and randomness from Options.Rand, so tests
// can set the clock and need no sleep. All stored times are UTC.
package auth
