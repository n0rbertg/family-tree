package tree

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Regression tests: the revision after a damaged journal, and photos left
// alone while the tree cannot be trusted.

// damageJournal overwrites lines of the current journal file with NUL
// bytes, as a bad disk block does: the lines are still there, with their
// line ends, and none of them can be read. Lines are counted from the end
// of the file: 1 is the newest.
func damageJournal(t *testing.T, dir string, fromEnd ...int) {
	t.Helper()
	file := filepath.Join(dir, "journal", "journal.jsonl")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
	lines[len(lines)-1] = append(lines[len(lines)-1], '\n')
	for _, n := range fromEnd {
		if n < 1 || n > len(lines) {
			t.Fatalf("test setup: the journal has %d lines, cannot damage line %d from the end", len(lines), n)
		}
		l := lines[len(lines)-n]
		for i := 0; i < len(l)-1; i++ {
			l[i] = 0
		}
	}
	if err := os.WriteFile(file, bytes.Join(lines, nil), 0o600); err != nil {
		t.Fatal(err)
	}
}

// However many lines at the end of the journal cannot be read, the
// revision after the restart is above every number a browser may still
// hold, so that a save made against the tree as it was is a conflict and
// not a silent overwrite of somebody else's change.
func TestRevisionNeverGoesBackAfterDamagedJournalLines(t *testing.T) {
	// What every case ends with: Béla changes the tree after the restart,
	// then Anna saves what she typed before it, against the revision her
	// browser loaded then.
	staleSaveIsRefused := func(t *testing.T, e *env, held int64) {
		t.Helper()
		st := e.svc.Status()
		if st.State != StateReady || !st.Writable {
			t.Fatalf("status after the restart: %+v", st)
		}
		bela := e.apply("béla", edit("I27", Facts{BirthPlace: Str("Vác")}))
		if bela.Rev <= held {
			t.Errorf("Béla's change after the restart got revision %d; browsers hold %d for another tree", bela.Rev, held)
		}
		_, err := e.svc.Apply("anna", held, edit("I27", Facts{BirthPlace: Str("Eger")}))
		if !errors.Is(err, ErrStale) {
			t.Errorf("Anna's save against revision %d, which she loaded before the restart: %v, want ErrStale", held, err)
		}
		if p, _ := e.svc.Person("I27"); p.BirthPlace != "Vác" {
			t.Errorf("Béla's change was overwritten: birth place %q", p.BirthPlace)
		}
		e.consistent()
		// And the number holds across further starts.
		rev := e.svc.Rev()
		e = e.reopen()
		if got := e.svc.Rev(); got != rev {
			t.Errorf("revision after another start: %d, want %d", got, rev)
		}
	}

	t.Run("two newest lines, changes in the file", func(t *testing.T) {
		e := small(t)
		for _, place := range []string{"Győr", "Sopron", "Pécs"} {
			e.apply("anna", edit("I28", Facts{BirthPlace: Str(place)}))
		}
		held, tree := e.svc.Rev(), e.disk(TreeFile)
		e.close()
		damageJournal(t, e.dir, 1, 2)

		e = openEnv(t, e.dir, e.clock, e.sopt)
		st := e.svc.Status()
		if st.JournalBadLines != 2 {
			t.Errorf("JournalBadLines = %d, want 2", st.JournalBadLines)
		}
		if st.Rev <= held {
			t.Errorf("revision %d after the restart, %d before the damage: it went backwards", st.Rev, held)
		}
		if e.disk(TreeFile) != tree {
			t.Errorf("the tree file changed")
		}
		staleSaveIsRefused(t, e, held)
	})

	// The lost lines cancel out (a change and its undo), so the file is
	// what the last readable line left. The revisions were given out all
	// the same.
	t.Run("two newest lines, file as the last readable line left it", func(t *testing.T) {
		e := small(t)
		e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
		before := e.disk(TreeFile)
		ch := e.apply("anna", edit("I28", Facts{BirthPlace: Str("Sopron")}))
		if _, err := e.svc.Undo("anna", ch.Seq); err != nil {
			t.Fatal(err)
		}
		if e.disk(TreeFile) != before {
			t.Fatal("test setup: the undo is not exact")
		}
		held := e.svc.Rev()
		e.close()
		damageJournal(t, e.dir, 1, 2)

		e = openEnv(t, e.dir, e.clock, e.sopt)
		if rev := e.svc.Rev(); rev <= held {
			t.Errorf("revision %d after the restart, %d before the damage: it went backwards", rev, held)
		}
		lines := e.lines0(t)
		if last := lines[len(lines)-1]; last.Kind != KindExternal || last.Note != noteJournalDamaged || last.Rev != e.svc.Rev() {
			t.Errorf("the gap is not recorded in the journal: %+v", last)
		}
		// A revision one below the newest was also given out, for the tree
		// with the change that was undone.
		staleSaveIsRefused(t, e, held-1)
	})

	// Damaged lines in the middle, and after them a line that can be read
	// but is not an applied change: the line of a change that was journalled
	// and never reached the file (the process died), or the marker that says
	// so. Either still tells which revision the tree had when it was
	// written.
	for _, c := range []struct {
		name    string
		restart bool  // start once before the damage: that writes the marker
		damage  []int // lines from the end
	}{
		{"lines in the middle, then a change that never reached the file", false, []int{2, 3}},
		{"lines in the middle, then the marker of a change that never reached the file", true, []int{2, 3, 4}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := small(t)
			for _, place := range []string{"Győr", "Sopron", "Pécs"} {
				e.apply("anna", edit("I28", Facts{BirthPlace: Str(place)}))
			}
			held := e.svc.Rev()
			// The disk as a power cut leaves it between the journal and
			// the tree file.
			dir := filepath.Join(t.TempDir(), "after-crash")
			e.svc.hook = func(step string) {
				if step == stepJournalled {
					copyDir(t, e.dir, dir)
				}
			}
			e.apply("anna", edit("I28", Facts{BirthPlace: Str("Szeged")}))
			e.svc.hook = nil
			if c.restart {
				openEnv(t, dir, e.clock, e.sopt).close()
			}
			damageJournal(t, dir, c.damage...)

			e = openEnv(t, dir, e.clock, e.sopt)
			if rev := e.svc.Rev(); rev < held {
				t.Errorf("revision %d after the restart, %d before the crash: it went backwards", rev, held)
			}
			if p, _ := e.svc.Person("I28"); p.BirthPlace != "Pécs" {
				t.Errorf("birth place %q, want the last change that was saved", p.BirthPlace)
			}
			staleSaveIsRefused(t, e, held)
		})
	}
}

// lines0 reads the journal like env.lines, but leaves out the lines that
// cannot be read instead of failing on them.
func (e *env) lines0(t *testing.T) []Entry {
	t.Helper()
	var out []Entry
	e.svc.mu.RLock()
	defer e.svc.mu.RUnlock()
	if _, err := e.svc.scan(func(en *Entry) error {
		out = append(out, *en)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("the journal has no readable line")
	}
	return out
}

func (e *env) folder(name string) []string {
	e.t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.dir, name))
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, f := range entries {
		out = append(out, f.Name())
	}
	sort.Strings(out)
	return out
}

// While the tree is read-only for an administrator, what could be
// read of tree.ged is no witness for "nobody refers to this photo": the
// housekeeping must leave media/ and the trash alone until the tree is back.
func TestMaintainLeavesPhotosAloneWhileTheTreeNeedsAdmin(t *testing.T) {
	cases := []struct {
		name  string
		spoil func(tree string) string
	}{
		// The file cannot be read at all: in memory that is an empty tree,
		// to which every photo looks abandoned.
		{"unreadable file", func(string) string { return "ez nem családfa\n\x00\x01\x02\n" }},
		// Somebody edited the file by hand and lost the photo lines on the
		// way: a tolerant reader still shows the people, without photos.
		{"hand-edited file without its photos", func(tree string) string {
			var b strings.Builder
			skip := false
			for _, line := range strings.SplitAfter(tree, "\n") {
				switch {
				case strings.HasPrefix(line, "1 OBJE"):
					skip = true
					continue
				case skip && !strings.HasPrefix(line, "0 ") && !strings.HasPrefix(line, "1 "):
					continue
				}
				skip = false
				b.WriteString(strings.Replace(line, "\n", "\r\n", 1)) // not canonical any more
			}
			return b.String()
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := small(t, func(o *ServiceOptions) { o.OrphanGrace, o.TrashGrace = day, 10*day })
			// A removed photo in the trash, and one that something else
			// put there; both known to the trash list.
			owners := photoOwners(e)
			var person, removed string
			for person, removed = range owners {
				break
			}
			e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto(person, removed) })
			stray := strings.Repeat("cd", 32)
			if err := e.st.WriteFile(trashedFile(stray), []byte{0xFF, 0xD8, 0xFF}); err != nil {
				t.Fatal(err)
			}
			// No snapshot may be what keeps the photos in the trash: the
			// only protection left is the one under test.
			snaps, err := e.svc.Snapshots()
			if err != nil {
				t.Fatal(err)
			}
			for _, info := range snaps {
				if err := e.st.Remove("snapshots/" + info.Name); err != nil {
					t.Fatal(err)
				}
			}
			e.maintain() // the stray photo's time in the trash starts here
			tree := e.disk(TreeFile)
			// The photos are as old as the test clock says, not as the
			// machine's clock does.
			old := e.clock.Now().Add(-time.Hour)
			for _, name := range e.folder("media") {
				if err := os.Chtimes(filepath.Join(e.dir, "media", name), old, old); err != nil {
					t.Fatal(err)
				}
			}
			media, trash := e.folder("media"), e.folder("trash")
			if len(media) < 5 || len(trash) != 2 {
				t.Fatalf("test setup: %d photos in media/, %d in the trash", len(media), len(trash))
			}
			e.close()

			writeTree(t, e.dir, c.spoil(tree))
			e = openEnv(t, e.dir, e.clock, e.sopt, e.mods...)
			if st := e.svc.Status(); st.State != StateNeedsAdmin || st.Writable {
				t.Fatalf("test setup: status %+v, want needs-admin", st)
			}
			// Long past both grace periods, with the housekeeping running
			// as it does every hour.
			for range 3 {
				e.clock.add(20 * day)
				rep, err := e.svc.Maintain()
				if err != nil {
					t.Fatalf("Maintain in needs-admin: %v", err)
				}
				if len(rep.MediaTrashed) != 0 || len(rep.TrashPurged) != 0 {
					t.Errorf("Maintain in needs-admin moved or deleted photos: trashed %d, purged %d", len(rep.MediaTrashed), len(rep.TrashPurged))
				}
			}
			if got := e.folder("media"); strings.Join(got, " ") != strings.Join(media, " ") {
				t.Errorf("media/ changed while the tree needs an administrator: %d photos, were %d", len(got), len(media))
			}
			if got := e.folder("trash"); strings.Join(got, " ") != strings.Join(trash, " ") {
				t.Errorf("the trash changed while the tree needs an administrator: %v, was %v", got, trash)
			}
			e.close()

			// The administrator puts the file back. From then on the
			// housekeeping works again: what was due in the trash goes, and
			// no photo of the tree is touched.
			writeTree(t, e.dir, tree)
			e = openEnv(t, e.dir, e.clock, e.sopt, e.mods...)
			if st := e.svc.Status(); st.State != StateReady {
				t.Fatalf("status with the file back: %+v", st)
			}
			rep := e.maintain()
			if !contains(rep.TrashPurged, stray) || !contains(rep.TrashPurged, removed) {
				t.Errorf("with the tree back, the photos past their time are still in the trash: %+v", rep)
			}
			if len(rep.MediaTrashed) != 0 {
				t.Errorf("photos of the tree went to the trash: %d", len(rep.MediaTrashed))
			}
			e.svc.View(func(tr *Tree, _ int64) {
				for _, used := range tr.MediaIDs() {
					if !e.has(mediaFile(used)) {
						t.Errorf("photo %s of the tree is no longer in media/", used[:8])
					}
				}
			})
		})
	}
}

// The other half of the case above: a photo the last change set free is not moved by
// the start either while the tree cannot be trusted, and a photo nobody
// refers to goes to the trash as before once it can.
func TestOrphanSweepWaitsForAReadableTree(t *testing.T) {
	e := small(t, func(o *ServiceOptions) { o.OrphanGrace = day })
	orphan := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, noise(2000)...)
	id := hashOf(orphan)
	if err := e.st.WriteFile(mediaFile(id), orphan); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(e.dir, filepath.FromSlash(mediaFile(id)))
	old := e.clock.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	tree := e.disk(TreeFile)
	e.close()
	writeTree(t, e.dir, "ez nem családfa\n")
	e = openEnv(t, e.dir, e.clock, e.sopt, e.mods...)
	e.clock.add(3 * day)
	if rep, err := e.svc.Maintain(); err != nil || len(rep.MediaTrashed) != 0 || !e.has(mediaFile(id)) {
		t.Fatalf("Maintain in needs-admin: %+v %v; the orphan must stay where it is", rep, err)
	}
	e.close()
	writeTree(t, e.dir, tree)
	e = openEnv(t, e.dir, e.clock, e.sopt, e.mods...)
	rep := e.maintain()
	if len(rep.MediaTrashed) != 1 || rep.MediaTrashed[0] != id || !e.has(trashedFile(id)) {
		t.Errorf("with the tree back, the orphan (and only it) goes to the trash: %+v", rep)
	}
}
