package tree

import (
	"familytree/internal/gedcom"
)

// Target says who a relationship operation attaches: somebody already in
// the tree (ID) or a new person (New). Exactly one of the two is set.
type Target struct {
	ID  string `json:"id,omitempty"`
	New *Facts `json:"new,omitempty"`
}

// Existing targets a person already in the tree.
func Existing(id string) Target { return Target{ID: id} }

// NewPerson targets a person to be created with the facts.
func NewPerson(f Facts) Target { return Target{New: &f} }

// ParentRole is the button the user pressed: add father or add mother. It
// decides the sex of a new person whose sex was not given and the slot of a
// parent of unknown sex. Labels on screen come from SEX, never from here.
type ParentRole string

// The two parent roles.
const (
	Father ParentRole = "father"
	Mother ParentRole = "mother"
)

// who is a resolved Target.
type who struct {
	id    string // "" until a new person has been created
	c     checked
	sex   string
	isNew bool
}

func (t *Tree) resolve(tg Target, defaultSex string) (who, error) {
	switch {
	case (tg.ID != "") == (tg.New != nil):
		return who{}, errf(ErrInvalid, "name either an existing person or a new one")
	case tg.ID != "":
		p := t.people[tg.ID]
		if p == nil {
			return who{}, errf(ErrNotFound, "person %s", tg.ID)
		}
		return who{id: tg.ID, sex: sexOf(p.rec)}, nil
	}
	c, err := checkFacts(nil, *tg.New)
	if err != nil {
		return who{}, err
	}
	if c.sex == "" {
		c.sex = defaultSex
	}
	if c.sex == "" {
		c.sex = SexUnknown
	}
	return who{c: c, sex: c.sex, isNew: true}, nil
}

func (t *Tree) mustPerson(id string) (*person, error) {
	p := t.people[id]
	if p == nil {
		return nil, errf(ErrNotFound, "person %s", id)
	}
	return p, nil
}

func (t *Tree) mustFamily(id string) (*family, error) {
	f := t.families[id]
	if f == nil {
		return nil, errf(ErrNotFound, "family %s", id)
	}
	return f, nil
}

// soleFamily returns the first family in which the person is the only
// partner; with childless only, one that also has no children.
func (t *Tree) soleFamily(p *person, self string, childless bool) string {
	for _, fid := range p.fams {
		f := t.families[fid]
		if f == nil || len(f.partners) != 1 || f.partners[0].id != self {
			continue
		}
		if childless && len(f.children) > 0 {
			continue
		}
		return fid
	}
	return ""
}

// sharedFamily returns the first family in which both are partners.
func (t *Tree) sharedFamily(a *person, aID, bID string) string {
	for _, fid := range a.fams {
		if f := t.families[fid]; f != nil && f.hasPartner(aID) && f.hasPartner(bID) {
			return fid
		}
	}
	return ""
}

func otherTag(tag string) string {
	if tag == tagHUSB {
		return tagWIFE
	}
	return tagHUSB
}

// slotFor is the rule "partner slots by SEX when known" (HUSB for a man,
// WIFE for a woman, else the first free slot), so that other programs read
// the family the usual way.
func slotFor(sex string) string {
	switch sex {
	case SexMale:
		return tagHUSB
	case SexFemale:
		return tagWIFE
	}
	return ""
}

// freeTag returns the tag for one more partner line in a family: the slot
// of the person's sex when it is free, else the other one; for unknown sex
// the hinted slot, else the first free. ok is false when the family is full.
func freeTag(partners []partnerLine, sex, hint string) (tag string, ok bool) {
	if len(partners) >= 2 {
		return "", false
	}
	used := map[string]bool{}
	for _, p := range partners {
		used[p.tag] = true
	}
	want := slotFor(sex)
	if want == "" {
		want = hint
	}
	if want == "" {
		want = tagHUSB
	}
	if !used[want] {
		return want, true
	}
	if o := otherTag(want); !used[o] {
		return o, true
	}
	return "", false
}

// pairTags returns the tags for two partners of a new family.
func pairTags(sexA, sexB string) (string, string) {
	ta, tb := slotFor(sexA), slotFor(sexB)
	switch {
	case ta != "" && tb != "" && ta != tb:
		return ta, tb
	case ta != "":
		return ta, otherTag(ta)
	case tb != "":
		return otherTag(tb), tb
	}
	return tagHUSB, tagWIFE
}

// --- line-level steps of a transaction ---------------------------------------

func (x *tx) fault(err error) {
	if x.err == nil && err != nil {
		x.err = err
	}
}

// finish commits, or rolls back if a step failed.
func (x *tx) finish() (ChangeSet, error) {
	if x.err != nil {
		return x.fail(x.err)
	}
	return x.commit()
}

func (x *tx) pointer(tag, xref string) *gedcom.Node {
	n, err := gedcom.NewPointer(tag, xref)
	if err != nil {
		x.fault(errf(ErrInternal, "%v", err))
		return gedcom.NewNode(tag)
	}
	return n
}

func (x *tx) editBoth(famID, personID string) (fam, p *gedcom.Node, ok bool) {
	fam, p = x.edit(famID), x.edit(personID)
	if fam == nil || p == nil {
		x.fault(errf(ErrInternal, "records %s and %s must exist", famID, personID))
		return nil, nil, false
	}
	return fam, p, true
}

// materialize creates the person of a new target and returns the id.
func (x *tx) materialize(w *who) string {
	if !w.isNew || w.id != "" {
		return w.id
	}
	rec, err := x.create(prefixPerson, tagINDI)
	if err != nil {
		x.fault(err)
		return ""
	}
	x.applyFacts(rec, w.c, true)
	uid := x.t.newUID()
	for tries := 0; uid == "" || x.t.uids[uid] != ""; tries++ {
		if tries > 8 {
			x.fault(errf(ErrInternal, "no unique _UID"))
			break
		}
		uid = x.t.newUID()
	}
	insertRanked(rec, gedcom.NewText(tagUID, uid, gedcom.FieldLine), indiRank)
	w.id = rec.Xref()
	return w.id
}

// newFamily creates an empty FAM record.
func (x *tx) newFamily() string {
	rec, err := x.create(prefixFamily, tagFAM)
	if err != nil {
		x.fault(err)
		return ""
	}
	return rec.Xref()
}

// linkPartner writes the HUSB or WIFE line and the FAMS line.
func (x *tx) linkPartner(famID, personID, tag string) {
	fam, p, ok := x.editBoth(famID, personID)
	if !ok {
		return
	}
	insertRanked(fam, x.pointer(tag, personID), famRank)
	insertRanked(p, x.pointer(tagFAMS, famID), indiRank)
	x.normalizeSlots(famID)
}

// normalizeSlots keeps the rule "partner slots by SEX when known"
// true after the fact: when a partner joins a family, or the sex of one is
// corrected later, a man in the WIFE slot and a woman in the HUSB slot
// change places, and a single partner of known sex moves to the slot of
// that sex when it is free. Two partners of the same sex, or of unknown
// sex, stay where they are: there is no better place for them.
//
// The family record is edited only when something moves, and is then part
// of the transaction like any other.
func (x *tx) normalizeSlots(famID string) {
	fam := x.t.doc.Record(famID)
	if fam == nil {
		return
	}
	var lines []*gedcom.Node
	for _, c := range fam.Children() {
		if (c.Tag() == tagHUSB || c.Tag() == tagWIFE) && c.Pointer() != "" {
			lines = append(lines, c)
		}
	}
	want := func(line *gedcom.Node) string {
		if rec := x.t.doc.Record(line.Pointer()); rec != nil && rec.Tag() == tagINDI {
			return slotFor(sexOf(rec))
		}
		return ""
	}
	switch len(lines) {
	case 1:
		line := lines[0]
		if w := want(line); w != "" && w != line.Tag() && fam.Child(w) == nil {
			x.retag(famID, line, w)
		}
	case 2:
		a, b := lines[0], lines[1]
		wa, wb := want(a), want(b)
		if a.Tag() == b.Tag() || wa == "" || wb == "" || wa == wb || wa == a.Tag() {
			return
		}
		// One man, one woman, each in the other's slot: the lines keep
		// their places in the record and exchange the people.
		pa, pb := a.Pointer(), b.Pointer()
		if x.edit(famID) == nil {
			return
		}
		if err := a.SetPointer(pb); err != nil {
			x.fault(errf(ErrInternal, "%v", err))
			return
		}
		if err := b.SetPointer(pa); err != nil {
			x.fault(errf(ErrInternal, "%v", err))
		}
	}
}

// retag replaces a partner line of a family by one with the other tag, in
// the same place and with the same lines below it.
func (x *tx) retag(famID string, line *gedcom.Node, tag string) {
	fam := x.edit(famID)
	if fam == nil {
		return
	}
	fresh := x.pointer(tag, line.Pointer())
	for _, c := range line.Children() {
		fresh.Add(c.Clone())
	}
	i := fam.Index(line)
	fam.Remove(line)
	fam.Insert(i, fresh)
}

// birthOrder compares two birth dates as far as both are known: negative
// when a is earlier, positive when later, 0 when they cannot be told apart.
func birthOrder(a, b gedcom.Date) int {
	ay, by := a.ApproxYear(), b.ApproxYear()
	switch {
	case ay == 0 || by == 0:
		return 0
	case ay != by:
		return ay - by
	case a.Month == 0 || b.Month == 0 || a.Month != b.Month:
		if a.Month == 0 || b.Month == 0 {
			return 0
		}
		return a.Month - b.Month
	case a.Day == 0 || b.Day == 0:
		return 0
	}
	return a.Day - b.Day
}

// birth returns the birth date of a person, from x.births when the
// transaction keeps them (Repair, which places thousands of children and
// changes no dates: one person's record may have thousands of lines).
func (x *tx) birth(rec *gedcom.Node) gedcom.Date {
	if x.births == nil {
		return eventDate(rec, tagBIRT)
	}
	d, ok := x.births[rec]
	if !ok {
		d = eventDate(rec, tagBIRT)
		x.births[rec] = d
	}
	return d
}

// childPos returns where the CHIL line of a child goes in a family: in
// front of the first sibling known to be born later, else behind the last.
func (x *tx) childPos(fam, child *gedcom.Node) int {
	born := x.birth(child)
	if !born.IsZero() {
		for i, line := range fam.Children() {
			if line.Tag() != tagCHIL {
				continue
			}
			sib := x.t.doc.Record(line.Pointer())
			if sib != nil && birthOrder(x.birth(sib), born) > 0 {
				return i
			}
		}
	}
	return rankedPos(fam, tagCHIL, famRank)
}

// linkChild writes the CHIL line and the FAMC line. A child with a known
// birth date goes in front of the first sibling who was born later; anybody
// else goes last. The FAMC line goes behind the child's other FAMC lines,
// so the parent family shown first stays the first.
func (x *tx) linkChild(famID, childID string) {
	fam, c, ok := x.editBoth(famID, childID)
	if !ok {
		return
	}
	fam.Insert(x.childPos(fam, c), x.pointer(tagCHIL, childID))
	insertRanked(c, x.pointer(tagFAMC, famID), indiRank)
}

// removeLinks removes the lines directly below rec that have one of the
// tags and point to target, with everything below them.
// One pass: a record may hold thousands of them.
func removeLinks(rec *gedcom.Node, target string, tags ...string) {
	rec.RemoveFunc(func(c *gedcom.Node) bool {
		if c.Pointer() != target {
			return false
		}
		for _, tag := range tags {
			if c.Tag() == tag {
				return true
			}
		}
		return false
	})
}

// unlink takes a person out of a family, in whatever role.
func (x *tx) unlink(famID, personID string) {
	fam, p, ok := x.editBoth(famID, personID)
	if !ok {
		return
	}
	removeLinks(fam, personID, tagHUSB, tagWIFE, tagCHIL)
	removeLinks(p, famID, tagFAMS, tagFAMC)
}

// members reads the partner and child lines of a family record as they are
// now, in the middle of a transaction.
func members(fam *gedcom.Node) (partners []partnerLine, children []string) {
	for _, c := range fam.Children() {
		id := c.Pointer()
		if id == "" {
			continue
		}
		switch c.Tag() {
		case tagHUSB, tagWIFE:
			partners = append(partners, partnerLine{tag: c.Tag(), id: id})
		case tagCHIL:
			children = append(children, id)
		}
	}
	return partners, children
}

// cleanup deletes a family that no longer relates anybody to anybody: one
// partner without children, one child without parents, or nobody at all.
// Two or more children without parents are a sibling group and stay.
func (x *tx) cleanup(famID string) {
	fam := x.t.doc.Record(famID)
	if fam == nil {
		return
	}
	partners, children := members(fam)
	if len(partners)+len(children) >= 2 {
		return
	}
	x.deleteRecord(famID)
}

// deleteRecord removes a record, every line that points to it, and the NOTE
// and OBJE records that only it pointed to.
func (x *tx) deleteRecord(xref string) {
	d := x.deleter(xref)
	d.deleteRecord(xref)
	d.flush()
}

// deleter deletes records in a transaction: each record, every line
// anywhere in the document that points to it (the family links, but also
// ASSO, ALIA and the like; a _UID is never a link, whatever an imported
// file wrote into it), and the NOTE and OBJE records that only it pointed
// to.
//
// Asking the whole document, per record, who points to it costs a pass
// over the document each: a person with thousands of photo records or
// families kept the tree locked for minutes. The deleter finds the lines
// that point to the records it may delete, and to the NOTE and OBJE
// records those point to, in one pass, and keeps their count as it goes.
// The records leave the document together in flush; until then gone has
// them. While a deleter is at work, lines are only taken away, never added.
type deleter struct {
	x *tx
	// refs are the lines (but no record's own level 0) that point to a
	// tracked xref, in document order, each with its record; count is how
	// many of them are still in the document.
	refs  map[string][]ref
	count map[string]int
	gone  map[string]bool
	order []string // the deleted records, in the order of deletion
}

type ref struct {
	line, rec *gedcom.Node
}

// deleter prepares the deletion of the records (some or all of them) and
// of what they own.
func (x *tx) deleter(xrefs ...string) *deleter {
	d := &deleter{x: x, refs: map[string][]ref{}, count: map[string]int{}, gone: map[string]bool{}}
	for _, id := range xrefs {
		d.refs[id] = nil
		if rec := x.t.doc.Record(id); rec != nil {
			for _, target := range d.owned(rec) {
				d.refs[target] = nil
			}
		}
	}
	for _, rec := range x.t.doc.Records() {
		walk(rec, func(c *gedcom.Node) {
			if c == rec {
				return
			}
			target := c.Pointer()
			if target == "" {
				return
			}
			if list, tracked := d.refs[target]; tracked {
				d.refs[target] = append(list, ref{line: c, rec: rec})
				d.count[target]++
			}
		})
	}
	return d
}

// owned returns the NOTE and OBJE records rec points to with a NOTE or OBJE
// line, each once, in file order.
func (d *deleter) owned(rec *gedcom.Node) []string {
	var out []string
	seen := map[string]bool{}
	walk(rec, func(c *gedcom.Node) {
		if target := c.Pointer(); target != "" && c != rec && (c.Tag() == tagNOTE || c.Tag() == tagOBJE) {
			if !seen[target] && !d.gone[target] && isRecord(d.x.t.doc, target, c.Tag()) {
				seen[target] = true
				out = append(out, target)
			}
		}
	})
	return out
}

// tracked reports whether the deleter counts the lines that point to xref.
// Deleting or dropping a record it does not track is a programming error.
func (d *deleter) tracked(xref string) bool {
	if _, ok := d.refs[xref]; ok {
		return true
	}
	d.x.fault(errf(ErrInternal, "record %s was not prepared for deletion", xref))
	return false
}

// present reports whether a line is still in the document: its record is
// not deleted and the line hangs below it.
func (d *deleter) present(r ref) bool {
	if r.rec.Xref() != "" && d.gone[r.rec.Xref()] {
		return false
	}
	n := r.line
	for n.Parent() != nil {
		n = n.Parent()
	}
	return n == r.rec
}

// uncount forgets the pointers in a line and below it, which is leaving
// the document.
func (d *deleter) uncount(n *gedcom.Node, self bool) {
	walk(n, func(c *gedcom.Node) {
		if c == n && !self {
			return
		}
		if target := c.Pointer(); target != "" {
			if _, tracked := d.refs[target]; tracked {
				d.count[target]--
			}
		}
	})
}

// remove deletes one record (the document lets go of it in flush).
func (d *deleter) remove(xref string) {
	rec := d.x.t.doc.Record(xref)
	if rec == nil || d.gone[xref] {
		return
	}
	d.x.noteRemoval(rec)
	d.gone[xref] = true
	d.order = append(d.order, xref)
	d.uncount(rec, false)
}

// deleteRecord deletes a record, every line that points to it, and the
// NOTE and OBJE records that only it pointed to.
func (d *deleter) deleteRecord(xref string) {
	rec := d.x.t.doc.Record(xref)
	if rec == nil || d.gone[xref] || !d.tracked(xref) {
		return
	}
	owned := d.owned(rec)
	d.remove(xref)
	d.scrub(xref)
	d.drop(owned)
}

// drop deletes those of the records that nothing points to any more, in
// order: one dropped may have been the last to point to a later one.
func (d *deleter) drop(xrefs []string) {
	for _, target := range xrefs {
		if d.tracked(target) && d.count[target] == 0 {
			d.remove(target)
		}
	}
}

// scrub removes every line that points to target from the records (not
// HEAD, not TRLR) that are still there, record by record in file order.
func (d *deleter) scrub(target string) {
	var rec *gedcom.Node
	var hits []*gedcom.Node
	cut := func() {
		if len(hits) == 0 {
			return
		}
		d.x.edit(rec.Xref())
		byParent := map[*gedcom.Node][]*gedcom.Node{}
		var parents []*gedcom.Node
		for _, h := range hits {
			parent := h.Parent()
			if byParent[parent] == nil {
				parents = append(parents, parent)
			}
			byParent[parent] = append(byParent[parent], h)
		}
		for _, parent := range parents {
			removeNodes(parent, byParent[parent])
		}
		hits = hits[:0]
	}
	removing := map[*gedcom.Node]bool{}
	for _, r := range d.refs[target] {
		if r.rec.Xref() == "" || r.rec.Xref() == target || r.line.Tag() == tagUID || !d.present(r) {
			continue
		}
		if r.rec != rec {
			cut()
			rec = r.rec
		}
		// A line below one that goes anyway goes with it.
		inside := false
		for a := r.line.Parent(); a != nil && !inside; a = a.Parent() {
			inside = removing[a]
		}
		if inside {
			continue
		}
		removing[r.line] = true
		hits = append(hits, r.line)
		d.uncount(r.line, true)
	}
	cut()
}

// cleanup deletes a family that no longer relates anybody to anybody (see
// tx.cleanup).
func (d *deleter) cleanup(famID string) {
	fam := d.x.t.doc.Record(famID)
	if fam == nil || d.gone[famID] {
		return
	}
	partners, children := members(fam)
	if len(partners)+len(children) >= 2 {
		return
	}
	d.deleteRecord(famID)
}

// flush takes the deleted records out of the document, in one pass.
func (d *deleter) flush() {
	d.x.detachAll(d.order)
	d.order = nil
}

// --- the operations ------------------------------------------------------------

// AddPerson creates a person who is not related to anybody yet ("Start with
// yourself"). ChangeSet.Person is the new id.
func (t *Tree) AddPerson(f Facts) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	w, err := t.resolve(NewPerson(f), "")
	if err != nil {
		return ChangeSet{}, err
	}
	x := t.begin("add-person")
	x.person = x.materialize(&w)
	return x.finish()
}

// EditPerson changes a person's own facts. Fields that are nil, or that
// already have the value given, are not touched.
func (t *Tree) EditPerson(id string, f Facts) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(id)
	if err != nil {
		return ChangeSet{}, err
	}
	c, err := checkFacts(p.rec, f)
	if err != nil {
		return ChangeSet{}, err
	}
	x := t.begin("edit-person")
	x.person = id
	rec := x.edit(id)
	sex := sexOf(rec)
	x.applyFacts(rec, c, false)
	if sexOf(rec) != sex {
		// The slots of the person's families were chosen by the sex the
		// record had then.
		for _, fam := range p.fams {
			x.normalizeSlots(fam)
		}
	}
	return x.finish()
}

// ParentOptions refine AddParent.
type ParentOptions struct {
	// Family names which of the child's parent families gets the parent.
	// "" means the one that is displayed: the first.
	Family string `json:"family,omitempty"`
}

// AddParent gives a child a father or a mother.
//
// If the child has a parent family, the parent fills its free slot, and so
// becomes the parent of the child's siblings in that family too; with both
// slots taken the answer is ErrFull. If the child has none, a family is
// created (or, for an existing person who already is a single parent, that
// family is used).
//
// One case is folded: when the parent is an existing person who already has
// a family together with the child's other parent, the children move into
// that family instead of a second family being made for the same couple.
func (t *Tree) AddParent(childID string, role ParentRole, parent Target, opt ParentOptions) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	hint, defSex := tagHUSB, SexMale
	switch role {
	case Father:
	case Mother:
		hint, defSex = tagWIFE, SexFemale
	default:
		return ChangeSet{}, errf(ErrInvalid, "unknown parent role %q", role)
	}
	child, err := t.mustPerson(childID)
	if err != nil {
		return ChangeSet{}, err
	}
	w, err := t.resolve(parent, defSex)
	if err != nil {
		return ChangeSet{}, err
	}
	if w.id == childID {
		return ChangeSet{}, errf(ErrCycle, "%s cannot be their own parent", childID)
	}
	famID := opt.Family
	if famID == "" && len(child.famc) > 0 {
		famID = child.famc[0]
	}

	if famID == "" {
		// No parent family yet.
		reuse := ""
		if !w.isNew {
			if at, bad := t.wouldCycle([]string{w.id}, []string{childID}); bad {
				return ChangeSet{}, errf(ErrCycle, "%s is a descendant of %s (via %s)", w.id, childID, at)
			}
			reuse = t.soleFamily(t.people[w.id], w.id, false)
		}
		x := t.begin("add-parent")
		pid := x.materialize(&w)
		if reuse == "" {
			reuse = x.newFamily()
			tag, _ := freeTag(nil, w.sex, hint)
			x.linkPartner(reuse, pid, tag)
		}
		x.linkChild(reuse, childID)
		x.person, x.family = pid, reuse
		return x.finish()
	}

	fam, err := t.mustFamily(famID)
	if err != nil {
		return ChangeSet{}, err
	}
	if !fam.hasChild(childID) {
		return ChangeSet{}, errf(ErrNotLinked, "%s is not a child of family %s", childID, famID)
	}
	tag, free := freeTag(fam.partners, w.sex, hint)
	if !w.isNew && fam.hasPartner(w.id) {
		return ChangeSet{}, errf(ErrAlreadyLinked, "%s already is a parent in family %s", w.id, famID)
	}
	if !free {
		return ChangeSet{}, errf(ErrFull, "family %s", famID)
	}
	merge := ""
	if !w.isNew {
		if at, bad := t.wouldCycle([]string{w.id}, fam.children); bad {
			return ChangeSet{}, errf(ErrCycle, "%s is %s or a descendant", w.id, at)
		}
		if len(fam.partners) == 1 {
			other := fam.partners[0].id
			if op := t.people[other]; op != nil {
				if shared := t.sharedFamily(op, other, w.id); shared != "" && shared != famID {
					merge = shared
				}
			}
		}
	}
	x := t.begin("add-parent")
	pid := x.materialize(&w)
	x.person, x.family = pid, famID
	if merge == "" {
		x.linkPartner(famID, pid, tag)
		return x.finish()
	}
	// The couple already has a family: the children go there.
	x.family = merge
	into := t.families[merge]
	for _, kid := range fam.children {
		x.moveChild(kid, famID, merge, into.hasChild(kid))
	}
	x.cleanup(famID)
	return x.finish()
}

// moveChild moves a child from one family to another. The FAMC line keeps
// its place and what hangs below it (PEDI); if the child already is in the
// target family the old link is simply removed.
func (x *tx) moveChild(childID, from, to string, already bool) {
	if already {
		x.unlink(from, childID)
		return
	}
	oldFam, c, ok := x.editBoth(from, childID)
	if !ok {
		return
	}
	removeLinks(oldFam, childID, tagCHIL)
	moved := false
	var extra []*gedcom.Node
	for _, line := range c.ChildrenWithTag(tagFAMC) {
		if line.Pointer() != from {
			continue
		}
		if moved {
			extra = append(extra, line)
			continue
		}
		x.fault(line.SetPointer(to))
		moved = true
	}
	if len(extra) > 0 {
		removeNodes(c, extra)
	}
	newFam := x.edit(to)
	if newFam == nil {
		x.fault(errf(ErrInternal, "family %s must exist", to))
		return
	}
	newFam.Insert(x.childPos(newFam, c), x.pointer(tagCHIL, childID))
	if !moved {
		insertRanked(c, x.pointer(tagFAMC, to), indiRank)
	}
}

// SpouseOptions refine AddSpouse.
type SpouseOptions struct {
	// Family is the answer "yes" to "also the parent of X, Y?": a family
	// in which the person is the only partner, which the spouse joins. ""
	// means a family of their own for the couple.
	Family string `json:"family,omitempty"`
}

// AddSpouse gives a person a spouse or partner.
//
// The couple gets a new family, unless opt.Family names the person's
// single-parent family, in which case the spouse takes its free slot and so
// becomes the other parent of its children. (A family in which the person
// is alone and which has no children is always reused: there is nobody to
// ask about.) Two people who already are partners are refused with
// ErrAlreadyLinked.
func (t *Tree) AddSpouse(personID string, spouse Target, opt SpouseOptions) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(personID)
	if err != nil {
		return ChangeSet{}, err
	}
	w, err := t.resolve(spouse, "")
	if err != nil {
		return ChangeSet{}, err
	}
	if w.id == personID {
		return ChangeSet{}, errf(ErrCycle, "%s cannot be their own spouse", personID)
	}
	if !w.isNew && t.sharedFamily(p, personID, w.id) != "" {
		return ChangeSet{}, errf(ErrAlreadyLinked, "%s and %s already are partners", personID, w.id)
	}
	famID := opt.Family
	if famID == "" {
		famID = t.soleFamily(p, personID, true)
	}
	if famID == "" {
		x := t.begin("add-spouse")
		sid := x.materialize(&w)
		famID = x.newFamily()
		ta, tb := pairTags(sexOf(p.rec), w.sex)
		x.linkPartner(famID, personID, ta)
		x.linkPartner(famID, sid, tb)
		x.person, x.family = sid, famID
		return x.finish()
	}
	fam, err := t.mustFamily(famID)
	if err != nil {
		return ChangeSet{}, err
	}
	if !fam.hasPartner(personID) {
		return ChangeSet{}, errf(ErrNotLinked, "%s is not a partner in family %s", personID, famID)
	}
	tag, free := freeTag(fam.partners, w.sex, "")
	if !free {
		return ChangeSet{}, errf(ErrFull, "family %s", famID)
	}
	if !w.isNew {
		if at, bad := t.wouldCycle([]string{w.id}, fam.children); bad {
			return ChangeSet{}, errf(ErrCycle, "%s is %s or a descendant", w.id, at)
		}
	}
	x := t.begin("add-spouse")
	sid := x.materialize(&w)
	x.linkPartner(famID, sid, tag)
	x.person, x.family = sid, famID
	return x.finish()
}

// ChildOptions say which family a child is added to. At most one field is
// set.
type ChildOptions struct {
	// Family: this family of the parent.
	Family string `json:"family,omitempty"`
	// OtherParent: the family the parent has with this person; one is
	// created if they have none yet.
	OtherParent string `json:"otherParent,omitempty"`
	// Unknown: the other parent is not known. The parent's single-parent
	// family is used, or one is created.
	Unknown bool `json:"unknown,omitempty"`
}

// AddChild gives a person a child.
//
// Without options: a parent with no family gets a single-parent family; a
// parent with one family gets the child there (the user interface shows
// "other parent: Mária (change)"); with two or more the answer is ErrChoose
// and the caller asks which partner is meant, then calls again with
// opt.Family, opt.OtherParent or opt.Unknown.
func (t *Tree) AddChild(parentID string, child Target, opt ChildOptions) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(parentID)
	if err != nil {
		return ChangeSet{}, err
	}
	w, err := t.resolve(child, "")
	if err != nil {
		return ChangeSet{}, err
	}
	if w.id == parentID {
		return ChangeSet{}, errf(ErrCycle, "%s cannot be their own child", parentID)
	}
	set := 0
	for _, on := range []bool{opt.Family != "", opt.OtherParent != "", opt.Unknown} {
		if on {
			set++
		}
	}
	if set > 1 {
		return ChangeSet{}, errf(ErrInvalid, "choose one of family, other parent or unknown")
	}

	famID, other := "", ""
	switch {
	case opt.Family != "":
		fam, err := t.mustFamily(opt.Family)
		if err != nil {
			return ChangeSet{}, err
		}
		if !fam.hasPartner(parentID) {
			return ChangeSet{}, errf(ErrNotLinked, "%s is not a partner in family %s", parentID, opt.Family)
		}
		famID = opt.Family
	case opt.OtherParent != "":
		if _, err := t.mustPerson(opt.OtherParent); err != nil {
			return ChangeSet{}, err
		}
		if opt.OtherParent == parentID {
			return ChangeSet{}, errf(ErrInvalid, "the other parent is the same person")
		}
		if opt.OtherParent == w.id {
			return ChangeSet{}, errf(ErrCycle, "%s cannot be their own child", w.id)
		}
		famID = t.sharedFamily(p, parentID, opt.OtherParent)
		if famID == "" {
			other = opt.OtherParent
		}
	case opt.Unknown:
		famID = t.soleFamily(p, parentID, false)
	default:
		var own []string
		seen := map[string]bool{}
		for _, fid := range p.fams {
			if !seen[fid] {
				seen[fid] = true
				own = append(own, fid)
			}
		}
		switch len(own) {
		case 0:
		case 1:
			famID = own[0]
		default:
			return ChangeSet{}, errf(ErrChoose, "%s has %d families", parentID, len(own))
		}
	}

	parents := []string{parentID}
	if famID != "" {
		fam := t.families[famID]
		if !w.isNew && fam.hasChild(w.id) {
			return ChangeSet{}, errf(ErrAlreadyLinked, "%s already is a child of family %s", w.id, famID)
		}
		parents = fam.partnerIDs()
	} else if other != "" {
		parents = append(parents, other)
	}
	if !w.isNew {
		if at, bad := t.wouldCycle(parents, []string{w.id}); bad {
			return ChangeSet{}, errf(ErrCycle, "%s is an ancestor of %s", w.id, at)
		}
	}

	x := t.begin("add-child")
	cid := x.materialize(&w)
	if famID == "" {
		famID = x.newFamily()
		if other != "" {
			ta, tb := pairTags(sexOf(p.rec), sexOf(t.people[other].rec))
			x.linkPartner(famID, parentID, ta)
			x.linkPartner(famID, other, tb)
		} else {
			tag, _ := freeTag(nil, sexOf(p.rec), "")
			x.linkPartner(famID, parentID, tag)
		}
	}
	x.linkChild(famID, cid)
	x.person, x.family = cid, famID
	return x.finish()
}

// AddSibling gives a person a brother or sister.
//
// The sibling joins the person's parent family (the first one, which is the
// one displayed). If the person has none, but the sibling is an existing
// person who has, the person joins that family instead. If neither has one,
// a family without parents is created with both as children. Two existing
// people who each have parents of their own are refused with
// ErrBothHaveParents: which parents are right is not for a single step to
// decide.
func (t *Tree) AddSibling(personID string, sibling Target) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(personID)
	if err != nil {
		return ChangeSet{}, err
	}
	w, err := t.resolve(sibling, "")
	if err != nil {
		return ChangeSet{}, err
	}
	if w.id == personID {
		return ChangeSet{}, errf(ErrCycle, "%s cannot be their own sibling", personID)
	}
	famID, joiner := "", "" // joiner: the existing person who is added to famID
	if len(p.famc) > 0 {
		famID = p.famc[0]
	}
	if !w.isNew {
		s := t.people[w.id]
		for _, fid := range s.famc {
			if p.hasFamc(fid) {
				return ChangeSet{}, errf(ErrAlreadyLinked, "%s and %s already are siblings in family %s", personID, w.id, fid)
			}
		}
		switch {
		case famID != "" && len(s.famc) > 0:
			return ChangeSet{}, errf(ErrBothHaveParents, "%s and %s", personID, w.id)
		case famID != "":
			joiner = w.id
		case len(s.famc) > 0:
			famID, joiner = s.famc[0], personID
		}
	}
	if famID != "" {
		fam, err := t.mustFamily(famID)
		if err != nil {
			return ChangeSet{}, err
		}
		if joiner != "" {
			if at, bad := t.wouldCycle(fam.partnerIDs(), []string{joiner}); bad {
				return ChangeSet{}, errf(ErrCycle, "%s is an ancestor of %s", joiner, at)
			}
		}
	}

	x := t.begin("add-sibling")
	sid := x.materialize(&w)
	switch {
	case famID == "":
		famID = x.newFamily()
		x.linkChild(famID, personID)
		x.linkChild(famID, sid)
	case joiner == personID:
		x.linkChild(famID, personID)
	default:
		x.linkChild(famID, sid)
	}
	x.person, x.family = sid, famID
	return x.finish()
}

// RemoveFromFamily removes a relationship without deleting anybody: the
// person leaves the family, as a partner ("is not the spouse, not the parent
// of these children") or as a child ("is not a child of these parents").
// Both sides of the link go together.
//
// A family that relates nobody to anybody afterwards (a single partner
// without children, a single child without parents) is deleted; a group of
// two or more children without parents stays, they are still siblings.
func (t *Tree) RemoveFromFamily(familyID, personID string) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	fam, err := t.mustFamily(familyID)
	if err != nil {
		return ChangeSet{}, err
	}
	if _, err := t.mustPerson(personID); err != nil {
		return ChangeSet{}, err
	}
	if !fam.hasPartner(personID) && !fam.hasChild(personID) {
		return ChangeSet{}, errf(ErrNotLinked, "%s is not in family %s", personID, familyID)
	}
	x := t.begin("remove-relationship")
	x.person, x.family = personID, familyID
	x.unlink(familyID, personID)
	x.cleanup(familyID)
	return x.finish()
}

// DeletePerson removes a person from the tree: the record, the person's
// place in every family, and every other line that points to them. Families
// left without meaning are deleted as in RemoveFromFamily; sibling groups
// stay. NOTE and OBJE records that only this person used go too.
// ChangeSet.ReleasedMedia lists the photos nobody references any more.
func (t *Tree) DeletePerson(id string) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(id)
	if err != nil {
		return ChangeSet{}, err
	}
	var fams []string
	seen := map[string]bool{}
	for _, fid := range append(append([]string(nil), p.fams...), p.famc...) {
		if !seen[fid] && t.families[fid] != nil {
			seen[fid] = true
			fams = append(fams, fid)
		}
	}
	x := t.begin("delete-person")
	x.person = id
	d := x.deleter(append([]string{id}, fams...)...)
	d.deleteRecord(id)
	for _, fid := range fams {
		d.cleanup(fid)
	}
	d.flush()
	return x.finish()
}

// SetMarriage records whether and when the partners of a family married.
// married false removes the marriage; true with the zero Date writes
// "1 MARR Y" (married, date unknown); a date writes it under MARR.
func (t *Tree) SetMarriage(familyID string, married bool, date Date) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	fam, err := t.mustFamily(familyID)
	if err != nil {
		return ChangeSet{}, err
	}
	g, err := date.gedcomDate()
	if err != nil {
		return ChangeSet{}, err
	}
	cur := eventDate(fam.rec, tagMARR)
	if g.IsVerbatim() {
		if !cur.IsVerbatim() || cur.Verbatim != g.Verbatim {
			return ChangeSet{}, errf(ErrInvalid, "a date must be given as year, month and day")
		}
		g = cur
	}
	if !married && !g.IsZero() {
		return ChangeSet{}, errf(ErrInvalid, "a marriage date needs a marriage")
	}
	x := t.begin("set-marriage")
	x.family = familyID
	rec := x.edit(familyID)
	ev := rec.Child(tagMARR)
	switch {
	case !married:
		rec.RemoveAll(tagMARR)
	default:
		if ev == nil {
			ev = gedcom.NewNode(tagMARR)
			insertRanked(rec, ev, famRank)
		}
		if !g.IsVerbatim() {
			setEventDate(ev, &g)
		}
		switch {
		case ev.Len() == 0 && ev.Value() == "":
			ev.SetText("Y", gedcom.FieldLine)
		case ev.Len() > 0 && !g.IsZero() && ev.Value() == "Y":
			ev.SetText("", gedcom.FieldLine)
		}
	}
	return x.finish()
}
