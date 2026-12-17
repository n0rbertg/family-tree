package tree

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"familytree/internal/store"
)

// copyDir copies a data folder file by file. Called from the service's test
// hook it captures the disk exactly as a power cut at that step would leave
// it: every step before the hook has been flushed, nothing after it exists.
func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatalf("copy the data folder: %v", err)
	}
}

// crashAt runs do on e and returns a new service opened on the disk as it
// was when the save reached the step.
func crashAt(t *testing.T, e *env, step string, do func()) *env {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "after-crash")
	taken := false
	e.svc.hook = func(s string) {
		if s == step && !taken {
			taken = true
			copyDir(t, e.dir, dir)
		}
	}
	do()
	e.svc.hook = nil
	if !taken {
		t.Fatalf("the save never reached step %q", step)
	}
	return openEnv(t, dir, e.clock, store.Options{MinFree: -1})
}

// Crash-consistency of the journal and tree.ged: whatever step of a save
// the process dies at, the next start finds either the old tree or the new
// one, the journal agrees with it, and work goes on.
func TestCrashConsistency(t *testing.T) {
	type scenario struct {
		name  string
		setup func(e *env)
		do    func(e *env)
		kind  string
	}
	scenarios := []scenario{
		{
			name: "add-child",
			do: func(e *env) {
				e.apply("anna", addChildOf("I28", named("Zsófia", "Kovács")))
			},
			kind: KindChange,
		},
		{
			name: "delete-person-with-photo",
			do:   func(e *env) { e.apply("anna", deletePerson("I28")) },
			kind: KindChange,
		},
		{
			name:  "undo-of-a-deletion",
			setup: func(e *env) { e.apply("anna", deletePerson("I28")) },
			do: func(e *env) {
				if _, err := e.svc.Undo("anna", 0); err != nil {
					t.Fatal(err)
				}
			},
			kind: KindUndo,
		},
		{
			name: "restore",
			setup: func(e *env) {
				if _, err := e.svc.Snapshot(); err != nil {
					t.Fatal(err)
				}
				e.apply("anna", deletePerson("I28"))
			},
			do: func(e *env) {
				snaps, _ := e.svc.Snapshots()
				for _, s := range snaps {
					if s.Reason == "manual" {
						if _, err := e.svc.Restore("admin", s.Name); err != nil {
							t.Fatal(err)
						}
						return
					}
				}
				t.Fatal("no manual snapshot")
			},
			kind: KindRestore,
		},
		{
			name:  "import",
			setup: func(e *env) { e.apply("anna", deletePerson("I28")) },
			do:    func(e *env) { e.load("admin", "újra.ged", readFixture(t, "small.ged")) },
			kind:  KindImport,
		},
	}
	for _, sc := range scenarios {
		for _, step := range []string{stepBeforeJournal, stepJournalled, stepTreeWritten, stepDone} {
			t.Run(sc.name+"/"+step, func(t *testing.T) {
				e := small(t)
				if sc.setup != nil {
					sc.setup(e)
				}
				before, revBefore := e.disk(TreeFile), e.svc.Rev()
				linesBefore := len(e.lines())
				c := crashAt(t, e, step, func() { sc.do(e) })
				after, revAfter := e.disk(TreeFile), e.svc.Rev()
				if revAfter != revBefore+1 || after == before {
					t.Fatalf("the scenario did not change the tree (rev %d -> %d)", revBefore, revAfter)
				}

				applied := step == stepTreeWritten || step == stepDone
				wantFile, wantRev := before, revBefore
				if applied {
					wantFile, wantRev = after, revAfter
				}
				if got := c.disk(TreeFile); got != wantFile {
					t.Fatalf("after the crash tree.ged is neither the old nor the new file as expected (applied=%v)", applied)
				}
				if st := c.svc.Status(); st.State != StateReady || st.Rev != wantRev {
					t.Errorf("status after the crash: %+v, want ready at revision %d", st, wantRev)
				}
				c.consistent()

				lines := c.lines()
				hist, err := c.svc.History(HistoryQuery{Limit: 500})
				if err != nil {
					t.Fatal(err)
				}
				switch step {
				case stepBeforeJournal:
					if len(lines) != linesBefore {
						t.Errorf("%d journal lines, want %d: nothing was journalled yet", len(lines), linesBefore)
					}
				case stepJournalled:
					// The entry is there, and the start marked it.
					if len(lines) != linesBefore+2 {
						t.Fatalf("%d journal lines, want the entry and its abort marker after %d", len(lines), linesBefore)
					}
					entry, marker := lines[len(lines)-2], lines[len(lines)-1]
					if entry.Kind != sc.kind || marker.Kind != KindAbort || marker.Aborts != entry.Seq || marker.Rev != revBefore {
						t.Errorf("entry %+v\nmarker %+v", entry, marker)
					}
					for _, h := range hist {
						if h.Seq == entry.Seq || h.Kind == KindAbort {
							t.Errorf("the history shows the dropped entry or its marker: %+v", h)
						}
					}
					if h, _, ok, _ := c.svc.LastChange(entry.Actor); ok && h.Seq == entry.Seq {
						t.Errorf("the dropped entry is offered as the account's latest change")
					}
				default:
					if len(lines) != linesBefore+1 || lines[len(lines)-1].Kind != sc.kind {
						t.Errorf("journal after an applied change: %d lines, last %+v", len(lines), lines[len(lines)-1])
					}
					if hist[0].Kind != sc.kind || hist[0].Rev != revAfter {
						t.Errorf("newest history entry: %+v", hist[0])
					}
				}
				// Never a reference without its photo.
				c.svc.View(func(tr *Tree, _ int64) {
					for _, id := range tr.MediaIDs() {
						if !c.has(mediaFile(id)) {
							t.Errorf("photo %s is referenced but not in media/", id)
						}
					}
				})

				// Work goes on, and a second restart changes nothing.
				res := c.apply("béla", edit("I1", Facts{BirthPlace: Str("Kecskemét-Katonatelep")}))
				if res.Rev != wantRev+1 {
					t.Errorf("next change got revision %d, want %d", res.Rev, wantRev+1)
				}
				n := len(c.lines())
				c = c.reopen()
				if len(c.lines()) != n || c.svc.Rev() != res.Rev {
					t.Errorf("a second restart wrote to the journal or changed the revision")
				}
				if _, err := c.svc.Undo("béla", res.Seq); err != nil {
					t.Errorf("undo after the crash and two restarts: %v", err)
				}
				if got := c.disk(TreeFile); got != wantFile {
					t.Errorf("after the undo the file is not the one found after the crash")
				}
			})
		}
	}
}

// A crash during the very first save: there is no tree.ged to fall back to.
func TestCrashDuringTheFirstSave(t *testing.T) {
	for _, step := range []string{stepJournalled, stepTreeWritten} {
		t.Run(step, func(t *testing.T) {
			e := newEnv(t)
			var uid string
			c := crashAt(t, e, step, func() {
				got, err := e.svc.StartWithYourself("admin", named("Ilona", "Szűcs"))
				if err != nil {
					t.Fatal(err)
				}
				uid = got.UID
			})
			st := c.svc.Status()
			if step == stepJournalled {
				if st.State != StateEmpty || st.Rev != 1 || c.has(TreeFile) {
					t.Fatalf("after a crash before the first file: %+v", st)
				}
				// The offer of the first run is made again and works.
				if _, err := c.svc.StartWithYourself("admin", named("Ilona", "Szűcs")); err != nil {
					t.Fatal(err)
				}
			} else if st.State != StateReady || st.Rev != 2 {
				t.Fatalf("after a crash behind the first file: %+v", st)
			} else if id, ok := c.svc.PersonByUID(uid); !ok || id != "I1" {
				t.Errorf("the first person is not found by _UID")
			}
			c.consistent()
			c = c.reopen()
			if st := c.svc.Status(); st.State != StateReady || st.People != 1 || st.Rev != 2 {
				t.Errorf("after another restart: %+v", st)
			}
		})
	}
}

// The disk fills up between the journal entry and tree.ged: the caller gets
// an error, the tree stays as it was in memory and on disk, and the journal
// tells the entry apart even though no abort marker could be written.
func TestSaveFailureLeavesNoTrace(t *testing.T) {
	var free atomic.Int64
	free.Store(10 << 30)
	sopt := store.Options{MinFree: 1 << 30, DiskFree: func() (int64, error) { return free.Load(), nil }}
	e := openEnv(t, filepath.Join(t.TempDir(), "data"), &clock{t: testNow()}, sopt)
	e.load("admin", "small.ged", readFixture(t, "small.ged"))
	ok := e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	before, rev := e.disk(TreeFile), e.svc.Rev()
	vm := vmJSON(t, e.svc.ViewModel())

	e.svc.hook = func(step string) {
		if step == stepJournalled {
			free.Store(0)
		}
	}
	_, err := e.svc.Apply("anna", rev, addChildOf("I28", named("Zsófia", "Kovács")))
	e.svc.hook = nil
	if err == nil || !store.IsFull(err) {
		t.Fatalf("save on a full disk: %v, want a 'storage full' error", err)
	}
	if e.disk(TreeFile) != before || e.svc.Rev() != rev || vmJSON(t, e.svc.ViewModel()) != vm {
		t.Fatalf("the failed save left a trace")
	}
	e.consistent()
	lines := e.lines()
	failed := lines[len(lines)-1]
	if failed.Kind != KindChange || failed.Op != "add-child" {
		t.Fatalf("the journal should end with the entry that could not be saved (and no marker): %+v", failed)
	}
	// While the disk is full, reading goes on and the entry does not count.
	if h, can, _, _ := e.svc.LastChange("anna"); h.Seq != ok.Seq || !can {
		t.Errorf("LastChange = %+v, want the last saved change", h)
	}
	hist, _ := e.svc.History(HistoryQuery{})
	if hist[0].Seq != ok.Seq {
		t.Errorf("the history shows the failed entry: %+v", hist[0])
	}
	if _, err := e.svc.Apply("anna", rev, edit("I28", Facts{BirthPlace: Str("Pécs")})); !store.IsFull(err) {
		t.Errorf("another save on the full disk: %v", err)
	}

	// A restart with the disk still full: read-only in effect, but up.
	e = e.reopen()
	if st := e.svc.Status(); st.State != StateReady || st.Rev != rev {
		t.Fatalf("restart on a full disk: %+v", st)
	}
	if hist, _ := e.svc.History(HistoryQuery{}); hist[0].Seq != ok.Seq {
		t.Errorf("after the restart the history shows a failed entry: %+v", hist[0])
	}

	// Room again: the next change is saved, with the same revision number
	// the failed one would have had, and the failed entries stay out.
	free.Store(10 << 30)
	res := e.apply("béla", addChildOf("I28", named("Ádám", "Kovács")))
	if res.Rev != rev+1 {
		t.Errorf("revision %d, want %d", res.Rev, rev+1)
	}
	e = e.reopen()
	hist, _ = e.svc.History(HistoryQuery{Limit: 500})
	for _, h := range hist {
		if h.Kind == KindAbort || (h.Op == "add-child" && h.Actor == "anna") {
			t.Errorf("a failed entry is in the history: %+v", h.Entry)
		}
	}
	if hist[0].Seq != res.Seq || e.svc.Rev() != res.Rev {
		t.Errorf("newest entry %+v, revision %d", hist[0].Entry, e.svc.Rev())
	}
	if _, err := e.svc.Undo("anna", ok.Seq); err != nil {
		t.Errorf("anna's last saved change can no longer be undone: %v", err)
	}
	e.consistent()
}

// tree.ged was replaced while the application was down (a manual restore).
func TestOutsideChangeIsRecorded(t *testing.T) {
	e := small(t)
	a := e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	b := e.apply("béla", edit("I27", Facts{BirthPlace: Str("Mezőkovácsháza")}))
	rev, old := e.svc.Rev(), e.disk(TreeFile)
	e.close()

	// Somebody edits I27 in the file by hand.
	changed := bytes.Replace([]byte(old), []byte("2 PLAC Mezőkovácsháza\n"), []byte("2 PLAC Mezőhegyes\n"), 1)
	if bytes.Equal(changed, []byte(old)) {
		t.Fatal("test setup: nothing to replace")
	}
	if err := os.WriteFile(filepath.Join(e.dir, TreeFile), changed, 0o600); err != nil {
		t.Fatal(err)
	}
	e = openEnv(t, e.dir, e.clock, e.sopt)
	// The file is another tree: it gets a revision no browser holds. The
	// count goes on from the clock (see reconcileJournal).
	st := e.svc.Status()
	if st.State != StateReady || st.Rev <= rev || st.Rev < e.clock.Now().Unix() {
		t.Fatalf("after an outside change: %+v, want ready at a revision above %d and not below the clock", st, rev)
	}
	lines := e.lines()
	last := lines[len(lines)-1]
	if last.Kind != KindExternal || last.Before != hashOf([]byte(old)) || last.After != hashOf(changed) || last.Rev != st.Rev {
		t.Errorf("journal entry for the outside change: %+v", last)
	}
	if p, _ := e.svc.Person("I27"); p.BirthPlace != "Mezőhegyes" {
		t.Errorf("the tree is not the file that was put there")
	}
	// The file that is there now is not the one the changes were made to:
	// nobody's change from before can be taken back record by record,
	// whether the record looks changed (Béla's) or not (Anna's).
	if _, err := e.svc.Undo("béla", b.Seq); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo of a record changed outside: %v", err)
	}
	if _, err := e.svc.Undo("anna", a.Seq); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo across an outside change: %v", err)
	}
	if _, can, ok, err := e.svc.LastChange("anna"); err != nil || !ok || can {
		t.Errorf("LastChange across an outside change: ok=%v canUndo=%v", ok, can)
	}
	// Nothing more is recorded at the next start.
	n := len(e.lines())
	e = e.reopen()
	if len(e.lines()) != n {
		t.Errorf("the outside change was recorded twice")
	}
	e.consistent()
}
