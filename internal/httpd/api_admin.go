package httpd

import (
	"net/http"
	"regexp"
	"strconv"
	"time"

	"familytree/internal/auth"
)

// --- the admin password (step-up) ------------------------------------------------

func (s *Server) apiStepUpState(c *call) (any, error) {
	return s.stepUpState(c.id), nil
}

type stepUpInput struct {
	Password string `json:"password"`
}

// apiStepUp checks the admin password and opens the admin window of this
// device for 30 minutes. Only a signed-in administrator gets here (the
// route's role), and the auth service checks that once more before it looks
// at a hash.
func (s *Server) apiStepUp(c *call, in *stepUpInput) (any, error) {
	id, err := s.auth.StepUp(c.r.Context(), c.token, in.Password)
	if err != nil {
		return nil, err
	}
	return s.stepUpState(id), nil
}

type setPasswordInput struct {
	// Current is the password so far; not needed (and ignored) while the
	// account has none.
	Current string `json:"current"`
	New     string `json:"new"`
}

// apiSetPassword sets the first admin password of the account, or changes
// it. Either way the admin window of this device is open afterwards.
func (s *Server) apiSetPassword(c *call, in *setPasswordInput) (any, error) {
	id, err := s.auth.SetPassword(c.r.Context(), c.token, in.Current, in.New)
	if err != nil {
		return nil, err
	}
	return s.stepUpState(id), nil
}

// apiEndStepUp closes the admin window of this device ("lock").
func (s *Server) apiEndStepUp(c *call, _ *noInput) (any, error) {
	if err := s.auth.EndStepUp(c.token); err != nil {
		return nil, err
	}
	return stepUpJSON{HasPassword: c.id.HasPassword}, nil
}

// --- accounts --------------------------------------------------------------------

// accountJSON is an account as the administrators' list shows it.
type accountJSON struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Role     auth.Role `json:"role"`
	Lang     string    `json:"lang"`
	TextSize string    `json:"textSize"`
	// Person is the id of the person in the tree this account is, null
	// for none. PersonMissing: the account is linked, but the person is
	// not in the tree any more (deleted, or another tree was imported).
	Person        *string `json:"person"`
	PersonMissing bool    `json:"personMissing,omitempty"`
	Disabled      bool    `json:"disabled"`
	// Created is when the account was made, CreatedBy the id of the
	// account that made it or "cli" for the command line.
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"createdBy"`
	// State: "never-opened", "signed-in" or "signed-out".
	State   string `json:"state"`
	Devices int    `json:"devices"`
	// FirstSignIn and LastSeen are absent for an account that was never
	// opened; LastSeen is accurate to about ten minutes.
	FirstSignIn time.Time `json:"firstSignIn,omitzero"`
	LastSeen    time.Time `json:"lastSeen,omitzero"`
	// Invite is the account's newest invite (without its secret), null
	// when it has none.
	Invite *auth.InviteInfo `json:"invite"`
	// HasPassword: an admin password is set (administrators only).
	HasPassword bool `json:"hasPassword"`
}

func (s *Server) accountJSON(st auth.AccountStatus) accountJSON {
	out := accountJSON{
		ID: st.ID, Name: st.Name, Role: st.Role, Lang: st.Lang, TextSize: st.TextSize,
		Disabled: st.Disabled, Created: st.Created, CreatedBy: st.CreatedBy,
		State: st.State, Devices: st.Devices, FirstSignIn: st.FirstSignIn, LastSeen: st.LastSeen,
		Invite: st.Invite, HasPassword: st.HasPassword,
	}
	out.Person = s.personOf(st.PersonUID)
	out.PersonMissing = st.PersonUID != "" && out.Person == nil
	return out
}

// account answers with one account as it is now.
func (s *Server) account(id string) (accountJSON, error) {
	st, ok := s.auth.AccountStatus(id)
	if !ok {
		return accountJSON{}, auth.ErrNotFound
	}
	return s.accountJSON(st), nil
}

type accountsJSON struct {
	Accounts []accountJSON `json:"accounts"`
}

func (s *Server) apiAccounts(c *call) (any, error) {
	out := accountsJSON{Accounts: []accountJSON{}}
	for _, st := range s.auth.Accounts() {
		out.Accounts = append(out.Accounts, s.accountJSON(st))
	}
	return out, nil
}

// accountDetailJSON is one account with its signed-in devices.
type accountDetailJSON struct {
	Account accountJSON  `json:"account"`
	Devices []deviceJSON `json:"devices"`
}

func (s *Server) apiAccount(c *call) (any, error) {
	id := c.r.PathValue("id")
	acc, err := s.account(id)
	if err != nil {
		return nil, err
	}
	out := accountDetailJSON{Account: acc, Devices: []deviceJSON{}}
	for _, d := range s.auth.Devices(id) {
		out.Devices = append(out.Devices, deviceJSON{
			ID: d.ID, Label: d.Label, Created: d.Created, LastSeen: d.LastSeen, Current: d.ID == c.id.Device.ID,
		})
	}
	return out, nil
}

// linkTarget turns the id of a person in the tree into the _UID an account
// is linked by. The person must exist and must not be another account's.
func (s *Server) linkTarget(person, account string) (string, error) {
	if person == "" {
		return "", nil
	}
	p, ok := s.tree.Person(person)
	if !ok || p.UID == "" {
		return "", invalidField("person")
	}
	for _, other := range s.auth.Accounts() {
		if other.PersonUID == p.UID && other.ID != account {
			return "", NewError(http.StatusConflict, CodePersonTaken, "account", other.ID)
		}
	}
	return p.UID, nil
}

// inviteJSON is a freshly issued invite: the one time its link exists
// outside the message it is sent in.
type inviteJSON struct {
	// Link is FT_PUBLIC_URL + "/join#" + the token.
	Link string `json:"link"`
	// Expires is when the invite stops waiting for its first use.
	Expires time.Time `json:"expires"`
}

type invitedJSON struct {
	Account accountJSON `json:"account"`
	Invite  inviteJSON  `json:"invite"`
}

func (s *Server) invited(accountID string, inv auth.Invite) (any, error) {
	acc, err := s.account(accountID)
	if err != nil {
		return nil, err
	}
	return invitedJSON{
		Account: acc,
		// The link is built from the configured origin, never from the
		// request's Host.
		Invite: inviteJSON{Link: auth.JoinLink(s.cfg.PublicURL, inv.Token), Expires: inv.Expires},
	}, nil
}

type createAccountInput struct {
	Name string `json:"name"`
	// Role: "editor" (also when absent), "viewer" or "admin".
	Role string `json:"role"`
	// Lang: "hu" (also when absent) or "en". TextSize: "normal" (also
	// when absent) or "large".
	Lang     string `json:"lang"`
	TextSize string `json:"textSize"`
	// Person: the id of the person in the tree this account is, optional.
	Person string `json:"person"`
}

func (s *Server) apiCreateAccount(c *call, in *createAccountInput) (any, error) {
	uid, err := s.linkTarget(in.Person, "")
	if err != nil {
		return nil, err
	}
	acc, inv, err := s.auth.CreateAccount(c.id.Actor(), auth.NewAccount{
		Name: in.Name, Role: auth.Role(in.Role), Lang: in.Lang, TextSize: in.TextSize, PersonUID: uid,
	})
	if err != nil {
		return nil, err
	}
	return s.invited(acc.ID, inv)
}

type accountOnlyJSON struct {
	Account accountJSON `json:"account"`
}

func (s *Server) accountOnly(id string) (any, error) {
	acc, err := s.account(id)
	if err != nil {
		return nil, err
	}
	return accountOnlyJSON{Account: acc}, nil
}

type updateAccountInput struct {
	// Absent or null fields stay as they are. Person "" removes the link.
	Name     *string `json:"name"`
	Lang     *string `json:"lang"`
	TextSize *string `json:"textSize"`
	Person   *string `json:"person"`
}

func (s *Server) apiUpdateAccount(c *call, in *updateAccountInput) (any, error) {
	id := c.r.PathValue("id")
	patch := auth.AccountPatch{Name: in.Name, Lang: in.Lang, TextSize: in.TextSize}
	if in.Person != nil {
		if _, ok := s.auth.Account(id); !ok {
			return nil, auth.ErrNotFound
		}
		uid, err := s.linkTarget(*in.Person, id)
		if err != nil {
			return nil, err
		}
		patch.PersonUID = &uid
	}
	if _, err := s.auth.UpdateAccount(c.id.Actor(), id, patch); err != nil {
		return nil, err
	}
	return s.accountOnly(id)
}

type setRoleInput struct {
	Role string `json:"role"`
}

// roleChangedJSON answers a change of role. Invite is there when the account
// was made an administrator: it was signed out everywhere, and this link is
// how its owner signs in again.
type roleChangedJSON struct {
	Account   accountJSON `json:"account"`
	Invite    *inviteJSON `json:"invite,omitempty"`
	SignedOut int         `json:"signedOut,omitempty"`
}

// apiSetRole changes an account's role. It holds at the account's next
// request. Between viewer and editor, and on the way down from
// administrator, its devices stay signed in and get a new session id each;
// an account that is made an administrator is signed out everywhere and
// gets a fresh invite (auth.Service.SetRole).
func (s *Server) apiSetRole(c *call, in *setRoleInput) (any, error) {
	id := c.r.PathValue("id")
	res, err := s.auth.SetRole(c.id.Actor(), id, auth.Role(in.Role))
	if err != nil {
		return nil, err
	}
	acc, err := s.account(id)
	if err != nil {
		return nil, err
	}
	out := roleChangedJSON{Account: acc, SignedOut: res.SignedOut}
	if res.Invite != nil {
		// Built from the configured origin, never from the request's Host.
		out.Invite = &inviteJSON{Link: auth.JoinLink(s.cfg.PublicURL, res.Invite.Token), Expires: res.Invite.Expires}
	}
	return out, nil
}

func (s *Server) apiDisableAccount(c *call, _ *noInput) (any, error) {
	id := c.r.PathValue("id")
	if _, err := s.auth.SetDisabled(c.id.Actor(), id, true); err != nil {
		return nil, err
	}
	return s.accountOnly(id)
}

func (s *Server) apiEnableAccount(c *call, _ *noInput) (any, error) {
	id := c.r.PathValue("id")
	if _, err := s.auth.SetDisabled(c.id.Actor(), id, false); err != nil {
		return nil, err
	}
	return s.accountOnly(id)
}

func (s *Server) apiNewInvite(c *call, _ *noInput) (any, error) {
	id := c.r.PathValue("id")
	inv, err := s.auth.NewInvite(c.id.Actor(), id)
	if err != nil {
		return nil, err
	}
	return s.invited(id, inv)
}

type endInviteJSON struct {
	// Ended: there was a working invite and it works no longer.
	Ended   bool        `json:"ended"`
	Account accountJSON `json:"account"`
}

func (s *Server) apiEndInvite(c *call, _ *noInput) (any, error) {
	id := c.r.PathValue("id")
	ended, err := s.auth.EndInvite(c.id.Actor(), id)
	if err != nil {
		return nil, err
	}
	acc, err := s.account(id)
	if err != nil {
		return nil, err
	}
	return endInviteJSON{Ended: ended, Account: acc}, nil
}

type deviceSignedOutJSON struct {
	OK bool `json:"ok"`
	// InviteEnded: the invite that device came in with still worked and
	// was ended with it, so that the device cannot simply join again. The
	// account's owner needs a new invite for a further device.
	InviteEnded bool `json:"inviteEnded"`
}

func (s *Server) apiSignOutDevice(c *call, _ *noInput) (any, error) {
	ended, err := s.auth.SignOutDevice(c.id.Actor(), c.r.PathValue("id"), c.r.PathValue("device"))
	if err != nil {
		return nil, err
	}
	return deviceSignedOutJSON{OK: true, InviteEnded: ended}, nil
}

type passwordClearedJSON struct {
	Account   accountJSON `json:"account"`
	Invite    inviteJSON  `json:"invite"`
	SignedOut int         `json:"signedOut"`
}

// apiClearPassword removes another administrator's admin password: the way
// out of a forgotten password when a second administrator is at hand. The
// account is signed out on all its devices in the same step, and the answer
// carries a fresh invite link for its owner, who sets the new password
// after signing in with it (auth.Service.ResetPassword).
func (s *Server) apiClearPassword(c *call, _ *noInput) (any, error) {
	id := c.r.PathValue("id")
	res, err := s.auth.ResetPassword(c.id.Actor(), id)
	if err != nil {
		return nil, err
	}
	acc, err := s.account(id)
	if err != nil {
		return nil, err
	}
	return passwordClearedJSON{
		Account:   acc,
		Invite:    inviteJSON{Link: auth.JoinLink(s.cfg.PublicURL, res.Invite.Token), Expires: res.Invite.Expires},
		SignedOut: res.SignedOut,
	}, nil
}

// --- notices ---------------------------------------------------------------------

// noticeJSON is a notice with the display name of the account it is about
// ("" for an account that is gone).
type noticeJSON struct {
	auth.Notice
	Name string `json:"name"`
}

type noticesJSON struct {
	Notices []noticeJSON `json:"notices"`
	Unread  int          `json:"unread"`
}

func (s *Server) apiNotices(c *call) (any, error) {
	limit, err := queryInt(c.r, "limit", 0, 1, 300)
	if err != nil {
		return nil, err
	}
	out := noticesJSON{Notices: []noticeJSON{}, Unread: s.auth.UnreadNotices()}
	names := map[string]string{}
	for _, n := range s.auth.Notices(int(limit)) {
		name, known := names[n.Account]
		if !known {
			if acc, ok := s.auth.Account(n.Account); ok {
				name = acc.Name
			}
			names[n.Account] = name
		}
		out.Notices = append(out.Notices, noticeJSON{Notice: n, Name: name})
	}
	return out, nil
}

type markNoticesInput struct {
	// Either the ids of the notices to mark as read, or all of them.
	IDs []int64 `json:"ids"`
	All bool    `json:"all"`
}

type markedJSON struct {
	Marked int `json:"marked"`
	Unread int `json:"unread"`
}

func (s *Server) apiMarkNoticesRead(c *call, in *markNoticesInput) (any, error) {
	if in.All == (len(in.IDs) > 0) || len(in.IDs) > 300 {
		return nil, invalidField("ids")
	}
	n, err := s.auth.MarkNoticesRead(c.id.Actor(), in.IDs...)
	if err != nil {
		return nil, err
	}
	return markedJSON{Marked: n, Unread: s.auth.UnreadNotices()}, nil
}

// --- settings --------------------------------------------------------------------

type settingsJSON struct {
	// Contact is whom the expired-invite page tells people to call; both
	// fields "" when none is set.
	Contact auth.Contact `json:"contact"`
}

func (s *Server) apiSettings(c *call) (any, error) {
	return settingsJSON{Contact: s.auth.Contact()}, nil
}

type settingsInput struct {
	// Contact: name and phone number; both "" remove the contact.
	Contact *auth.Contact `json:"contact"`
}

func (s *Server) apiSetSettings(c *call, in *settingsInput) (any, error) {
	if in.Contact == nil {
		return nil, invalidField("contact")
	}
	if err := s.auth.SetContact(c.id.Actor(), *in.Contact); err != nil {
		return nil, err
	}
	return settingsJSON{Contact: s.auth.Contact()}, nil
}

// --- the audit log ---------------------------------------------------------------

type auditJSON struct {
	// Entries, newest first. For the next page ask again with "before"
	// set to the seq of the last one.
	Entries []auth.AuditEntry `json:"entries"`
}

var (
	auditAccountRE = regexp.MustCompile(`^(a[0-9a-f]{10}|cli)$`)
	auditEventRE   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
)

// apiAudit reads the audit log. The query holds numbers, an account id and
// an event name: nothing that is a name or a secret.
func (s *Server) apiAudit(c *call) (any, error) {
	q := c.r.URL.Query()
	limit, err := queryInt(c.r, "limit", 100, 1, 1000)
	if err != nil {
		return nil, err
	}
	before, err := queryInt(c.r, "before", 0, 1, 1<<62)
	if err != nil {
		return nil, err
	}
	account, event := q.Get("account"), q.Get("event")
	if account != "" && !auditAccountRE.MatchString(account) {
		return nil, invalidField("account")
	}
	if event != "" && !auditEventRE.MatchString(event) {
		return nil, invalidField("event")
	}
	entries, err := s.auth.AuditLog(auth.AuditQuery{Limit: int(limit), Before: before, Account: account, Event: event})
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []auth.AuditEntry{}
	}
	return auditJSON{Entries: entries}, nil
}

// queryInt reads a whole number from the query string; def when the
// parameter is absent.
func queryInt(r *http.Request, name string, def, least, most int64) (int64, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < least || n > most {
		return 0, invalidField(name)
	}
	return n, nil
}
