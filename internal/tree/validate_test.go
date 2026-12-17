package tree

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"reflect"
	"sort"
	"strings"
	"testing"

	"familytree/internal/gedcom"
)

func codes(problems []Problem) []string {
	var out []string
	for _, p := range problems {
		out = append(out, p.Code)
	}
	sort.Strings(out)
	return out
}

func repairCounts(repairs []Repair) map[string]int {
	out := map[string]int{}
	for _, r := range repairs {
		out[r.Code] = r.Count
	}
	return out
}

// checkViewModel requires what the tree view relies on: every id in the
// view-model exists in it, and every link has both ends.
func checkViewModel(t testing.TB, vm ViewModel) {
	t.Helper()
	people, fams := map[string]VMPerson{}, map[string]VMFamily{}
	for _, p := range vm.Persons {
		if _, dup := people[p.ID]; dup {
			t.Fatalf("person %s twice", p.ID)
		}
		people[p.ID] = p
	}
	for _, f := range vm.Families {
		fams[f.ID] = f
	}
	has := func(list []string, s string) bool { return contains(list, s) }
	for _, p := range vm.Persons {
		if len(p.Names) == 0 || p.Names[0].Type != NameBirth || p.Names[0].Given == nil || p.Names[0].Surname == nil {
			t.Fatalf("person %s: bad primary name", p.ID)
		}
		for _, fid := range p.Famc {
			if f, ok := fams[fid]; !ok || !has(f.Children, p.ID) {
				t.Fatalf("person %s: famc %s is not mirrored", p.ID, fid)
			}
		}
		for _, fid := range p.Fams {
			f, ok := fams[fid]
			if !ok || !((f.Partners[0] != nil && *f.Partners[0] == p.ID) || (f.Partners[1] != nil && *f.Partners[1] == p.ID)) {
				t.Fatalf("person %s: fams %s is not mirrored", p.ID, fid)
			}
		}
	}
	for _, f := range vm.Families {
		seen := map[string]bool{}
		for _, c := range f.Children {
			if p, ok := people[c]; !ok || !has(p.Famc, f.ID) || seen[c] {
				t.Fatalf("family %s: child %s is not mirrored", f.ID, c)
			}
			seen[c] = true
		}
		for _, pp := range f.Partners {
			if pp == nil {
				continue
			}
			if p, ok := people[*pp]; !ok || !has(p.Fams, f.ID) {
				t.Fatalf("family %s: partner %s is not mirrored", f.ID, *pp)
			}
		}
		if f.Partners[0] != nil && f.Partners[1] != nil && *f.Partners[0] == *f.Partners[1] {
			t.Fatalf("family %s: the same partner twice", f.ID)
		}
	}
}

const twoPeople = "0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 SEX M\n1 FAMS @F1@\n1 _UID u1\n" +
	"0 @I2@ INDI\n1 NAME Anna /Varga/\n1 SEX F\n1 FAMS @F1@\n1 _UID u2\n" +
	"0 @I3@ INDI\n1 NAME Béla /Tóth/\n1 SEX M\n1 FAMC @F1@\n1 _UID u3\n" +
	"0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n1 CHIL @I3@\n"

func TestValidateFindsProblems(t *testing.T) {
	cases := []struct {
		name     string
		edit     func(s string) string
		want     []string // problem codes
		repaired map[string]int
		// stillBroken: Repair leaves an error behind
		stillBroken bool
	}{
		{name: "a valid tree", edit: func(s string) string { return s }},
		{
			name: "FAMS to a family that does not exist",
			edit: func(s string) string {
				return strings.Replace(s, "1 FAMS @F1@\n1 _UID u1", "1 FAMS @F1@\n1 FAMS @F7@\n1 _UID u1", 1)
			},
			want:     []string{ProblemDanglingLink},
			repaired: map[string]int{RepairDanglingRemoved: 1},
		},
		{
			name: "FAMC to a person, CHIL to a family, HUSB to nothing",
			edit: func(s string) string {
				s = strings.Replace(s, "1 FAMC @F1@", "1 FAMC @F1@\n1 FAMC @I1@", 1)
				s = strings.Replace(s, "1 CHIL @I3@", "1 CHIL @I3@\n1 CHIL @F1@", 1)
				return s + "0 @F2@ FAM\n1 HUSB @I9@\n"
			},
			want:     []string{ProblemDanglingLink, ProblemDanglingLink, ProblemDanglingLink},
			repaired: map[string]int{RepairDanglingRemoved: 3},
		},
		{
			name: "link lines without a pointer",
			edit: func(s string) string {
				s = strings.Replace(s, "1 FAMC @F1@", "1 FAMC @F1@\n1 FAMC\n1 FAMS F1", 1)
				return strings.Replace(s, "1 CHIL @I3@", "1 CHIL @I3@\n1 CHIL I3\n1 WIFE", 1)
			},
			want:     []string{ProblemDanglingLink, ProblemDanglingLink, ProblemDanglingLink, ProblemDanglingLink},
			repaired: map[string]int{RepairDanglingRemoved: 4},
		},
		{
			name:     "the family lists a child who does not point back",
			edit:     func(s string) string { return strings.Replace(s, "1 FAMC @F1@\n", "", 1) },
			want:     []string{ProblemOneSidedLink},
			repaired: map[string]int{RepairLinkCompleted: 1},
		},
		{
			name:     "the family lists a partner who does not point back",
			edit:     func(s string) string { return strings.Replace(s, "1 FAMS @F1@\n1 _UID u2", "1 _UID u2", 1) },
			want:     []string{ProblemOneSidedLink},
			repaired: map[string]int{RepairLinkCompleted: 1},
		},
		{
			name:     "a child points to a family that does not list them",
			edit:     func(s string) string { return strings.Replace(s, "1 CHIL @I3@\n", "", 1) },
			want:     []string{ProblemOneSidedLink},
			repaired: map[string]int{RepairLinkCompleted: 1},
		},
		{
			name:     "a partner points to a family that does not list them (free slot)",
			edit:     func(s string) string { return strings.Replace(s, "1 WIFE @I2@\n", "", 1) },
			want:     []string{ProblemOneSidedLink},
			repaired: map[string]int{RepairLinkCompleted: 1},
		},
		{
			name: "a partner points to a family that is full",
			edit: func(s string) string {
				return s + "0 @I4@ INDI\n1 NAME Harmadik /Fél/\n1 FAMS @F1@\n1 _UID u4\n"
			},
			want:     []string{ProblemOneSidedLink},
			repaired: map[string]int{RepairOneSidedRemoved: 1},
		},
		{
			name: "the same link twice",
			edit: func(s string) string {
				s = strings.Replace(s, "1 CHIL @I3@", "1 CHIL @I3@\n1 CHIL @I3@", 1)
				s = strings.Replace(s, "1 FAMS @F1@\n1 _UID u1", "1 FAMS @F1@\n1 FAMS @F1@\n1 _UID u1", 1)
				return strings.Replace(s, "1 FAMC @F1@", "1 FAMC @F1@\n1 FAMC @F1@", 1)
			},
			want:     []string{ProblemDuplicateLink, ProblemDuplicateLink, ProblemDuplicateLink},
			repaired: map[string]int{RepairDuplicateRemoved: 3},
		},
		{
			name: "three partners",
			edit: func(s string) string {
				s = strings.Replace(s, "1 WIFE @I2@", "1 WIFE @I2@\n1 WIFE @I4@", 1)
				return s + "0 @I4@ INDI\n1 NAME Harmadik /Fél/\n1 FAMS @F1@\n1 _UID u4\n"
			},
			want:     []string{ProblemTooManyPartners},
			repaired: map[string]int{RepairPartnerRemoved: 1, RepairOneSidedRemoved: 1},
		},
		{
			name: "the same person as both partners",
			edit: func(s string) string { return strings.Replace(s, "1 WIFE @I2@", "1 WIFE @I1@", 1) },
			want: []string{ProblemDuplicateLink, ProblemOneSidedLink},
			// The second line for I1 goes; I2's FAMS then finds the slot free.
			repaired: map[string]int{RepairDuplicateRemoved: 1, RepairLinkCompleted: 1},
		},
		{
			name: "somebody is their own parent",
			edit: func(s string) string {
				return strings.Replace(strings.Replace(s, "1 CHIL @I3@", "1 CHIL @I3@\n1 CHIL @I1@", 1), "1 FAMS @F1@\n1 _UID u1", "1 FAMS @F1@\n1 FAMC @F1@\n1 _UID u1", 1)
			},
			want:        []string{ProblemCycle},
			stillBroken: true,
		},
		{
			name: "grandfather is the child of his grandchild",
			edit: func(s string) string {
				s = strings.Replace(s, "1 FAMC @F1@\n1 _UID u3", "1 FAMC @F1@\n1 FAMS @F2@\n1 _UID u3", 1)
				s = strings.Replace(s, "1 FAMS @F1@\n1 _UID u1", "1 FAMS @F1@\n1 FAMC @F2@\n1 _UID u1", 1)
				return s + "0 @F2@ FAM\n1 HUSB @I3@\n1 CHIL @I1@\n"
			},
			want:        []string{ProblemCycle},
			stillBroken: true,
		},
		{
			name: "a loop that only one side of the links shows",
			edit: func(s string) string {
				// I1 says he is a child of F2; F2 lists I3 as husband.
				s = strings.Replace(s, "1 FAMS @F1@\n1 _UID u1", "1 FAMS @F1@\n1 FAMC @F2@\n1 _UID u1", 1)
				s = strings.Replace(s, "1 FAMC @F1@\n1 _UID u3", "1 FAMC @F1@\n1 FAMS @F2@\n1 _UID u3", 1)
				return s + "0 @F2@ FAM\n1 HUSB @I3@\n"
			},
			want: []string{ProblemCycle, ProblemOneSidedLink},
			// Completing the link would close the loop, so it is removed.
			repaired: map[string]int{RepairOneSidedRemoved: 1},
		},
		{
			name: "no _UID, and one used twice",
			edit: func(s string) string {
				return strings.Replace(strings.Replace(s, "1 _UID u1\n", "", 1), "1 _UID u3", "1 _UID u2", 1)
			},
			want:     []string{ProblemDuplicateUID, ProblemMissingUID},
			repaired: map[string]int{RepairUIDAdded: 1, RepairUIDRenewed: 1},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := parseTree(t, ged(c.edit(twoPeople)))
			probs := tr.Problems()
			if got := codes(probs); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("problems %v, want %v\n%v", got, c.want, probs)
			}
			if !reflect.DeepEqual(codes(tr.Validate()), c.want) {
				t.Errorf("Validate and Problems disagree")
			}
			if tr.Writable() == HasErrors(probs) {
				t.Errorf("writable %v with problems %v", tr.Writable(), probs)
			}
			// Broken or not, the view-model is consistent.
			checkViewModel(t, tr.ViewModel())
			if !tr.Writable() {
				before := tr.Serialize()
				for _, op := range []func() (ChangeSet, error){
					func() (ChangeSet, error) { return tr.AddPerson(named("X", "Y")) },
					func() (ChangeSet, error) { return tr.EditPerson("I1", named("X", "Y")) },
					func() (ChangeSet, error) { return tr.AddChild("I1", NewPerson(named("X", "Y")), ChildOptions{}) },
					func() (ChangeSet, error) {
						return tr.AddParent("I1", Father, NewPerson(named("X", "Y")), ParentOptions{})
					},
					func() (ChangeSet, error) { return tr.AddSpouse("I1", NewPerson(named("X", "Y")), SpouseOptions{}) },
					func() (ChangeSet, error) { return tr.AddSibling("I1", NewPerson(named("X", "Y"))) },
					func() (ChangeSet, error) { return tr.RemoveFromFamily("F1", "I1") },
					func() (ChangeSet, error) { return tr.DeletePerson("I1") },
					func() (ChangeSet, error) { return tr.SetMarriage("F1", true, Date{}) },
					func() (ChangeSet, error) { return tr.AddPhoto("I1", hexID('a')) },
					func() (ChangeSet, error) { return tr.SetMainPhoto("I1", hexID('a')) },
					func() (ChangeSet, error) { return tr.RemovePhoto("I1", hexID('a')) },
					func() (ChangeSet, error) { return tr.Revert(ChangeSet{}) },
				} {
					refuse(t, tr, ErrReadOnly, op)
				}
				if !bytes.Equal(before, tr.Serialize()) {
					t.Errorf("a read-only tree changed")
				}
			}

			cs, repairs, err := tr.Repair()
			if err != nil {
				t.Fatal(err)
			}
			want := c.repaired
			if want == nil {
				want = map[string]int{}
			}
			if got := repairCounts(repairs); !reflect.DeepEqual(got, want) {
				t.Errorf("repairs %v, want %v", got, want)
			}
			for _, r := range repairs {
				if r.Detail == "" || len(r.Records) == 0 {
					t.Errorf("repair without words or records: %+v", r)
				}
			}
			if cs.Empty() != (len(repairs) == 0) {
				t.Errorf("change set and repairs disagree: %d records, %d repairs", len(cs.Records), len(repairs))
			}
			checkViewModel(t, tr.ViewModel())
			if c.stillBroken {
				if tr.Writable() || !reflect.DeepEqual(codes(tr.Problems()), []string{ProblemCycle}) {
					t.Errorf("after repair: writable %v, problems %v", tr.Writable(), tr.Problems())
				}
				return
			}
			if !tr.Writable() || len(tr.Problems()) != 0 {
				t.Fatalf("after repair: %v", tr.Problems())
			}
			checkTree(t, tr)
			// A second repair finds nothing to do.
			cs, repairs, err = tr.Repair()
			if err != nil || !cs.Empty() || len(repairs) != 0 {
				t.Errorf("second repair: %v %v %v", cs.Records, repairs, err)
			}
			// And the repaired tree takes edits.
			run(t, tr, func() (ChangeSet, error) {
				return tr.AddChild("I1", NewPerson(named("X", "Y")), ChildOptions{Unknown: true})
			})
		})
	}
}

// Import of a file from a program that writes no back-links and no _UID at
// all: everything is completed, nothing else is touched, and the repair can
// be undone as one change.
func TestRepairCompletesAnImport(t *testing.T) {
	raw := readFixture(t, "small.ged")
	var stripped []string
	for _, line := range strings.SplitAfter(string(raw), "\n") {
		if strings.HasPrefix(line, "1 FAMS ") || strings.HasPrefix(line, "1 _UID ") {
			continue
		}
		stripped = append(stripped, line)
	}
	doc, repairsIn, err := gedcom.Import([]byte(strings.Join(stripped, "")))
	if err != nil || len(repairsIn) != 0 {
		t.Fatal(err, repairsIn)
	}
	tr := Load(doc, testOptions())
	if tr.Writable() {
		t.Fatal("a tree without FAMS lines must not be writable before repair")
	}
	before := tr.Serialize()
	cs, repairs, err := tr.Repair()
	if err != nil {
		t.Fatal(err)
	}
	fams := strings.Count(string(raw), "\n1 FAMS ")
	if got, want := repairCounts(repairs), map[string]int{RepairLinkCompleted: fams, RepairUIDAdded: 41}; fams == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("repairs %v, want %v", got, want)
	}
	checkTree(t, tr)
	// Apart from the _UID values, the result is the fixture again.
	want := loadFixture(t, "small").ViewModel()
	got := tr.ViewModel()
	for i := range got.Persons {
		got.Persons[i].UID = want.Persons[i].UID
	}
	got.Rev = want.Rev
	if !reflect.DeepEqual(got, want) {
		t.Errorf("repaired tree differs from the fixture")
	}
	for _, rc := range cs.Records {
		rem, add := lineDiff(rc.Before, rc.After)
		for _, l := range add {
			if !strings.HasPrefix(l, "1 FAMS @") && !strings.HasPrefix(l, "1 _UID ") {
				t.Errorf("%s: unexpected new line %q", rc.Xref, l)
			}
		}
		if len(rem) != 0 {
			t.Errorf("%s: lines removed: %v", rc.Xref, rem)
		}
	}
	if _, err := tr.Revert(cs); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(tr.Serialize(), before) {
		t.Errorf("undo of the repair does not restore the import")
	}
}

func TestValidateCapsTheList(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 800; i++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME X /Y/\n1 FAMS @F%d@\n", i, i)
	}
	tr := parseTree(t, ged(b.String()))
	probs := tr.Problems()
	if len(probs) != maxProblems+1 || probs[maxProblems].Code != ProblemMore || !strings.Contains(probs[maxProblems].Detail, "1100 more") {
		t.Fatalf("%d problems, last %v", len(probs), probs[len(probs)-1])
	}
	for _, p := range probs[:maxProblems] {
		if p.Severity != SeverityError {
			t.Fatalf("errors must come first: %v", p)
		}
	}
	if _, _, err := tr.Repair(); err != nil || !tr.Writable() || len(tr.Problems()) != 0 {
		t.Errorf("repair: %v, %d problems left", err, len(tr.Problems()))
	}
}

// Damage of every kind, at random, many times: Load, Validate, ViewModel
// and Repair never panic, the view-model is always consistent, and what
// Repair leaves behind is a valid tree or one with nothing but loops.
func TestRandomDamage(t *testing.T) {
	lines := strings.SplitAfter(string(readFixture(t, "small.ged")), "\n")
	rng := rand.New(rand.NewPCG(20261213, 7))
	targets := []string{"@I1@", "@I28@", "@I41@", "@I99@", "@F1@", "@F8@", "@F14@", "@F99@", "@SUBM1@", "", "@", "I5", "@@I1@@"}
	isLink := func(l string) bool {
		for _, p := range []string{"1 FAMS ", "1 FAMC ", "1 HUSB ", "1 WIFE ", "1 CHIL ", "1 _UID "} {
			if strings.HasPrefix(l, p) {
				return true
			}
		}
		return false
	}
	writable := 0
	const rounds = 400
	for round := 0; round < rounds; round++ {
		var out []string
		damage := 1 + rng.IntN(12)
		prob := float64(damage) / 150
		for _, l := range lines {
			if !isLink(l) || rng.Float64() > prob {
				out = append(out, l)
				continue
			}
			switch rng.IntN(5) {
			case 0: // drop
			case 1: // twice
				out = append(out, l, l)
			case 2: // point elsewhere
				f := strings.Fields(l)
				out = append(out, strings.TrimRight(f[0]+" "+f[1]+" "+targets[rng.IntN(len(targets))], " ")+"\n")
			case 3: // another role
				f := strings.Fields(l)
				roles := []string{"FAMS", "FAMC", "HUSB", "WIFE", "CHIL"}
				out = append(out, l, f[0]+" "+roles[rng.IntN(len(roles))]+" "+f[2]+"\n")
			case 4: // one more partner or child
				out = append(out, l, "1 "+strings.Fields(l)[1]+" "+targets[rng.IntN(4)]+"\n")
			}
		}
		doc, _, err := gedcom.Import([]byte(strings.Join(out, "")))
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		tr := Load(doc, testOptions())
		checkViewModel(t, tr.ViewModel())
		if _, _, err := tr.Repair(); err != nil {
			t.Fatalf("round %d: repair: %v", round, err)
		}
		checkViewModel(t, tr.ViewModel())
		for _, p := range tr.Problems() {
			if p.Code != ProblemCycle {
				t.Fatalf("round %d: repair left %v", round, p)
			}
		}
		if tr.Writable() {
			writable++
			checkTree(t, tr)
			if _, err := tr.AddPerson(named("X", "Y")); err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
	}
	if writable < rounds/2 {
		t.Errorf("only %d of %d damaged trees were repaired", writable, rounds)
	}
	t.Logf("%d of %d damaged trees writable after repair; the rest keep an ancestor loop", writable, rounds)
}
