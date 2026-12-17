package tree

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"familytree/internal/store"
)

func deletePerson(id string) func(t *Tree) (ChangeSet, error) {
	return func(t *Tree) (ChangeSet, error) { return t.DeletePerson(id) }
}

// Undo of add-child restores the byte-identical file.
func TestUndoAddChildRestoresTheFile(t *testing.T) {
	e := small(t)
	before := e.disk(TreeFile)
	res := e.apply("réka", addChildOf("I28", Facts{Given: Str("Zsófia"), Surname: Str("Kovács"), Sex: Str(SexFemale), Birth: DatePtr(Date{Y: 2019, M: 3, D: 9})}))
	if e.disk(TreeFile) == before {
		t.Fatal("add-child did not change the file")
	}
	undo, err := e.svc.Undo("réka", res.Seq)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.disk(TreeFile); got != before {
		t.Errorf("after undo the file differs from the original:\n%s", firstDiff(before, got))
	}
	if undo.Rev != res.Rev+1 || undo.Change.Op != "revert" {
		t.Errorf("undo result: %+v", undo)
	}
	lines := e.lines()
	last := lines[len(lines)-1]
	if last.Kind != KindUndo || last.Undoes != res.Seq || last.Actor != "réka" {
		t.Errorf("journal entry of the undo: %+v", last)
	}
	e.consistent()

	// The same after a restart in between: the entry comes from the file.
	res = e.apply("réka", addChildOf("I28", named("Ádám", "Kovács")))
	e = e.reopen()
	if _, err := e.svc.Undo("réka", 0); err != nil {
		t.Fatal(err)
	}
	if got := e.disk(TreeFile); got != before {
		t.Errorf("after a restart and undo the file differs from the original:\n%s", firstDiff(before, got))
	}
	// The xref of the child that was added and taken back is not reused.
	again := e.apply("réka", addChildOf("I28", named("Őzike", "Kovács")))
	if again.Change.Person == res.Change.Person || again.Change.Person != "I44" {
		t.Errorf("new child got %s after %s was taken back", again.Change.Person, res.Change.Person)
	}
}

// Undo of delete-person restores the byte-identical file, and the photos of
// the person come back from the trash.
func TestUndoDeletePersonRestoresTheFile(t *testing.T) {
	e := small(t)
	before := e.disk(TreeFile)
	home, _ := e.svc.Person("I28")
	if len(home.Photos) == 0 || len(home.Fams) == 0 || len(home.Famc) == 0 {
		t.Fatalf("the home person should have a photo, a family and parents: %+v", home)
	}
	photo := home.Photos[0].ID
	res := e.apply("réka", deletePerson("I28"))
	if len(res.Change.Records) < 3 {
		t.Fatalf("deleting the home person touched only %d records", len(res.Change.Records))
	}
	if e.has(mediaFile(photo)) || !e.has(trashedFile(photo)) {
		t.Errorf("the photo of the deleted person is not in the trash")
	}
	if !strings.Contains(e.disk(trashFile), photo) {
		t.Errorf("the trash list does not name the photo")
	}
	if _, ok := e.svc.Person("I28"); ok {
		t.Fatal("still there")
	}
	if _, err := e.svc.Undo("réka", 0); err != nil {
		t.Fatal(err)
	}
	if got := e.disk(TreeFile); got != before {
		t.Errorf("after undo the file differs from the original:\n%s", firstDiff(before, got))
	}
	if !e.has(mediaFile(photo)) || e.has(trashedFile(photo)) {
		t.Errorf("the photo did not come back from the trash")
	}
	if strings.Contains(e.disk(trashFile), photo) {
		t.Errorf("the trash list still names the photo")
	}
	e.consistent()
}

func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			return fmt.Sprintf("line %d: want %q, got %q", i+1, al[i], bl[i])
		}
	}
	return "one file is a prefix of the other"
}

func TestUndoRules(t *testing.T) {
	e := small(t)

	// Nothing of one's own yet.
	if _, err := e.svc.Undo("anna", 0); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo without a change: %v", err)
	}
	a1 := e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	a2 := e.apply("anna", edit("I27", Facts{BirthPlace: Str("Szeged")}))
	// Only the latest change, and only one's own.
	if _, err := e.svc.Undo("anna", a1.Seq); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo of an older change: %v", err)
	}
	if _, err := e.svc.Undo("béla", a2.Seq); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo of somebody else's change: %v", err)
	}
	// Somebody else changing other records does not stand in the way.
	e.apply("béla", edit("I1", Facts{BirthPlace: Str("Kecskemét-Hetényegyháza")}))
	if h, can, ok, err := e.svc.LastChange("anna"); err != nil || !ok || !can || h.Seq != a2.Seq || len(h.Changed) != 1 || h.Changed[0] != "I27" {
		t.Errorf("LastChange(anna) = %+v, %v, %v, %v", h, can, ok, err)
	}
	if _, err := e.svc.Undo("anna", a2.Seq); err != nil {
		t.Fatalf("undo with an unrelated change in between: %v", err)
	}
	if p, _ := e.svc.Person("I27"); p.BirthPlace == "Szeged" {
		t.Errorf("the undo did not take the change back")
	}
	if p, _ := e.svc.Person("I1"); p.BirthPlace != "Kecskemét-Hetényegyháza" {
		t.Errorf("the undo took somebody else's change back too")
	}
	// An undo is not undone, and the change before it stays.
	if _, err := e.svc.Undo("anna", 0); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo after an undo: %v", err)
	}
	if _, can, _, _ := e.svc.LastChange("anna"); can {
		t.Errorf("LastChange offers to undo an undo")
	}
	if p, _ := e.svc.Person("I28"); p.BirthPlace != "Győr" {
		t.Errorf("the earlier change is gone")
	}

	// Somebody else changed the same record since: a conflict, nothing
	// happens.
	a3 := e.apply("anna", edit("I28", Facts{DeathPlace: Str("Budapest"), Deceased: Bool(true)}))
	e.apply("béla", edit("I28", Facts{BirthPlace: Str("Pécs")}))
	file := e.disk(TreeFile)
	rev := e.svc.Rev()
	if _, err := e.svc.Undo("anna", a3.Seq); !errors.Is(err, ErrConflict) {
		t.Errorf("undo of a record changed since: %v, want ErrConflict", err)
	}
	if e.disk(TreeFile) != file || e.svc.Rev() != rev {
		t.Errorf("the refused undo left a trace")
	}
	// Béla can still undo his.
	if _, err := e.svc.Undo("béla", 0); err != nil {
		t.Fatal(err)
	}
	// And now Anna's records are as she left them again.
	if _, err := e.svc.Undo("anna", a3.Seq); err != nil {
		t.Errorf("undo once the other change is gone: %v", err)
	}
	e.consistent()
}

func TestHistory(t *testing.T) {
	e := small(t)
	t0 := e.clock.Now()
	e.clock.add(time.Hour)
	a := e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	e.clock.add(time.Hour)
	b := e.apply("béla", addChildOf("I28", named("Zsófia", "Kovács")))
	e.clock.add(time.Hour)
	if _, err := e.svc.Undo("anna", 0); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Hour)

	all, err := e.svc.History(HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	// Newest first: the undo, Béla's child, Anna's edit, the import.
	kinds := ""
	for _, h := range all {
		kinds += h.Kind + " "
	}
	if kinds != "undo change change import " {
		t.Fatalf("history kinds: %q", kinds)
	}
	if all[0].Undoes != a.Seq || all[2].UndoneBy != all[0].Seq || all[1].UndoneBy != 0 {
		t.Errorf("undo links: %+v", all)
	}
	if all[0].Records != nil {
		t.Errorf("records returned without being asked for")
	}
	if all[3].Snapshot == "" || all[3].Note != "small" {
		t.Errorf("the import entry: %+v", all[3])
	}

	byBela, _ := e.svc.History(HistoryQuery{Actor: "béla", Records: true})
	if len(byBela) != 1 || byBela[0].Seq != b.Seq || len(byBela[0].Records) == 0 {
		t.Errorf("history of béla: %+v", byBela)
	}
	// Everything that touched the new child: only Béla's entry.
	ofChild, _ := e.svc.History(HistoryQuery{Record: b.Change.Person})
	if len(ofChild) != 1 || ofChild[0].Seq != b.Seq {
		t.Errorf("history of the child: %+v", ofChild)
	}
	// The home person: at least Anna's edit and its undo.
	ofHome, _ := e.svc.History(HistoryQuery{Record: "I28"})
	if len(ofHome) < 2 || ofHome[0].Kind != KindUndo {
		t.Errorf("history of I28: %+v", ofHome)
	}
	since, _ := e.svc.History(HistoryQuery{Since: t0.Add(90 * time.Minute)})
	if len(since) != 2 {
		t.Errorf("history since: %d entries, want 2", len(since))
	}
	page, _ := e.svc.History(HistoryQuery{Limit: 2})
	next, _ := e.svc.History(HistoryQuery{Limit: 2, Before: page[len(page)-1].Seq})
	if len(page) != 2 || len(next) != 2 || next[0].Seq != a.Seq {
		t.Errorf("paging: %+v then %+v", page, next)
	}

	who, when, ok, err := e.svc.CreatedBy(b.Change.Person)
	if err != nil || !ok || who != "béla" || !when.Equal(t0.Add(2*time.Hour)) {
		t.Errorf("CreatedBy(child) = %q, %v, %v, %v", who, when, ok, err)
	}
	if _, _, ok, _ := e.svc.CreatedBy("I28"); ok {
		t.Errorf("CreatedBy knows who made an imported person")
	}
}

func TestRevertEverythingByAnAccount(t *testing.T) {
	e := small(t)
	e.apply("béla", edit("I1", Facts{BirthPlace: Str("Kiskunfélegyháza")}))
	early := e.apply("zoli", edit("I2", Facts{BirthPlace: Str("Baja")}))
	e.clock.add(time.Hour)
	since := e.clock.Now()
	base := e.disk(TreeFile)

	// Zoli's afternoon: a new child, an edit of it, a deletion, an edit
	// that Béla then changes again, and a change he undid himself.
	c := e.apply("zoli", addChildOf("I28", named("Hamis", "Gyerek")))
	e.apply("zoli", edit(c.Change.Person, Facts{BirthPlace: Str("Sehol")}))
	e.apply("zoli", deletePerson("I15"))
	contested := e.apply("zoli", edit("I27", Facts{BirthPlace: Str("Tévedés")}))
	e.apply("béla", edit("I27", Facts{BirthPlace: Str("Szolnok")}))
	e.apply("zoli", edit("I3", Facts{BirthPlace: Str("Rossz")}))
	if _, err := e.svc.Undo("zoli", 0); err != nil {
		t.Fatal(err)
	}
	bela := e.apply("béla", edit("I5", Facts{BirthPlace: Str("Eger")}))

	rep, err := e.svc.RevertBy("admin", "zoli", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Reverted) != 3 || len(rep.Skipped) != 1 || rep.Skipped[0].Seq != contested.Seq || rep.Skipped[0].Reason != "conflict" {
		t.Fatalf("report: %+v", rep)
	}
	if rep.Snapshot == "" || rep.Rev != e.svc.Rev() {
		t.Errorf("report: %+v", rep)
	}
	// What is left differs from the state before Zoli's afternoon only by
	// Béla's two changes.
	want := newEnvWith(t, base)
	want.apply("béla", edit("I27", Facts{BirthPlace: Str("Tévedés")}))
	want.apply("béla", edit("I27", Facts{BirthPlace: Str("Szolnok")}))
	want.apply("béla", edit("I5", Facts{BirthPlace: Str("Eger")}))
	if got := e.disk(TreeFile); got != want.disk(TreeFile) {
		t.Errorf("after the revert the file is not the base plus the other account's changes:\n%s", firstDiff(want.disk(TreeFile), got))
	}
	if _, ok := e.svc.Person("I15"); !ok {
		t.Errorf("the deleted person did not come back")
	}
	if _, ok := e.svc.Person(c.Change.Person); ok {
		t.Errorf("the added child is still there")
	}
	if p, _ := e.svc.Person("I2"); p.BirthPlace != "Baja" {
		t.Errorf("a change from before the time was reverted (seq %d)", early.Seq)
	}
	// Each revert is an entry by the administrator that names what it
	// took back.
	hist, _ := e.svc.History(HistoryQuery{Actor: "admin", Limit: 10})
	reverts := 0
	for _, h := range hist {
		if h.Kind == KindRevert && h.Undoes != 0 {
			reverts++
		}
	}
	if reverts != 3 {
		t.Errorf("%d revert entries, want 3", reverts)
	}
	// Again: nothing left to revert but the contested one.
	again, err := e.svc.RevertBy("admin", "zoli", since)
	if err != nil || len(again.Reverted) != 0 || len(again.Skipped) != 1 {
		t.Errorf("second run: %+v, %v", again, err)
	}
	// Béla's latest is untouched and still his to undo.
	if _, err := e.svc.Undo("béla", bela.Seq); err != nil {
		t.Errorf("béla's undo after the revert: %v", err)
	}
	// The snapshot takes the whole action back.
	if _, err := e.svc.Restore("admin", rep.Snapshot); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.svc.Person(c.Change.Person); !ok {
		t.Errorf("restoring the snapshot did not bring the reverted state back")
	}
	e.consistent()
}

// newEnvWith returns a service whose tree.ged is the given text.
func newEnvWith(t *testing.T, treeGed string) *env {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, TreeFile), []byte(treeGed), 0o600); err != nil {
		t.Fatal(err)
	}
	return openEnv(t, dir, &clock{t: testNow()}, store.Options{MinFree: -1})
}

func TestJournalRotation(t *testing.T) {
	e := small(t, func(o *ServiceOptions) { o.JournalMaxBytes, o.JournalKeep = 4096, 50 })
	before := e.disk(TreeFile)
	var last Result
	for i := range 30 {
		last = e.apply("anna", edit("I28", Facts{BirthPlace: Str(strings.Repeat("Hódmezővásárhely ", 2) + string(rune('a'+i)))}))
	}
	if !e.has("journal/journal.jsonl.3") {
		t.Fatalf("the journal was not rotated")
	}
	lines := e.lines()
	for i, l := range lines {
		if l.Seq != int64(i+1) {
			t.Fatalf("journal line %d has seq %d", i+1, l.Seq)
		}
	}
	e = e.reopen()
	if e.svc.Rev() != last.Rev {
		t.Errorf("revision %d after a restart, want %d", e.svc.Rev(), last.Rev)
	}
	hist, err := e.svc.History(HistoryQuery{Limit: 500})
	if err != nil || len(hist) != 31 {
		t.Fatalf("history across rotated files: %d entries, %v", len(hist), err)
	}
	// Undo all the way is not offered, but the latest is, from a rotated
	// journal too.
	if _, err := e.svc.Undo("anna", last.Seq); err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) == before {
		t.Errorf("one undo took thirty changes back")
	}
}

// A change too large for one journal line is journalled without records,
// with a snapshot of the tree before it.
func TestBulkEntry(t *testing.T) {
	old := maxEntryBytes
	maxEntryBytes = 600
	defer func() { maxEntryBytes = old }()

	e := small(t)
	before := e.disk(TreeFile)
	res := e.apply("anna", deletePerson("I28"))
	lines := e.lines()
	last := lines[len(lines)-1]
	if !last.Bulk || last.Records != nil || last.Snapshot == "" || last.Seq != res.Seq {
		t.Fatalf("entry: %+v", last)
	}
	if _, err := e.svc.Undo("anna", 0); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo of a bulk entry: %v", err)
	}
	if _, err := e.svc.Restore("admin", last.Snapshot); err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) != before {
		t.Errorf("the snapshot of a bulk entry is not the tree before it")
	}
}
