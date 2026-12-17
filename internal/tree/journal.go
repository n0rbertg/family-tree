package tree

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

// journalFile is the journal in the data folder: one JSON object per line,
// oldest first, rotated by the store.
const journalFile = store.DirJournal + "/journal.jsonl"

// maxEntryBytes is the most one journal line may take. The store refuses
// lines over 4 MiB; a change that would need more than this (a repair of a
// whole imported tree) is journalled without its records, see Entry.Bulk.
var maxEntryBytes = 1 << 20

// recentEntries is how many entries are kept in memory in full, so that the
// usual undo (of the change just made) does not read the journal.
const recentEntries = 64

// Kinds of journal entries.
const (
	// KindChange: an operation of a user (Apply).
	KindChange = "change"
	// KindStart: "Start with yourself", the first person of the tree.
	KindStart = "start"
	// KindUndo: a user took back their own latest change.
	KindUndo = "undo"
	// KindRevert: an administrator took back a change of somebody else.
	KindRevert = "revert"
	// KindImport, KindRestore, KindRepair: the whole tree was replaced.
	// The entry holds no records; Snapshot names the tree as it was.
	KindImport  = "import"
	KindRestore = "restore"
	KindRepair  = "repair"
	// KindAbort: the entry numbered Aborts never reached tree.ged (the
	// save failed, or the process died between the journal and the file).
	KindAbort = "abort"
	// KindExternal: at start, tree.ged was not what the journal expected:
	// somebody replaced or edited the file while the application was down.
	KindExternal = "external"
)

// Entry is one line of the journal: one transaction.
type Entry struct {
	// Seq numbers the entries from 1, without gaps.
	Seq int64 `json:"seq"`
	// Time is when the change was made, in UTC.
	Time time.Time `json:"time"`
	// Actor is the account that made it ("" for the application itself).
	Actor string `json:"actor"`
	Kind  string `json:"kind"`
	// Op is the operation: "add-child", "delete-person", "revert", ...
	Op string `json:"op,omitempty"`
	// Rev is the revision of the tree after the entry.
	Rev int64 `json:"rev"`
	// Before and After are the SHA-256 of tree.ged before and after the
	// entry ("" when there was no file). They are how a crash between the
	// journal and the file is noticed.
	Before string `json:"before"`
	After  string `json:"after"`
	// Undoes is the entry an undo or revert took back, Aborts the entry an
	// abort marker is about.
	Undoes int64 `json:"undoes,omitempty"`
	Aborts int64 `json:"aborts,omitempty"`
	// Person and Family are what the operation created or linked.
	Person string `json:"person,omitempty"`
	Family string `json:"family,omitempty"`
	// Records are the records the transaction changed, before and after.
	Records []RecordChange `json:"records,omitempty"`
	// ReleasedMedia are the photos nobody refers to after the change.
	ReleasedMedia []string `json:"releasedMedia,omitempty"`
	// Bulk marks a change too large to journal record by record; like the
	// kinds that replace the tree it can only be taken back by restoring
	// Snapshot, the tree as it was just before.
	Bulk     bool   `json:"bulk,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
	// Note is a short remark for the history: the name of an imported file
	// or of a restored snapshot.
	Note string `json:"note,omitempty"`
	// Request is the id the client gave the request that made the change
	// (ApplyRequest): the same request sent again is answered from here
	// instead of being applied a second time.
	Request string `json:"request,omitempty"`
}

// ChangeSet returns the entry's records as the ChangeSet Revert takes.
func (e Entry) ChangeSet() ChangeSet {
	return ChangeSet{
		Op:            e.Op,
		Rev:           e.Rev,
		Records:       e.Records,
		Person:        e.Person,
		Family:        e.Family,
		ReleasedMedia: e.ReleasedMedia,
	}
}

// Undoable reports whether the entry is a change that Undo or a revert can
// take back record by record.
func (e Entry) Undoable() bool {
	return (e.Kind == KindChange || e.Kind == KindStart) && !e.Bulk && len(e.Records) > 0
}

func entrySize(e *Entry) int {
	b, err := json.Marshal(e)
	if err != nil {
		return maxEntryBytes + 1
	}
	return len(b)
}

// The parts of an entry that the dry run of a revert cannot know, at the
// length bulkSize measures them with: no account id, time or hash is
// longer.
var (
	sizedActor = strings.Repeat("a", 64)
	sizedTime  = time.Date(9999, 12, 31, 23, 59, 59, 999_999_999, time.UTC)
	sizedHash  = strings.Repeat("0", sha256.Size*2)
)

// bulkSize is the size by which an entry is found too large for its
// records (Entry.Bulk): the entry's own size with who made it, when, and
// the hashes measured at their longest. saveLocked decides by it, and the
// dry run of a revert (planRevertLocked), which knows none of the four,
// imagines its entries by it, so both decide alike for every entry.
func bulkSize(e *Entry) int {
	m := *e
	m.Actor, m.Time = sizedActor, sizedTime
	m.Before, m.After = sizedHash, sizedHash
	return entrySize(&m)
}

// changeEntry is the journal entry of a change set, as transactLocked
// journals it and the dry run of a revert imagines it, before saveLocked
// numbers it and stamps time and hashes.
func changeEntry(actor, kind string, undoes int64, cs ChangeSet) Entry {
	return Entry{
		Actor:         actor,
		Kind:          kind,
		Op:            cs.Op,
		Undoes:        undoes,
		Person:        cs.Person,
		Family:        cs.Family,
		Records:       cs.Records,
		ReleasedMedia: cs.ReleasedMedia,
	}
}

// index updates the indexes for an entry that is in the journal and in the
// file.
func (s *Service) index(e *Entry) {
	t := touchOf(e)
	if e.Kind != KindExternal {
		s.latest[e.Actor] = e.Seq
		s.latestTouch[e.Actor] = actorTouch{Touch: t, undoable: e.Undoable()}
	}
	if e.Undoes != 0 {
		s.undone[e.Undoes] = e.Seq
	}
	if e.Request != "" && e.Kind == KindChange {
		s.noteRequest(e)
	}
	if e.replacesTree() {
		s.floor = e.Seq
		s.forgetTrails()
		return
	}
	switch e.Kind {
	case KindChange, KindStart, KindUndo, KindRevert:
	default:
		return
	}
	for _, rc := range e.Records {
		switch {
		case rc.After == "":
			delete(s.touched, rc.Xref)
		default:
			s.touched[rc.Xref] = t
			if rc.Before == "" && (e.Kind == KindChange || e.Kind == KindStart) {
				s.created[rc.Xref] = t
			}
		}
	}
}

// Touch is a journal entry reduced to who did what and when.
type Touch struct {
	// Seq is the number of the journal entry: the handle Undo takes.
	Seq int64 `json:"seq"`
	// Actor is the account that made the change.
	Actor string    `json:"actor"`
	Time  time.Time `json:"time"`
	// Kind is KindChange, KindStart, KindUndo or KindRevert; Op the
	// operation ("add-child", "edit-person", "revert", ...).
	Kind string `json:"kind"`
	Op   string `json:"op,omitempty"`
	// Subject is what an operation (KindChange, KindStart) was about, for
	// the words the page shows before it is undone; nil for other kinds.
	Subject *Subject `json:"subject,omitempty"`
}

// Subject is what a change was about, as far as the question before its
// undo needs it ("X lekerül a családfáról", "X ismét Y és Z gyermekeként
// szerepel"). Every field comes from the journal entry itself, so it holds
// whichever person's line shows the change.
type Subject struct {
	// Person is the person the operation added, linked, edited, unlinked
	// or deleted (Entry.Person); "" for none (a marriage, a photo).
	Person string `json:"person,omitempty"`
	// Created: the change added Person to the tree, so that undoing it
	// takes them off.
	Created bool `json:"created,omitempty"`
	// Given and Surname: the name of a deleted Person as it was (the tree
	// no longer has it).
	Given   string `json:"given,omitempty"`
	Surname string `json:"surname,omitempty"`
	// Family is the family whose link the change removed, or whose
	// marriage it set (remove-relationship, set-marriage): its members
	// before the change, so that the page can say who comes back together.
	Family *FamilyBefore `json:"family,omitempty"`
}

// FamilyBefore is a family's members as they were before a change.
type FamilyBefore struct {
	ID string `json:"id"`
	// Partners are the HUSB and WIFE there were (none, one or two).
	Partners []string `json:"partners"`
	Children []string `json:"children"`
}

func touchOf(e *Entry) Touch {
	t := Touch{Seq: e.Seq, Actor: e.Actor, Time: e.Time, Kind: e.Kind, Op: e.Op}
	if e.Kind == KindChange || e.Kind == KindStart {
		t.Subject = subjectOf(e)
	}
	return t
}

// subjectOf reads what the operation of e was about from its records; nil
// when there is nothing to say (a photo operation names no person).
func subjectOf(e *Entry) *Subject {
	var s Subject
	for _, rc := range e.Records {
		switch {
		case e.Person != "" && rc.Xref == e.Person:
			s.Created = rc.Before == "" && rc.After != ""
			if e.Op == "delete-person" && rc.After == "" && rc.Before != "" {
				if rec, err := gedcom.ParseRecord(rc.Before); err == nil {
					if n := primaryName(rec); n != nil {
						nm := gedcom.ReadName(n)
						s.Given, s.Surname = nm.Given, nm.Surname
					}
				}
			}
		case e.Family != "" && rc.Xref == e.Family && rc.Before != "" &&
			(e.Op == "remove-relationship" || e.Op == "set-marriage"):
			rec, err := gedcom.ParseRecord(rc.Before)
			if err != nil {
				continue
			}
			fam := &FamilyBefore{ID: e.Family, Partners: []string{}, Children: []string{}}
			for _, c := range rec.Children() {
				switch c.Tag() {
				case tagHUSB, tagWIFE:
					if p := c.Pointer(); p != "" {
						fam.Partners = append(fam.Partners, p)
					}
				case tagCHIL:
					if p := c.Pointer(); p != "" {
						fam.Children = append(fam.Children, p)
					}
				}
			}
			s.Family = fam
		}
	}
	s.Person = e.Person
	if s.Person == "" && s.Family == nil {
		return nil
	}
	return &s
}

// actorTouch is an account's latest entry, and whether it is of a kind that
// Undo takes back.
type actorTouch struct {
	Touch
	undoable bool
}

// Trail is what the journal knows about one record (a person or a family)
// of the tree as it is now.
type Trail struct {
	// Created is the change that added the record; nil for a record that
	// came with an import (or any other replacement of the whole tree) or
	// whose entry is no longer in the journal. It says the same as
	// CreatedBy.
	Created *Touch `json:"created,omitempty"`
	// Last is the latest change that touched the record: an operation, an
	// undo or an administrator's revert. nil when the journal knows of
	// none since the tree was last replaced as a whole.
	Last *Touch `json:"last,omitempty"`
}

// forgetTrails empties the per-record indexes: the tree was replaced as a
// whole, and whatever carries an xref now is not the record an earlier
// entry was about.
func (s *Service) forgetTrails() {
	clear(s.created)
	clear(s.touched)
	clear(s.requests)
	s.requestOrder = s.requestOrder[:0]
}

// Trail returns who added the record with the xref and who changed it last.
// Unlike CreatedBy and History it does not read the journal: the answers
// come from an index kept in memory, so it can be asked for every person
// that is looked at.
func (s *Service) Trail(xref string) Trail {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out Trail
	if t, ok := s.created[xref]; ok {
		out.Created = &t
	}
	if t, ok := s.touched[xref]; ok {
		out.Last = &t
	}
	return out
}

// LatestBy returns the latest journal entry of the account and whether Undo
// would accept it, like LastChange but from memory and without the list of
// records. ok is false when the account has no entry.
func (s *Service) LatestBy(actor string) (t Touch, canUndo, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	at, ok := s.latestTouch[actor]
	if !ok {
		return Touch{}, false, false
	}
	return at.Touch, at.undoable && s.undone[at.Seq] == 0 && at.Seq > s.floor, true
}

// replacesTree reports whether the entry put another tree in the place of
// the one before it: an import, a restored snapshot, a repair, or a file
// that was changed outside the application. Changes from before such an
// entry were made to a tree that is no longer there. Their records may look
// the same in the new one, or be missing from it, without being the same
// people; taking them back record by record is not offered across it.
func (e *Entry) replacesTree() bool {
	switch e.Kind {
	case KindImport, KindRestore, KindRepair, KindExternal:
		return true
	}
	return false
}

// noteApplied indexes an entry that was just saved and keeps it at hand for
// an undo.
func (s *Service) noteApplied(e *Entry) {
	s.index(e)
	s.recent = append(s.recent, *e)
	if len(s.recent) > recentEntries {
		s.recent = append(s.recent[:0], s.recent[len(s.recent)-recentEntries:]...)
	}
}

// abortLocked records that entry e, already in the journal, did not reach
// tree.ged.
func (s *Service) abortLocked(e *Entry) {
	marker := Entry{
		Seq:    s.seq + 1,
		Time:   s.opt.Now().UTC(),
		Kind:   KindAbort,
		Aborts: e.Seq,
		Rev:    s.rev,
		Before: s.hash,
		After:  s.hash,
	}
	s.inFlight = nil
	if err := s.journal.Append(marker); err != nil {
		// The journal still tells: the next entry starts from the same
		// "before" hash (see reached).
		s.log.Warn("tree: could not mark a failed change in the journal", "seq", e.Seq, "err", err)
		return
	}
	s.seq = marker.Seq
}

// scan calls fn for every line of the journal, oldest first, abort markers
// and entries that never reached the file included.
//
// A line that cannot be read as an entry is skipped, and counted in bad:
// the journal is a history and the means to undo, not the tree. One line
// damaged by a failing disk or by an editor must not keep the family from
// their tree, and everything around it is still good.
func (s *Service) scan(fn func(e *Entry) error) (bad int, err error) {
	err = s.scanLines(func(e *Entry) error {
		if e == nil {
			bad++
			return nil
		}
		return fn(e)
	})
	return bad, err
}

// scanLines is scan for a reader that needs to know where the lines that
// cannot be read are: fn is called with nil for each of them, in place.
func (s *Service) scanLines(fn func(e *Entry) error) error {
	s.journalReads.Add(1)
	return s.st.ReadLog(journalFile, func(line []byte) error {
		var e Entry
		if json.Unmarshal(line, &e) != nil || e.Seq <= 0 || e.Kind == "" {
			return fn(nil)
		}
		return fn(&e)
	})
}

// journalSetAside is how a journal file that cannot be read at all is
// renamed. The name is not one the store takes for a part of the log.
func journalSetAside(file string, at time.Time, n int) string {
	return fmt.Sprintf("%s/damaged-%s-%d-%s", store.DirJournal, at.UTC().Format(snapshotTime), n, path.Base(file))
}

// makeJournalReadable is run by Open before the journal is opened. A file
// of the journal that cannot be read at all (an I/O error, a line longer
// than the store accepts, something that is not a file) is moved aside
// under a name that says so, and the application starts without it: the
// tree is taken as it is and a fresh journal continues the history. Only
// when the damaged file cannot even be renamed is that an error.
func (s *Service) makeJournalReadable() error {
	for n := 1; ; n++ {
		err := s.st.ReadLog(journalFile, func([]byte) error { return nil })
		if err == nil {
			return nil
		}
		var le *store.LogError
		if !errors.As(err, &le) || n > s.opt.JournalKeep+8 {
			return fmt.Errorf("tree: read journal: %w", err)
		}
		if err := s.setAsideLocked(le.File, n, le.Err); err != nil {
			return err
		}
	}
}

func (s *Service) setAsideLocked(file string, n int, cause error) error {
	aside := journalSetAside(file, s.opt.Now(), n)
	if err := s.st.Rename(file, aside); err != nil {
		return fmt.Errorf("tree: journal file %s cannot be read (%v) and cannot be moved aside: %w", file, cause, err)
	}
	s.journalSetAside++
	s.log.Error("tree: a file of the journal cannot be read; it was moved aside and the tree is taken as it is",
		"file", file, "now", aside, "err", cause)
	return nil
}

// errStop ends a scan early.
var errStop = errors.New("stop")

// reached decides, from the line that follows it in the journal, whether
// entry e reached tree.ged. It did not when the next line is its abort
// marker, or when the next entry starts from the file as it was before e:
// then the save of e failed and not even the marker could be written (a full
// disk), or the process died in between and the marker was lost with it.
//
// A KindExternal entry is not a change on its way to the file: it records
// what a start found there. It always counts, unless an abort marker names
// it (journals written before the revision was kept across a file that was
// put back by hand have such pairs).
func reached(e, next *Entry) bool {
	if next.Kind == KindAbort {
		return next.Aborts != e.Seq
	}
	if e.Kind == KindExternal {
		return true
	}
	return next.Before == e.After || next.Before != e.Before
}

// reachedFile is the same decision for the last line of the journal, which
// has nothing after it: the file itself is the witness.
func (s *Service) reachedFile(e *Entry) bool {
	if e.Kind == KindExternal {
		return true
	}
	return s.hash == e.After || s.hash != e.Before
}

// scanApplied calls fn for every entry that reached tree.ged, oldest first.
// Abort markers and the entries that never reached the file are left out.
func (s *Service) scanApplied(fn func(e *Entry) error) error {
	var prev *Entry
	_, err := s.scan(func(e *Entry) error {
		if prev != nil && reached(prev, e) {
			if err := fn(prev); err != nil {
				return err
			}
		}
		prev = nil
		if e.Kind != KindAbort {
			prev = e
		}
		return nil
	})
	if err != nil {
		return err
	}
	if prev != nil && s.reachedFile(prev) {
		return fn(prev)
	}
	return nil
}

// reconcileJournal reads the journal at start, rebuilds the indexes and
// settles the one question a crash can leave open: did the last entry reach
// tree.ged?
//
//   - The file has the entry's "after" hash: yes, nothing to do.
//   - The file has its "before" hash: no. The process died (or the save
//     failed) between the journal and the file; nobody was told the change
//     was saved. An abort marker is appended and the entry is ignored from
//     then on.
//   - The file has another hash: it was replaced or edited while the
//     application was down. That is recorded (KindExternal) and the tree is
//     taken as it is. Changes from before it can no longer be undone: the
//     file may hold another tree altogether.
//
// Lines of the journal that cannot be read are skipped (see scan). When the
// history then no longer leads to the file as it is, that is recorded the
// same way, with a note that says why.
//
// The revision never goes back to a number a client may hold, whatever the
// journal has lost and whatever was done to the file by hand. Every line
// that can be read says what the revision was when it was written (an abort
// marker and an outside-change marker carry it, any other entry was written
// to follow it), so the start never ends below the highest of them. And
// whenever the file is not what the readable journal leads to (it was
// edited, replaced or put back by hand, or the entries that led to it are
// lost), or the newest lines of the journal are missing or unreadable, the
// boundary is recorded as above and the count goes on from the clock: how
// many revisions the lost lines gave out is not known, and a browser must
// never be given a number it has seen for another tree. The clock is ahead
// of any number of changes a family tree will see.
//
// An outside-change marker is itself never "a change that did not reach the
// file": when the file it found has been replaced again (the runbook's way
// out of "needs admin" puts an earlier file back), a new marker with a
// higher revision follows it.
//
// The store cuts a last line without its newline off the journal when it
// opens it (store.Log.TornTail). A crash in the middle of an append leaves
// that, and so does a lost or zero-filled last disk block that took whole
// entries with it; the two look the same, so both count as lines lost at
// the end.
//
// The journal is also the second witness for the xref counters: every xref
// it ever mentions has been given out, whether or not state/xref.json still
// knows. The counters of the tree are raised to them, so that a lost or
// unreadable counter file does not let the number of a deleted person be
// given to somebody new (whom an old journal entry would then seem to be
// about).
func (s *Service) reconcileJournal() error {
	var (
		last     *Entry // the last line that is not an abort marker
		marked   bool   // ... and it is followed by its abort marker
		expected string // the hash the applied entries lead to
		known    bool   // the journal has at least one applied entry
		rev      int64
		bad      int   // lines that cannot be read
		trailing int   // ... of them, the ones after the last line that can
		atLeast  int64 // the highest revision a readable line proves was reached
	)
	apply := func(e *Entry) {
		expected, known, rev = e.After, true, e.Rev
		s.lastReleased = e.ReleasedMedia
		s.index(e)
	}
	given := Counters{}
	raise := func(xref string) {
		if prefix, n, ok := gedcom.SplitXref(xref); ok && n > given[prefix] {
			given[prefix] = n
		}
	}
	err := s.scanLines(func(e *Entry) error {
		if e == nil {
			bad++
			trailing++
			return nil
		}
		trailing = 0
		switch e.Kind {
		case KindAbort, KindExternal:
			// The marker says what the revision was when it was written;
			// for an outside change that number was served to browsers.
			atLeast = max(atLeast, e.Rev)
		default:
			atLeast = max(atLeast, e.Rev-1)
		}
		if e.Seq > s.seq {
			s.seq = e.Seq
		}
		raise(e.Person)
		raise(e.Family)
		for i := range e.Records {
			raise(e.Records[i].Xref)
		}
		if e.Kind == KindAbort {
			if last != nil && last.Seq == e.Aborts {
				marked = true
			}
			return nil
		}
		if last != nil && !marked && reached(last, e) {
			apply(last)
		}
		last, marked = e, false
		return nil
	})
	if err != nil {
		return fmt.Errorf("tree: read journal: %w", err)
	}
	for prefix, n := range given {
		if n > s.t.counters[prefix] {
			s.t.counters[prefix] = n
		}
	}
	s.journalBadLines = bad
	if bad > 0 {
		s.log.Error("tree: lines of the journal cannot be read and are skipped; the history has a gap there", "lines", bad)
	}
	appendMarker := func(e Entry, what string) {
		e.Seq, e.Time = s.seq+1, s.opt.Now().UTC()
		if err := s.journal.Append(e); err != nil {
			// Not fatal: the same decision is taken again at the next
			// start, and until then by reachedFile.
			s.log.Warn("tree: could not write to the journal", "what", what, "err", err)
			return
		}
		s.seq = e.Seq
	}
	switch {
	case last == nil || marked:
	case s.reachedFile(last):
		apply(last)
	default:
		s.log.Warn("tree: the last change was journalled but never reached the tree file; it is dropped",
			"seq", last.Seq, "actor", last.Actor, "op", last.Op)
		if !known {
			rev = last.Rev - 1
		}
		rev = max(rev, atLeast)
		appendMarker(Entry{Kind: KindAbort, Aborts: last.Seq, Rev: rev, Before: s.hash, After: s.hash}, "abort marker")
	}
	s.rev = max(rev, atLeast, 1)
	// torn: the store cut a last line without its newline off the journal.
	torn := s.journal.TornTail() > 0
	if torn {
		s.log.Warn("tree: the journal ended in the middle of a line; the newest entries may be missing", "bytes", s.journal.TornTail())
	}
	// lost: a whole file of the journal went aside at this start, and with
	// it the entries that say how the tree file came to be what it is.
	lost := s.journalSetAside > 0 && s.hash != "" && (!known || expected != s.hash)
	if (known && expected != s.hash) || lost || trailing > 0 || torn {
		note := ""
		switch {
		case (trailing > 0 || torn) && (!known || expected == s.hash):
			// What the newest lines said is not known. The file is what
			// the last readable entry left, as far as anybody can tell.
			note = noteJournalDamaged
			s.log.Warn("tree: the newest lines of the journal cannot be read; the tree is taken as it is", "lines", trailing, "tornTail", torn)
		case bad > 0 || torn || s.journalSetAside > 0:
			// The entries that led to this file are among the ones that
			// cannot be read.
			note = noteJournalDamaged
			s.log.Warn("tree: the readable part of the journal does not lead to the tree file as it is; the tree is taken as it is")
		default:
			s.log.Warn("tree: the tree file is not what the journal expects; it was changed outside the application")
		}
		// How many revisions were given out between the last readable
		// line and this file is not known (lines may be missing without a
		// trace, and a file put back by hand is an older tree under a new
		// number), and a client must never be given a number it has seen
		// for another tree: the count goes on from the clock, which is
		// ahead of any number of changes a family tree will see.
		s.rev = max(s.rev+1, s.opt.Now().Unix())
		ext := Entry{Kind: KindExternal, Rev: s.rev, Before: expected, After: s.hash, Note: note}
		appendMarker(ext, "outside change")
		// Whether or not the marker could be written, what came before
		// is behind a boundary now.
		s.floor = s.seq
		s.forgetTrails()
	}
	return nil
}

// noteJournalDamaged is the Note of a KindExternal entry that was written
// because part of the journal could not be read, not because the tree file
// was changed.
const noteJournalDamaged = "journal damaged"

// entryLocked returns the journal entry with the number, in full.
func (s *Service) entryLocked(seq int64) (Entry, bool, error) {
	for i := len(s.recent) - 1; i >= 0; i-- {
		if s.recent[i].Seq == seq {
			return s.recent[i], true, nil
		}
	}
	var found *Entry
	_, err := s.scan(func(e *Entry) error {
		if e.Seq == seq {
			found = e
			return errStop
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return Entry{}, false, fmt.Errorf("tree: read journal: %w", err)
	}
	if found == nil {
		return Entry{}, false, nil
	}
	return *found, true, nil
}

// HistoryQuery selects journal entries. The zero value means: the newest 50.
type HistoryQuery struct {
	// Actor, when set, selects the entries of one account.
	Actor string
	// Record, when set, selects the entries that changed the record with
	// this xref (a person or a family).
	Record string
	// Since and Until bound the time (inclusive); zero means no bound.
	Since, Until time.Time
	// Before, when set, selects entries with a lower number: the next page.
	Before int64
	// Limit is the number of entries returned, newest first; 0 means 50,
	// at most 500.
	Limit int
	// Records also returns the records before and after of each entry.
	Records bool
}

// HistoryEntry is a journal entry as the history shows it.
type HistoryEntry struct {
	Entry
	// UndoneBy is the number of the entry that took this one back, 0 if
	// none did.
	UndoneBy int64 `json:"undoneBy,omitempty"`
	// Changed lists the xrefs of the records the entry changed; People and
	// Families are those of them that are people (INDI) and families (FAM).
	Changed  []string `json:"changed,omitempty"`
	People   []string `json:"people,omitempty"`
	Families []string `json:"families,omitempty"`
}

// fill sets Changed, People and Families from the entry's records.
func (h *HistoryEntry) fill() {
	for _, rc := range h.Records {
		h.Changed = append(h.Changed, rc.Xref)
		switch rc.Tag {
		case tagINDI:
			h.People = append(h.People, rc.Xref)
		case tagFAM:
			h.Families = append(h.Families, rc.Xref)
		}
	}
}

// History returns journal entries, newest first: who changed what and when.
// It is read-only. Entries that never reached the tree file and their abort
// markers are left out.
func (s *Service) History(q HistoryQuery) ([]HistoryEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.historyLocked(q)
}

func (s *Service) historyLocked(q HistoryQuery) ([]HistoryEntry, error) {
	limit := q.Limit
	switch {
	case limit <= 0:
		limit = 50
	case limit > 500:
		limit = 500
	}
	var ring []HistoryEntry
	err := s.scanApplied(func(e *Entry) error {
		switch {
		case q.Actor != "" && e.Actor != q.Actor,
			q.Before > 0 && e.Seq >= q.Before,
			!q.Since.IsZero() && e.Time.Before(q.Since),
			!q.Until.IsZero() && e.Time.After(q.Until):
			return nil
		}
		h := HistoryEntry{Entry: *e, UndoneBy: s.undone[e.Seq]}
		h.fill()
		touches := q.Record == "" || contains(h.Changed, q.Record)
		if !touches {
			return nil
		}
		if !q.Records {
			h.Records = nil
		}
		ring = append(ring, h)
		if len(ring) > 2*limit {
			ring = append(ring[:0], ring[len(ring)-limit:]...)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("tree: read journal: %w", err)
	}
	if len(ring) > limit {
		ring = ring[len(ring)-limit:]
	}
	out := make([]HistoryEntry, len(ring))
	for i, h := range ring {
		out[len(ring)-1-i] = h
	}
	return out, nil
}

// LastChange returns the latest entry of the account and whether Undo would
// accept it (it may still fail with ErrConflict when somebody has changed
// the same records since). ok is false when the account has no entry.
func (s *Service) LastChange(actor string) (e HistoryEntry, canUndo, ok bool, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seq := s.latest[actor]
	if seq == 0 {
		return HistoryEntry{}, false, false, nil
	}
	full, found, err := s.entryLocked(seq)
	if err != nil || !found {
		return HistoryEntry{}, false, false, err
	}
	h := HistoryEntry{Entry: full, UndoneBy: s.undone[seq]}
	h.fill()
	h.Records = nil
	return h, full.Undoable() && h.UndoneBy == 0 && seq > s.floor, true, nil
}

// Undo takes back the account's own latest change: the records it changed
// get their old text, records it created are deleted, records it deleted
// come back where they were. When nothing else happened in between, tree.ged
// is byte for byte what it was before the change.
//
// seq, when not 0, is the journal number of the change the user means; it
// must be the account's latest. The errors: ErrNothingToUndo when there is
// no such change, or when the whole tree was replaced since (an import, a
// restored snapshot, a repair, a file changed outside the application);
// ErrConflict when one of its records has been changed since (by anybody),
// or a record its old text points to was deleted since; ErrCycle when the
// old links no longer fit the tree.
//
// The undo is a journal entry of its own (KindUndo); it cannot be undone.
func (s *Service) Undo(actor string, seq int64) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writableLocked(); err != nil {
		return Result{}, err
	}
	latest := s.latest[actor]
	if latest == 0 || (seq != 0 && seq != latest) || latest <= s.floor {
		return Result{}, ErrNothingToUndo
	}
	e, found, err := s.entryLocked(latest)
	if err != nil {
		return Result{}, err
	}
	if !found || e.Actor != actor || !e.Undoable() || s.undone[latest] != 0 {
		return Result{}, ErrNothingToUndo
	}
	return s.transactLocked(actor, AnyRev, KindUndo, latest, s.revertOp(&e))
}

// revertOp returns the operation that takes entry e back.
func (s *Service) revertOp(e *Entry) func(t *Tree) (ChangeSet, error) {
	return s.revertOpWith(e, nil)
}

// revertOpWith is revertOp with the deletions of the journal at hand (nil:
// read the journal when needed).
func (s *Service) revertOpWith(e *Entry, dels *deletions) func(t *Tree) (ChangeSet, error) {
	return func(t *Tree) (ChangeSet, error) {
		if err := s.checkTargetsWith(t, e, nil, dels); err != nil {
			return ChangeSet{}, err
		}
		return t.Revert(e.ChangeSet())
	}
}

// deletions is what checkTargetsLocked looks for in the journal, read once
// for many reverts: RevertBy takes back thousands of changes, and reading
// the whole journal for each of them, under the tree's lock, took minutes.
type deletions struct {
	built bool
	bulk  []int64            // the applied bulk changes that did not replace the tree
	del   map[string][]delAt // xref -> the applied entries that deleted it
}

// delAt is a deletion: the entry and the place of the record in it.
type delAt struct {
	seq int64
	idx int
}

// build reads the applied entries of the journal.
func (d *deletions) build(s *Service) error {
	d.built, d.bulk, d.del = true, nil, map[string][]delAt{}
	return s.scanApplied(func(e *Entry) error {
		d.add(e)
		return nil
	})
}

// add notes an applied entry; entries come in journal order.
func (d *deletions) add(e *Entry) {
	if !d.built {
		return
	}
	if e.Bulk && !e.replacesTree() {
		d.bulk = append(d.bulk, e.Seq)
	}
	for i, rc := range e.Records {
		if rc.After == "" {
			d.del[rc.Xref] = append(d.del[rc.Xref], delAt{seq: e.Seq, idx: i})
		}
	}
}

// first returns what the journal scan of checkTargetsLocked finds: the
// first entry after seq that is a bulk change or deletes one of missing,
// and which of missing it took.
func (d *deletions) first(seq int64, missing map[string]string) (gone string, found bool) {
	best := delAt{seq: -1}
	if i := sort.Search(len(d.bulk), func(i int) bool { return d.bulk[i] > seq }); i < len(d.bulk) {
		best = delAt{seq: d.bulk[i], idx: -1}
		for target := range missing {
			gone = target
			break
		}
	}
	for target := range missing {
		list := d.del[target]
		i := sort.Search(len(list), func(i int) bool { return list[i].seq > seq })
		if i == len(list) {
			continue
		}
		at := list[i]
		if best.seq < 0 || at.seq < best.seq || (at.seq == best.seq && at.idx < best.idx) {
			best, gone = at, target
		}
	}
	return gone, best.seq >= 0
}

// checkTargetsLocked refuses to take e back when that would write a pointer
// to a record that was deleted after e: a person who shared a note or a
// photo record with somebody is deleted, the other one's note is emptied
// later (which deletes the note record, nobody being left to point to it),
// and then the deletion is undone. Record by record nothing conflicts, yet
// the person would come back pointing to a note that is gone.
//
// A pointer that led nowhere already when e was made (imported files have
// those) is not a reason to refuse: it is written back as it was. The
// journal tells the two apart.
//
// extra are entries that count as journalled after all others: the reverts
// a dry run (PlanRevertBy) has only imagined. They must carry the numbers
// they would get (above every entry in the journal).
func (s *Service) checkTargetsLocked(t *Tree, e *Entry, extra []Entry) error {
	return s.checkTargetsWith(t, e, extra, nil)
}

// checkTargetsWith is checkTargetsLocked with the deletions of the journal
// at hand (nil: read the journal when needed).
func (s *Service) checkTargetsWith(t *Tree, e *Entry, extra []Entry, dels *deletions) error {
	// The records taking e back puts into the tree, and what they point to
	// that is not there.
	missing := map[string]string{} // target -> the record that points to it
	for _, rc := range e.Records {
		if rc.Before == "" {
			continue
		}
		rec, err := gedcom.ParseRecord(rc.Before)
		if err != nil {
			continue // Revert reports it
		}
		// A photo the old record had must still be somewhere, in media/ or
		// in the trash, unless the tree has it anyway: an administrator
		// may have purged it from the trash since. Taking the change back
		// would leave the person with a photo that can never be shown,
		// and nothing would say so.
		ids := mediaIn(rec)
		inMedia, inTrash := s.photoLookup(store.DirMedia, len(ids)), s.photoLookup(store.DirTrash, len(ids))
		for _, id := range ids {
			if !t.MediaReferenced(id) && !inMedia(id) && !inTrash(id) {
				return errf(ErrPhotoGone, "photo %s of record %s was deleted from the trash", id, rc.Xref)
			}
		}
		walk(rec, func(c *gedcom.Node) {
			if target := c.Pointer(); target != "" && c != rec && t.doc.Record(target) == nil {
				missing[target] = rc.Xref
			}
		})
	}
	for _, rc := range e.Records {
		if rc.Before != "" {
			delete(missing, rc.Xref) // comes back with it
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var gone, from string
	look := func(later *Entry) error {
		if later.Seq <= e.Seq {
			return nil
		}
		if later.Bulk && !later.replacesTree() {
			// A change too large for its records to be journalled: what
			// it deleted is not known.
			for target, holder := range missing {
				gone, from = target, holder
				return errStop
			}
		}
		for _, rc := range later.Records {
			if holder, ok := missing[rc.Xref]; ok && rc.After == "" {
				gone, from = rc.Xref, holder
				return errStop
			}
		}
		return nil
	}
	var err error
	if dels == nil {
		err = s.scanApplied(look)
	} else {
		if !dels.built {
			err = dels.build(s)
		}
		if err == nil {
			if target, found := dels.first(e.Seq, missing); found {
				gone, from = target, missing[target]
				err = errStop
			}
		}
	}
	for i := 0; err == nil && i < len(extra); i++ {
		err = look(&extra[i])
	}
	if err != nil && !errors.Is(err, errStop) {
		return fmt.Errorf("tree: read journal: %w", err)
	}
	if gone != "" {
		return errf(ErrConflict, "record %s, which %s points to, was deleted since", gone, from)
	}
	return nil
}

// Skipped is a change RevertBy could not take back.
type Skipped struct {
	Seq int64  `json:"seq"`
	Op  string `json:"op"`
	// Reason is "conflict", "cycle", "invalid" or "photo-gone" (a photo
	// the change took away was purged from the trash since), or "replaced" for a
	// change made before the whole tree was replaced (an import, a
	// restored snapshot, a repair, a file changed outside the application).
	Reason string `json:"reason"`
}

// RevertReport is the outcome of RevertBy.
type RevertReport struct {
	// Reverted are the journal numbers of the changes taken back, newest
	// first; Skipped the ones that could not be (somebody else has changed
	// the same records since).
	Reverted []int64   `json:"reverted"`
	Skipped  []Skipped `json:"skipped"`
	// Snapshot is the tree as it was before the first revert; restoring it
	// takes the whole action back. "" when nothing was reverted.
	Snapshot string `json:"snapshot,omitempty"`
	Rev      int64  `json:"rev"`
}

// RevertBy is the administrator's "revert everything by account X since T".
// Every change the account made at or after since, and that has not been
// taken back already, is reverted, newest first, each as a journal entry of
// its own (KindRevert, by the administrator). A change whose records were
// changed again by somebody else is skipped and reported, never forced; so
// is a change from before the whole tree was replaced, which was made to
// another tree than the one there is now. A forced snapshot is taken first.
func (s *Service) RevertBy(admin, account string, since time.Time) (RevertReport, error) {
	return s.RevertByAt(admin, account, since, AnyRev)
}

// RevertByAt is RevertBy against a base revision: when the tree is no longer
// at baseRev nothing is done and the error is a *StaleError. With the
// revision of a dry run (PlanRevertBy) it does exactly what the dry run
// reported, unless saving fails on the way.
func (s *Service) RevertByAt(admin, account string, since time.Time, baseRev int64) (rep RevertReport, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rep = RevertReport{Reverted: []int64{}, Skipped: []Skipped{}, Rev: s.rev}
	if err := s.writableLocked(); err != nil {
		return rep, err
	}
	if baseRev != AnyRev && baseRev != s.rev {
		return rep, &StaleError{Base: baseRev, Current: s.rev}
	}
	todo, behind, err := s.revertableLocked(account, since)
	if err != nil {
		return rep, err
	}
	defer func() { rep.Skipped = append(rep.Skipped, replacedSkips(behind)...) }()
	if len(todo) == 0 {
		return rep, nil
	}
	if rep.Snapshot, err = s.snapshotLocked(SnapshotForced, "revert"); err != nil {
		return rep, err
	}
	var dels deletions
	for i := len(todo) - 1; i >= 0; i-- {
		e := todo[i]
		res, err := s.transactLocked(admin, AnyRev, KindRevert, e.Seq, s.revertOpWith(&e, &dels))
		if err == nil && res.Seq != 0 && dels.built {
			// The revert is in the journal now: a later check sees what it
			// deleted.
			if ne, found, rerr := s.entryLocked(res.Seq); rerr == nil && found {
				dels.add(&ne)
			} else {
				dels.built = false // read the journal again when needed
			}
		}
		if err != nil {
			reason := skipReason(err)
			if reason == "" {
				// The store is full or broken: stop, the report says how
				// far it got.
				return rep, err
			}
			rep.Skipped = append(rep.Skipped, Skipped{Seq: e.Seq, Op: e.Op, Reason: reason})
			continue
		}
		rep.Reverted = append(rep.Reverted, e.Seq)
		rep.Rev = res.Rev
	}
	return rep, nil
}

// PlanRevertBy is the dry run of RevertBy: what would be reverted and what
// would be skipped, and why, at the revision in the report. Nothing is
// written: the reverts are made one after the other on a copy of the tree,
// with the same checks the real run makes. RevertByAt with the report's Rev
// then does the same (Snapshot stays "" here, and Rev is the revision the
// plan holds for, not the one after it).
func (s *Service) PlanRevertBy(account string, since time.Time) (RevertReport, error) {
	return s.PlanRevertByContext(context.Background(), account, since)
}

// PlanRevertByContext is PlanRevertBy whose copy of the tree is made under
// Exclusive (waiting at most replaceWait and as long as ctx allows;
// ImportBusy otherwise), as for an import: the copy is a second whole tree
// in memory. A dry run with nothing to revert needs no copy and no wait.
func (s *Service) PlanRevertByContext(ctx context.Context, account string, since time.Time) (RevertReport, error) {
	s.mu.RLock()
	todo, _, err := s.revertableLocked(account, since)
	s.mu.RUnlock()
	if err == nil && len(todo) > 0 {
		release, err := s.exclusive(ctx, replaceWait)
		if err != nil {
			return RevertReport{Reverted: []int64{}, Skipped: []Skipped{}, Rev: s.Rev()}, err
		}
		defer release()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.planRevertLocked(account, since)
}

func (s *Service) planRevertLocked(account string, since time.Time) (RevertReport, error) {
	rep := RevertReport{Reverted: []int64{}, Skipped: []Skipped{}, Rev: s.rev}
	if err := s.writableLocked(); err != nil {
		return rep, err
	}
	todo, behind, err := s.revertableLocked(account, since)
	if err != nil {
		return rep, err
	}
	if len(todo) > 0 {
		doc, err := gedcom.Parse(s.t.Serialize())
		if err != nil {
			return rep, fmt.Errorf("tree: copy the tree: %w", err)
		}
		t := Load(doc, s.treeOptions(s.mergedCounters()))
		// The reverts imagined so far, as the journal would have them.
		var done []Entry
		var dels deletions
		for i := len(todo) - 1; i >= 0; i-- {
			e := todo[i]
			err := s.checkTargetsWith(t, &e, done, &dels)
			var cs ChangeSet
			if err == nil {
				cs, err = t.Revert(e.ChangeSet())
			}
			if err != nil {
				reason := skipReason(err)
				if reason == "" {
					return rep, err
				}
				rep.Skipped = append(rep.Skipped, Skipped{Seq: e.Seq, Op: e.Op, Reason: reason})
				continue
			}
			rep.Reverted = append(rep.Reverted, e.Seq)
			if !cs.Empty() {
				// The number the real run's entry would get: after every
				// entry there is, so that checkTargetsWith counts it as a
				// later change of every target (with Seq 0 it was taken
				// for an older one and skipped, and the dry run reverted
				// what the real run then refused).
				// Built and measured as the real run's entry is (the
				// administrator, the time and the hashes are measured at
				// their longest there too), so the two agree on which
				// reverts become bulk entries.
				ne := changeEntry("", KindRevert, e.Seq, cs)
				ne.Seq = s.seq + int64(len(done)) + 1
				ne.Rev = s.rev + int64(len(done)) + 1
				if bulkSize(&ne) > maxEntryBytes {
					ne.Records, ne.Bulk = nil, true
				}
				done = append(done, ne)
			}
		}
	}
	rep.Skipped = append(rep.Skipped, replacedSkips(behind)...)
	return rep, nil
}

// revertableLocked returns the changes of the account at or after since
// that have not been taken back, oldest first: todo can be reverted record
// by record, behind were made before the whole tree was replaced.
func (s *Service) revertableLocked(account string, since time.Time) (todo, behind []Entry, err error) {
	err = s.scanApplied(func(e *Entry) error {
		if e.Actor == account && !e.Time.Before(since) && e.Undoable() && s.undone[e.Seq] == 0 {
			if e.Seq <= s.floor {
				behind = append(behind, *e)
			} else {
				todo = append(todo, *e)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("tree: read journal: %w", err)
	}
	return todo, behind, nil
}

// replacedSkips reports the changes from before the tree was replaced,
// newest first like the rest of the report.
func replacedSkips(behind []Entry) []Skipped {
	var out []Skipped
	for i := len(behind) - 1; i >= 0; i-- {
		out = append(out, Skipped{Seq: behind[i].Seq, Op: behind[i].Op, Reason: "replaced"})
	}
	return out
}

// skipReason is the Skipped.Reason of a revert that was refused, "" for an
// error that must stop the run (the store is full or broken).
func skipReason(err error) string {
	switch {
	case errors.Is(err, ErrPhotoGone):
		return "photo-gone"
	case errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, ErrCycle):
		return "cycle"
	case errors.Is(err, ErrInvalid):
		return "invalid"
	}
	return ""
}

// CreatedBy returns who added the record with the xref (a person or a
// family) and when, from the journal. ok is false for a record that came
// with an import or whose entry has been rotated away. The permission rule
// "an editor may delete only people they added in the last 24 hours" is
// decided with it.
func (s *Service) CreatedBy(xref string) (actor string, when time.Time, ok bool, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	err = s.scanApplied(func(e *Entry) error {
		switch e.Kind {
		case KindImport, KindRestore, KindRepair, KindExternal:
			// The tree was replaced: whatever has this xref now is not
			// the record an earlier entry created.
			actor, when, ok = "", time.Time{}, false
			return nil
		}
		if e.Kind != KindChange && e.Kind != KindStart {
			return nil
		}
		for _, rc := range e.Records {
			if rc.Xref == xref && rc.Before == "" && rc.After != "" {
				actor, when, ok = e.Actor, e.Time, true
			}
		}
		return nil
	})
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("tree: read journal: %w", err)
	}
	return actor, when, ok, nil
}
