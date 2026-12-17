package tree

import (
	"strings"
	"time"

	"familytree/internal/gedcom"
)

// Tags the model reads and writes.
const (
	tagINDI = "INDI"
	tagFAM  = "FAM"
	tagNOTE = "NOTE"
	tagOBJE = "OBJE"

	tagFAMC = "FAMC"
	tagFAMS = "FAMS"
	tagHUSB = "HUSB"
	tagWIFE = "WIFE"
	tagCHIL = "CHIL"

	tagNAME = "NAME"
	tagSEX  = "SEX"
	tagBIRT = "BIRT"
	tagDEAT = "DEAT"
	tagBURI = "BURI"
	tagCREM = "CREM"
	tagCHR  = "CHR"
	tagBAPM = "BAPM"
	tagMARR = "MARR"
	tagDATE = "DATE"
	tagPLAC = "PLAC"
	tagTYPE = "TYPE"
	tagFILE = "FILE"
	tagFORM = "FORM"
	tagUID  = "_UID"
	tagPRIM = "_PRIM"
)

// Sex values of the view-model and of the operations.
const (
	SexMale    = "M"
	SexFemale  = "F"
	SexUnknown = "U"
)

// person is the index entry of an INDI record. The links are the level-1
// FAMC and FAMS lines as they stand in the record, in file order.
type person struct {
	rec  *gedcom.Node
	famc []string
	fams []string
	uid  string
	// famcSet and famsSet hold famc and fams for a constant-time lookup once
	// a list is long (see newIDSet); nil for the usual short lists.
	famcSet, famsSet idSet
}

func (p *person) hasFamc(fid string) bool { return p.famcSet.has(p.famc, fid) }
func (p *person) hasFams(fid string) bool { return p.famsSet.has(p.fams, fid) }

// partnerLine is one HUSB or WIFE line of a family.
type partnerLine struct {
	tag string
	id  string
}

// family is the index entry of a FAM record.
type family struct {
	rec      *gedcom.Node
	partners []partnerLine // HUSB and WIFE lines in file order
	children []string      // CHIL lines in file order
	// childSet and partnerSet are children and the partners' ids for a
	// constant-time lookup once a family is large (see newIDSet). Without
	// them, checking every member of a family of n children against it
	// takes n² steps: an imported file with one family of 50,000 children
	// kept the server's CPU busy for minutes.
	childSet, partnerSet idSet
}

// slots returns the two partner positions of the view-model: the HUSB line
// first, the WIFE line second, "" for an empty one. A family that another
// program wrote with two lines of the same tag fills the free position with
// the second of them.
func (f *family) slots() [2]string {
	var s [2]string
	var extra []string
	for _, p := range f.partners {
		switch {
		case p.tag == tagHUSB && s[0] == "":
			s[0] = p.id
		case p.tag == tagWIFE && s[1] == "":
			s[1] = p.id
		default:
			extra = append(extra, p.id)
		}
	}
	for _, id := range extra {
		switch {
		case s[0] == "":
			s[0] = id
		case s[1] == "":
			s[1] = id
		}
	}
	return s
}

func (f *family) partnerIDs() []string {
	out := make([]string, 0, len(f.partners))
	for _, p := range f.partners {
		out = append(out, p.id)
	}
	return out
}

func (f *family) hasPartner(id string) bool {
	if f.partnerSet != nil {
		return f.partnerSet.has(nil, id)
	}
	for _, p := range f.partners {
		if p.id == id {
			return true
		}
	}
	return false
}

func (f *family) hasChild(id string) bool { return f.childSet.has(f.children, id) }

// addChild notes a CHIL line that a transaction has just added to the
// record, without reading the whole record again (Repair adds many to one
// family). The order of children may differ from the file's until the
// transaction's sync reads the record.
func (f *family) addChild(id string) {
	f.children = append(f.children, id)
	if f.childSet != nil {
		f.childSet[id] = struct{}{}
	} else {
		f.childSet = newIDSet(f.children)
	}
}

// idSet is a set of ids. A nil set stands for "look in the list": lists
// up to setFrom long are searched, longer ones get a set.
type idSet map[string]struct{}

const setFrom = 16

// newIDSet returns a set of the ids, or nil when the list is short.
func newIDSet(ids []string) idSet {
	if len(ids) <= setFrom {
		return nil
	}
	s := make(idSet, len(ids))
	for _, id := range ids {
		s[id] = struct{}{}
	}
	return s
}

// has reports whether id is in the set, or, for a nil set, in list.
func (s idSet) has(list []string, id string) bool {
	if s == nil {
		return contains(list, id)
	}
	_, ok := s[id]
	return ok
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Tree is a family tree in memory. See the package documentation.
type Tree struct {
	doc      *gedcom.Document
	people   map[string]*person
	families map[string]*family
	uids     map[string]string   // _UID value -> id of the first person that has it
	media    map[string]int      // media id -> number of records that mention it
	recMedia map[string][]string // xref -> media ids mentioned in that record

	counters Counters
	rev      int64
	problems []Problem // the result of the last whole-tree validation
	readOnly bool
	// repairWork is how many steps the loop checks of the last Repair
	// took (see repairWorkPerRecord); tests read it.
	repairWork int

	newUID func() string
	now    func() time.Time
}

// Options are what Load needs besides the document.
type Options struct {
	// Counters are the persisted xref counters (see Counters). Load raises
	// them to the highest numbers the document uses, never lowers them.
	Counters Counters
	// Rev is the revision the tree starts at. Every transaction that
	// changes something adds one. Zero means 1.
	Rev int64
	// UID returns a new _UID value; nil means a random UUID. Tests set it.
	UID func() string
	// Now is the clock for the "born more than 110 years ago" rule; nil
	// means time.Now.
	Now func() time.Time
}

// New returns an empty tree: a document with HEAD and TRLR only.
func New(opt Options) *Tree {
	return Load(gedcom.New(), opt)
}

// Load builds a Tree over doc, which the tree owns from then on. It indexes
// the records, raises the counters and validates the whole tree. It never
// fails: a document with broken links gives a read-only tree whose Problems
// say what is wrong.
func Load(doc *gedcom.Document, opt Options) *Tree {
	t := &Tree{
		doc:      doc,
		people:   map[string]*person{},
		families: map[string]*family{},
		uids:     map[string]string{},
		media:    map[string]int{},
		recMedia: map[string][]string{},
		counters: Counters{},
		rev:      opt.Rev,
		newUID:   opt.UID,
		now:      opt.Now,
	}
	if t.rev <= 0 {
		t.rev = 1
	}
	if t.newUID == nil {
		t.newUID = randomUID
	}
	if t.now == nil {
		t.now = time.Now
	}
	for _, rec := range doc.Records() {
		t.indexRecord(rec)
	}
	for prefix, n := range opt.Counters {
		if n > t.counters[prefix] {
			t.counters[prefix] = n
		}
	}
	for prefix, n := range doc.XrefNumbers() {
		if n > t.counters[prefix] {
			t.counters[prefix] = n
		}
	}
	t.revalidate()
	return t
}

// revalidate runs the whole-tree validation and decides whether the tree
// may be edited.
func (t *Tree) revalidate() {
	t.problems = t.Validate()
	t.readOnly = false
	for _, p := range t.problems {
		if p.Severity == SeverityError {
			t.readOnly = true
			break
		}
	}
}

// Problems returns what the last whole-tree validation found (at Load and
// after Repair).
func (t *Tree) Problems() []Problem {
	out := make([]Problem, len(t.problems))
	copy(out, t.problems)
	return out
}

// Writable reports whether operations are accepted. It is false when the
// last validation found a problem of severity "error": the application then
// shows the tree read-only and asks for an administrator.
func (t *Tree) Writable() bool { return !t.readOnly }

// Rev returns the revision: a number that grows by one with every
// transaction that changed the tree.
func (t *Tree) Rev() int64 { return t.rev }

// Document returns the underlying document, for saving (Serialize) and for
// gedcom.Document.RegenerateHead. Records must not be edited through it:
// the tree's index would no longer match.
func (t *Tree) Document() *gedcom.Document { return t.doc }

// Serialize returns the tree as GEDCOM text, the content of tree.ged.
func (t *Tree) Serialize() []byte { return t.doc.Serialize() }

// RecordText returns the exact text of one record, as a ChangeSet holds it.
func (t *Tree) RecordText(xref string) (string, bool) {
	rec := t.doc.Record(xref)
	if rec == nil {
		return "", false
	}
	return rec.String(), true
}

// Size returns the number of people and families.
func (t *Tree) Size() (people, families int) { return len(t.people), len(t.families) }

// HasPerson reports whether id is a person in the tree.
func (t *Tree) HasPerson(id string) bool { return t.people[id] != nil }

// HasFamily reports whether id is a family in the tree.
func (t *Tree) HasFamily(id string) bool { return t.families[id] != nil }

// PersonIDs returns the ids of all people in file order.
func (t *Tree) PersonIDs() []string { return t.idsOf(tagINDI) }

// FamilyIDs returns the ids of all families in file order.
func (t *Tree) FamilyIDs() []string { return t.idsOf(tagFAM) }

func (t *Tree) idsOf(tag string) []string {
	var out []string
	for _, rec := range t.doc.Records() {
		if rec.Tag() == tag && rec.Xref() != "" {
			out = append(out, rec.Xref())
		}
	}
	return out
}

// missingUIDs is the number of people without a _UID line.
func (t *Tree) missingUIDs() int {
	n := 0
	for _, p := range t.people {
		if p.uid == "" {
			n++
		}
	}
	return n
}

// PersonByUID returns the id of the person whose _UID line has the value.
// Accounts are linked to people this way.
func (t *Tree) PersonByUID(uid string) (string, bool) {
	id, ok := t.uids[uid]
	return id, ok
}

// indexRecord (re)reads the links, the _UID and the media ids of one record.
func (t *Tree) indexRecord(rec *gedcom.Node) {
	id := rec.Xref()
	if id == "" {
		return
	}
	oldUID := ""
	if old := t.people[id]; old != nil {
		oldUID = old.uid
	}
	delete(t.people, id)
	delete(t.families, id)
	t.dropMedia(id)

	newUID := ""
	switch rec.Tag() {
	case tagINDI:
		p := &person{rec: rec}
		for _, c := range rec.Children() {
			switch c.Tag() {
			case tagFAMC:
				if x := c.Pointer(); x != "" {
					p.famc = append(p.famc, x)
				}
			case tagFAMS:
				if x := c.Pointer(); x != "" {
					p.fams = append(p.fams, x)
				}
			case tagUID:
				if p.uid == "" {
					p.uid = strings.TrimSpace(c.Text())
				}
			}
		}
		p.famcSet, p.famsSet = newIDSet(p.famc), newIDSet(p.fams)
		t.people[id] = p
		newUID = p.uid
	case tagFAM:
		f := &family{rec: rec}
		for _, c := range rec.Children() {
			switch c.Tag() {
			case tagHUSB, tagWIFE:
				if x := c.Pointer(); x != "" {
					f.partners = append(f.partners, partnerLine{tag: c.Tag(), id: x})
				}
			case tagCHIL:
				if x := c.Pointer(); x != "" {
					f.children = append(f.children, x)
				}
			}
		}
		f.childSet = newIDSet(f.children)
		if len(f.partners) > setFrom {
			f.partnerSet = newIDSet(f.partnerIDs())
		}
		t.families[id] = f
	}
	if oldUID != newUID {
		t.dropUID(oldUID, id)
	}
	if newUID != "" {
		if _, taken := t.uids[newUID]; !taken {
			t.uids[newUID] = id
		}
	}
	if ids := mediaIn(rec); len(ids) > 0 {
		t.recMedia[id] = ids
		for _, m := range ids {
			t.media[m]++
		}
	}
}

// unindex forgets a record that left the document.
func (t *Tree) unindex(xref string) {
	if p := t.people[xref]; p != nil {
		delete(t.people, xref)
		t.dropUID(p.uid, xref)
	}
	delete(t.families, xref)
	t.dropMedia(xref)
}

func (t *Tree) dropMedia(xref string) {
	for _, m := range t.recMedia[xref] {
		if t.media[m]--; t.media[m] <= 0 {
			delete(t.media, m)
		}
	}
	delete(t.recMedia, xref)
}

// dropUID takes holder out of the _UID index. If an imported file gave the
// same value to somebody else too, the first of them in file order takes
// over.
func (t *Tree) dropUID(uid, holder string) {
	if uid == "" || t.uids[uid] != holder {
		return
	}
	delete(t.uids, uid)
	for _, id := range t.PersonIDs() {
		if id != holder && t.people[id] != nil && t.people[id].uid == uid {
			t.uids[uid] = id
			return
		}
	}
}

// walk calls fn for n and every line below it, without recursion.
func walk(n *gedcom.Node, fn func(n *gedcom.Node)) {
	stack := []*gedcom.Node{n}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		fn(cur)
		kids := cur.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, kids[i])
		}
	}
}

// sexOf returns M, F or U for an INDI record.
func sexOf(rec *gedcom.Node) string {
	c := rec.Child(tagSEX)
	if c == nil {
		return SexUnknown
	}
	return normSex(c.Text())
}

func normSex(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return SexUnknown
	}
	switch v[0] {
	case 'M', 'm':
		return SexMale
	case 'F', 'f':
		return SexFemale
	}
	return SexUnknown
}
