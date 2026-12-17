package auth

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"familytree/internal/store"
)

// Events this package writes to the audit log. Handlers add their own with
// Audit ("import", "export", "restore", "revert" and so on).
const (
	EventBootstrap      = "bootstrap"       // the first administrator was created (command line)
	EventRecovery       = "recovery-invite" // a fresh invite for an administrator (command line)
	EventSignIn         = "sign-in"         // a device signed in with an invite
	EventJoin           = "join"            // a redemption that was refused; detail "reason"
	EventSignOut        = "sign-out"        // a device signed itself out
	EventSessionEnd     = "session-end"     // one device was signed out from the device list
	EventSignOutAll     = "sign-out-all"    // an account was signed out everywhere
	EventAccountCreate  = "account-create"
	EventAccountUpdate  = "account-update"
	EventRoleChange     = "role-change"
	EventAccountDisable = "account-disable"
	EventAccountEnable  = "account-enable"
	EventInviteCreate   = "invite-create"
	EventInviteEnd      = "invite-end"
	EventStepUp         = "step-up"
	EventPasswordSet    = "password-set"
	EventPasswordClear  = "password-clear"
	EventContactSet     = "contact-set"
	EventNoticesRead    = "notices-read" // only ever written as a refusal
	// EventAuditGap is written at start when the account data on disk is
	// ahead of the audit log: changes were saved whose entries never
	// reached the log (the server died in between, or was stopped while
	// the log could not be written). Detail "from" and "to" are the
	// numbers of the missing entries. Actor "server".
	EventAuditGap = "audit-gap"
)

// Outcomes of an audit entry.
const (
	OutcomeOK      = "ok"
	OutcomeRefused = "refused" // not allowed, or not possible
	OutcomeFailed  = "failed"  // tried and went wrong (a wrong password)
)

// AuditEntry is one line of logs/audit.jsonl: who did what, when, on which
// device, and how it ended. It holds ids, never a token, a password, an
// account's display name or the name of anybody in the tree.
type AuditEntry struct {
	Seq     int64     `json:"seq"`
	Time    time.Time `json:"time"`
	Event   string    `json:"event"`
	Outcome string    `json:"outcome"`
	// Actor is an account id, "cli" for the command line, or empty for
	// somebody who is not signed in.
	Actor string `json:"actor,omitempty"`
	// Session is the device id of the actor's session and Device its
	// label ("Chrome · Windows").
	Session string `json:"session,omitempty"`
	Device  string `json:"device,omitempty"`
	// Target is the account the entry is about, if any.
	Target string            `json:"target,omitempty"`
	Detail map[string]string `json:"detail,omitempty"`
}

// The audit log is rotated at 1 MiB and nine files are kept (the current
// one and eight closed ones). Entries without an actor go to a log of their
// own, two files of 256 KiB: they are what somebody who is not signed in can
// cause (a refused press of the join button, a request from another site),
// and however many of them there are, they push nothing out of the log of
// what accounts and administrators did. Together the two stay below the
// 15 MB that logs/ may hold. Variables only so that a test can make the
// files small.
var (
	auditMaxBytes   int64 = 1 << 20
	auditKeep             = 8
	refusedMaxBytes int64 = 256 << 10
	refusedKeep           = 1
	// auditQueueMax bounds the entries kept in memory while the log cannot
	// be written (a full disk).
	auditQueueMax = 2000
)

const (
	// Budgets for entries about refused redemptions, which is what an
	// anonymous visitor can cause: a burst, then one every ten minutes.
	// What is over budget is counted and the count is added to the next
	// entry that is written ("suppressed").
	joinAuditBurst = 30
	joinAuditEvery = 10 * time.Minute
)

// auditFile is one of the two logs.
type auditFile struct {
	name string
	log  *store.Log
}

type auditLog struct {
	mu            sync.Mutex
	main, refused auditFile
	closed        bool
	// seq is the number of the newest entry; mainSeq the highest number
	// found in the main log at start, readOK whether both logs could be
	// read then.
	seq, mainSeq int64
	readOK       bool
	// queue holds the entries that are not in a file yet, oldest first:
	// for a moment after every change, and for as long as the log cannot
	// be written. lost counts entries that were dropped from a full queue
	// since the last one that was written.
	queue   []AuditEntry
	lost    int
	failing bool
	errs    int
	lastErr string

	// Two budgets, so that a flood of made-up tokens cannot silence the
	// entries about real, expired invites.
	unknown, known auditBudget
}

type auditBudget struct {
	tokens     float64
	last       time.Time
	suppressed int
}

// take reports whether an entry may be written now and, if so, how many
// were suppressed since the last one.
func (b *auditBudget) take(now time.Time) (ok bool, suppressed int) {
	if b.last.IsZero() {
		b.tokens = joinAuditBurst
	} else if d := now.Sub(b.last); d > 0 {
		b.tokens = min(joinAuditBurst, b.tokens+float64(d)/float64(joinAuditEvery))
	}
	b.last = now
	if b.tokens < 1 {
		b.suppressed++
		return false, 0
	}
	b.tokens--
	suppressed, b.suppressed = b.suppressed, 0
	return true, suppressed
}

func itoa(n int) string { return strconv.Itoa(n) }

// entry builds an audit entry; kv are detail keys and values in turn.
func entry(by Actor, event, outcome, target string, kv ...string) AuditEntry {
	e := AuditEntry{Event: event, Outcome: outcome, Actor: by.who(), Session: by.session, Device: by.device, Target: target}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			continue
		}
		if e.Detail == nil {
			e.Detail = map[string]string{}
		}
		e.Detail[kv[i]] = kv[i+1]
	}
	return e
}

func (tx *tx) audit(by Actor, event, outcome, target string, kv ...string) {
	e := entry(by, event, outcome, target, kv...)
	e.Time = tx.now
	tx.audits = append(tx.audits, e)
}

// auditJoinUnknown records a redemption with a token that matches nothing,
// within the budget for such entries.
func (tx *tx) auditJoinUnknown(by Actor) {
	a := &tx.s.audit
	a.mu.Lock()
	ok, suppressed := a.unknown.take(tx.now)
	a.mu.Unlock()
	if !ok {
		return
	}
	kv := []string{"reason", "unknown"}
	if suppressed > 0 {
		kv = append(kv, "suppressed", itoa(suppressed))
	}
	tx.audit(by, EventJoin, OutcomeRefused, "", kv...)
}

// auditJoinRefused records a redemption that was recognised and refused.
func (tx *tx) auditJoinRefused(by Actor, account, reason, invite string, more ...string) {
	a := &tx.s.audit
	a.mu.Lock()
	ok, suppressed := a.known.take(tx.now)
	a.mu.Unlock()
	if !ok {
		return
	}
	kv := append([]string{"reason", reason, "invite", invite}, more...)
	if suppressed > 0 {
		kv = append(kv, "suppressed", itoa(suppressed))
	}
	tx.audit(by, EventJoin, OutcomeRefused, account, kv...)
}

// openAudit finds the highest entry number in the existing logs and opens
// them for appending. A log that cannot be read or opened does not stop the
// start: entries are numbered from what could be read, and opening is tried
// again with every entry.
func (s *Service) openAudit() {
	a := &s.audit
	a.mu.Lock()
	defer a.mu.Unlock()
	a.main.name, a.refused.name = AuditFile, RefusedFile
	highest := func(name string) (int64, bool) {
		var n int64
		err := s.store.ReadLog(name, func(line []byte) error {
			var e struct {
				Seq int64 `json:"seq"`
			}
			if json.Unmarshal(line, &e) == nil && e.Seq > n {
				n = e.Seq
			}
			return nil
		})
		if err != nil {
			a.errs++
			a.lastErr = err.Error()
			s.log.Error("auth: audit log cannot be read completely", "file", name, "err", err)
		}
		return n, err == nil
	}
	var okMain, okRefused bool
	var refused int64
	a.mainSeq, okMain = highest(AuditFile)
	refused, okRefused = highest(RefusedFile)
	a.seq, a.readOK = max(a.mainSeq, refused), okMain && okRefused
	// The log of refusals is opened when there is the first one to write.
	s.openAuditFile(&a.main)
}

// openAuditFile opens one of the logs if it is not open. a.mu is held.
func (s *Service) openAuditFile(f *auditFile) bool {
	a := &s.audit
	if f.log != nil {
		return true
	}
	if a.closed {
		return false
	}
	opt := store.LogOptions{MaxBytes: auditMaxBytes, Keep: auditKeep}
	if f == &a.refused {
		opt = store.LogOptions{MaxBytes: refusedMaxBytes, Keep: refusedKeep}
	}
	log, err := s.store.OpenLog(f.name, opt)
	if err != nil {
		a.errs++
		a.lastErr = err.Error()
		if !a.failing {
			s.log.Error("auth: audit log cannot be opened", "file", f.name, "err", err)
		}
		return false
	}
	f.log = log
	return true
}

// lastMain returns the number the last of the entries that goes to the
// main log will get when they are queued next, 0 if none of them does.
// a.mu is held, and stays held until they are queued.
func (a *auditLog) lastMain(entries []AuditEntry) int64 {
	last := int64(0)
	for i := range entries {
		if entries[i].Actor != "" {
			last = a.seq + int64(i) + 1
		}
	}
	return last
}

// enqueueLocked numbers entries and puts them in the queue. a.mu is held.
func (a *auditLog) enqueueLocked(s *Service, entries []AuditEntry) {
	for _, e := range entries {
		if e.Time.IsZero() {
			e.Time = s.clock()
		}
		a.seq++
		e.Seq = a.seq
		a.queue = append(a.queue, e)
	}
	for len(a.queue) > auditQueueMax {
		// The queue is full: the log has not been writable for a long
		// time. What nobody signed in caused goes first, then the oldest.
		drop := 0
		for i := range a.queue {
			if a.queue[i].Actor == "" {
				drop = i
				break
			}
		}
		a.queue = append(a.queue[:drop:drop], a.queue[drop+1:]...)
		a.lost++
	}
}

// drainLocked writes what is queued, oldest first, and stops at the first
// entry that cannot be written: it and what follows stay queued for the
// next attempt. It returns how many are left. a.mu is held.
func (a *auditLog) drainLocked(s *Service) int {
	for len(a.queue) > 0 {
		e := a.queue[0]
		if a.lost > 0 {
			// Say in the log itself that entries are missing here.
			detail := map[string]string{"lost-before": itoa(a.lost)}
			for k, v := range e.Detail {
				detail[k] = v
			}
			e.Detail = detail
		}
		f := &a.main
		if e.Actor == "" {
			f = &a.refused
		}
		var err error
		if !s.openAuditFile(f) {
			err = errors.New("audit log is not open")
		} else {
			err = f.log.Append(e)
		}
		if err != nil {
			a.errs++
			a.lastErr = err.Error()
			if !a.failing {
				a.failing = true
				s.log.Error("auth: audit entries cannot be written; they are kept in memory and written as soon as that works again",
					"event", e.Event, "outcome", e.Outcome, "waiting", len(a.queue), "err", err)
			}
			return len(a.queue)
		}
		a.lost = 0
		a.queue = a.queue[1:]
	}
	if a.failing {
		a.failing = false
		s.log.Info("auth: the audit log is written again; nothing is waiting")
	}
	a.queue = nil
	return 0
}

// write appends entries. A failure is counted and logged, never returned:
// what the entry describes has happened, and a full disk must not keep
// people from signing in, or an administrator from signing somebody out.
// An entry that cannot be written stays in memory (see flush).
func (a *auditLog) write(s *Service, entries []AuditEntry) {
	if len(entries) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.enqueueLocked(s, entries)
	a.drainLocked(s)
}

// flush writes the entries that are waiting and returns how many still are.
func (a *auditLog) flush(s *Service) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.drainLocked(s)
}

func (a *auditLog) pending() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.queue)
}

func (a *auditLog) errors() (int, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.errs, a.lastErr
}

func (a *auditLog) close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	var first error
	for _, f := range []*auditFile{&a.main, &a.refused} {
		if f.log == nil {
			continue
		}
		if err := f.log.Close(); err != nil && first == nil {
			first = err
		}
		f.log = nil
	}
	return first
}

var auditWordRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// cleanDetail makes a detail value safe to store and to show: control and
// formatting characters removed, at most 120 characters.
func cleanDetail(v string) string {
	v = strings.ToValidUTF8(v, "")
	v = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, v)
	if utf8.RuneCountInString(v) > 120 {
		v = string([]rune(v)[:120])
	}
	return v
}

// Audit records something a handler did on behalf of an actor: the admin
// actions that are not in this package (an import, an export, a restore, a
// revert) and whatever else belongs in the log. event and the detail keys
// are short lower-case words with dashes ("tree-import"), outcome is one of
// OutcomeOK, OutcomeRefused and OutcomeFailed, target an account id or
// empty; at most eight details are kept, each value cut to 120 characters.
//
// The caller must keep to the rule of the log: ids, numbers and codes only.
// Never a token, never a name (not an account's, not that of a person in
// the tree), never search text.
func (s *Service) Audit(by Actor, event, outcome, target string, detail map[string]string) error {
	if !auditWordRE.MatchString(event) {
		return invalid("event")
	}
	if outcome != OutcomeOK && outcome != OutcomeRefused && outcome != OutcomeFailed {
		return invalid("outcome")
	}
	if target != "" && !accountIDRE.MatchString(target) {
		return invalid("target")
	}
	e := entry(by, event, outcome, target)
	keys := make([]string, 0, len(detail))
	for k := range detail {
		if !auditWordRE.MatchString(k) {
			return invalid("detail")
		}
		keys = append(keys, k)
	}
	if len(keys) > 8 {
		return invalid("detail")
	}
	for _, k := range keys {
		if v := cleanDetail(detail[k]); v != "" {
			if e.Detail == nil {
				e.Detail = map[string]string{}
			}
			e.Detail[k] = v
		}
	}
	s.audit.write(s, []AuditEntry{e})
	return nil
}

// AuditQuery selects audit entries. The zero value means: the newest 100.
type AuditQuery struct {
	// Limit is the number of entries returned; 0 means 100, at most 1000.
	Limit int
	// Before, when set, selects entries with a lower number: the next page.
	Before int64
	// Account, when set, selects the entries by or about one account.
	Account string
	// Event, when set, selects one kind of event.
	Event string
}

// AuditLog returns entries of the audit log, newest first: what accounts
// and the command line did (logs/audit.jsonl) together with the refusals
// nobody signed in caused (logs/refused.jsonl), in the order of their
// numbers. Lines that cannot be read are skipped.
func (s *Service) AuditLog(q AuditQuery) ([]AuditEntry, error) {
	limit := q.Limit
	switch {
	case limit <= 0:
		limit = 100
	case limit > 1000:
		limit = 1000
	}
	// newest returns the newest limit entries of one log that match,
	// newest first.
	newest := func(name string) ([]AuditEntry, error) {
		ring := make([]AuditEntry, 0, limit)
		start := 0
		err := s.store.ReadLog(name, func(line []byte) error {
			var e AuditEntry
			if json.Unmarshal(line, &e) != nil || e.Seq <= 0 || e.Event == "" {
				return nil
			}
			if (q.Before > 0 && e.Seq >= q.Before) || (q.Event != "" && e.Event != q.Event) ||
				(q.Account != "" && e.Actor != q.Account && e.Target != q.Account) {
				return nil
			}
			if len(ring) < limit {
				ring = append(ring, e)
			} else {
				ring[start] = e
				start = (start + 1) % limit
			}
			return nil
		})
		out := make([]AuditEntry, 0, len(ring))
		for i := len(ring) - 1; i >= 0; i-- {
			out = append(out, ring[(start+i)%len(ring)])
		}
		// Entries are numbered when they are queued and written in that
		// order, but be sure of it: the paging relies on the order.
		sort.SliceStable(out, func(i, j int) bool { return out[i].Seq > out[j].Seq })
		return out, err
	}
	main, err := newest(AuditFile)
	refused, rerr := newest(RefusedFile)
	if err == nil {
		err = rerr
	}
	out := make([]AuditEntry, 0, min(limit, len(main)+len(refused)))
	for len(out) < limit && (len(main) > 0 || len(refused) > 0) {
		if len(refused) == 0 || (len(main) > 0 && main[0].Seq > refused[0].Seq) {
			out, main = append(out, main[0]), main[1:]
		} else {
			out, refused = append(out, refused[0]), refused[1:]
		}
	}
	return out, err
}
