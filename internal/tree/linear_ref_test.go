package tree

// Reference copies of the code before the quadratic paths were taken out of
// deleting records, removing and ordering photos, Repair and the loop
// search, and a differential test: on random (often broken) trees the
// rewritten code must give exactly the same records, change sets, repair
// reports and problems as these.

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"sort"
	"strings"
	"testing"

	"familytree/internal/gedcom"
)

func refRemoveLinks(rec *gedcom.Node, target string, tags ...string) {
	for _, c := range rec.Children() {
		if c.Pointer() != target {
			continue
		}
		for _, tag := range tags {
			if c.Tag() == tag {
				rec.Remove(c)
				break
			}
		}
	}
}

func refScrub(x *tx, target string) {
	for _, rec := range x.t.doc.Records() {
		if rec.Xref() == "" || rec.Xref() == target {
			continue
		}
		var hits []*gedcom.Node
		walk(rec, func(c *gedcom.Node) {
			if c != rec && c.Tag() != tagUID && c.Pointer() == target {
				hits = append(hits, c)
			}
		})
		if len(hits) == 0 {
			continue
		}
		x.edit(rec.Xref())
		for _, h := range hits {
			if parent := h.Parent(); parent != nil {
				parent.Remove(h)
			}
		}
	}
}

func refDeleteRecord(x *tx, xref string) {
	rec := x.t.doc.Record(xref)
	if rec == nil {
		return
	}
	var owned []string
	walk(rec, func(c *gedcom.Node) {
		if target := c.Pointer(); target != "" && c != rec && (c.Tag() == tagNOTE || c.Tag() == tagOBJE) {
			if isRecord(x.t.doc, target, c.Tag()) && !contains(owned, target) {
				owned = append(owned, target)
			}
		}
	})
	x.remove(xref)
	refScrub(x, xref)
	for _, target := range owned {
		if x.t.pointersTo(target, 1) == 0 {
			x.remove(target)
		}
	}
}

func refCleanup(x *tx, famID string) {
	fam := x.t.doc.Record(famID)
	if fam == nil {
		return
	}
	partners, children := members(fam)
	if len(partners)+len(children) >= 2 {
		return
	}
	refDeleteRecord(x, famID)
}

func refDeletePerson(t *Tree, id string) (ChangeSet, error) {
	p, err := t.mustPerson(id)
	if err != nil {
		return ChangeSet{}, err
	}
	var fams []string
	for _, fid := range append(append([]string(nil), p.fams...), p.famc...) {
		if !contains(fams, fid) && t.families[fid] != nil {
			fams = append(fams, fid)
		}
	}
	x := t.begin("delete-person")
	x.person = id
	refDeleteRecord(x, id)
	for _, fid := range fams {
		refCleanup(x, fid)
	}
	return x.finish()
}

func refRemovePhoto(t *Tree, personID, id string) (ChangeSet, error) {
	p, err := t.mustPerson(personID)
	if err != nil {
		return ChangeSet{}, err
	}
	found := false
	for _, r := range t.photoRefs(p.rec) {
		found = found || r.id == id
	}
	if !found {
		return ChangeSet{}, errf(ErrNotLinked, "%s has no such photo", personID)
	}
	x := t.begin("remove-photo")
	x.person = personID
	rec := x.edit(personID)
	var records []string
	for _, line := range rec.ChildrenWithTag(tagOBJE) {
		target := line.Pointer()
		switch {
		case target == "" && firstMedia(line) == id:
			rec.Remove(line)
		case target != "":
			if obje := t.doc.Record(target); obje != nil && obje.Tag() == tagOBJE && firstMedia(obje) == id {
				rec.Remove(line)
				if !contains(records, target) {
					records = append(records, target)
				}
			}
		}
	}
	for _, target := range records {
		if t.pointersTo(target, 1) == 0 {
			x.remove(target)
		}
	}
	if rest := t.photoRefs(rec); len(rest) > 0 {
		marked := false
		for _, r := range rest {
			marked = marked || r.prim
		}
		if !marked {
			setPrim(rest[0].line, true)
		}
	}
	return x.finish()
}

func refOrderPhotos(t *Tree, personID string, ids []string) (ChangeSet, error) {
	x := t.begin("order-photos")
	x.person = personID
	rec := x.edit(personID)
	refs := t.photoRefs(rec)
	lines := map[string]*gedcom.Node{}
	positions := make([]int, 0, len(refs))
	for _, r := range refs {
		lines[r.id] = r.line
		positions = append(positions, rec.Index(r.line))
	}
	sort.Ints(positions)
	for i := len(refs) - 1; i >= 0; i-- {
		rec.Remove(refs[i].line)
	}
	for i, id := range ids {
		rec.Insert(positions[i], lines[id])
	}
	for i, id := range ids {
		setPrim(lines[id], i == 0)
	}
	return x.finish()
}

func refCycles(t *Tree) [][]string {
	people := t.PersonIDs()
	fams := t.FamilyIDs()
	num := make(map[string]int, len(people)+len(fams))
	for i, id := range people {
		num[id] = i
	}
	for i, id := range fams {
		num[id] = len(people) + i
	}
	n := len(people) + len(fams)
	adj := make([][]int, n)
	edge := func(from, to string) {
		a, ok1 := num[from]
		b, ok2 := num[to]
		if ok1 && ok2 {
			adj[a] = append(adj[a], b)
		}
	}
	for _, id := range people {
		p := t.people[id]
		for _, f := range p.famc {
			if t.families[f] != nil {
				edge(id, f)
			}
		}
		for _, f := range p.fams {
			if t.families[f] != nil {
				edge(f, id)
			}
		}
	}
	for _, id := range fams {
		f := t.families[id]
		for _, c := range f.children {
			if t.people[c] != nil {
				edge(c, id)
			}
		}
		for _, p := range f.partners {
			if t.people[p.id] != nil {
				edge(id, p.id)
			}
		}
	}
	const unvisited = -1
	index := make([]int, n)
	low := make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = unvisited
	}
	type frame struct{ v, next int }
	var (
		counter int
		stack   []int
		out     [][]string
	)
	for root := 0; root < len(people); root++ {
		if index[root] != unvisited {
			continue
		}
		call := []frame{{v: root}}
		index[root], low[root] = counter, counter
		counter++
		stack = append(stack, root)
		onStack[root] = true
		for len(call) > 0 {
			fr := &call[len(call)-1]
			v := fr.v
			if fr.next < len(adj[v]) {
				w := adj[v][fr.next]
				fr.next++
				switch {
				case index[w] == unvisited:
					index[w], low[w] = counter, counter
					counter++
					stack = append(stack, w)
					onStack[w] = true
					call = append(call, frame{v: w})
				case onStack[w] && index[w] < low[v]:
					low[v] = index[w]
				}
				continue
			}
			call = call[:len(call)-1]
			if len(call) > 0 {
				if parent := call[len(call)-1].v; low[v] < low[parent] {
					low[parent] = low[v]
				}
			}
			if low[v] != index[v] {
				continue
			}
			var members []string
			size := 0
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				size++
				if w < len(people) {
					members = append(members, people[w])
				}
				if w == v {
					break
				}
			}
			if size > 1 && len(members) > 0 {
				sort.Slice(members, func(i, j int) bool { return num[members[i]] < num[members[j]] })
				out = append(out, members)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return num[out[i][0]] < num[out[j][0]] })
	return out
}

func refRepair(t *Tree) (ChangeSet, []Repair, error) {
	var log repairLog
	x := t.begin("repair")
	x.lenient = true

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

	// 2. One-sided links. First what the families say...
	for _, fid := range t.FamilyIDs() {
		f := t.families[fid]
		for _, pl := range f.partners {
			if p := t.people[pl.id]; p != nil && !p.hasFams(fid) {
				insertRanked(x.edit(pl.id), x.pointer(tagFAMS, fid), indiRank)
				log.add(RepairLinkCompleted, pl.id, fid)
			}
		}
		for _, c := range f.children {
			if p := t.people[c]; p != nil && !p.hasFamc(fid) {
				insertRanked(x.edit(c), x.pointer(tagFAMC, fid), indiRank)
				log.add(RepairLinkCompleted, c, fid)
			}
		}
	}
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
	for _, id := range t.PersonIDs() {
		p := t.people[id]
		for _, fid := range append([]string(nil), p.fams...) {
			f := t.families[fid]
			if f == nil || f.hasPartner(id) {
				continue
			}
			tag, free := freeTag(f.partners, sexOf(p.rec), "")
			if free {
				_, loop := t.wouldCycle([]string{id}, f.children)
				free = !loop
			}
			if free {
				flush(fid) // reindex below reads the record
				insertRanked(x.edit(fid), x.pointer(tag, id), famRank)
				log.add(RepairLinkCompleted, id, fid)
				x.reindex(fid) // at most twice per family: it has room for two
			} else {
				refRemoveLinks(x.edit(id), fid, tagFAMS)
				log.add(RepairOneSidedRemoved, id, fid)
				x.reindex(id)
			}
		}
		p = t.people[id]
		for _, fid := range append([]string(nil), p.famc...) {
			f := t.families[fid]
			if f == nil || f.hasChild(id) {
				continue
			}
			if _, loop := t.wouldCycle(f.partnerIDs(), []string{id}); !loop {
				if _, ok := adds[fid]; !ok {
					addOrder = append(addOrder, fid)
				}
				adds[fid] = append(adds[fid], id)
				log.add(RepairLinkCompleted, id, fid)
				// The index learns of the child now (the later checks of
				// this loop need it); the record in flush.
				f.addChild(id)
			} else {
				refRemoveLinks(x.edit(id), fid, tagFAMC)
				log.add(RepairOneSidedRemoved, id, fid)
				x.reindex(id)
			}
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

	cs, err := x.finish()
	if err != nil {
		return ChangeSet{}, nil, err
	}
	t.revalidate()
	return cs, log.list(), nil
}

// tangledTree writes a random GEDCOM file of people, families, NOTE and
// OBJE records whose links are often broken: one-sided, doubled, dangling,
// in loops, with a person named by many families. The names are invented.
func tangledTree(r *rand.Rand) string {
	nP, nF, nN, nO := 4+r.IntN(30), 2+r.IntN(25), r.IntN(6), r.IntN(8)
	photos := []string{strings.Repeat("a1", 32), strings.Repeat("b2", 32), strings.Repeat("c3", 32)}
	person := func() string { return fmt.Sprintf("I%d", 1+r.IntN(nP+1)) } // sometimes one too many: dangling
	family := func() string { return fmt.Sprintf("F%d", 1+r.IntN(nF+1)) }
	note := func() string { return fmt.Sprintf("N%d", 1+r.IntN(nN+1)) }
	obje := func() string { return fmt.Sprintf("O%d", 1+r.IntN(nO+1)) }
	hub := r.IntN(3) == 0
	if hub {
		nF += 25 // more families than lines a record takes one by one (setFrom)
	}
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n")
	if r.IntN(3) == 0 {
		b.WriteString("1 NOTE @N1@\n")
	}
	for i := 1; i <= nP; i++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Gyula%d /Kardos/\n", i, i)
		if r.IntN(3) > 0 {
			fmt.Fprintf(&b, "1 SEX %s\n", []string{"M", "F", "U"}[r.IntN(3)])
		}
		if r.IntN(2) == 0 {
			fmt.Fprintf(&b, "1 BIRT\n2 DATE %d\n", 1900+r.IntN(5))
		}
		for range r.IntN(3) {
			fmt.Fprintf(&b, "1 NOTE @%s@\n", note())
		}
		for range r.IntN(4) {
			fmt.Fprintf(&b, "1 OBJE @%s@\n", obje())
		}
		if r.IntN(3) == 0 {
			fmt.Fprintf(&b, "1 OBJE\n2 FILE media/%s.jpg\n", photos[r.IntN(len(photos))])
		}
		if r.IntN(4) == 0 {
			fmt.Fprintf(&b, "1 ASSO @%s@\n2 RELA Keresztszülő\n", person())
			if r.IntN(2) == 0 {
				fmt.Fprintf(&b, "2 NOTE @%s@\n2 ASSO @%s@\n", note(), person())
			}
		}
		links := r.IntN(4)
		if hub && i == 1 {
			links = 40
		}
		for range links {
			fmt.Fprintf(&b, "1 %s @%s@\n", []string{"FAMC", "FAMS"}[r.IntN(2)], family())
		}
		if r.IntN(4) > 0 {
			fmt.Fprintf(&b, "1 _UID %d\n", r.IntN(nP))
		}
	}
	for i := 1; i <= nF; i++ {
		fmt.Fprintf(&b, "0 @F%d@ FAM\n", i)
		for range r.IntN(4) {
			fmt.Fprintf(&b, "1 %s @%s@\n", []string{"HUSB", "WIFE"}[r.IntN(2)], person())
		}
		for range r.IntN(5) {
			fmt.Fprintf(&b, "1 CHIL @%s@\n", person())
		}
		if hub && r.IntN(4) > 0 {
			fmt.Fprintf(&b, "1 %s @I1@\n", []string{"HUSB", "CHIL"}[r.IntN(2)])
		}
		if r.IntN(3) == 0 {
			fmt.Fprintf(&b, "1 NOTE @%s@\n", note())
		}
		if r.IntN(3) == 0 {
			fmt.Fprintf(&b, "1 OBJE @%s@\n", obje())
		}
	}
	for i := 1; i <= nN; i++ {
		fmt.Fprintf(&b, "0 @N%d@ NOTE Megjegyzés %d\n", i, i)
		if r.IntN(3) == 0 {
			fmt.Fprintf(&b, "1 NOTE @%s@\n", note())
		}
	}
	for i := 1; i <= nO; i++ {
		fmt.Fprintf(&b, "0 @O%d@ OBJE\n1 FILE media/%s.jpg\n", i, photos[r.IntN(len(photos))])
		if r.IntN(3) == 0 {
			fmt.Fprintf(&b, "1 NOTE @%s@\n", note())
		}
		if r.IntN(4) == 0 {
			fmt.Fprintf(&b, "1 OBJE @%s@\n", obje())
		}
	}
	b.WriteString("0 TRLR\n")
	return b.String()
}

// twin loads the same text twice, with the same _UIDs to give out. Both
// accept changes even when the tree has problems (loops Repair leaves).
func twin(t *testing.T, text string) (*Tree, *Tree) {
	t.Helper()
	load := func() *Tree {
		doc, err := gedcom.Parse([]byte(text))
		if err != nil {
			t.Fatalf("does not parse: %v\n%s", err, text)
		}
		tr := Load(doc, testOptions())
		tr.readOnly = false
		return tr
	}
	return load(), load()
}

// same fails unless both results and both trees are the same.
func same(t *testing.T, what string, a, b *Tree, csA, csB ChangeSet, errA, errB error) bool {
	t.Helper()
	switch {
	case fmt.Sprint(errA) != fmt.Sprint(errB):
		t.Errorf("%s: error %v, the reference %v", what, errA, errB)
	case !reflect.DeepEqual(csA, csB):
		t.Errorf("%s: change set\n%+v\nthe reference\n%+v", what, csA, csB)
	case string(a.Serialize()) != string(b.Serialize()):
		t.Errorf("%s: tree\n%s\nthe reference\n%s", what, a.Serialize(), b.Serialize())
	case !reflect.DeepEqual(a.Problems(), b.Problems()):
		t.Errorf("%s: problems %v, the reference %v", what, a.Problems(), b.Problems())
	case vmJSON(t, a.ViewModel()) != vmJSON(t, b.ViewModel()):
		t.Errorf("%s: view model differs", what)
	default:
		return true
	}
	return false
}

// TestLinearRewritesMatchTheReference: the rewritten operations do exactly
// what the old ones did, on many random trees.
func TestLinearRewritesMatchTheReference(t *testing.T) {
	seeds := 250
	if testing.Short() {
		seeds = 40
	}
	var nWritable, nDeletes, nPhotos, nOrders, nHub, nRemoved int
	defer func() {
		t.Logf("writable %d, deletes %d, photo removals %d, orders %d, hub repairs %d, one-sided removed %d", nWritable, nDeletes, nPhotos, nOrders, nHub, nRemoved)
	}()
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(seed), 7))
		text := tangledTree(r)
		a, b := twin(t, text)
		if got, want := a.cycles(), refCycles(b); !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: cycles %v, the reference %v", seed, got, want)
		}
		csA, logA, errA := a.Repair()
		csB, logB, errB := refRepair(b)
		if !same(t, fmt.Sprintf("seed %d: repair", seed), a, b, csA, csB, errA, errB) {
			t.Fatalf("input:\n%s", text)
		}
		for _, l := range logA {
			if l.Code == RepairOneSidedRemoved {
				nRemoved++
			}
			if l.Code == RepairLinkCompleted && l.Count > 16 {
				nHub++
			}
		}
		if !reflect.DeepEqual(logA, logB) {
			t.Fatalf("seed %d: repair report %v, the reference %v", seed, logA, logB)
		}
		if got, want := a.cycles(), refCycles(b); !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: cycles after repair %v, the reference %v", seed, got, want)
		}
		if a.Writable() {
			nWritable++
		}
		repaired := string(a.Serialize())
		for _, id := range a.PersonIDs() {
			a, b := twin(t, repaired)
			nDeletes++
			csA, errA := a.DeletePerson(id)
			csB, errB := refDeletePerson(b, id)
			if !same(t, fmt.Sprintf("seed %d: delete %s", seed, id), a, b, csA, csB, errA, errB) {
				t.Fatalf("input:\n%s", repaired)
			}
			if errA == nil {
				// Taking it back must work the same, too.
				ra, errA := a.Revert(csA)
				rb, errB := b.Revert(csB)
				if !same(t, fmt.Sprintf("seed %d: revert delete %s", seed, id), a, b, ra, rb, errA, errB) {
					t.Fatalf("input:\n%s", repaired)
				}
			}
			a, b = twin(t, repaired)
			var ids []string
			for _, p := range a.photosOf(a.people[id].rec) {
				ids = append(ids, p.ID)
			}
			for _, photo := range ids {
				a, b := twin(t, repaired)
				nPhotos++
				csA, errA := a.RemovePhoto(id, photo)
				csB, errB := refRemovePhoto(b, id, photo)
				if !same(t, fmt.Sprintf("seed %d: remove photo %s of %s", seed, photo[:4], id), a, b, csA, csB, errA, errB) {
					t.Fatalf("input:\n%s", repaired)
				}
			}
			if len(ids) > 1 {
				rev := make([]string, len(ids))
				for i, p := range ids {
					rev[len(ids)-1-i] = p
				}
				nOrders++
				csA, errA := a.OrderPhotos(id, rev)
				csB, errB := refOrderPhotos(b, id, rev)
				if !same(t, fmt.Sprintf("seed %d: order photos of %s", seed, id), a, b, csA, csB, errA, errB) {
					t.Fatalf("input:\n%s", repaired)
				}
			}
		}
	}
}

// TestDeletionsAnswerLikeTheScan: the index RevertBy reads the journal into
// finds the same entry, and the same record, as checkTargetsLocked's scan.
func TestDeletionsAnswerLikeTheScan(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 9))
	xref := func() string { return fmt.Sprintf("N%d", r.IntN(8)) }
	for round := range 300 {
		var entries []Entry
		for seq := int64(1); seq <= int64(1+r.IntN(30)); seq++ {
			e := Entry{Seq: seq, Kind: KindChange}
			switch r.IntN(10) {
			case 0:
				e.Bulk = true
			case 1:
				e.Bulk, e.Kind = true, KindImport
			default:
				for range r.IntN(4) {
					rc := RecordChange{Xref: xref(), Before: "x"}
					if r.IntN(2) == 0 {
						rc.After = "y"
					}
					e.Records = append(e.Records, rc)
				}
			}
			entries = append(entries, e)
		}
		d := deletions{built: true, del: map[string][]delAt{}}
		for i := range entries {
			d.add(&entries[i])
		}
		for range 10 {
			seq := int64(r.IntN(len(entries) + 1))
			missing := map[string]string{}
			for range 1 + r.IntN(3) {
				missing[xref()] = "I1"
			}
			// The scan, as checkTargetsLocked's look does it.
			wantGone, wantFound, bulk := "", false, false
			for _, later := range entries {
				if later.Seq <= seq {
					continue
				}
				if later.Bulk && !later.replacesTree() {
					wantFound, bulk = true, true
					break
				}
				for _, rc := range later.Records {
					if _, ok := missing[rc.Xref]; ok && rc.After == "" {
						wantGone, wantFound = rc.Xref, true
						break
					}
				}
				if wantFound {
					break
				}
			}
			gone, found := d.first(seq, missing)
			_, isMissing := missing[gone]
			if found != wantFound || (found && !bulk && gone != wantGone) || (found && bulk && !isMissing) {
				t.Fatalf("round %d, after %d, missing %v: got %q %v, the scan %q %v", round, seq, missing, gone, found, wantGone, wantFound)
			}
		}
	}
}
