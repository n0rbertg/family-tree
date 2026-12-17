package tree

import (
	"fmt"

	"familytree/internal/gedcom"
)

// Repair codes.
const (
	// A person without _UID got one.
	RepairUIDAdded = "uid-added"
	// A person whose _UID another person had first got a new one.
	RepairUIDRenewed = "uid-renewed"
	// A family link that pointed to nothing was removed.
	RepairDanglingRemoved = "dangling-link-removed"
	// A link that stood twice in a record was removed once.
	RepairDuplicateRemoved = "duplicate-link-removed"
	// A third (fourth, ...) partner of a family was taken out of it.
	RepairPartnerRemoved = "extra-partner-removed"
	// A link written on one side only got its other side.
	RepairLinkCompleted = "link-completed"
	// A link written on one side only that could not be completed (the
	// family is full, or it would make somebody their own ancestor) was
	// removed.
	RepairOneSidedRemoved = "one-sided-link-removed"
)

// Repair is one kind of fix Tree.Repair made, with how often and where.
type Repair struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
	// Records are the first few records concerned.
	Records []string `json:"records"`
	Detail  string   `json:"detail"`
}

func (r Repair) String() string { return r.Detail }

type repairLog struct {
	order []string
	by    map[string]*Repair
}

func (l *repairLog) add(code string, records ...string) {
	if l.by == nil {
		l.by = map[string]*Repair{}
	}
	r := l.by[code]
	if r == nil {
		r = &Repair{Code: code}
		l.by[code] = r
		l.order = append(l.order, code)
	}
	r.Count++
	for _, id := range records {
		if len(r.Records) < 10 && !contains(r.Records, id) {
			r.Records = append(r.Records, id)
		}
	}
}

func (l *repairLog) list() []Repair {
	out := make([]Repair, 0, len(l.order))
	for _, code := range l.order {
		r := *l.by[code]
		n := r.Count
		switch code {
		case RepairUIDAdded:
			r.Detail = fmt.Sprintf("%d people got a permanent identifier (_UID).", n)
		case RepairUIDRenewed:
			r.Detail = fmt.Sprintf("%d people shared an identifier (_UID) with somebody else and got a new one.", n)
		case RepairDanglingRemoved:
			r.Detail = fmt.Sprintf("%d family links pointed to a person or family that is not in the file and were removed.", n)
		case RepairDuplicateRemoved:
			r.Detail = fmt.Sprintf("%d family links were written twice; the second was removed.", n)
		case RepairPartnerRemoved:
			r.Detail = fmt.Sprintf("%d partners were taken out of families that had more than two.", n)
		case RepairLinkCompleted:
			r.Detail = fmt.Sprintf("%d family links were written on one side only; the other side was added.", n)
		case RepairOneSidedRemoved:
			r.Detail = fmt.Sprintf("%d family links were written on one side only and could not be completed; they were removed.", n)
		}
		out = append(out, r)
	}
	return out
}

// removeNodes takes the lines out of rec in one pass (one at a time would
// cost a pass over the record each: thousands of lines in one record).
func removeNodes(rec *gedcom.Node, drop []*gedcom.Node) {
	if len(drop) == 1 {
		rec.Remove(drop[0])
		return
	}
	set := make(map[*gedcom.Node]bool, len(drop))
	for _, c := range drop {
		set[c] = true
	}
	rec.RemoveFunc(func(c *gedcom.Node) bool { return set[c] })
}

// removeLinksTo removes the lines directly below rec with the tag that
// point to one of the targets, in one pass.
func removeLinksTo(rec *gedcom.Node, targets map[string]bool, tag string) {
	rec.RemoveFunc(func(c *gedcom.Node) bool { return c.Tag() == tag && targets[c.Pointer()] })
}

// linkAdds collects the FAMS and FAMC lines Repair adds to people, to
// write them into each record in one go.
type linkAdds struct {
	order []string
	lines map[string][]*gedcom.Node
}

// add notes a line for the person; the record counts as touched now.
func (l *linkAdds) add(x *tx, id string, line *gedcom.Node) {
	x.edit(id)
	if l.lines == nil {
		l.lines = map[string][]*gedcom.Node{}
	}
	if _, ok := l.lines[id]; !ok {
		l.order = append(l.order, id)
	}
	l.lines[id] = append(l.lines[id], line)
}

// write puts the lines where insertRanked one by one would have put them:
// the FAMC lines in their order behind the last line of their rank (or
// before the first of a higher one), then the FAMS lines the same way.
// Lines of one rank inserted one by one land one behind the other, and a
// FAMC and a FAMS line end up in the same places whichever goes first, so
// two blocks are the same as the lines one at a time.
func (l *linkAdds) write(x *tx) {
	for _, id := range l.order {
		rec := x.edit(id)
		lines := l.lines[id]
		if len(lines) <= setFrom {
			for _, line := range lines {
				insertRanked(rec, line, indiRank)
			}
			continue
		}
		for _, tag := range []string{tagFAMC, tagFAMS} {
			var block []*gedcom.Node
			for _, line := range lines {
				if line.Tag() == tag {
					block = append(block, line)
				}
			}
			if len(block) > 0 {
				rec.InsertAll(rankedPos(rec, tag, indiRank), block)
			}
		}
	}
}

// linkComps are the strongly connected components of the links (see
// cycles), worked out once, when first needed, for the FAMC checks of
// Repair. Those ask whether a person is an ancestor of a partner of a
// family the person names with FAMC, that is whether the two are in one
// loop. From then on Repair only takes FAMC lines away and adds partners
// whom the components already count (from the FAMS lines), so a person and
// a partner in different components are never in one loop: thousands of
// people with a one-sided FAMC to the family of somebody with thousands of
// ancestors cost one pass, not one search of the ancestors each.
type linkComps struct {
	done bool
	num  map[string]int
	comp []int
}

// related reports whether the person and one of the parents may be in one
// loop.
func (c *linkComps) related(t *Tree, id string, parents []string) bool {
	if !c.done {
		_, c.num, c.comp, _ = t.components()
		c.done = true
	}
	i, ok := c.num[id]
	if !ok || c.comp[i] < 0 {
		return true // not counted: ask wouldCycle
	}
	for _, p := range parents {
		if p == id {
			return true
		}
		if j, ok := c.num[p]; ok && c.comp[j] == c.comp[i] {
			return true
		}
	}
	return false
}

// relatedFamily reports whether the person and the family may be in one
// loop: making the person a partner of the family (the link from the
// family to the person is counted in the components, from the person's
// FAMS line) closes a loop only through a child of the family who is the
// person or an ancestor of them, and then the two are in one component.
func (c *linkComps) relatedFamily(t *Tree, id, fid string) bool {
	if !c.done {
		_, c.num, c.comp, _ = t.components()
		c.done = true
	}
	i, ok1 := c.num[id]
	j, ok2 := c.num[fid]
	if !ok1 || !ok2 || c.comp[i] < 0 || c.comp[j] < 0 {
		return true // not counted: search
	}
	return c.comp[i] == c.comp[j]
}

// childAmong reports whether one of the family's children is among the
// ancestors. It looks through the shorter of the two and counts every
// look in Repair's budget, all of them up front so that the budget left
// afterwards does not depend on the order a map is walked in; when the
// budget cannot pay for them the answer is true (the link is treated as
// one that would close a loop, and removed).
func childAmong(f *family, ancestors map[string]bool, budget *workBudget) bool {
	if len(ancestors) <= len(f.children) {
		if !budget.takeN(len(ancestors)) {
			return true
		}
		for a := range ancestors {
			if f.hasChild(a) {
				return true
			}
		}
		return false
	}
	if !budget.takeN(len(f.children)) {
		return true
	}
	for _, c := range f.children {
		if ancestors[c] {
			return true
		}
	}
	return false
}

// repairWork is how many steps the loop checks of one Repair may take in
// all (a step: a person visited, one FAMC line of theirs followed, or one
// look for a child among a person's ancestors; a family has at most two
// partners by then): perRecord for every person and family of the tree,
// and a floor for small trees. A file that names thousands of one-sided
// links which each close a loop through the same ancestors made every
// check search them all again (minutes for one import). The budget keeps
// Repair linear in the size of the file. Only a link whose two ends are
// in one loop of the links as written (both sides counted, see linkComps)
// is searched at all, so a file without such loops, however large and
// deep, uses none of it. Once it is spent, a one-sided link that still
// needs a check is removed (RepairOneSidedRemoved) instead of completed:
// removing a one-sided link never makes a loop, so the tree is valid
// either way, and only a file whose links run round loops loses links.
const (
	repairWorkPerRecord = 16
	repairWorkFloor     = 1 << 16
)

// workBudget counts the steps of the loop checks of Repair.
type workBudget struct {
	left int
	used int
}

func newRepairBudget(t *Tree) *workBudget {
	return &workBudget{left: repairWorkFloor + repairWorkPerRecord*(len(t.people)+len(t.families))}
}

// take counts one step; false when the budget is spent.
func (b *workBudget) take() bool {
	if b.left <= 0 {
		return false
	}
	b.left--
	b.used++
	return true
}

// takeN counts n steps at once; when fewer are left it spends the rest
// and answers false.
func (b *workBudget) takeN(n int) bool {
	if n > b.left {
		b.used += b.left
		b.left = 0
		return false
	}
	b.left -= n
	b.used += n
	return true
}

func (b *workBudget) spent() bool { return b.left <= 0 }

// reachMemo answers wouldCycle(starts, []string{target}) for one target
// many times over while the links do not change: the people whose
// ancestors were searched in vain are not searched again, and the ones
// found to lead to the target lead there next time too. One person with
// thousands of one-sided FAMC lines made Repair search the same ancestors
// thousands of times.
type reachMemo struct {
	t            *Tree
	target       string
	clean, dirty map[string]bool
	budget       *workBudget
}

// from reports whether the target is one of starts or an ancestor of one.
// When Repair's budget is spent before that is known, the answer is true:
// the link is treated as one that would close a loop.
func (r *reachMemo) from(starts []string) bool {
	if r.budget.spent() {
		return true
	}
	type item struct{ id, via string }
	seen := map[string]bool{}
	via := map[string]string{}
	var stack []item
	for _, s := range starts {
		stack = append(stack, item{id: s})
	}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[cur.id] || r.clean[cur.id] {
			continue
		}
		if !r.budget.take() {
			return true // nothing learnt is kept: clean is only for a whole search
		}
		seen[cur.id] = true
		via[cur.id] = cur.via
		if cur.id == r.target || r.dirty[cur.id] {
			// Everybody on the way here leads to the target.
			for id := cur.id; id != ""; id = via[id] {
				r.dirty[id] = true
			}
			return true
		}
		p := r.t.people[cur.id]
		if p == nil {
			continue
		}
		for _, fid := range p.famc {
			if !r.budget.take() {
				return true
			}
			f := r.t.families[fid]
			if f == nil {
				continue
			}
			for _, pl := range f.partners {
				if !seen[pl.id] && !r.clean[pl.id] {
					stack = append(stack, item{id: pl.id, via: cur.id})
				}
			}
		}
	}
	// Everybody searched has no way to the target.
	for id := range seen {
		r.clean[id] = true
	}
	return false
}

// ancestorsOrSelf returns the person and everybody wouldCycle reaches
// going upwards from them; ok is false when the budget ran out first.
func (t *Tree) ancestorsOrSelf(id string, budget *workBudget) (ancestors map[string]bool, ok bool) {
	seen := map[string]bool{}
	queue := []string{id}
	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[cur] {
			continue
		}
		if !budget.take() {
			return nil, false
		}
		seen[cur] = true
		p := t.people[cur]
		if p == nil {
			continue
		}
		for _, fid := range p.famc {
			if !budget.take() {
				return nil, false
			}
			f := t.families[fid]
			if f == nil {
				continue
			}
			for _, pl := range f.partners {
				if !seen[pl.id] {
					queue = append(queue, pl.id)
				}
			}
		}
	}
	return seen, true
}

// reindex refreshes the index for some of the touched records.
func (x *tx) reindex(ids ...string) {
	for _, id := range ids {
		if rec := x.t.doc.Record(id); rec != nil {
			x.t.indexRecord(rec)
		}
	}
}

// Repair fixes what can be fixed without guessing, in one transaction. It
// is the explicit, reported step of an import (and the administrator's tool
// for a tree that failed validation); nothing else in this package rewrites
// records on its own.
//
//   - Family links that point to nothing are removed, duplicates too.
//   - A family keeps its first two partners.
//   - A link written on one side only gets its other side. The FAM record
//     is believed first; a FAMS or FAMC line the family does not confirm is
//     added to the family when there is room and no loop, else removed.
//   - Every person gets a _UID, and a _UID used twice is renewed for the
//     later person.
//
// People who are their own ancestors are not repaired: which link is wrong
// is not for a program to decide. After Repair the tree is validated again;
// Problems and Writable tell what is left.
func (t *Tree) Repair() (ChangeSet, []Repair, error) {
	var log repairLog
	x := t.begin("repair")
	x.lenient = true
	x.births = map[*gedcom.Node]gedcom.Date{}

	// 1. Lines that point to nothing, duplicates, partners beyond two.
	for _, id := range t.PersonIDs() {
		rec := t.doc.Record(id)
		var drop []*gedcom.Node
		seen := map[string]bool{}
		for _, c := range rec.Children() {
			if c.Tag() != tagFAMC && c.Tag() != tagFAMS {
				continue
			}
			fid := c.Pointer()
			key := c.Tag() + " " + fid
			switch {
			case fid == "" || t.families[fid] == nil:
				drop = append(drop, c)
				log.add(RepairDanglingRemoved, id)
			case seen[key]:
				drop = append(drop, c)
				log.add(RepairDuplicateRemoved, id)
			}
			seen[key] = true
		}
		if len(drop) > 0 {
			x.edit(id)
			removeNodes(rec, drop)
		}
	}
	for _, id := range t.FamilyIDs() {
		rec := t.doc.Record(id)
		var drop []*gedcom.Node
		seenP, seenC := map[string]bool{}, map[string]bool{}
		partners := 0
		for _, c := range rec.Children() {
			tag := c.Tag()
			if tag != tagHUSB && tag != tagWIFE && tag != tagCHIL {
				continue
			}
			pid := c.Pointer()
			switch {
			case pid == "" || t.people[pid] == nil:
				drop = append(drop, c)
				log.add(RepairDanglingRemoved, id)
			case tag == tagCHIL && seenC[pid], tag != tagCHIL && seenP[pid]:
				drop = append(drop, c)
				log.add(RepairDuplicateRemoved, id)
			case tag == tagCHIL:
				seenC[pid] = true
			default:
				seenP[pid] = true
				if partners++; partners > 2 {
					drop = append(drop, c)
					log.add(RepairPartnerRemoved, id, pid)
				}
			}
		}
		if len(drop) > 0 {
			x.edit(id)
			removeNodes(rec, drop)
		}
	}
	x.sync()

	// 2. One-sided links. First what the families say. The lines a person
	// gets this way are written into the record in one go (one person may
	// be named by thousands of families).
	var links linkAdds
	for _, fid := range t.FamilyIDs() {
		f := t.families[fid]
		for _, pl := range f.partners {
			if p := t.people[pl.id]; p != nil && !p.hasFams(fid) {
				links.add(x, pl.id, x.pointer(tagFAMS, fid))
				log.add(RepairLinkCompleted, pl.id, fid)
			}
		}
		for _, c := range f.children {
			if p := t.people[c]; p != nil && !p.hasFamc(fid) {
				links.add(x, c, x.pointer(tagFAMC, fid))
				log.add(RepairLinkCompleted, c, fid)
			}
		}
	}
	links.write(x)
	x.sync()
	// ...then what only the people say. The CHIL lines a family gets this
	// way are written into its record in one go (flush): one family may get
	// thousands, and placing each one by one costs a pass over the record.
	adds := map[string][]string{}
	var addOrder []string
	flush := func(fid string) {
		ids := adds[fid]
		if len(ids) == 0 {
			return
		}
		delete(adds, fid)
		fam := x.edit(fid)
		if len(ids) <= setFrom {
			for _, id := range ids {
				fam.Insert(x.childPos(fam, x.t.doc.Record(id)), x.pointer(tagCHIL, id))
			}
			return
		}
		// Many: behind the family's last child, in file order of the
		// people, without the birth order a single new child gets.
		pos := rankedPos(fam, tagCHIL, famRank)
		for i, id := range ids {
			fam.Insert(pos+i, x.pointer(tagCHIL, id))
		}
	}
	var comps linkComps
	budget := newRepairBudget(t)
	// A person may have thousands of one-sided links: the lines that go are
	// taken out of the record in one pass after each loop, and the person's
	// ancestors are looked up once. Neither changes what the loops see: the
	// loop checks go upwards (FAMC) and stop at the person.
	for _, id := range t.PersonIDs() {
		p := t.people[id]
		var ancestors map[string]bool
		known := true // ancestors were found within the budget
		drop := map[string]bool{}
		for _, fid := range append([]string(nil), p.fams...) {
			f := t.families[fid]
			if f == nil || f.hasPartner(id) {
				continue
			}
			tag, free := freeTag(f.partners, sexOf(p.rec), "")
			// A loop needs a child of the family among the person's
			// ancestors (or the person), and then the person and the
			// family are in one component of the links: only then is
			// there anything to search.
			if free && len(f.children) > 0 && comps.relatedFamily(t, id, fid) {
				if known && ancestors == nil {
					ancestors, known = t.ancestorsOrSelf(id, budget)
				}
				free = known && !childAmong(f, ancestors, budget)
			}
			if free {
				flush(fid) // reindex below reads the record
				insertRanked(x.edit(fid), x.pointer(tag, id), famRank)
				log.add(RepairLinkCompleted, id, fid)
				x.reindex(fid) // at most twice per family: it has room for two
			} else {
				x.edit(id)
				drop[fid] = true
				log.add(RepairOneSidedRemoved, id, fid)
			}
		}
		if len(drop) > 0 {
			removeLinksTo(x.edit(id), drop, tagFAMS)
			x.reindex(id)
		}
		p = t.people[id]
		drop = map[string]bool{}
		var reach *reachMemo
		for _, fid := range append([]string(nil), p.famc...) {
			f := t.families[fid]
			if f == nil || f.hasChild(id) {
				continue
			}
			loop := false
			if parents := f.partnerIDs(); comps.related(t, id, parents) {
				if reach == nil {
					reach = &reachMemo{t: t, target: id, clean: map[string]bool{}, dirty: map[string]bool{}, budget: budget}
				}
				loop = reach.from(parents)
			}
			if !loop {
				if _, ok := adds[fid]; !ok {
					addOrder = append(addOrder, fid)
				}
				adds[fid] = append(adds[fid], id)
				log.add(RepairLinkCompleted, id, fid)
				// The index learns of the child now (the later checks of
				// this loop need it); the record in flush.
				f.addChild(id)
			} else {
				x.edit(id)
				drop[fid] = true
				log.add(RepairOneSidedRemoved, id, fid)
			}
		}
		if len(drop) > 0 {
			removeLinksTo(x.edit(id), drop, tagFAMC)
			x.reindex(id)
		}
	}
	for _, fid := range addOrder {
		flush(fid)
	}
	x.sync()

	// 3. A _UID for everybody, each one once.
	taken := map[string]bool{}
	fresh := func() string {
		for tries := 0; tries < 16; tries++ {
			if uid := t.newUID(); uid != "" && !taken[uid] && t.uids[uid] == "" {
				return uid
			}
		}
		x.fault(errf(ErrInternal, "no unique _UID"))
		return ""
	}
	for _, id := range t.PersonIDs() {
		p := t.people[id]
		switch {
		case p.uid == "":
			uid := fresh()
			insertRanked(x.edit(id), gedcom.NewText(tagUID, uid, gedcom.FieldLine), indiRank)
			taken[uid] = true
			log.add(RepairUIDAdded, id)
		case taken[p.uid]:
			uid := fresh()
			if line := x.edit(id).Child(tagUID); line != nil {
				line.SetText(uid, gedcom.FieldLine)
			}
			taken[uid] = true
			log.add(RepairUIDRenewed, id)
		default:
			taken[p.uid] = true
		}
	}

	t.repairWork = budget.used
	cs, err := x.finish()
	if err != nil {
		return ChangeSet{}, nil, err
	}
	t.revalidate()
	return cs, log.list(), nil
}
