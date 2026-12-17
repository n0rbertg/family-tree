package tree

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

// Regression tests for the GEDCOM core's edge cases: edits that change
// nothing, partner slots, undo across a replaced tree, damaged journals,
// hand-placed files, full folders and ZIP imports (one section each).

// --- an edit that sends back what it was given changes nothing ---------------

// The form shows a person and sends every field back; fields the user did
// not touch must not be respelt in the file. For every person of the files
// of other programs, all the facts Person() returns go back through
// EditPerson, and nothing may change.
func TestEchoedFactsChangeNothing(t *testing.T) {
	for _, name := range []string{"gramps.ged", "webtrees.ged", "myheritage.ged", "rootsmagic.ged", "ancestry.ged"} {
		t.Run(name, func(t *testing.T) {
			doc, _, err := gedcom.Import(readCorpus(t, name))
			if err != nil {
				t.Fatal(err)
			}
			tr := Load(doc, testOptions())
			if _, _, err := tr.Repair(); err != nil || !tr.Writable() {
				t.Fatalf("the file cannot be used: %v %v", err, tr.Problems())
			}
			vm := tr.ViewModel()
			if len(vm.Persons) == 0 {
				t.Fatal("nobody in the file")
			}
			for _, row := range vm.Persons {
				p, _ := tr.Person(row.ID)
				before, _ := tr.RecordText(p.ID)
				whole := tr.Serialize()
				f := Facts{
					Given: Str(p.Given), Surname: Str(p.Surname), MarriedName: Str(p.MarriedName), Sex: Str(p.Sex),
					Birth: DatePtr(p.Birth), BirthPlace: Str(p.BirthPlace),
					Death: DatePtr(p.Death), DeathPlace: Str(p.DeathPlace),
					Note: Str(p.Note),
				}
				if p.Deceased {
					f.Deceased = Bool(true)
				}
				cs, err := tr.EditPerson(p.ID, f)
				if err != nil {
					t.Errorf("%s: echo refused: %v", p.ID, err)
					continue
				}
				after, _ := tr.RecordText(p.ID)
				if !cs.Empty() || !bytes.Equal(whole, tr.Serialize()) {
					removed, added := lineDiff(before, after)
					t.Errorf("%s: sending the facts back changed the file:\n- %s\n+ %s", p.ID, strings.Join(removed, "\n- "), strings.Join(added, "\n+ "))
				}
			}
		})
	}
}

// Spellings that once changed when sent back unchanged, one by one.
func TestEchoKeepsDatesAndNotesAsTheyAre(t *testing.T) {
	uid := "1 _UID 22222222-0000-4000-8000-000000000001\n"
	rec := "0 @I1@ INDI\n1 NAME Rozália /Szekeres/\n1 BIRT\n2 DATE 03 JAN 1962\n1 DEAT\n2 DATE CAL 1999\n" +
		"1 NOTE Első sor \n2 CONT második\tsor, ami hosszabb\n2 CONC  és folytatódik\n" + uid
	tr := parseTree(t, ged(rec))
	p, _ := tr.Person("I1")
	cs, err := tr.EditPerson("I1", Facts{Birth: DatePtr(p.Birth), Death: DatePtr(p.Death), Note: Str(p.Note)})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := tr.RecordText("I1"); !cs.Empty() || got != rec {
		t.Errorf("the echo rewrote the record:\n%s", got)
	}
	// A real change still goes through, and only its line changes.
	if _, err := tr.EditPerson("I1", Facts{Birth: DatePtr(Date{Y: 1962, M: 1, D: 4})}); err != nil {
		t.Fatal(err)
	}
	got, _ := tr.RecordText("I1")
	removed, added := lineDiff(rec, got)
	if fmt.Sprint(removed) != "[2 DATE 03 JAN 1962]" || fmt.Sprint(added) != "[2 DATE 4 JAN 1962]" {
		t.Errorf("a changed date: -%q +%q", removed, added)
	}
}

// --- partner slots follow SEX when it is corrected later -----------------------

func TestPartnerSlotsFollowACorrectedSex(t *testing.T) {
	tr := New(testOptions())
	cs, err := tr.AddPerson(Facts{Given: Str("Gyerek"), Surname: Str("Próba"), Sex: Str("M")})
	if err != nil {
		t.Fatal(err)
	}
	child := cs.Person
	// The only parent is entered as the mother by mistake.
	cs, err = tr.AddParent(child, Mother, NewPerson(named("Sanyi", "Próba")), ParentOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dad, fam := cs.Person, cs.Family
	if text, _ := tr.RecordText(fam); !strings.Contains(text, "1 WIFE @"+dad+"@\n") {
		t.Fatalf("setup: the parent is not in the WIFE slot:\n%s", text)
	}
	// Correcting the sex moves him to the slot of that sex, and the family
	// record is part of the change.
	before := tr.Serialize()
	cs, err = tr.EditPerson(dad, Facts{Sex: Str("M")})
	if err != nil {
		t.Fatal(err)
	}
	text, _ := tr.RecordText(fam)
	if !strings.Contains(text, "1 HUSB @"+dad+"@\n") || strings.Contains(text, "WIFE") {
		t.Errorf("after the correction:\n%s", text)
	}
	touched := map[string]bool{}
	for _, rc := range cs.Records {
		touched[rc.Xref] = true
	}
	if !touched[fam] || !touched[dad] || len(cs.Records) != 2 {
		t.Errorf("the change set has %v, want the person and the family", touched)
	}
	// Undo is exact.
	if _, err := tr.Revert(cs); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, tr.Serialize()) {
		t.Errorf("the revert of the correction is not exact")
	}
	if _, err := tr.EditPerson(dad, Facts{Sex: Str("M")}); err != nil {
		t.Fatal(err)
	}
	// The mother who is added next takes the slot that is hers.
	cs, err = tr.AddParent(child, Mother, NewPerson(Facts{Given: Str("Mari"), Surname: Str("Próba"), Sex: Str("F")}), ParentOptions{})
	if err != nil {
		t.Fatal(err)
	}
	text, _ = tr.RecordText(fam)
	if !strings.Contains(text, "1 HUSB @"+dad+"@\n") || !strings.Contains(text, "1 WIFE @"+cs.Person+"@\n") {
		t.Errorf("with both parents:\n%s", text)
	}
	if !tr.Writable() || len(tr.Problems()) != 0 {
		t.Errorf("problems: %v", tr.Problems())
	}
}

func TestPartnerSlotsSwapAndStay(t *testing.T) {
	uid := func(n int) string { return fmt.Sprintf("1 _UID 22222222-0000-4000-8000-%012d\n", n) }
	couple := func(sexA, sexB string) *Tree {
		line := func(sex string) string {
			if sex == "" {
				return ""
			}
			return "1 SEX " + sex + "\n"
		}
		return parseTree(t, ged(
			"0 @I1@ INDI\n1 NAME Első /Próba/\n"+line(sexA)+"1 FAMS @F1@\n"+uid(1)+
				"0 @I2@ INDI\n1 NAME Második /Próba/\n"+line(sexB)+"1 FAMS @F1@\n"+uid(2)+
				"0 @F1@ FAM\n1 HUSB @I1@\n2 NOTE az első sor\n1 WIFE @I2@\n1 MARR\n2 DATE 1950\n"))
	}
	fam := func(tr *Tree) string { text, _ := tr.RecordText("F1"); return text }

	// Both sexes known after the edit and each in the other's slot: the
	// two lines exchange their people; what hangs below a line stays in
	// its place.
	tr := couple("", "M")
	if _, err := tr.EditPerson("I1", Facts{Sex: Str("F")}); err != nil {
		t.Fatal(err)
	}
	if got, want := fam(tr), "0 @F1@ FAM\n1 HUSB @I2@\n2 NOTE az első sor\n1 WIFE @I1@\n1 MARR\n2 DATE 1950\n"; got != want {
		t.Errorf("a man and a woman in each other's slots:\n%s", got)
	}
	if !tr.Writable() || len(tr.Problems()) != 0 {
		t.Errorf("problems: %v", tr.Problems())
	}

	// Two women, two men, or one of unknown sex: nobody moves.
	for _, c := range [][3]string{{"M", "F", "F"}, {"M", "M", "M"}, {"", "", "F"}, {"M", "F", "U"}} {
		tr := couple(c[0], c[1])
		before := fam(tr)
		cs, err := tr.EditPerson("I2", Facts{Sex: Str(c[2])})
		if err != nil {
			t.Fatal(err)
		}
		if fam(tr) != before {
			t.Errorf("sexes %q/%q, second becomes %q: the family changed:\n%s", c[0], c[1], c[2], fam(tr))
		}
		for _, rc := range cs.Records {
			if rc.Xref == "F1" {
				t.Errorf("sexes %q/%q -> %q: the family is in the change set", c[0], c[1], c[2])
			}
		}
	}
}

// --- undo does not reach across a replaced tree -------------------------------

func TestUndoStopsAtAnImport(t *testing.T) {
	e := small(t)
	add := e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.AddPerson(named("Régi", "Fabeli")) })
	del := e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson(add.Change.Person) })
	since := e.clock.Now().Add(-time.Hour)
	e.clock.add(time.Minute)
	// Another tree takes the place of the one anna worked on.
	other := ged("0 @I1@ INDI\n1 NAME Új /Család/\n1 _UID 22222222-0000-4000-8000-000000000101\n" +
		"0 @I2@ INDI\n1 NAME Másik /Család/\n1 _UID 22222222-0000-4000-8000-000000000102\n")
	e.load("admin", "masik.ged", []byte(other))
	before := e.disk(TreeFile)

	last, canUndo, ok, err := e.svc.LastChange("anna")
	if err != nil || !ok || last.Seq != del.Seq || canUndo {
		t.Errorf("LastChange after the import: seq %d canUndo=%v ok=%v err=%v; want the deletion, not undoable", last.Seq, canUndo, ok, err)
	}
	if _, err := e.svc.Undo("anna", del.Seq); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("Undo across the import: %v, want ErrNothingToUndo", err)
	}
	rep, err := e.svc.RevertBy("admin", "anna", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Reverted) != 0 || len(rep.Skipped) != 2 || rep.Snapshot != "" {
		t.Errorf("RevertBy across the import: %+v, want both changes skipped", rep)
	}
	for _, sk := range rep.Skipped {
		if sk.Reason != "replaced" {
			t.Errorf("skipped %d for %q, want \"replaced\"", sk.Seq, sk.Reason)
		}
	}
	if e.disk(TreeFile) != before {
		t.Errorf("the imported tree was changed by an undo of something done to the old one")
	}
	// After a restart the boundary is still there.
	e = e.reopen()
	if _, err := e.svc.Undo("anna", del.Seq); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("Undo across the import after a restart: %v", err)
	}
	// What is done to the new tree can be undone as ever.
	res := e.apply("anna", edit("I1", Facts{BirthPlace: Str("Vác")}))
	if _, canUndo, _, _ := e.svc.LastChange("anna"); !canUndo {
		t.Errorf("a change to the new tree is not undoable")
	}
	if _, err := e.svc.Undo("anna", res.Seq); err != nil {
		t.Errorf("undo in the new tree: %v", err)
	}
	if e.disk(TreeFile) != before {
		t.Errorf("the undo in the new tree is not exact")
	}
	e.consistent()
}

func TestUndoStopsAtARestore(t *testing.T) {
	e := small(t)
	snap, err := e.svc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	add := e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.AddPerson(named("Későbbi", "Jövevény")) })
	del := e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson(add.Change.Person) })
	if _, err := e.svc.Restore("admin", snap); err != nil {
		t.Fatal(err)
	}
	before := e.disk(TreeFile)
	if _, err := e.svc.Undo("anna", del.Seq); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("Undo across the restore: %v, want ErrNothingToUndo", err)
	}
	if _, found := e.svc.Person(add.Change.Person); found || e.disk(TreeFile) != before {
		t.Errorf("a person from after the snapshot is in the restored tree")
	}
	if _, canUndo, ok, _ := e.svc.LastChange("anna"); !ok || canUndo {
		t.Errorf("LastChange across the restore: ok=%v canUndo=%v", ok, canUndo)
	}
}

// --- undo of a deletion never writes a pointer to nothing ---------------------

func TestUndoOfADeletionKeepsPointersWhole(t *testing.T) {
	uid := func(n string) string { return "1 _UID 22222222-0000-4000-8000-00000000020" + n + "\n" }
	src := ged("0 @I1@ INDI\n1 NAME Anna /Közös/\n1 NOTE @N1@\n" + uid("1") +
		"0 @I2@ INDI\n1 NAME Béla /Közös/\n1 NOTE @N1@\n" + uid("2") +
		"0 @I3@ INDI\n1 NAME Cili /Közös/\n1 SOUR @S9@\n" + uid("3") +
		"0 @N1@ NOTE A közös jegyzet\n")
	e := newEnv(t)
	e.load("admin", "kozos.ged", []byte(src))
	del := e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson("I1") })
	// Béla empties his note; he was the last to point to the record, so it
	// goes too.
	e.apply("béla", edit("I2", Facts{Note: Str("")}))
	if strings.Contains(e.disk(TreeFile), "@N1@") {
		t.Fatalf("setup: the note record is still there:\n%s", e.disk(TreeFile))
	}
	before := e.disk(TreeFile)
	_, err := e.svc.Undo("anna", del.Seq)
	if !errors.Is(err, ErrConflict) {
		t.Errorf("undo of a deletion whose note record has gone since: %v, want ErrConflict", err)
	}
	if e.disk(TreeFile) != before {
		t.Errorf("the refused undo changed the file:\n%s", e.disk(TreeFile))
	}
	e.svc.View(func(tr *Tree, _ int64) {
		for _, p := range tr.Problems() {
			t.Errorf("problem after the refused undo: %v", p)
		}
	})
	// The administrator's revert skips it for the same reason.
	rep, err := e.svc.RevertBy("admin", "anna", e.clock.Now().Add(-time.Hour))
	if err != nil || len(rep.Reverted) != 0 || len(rep.Skipped) != 1 {
		t.Errorf("RevertBy: %+v %v, want the deletion skipped", rep, err)
	}

	// A pointer that led nowhere in the file as it was imported is not this
	// application's doing: Cili's deletion can be undone, byte for byte.
	whole := e.disk(TreeFile)
	del3 := e.apply("cili", func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson("I3") })
	if _, err := e.svc.Undo("cili", del3.Seq); err != nil {
		t.Fatalf("undo of a deletion with a pointer that never led anywhere: %v", err)
	}
	if e.disk(TreeFile) != whole {
		t.Errorf("that undo is not exact")
	}
	e.consistent()
}

// --- a damaged journal does not keep the tree from the family --------------------

func TestOneBadJournalLineDoesNotStopTheStart(t *testing.T) {
	countLines := func(file string) int {
		raw, err := os.ReadFile(file)
		if err != nil {
			return 0
		}
		return bytes.Count(raw, []byte("\n"))
	}
	for _, where := range []string{"current", "rotated", "newest"} {
		t.Run(where, func(t *testing.T) {
			e := small(t, func(o *ServiceOptions) { o.JournalMaxBytes = 4000 })
			current := filepath.Join(e.dir, "journal", "journal.jsonl")
			var last Result
			// Changes until there is a closed file and the current one has
			// a few lines.
			for i := 0; countLines(current+".1") == 0 || countLines(current) < 3; i++ {
				if i > 60 {
					t.Fatalf("test setup: the journal does not rotate (%d lines)", countLines(current))
				}
				last = e.apply("anna", edit("I28", Facts{BirthPlace: Str(fmt.Sprintf("Győr %d", i))}))
			}
			tree, rev := e.disk(TreeFile), e.svc.Rev()
			e.close()

			file, n := current, 0
			switch where {
			case "rotated":
				file = current + ".1"
			case "newest":
				n = countLines(current) - 1
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("test setup: %v", err)
			}
			lines := bytes.SplitAfter(raw, []byte("\n"))
			// A flipped bit on disk: the line no longer decodes.
			l := lines[n]
			l[len(l)/2], l[len(l)/2+1] = 0x00, '{'
			if err := os.WriteFile(file, bytes.Join(lines, nil), 0o600); err != nil {
				t.Fatal(err)
			}

			e = openEnv(t, e.dir, e.clock, e.sopt, e.mods...)
			st := e.svc.Status()
			if st.State != StateReady || !st.Writable || st.JournalBadLines != 1 || st.JournalSetAside != 0 {
				t.Errorf("status with one damaged line: %+v", st)
			}
			if e.disk(TreeFile) != tree {
				t.Errorf("the tree file changed")
			}
			if where == "newest" {
				// The line that led to the file as it is cannot be read:
				// the file is taken as it is, and what came before can no
				// longer be undone one by one. Nothing after the lost line
				// says which revision it gave the tree, so the count goes
				// on above anything a client can have seen (see
				// TestRevisionNeverGoesBackAfterDamagedJournalLines).
				if st.Rev <= rev {
					t.Errorf("revision %d, want one above %d", st.Rev, rev)
				}
				now := bytes.Split(bytes.TrimSpace([]byte(e.disk("journal/journal.jsonl"))), []byte("\n"))
				var ext Entry
				if err := json.Unmarshal(now[len(now)-1], &ext); err != nil || ext.Kind != KindExternal || ext.Note != noteJournalDamaged || ext.After != hashOf([]byte(tree)) {
					t.Errorf("the last journal line: %+v %v", ext, err)
				}
				if _, err := e.svc.Undo("anna", last.Seq); !errors.Is(err, ErrNothingToUndo) {
					t.Errorf("undo of a change whose journal line is damaged: %v", err)
				}
			} else {
				// The newest change is still there to be undone.
				if st.Rev != rev {
					t.Errorf("revision %d, want %d", st.Rev, rev)
				}
				if _, err := e.svc.Undo("anna", last.Seq); err != nil {
					t.Errorf("undo of the newest change: %v", err)
				}
			}
			// New changes are saved, and the history can be read.
			e.apply("béla", edit("I27", Facts{BirthPlace: Str("Vác")}))
			hist, err := e.svc.History(HistoryQuery{})
			if err != nil || len(hist) == 0 {
				t.Errorf("history with a damaged line: %d entries, %v", len(hist), err)
			}
			e.consistent()
			// And it stays that way.
			rev = e.svc.Rev()
			e = e.reopen()
			if st := e.svc.Status(); st.State != StateReady || st.JournalBadLines != 1 || st.Rev != rev {
				t.Errorf("status after another start: %+v, want revision %d", st, rev)
			}
		})
	}
}

func TestUnreadableJournalFileIsMovedAside(t *testing.T) {
	e := small(t)
	e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	tree, rev := e.disk(TreeFile), e.svc.Rev()
	e.close()
	// A line longer than any line of a journal can be: the file cannot be
	// read line by line at all.
	file := filepath.Join(e.dir, "journal", "journal.jsonl")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	e.sopt.Caps = map[string]int64{store.DirJournal: 256 << 20}
	junk := bytes.Repeat([]byte{'x'}, 70<<20)
	if err := os.WriteFile(file, append(append(junk, '\n'), raw...), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(e.dir, e.sopt)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// Whether a line of that length can be read is the store's business;
	// the service must come up either way, with the tree as it is.
	svc, err := Open(st, ServiceOptions{Now: e.clock.Now, UID: serviceUID, Logger: quiet()})
	if err != nil {
		t.Fatalf("Open with a journal file that cannot be read: %v", err)
	}
	defer svc.Close()
	status := svc.Status()
	// (The revision numbers the lost entries carried are not known; the
	// count goes on above anything a client can have seen.)
	if status.State != StateReady || !status.Writable || status.Rev <= rev {
		t.Errorf("status: %+v, want a revision above %d", status, rev)
	}
	if status.JournalBadLines+status.JournalSetAside == 0 {
		t.Errorf("the damage is not reported: %+v", status)
	}
	if got, _, _ := svc.Export(); string(got) != tree {
		t.Errorf("the tree is not the file")
	}
	if status.JournalSetAside > 0 {
		names, _ := filepath.Glob(filepath.Join(e.dir, "journal", "damaged-*"))
		if len(names) != status.JournalSetAside {
			t.Errorf("%d files moved aside, %d reported", len(names), status.JournalSetAside)
		}
	}
	if _, err := svc.Apply("béla", svc.Rev(), edit("I27", Facts{BirthPlace: Str("Vác")})); err != nil {
		t.Errorf("a change after the damage: %v", err)
	}
	// The next start finds nothing wrong, and the same revision.
	at := svc.Rev()
	_ = svc.Close()
	svc2, err := Open(st, ServiceOptions{Now: e.clock.Now, UID: serviceUID, Logger: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	defer svc2.Close()
	if st2 := svc2.Status(); st2.Rev != at || st2.JournalSetAside != 0 || st2.State != StateReady {
		t.Errorf("status after another start: %+v, want revision %d", st2, at)
	}
}

// --- xref numbers are not given out twice when the counters are lost -----------

func TestLostCountersAreRebuiltFromTheJournal(t *testing.T) {
	for _, how := range []string{"deleted", "garbage"} {
		t.Run(how, func(t *testing.T) {
			e := small(t)
			add := e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.AddPerson(named("Első", "Viselő")) })
			first := add.Change.Person
			e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson(first) })
			e.close()
			file := filepath.Join(e.dir, "state", "xref.json")
			var err error
			if how == "deleted" {
				err = os.Remove(file)
			} else {
				err = os.WriteFile(file, []byte("{not json"), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			e = openEnv(t, e.dir, e.clock, e.sopt)
			if st := e.svc.Status(); st.State != StateReady {
				t.Fatalf("status without the counters: %+v", st)
			}
			again := e.apply("béla", func(tr *Tree) (ChangeSet, error) { return tr.AddPerson(named("Második", "Viselő")) })
			if again.Change.Person == first {
				t.Errorf("xref %s was given out a second time", first)
			}
			if actor, _, ok, err := e.svc.CreatedBy(again.Change.Person); err != nil || !ok || actor != "béla" {
				t.Errorf("CreatedBy(%s) = %q %v %v", again.Change.Person, actor, ok, err)
			}
			// The counters are back on disk.
			if !strings.Contains(e.disk("state/xref.json"), `"I"`) {
				t.Errorf("state/xref.json was not written again: %q", e.disk("state/xref.json"))
			}
		})
	}
}

// --- a tree file put there by hand ---------------------------------------------

func TestForeignTreeFileNeedsTheAdministrator(t *testing.T) {
	const person = "0 @I1@ INDI\n1 NAME Anna /Idegen/\n"
	uid := "1 _UID 22222222-0000-4000-8000-000000000301\n"
	cases := []struct {
		name, file string
		repairable bool
	}{
		{"gedcom 7", "0 HEAD\n1 GEDC\n2 VERS 7.0\n" + person + uid + "0 TRLR\n", false},
		{"gedcom 5.6", "0 HEAD\n1 GEDC\n2 VERS 5.6\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n" + person + uid + "0 TRLR\n", false},
		{"no _UID", ged(person), true},
		{"the same _UID twice", ged(person + uid + "0 @I2@ INDI\n1 NAME Béla /Idegen/\n" + uid), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := small(t)
			e.close()
			writeTree(t, e.dir, c.file)
			e = openEnv(t, e.dir, e.clock, e.sopt)
			st := e.svc.Status()
			if st.State != StateNeedsAdmin || st.Writable || st.LoadError == "" || st.People != 1 && st.People != 2 {
				t.Fatalf("status: %+v, want needs-admin with the file shown", st)
			}
			_, err := e.svc.Apply("anna", e.svc.Rev(), func(tr *Tree) (ChangeSet, error) { return tr.AddPerson(named("Új", "Ember")) })
			if !errors.Is(err, ErrReadOnly) {
				t.Errorf("a change to a file that is not ours: %v, want ErrReadOnly", err)
			}
			if e.disk(TreeFile) != c.file {
				t.Errorf("the file was changed while read-only")
			}
			// It stays that way over another start.
			e = e.reopen()
			if st := e.svc.Status(); st.State != StateNeedsAdmin {
				t.Errorf("after another start: %+v", st)
			}

			rep, err := e.svc.RepairTree("admin")
			if !c.repairable {
				var ie *ImportError
				if !errors.As(err, &ie) || ie.Code != ImportGedcom7 || !errors.Is(err, gedcom.ErrGedcom7) {
					t.Errorf("RepairTree of another GEDCOM version: %v, want it refused as an import would be", err)
				}
				if e.disk(TreeFile) != c.file {
					t.Errorf("the refused repair changed the file")
				}
				return
			}
			if err != nil {
				t.Fatalf("RepairTree: %v (%+v)", err, rep)
			}
			if st := e.svc.Status(); st.State != StateReady || !st.Writable || len(st.Problems) != 0 {
				t.Errorf("after the repair: %+v", st)
			}
			seen := map[string]bool{}
			for _, p := range e.svc.ViewModel().Persons {
				if p.UID == "" || seen[p.UID] {
					t.Errorf("%s has no _UID of their own after the repair: %q", p.ID, p.UID)
				}
				seen[p.UID] = true
			}
			e.consistent()

			// The file as it was is kept as a snapshot. Restoring it
			// brings back what it was: a file that is not ours, now and
			// after the next start alike.
			if rep.Snapshot == "" {
				t.Fatal("the repair named no snapshot")
			}
			back, err := e.svc.Restore("admin", rep.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if back.State != StateNeedsAdmin || e.disk(TreeFile) != c.file {
				t.Errorf("after restoring the file from before the repair: state %s", back.State)
			}
			e = e.reopen()
			if st := e.svc.Status(); st.State != StateNeedsAdmin {
				t.Errorf("and after another start: %+v", st)
			}
		})
	}
}

// A file with the header of GEDCOM 5.5 (what an import of an old file
// would never leave, but an administrator may put there) is read.
func TestTreeFileOfGedcom55IsAccepted(t *testing.T) {
	e := small(t)
	e.close()
	writeTree(t, e.dir, "0 HEAD\n1 GEDC\n2 VERS 5.5\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n"+
		"0 @I1@ INDI\n1 NAME Anna /Régi/\n1 _UID 22222222-0000-4000-8000-000000000401\n0 TRLR\n")
	e = openEnv(t, e.dir, e.clock, e.sopt)
	if st := e.svc.Status(); st.State != StateReady || !st.Writable {
		t.Errorf("status: %+v", st)
	}
}

// --- a save whose folder could not be flushed is still a save --------------------

func TestSaveThatReachedTheFileCounts(t *testing.T) {
	var fail atomic.Bool
	dir := filepath.Join(t.TempDir(), "data")
	sopt := store.Options{MinFree: -1, SyncFail: func(folder string) error {
		if folder == "." && fail.Load() {
			return errors.New("injected: the folder cannot be flushed")
		}
		return nil
	}}
	e := openEnv(t, dir, &clock{t: testNow()}, sopt)
	e.portraits()
	e.load("admin", "small.ged", readFixture(t, "small.ged"))
	rev := e.svc.Rev()
	people := len(e.svc.ViewModel().Persons)
	lines := len(e.lines())

	fail.Store(true)
	res, err := e.svc.Apply("anna", rev, addChildOf("I28", named("Zsófi", "Kései")))
	fail.Store(false)
	if err != nil {
		t.Fatalf("a save that reached tree.ged was reported as failed: %v", err)
	}
	if res.Rev != rev+1 || e.svc.Rev() != rev+1 {
		t.Errorf("revision %d after the save, want %d", e.svc.Rev(), rev+1)
	}
	if got := len(e.svc.ViewModel().Persons); got != people+1 {
		t.Errorf("%d people, want %d", got, people+1)
	}
	all := e.lines()
	if len(all) != lines+1 || all[len(all)-1].Kind == KindAbort || all[len(all)-1].Actor != "anna" {
		t.Errorf("journal after the save: %d new lines, last %+v", len(all)-lines, all[len(all)-1])
	}
	e.consistent()
	// The client that did not hear the answer and tries again with its old
	// revision is told so, instead of adding the child a second time.
	var stale *StaleError
	if _, err := e.svc.Apply("anna", rev, addChildOf("I28", named("Zsófi", "Kései"))); !errors.As(err, &stale) {
		t.Errorf("a retry with the old revision: %v, want a StaleError", err)
	}
	// The change can be undone, and a restart agrees with all of it.
	if last, canUndo, ok, _ := e.svc.LastChange("anna"); !ok || !canUndo || last.Seq != res.Seq {
		t.Errorf("LastChange: %+v canUndo=%v ok=%v", last, canUndo, ok)
	}
	e = e.reopen()
	if e.svc.Rev() != rev+1 || len(e.lines()) != lines+1 {
		t.Errorf("after a restart: revision %d, %d journal lines", e.svc.Rev(), len(e.lines()))
	}
	if _, err := e.svc.Undo("anna", res.Seq); err != nil {
		t.Errorf("undo after the restart: %v", err)
	}
	if got := len(e.svc.ViewModel().Persons); got != people {
		t.Errorf("%d people after the undo, want %d", got, people)
	}
}

// --- snapshots/ full before the retention counts are reached --------------------

func TestFullSnapshotFolderGivesWayToNewSnapshots(t *testing.T) {
	e := small(t)
	one, err := e.svc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, s := range e.snapshots(SnapshotForced) {
		if s.Name == one {
			size = s.Size
		}
	}
	e.close()
	// Room for seven snapshots and a half; the retention would keep eighty.
	e.sopt.Caps = map[string]int64{store.DirSnapshots: size*7 + size/2}
	e = openEnv(t, e.dir, e.clock, e.sopt)

	for day := 0; day < 12; day++ {
		e.clock.add(24 * time.Hour)
		e.apply("anna", edit("I28", Facts{BirthPlace: Str(fmt.Sprintf("Győr %d", day))}))
		rep, err := e.svc.Maintain()
		if err != nil {
			t.Fatalf("day %d: Maintain: %v", day, err)
		}
		if rep.Snapshot == "" {
			t.Fatalf("day %d: no daily snapshot", day)
		}
	}
	st := e.svc.Status()
	if st.SnapshotsDropped == 0 || st.Snapshots.Cap == 0 || st.Snapshots.Used > st.Snapshots.Cap || st.Snapshots.Used < st.Snapshots.Cap/2 {
		t.Errorf("status does not show the full folder: %+v", st)
	}
	// Everything that needs a snapshot first still works...
	snaps := e.snapshots("")
	oldest := snaps[len(snaps)-1].Name
	rest, err := e.svc.Restore("admin", oldest)
	if err != nil {
		t.Fatalf("Restore with a full snapshot folder: %v", err)
	}
	if _, err := e.svc.RevertBy("admin", "anna", e.clock.Now().Add(-time.Hour)); err != nil {
		t.Errorf("RevertBy with a full snapshot folder: %v", err)
	}
	rep := e.load("admin", "small.ged", readFixture(t, "small.ged"))
	// ...and the undo points just named are still there.
	for _, name := range []string{rest.Snapshot, rep.Snapshot} {
		if !e.has("snapshots/" + name) {
			t.Errorf("the undo point %s was deleted to make room", name)
		}
	}
	if _, err := e.svc.Restore("admin", rep.Snapshot); err != nil {
		t.Errorf("undo import: %v", err)
	}
	if n := len(e.snapshots(SnapshotDaily)); n < spareDaily {
		t.Errorf("%d daily snapshots left, the newest %d must stay", n, spareDaily)
	}
	e.consistent()
}

func TestSnapshotRoomIsNotMadeFromTheNewest(t *testing.T) {
	e := small(t)
	one, err := e.svc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, s := range e.snapshots(SnapshotForced) {
		if s.Name == one {
			size = s.Size
		}
	}
	e.close()
	// Room for two: nothing may go to make room for a third.
	e.sopt.Caps = map[string]int64{store.DirSnapshots: size*2 + size/2}
	e = openEnv(t, e.dir, e.clock, e.sopt)
	have := len(e.snapshots(""))
	var failed error
	for i := 0; i < 4 && failed == nil; i++ {
		e.clock.add(time.Minute)
		_, failed = e.svc.Snapshot()
	}
	if !errors.Is(failed, store.ErrQuota) {
		t.Fatalf("a folder with room for two snapshots took four more: %v", failed)
	}
	if n := len(e.snapshots(SnapshotForced)); n < spareForced || n < have {
		t.Errorf("%d forced snapshots left of %d", n, have)
	}
}

func TestJournalRotationFitsItsFolder(t *testing.T) {
	for _, c := range []struct {
		limit, max int64
		keep       int
		wantMax    int64
		wantKeep   int
	}{
		{90 << 20, 8 << 20, 9, 8 << 20, 9},     // the defaults fit
		{9 << 20, 8 << 20, 9, 9 << 20 / 11, 9}, // a tenth of the quota: smaller files
		{600 << 10, 8 << 20, 9, 300 << 10, 1},  // tiny: fewer files rather than files of a few lines
		{0, 8 << 20, 9, 8 << 20, 9},
	} {
		gotMax, gotKeep := fitJournal(c.limit, c.max, c.keep)
		if gotKeep != c.wantKeep || gotMax > c.wantMax || gotMax < c.wantMax*2/3 {
			t.Errorf("fitJournal(%d, %d, %d) = %d, %d; want about %d, %d", c.limit, c.max, c.keep, gotMax, gotKeep, c.wantMax, c.wantKeep)
		}
		if c.limit > 0 && gotMax*int64(gotKeep+1) > c.limit {
			t.Errorf("fitJournal(%d, ...): %d files of %d bytes do not fit", c.limit, gotKeep+1, gotMax)
		}
	}

	// With a journal folder a tenth of the default size, the service keeps
	// saving for as long as one likes: the rotation fits the folder.
	limit := int64(120 << 10)
	e := openEnv(t, filepath.Join(t.TempDir(), "data"), &clock{t: testNow()},
		store.Options{MinFree: -1, Caps: map[string]int64{store.DirJournal: limit}})
	e.portraits()
	e.load("admin", "small.ged", readFixture(t, "small.ged"))
	note := strings.Repeat("hosszú megjegyzés ", 150)
	for i := 0; i < 120; i++ {
		if _, err := e.svc.Apply("anna", e.svc.Rev(), edit("I28", Facts{Note: Str(fmt.Sprintf("%s%d", note, i))})); err != nil {
			t.Fatalf("change %d with a small journal folder: %v", i, err)
		}
	}
	if u := e.st.Usage().Folders[store.DirJournal]; u.Used > limit || u.Used < limit/4 {
		t.Errorf("journal folder: %d of %d bytes used", u.Used, limit)
	}
	e.consistent()
}

// --- photos when trash/ or media/ is full -------------------------------------

// photoOwners returns, for the fixture tree, people who have a photo
// nobody else has: person id -> media id.
func photoOwners(e *env) map[string]string {
	owners := map[string][]string{}
	for _, p := range e.svc.ViewModel().Persons {
		full, _ := e.svc.Person(p.ID)
		for _, ph := range full.Photos {
			owners[ph.ID] = append(owners[ph.ID], p.ID)
		}
	}
	out := map[string]string{}
	for id, people := range owners {
		if len(people) == 1 {
			if _, taken := out[people[0]]; !taken {
				out[people[0]] = id
			}
		}
	}
	return out
}

func TestRemovedPhotoWaitsWhenTheTrashIsFull(t *testing.T) {
	e := small(t)
	owners := photoOwners(e)
	if len(owners) < 3 {
		t.Fatalf("test setup: %d people with a photo of their own", len(owners))
	}
	e.close()
	e.sopt.Caps = map[string]int64{store.DirTrash: 1} // nothing fits
	e = openEnv(t, e.dir, e.clock, e.sopt)

	var removed []string
	for person, id := range owners {
		e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto(person, id) })
		removed = append(removed, id)
		if len(removed) == 3 {
			break
		}
	}
	for _, id := range removed {
		if !e.has(mediaFile(id)) || e.has(trashedFile(id)) {
			t.Fatalf("setup: photo %s moved although the trash is full", id[:8])
		}
	}
	// The photos that could not move are known, not just logged...
	if st := e.svc.Status(); st.PendingMedia != 3 {
		t.Errorf("Status.PendingMedia = %d, want 3", st.PendingMedia)
	}
	rep, err := e.svc.Maintain()
	if err != nil || rep.MediaPending != 3 || len(rep.MediaTrashed) != 0 {
		t.Errorf("Maintain with the trash still full: %+v %v", rep, err)
	}
	// ...also after a restart...
	e = e.reopen()
	if st := e.svc.Status(); st.PendingMedia != 3 {
		t.Errorf("Status.PendingMedia after a restart = %d, want 3", st.PendingMedia)
	}
	// ...and move as soon as there is room (the ones the last change set
	// free at the start already, the others with the housekeeping).
	e.close()
	e.sopt.Caps = nil
	e = openEnv(t, e.dir, e.clock, e.sopt)
	waiting := e.svc.Status().PendingMedia
	rep, err = e.svc.Maintain()
	if err != nil || len(rep.MediaTrashed) != waiting || rep.MediaPending != 0 {
		t.Errorf("Maintain with room in the trash: %+v %v (%d were waiting)", rep, err, waiting)
	}
	for _, id := range removed {
		if e.has(mediaFile(id)) || !e.has(trashedFile(id)) {
			t.Errorf("photo %s is not in the trash", id[:8])
		}
	}
	if st := e.svc.Status(); st.PendingMedia != 0 {
		t.Errorf("Status.PendingMedia at the end = %d", st.PendingMedia)
	}
	if strings.TrimSpace(e.disk(pendingFile)) != "{}" {
		t.Errorf("the list of waiting photos is not empty: %q", e.disk(pendingFile))
	}
}

func TestFullTrashIsPurgedByTheRulesBeforeAPhotoWaits(t *testing.T) {
	e := small(t, func(o *ServiceOptions) { o.KeepForced = 1; o.KeepDaily = 1 })
	owners := photoOwners(e)
	var people []string
	for person := range owners {
		people = append(people, person)
	}
	if len(people) < 2 {
		t.Fatal("test setup: too few photos")
	}
	first, second := owners[people[0]], owners[people[1]]
	size := int64(len(e.disk(mediaFile(first))))
	if s2 := int64(len(e.disk(mediaFile(second)))); s2 > size {
		size = s2
	}
	e.close()
	e.sopt.Caps = map[string]int64{store.DirTrash: size + size/2} // room for one
	e = openEnv(t, e.dir, e.clock, e.sopt)

	e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto(people[0], first) })
	if !e.has(trashedFile(first)) {
		t.Fatal("setup: the first photo is not in the trash")
	}
	// Long after: the first photo is past its time, and no kept snapshot
	// mentions it any more.
	e.clock.add(100 * 24 * time.Hour)
	if _, err := e.svc.Snapshot(); err != nil {
		t.Fatal(err)
	}
	e.svc.mu.Lock()
	e.svc.pruneSnapshotsLocked()
	e.svc.mu.Unlock()
	e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto(people[1], second) })
	if e.has(trashedFile(first)) || !e.has(trashedFile(second)) || e.has(mediaFile(second)) {
		t.Errorf("first in trash: %v, second in trash: %v, second in media: %v; want the old one purged and the new one in its place",
			e.has(trashedFile(first)), e.has(trashedFile(second)), e.has(mediaFile(second)))
	}
	if st := e.svc.Status(); st.PendingMedia != 0 {
		t.Errorf("PendingMedia = %d", st.PendingMedia)
	}
}

func TestPhotoNobodyRefersToGoesToTheTrashInTime(t *testing.T) {
	e := small(t)
	orphan := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, noise(2000)...)
	id := hashOf(orphan)
	if err := e.st.WriteFile(mediaFile(id), orphan); err != nil {
		t.Fatal(err)
	}
	// An upload that has not been attached yet looks the same: it stays.
	// (The file's own age decides; the tests run on a clock of their own,
	// so the file is dated by that clock.)
	path := filepath.Join(e.dir, filepath.FromSlash(mediaFile(id)))
	fresh := e.clock.Now().Add(-time.Hour)
	if err := os.Chtimes(path, fresh, fresh); err != nil {
		t.Fatal(err)
	}
	rep, err := e.svc.Maintain()
	if err != nil || contains(rep.MediaTrashed, id) || !e.has(mediaFile(id)) {
		t.Fatalf("a fresh photo without a reference: %+v %v", rep, err)
	}
	e.clock.add(48 * time.Hour)
	rep, err = e.svc.Maintain()
	if err != nil || !contains(rep.MediaTrashed, id) {
		t.Fatalf("an old photo without a reference: %+v %v", rep, err)
	}
	if e.has(mediaFile(id)) || !e.has(trashedFile(id)) {
		t.Errorf("the orphan is not in the trash")
	}
	// No photo of the tree went with it.
	e.svc.View(func(tr *Tree, _ int64) {
		for _, used := range tr.MediaIDs() {
			if !e.has(mediaFile(used)) {
				t.Errorf("photo %s of the tree is no longer in media/", used[:8])
			}
		}
	})
	// Attaching it brings it back.
	e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.AddPhoto("I28", id) })
	if !e.has(mediaFile(id)) || e.has(trashedFile(id)) {
		t.Errorf("the attached photo did not come back from the trash")
	}
}

func TestPhotoComesBackWhenMediaHasRoomAgain(t *testing.T) {
	e := small(t)
	owners := photoOwners(e)
	var person, id string
	for person, id = range owners {
		break
	}
	rm := e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto(person, id) })
	if !e.has(trashedFile(id)) {
		t.Fatal("setup: the photo is not in the trash")
	}
	used := e.st.Usage().Folders[store.DirMedia].Used
	e.close()
	e.sopt.Caps = map[string]int64{store.DirMedia: used + 10} // media/ is full
	e = openEnv(t, e.dir, e.clock, e.sopt)
	if _, err := e.svc.Undo("anna", rm.Seq); err != nil {
		t.Fatal(err)
	}
	if e.has(mediaFile(id)) {
		t.Fatal("setup: the photo came back although media/ is full")
	}
	if st := e.svc.Status(); st.PendingMedia != 1 {
		t.Errorf("Status.PendingMedia = %d, want 1 (the tree refers to a photo that is still in the trash)", st.PendingMedia)
	}
	// The trash never deletes it while it waits, however long.
	e.clock.add(400 * 24 * time.Hour)
	if rep, err := e.svc.Maintain(); err != nil || contains(rep.TrashPurged, id) || rep.MediaPending != 1 {
		t.Errorf("Maintain while media/ is full: %+v %v", rep, err)
	}
	e.close()
	e.sopt.Caps = nil
	e = openEnv(t, e.dir, e.clock, e.sopt)
	if !e.has(mediaFile(id)) || e.has(trashedFile(id)) {
		t.Errorf("with room again, the photo is not back in media/")
	}
	if st := e.svc.Status(); st.PendingMedia != 0 {
		t.Errorf("Status.PendingMedia at the end = %d", st.PendingMedia)
	}
}

// --- a ZIP import never holds its photos in memory ------------------------------

// zipWith builds a ZIP with tree.ged (deflated) and photos written with the
// given method.
func zipWith(t testing.TB, tree []byte, method uint16, photos ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: TreeFile, Method: zip.Deflate})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(tree); err != nil {
		t.Fatal(err)
	}
	for _, p := range photos {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: mediaFile(hashOf(p)), Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// treeWithPhotos is a one-person tree that refers to the given photos.
func treeWithPhotos(photos ...[]byte) []byte {
	var b strings.Builder
	b.WriteString("0 @I1@ INDI\n1 NAME Fényképes /Próba/\n1 _UID 22222222-0000-4000-8000-000000000501\n")
	for _, p := range photos {
		fmt.Fprintf(&b, "1 OBJE\n2 FILE media/%s.jpg\n3 FORM jpg\n", hashOf(p))
	}
	return []byte(ged(b.String()))
}

// fakeJPEG is n bytes with a JPEG signature that compress to almost nothing.
func fakeJPEG(n int, salt byte) []byte {
	p := make([]byte, n)
	copy(p, []byte{0xFF, 0xD8, 0xFF, 0xE0, salt})
	return p
}

func TestZipImportRefusesCompressedPhotos(t *testing.T) {
	e := newEnv(t)
	photo := fakeJPEG(4<<20, 1)
	upload := zipWith(t, treeWithPhotos(photo), zip.Deflate, photo)
	if len(upload) > 64<<10 {
		t.Fatalf("test setup: the upload is %d bytes", len(upload))
	}
	_, err := e.analyse("admin", "bomba.zip", upload)
	var ie *ImportError
	if !errors.As(err, &ie) || ie.Code != ImportZip || !strings.Contains(err.Error(), "compressed photo") {
		t.Fatalf("a ZIP whose photos are compressed: %v, want it refused as not our export", err)
	}
	if len(e.mediaOnDisk()) != 0 || len(e.importsOnDisk()) != 0 {
		t.Errorf("the refused upload left files behind")
	}
}

func TestZipImportStreamsItsPhotos(t *testing.T) {
	const each, count = 6 << 20, 8 // 48 MiB of photos
	e := newEnv(t, func(o *ServiceOptions) { o.MaxZipBytes = 64 << 20 })
	photos := make([][]byte, count)
	for i := range photos {
		photos[i] = fakeJPEG(each, byte(i))
	}
	tree := treeWithPhotos(photos...)
	upload := zipWith(t, tree, zip.Store, photos...)
	photos = nil
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)

	// Sample the heap while the import runs.
	var peak atomic.Uint64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			if m.HeapInuse > peak.Load() {
				peak.Store(m.HeapInuse)
			}
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	plan, err := e.svc.AnalyzeImport("admin", "nagy.zip", bytes.NewReader(upload), ImportOptions{})
	if err != nil {
		close(stop)
		t.Fatalf("analyse: %v", err)
	}
	if plan.Photos.InFile != count || plan.Photos.Referenced != count || plan.Photos.Stored != 0 {
		t.Errorf("plan: %+v", plan.Photos)
	}
	if _, err := e.svc.CommitImport("admin", plan.Token); err != nil {
		close(stop)
		t.Fatalf("commit: %v", err)
	}
	close(stop)
	<-done

	// The upload itself (held by this test) is in the base line; the
	// import may add buffers, never the photos: all of them together are
	// 48 MiB, one is 6 MiB.
	grown := int64(peak.Load()) - int64(base.HeapInuse)
	if grown > 5<<20 {
		t.Errorf("the heap grew by %d MiB during a ZIP import with %d MiB of photos", grown>>20, each*count>>20)
	}
	on := e.mediaOnDisk()
	if len(on) != count {
		t.Fatalf("%d photos stored, want %d", len(on), count)
	}
	for id, sum := range on {
		if id != sum {
			t.Errorf("photo %s was stored with other content", id[:8])
		}
	}
	e.consistent()
}

func TestZipImportChecksPhotosWhileStoringThem(t *testing.T) {
	// The upload changes between the analysis and the confirmation only if
	// somebody tampers with imports/; the confirmation compares the whole
	// file's SHA-256, and each photo is checked again as it is copied.
	e := newEnv(t)
	photo := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, noise(3000)...)
	upload := zipWith(t, treeWithPhotos(photo), zip.Store, photo)
	plan, err := e.analyse("admin", "jo.zip", upload)
	if err != nil {
		t.Fatal(err)
	}
	e.svc.mu.Lock()
	err = e.svc.storeZipPhotos(e.svc.pending.file, []string{hashOf([]byte("nincs ilyen"))})
	e.svc.mu.Unlock()
	if !errors.Is(err, ErrImport) {
		t.Errorf("a photo that is not in the ZIP: %v", err)
	}
	if _, err := e.svc.CommitImport("admin", plan.Token); err != nil {
		t.Fatal(err)
	}
	if on := e.mediaOnDisk(); len(on) != 1 || on[hashOf(photo)] != hashOf(photo) {
		t.Errorf("media/ after the import: %v", on)
	}

	// No room for the photos is said at the analysis already, before the
	// administrator confirms anything.
	d := openEnv(t, filepath.Join(t.TempDir(), "data"), &clock{t: testNow()},
		store.Options{MinFree: -1, Caps: map[string]int64{store.DirMedia: 1000}})
	_, err = d.analyse("admin", "jo.zip", upload)
	var ie *ImportError
	if !errors.As(err, &ie) || ie.Code != ImportStorage {
		t.Errorf("a ZIP whose photos do not fit: %v, want %s", err, ImportStorage)
	}

	// The sum of what the photos unpack to is limited like the upload.
	big := newEnv(t, func(o *ServiceOptions) { o.MaxZipBytes = 4000; o.MaxMediaBytes = 3500 })
	two := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, noise(1500)...)
	three := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, noise(1500)...)
	four := append([]byte{0xFF, 0xD8, 0xFF, 0xE2}, noise(1500)...)
	_, err = big.analyse("admin", "sok.zip", zipWith(t, treeWithPhotos(two, three, four), zip.Store, two, three, four))
	if !errors.As(err, &ie) || ie.Code != ImportTooLarge {
		t.Errorf("photos larger together than the limit: %v, want %s", err, ImportTooLarge)
	}
}
