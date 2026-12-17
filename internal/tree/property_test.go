package tree

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sort"
	"strings"
	"testing"

	"familytree/internal/gedcom"
)

// chooser is where the random operations get their choices from: a seeded
// generator in the property test, the fuzzer's bytes in the fuzz target.
type chooser interface {
	intn(n int) int // 0 <= result < n; n > 0
}

type rngChooser struct{ r *rand.Rand }

func (c rngChooser) intn(n int) int { return c.r.IntN(n) }

// byteChooser reads choices from fuzz input; when it runs dry, spent is set.
type byteChooser struct {
	data  []byte
	spent bool
}

func (c *byteChooser) intn(n int) int {
	if len(c.data) == 0 {
		c.spent = true
		return 0
	}
	v := int(c.data[0])
	c.data = c.data[1:]
	if n > 256 && len(c.data) > 0 {
		v = v<<8 | int(c.data[0])
		c.data = c.data[1:]
	}
	return v % n
}

var (
	givenNames = []string{"Ádám", "Béla", "Csilla", "Dénes", "Erzsébet", "Ferenc", "Gyöngyi", "Hajnalka", "Ödön", "Őzike", "Szilárd", "Zsófia", "Tünde", "Ülle", "Jenő Ákos", ""}
	surnames   = []string{"Kovács", "Szűcs", "Gyöngyösi", "Csányi-Őri", "Zsigmond", "Tóth", "Nyírő", "Lőrincz", "Szentgyörgyvölgyi-Nagy", ""}
	nasty      = []string{
		"Sor\ntörés\r\n0 @I1@ INDI", "kukac@jel @I5@ @@", "per/jel // /", "\x00\x01vezérlő\x7f‮", "  szóközök \t ",
		strings.Repeat("hosszú név ", 40), strings.Repeat("ű", 300), "1 FAMS @F1@", "\xff\xfe rossz bájtok", "0 TRLR",
	}
	places = []string{"Kecskemét", "Hódmezővásárhely", "Győr", "Székesfehérvár", "Pécs", ""}
)

func pick(c chooser, list []string) string { return list[c.intn(len(list))] }

func randomText(c chooser, list []string) string {
	if c.intn(12) == 0 {
		return pick(c, nasty)
	}
	return pick(c, list)
}

func randomDate(c chooser) Date {
	d := Date{}
	switch c.intn(8) {
	case 0:
		return d // unknown
	case 1:
		return Date{Y: 1900 + c.intn(100), M: 2, D: 30} // impossible
	}
	d.Y = 1780 + c.intn(246)
	d.Qualifier = []string{"", QualExact, QualAbout, QualBefore, QualAfter}[c.intn(5)]
	if c.intn(3) > 0 {
		d.M = 1 + c.intn(12)
		if c.intn(2) > 0 {
			d.D = 1 + c.intn(28)
		}
	}
	return d
}

func randomFacts(c chooser, full bool) Facts {
	f := Facts{}
	if full || c.intn(2) == 0 {
		f.Given = Str(randomText(c, givenNames))
	}
	if full || c.intn(2) == 0 {
		f.Surname = Str(randomText(c, surnames))
	}
	if c.intn(4) == 0 {
		f.MarriedName = Str(randomText(c, []string{"Kovács Jánosné", "Szűcsné Tóth Ilona", ""}))
	}
	if c.intn(2) == 0 {
		f.Sex = Str([]string{SexMale, SexFemale, SexUnknown}[c.intn(3)])
	}
	if c.intn(2) == 0 {
		f.Birth = DatePtr(randomDate(c))
	}
	if c.intn(3) == 0 {
		f.BirthPlace = Str(randomText(c, places))
	}
	switch c.intn(6) {
	case 0:
		f.Deceased = Bool(true)
	case 1:
		f.Deceased = Bool(false)
	case 2:
		f.Death = DatePtr(randomDate(c))
	case 3:
		f.Death = DatePtr(randomDate(c))
		f.DeathPlace = Str(randomText(c, places))
	}
	if c.intn(6) == 0 {
		f.Note = Str(randomText(c, []string{"Rövid megjegyzés.", "Két sor.\nA második.", strings.Repeat("Nagyon hosszú megjegyzés. ", 30), ""}))
	}
	return f
}

// randomOp picks one operation on the tree as it is now. undo is the last
// change that was not yet taken back, if any.
func randomOp(c chooser, tr *Tree, undo *ChangeSet) (name string, op func() (ChangeSet, error)) {
	people := tr.PersonIDs()
	fams := tr.FamilyIDs()
	if len(people) == 0 {
		return "add-person", func() (ChangeSet, error) { return tr.AddPerson(randomFacts(c, true)) }
	}
	person := func() string { return people[c.intn(len(people))] }
	target := func(existing bool) Target {
		if existing {
			return Existing(person())
		}
		return NewPerson(randomFacts(c, true))
	}
	a := person()
	switch k := c.intn(104); {
	case k >= 100:
		// An attempt to close an ancestor loop: somebody below a (a child,
		// often a grandchild) is to become a's parent, one way or another.
		below := ""
		for i := 0; i < 8 && below == ""; i++ {
			a = person()
			below = childOf(c, tr, a)
		}
		if below == "" {
			break
		}
		if d := childOf(c, tr, below); d != "" && c.intn(2) == 0 {
			below = d
		}
		switch c.intn(4) {
		case 0:
			return "loop-attempt", func() (ChangeSet, error) {
				return tr.AddParent(a, Father, Existing(below), ParentOptions{})
			}
		case 1:
			return "loop-attempt", func() (ChangeSet, error) {
				return tr.AddChild(below, Existing(a), ChildOptions{Unknown: true})
			}
		case 2:
			// a becomes the sibling of its own descendant's child.
			if d := childOf(c, tr, below); d != "" {
				return "loop-attempt", func() (ChangeSet, error) { return tr.AddSibling(d, Existing(a)) }
			}
		}
		// Through a family of the descendant: a as one of its children, or
		// as the other parent of the children it has.
		return "loop-attempt", func() (ChangeSet, error) {
			p, _ := tr.Person(below)
			if len(p.Fams) == 0 {
				return tr.AddChild(below, Existing(a), ChildOptions{})
			}
			fid := p.Fams[0]
			if f, _ := tr.Family(fid); len(f.Children) > 0 {
				return tr.AddParent(f.Children[0], Mother, Existing(a), ParentOptions{Family: fid})
			}
			return tr.AddChild(below, Existing(a), ChildOptions{Family: fid})
		}
	case k < 14:
		return "add-child", func() (ChangeSet, error) { return tr.AddChild(a, target(false), ChildOptions{}) }
	case k < 18:
		opt := ChildOptions{}
		switch c.intn(3) {
		case 0:
			opt.Unknown = true
		case 1:
			opt.OtherParent = person()
		case 2:
			if p, _ := tr.Person(a); len(p.Fams) > 0 {
				opt.Family = p.Fams[c.intn(len(p.Fams))]
			}
		}
		return "add-child-choice", func() (ChangeSet, error) { return tr.AddChild(a, target(c.intn(2) == 0), opt) }
	case k < 23:
		return "add-child-existing", func() (ChangeSet, error) { return tr.AddChild(a, target(true), ChildOptions{}) }
	case k < 33:
		role := []ParentRole{Father, Mother}[c.intn(2)]
		return "add-parent", func() (ChangeSet, error) { return tr.AddParent(a, role, target(false), ParentOptions{}) }
	case k < 39:
		role := []ParentRole{Father, Mother}[c.intn(2)]
		return "add-parent-existing", func() (ChangeSet, error) { return tr.AddParent(a, role, target(true), ParentOptions{}) }
	case k < 46:
		opt := SpouseOptions{}
		if p, _ := tr.Person(a); len(p.Fams) > 0 && c.intn(2) == 0 {
			opt.Family = p.Fams[c.intn(len(p.Fams))]
		}
		return "add-spouse", func() (ChangeSet, error) { return tr.AddSpouse(a, target(false), opt) }
	case k < 50:
		return "add-spouse-existing", func() (ChangeSet, error) { return tr.AddSpouse(a, target(true), SpouseOptions{}) }
	case k < 55:
		return "add-sibling", func() (ChangeSet, error) { return tr.AddSibling(a, target(false)) }
	case k < 59:
		return "add-sibling-existing", func() (ChangeSet, error) { return tr.AddSibling(a, target(true)) }
	case k < 68 && len(fams) > 0:
		fid := fams[c.intn(len(fams))]
		f, _ := tr.Family(fid)
		members := append([]string{}, f.Children...)
		for _, p := range f.Partners {
			if p != "" {
				members = append(members, p)
			}
		}
		who := a // usually not a member: a refusal
		if len(members) > 0 && c.intn(8) > 0 {
			who = members[c.intn(len(members))]
		}
		return "remove-relationship", func() (ChangeSet, error) { return tr.RemoveFromFamily(fid, who) }
	case k < 76:
		return "delete-person", func() (ChangeSet, error) { return tr.DeletePerson(a) }
	case k < 88:
		return "edit-person", func() (ChangeSet, error) { return tr.EditPerson(a, randomFacts(c, false)) }
	case k < 91:
		id := hexID("0123456789abcdef"[c.intn(16)])
		return "add-photo", func() (ChangeSet, error) { return tr.AddPhoto(a, id) }
	case k < 93:
		// Somebody who has photos, if the first few tries find one.
		for i := 0; i < 6; i++ {
			if p, _ := tr.Person(a); len(p.Photos) > 0 {
				id := p.Photos[c.intn(len(p.Photos))].ID
				if c.intn(2) == 0 {
					return "set-main-photo", func() (ChangeSet, error) { return tr.SetMainPhoto(a, id) }
				}
				return "remove-photo", func() (ChangeSet, error) { return tr.RemovePhoto(a, id) }
			}
			a = person()
		}
		return "remove-photo", func() (ChangeSet, error) { return tr.RemovePhoto(a, hexID('f')) }
	case k < 96 && len(fams) > 0:
		fid := fams[c.intn(len(fams))]
		d := randomDate(c)
		married := c.intn(4) > 0
		return "set-marriage", func() (ChangeSet, error) { return tr.SetMarriage(fid, married, d) }
	case undo != nil:
		return "revert", func() (ChangeSet, error) { return tr.Revert(*undo) }
	}
	return "add-person", func() (ChangeSet, error) { return tr.AddPerson(randomFacts(c, true)) }
}

// childOf returns a random child of the person, "" if there is none.
func childOf(c chooser, tr *Tree, id string) string {
	p, ok := tr.Person(id)
	if !ok {
		return ""
	}
	var children []string
	for _, fid := range p.Fams {
		f, _ := tr.Family(fid)
		children = append(children, f.Children...)
	}
	if len(children) == 0 {
		return ""
	}
	return children[c.intn(len(children))]
}

// refusal names the sentinel an error matches; unexpected is true for the
// ones a random valid call must never get.
func refusal(err error) (name string, unexpected bool) {
	for name, e := range map[string]error{
		"invalid": ErrInvalid, "cycle": ErrCycle, "full": ErrFull, "already-linked": ErrAlreadyLinked,
		"not-linked": ErrNotLinked, "choose": ErrChoose, "both-have-parents": ErrBothHaveParents,
	} {
		if errors.Is(err, e) {
			return name, false
		}
	}
	return err.Error(), true
}

// 200 random operations on the 2,000-person fixture. After every single one
// (see attempt): the change set is exactly the byte difference of the file,
// the tree validates, FAMS/FAMC are symmetric in the text, no line is
// longer than 255 bytes, and the number of records changes only by what
// the change set says. After every tenth and after the last, the file is
// parsed again and compared with the index in memory. At the end
// the output passes the strict structure check, and undoing everything in
// reverse order gives back the original file byte for byte.
func TestRandomOperationsKeepTheTreeValid(t *testing.T) {
	tr := loadFixture(t, "big")
	original := tr.Serialize()
	rng := rngChooser{rand.New(rand.NewPCG(1946, 3))}
	const want = 200
	var history []ChangeSet
	done, refused := map[string]int{}, map[string]int{}
	total := 0
	for tries := 0; total < want; tries++ {
		if tries > 20*want {
			t.Fatalf("only %d operations succeeded in %d tries", total, tries)
		}
		var undo *ChangeSet
		if len(history) > 0 {
			undo = &history[len(history)-1]
		}
		name, op := randomOp(rng, tr, undo)
		people, fams := tr.Size()
		r, err := attempt(t, tr, op, total%10 == 9)
		if err != nil {
			kind, unexpected := refusal(err)
			if unexpected {
				t.Fatalf("%s: unexpected error: %v", name, err)
			}
			refused[name+": "+kind]++
			continue
		}
		if name == "loop-attempt" {
			t.Fatalf("an attempt to close an ancestor loop was accepted: %+v", r.cs)
		}
		if r.cs.Empty() {
			continue // an edit that changed nothing
		}
		total++
		done[name]++
		p2, f2 := tr.Size()
		if dp := len(r.cs.Created("INDI")) - len(r.cs.Deleted("INDI")); p2-people != dp {
			t.Fatalf("%s: %d people more, the change set says %d", name, p2-people, dp)
		}
		if df := len(r.cs.Created("FAM")) - len(r.cs.Deleted("FAM")); f2-fams != df {
			t.Fatalf("%s: %d families more, the change set says %d", name, f2-fams, df)
		}
		if n := len(r.cs.Created("INDI")); n > 1 || (n == 1 && strings.HasPrefix(name, "edit")) {
			t.Fatalf("%s created %d people", name, n)
		}
		for _, rc := range r.cs.Records {
			if rc.Tag != "INDI" && rc.Tag != "FAM" {
				t.Fatalf("%s touched a %s record", name, rc.Tag)
			}
		}
		if name == "revert" {
			history = history[:len(history)-1]
		} else {
			history = append(history, r.cs)
		}
	}
	var names []string
	for name, n := range done {
		names = append(names, fmt.Sprintf("%s %d", name, n))
	}
	sort.Strings(names)
	t.Logf("done: %s", strings.Join(names, ", "))
	names = names[:0]
	for name, n := range refused {
		names = append(names, fmt.Sprintf("%s %d", name, n))
	}
	sort.Strings(names)
	t.Logf("refused: %s", strings.Join(names, ", "))
	for _, name := range []string{"add-child", "add-child-choice", "add-child-existing", "add-parent", "add-parent-existing",
		"add-spouse", "add-spouse-existing", "add-sibling", "add-sibling-existing", "remove-relationship", "delete-person",
		"edit-person", "add-photo", "set-marriage", "revert"} {
		if done[name] == 0 {
			t.Errorf("operation %s never succeeded; the mix does not cover it", name)
		}
	}

	checkTree(t, tr)
	if refused["loop-attempt: cycle"] < 3 {
		t.Errorf("only %d ancestor loops were tried and refused", refused["loop-attempt: cycle"])
	}
	for _, problem := range strictCheck(tr.Serialize()) {
		t.Errorf("strict check: %s", problem)
	}
	if p, f := tr.Size(); p == 2000 && f == 581 {
		t.Errorf("the tree has the size it started with; did anything happen?")
	}

	// Everything back, last change first.
	for i := len(history) - 1; i >= 0; i-- {
		if _, err := tr.Revert(history[i]); err != nil {
			t.Fatalf("undo of change %d (%s): %v", i, history[i].Op, err)
		}
	}
	if !bytes.Equal(tr.Serialize(), original) {
		t.Errorf("undoing all %d changes does not give back the original file", len(history))
	}
	checkTree(t, tr)
}

// logInput prints a failing fuzz input: the tests run inside the image
// builder, and the file the fuzzer writes for it does not leave it.
func logInput(t *testing.T, data []byte) {
	if t.Failed() {
		t.Logf("input: %q", data)
	}
}

// FuzzOperations lets the fuzzer drive the operations on the small fixture.
func FuzzOperations(f *testing.F) {
	raw, err := os.ReadFile(fixtureDir + "small.ged")
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	f.Add([]byte("add a child, then a parent, then delete, then undo: \x60\x10\x45\x70\x4a\x61\x62\x63"))
	f.Add(bytes.Repeat([]byte{97, 27, 70, 5, 33, 0, 61, 12}, 12))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 400 {
			return
		}
		defer logInput(t, data)
		doc, err := gedcom.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		tr := Load(doc, testOptions())
		c := &byteChooser{data: data}
		var history []ChangeSet
		for steps := 0; steps < 40 && !c.spent; steps++ {
			var undo *ChangeSet
			if len(history) > 0 {
				undo = &history[len(history)-1]
			}
			name, op := randomOp(c, tr, undo)
			before := tr.Serialize()
			cs, err := op()
			if err != nil {
				if _, unexpected := refusal(err); unexpected {
					t.Fatalf("%s: %v", name, err)
				}
				if !bytes.Equal(before, tr.Serialize()) {
					t.Fatalf("%s: refused (%v) but changed the file", name, err)
				}
				continue
			}
			if probs := tr.Validate(); len(probs) != 0 {
				t.Fatalf("%s: %v", name, probs)
			}
			if name == "loop-attempt" {
				t.Fatalf("an attempt to close an ancestor loop was accepted: %+v", cs)
			}
			switch {
			case cs.Empty():
			case name == "revert":
				history = history[:len(history)-1]
			default:
				history = append(history, cs)
			}
		}
		checkTree(t, tr)
		for _, problem := range strictCheck(tr.Serialize()) {
			t.Fatalf("strict check: %s", problem)
		}
		for i := len(history) - 1; i >= 0; i-- {
			if _, err := tr.Revert(history[i]); err != nil {
				t.Fatalf("undo of %s: %v", history[i].Op, err)
			}
		}
		if !bytes.Equal(tr.Serialize(), raw) {
			t.Fatalf("undoing everything does not give back the fixture")
		}
	})
}

// FuzzLoad feeds arbitrary files through import, load, validation, the
// view-model and repair: none of them may panic, the view-model is always
// consistent, and a repaired tree that is writable is valid.
func FuzzLoad(f *testing.F) {
	f.Add([]byte(ged(twoPeople)))
	f.Add([]byte(ged("0 @I1@ INDI\n1 FAMC @F1@\n1 FAMS @F1@\n0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I1@\n1 WIFE @I1@\n1 HUSB @I2@\n")))
	f.Add([]byte(ged("0 @I1@ INDI\n1 NAME A /B/\n1 OBJE @M1@\n1 NOTE @N1@\n1 FAMS @I1@\n0 @M1@ OBJE\n1 FILE media/" + hexID('a') + ".jpg\n0 @N1@ NOTE x\n")))
	// Found by the fuzzer (they tripped the test's own reader of the file,
	// not the engine): record lines that carry a value, and pointers with
	// spaces around them, which stay as they are and still count as links.
	f.Add([]byte("0 HEAD 0000\n0 @I1@ INDI 0000000\n0 @0@ FAM 0000\n1 CHIL  @I1@"))
	f.Add([]byte("0 HEAD 0\n0 @I1@ INDI 000\n0 @00@ FAM\n1 HUSB @I1@ \t"))
	f.Add([]byte("0 HEAD 0\n0 @00@ INDI 000\n1 FAMC  @F1@\n0 @F1@ FAM"))
	f.Add([]byte("0 HEAD 000000010100\n0 @00@ INDI "))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		data = bytes.Clone(data) // nothing below may write into the fuzzer's buffer
		defer logInput(t, data)
		doc, _, err := gedcom.Import(bytes.Clone(data))
		if err != nil {
			return
		}
		tr := Load(doc, testOptions())
		var trace []string
		defer func() {
			if t.Failed() {
				t.Logf("steps: %q\nfile: %q", trace, tr.Serialize())
			}
		}()
		checkViewModel(t, tr.ViewModel())
		for _, id := range tr.PersonIDs() {
			tr.Person(id)
		}
		if _, _, err := tr.Repair(); err != nil {
			t.Fatalf("repair: %v", err)
		}
		checkViewModel(t, tr.ViewModel())
		for _, p := range tr.Problems() {
			if p.Code != ProblemCycle {
				t.Fatalf("repair left %v", p)
			}
		}
		if !tr.Writable() {
			return
		}
		trace = append(trace, "repaired")
		if probs := tr.Validate(); len(probs) != 0 {
			t.Fatalf("writable with problems: %v", probs)
		}
		checkSymmetry(t, tr.Serialize())
		c := &byteChooser{data: data}
		for steps := 0; steps < 8 && !c.spent; steps++ {
			name, op := randomOp(c, tr, nil)
			_, err := op()
			trace = append(trace, fmt.Sprintf("%s: %v", name, err))
			if err != nil {
				if _, unexpected := refusal(err); unexpected {
					t.Fatalf("%s: %v", name, err)
				}
			}
		}
		if probs := tr.Validate(); len(probs) != 0 {
			t.Fatalf("after operations: %v", probs)
		}
		checkSymmetry(t, tr.Serialize())
	})
}
