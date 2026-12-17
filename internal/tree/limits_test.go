package tree

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"familytree/internal/gedcom"
)

// photoID is the id manyPhotos gives its photo number i.
func photoID(i int) string {
	sum := sha256.Sum256([]byte(fmt.Sprint(i)))
	return hex.EncodeToString(sum[:])
}

// A person with so many photos that the list of the photos their deletion
// sets free is longer than the store takes for one journal line (4 MiB:
// about 63,000 photos) could not be deleted: the change was too large for
// its records, the bulk entry still carried the list, the journal refused
// it, the answer was 500. The bulk entry now leaves the list out too.
func TestDeletePersonWithMorePhotosThanAJournalLine(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	const n = 70_000
	e := newEnv(t)
	e.load("admin", "sok-kep.ged", manyPhotos(n))
	// Two of them are really there, as uploads would have left them.
	for _, i := range []int{0, n - 1} {
		if err := e.st.WriteFile(mediaFile(photoID(i)), []byte("\xff\xd8\xff\xe0 kép")); err != nil {
			t.Fatal(err)
		}
	}
	before := e.disk(TreeFile)
	res, err := e.svc.Apply("admin", e.svc.Rev(), deletePerson("I1"))
	if err != nil {
		t.Fatalf("delete a person with %d photos: %v", n, err)
	}
	lines := e.lines()
	last := lines[len(lines)-1]
	if last.Seq != res.Seq || !last.Bulk || last.Records != nil || last.ReleasedMedia != nil || last.Snapshot == "" {
		t.Fatalf("the entry: seq %d bulk %v, %d records, %d released, snapshot %q",
			last.Seq, last.Bulk, len(last.Records), len(last.ReleasedMedia), last.Snapshot)
	}
	if size := entrySize(&last); size > maxEntryBytes {
		t.Errorf("the journal line has %d bytes", size)
	}
	for _, i := range []int{0, n - 1} {
		if e.has(mediaFile(photoID(i))) || !e.has(trashedFile(photoID(i))) {
			t.Errorf("photo %d did not go to the trash", i)
		}
	}
	if _, err := e.svc.Undo("admin", 0); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo of the bulk deletion: %v", err)
	}
	e = e.reopen()
	e.consistent()
	// The way back is the snapshot taken before it, photos included.
	if _, err := e.svc.Restore("admin", last.Snapshot); err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) != before {
		t.Error("the snapshot is not the tree before the deletion")
	}
	for _, i := range []int{0, n - 1} {
		if !e.has(mediaFile(photoID(i))) {
			t.Errorf("photo %d did not come back from the trash", i)
		}
	}
}

// Undo is not offered for a change whose journal entry (every record it
// changed, as it was before and after) is over 1 MiB: in practice an edit
// of a person whose own record is over about half a megabyte (some 6,000
// photos, or an imported note of that size). Such a change is journalled
// without its records, with a forced snapshot ("bulk") of the tree before
// it, and only restoring that snapshot takes it back. docs/API.md and
// docs/OPERATIONS.md say so; this pins the limit at the real size.
func TestUndoNotOfferedForAChangeOverOneMiB(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	if maxEntryBytes != 1<<20 {
		t.Fatalf("maxEntryBytes is %d; the documents say 1 MiB", maxEntryBytes)
	}
	for _, tc := range []struct {
		photos int
		undo   bool
	}{
		{4_000, true},  // record about 375 kB: before and after fit in 1 MiB
		{6_000, false}, // record about 560 kB: they do not
	} {
		e := newEnv(t)
		e.load("admin", "kepek.ged", manyPhotos(tc.photos))
		before := e.disk(TreeFile)
		given := "Ferenc Gábor"
		res := e.apply("anna", edit("I1", Facts{Given: &given}))
		_, canUndo, ok, err := e.svc.LastChange("anna")
		if err != nil || !ok {
			t.Fatalf("%d photos: last change %v %v", tc.photos, ok, err)
		}
		_, fast, _ := e.svc.LatestBy("anna")
		if canUndo != tc.undo || fast != tc.undo {
			t.Errorf("%d photos: undo offered %v / %v, want %v", tc.photos, canUndo, fast, tc.undo)
		}
		lines := e.lines()
		last := lines[len(lines)-1]
		if last.Bulk == tc.undo {
			t.Errorf("%d photos: bulk %v", tc.photos, last.Bulk)
		}
		_, err = e.svc.Undo("anna", res.Seq)
		switch {
		case tc.undo && err != nil:
			t.Errorf("%d photos: undo: %v", tc.photos, err)
		case !tc.undo && !errors.Is(err, ErrNothingToUndo):
			t.Errorf("%d photos: undo of a change over 1 MiB: %v", tc.photos, err)
		case !tc.undo:
			snaps, err := e.svc.Snapshots()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, s := range snaps {
				found = found || (s.Name == last.Snapshot && s.Reason == "bulk")
			}
			if !found {
				t.Errorf("no bulk snapshot %q among %+v", last.Snapshot, snaps)
			}
			if _, err := e.svc.Restore("admin", last.Snapshot); err != nil {
				t.Fatal(err)
			}
		}
		if e.disk(TreeFile) != before {
			t.Errorf("%d photos: the edit was not taken back", tc.photos)
		}
	}
}

// The dry run of "revert everything by X" counted the reverts it had only
// imagined as older than every change (their entries had no number), so
// what one of them would do to the checks of an older change was never
// seen. The real run reads it from the journal: there the two disagreed.
// The case that shows it: a revert too large for its records (a bulk
// entry: what it deleted is not known), after which an older change of X
// whose record points to something not in the tree (I1's link to a person
// I3 that the imported file never had) is refused as a conflict by the
// real run, while the dry run reported it as reverted.
func TestRevertDryRunSeesItsOwnReverts(t *testing.T) {
	e := newEnv(t)
	e.load("admin", "keresztszulo.ged", []byte(ged(
		"0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 ASSO @I3@\n2 RELA godparent\n1 _UID u1\n"+
			"0 @I2@ INDI\n1 NAME Anna /Tóth/\n1 _UID u2\n")))
	given := "Pál Ödön"
	edited := e.apply("zoli", edit("I1", Facts{Given: &given}))
	added := e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPerson(named("Ilona", "Kis")) })
	// From here on every entry is too large for its records: the reverts
	// become bulk entries (the two changes above are journalled in full).
	old := maxEntryBytes
	maxEntryBytes = 100
	defer func() { maxEntryBytes = old }()
	plan, err := e.svc.PlanRevertBy("zoli", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.RevertByAt("admin", "zoli", time.Time{}, plan.Rev)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("reverted [%d] skipped [{%d edit-person conflict}]", added.Seq, edited.Seq)
	for name, r := range map[string]RevertReport{"dry run": plan, "real run": got} {
		if s := fmt.Sprintf("reverted %v skipped %v", r.Reverted, r.Skipped); s != want {
			t.Errorf("%s: %s, want %s", name, s, want)
		}
	}
	e.consistent()
}

// The dry run and the real run agree at every size limit of a journal
// line. The dry run once imagined its revert entries without the
// administrator, the time, the revision, the hashes and the photos the
// revert sets free, so it measured them smaller than the real entries:
// with the limit in between, the real revert became a bulk entry and the
// older change was refused, while the dry run reported it reverted. Both
// now measure the same entry the same way.
func TestRevertDryRunAgreesAtEveryEntryLimit(t *testing.T) {
	old := maxEntryBytes
	defer func() { maxEntryBytes = old }()
	for _, tc := range []struct {
		name string
		// later are the changes of zoli after the older edit
		later func(e *env)
	}{
		{"a person added", func(e *env) {
			e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPerson(named("Ilona", "Kis")) })
		}},
		{"photos added, set free by the revert", func(e *env) {
			for i := 0; i < 3; i++ {
				if err := e.st.WriteFile(mediaFile(photoID(i)), []byte("\xff\xd8\xff\xe0 kép")); err != nil {
					e.t.Fatal(err)
				}
				e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPhoto("I2", photoID(i)) })
			}
		}},
	} {
		disagree := 0
		for limit := 200; limit <= 1_600; limit += 10 {
			maxEntryBytes = old
			e := newEnv(t)
			e.load("admin", "keresztszulo.ged", []byte(ged(
				"0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 ASSO @I3@\n2 RELA godparent\n1 _UID u1\n"+
					"0 @I2@ INDI\n1 NAME Anna /Tóth/\n1 _UID u2\n")))
			given := "Pál Ödön"
			e.apply("zoli", edit("I1", Facts{Given: &given}))
			tc.later(e)
			maxEntryBytes = limit
			plan, err := e.svc.PlanRevertBy("zoli", time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := e.svc.RevertByAt("admin-with-a-long-account-id", "zoli", time.Time{}, plan.Rev)
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("reverted %v skipped %v", plan.Reverted, plan.Skipped)
			if s := fmt.Sprintf("reverted %v skipped %v", got.Reverted, got.Skipped); s != want {
				disagree++
				t.Errorf("%s, limit %d: dry run %s, real run %s", tc.name, limit, want, s)
			}
			e.consistent()
		}
		t.Logf("%s: %d disagreements", tc.name, disagree)
	}
}

// The dry run and the real run agree on a revert that the checks of
// older changes let through: the imagined entries do not refuse what the
// real ones would not.
func TestRevertDryRunAgreesWhenNothingIsInTheWay(t *testing.T) {
	e := newEnv(t)
	e.load("admin", "keresztszulo.ged", []byte(ged(
		"0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 ASSO @I3@\n2 RELA godparent\n1 _UID u1\n"+
			"0 @I2@ INDI\n1 NAME Anna /Tóth/\n1 _UID u2\n")))
	given := "Pál Ödön"
	edited := e.apply("zoli", edit("I1", Facts{Given: &given}))
	added := e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPerson(named("Ilona", "Kis")) })
	plan, err := e.svc.PlanRevertBy("zoli", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.RevertByAt("admin", "zoli", time.Time{}, plan.Rev)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("reverted [%d %d] skipped []", added.Seq, edited.Seq)
	for name, r := range map[string]RevertReport{"dry run": plan, "real run": got} {
		if s := fmt.Sprintf("reverted %v skipped %v", r.Reverted, r.Skipped); s != want {
			t.Errorf("%s: %s, want %s", name, s, want)
		}
	}
	e.consistent()
}

// hostileLoops is a file in which n people each have a one-sided FAMC line
// that would close a loop: I1 is the only partner of F1 and the child of
// n families, one of each X; each X names F1 as their parents' family,
// which F1 does not confirm. Every check searched I1's n parents again.
func hostileLoops(n int) string {
	var b strings.Builder
	b.WriteString("0 @I1@ INDI\n1 NAME Ödön /Lakatos/\n1 SEX M\n1 FAMS @F1@\n")
	for j := 2; j <= n+1; j++ {
		fmt.Fprintf(&b, "1 FAMC @F%d@\n", j)
	}
	b.WriteString("1 _UID u1\n0 @F1@ FAM\n1 HUSB @I1@\n")
	for j := 2; j <= n+1; j++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Elek /Lakatos/\n1 SEX M\n1 FAMS @F%d@\n1 FAMC @F1@\n1 _UID u%d\n", j, j, j)
		fmt.Fprintf(&b, "0 @F%d@ FAM\n1 HUSB @I%d@\n1 CHIL @I1@\n", j, j)
	}
	return ged(b.String())
}

// hostileAncestors is a file in which n people share a line of n
// ancestors and each has a one-sided FAMS line to a family of their own
// with a free place: every check gathered the same n ancestors again.
func hostileAncestors(n int) string {
	var b strings.Builder
	// The line: A(k) is the child of the family G(k) of A(k+1).
	for k := 1; k <= n; k++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Bence /Fodor/\n1 SEX M\n", k)
		if k > 1 {
			fmt.Fprintf(&b, "1 FAMS @F%d@\n", k-1)
		}
		if k < n {
			fmt.Fprintf(&b, "1 FAMC @F%d@\n", k)
		}
		fmt.Fprintf(&b, "1 _UID a%d\n", k)
		if k < n {
			fmt.Fprintf(&b, "0 @F%d@ FAM\n1 HUSB @I%d@\n1 CHIL @I%d@\n", k, k+1, k)
		}
	}
	// The family every Y is a child of: I1's own, F(n).
	fmt.Fprintf(&b, "0 @F%d@ FAM\n1 HUSB @I1@\n", n)
	for j := 1; j <= n; j++ {
		fmt.Fprintf(&b, "1 CHIL @I%d@\n", n+j)
	}
	for j := 1; j <= n; j++ {
		y, z, k := n+j, 2*n+j, n+j
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Bálint /Fodor/\n1 SEX M\n1 FAMC @F%d@\n1 FAMS @F%d@\n1 _UID y%d\n", y, n, k, j)
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Kata /Fodor/\n1 SEX F\n1 FAMC @F%d@\n1 _UID z%d\n", z, k, j)
		fmt.Fprintf(&b, "0 @F%d@ FAM\n1 CHIL @I%d@\n", k, z)
	}
	// I1 names F(n) too, as a partner.
	return ged(strings.Replace(b.String(), "0 @I1@ INDI\n1 NAME Bence /Fodor/\n1 SEX M\n",
		fmt.Sprintf("0 @I1@ INDI\n1 NAME Bence /Fodor/\n1 SEX M\n1 FAMS @F%d@\n", n), 1))
}

// hostileOwnFamily is a file of n people who are each a child of F1 and
// also name F1 as a partner, which F1, a family with n children and no
// partners, does not confirm. F1 keeps its free places, since every
// one of those links closes a loop, so every check looked at all n
// children: n squared, outside the budget.
func hostileOwnFamily(n int) string {
	var b strings.Builder
	for j := 1; j <= n; j++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Elek /Lakatos/\n1 SEX M\n1 FAMC @F1@\n1 FAMS @F1@\n1 _UID u%d\n", j, j)
	}
	b.WriteString("0 @F1@ FAM\n")
	for j := 1; j <= n; j++ {
		fmt.Fprintf(&b, "1 CHIL @I%d@\n", j)
	}
	return ged(b.String())
}

// The checks of hostileOwnFamily are linear in processor time too, not
// only in steps: the look for a child among the ancestors used to
// walk all of the family's children outside the budget, so the steps grew
// linearly while the time grew with the square. Sizes 32 times apart make
// the two far apart (32 against 1,024) whatever the load of the machine.
func TestRepairOfChildrenNamingTheirOwnFamilyIsLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	smallFile, bigFile := hostileOwnFamily(1_000), hostileOwnFamily(32_000)
	_, smallTime, _ := repairWorkOf(t, smallFile)
	_, again, _ := repairWorkOf(t, smallFile)
	smallTime = min(smallTime, again)
	work, bigTime, repairs := repairWorkOf(t, bigFile)
	t.Logf("1,000: %v; 32,000: %v, %d steps, repairs %v", smallTime, bigTime, work, repairs)
	if repairs[RepairOneSidedRemoved] != 32_000 {
		t.Errorf("repairs %v, want 32000 one-sided links removed", repairs)
	}
	if bigTime > 100*smallTime+time.Second {
		t.Errorf("32,000 took %v, 1,000 took %v: not linear", bigTime, smallTime)
	}
}

// deepPedigree is an ordinary file without loops whose families hold only
// their children: generation g+1 are the children of the couples of
// generation g, and every person names their marriage with FAMS only, as
// some programs write it. Every person's ancestors are many.
func deepPedigree(generations, width int) string {
	var b strings.Builder
	id := func(g, i int) int { return g*width + i + 1 }
	fam := func(g, i int) int { return g*width/2 + i/2 + 1 } // the couple of (g, i)
	for g := 0; g < generations; g++ {
		for i := 0; i < width; i++ {
			sex := "M"
			if i%2 == 1 {
				sex = "F"
			}
			fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Ádám /Fodor/\n1 SEX %s\n", id(g, i), sex)
			if g > 0 {
				// The child of a couple of the generation before, spread
				// so that ancestries mix.
				fmt.Fprintf(&b, "1 FAMC @F%d@\n", fam(g-1, (i*7+g)%width))
			}
			if g < generations-1 {
				fmt.Fprintf(&b, "1 FAMS @F%d@\n", fam(g, i))
			}
			fmt.Fprintf(&b, "1 _UID p%d\n", id(g, i))
		}
	}
	for g := 0; g < generations-1; g++ {
		children := map[int][]int{}
		for c := 0; c < width; c++ {
			f := fam(g, (c*7+g+1)%width)
			children[f] = append(children[f], id(g+1, c))
		}
		for i := 0; i < width; i += 2 {
			fmt.Fprintf(&b, "0 @F%d@ FAM\n", fam(g, i))
			for _, c := range children[fam(g, i)] {
				fmt.Fprintf(&b, "1 CHIL @I%d@\n", c)
			}
		}
	}
	return ged(b.String())
}

// An ordinary file loses no marriage to the budget, however deep:
// a deep pedigree whose families name only their children had every
// person's ancestors gathered again, spent the budget and lost about half
// of its marriages. Without loops in the links nothing is searched now.
func TestRepairOfDeepPedigreeKeepsEveryMarriage(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	const generations, width = 15, 2_000
	work, took, repairs := repairWorkOf(t, deepPedigree(generations, width))
	t.Logf("%d people: %d steps, %v, repairs %v", generations*width, work, took, repairs)
	want := (generations - 1) * width // every FAMS line, all one-sided
	if repairs[RepairLinkCompleted] != want || repairs[RepairOneSidedRemoved] != 0 || work != 0 {
		t.Errorf("%d steps, repairs %v; want %d links completed, none removed, no search",
			work, repairs, want)
	}
}

// repairWorkOf repairs the file and returns how many steps its loop
// checks took and the processor time (cpuTime) of the repair, with the
// repairs.
func repairWorkOf(t *testing.T, text string) (int, time.Duration, map[string]int) {
	t.Helper()
	tr := parseTree(t, text)
	start := cpuTime(t)
	_, repairs, err := tr.Repair()
	took := cpuTime(t) - start
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Writable() {
		t.Fatalf("not valid after the repair: %v", tr.Problems())
	}
	counts := map[string]int{}
	for _, r := range repairs {
		counts[r.Code] = r.Count
	}
	return tr.repairWork, took, counts
}

// Repair is linear in the size of the file however the file is built
// (N2). It is measured in work, not wall-clock time: the steps the loop
// checks take, at two sizes four times apart (linear is 4, quadratic 16),
// and, for anything else in Repair, its processor time at the same two
// sizes, the cheaper of two runs each.
func TestRepairOfHostileLoopsIsLinear(t *testing.T) {
	for _, tc := range []struct {
		name string
		file func(int) string
		code string
		// searched: the links run round loops, so the checks search; else
		// the components show at once that no link can close a loop and
		// no step is taken at all.
		searched bool
	}{
		{"one-sided FAMC lines that close loops", hostileLoops, RepairOneSidedRemoved, true},
		{"one-sided FAMS lines below a long line of ancestors", hostileAncestors, RepairLinkCompleted, false},
		{"children with one-sided FAMS lines to their own family", hostileOwnFamily, RepairOneSidedRemoved, true},
	} {
		// Small: the checks are made in full and the answers are exact.
		work, _, repairs := repairWorkOf(t, tc.file(40))
		if (work > 0) != tc.searched || repairs[tc.code] != 40 || len(repairs) != 1 {
			t.Errorf("%s, 40: %d steps, repairs %v", tc.name, work, repairs)
		}
		smallFile, bigFile := tc.file(2_000), tc.file(8_000)
		small, smallTime, _ := repairWorkOf(t, smallFile)
		big, bigTime, repairs := repairWorkOf(t, bigFile)
		_, again, _ := repairWorkOf(t, smallFile)
		smallTime = min(smallTime, again)
		_, again, _ = repairWorkOf(t, bigFile)
		bigTime = min(bigTime, again)
		t.Logf("%s: 2,000: %d steps, %v; 8,000: %d steps, %v; repairs at 8,000: %v",
			tc.name, small, smallTime, big, bigTime, repairs)
		if big > 6*small {
			t.Errorf("%s: 8,000 took %d steps, 2,000 took %d: not linear", tc.name, big, small)
		}
		if bigTime > 10*smallTime+time.Second {
			t.Errorf("%s: 8,000 took %v, 2,000 took %v: not linear", tc.name, bigTime, smallTime)
		}
	}
}

// A save that would give tree.ged more records than Open reads back is
// refused like one over the size or line limit. An editor can make a
// record in five lines or fewer (a new partner, or a person left after the
// relationship is removed), so the record limit can be reached within the
// million lines, and a tree saved past it could not be read at the next
// start: the site came up read-only and empty until an administrator
// restored a snapshot.
func TestSaveRefusesMoreRecordsThanOpenReads(t *testing.T) {
	if testing.Short() {
		t.Skip("large input")
	}
	max := gedcom.DefaultLimits().MaxRecords
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n")
	for i := 1; i <= max-5; i++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Bálint /Szép/\n", i)
	}
	b.WriteString("0 TRLR\n")
	e := newEnv(t)
	e.load("admin", "sok-ember.ged", []byte(b.String()))
	before := e.disk(TreeFile)
	if n := canonicalRecords([]byte(before)); n > max || n < max-4 {
		t.Fatalf("the loaded tree has %d records, want a few under %d", n, max)
	}
	// New partners, two records each (the person and the family), until
	// the tree has more records than Open reads.
	_, err := e.svc.Apply("admin", e.svc.Rev(), func(t *Tree) (ChangeSet, error) {
		var cs ChangeSet
		for i := 1; canonicalRecords(t.Serialize()) <= max; i++ {
			var err error
			if cs, err = t.AddSpouse(fmt.Sprintf("I%d", i), NewPerson(named("Kata", "Vass")), SpouseOptions{}); err != nil {
				return ChangeSet{}, err
			}
		}
		return cs, nil
	})
	if !errors.Is(err, ErrTreeTooLarge) {
		t.Errorf("a save past %d records: %v, want ErrTreeTooLarge", max, err)
	}
	if e.disk(TreeFile) != before {
		t.Error("tree.ged changed")
	}
	e = e.reopen()
	if st := e.svc.Status(); !st.Writable || st.LoadError != "" {
		t.Errorf("after a restart: writable %v, %q", st.Writable, st.LoadError)
	}
}
