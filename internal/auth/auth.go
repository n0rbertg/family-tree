package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strconv"
	"sync"
	"time"

	"familytree/internal/store"
)

// Files of the package, inside the data folder.
const (
	// StateFile holds accounts, invites and sessions together, because
	// they change together (redeeming an invite, disabling an account)
	// and one atomic replacement keeps them consistent.
	StateFile = store.DirState + "/auth.json"
	// NoticesFile holds the administrators' notices.
	NoticesFile = store.DirState + "/notices.json"
	// SettingsFile holds the contact shown on the expired-invite page.
	SettingsFile = store.DirState + "/settings.json"
	// AuditFile is the audit log, one JSON object per line: what accounts
	// and the command line did.
	AuditFile = store.DirLogs + "/audit.jsonl"
	// RefusedFile holds the audit entries without an actor: what somebody
	// who is not signed in caused. Kept apart so that no number of them
	// can push an entry out of AuditFile.
	RefusedFile = store.DirLogs + "/refused.jsonl"

	stateVersion = 1
)

// Options configure Open. The zero value gives the production behaviour.
type Options struct {
	// Now is the clock; nil means time.Now. Everything that depends on
	// time uses it. Times are stored in UTC.
	Now func() time.Time
	// Rand is the source of tokens, ids and salts; nil means crypto/rand.
	Rand io.Reader
	// Logger receives what cannot be reported to a caller (a state file
	// set aside at start, an audit line that could not be written); nil
	// means slog.Default(). Tokens, passwords and names are never logged.
	Logger *slog.Logger
	// Argon2 are the parameters for new admin password hashes; the zero
	// value means DefaultArgon2. Tests use cheap ones.
	Argon2 Argon2Params
	// Limits are the budgets of the rate limiters; zero values mean the
	// defaults (see Limits).
	Limits Limits
	// TouchEvery is how often at most a session's last-seen time is
	// written to disk; zero means 10 minutes.
	TouchEvery time.Duration
}

// Service is the accounts, invites and sessions of one data folder. Its
// methods are safe for concurrent use. Open one per data folder.
type Service struct {
	store *store.Store
	now   func() time.Time
	rand  io.Reader
	log   *slog.Logger
	argon Argon2Params
	touch time.Duration

	mu sync.Mutex // guards the fields below
	st *state
	// unavailable, when set, is why the state could not be read at start.
	unavailable error
	// unsaved: memory is ahead of the disk (a soft change that could not
	// be written).
	unsaved bool
	// checking holds the accounts for which a password check is running,
	// so that guesses cannot be made in parallel.
	checking   map[string]bool
	damaged    []string
	dropped    int
	saveErrors int
	lastSave   string
	// failedAt is when a save last failed; zero after one that worked.
	failedAt time.Time

	// argonSem lets one password hash run at a time: each takes 64 MiB.
	argonSem chan struct{}

	notices  noticeBook
	settings settingsBook
	audit    auditLog

	edits, uploads, joins *Limiter
}

// Open reads the state of the data folder. It does not fail because of what
// it finds there: a missing file is a site without accounts, a file that is
// not valid JSON is moved aside (state/damaged-<time>-<name>) and treated as
// missing, and a file that cannot be read at all, or was written by a newer
// version, leaves the service up but unavailable (ErrUnavailable from
// everything that needs it). Status reports all of this.
func Open(st *store.Store, opt Options) (*Service, error) {
	if st == nil {
		return nil, errors.New("auth: no store")
	}
	s := &Service{
		store:    st,
		now:      opt.Now,
		rand:     opt.Rand,
		log:      opt.Logger,
		argon:    opt.Argon2,
		touch:    opt.TouchEvery,
		checking: map[string]bool{},
		argonSem: make(chan struct{}, 1),
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.rand == nil {
		s.rand = rand.Reader
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.argon == (Argon2Params{}) {
		s.argon = DefaultArgon2
	}
	if err := s.argon.check(); err != nil {
		return nil, err
	}
	if s.touch <= 0 {
		s.touch = 10 * time.Minute
	}
	lim := opt.Limits.withDefaults()
	s.edits = NewLimiter(lim.Edit, lim.MaxKeys, s.clock)
	s.uploads = NewLimiter(lim.Upload, lim.MaxKeys, s.clock)
	s.joins = NewLimiter(lim.Join, lim.MaxKeys, s.clock)

	s.loadState()
	s.loadNotices()
	s.loadSettings()
	s.openAudit()
	s.reportAuditGap()
	return s, nil
}

// reportAuditGap compares, at start, the number of the newest audit entry
// the account data knows of with the audit log. Every change is saved
// before its entries are written, so when the server died in between (or
// was stopped while the log could not be written) the data is ahead of the
// log: accounts were changed and nothing says how. That cannot be made
// good, but it must not pass in silence: the log gets an entry that names
// the missing numbers and the administrators get a notice.
func (s *Service) reportAuditGap() {
	a := &s.audit
	a.mu.Lock()
	known := s.st.auditSeq
	if s.unavailable != nil || !a.readOK || known <= a.mainSeq {
		a.seq = max(a.seq, known)
		a.mu.Unlock()
		return
	}
	from := a.mainSeq + 1
	a.seq = max(a.seq, known)
	e := entry(Actor{system: "server"}, EventAuditGap, OutcomeFailed, "", "from", strconv.FormatInt(from, 10), "to", strconv.FormatInt(known, 10))
	a.enqueueLocked(s, []AuditEntry{e})
	a.drainLocked(s)
	a.mu.Unlock()
	s.log.Error("auth: accounts were changed without a trace in the audit log (the server stopped between saving a change and recording it)",
		"entries_from", from, "entries_to", known)
	s.addNotices([]Notice{{Kind: NoticeUnrecorded}})
}

// Close writes what is still waiting to be written, if it can, and closes
// the audit log. The store is the caller's to close.
func (s *Service) Close() error {
	if err := s.Flush(); err != nil {
		s.log.Error("auth: closing with changes that could not be written to disk", "err", err)
	}
	return s.audit.close()
}

// clock returns the current time in UTC without the monotonic reading, as
// it is stored.
func (s *Service) clock() time.Time { return s.now().UTC() }

// --- state -------------------------------------------------------------------------

// accountRec is an account as stored: what the application shows plus what
// only this package uses.
type accountRec struct {
	Account
	FirstSignIn time.Time `json:"firstSignIn,omitzero"`
	LastSeen    time.Time `json:"lastSeen,omitzero"`
	// Password is the argon2id hash of the admin password in PHC form.
	Password    string    `json:"password,omitempty"`
	PasswordSet time.Time `json:"passwordSet,omitzero"`
	// Failures counts wrong admin passwords in a row on all the account's
	// devices together; LastFailure is when the latest was. The delay
	// itself is counted per device (sessionRec); this count is the cap on
	// the account as a whole (see stepUpWait). Stored, so a restart does
	// not reset it.
	Failures    int       `json:"stepUpFailures,omitempty"`
	LastFailure time.Time `json:"stepUpLastFailure,omitzero"`
	// SetupInvite is the id of the invite whose devices may set the
	// account's first admin password: the newest invite issued while the
	// account was an administrator without one. Empty for everybody else.
	// See maySetPassword.
	SetupInvite string `json:"setupInvite,omitempty"`
}

// inviteRec is an invite as stored. Hash is the SHA-256 of the token; the
// token itself exists only in the link the administrator sends.
type inviteRec struct {
	ID        string    `json:"id"`
	Hash      string    `json:"hash"`
	Account   string    `json:"account"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"createdBy"`
	FirstUsed time.Time `json:"firstUsed,omitzero"`
	Uses      int       `json:"uses,omitempty"`
	Ended     time.Time `json:"ended,omitzero"`
	EndReason string    `json:"endReason,omitempty"`
}

// sessionRec is a signed-in device as stored. Hash is the SHA-256 of the
// cookie value. While the id is being replaced (Rotate), Next is the hash
// of the replacement the browser was given and has not used yet; once it
// has, Prev is the hash of the old value, accepted until PrevUntil for
// requests that were already on their way.
type sessionRec struct {
	ID          string    `json:"id"`
	Hash        string    `json:"hash"`
	Account     string    `json:"account"`
	Device      string    `json:"device,omitempty"`
	Invite      string    `json:"invite,omitempty"`
	Created     time.Time `json:"created"`
	LastSeen    time.Time `json:"lastSeen"`
	StepUpUntil time.Time `json:"stepUpUntil,omitzero"`
	// Failures counts wrong admin passwords in a row on this device and
	// LastFailure is when the latest was: the delay after a wrong password
	// is this device's own.
	Failures    int       `json:"stepUpFailures,omitempty"`
	LastFailure time.Time `json:"stepUpLastFailure,omitzero"`
	Rotate      bool      `json:"rotate,omitempty"`
	Nonce       string    `json:"rotateNonce,omitempty"`
	Next        string    `json:"nextHash,omitempty"`
	Prev        string    `json:"prevHash,omitempty"`
	PrevUntil   time.Time `json:"prevUntil,omitzero"`
}

func (r *sessionRec) expires() time.Time {
	idle, abs := r.LastSeen.Add(SessionIdle), r.Created.Add(SessionMax)
	if abs.Before(idle) {
		return abs
	}
	return idle
}

func (r *sessionRec) expired(now time.Time) bool { return !now.Before(r.expires()) }

func (r *sessionRec) device() Device {
	return Device{ID: r.ID, Label: r.Device, Created: r.Created, LastSeen: r.LastSeen}
}

// fileState is StateFile.
type fileState struct {
	Version  int           `json:"version"`
	Accounts []*accountRec `json:"accounts"`
	Invites  []*inviteRec  `json:"invites"`
	Sessions []*sessionRec `json:"sessions"`
	// AuditSeq is the number of the newest audit entry that describes a
	// change contained in this file. See reportAuditGap.
	AuditSeq int64 `json:"auditSeq,omitempty"`
}

type hashKind int

const (
	hashNone hashKind = iota
	hashCurrent
	hashNext
	hashPrev
)

type hashRef struct {
	sess *sessionRec
	kind hashKind
}

// state is the content of StateFile in memory. A state that has been made
// current is never changed again: a change works on a clone (see tx).
type state struct {
	accounts []*accountRec
	invites  []*inviteRec
	sessions []*sessionRec
	byHash   map[string]hashRef
	auditSeq int64
}

func (st *state) clone() *state {
	c := &state{
		accounts: make([]*accountRec, len(st.accounts)),
		invites:  make([]*inviteRec, len(st.invites)),
		sessions: make([]*sessionRec, len(st.sessions)),
		auditSeq: st.auditSeq,
	}
	for i, a := range st.accounts {
		v := *a
		c.accounts[i] = &v
	}
	for i, inv := range st.invites {
		v := *inv
		c.invites[i] = &v
	}
	for i, r := range st.sessions {
		v := *r
		c.sessions[i] = &v
	}
	c.index()
	return c
}

// index rebuilds the lookup of sessions by cookie hash.
func (st *state) index() {
	st.byHash = make(map[string]hashRef, len(st.sessions))
	for _, r := range st.sessions {
		st.byHash[r.Hash] = hashRef{r, hashCurrent}
		if r.Next != "" {
			st.byHash[r.Next] = hashRef{r, hashNext}
		}
		if r.Prev != "" {
			st.byHash[r.Prev] = hashRef{r, hashPrev}
		}
	}
}

func (st *state) file() fileState {
	return fileState{Version: stateVersion, Accounts: st.accounts, Invites: st.invites, Sessions: st.sessions, AuditSeq: st.auditSeq}
}

func (st *state) account(id string) *accountRec {
	for _, a := range st.accounts {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// session finds a session by its public id.
func (st *state) session(id string) *sessionRec {
	for _, r := range st.sessions {
		if r.ID == id {
			return r
		}
	}
	return nil
}

// live reports whether the session still signs its device in.
func (st *state) live(r *sessionRec, now time.Time) bool {
	if r == nil || r.expired(now) {
		return false
	}
	acc := st.account(r.Account)
	return acc != nil && !acc.Disabled
}

// lookup finds the live session a cookie value belongs to. The map is keyed
// by the SHA-256 of a random 256-bit value, so how long the lookup takes
// says nothing an attacker could steer towards a valid value.
func (st *state) lookup(token string, now time.Time) (*sessionRec, hashKind) {
	if !validToken(token) {
		return nil, hashNone
	}
	h := hashToken(kindSession, token)
	ref, ok := st.byHash[h]
	if !ok {
		return nil, hashNone
	}
	if ref.kind == hashPrev && !now.Before(ref.sess.PrevUntil) {
		return nil, hashNone
	}
	if !st.live(ref.sess, now) {
		return nil, hashNone
	}
	return ref.sess, ref.kind
}

// liveSessions returns the account's live sessions.
func (st *state) liveSessions(account string, now time.Time) []*sessionRec {
	var out []*sessionRec
	for _, r := range st.sessions {
		if r.Account == account && !r.expired(now) {
			out = append(out, r)
		}
	}
	return out
}

// dropSessions removes the sessions for which drop returns true and returns
// them.
func (st *state) dropSessions(drop func(r *sessionRec) bool) []*sessionRec {
	var gone []*sessionRec
	kept := st.sessions[:0:0]
	for _, r := range st.sessions {
		if drop(r) {
			gone = append(gone, r)
		} else {
			kept = append(kept, r)
		}
	}
	if len(gone) > 0 {
		st.sessions = kept
		st.index()
	}
	return gone
}

// enabledAdmins counts the administrators that are not disabled.
func (st *state) enabledAdmins() int {
	n := 0
	for _, a := range st.accounts {
		if a.Role == RoleAdmin && !a.Disabled {
			n++
		}
	}
	return n
}

// canDoAdminWork reports whether somebody can open the admin window of the
// administrator account a, now or later without the command line: it is
// enabled and
//   - has an admin password, and a signed-in device or an invite that
//     works; or
//   - has no admin password yet, and an invite that works and is the one
//     whose devices may set it, or a signed-in device that may set it
//     (maySetPassword).
//
// An administrator on paper only does not count: never opened and the
// invite ended or run out, signed out everywhere long ago, or without a
// password and with no device or link left that may set it.
func (st *state) canDoAdminWork(a *accountRec, now time.Time) bool {
	if a.Disabled || a.Role != RoleAdmin {
		return false
	}
	for _, r := range st.liveSessions(a.ID, now) {
		if a.Password != "" || st.maySetPassword(r, a, now) {
			return true
		}
	}
	for _, inv := range st.invites {
		if inv.Account == a.ID && st.inviteWorks(inv, now) && (a.Password != "" || inv.ID == a.SetupInvite) {
			return true
		}
	}
	return false
}

// adminBeside reports whether there is an administrator other than the
// account with the id who can do admin work (canDoAdminWork). The
// last-administrator rule asks this before an administrator is demoted or
// disabled: an administrator who cannot open the admin window is no help to
// a site whose only working administrator has just let go.
func (st *state) adminBeside(id string, now time.Time) bool {
	for _, a := range st.accounts {
		if a.ID != id && st.canDoAdminWork(a, now) {
			return true
		}
	}
	return false
}

// --- tokens and ids ----------------------------------------------------------------

const (
	kindInvite  = "ft-invite"
	kindSession = "ft-session"
	kindRotate  = "ft-rotate"

	tokenBytes = 32
	// tokenLen is the length of 32 bytes in unpadded base64url.
	tokenLen = 43
)

// newToken returns 256 random bits in base64url: an invite token or a
// session cookie value.
func (s *Service) newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := io.ReadFull(s.rand, b); err != nil {
		return "", fmt.Errorf("auth: no random numbers: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// validToken reports whether t has the shape of a token. Anything else is
// refused before it is hashed or compared.
func validToken(t string) bool {
	if len(t) != tokenLen {
		return false
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// hashToken is what is stored instead of a token: the SHA-256 of the token
// with its kind in front, in hex. The tokens are 256 random bits, so a plain
// hash cannot be searched; the kind keeps an invite token from ever matching
// a session.
func hashToken(kind, token string) string {
	sum := sha256.Sum256([]byte(kind + ":" + token))
	return hex.EncodeToString(sum[:])
}

func sameHash(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// newID returns prefix plus n random bytes in hex.
func (s *Service) newID(prefix string, n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(s.rand, b); err != nil {
		return "", fmt.Errorf("auth: no random numbers: %w", err)
	}
	return prefix + hex.EncodeToString(b), nil
}

// freshID returns a new id that taken does not know yet. Ids are public
// handles, not secrets; they only have to be unique.
func (s *Service) freshID(prefix string, n int, taken func(id string) bool) (string, error) {
	for {
		id, err := s.newID(prefix, n)
		if err != nil {
			return "", err
		}
		if !taken(id) {
			return id, nil
		}
	}
}

func (st *state) invite(id string) *inviteRec {
	for _, inv := range st.invites {
		if inv.ID == id {
			return inv
		}
	}
	return nil
}

var (
	accountIDRE = regexp.MustCompile(`^a[0-9a-f]{10}$`)
	deviceIDRE  = regexp.MustCompile(`^d[0-9a-f]{12}$`)
	inviteIDRE  = regexp.MustCompile(`^i[0-9a-f]{12}$`)
	hashRE      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// --- loading -----------------------------------------------------------------------

// setAside moves a state file that is not valid JSON out of the way and
// returns its new name.
func (s *Service) setAside(name string) (string, error) {
	base := name[len(store.DirState)+1:]
	stamp := s.clock().Format("20060102T150405Z")
	for i := 0; i < 100; i++ {
		to := fmt.Sprintf("%s/damaged-%s-%s", store.DirState, stamp, base)
		if i > 0 {
			to = fmt.Sprintf("%s/damaged-%s-%d-%s", store.DirState, stamp, i, base)
		}
		if _, err := s.store.Stat(to); err == nil {
			continue
		}
		if err := s.store.Rename(name, to); err != nil && !errors.Is(err, store.ErrNotSynced) {
			return "", err
		}
		return to, nil
	}
	return "", fmt.Errorf("auth: no free name to set %s aside", name)
}

// loadFile reads one state file into v. ok is false when the service must
// start without it; unavailable is set when the file is there but must not
// be replaced by a fresh one.
func (s *Service) loadFile(name string, v any) (ok bool, unavailable error) {
	found, err := s.store.LoadJSON(name, v)
	switch {
	case err == nil:
		return found, nil
	case errors.Is(err, store.ErrCorrupt):
		to, moveErr := s.setAside(name)
		if moveErr != nil {
			s.log.Error("auth: damaged state file could not be set aside", "file", name, "err", moveErr)
			return false, fmt.Errorf("auth: %s is damaged and could not be set aside: %w", name, moveErr)
		}
		s.damaged = append(s.damaged, to)
		s.log.Error("auth: damaged state file set aside; starting without it", "file", name, "now", to)
		return false, nil
	default:
		s.log.Error("auth: state file cannot be read", "file", name, "err", err)
		return false, fmt.Errorf("auth: %s cannot be read: %w", name, err)
	}
}

func (s *Service) loadState() {
	s.st = &state{}
	s.st.index()
	var f fileState
	ok, unavailable := s.loadFile(StateFile, &f)
	if unavailable != nil {
		s.unavailable = unavailable
		return
	}
	if !ok {
		return
	}
	if f.Version > stateVersion {
		s.unavailable = fmt.Errorf("auth: %s was written by a newer version of the application (format %d, this one reads %d)",
			StateFile, f.Version, stateVersion)
		s.log.Error(s.unavailable.Error())
		return
	}
	s.st, s.dropped = sanitize(f)
	if s.dropped > 0 {
		s.log.Error("auth: entries of the state file were not usable and are ignored", "file", StateFile, "entries", s.dropped)
	}
}

// sanitize takes over what is usable of a state file and counts what is
// not. Whatever is doubtful ends on the closed side: an account with an
// unknown role is a viewer, a session or invite that does not belong to an
// enabled account is gone.
func sanitize(f fileState) (*state, int) {
	st, dropped := &state{}, 0
	seen := map[string]bool{}
	// Accounts whose role could not be read: they become viewers, and
	// their invites end, as on any change of role across the line between
	// administrator and family member (SetRole), so that no invite of an
	// administrator turns into a family link.
	unknownRole := map[string]bool{}
	for _, a := range f.Accounts {
		if a == nil || !accountIDRE.MatchString(a.ID) || seen[a.ID] {
			dropped++
			continue
		}
		seen[a.ID] = true
		v := *a
		if !v.Role.Valid() {
			v.Role = RoleViewer
			unknownRole[v.ID] = true
			dropped++
		}
		if v.Lang != LangHU && v.Lang != LangEN {
			v.Lang = LangHU
		}
		if v.TextSize != TextNormal && v.TextSize != TextLarge {
			v.TextSize = TextNormal
		}
		if v.Failures < 0 {
			v.Failures = 0
		}
		st.accounts = append(st.accounts, &v)
	}
	hashes := map[string]bool{}
	for _, inv := range f.Invites {
		if inv == nil || !inviteIDRE.MatchString(inv.ID) || seen[inv.ID] || !hashRE.MatchString(inv.Hash) ||
			hashes[inv.Hash] || inv.Created.IsZero() || inv.Uses < 0 {
			dropped++
			continue
		}
		acc := st.account(inv.Account)
		if acc == nil {
			dropped++
			continue
		}
		seen[inv.ID], hashes[inv.Hash] = true, true
		v := *inv
		if acc.Disabled && v.Ended.IsZero() {
			v.Ended, v.EndReason = v.Created, endDisabled
		}
		if unknownRole[acc.ID] && v.Ended.IsZero() {
			v.Ended, v.EndReason = v.Created, endRole
		}
		st.invites = append(st.invites, &v)
	}
	for _, r := range f.Sessions {
		if r == nil || !deviceIDRE.MatchString(r.ID) || seen[r.ID] || !hashRE.MatchString(r.Hash) || hashes[r.Hash] ||
			r.Created.IsZero() || r.LastSeen.IsZero() {
			dropped++
			continue
		}
		if (r.Next != "" && (!hashRE.MatchString(r.Next) || hashes[r.Next])) ||
			(r.Prev != "" && (!hashRE.MatchString(r.Prev) || hashes[r.Prev])) {
			dropped++
			continue
		}
		acc := st.account(r.Account)
		if acc == nil || acc.Disabled {
			dropped++
			continue
		}
		seen[r.ID], hashes[r.Hash] = true, true
		if r.Next != "" {
			hashes[r.Next] = true
		}
		if r.Prev != "" {
			hashes[r.Prev] = true
		}
		v := *r
		if v.Failures < 0 {
			v.Failures = 0
		}
		st.sessions = append(st.sessions, &v)
	}
	st.auditSeq = max(f.AuditSeq, 0)
	st.index()
	return st, dropped
}

// --- changing ----------------------------------------------------------------------

// mode says what a change does when it cannot be written to disk.
type mode int

const (
	// hard: nothing happens and the caller gets the store's error. For
	// everything that grants something (an account, an invite, a session,
	// a role, a password).
	hard mode = iota
	// soft: the change is in effect in memory and written with the next
	// change that can be; the caller is not told. For what must keep
	// working on a full disk: last-seen times, the step-up window, the
	// failure counter, signing out one's own device.
	soft
	// revoke: as soft, but the caller gets an *UnsavedError. For an
	// administrator taking access away.
	revoke
)

func (s *Service) unavailableErr() error {
	if s.unavailable == nil {
		return nil
	}
	return fmt.Errorf("%w: %v", ErrUnavailable, s.unavailable)
}

// install writes next to disk and makes it the current state, as the mode
// says. s.mu is held.
func (s *Service) install(next *state, m mode) error {
	err := s.store.SaveJSON(StateFile, next.file())
	if errors.Is(err, store.ErrNotSynced) {
		// The file holds the new content; only the flush of the folder
		// failed. The next save flushes it again.
		s.log.Warn("auth: state saved, but the folder could not be flushed", "err", err)
		err = nil
	}
	if err != nil {
		s.saveErrors++
		s.lastSave = err.Error()
		s.failedAt = s.clock()
		s.log.Error("auth: state could not be saved", "err", err)
		if m == hard {
			return err
		}
		s.unsaved = true
	} else {
		s.unsaved = false
		s.failedAt = time.Time{}
	}
	next.index()
	s.st = next
	if err != nil && m == revoke {
		return &UnsavedError{Err: err}
	}
	return nil
}

// tx is one change in the making. Reads go to r(); the first w() clones the
// state, and from then on r() returns the clone too. Pointers taken from
// r() before the first w() point into the old state: look things up again
// after w().
type tx struct {
	s       *Service
	now     time.Time
	cur     *state
	next    *state
	audits  []AuditEntry
	notices []Notice
}

func (tx *tx) r() *state {
	if tx.next != nil {
		return tx.next
	}
	return tx.cur
}

func (tx *tx) w() *state {
	if tx.next == nil {
		tx.next = tx.cur.clone()
	}
	return tx.next
}

// run executes fn as one change: under the lock, against one point in time,
// saved atomically. Audit entries and notices that fn queues are written
// after the lock is released; they are dropped when a hard change could not
// be saved (what they describe did not happen), and kept when fn itself
// returns an error (they describe the refusal).
//
// The entries of a change get their numbers before the change is saved, and
// the saved state carries the highest of them (auditSeq). A change is on
// disk before its entries are; should the server die in between, the next
// start finds the state ahead of the log and says so (reportAuditGap). An
// entry that cannot be written (a full disk) waits in memory and is written
// with the next one that can be, by Flush, Maintain or Close.
func (s *Service) run(m mode, fn func(tx *tx) error) error {
	s.mu.Lock()
	tx := &tx{s: s, now: s.clock(), cur: s.st}
	err := s.unavailableErr()
	emit, queued := true, false
	if err == nil {
		err = fn(tx)
		if err == nil && tx.next != nil {
			a := &s.audit
			a.mu.Lock()
			if last := a.lastMain(tx.audits); last > 0 {
				tx.next.auditSeq = last
			}
			err = s.install(tx.next, m)
			emit = err == nil || m != hard
			if emit {
				a.enqueueLocked(s, tx.audits)
				queued = true
			}
			a.mu.Unlock()
		}
	}
	s.mu.Unlock()
	if emit {
		s.addNotices(tx.notices)
		if queued {
			s.audit.flush(s)
		} else {
			s.audit.write(s, tx.audits)
		}
	}
	return err
}

// --- status and housekeeping -------------------------------------------------------

// Status is the health of the account data, for the admin page and /healthz.
type Status struct {
	// Initialised: there is at least one account. Until then the only way
	// in is Bootstrap (the command line).
	Initialised bool `json:"initialised"`
	Accounts    int  `json:"accounts"`
	Admins      int  `json:"admins"` // enabled administrators
	Devices     int  `json:"devices"`
	// Unavailable, when not empty, says why the account data cannot be
	// used at all.
	Unavailable string `json:"unavailable,omitempty"`
	// Damaged lists the state files that were not valid JSON at start and
	// were moved aside, by their new names.
	Damaged []string `json:"damaged,omitempty"`
	// Dropped is the number of entries of the state file that were
	// ignored or corrected at start.
	Dropped int `json:"dropped,omitempty"`
	// Unsaved: a change is in effect that could not be written to disk
	// yet. SaveErrors counts failed saves since the start, LastSaveError
	// is the latest.
	Unsaved       bool   `json:"unsaved,omitempty"`
	SaveErrors    int    `json:"saveErrors,omitempty"`
	LastSaveError string `json:"lastSaveError,omitempty"`
	// AuditErrors counts audit entries that could not be written since
	// the start. The action they describe was carried out all the same.
	AuditErrors    int    `json:"auditErrors,omitempty"`
	LastAuditError string `json:"lastAuditError,omitempty"`
	// AuditPending is the number of audit entries that are kept in memory
	// because the log cannot be written at the moment.
	AuditPending int `json:"auditPending,omitempty"`
}

// Status reports the state of the account data.
func (s *Service) Status() Status {
	s.mu.Lock()
	now := s.clock()
	out := Status{
		Initialised:   len(s.st.accounts) > 0,
		Accounts:      len(s.st.accounts),
		Admins:        s.st.enabledAdmins(),
		Damaged:       append([]string(nil), s.damaged...),
		Dropped:       s.dropped,
		Unsaved:       s.unsaved,
		SaveErrors:    s.saveErrors,
		LastSaveError: s.lastSave,
	}
	for _, r := range s.st.sessions {
		if s.st.live(r, now) {
			out.Devices++
		}
	}
	if s.unavailable != nil {
		out.Unavailable = s.unavailable.Error()
	}
	s.mu.Unlock()
	if s.notices.unsaved() {
		out.Unsaved = true
	}
	out.AuditErrors, out.LastAuditError = s.audit.errors()
	out.AuditPending = s.audit.pending()
	return out
}

// Initialised reports whether there is at least one account. It is the only
// thing about the accounts an anonymous visitor may learn (GET /api/public).
func (s *Service) Initialised() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.st.accounts) > 0
}

// Health is the package's part of /healthz. It is an error when the account
// data is unavailable (ErrUnavailable: nobody can sign in), and when
// something is in effect in memory that is not on disk: a revocation, a
// notice or an audit entry that could not be written. A restart in that
// state would undo the one and lose the others, so it must not look
// healthy to whoever is about to restart the server.
func (s *Service) Health() error {
	s.mu.Lock()
	err, unsaved := s.unavailableErr(), s.unsaved
	s.mu.Unlock()
	switch {
	case err != nil:
		return err
	case unsaved || s.notices.unsaved():
		return fmt.Errorf("%w: a change to the accounts or a notice is in memory only", ErrUnsaved)
	}
	if n := s.audit.pending(); n > 0 {
		return fmt.Errorf("%w: %d audit entries are in memory only", ErrUnsaved, n)
	}
	return nil
}

// Flush writes to disk whatever an earlier change could not: the state, the
// notices and the audit entries that are waiting. It costs nothing when
// nothing is waiting, so the server calls it every few seconds; Maintain and
// Close do the same. The error is an *UnsavedError when the disk still
// refuses.
func (s *Service) Flush() error {
	var err error
	s.mu.Lock()
	if s.unavailable == nil && s.unsaved {
		err = s.install(s.st, revoke)
	}
	s.mu.Unlock()
	if nerr := s.saveNotices(); err == nil && nerr != nil {
		err = &UnsavedError{Err: nerr}
	}
	if n := s.audit.flush(s); n > 0 && err == nil {
		_, last := s.audit.errors()
		err = &UnsavedError{Err: fmt.Errorf("%d audit entries are not written yet: %s", n, last)}
	}
	return err
}

// keptInvites is the number of invites kept per account. Old ones are kept
// so that an old message opened again is still recognised and greeted by
// name; they give no access.
const keptInvites = 5

// Maintain drops sessions that have expired and invites nobody can meet any
// more, and writes to disk whatever an earlier change could not. Call it
// now and then (the server does so hourly). The error is an *UnsavedError
// when the disk still refuses.
func (s *Service) Maintain() error {
	err := s.run(revoke, func(tx *tx) error {
		st := tx.r()
		stale := false
		for _, r := range st.sessions {
			if !st.live(r, tx.now) || (r.Prev != "" && !tx.now.Before(r.PrevUntil)) {
				stale = true
			}
		}
		for _, inv := range st.invites {
			if !tx.now.Before(inv.Created.Add(SessionMax)) {
				stale = true
			}
		}
		if !stale && !tx.s.unsaved {
			return nil
		}
		st = tx.w()
		st.dropSessions(func(r *sessionRec) bool { return !st.live(r, tx.now) })
		for _, r := range st.sessions {
			if r.Prev != "" && !tx.now.Before(r.PrevUntil) {
				r.Prev, r.PrevUntil = "", time.Time{}
			}
		}
		kept := st.invites[:0:0]
		for _, inv := range st.invites {
			if tx.now.Before(inv.Created.Add(SessionMax)) {
				kept = append(kept, inv)
			}
		}
		st.invites = kept
		return nil
	})
	if ferr := s.Flush(); err == nil {
		err = ferr
	}
	return err
}
