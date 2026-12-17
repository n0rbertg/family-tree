package tree

import (
	"sort"

	"familytree/internal/gedcom"
)

// RecordChange is one record before and after a transaction, as the exact
// text gedcom.Node.String gives.
type RecordChange struct {
	Xref string `json:"xref"`
	Tag  string `json:"tag"` // INDI, FAM, NOTE, OBJE
	// Before is "" for a record the transaction created, After is "" for
	// one it deleted.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// For a deleted record: where it was. Pos is its position among the
	// records of the file before the transaction (HEAD is 0) and Prev the
	// xref of the record in front of it ("" when that was HEAD). Revert
	// uses them to put the record back in the same place.
	Pos  int    `json:"pos,omitempty"`
	Prev string `json:"prev,omitempty"`
}

// ChangeSet is the result of one transaction: every record that changed,
// before and after, and nothing else. The journal stores it together with
// who and when; Revert takes it back.
type ChangeSet struct {
	// Op names the operation: "add-child", "delete-person", ...
	Op string `json:"op"`
	// Rev is the tree's revision after the transaction.
	Rev int64 `json:"rev"`
	// Records are the changed records in the order they were first touched.
	Records []RecordChange `json:"records"`
	// Person is the person the operation created or linked (the new child,
	// the new spouse, ...), Family the family it used or created. Both are
	// "" when the operation has none.
	Person string `json:"person,omitempty"`
	Family string `json:"family,omitempty"`
	// ReleasedMedia lists media ids that were referenced before the
	// transaction and are referenced by nobody after it: the photo files
	// that can go to the trash.
	ReleasedMedia []string `json:"releasedMedia,omitempty"`
	// Counters are the xref counters after the transaction, set only when
	// it gave out a new identifier. Persist them before the tree file.
	Counters Counters `json:"counters,omitempty"`
}

// Empty reports whether the transaction changed nothing (for example an
// edit that set every field to the value it already had).
func (cs ChangeSet) Empty() bool { return len(cs.Records) == 0 }

// Created returns the xrefs of the records with the tag (for example
// "INDI") that the transaction created.
func (cs ChangeSet) Created(tag string) []string {
	var out []string
	for _, rc := range cs.Records {
		if rc.Tag == tag && rc.Before == "" && rc.After != "" {
			out = append(out, rc.Xref)
		}
	}
	return out
}

// Deleted returns the xrefs of the records with the tag that the
// transaction deleted.
func (cs ChangeSet) Deleted(tag string) []string {
	var out []string
	for _, rc := range cs.Records {
		if rc.Tag == tag && rc.Before != "" && rc.After == "" {
			out = append(out, rc.Xref)
		}
	}
	return out
}

type stepKind uint8

const (
	stepEdit      stepKind = iota // saved = the record as it was
	stepCreate                    // the record did not exist
	stepRemove                    // saved = the record that was taken out, pos = where
	stepRemoveAll                 // many = the records taken out in one go, at = where
)

type step struct {
	kind  stepKind
	xref  string
	saved *gedcom.Node
	pos   int
	many  []*gedcom.Node
	at    []int
}

type touched struct {
	tag     string
	before  string // "" when the record did not exist before the transaction
	existed bool
	saved   bool // an edit step holds a copy of the original
	pos     int
	prev    string
}

type origin struct {
	pos  int
	prev string
}

// tx is one transaction. Records are changed in place in the document; the
// steps remember how to put everything back.
type tx struct {
	t  *Tree
	op string

	steps   []step
	touched map[string]*touched
	order   []string
	orig    map[string]origin // record positions before the first removal

	counters Counters            // the counters when the transaction began
	media    map[string]struct{} // media ids the touched records mentioned

	person, family string
	// err is the first failure of a step; finish rolls back when it is set.
	err error
	// conflict is returned instead of ErrInternal when the result has a
	// broken link: for Revert that is a stale ChangeSet, not a bug.
	conflict error
	// lenient skips the link check on commit (Repair works on trees that
	// are broken to begin with and are validated as a whole afterwards).
	lenient bool
	// births, when not nil, keeps the birth dates childPos looked up.
	births map[*gedcom.Node]gedcom.Date
}

func (t *Tree) begin(op string) *tx {
	return &tx{
		t:        t,
		op:       op,
		touched:  map[string]*touched{},
		counters: t.counters.Clone(),
		media:    map[string]struct{}{},
	}
}

func (x *tx) note(rec *gedcom.Node) *touched {
	id := rec.Xref()
	tc := x.touched[id]
	if tc == nil {
		tc = &touched{tag: rec.Tag(), before: rec.String(), existed: true}
		x.touched[id] = tc
		x.order = append(x.order, id)
		for _, m := range x.t.recMedia[id] {
			x.media[m] = struct{}{}
		}
	}
	return tc
}

// edit returns the record for changing in place, after remembering how it
// was. It returns nil when there is no such record.
func (x *tx) edit(xref string) *gedcom.Node {
	rec := x.t.doc.Record(xref)
	if rec == nil {
		return nil
	}
	tc := x.note(rec)
	if tc.existed && !tc.saved {
		tc.saved = true
		x.steps = append(x.steps, step{kind: stepEdit, xref: xref, saved: rec.Clone()})
	}
	return rec
}

// insertPos returns where a new record with the tag goes: behind the last
// record of its kind, so people stay together and families stay together.
func (t *Tree) insertPos(tag string) int {
	recs := t.doc.Records()
	last, firstFam := -1, -1
	for i, r := range recs {
		if r.Tag() == tag {
			last = i
		}
		if firstFam < 0 && r.Tag() == tagFAM {
			firstFam = i
		}
	}
	switch {
	case last >= 0:
		return last + 1
	case tag == tagINDI && firstFam >= 0:
		return firstFam
	}
	return len(recs) - 1
}

// create adds a new, empty record with the next free xref.
func (x *tx) create(prefix, tag string) (*gedcom.Node, error) {
	rec, err := gedcom.NewRecord(x.t.nextXref(prefix), tag)
	if err != nil {
		return nil, errf(ErrInternal, "%v", err)
	}
	if err := x.insert(rec, x.t.insertPos(tag)); err != nil {
		return nil, err
	}
	return rec, nil
}

// insert puts a record that is not in the document at position pos.
func (x *tx) insert(rec *gedcom.Node, pos int) error {
	id := rec.Xref()
	if max := x.t.doc.Len() - 1; pos > max {
		pos = max
	}
	if pos < 1 {
		pos = 1
	}
	if err := x.t.doc.InsertAt(pos, rec); err != nil {
		return errf(ErrInternal, "%v", err)
	}
	if x.touched[id] == nil {
		x.touched[id] = &touched{tag: rec.Tag()}
		x.order = append(x.order, id)
	}
	x.steps = append(x.steps, step{kind: stepCreate, xref: id})
	return nil
}

// replace swaps a record for another version of itself.
func (x *tx) replace(rec *gedcom.Node) error {
	if x.edit(rec.Xref()) == nil {
		return errf(ErrConflict, "record %s is gone", rec.Xref())
	}
	if err := x.t.doc.Replace(rec); err != nil {
		return errf(ErrInternal, "%v", err)
	}
	return nil
}

// remove takes a record out of the document.
func (x *tx) remove(xref string) {
	rec := x.t.doc.Record(xref)
	if rec == nil {
		return
	}
	x.noteRemoval(rec)
	pos := x.t.doc.IndexOf(xref)
	x.t.doc.Remove(xref)
	x.steps = append(x.steps, step{kind: stepRemove, xref: xref, saved: rec, pos: pos})
}

// removeAll takes records out of the document in one pass over it, which
// one remove per record would cost each (a person may have thousands of
// photo records). The records are noted in the order given.
func (x *tx) removeAll(xrefs []string) {
	if len(xrefs) == 1 {
		x.remove(xrefs[0])
		return
	}
	for _, id := range xrefs {
		if rec := x.t.doc.Record(id); rec != nil {
			x.noteRemoval(rec)
		}
	}
	x.detachAll(xrefs)
}

// detachAll takes records whose removal is noted already out of the
// document, in one pass.
func (x *tx) detachAll(xrefs []string) {
	if recs, at := x.t.doc.RemoveAll(xrefs); len(recs) > 0 {
		x.steps = append(x.steps, step{kind: stepRemoveAll, many: recs, at: at})
	}
}

// noteRemoval remembers a record that is about to leave the document, and
// where it stood before the transaction.
func (x *tx) noteRemoval(rec *gedcom.Node) {
	xref := rec.Xref()
	tc := x.note(rec)
	if tc.existed {
		if x.orig == nil {
			x.orig = map[string]origin{}
			i, prev := 0, ""
			for _, r := range x.t.doc.Records() {
				id := r.Xref()
				if id != "" {
					if o := x.touched[id]; o != nil && !o.existed {
						continue // created by this transaction
					}
					x.orig[id] = origin{pos: i, prev: prev}
				}
				prev = id
				i++
			}
		}
		o := x.orig[xref]
		tc.pos, tc.prev = o.pos, o.prev
	}
}

// sync brings the index up to date with the records touched so far.
func (x *tx) sync() {
	for _, id := range x.order {
		if rec := x.t.doc.Record(id); rec != nil {
			x.t.indexRecord(rec)
		} else {
			x.t.unindex(id)
		}
	}
}

// rollback puts every record back as it was when the transaction began.
func (x *tx) rollback() {
	for i := len(x.steps) - 1; i >= 0; i-- {
		s := x.steps[i]
		switch s.kind {
		case stepCreate:
			x.t.doc.Remove(s.xref)
		case stepEdit:
			_ = x.t.doc.Replace(s.saved)
		case stepRemove:
			_ = x.t.doc.InsertAt(s.pos, s.saved)
		case stepRemoveAll:
			_ = x.t.doc.InsertAll(s.many, s.at)
		}
	}
	x.steps = nil
	x.sync()
	x.t.counters = x.counters
}

// fail rolls back and returns err.
func (x *tx) fail(err error) (ChangeSet, error) {
	x.rollback()
	return ChangeSet{}, err
}

// commit closes the transaction: it works out which records really changed,
// refreshes the index, checks that the touched records are consistently
// linked (and rolls back if not) and bumps the revision.
func (x *tx) commit() (ChangeSet, error) {
	t := x.t
	cs := ChangeSet{Op: x.op, Person: x.person, Family: x.family, Records: []RecordChange{}}
	var gone []string
	for _, id := range x.order {
		tc := x.touched[id]
		after := ""
		if rec := t.doc.Record(id); rec != nil {
			after = rec.String()
		}
		if after == tc.before {
			continue
		}
		rc := RecordChange{Xref: id, Tag: tc.tag, Before: tc.before, After: after}
		if after == "" {
			rc.Pos, rc.Prev = tc.pos, tc.prev
			gone = append(gone, id)
		}
		cs.Records = append(cs.Records, rc)
	}
	x.sync()
	if !x.lenient {
		if msg := t.brokenLinks(x.order, gone); msg != "" {
			kind := x.conflict
			if kind == nil {
				kind = ErrInternal
			}
			x.rollback()
			return ChangeSet{}, errf(kind, "%s: %s", x.op, msg)
		}
	}
	for m := range x.media {
		if t.media[m] == 0 {
			cs.ReleasedMedia = append(cs.ReleasedMedia, m)
		}
	}
	sort.Strings(cs.ReleasedMedia)
	if !t.counters.equal(x.counters) {
		cs.Counters = t.counters.Clone()
	}
	if len(cs.Records) > 0 {
		t.rev++
	}
	cs.Rev = t.rev
	x.steps = nil
	return cs, nil
}

// brokenLinks is the post-condition of a transaction: the touched records
// that still exist are linked consistently, and nothing points to a person
// or family that was deleted. It returns "" or a description.
func (t *Tree) brokenLinks(ids, gone []string) string {
	for _, p := range t.linkProblems(ids) {
		if p.Severity == SeverityError {
			return p.Detail
		}
	}
	if len(gone) == 0 {
		return ""
	}
	dead := map[string]bool{}
	for _, id := range gone {
		dead[id] = true
	}
	for id, p := range t.people {
		for _, f := range p.famc {
			if dead[f] {
				return "person " + id + " still points to deleted family " + f
			}
		}
		for _, f := range p.fams {
			if dead[f] {
				return "person " + id + " still points to deleted family " + f
			}
		}
	}
	for id, f := range t.families {
		for _, p := range f.partners {
			if dead[p.id] {
				return "family " + id + " still points to deleted person " + p.id
			}
		}
		for _, c := range f.children {
			if dead[c] {
				return "family " + id + " still points to deleted person " + c
			}
		}
	}
	return ""
}

// Revert takes a ChangeSet back: records it created are deleted, records it
// changed get their old text, records it deleted return to where they were.
// When nothing else changed in between, the file is byte for byte what it
// was before the transaction.
//
// It refuses with ErrConflict when any of the records is no longer exactly
// as the ChangeSet left it, and with ErrCycle when the old links no longer
// fit the tree as it is now. The counters are not turned back: the xref of
// a record created and then reverted is not given out again.
//
// The result is a ChangeSet of its own (Op "revert"), to be journalled like
// any other.
func (t *Tree) Revert(cs ChangeSet) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	type old struct {
		rc  RecordChange
		rec *gedcom.Node
	}
	var created []string
	var changed, deleted []old
	seen := map[string]bool{}
	for _, rc := range cs.Records {
		if rc.Xref == "" || seen[rc.Xref] || (rc.Before == "" && rc.After == "") {
			return ChangeSet{}, errf(ErrInvalid, "malformed change set")
		}
		seen[rc.Xref] = true
		cur, exists := t.RecordText(rc.Xref)
		if exists != (rc.After != "") || cur != rc.After {
			return ChangeSet{}, errf(ErrConflict, "record %s was changed since", rc.Xref)
		}
		if rc.Before == "" {
			created = append(created, rc.Xref)
			continue
		}
		rec, err := gedcom.ParseRecord(rc.Before)
		if err != nil || rec.Xref() != rc.Xref {
			return ChangeSet{}, errf(ErrInvalid, "change set holds an unreadable record %s", rc.Xref)
		}
		if rc.After == "" {
			deleted = append(deleted, old{rc, rec})
		} else {
			changed = append(changed, old{rc, rec})
		}
	}

	x := t.begin("revert")
	x.conflict = ErrConflict
	for i := len(created) - 1; i >= 0; i-- {
		x.remove(created[i])
	}
	for _, o := range changed {
		if err := x.replace(o.rec); err != nil {
			return x.fail(err)
		}
	}
	// In the order they had in the file, so that each finds the record it
	// stood behind.
	sort.SliceStable(deleted, func(i, j int) bool { return deleted[i].rc.Pos < deleted[j].rc.Pos })
	for _, o := range deleted {
		pos := o.rc.Pos
		if i := t.doc.IndexOf(o.rc.Prev); o.rc.Prev != "" && i >= 0 {
			pos = i + 1
		}
		if err := x.insert(o.rec, pos); err != nil {
			return x.fail(err)
		}
	}
	x.sync()
	if cyc := t.cycles(); len(cyc) > 0 {
		return x.fail(errf(ErrCycle, "reverting would make %s their own ancestor", cyc[0][0]))
	}
	return x.commit()
}
