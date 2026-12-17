package tree

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

// The parts of the service the admin routes stand on: the dry run of
// "revert everything by account X since T", the trash, the reason a tree is
// read-only, the character set of an import.

// A dry run says exactly what the real run then does, and changes nothing.
func TestPlanRevertByEqualsTheRealRun(t *testing.T) {
	e := small(t)
	e.apply("zoli", edit("I2", Facts{BirthPlace: Str("Baja")}))
	e.clock.add(time.Hour)
	since := e.clock.Now()
	c := e.apply("zoli", addChildOf("I28", named("Hamis", "Gyerek")))
	e.apply("zoli", edit(c.Change.Person, Facts{BirthPlace: Str("Sehol")}))
	e.apply("zoli", deletePerson("I15"))
	contested := e.apply("zoli", edit("I27", Facts{BirthPlace: Str("Tévedés")}))
	e.apply("béla", edit("I27", Facts{BirthPlace: Str("Szolnok")}))
	e.apply("zoli", edit("I3", Facts{BirthPlace: Str("Rossz")}))
	if _, err := e.svc.Undo("zoli", 0); err != nil {
		t.Fatal(err)
	}

	before, journal := e.disk(TreeFile), len(e.lines())
	snaps := len(e.snapshots(""))
	plan, err := e.svc.PlanRevertBy("zoli", since)
	if err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) != before || len(e.lines()) != journal || len(e.snapshots("")) != snaps {
		t.Fatalf("the dry run wrote something")
	}
	if len(plan.Reverted) != 3 || len(plan.Skipped) != 1 || plan.Skipped[0].Seq != contested.Seq ||
		plan.Skipped[0].Reason != "conflict" || plan.Snapshot != "" || plan.Rev != e.svc.Rev() {
		t.Fatalf("plan: %+v", plan)
	}

	// A plan for a tree that has moved on since is refused.
	e.apply("béla", edit("I5", Facts{BirthPlace: Str("Eger")}))
	var stale *StaleError
	if _, err := e.svc.RevertByAt("admin", "zoli", since, plan.Rev); !errors.As(err, &stale) || stale.Current != e.svc.Rev() {
		t.Fatalf("revert at an old revision: %v", err)
	}
	plan, err = e.svc.PlanRevertBy("zoli", since)
	if err != nil {
		t.Fatal(err)
	}
	real, err := e.svc.RevertByAt("admin", "zoli", since, plan.Rev)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(real.Reverted, plan.Reverted) || !reflect.DeepEqual(real.Skipped, plan.Skipped) {
		t.Errorf("the real run is not the dry run:\nplan %+v\nreal %+v", plan, real)
	}
	if real.Snapshot == "" || real.Rev != e.svc.Rev() {
		t.Errorf("real run: %+v", real)
	}
	// Nothing left but the contested change; the dry run says so too.
	again, err := e.svc.PlanRevertBy("zoli", since)
	if err != nil || len(again.Reverted) != 0 || len(again.Skipped) != 1 {
		t.Errorf("plan after the revert: %+v %v", again, err)
	}
	e.consistent()
}

// The dry run sees what an earlier revert of the same run did: two edits of
// one person, reverted newest first, both succeed on the copy as they do in
// the file; and a change from before an import is "replaced" in both.
func TestPlanRevertBySeesItsOwnSteps(t *testing.T) {
	e := small(t)
	since := e.clock.Now()
	old := e.apply("anna", edit("I4", Facts{BirthPlace: Str("Pécs")}))
	e.load("admin", "small.ged", readFixture(t, "small.ged"))
	e.apply("anna", edit("I4", Facts{BirthPlace: Str("Győr")}))
	e.apply("anna", edit("I4", Facts{BirthPlace: Str("Sopron")}))
	e.apply("anna", edit("I4", Facts{DeathPlace: Str("Sopron")}))
	plan, err := e.svc.PlanRevertBy("anna", since)
	if err != nil {
		t.Fatal(err)
	}
	real, err := e.svc.RevertByAt("admin", "anna", since, plan.Rev)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Reverted) != 3 || len(plan.Skipped) != 1 || plan.Skipped[0].Seq != old.Seq || plan.Skipped[0].Reason != "replaced" {
		t.Errorf("plan: %+v", plan)
	}
	if !reflect.DeepEqual(real.Reverted, plan.Reverted) || !reflect.DeepEqual(real.Skipped, plan.Skipped) {
		t.Errorf("plan %+v, real %+v", plan, real)
	}
	if p, _ := e.svc.Person("I4"); p.BirthPlace == "Győr" || p.BirthPlace == "Sopron" || p.DeathPlace == "Sopron" {
		t.Errorf("after the revert: %+v", p)
	}
}

func TestHistoryNamesPeopleAndFamilies(t *testing.T) {
	e := small(t)
	c := e.apply("zoli", addChildOf("I28", named("Kis", "Bence")))
	h, err := e.svc.History(HistoryQuery{Limit: 1})
	if err != nil || len(h) != 1 {
		t.Fatalf("history: %v %v", h, err)
	}
	if !contains(h[0].People, c.Change.Person) || len(h[0].Families) != 1 || h[0].Records != nil {
		t.Errorf("history entry: people %v families %v", h[0].People, h[0].Families)
	}
	for _, id := range append(append([]string{}, h[0].People...), h[0].Families...) {
		if !contains(h[0].Changed, id) {
			t.Errorf("%s is not in changed %v", id, h[0].Changed)
		}
	}
}

// fakePhoto stores a small file that looks like a JPEG and returns its id.
func (e *env) fakePhoto(text string) string {
	e.t.Helper()
	data := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte(text)...)
	id := hashOf(data)
	if err := e.st.WriteFile(mediaFile(id), data); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestTrashListRestoreAndPurge(t *testing.T) {
	e := small(t)
	kept, gone := e.fakePhoto("esküvői kép"), e.fakePhoto("ballagási kép")
	e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPhoto("I28", kept) })
	// A snapshot that mentions "kept" (and not "gone"): it must survive a
	// purge.
	if _, err := e.svc.Snapshot(); err != nil {
		t.Fatal(err)
	}
	e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPhoto("I27", gone) })
	e.clock.add(time.Hour)
	e.apply("béla", func(t *Tree) (ChangeSet, error) { return t.RemovePhoto("I28", kept) })
	e.apply("béla", func(t *Tree) (ChangeSet, error) { return t.RemovePhoto("I27", gone) })
	if e.has(mediaFile(kept)) || !e.has(trashedFile(kept)) || !e.svc.InTrash(kept) || e.svc.InTrash("nem-id") {
		t.Fatalf("the removed photo is not in the trash")
	}

	list, err := e.svc.Trash()
	if err != nil || len(list) != 2 {
		t.Fatalf("trash: %+v %v", list, err)
	}
	by := map[string]TrashedPhoto{}
	for _, p := range list {
		by[p.ID] = p
	}
	k, g := by[kept], by[gone]
	if k.Released == nil || k.Released.Actor != "béla" || !reflect.DeepEqual(k.Released.People, []string{"I28"}) ||
		k.Released.Op != "remove-photo" || k.Snapshots == 0 || !k.Trashed.Equal(e.clock.Now()) ||
		!k.PurgeFrom.Equal(k.Trashed.Add(30*24*time.Hour)) || k.Size == 0 {
		t.Errorf("trashed photo kept: %+v %+v", k, k.Released)
	}
	if g.Released == nil || !reflect.DeepEqual(g.Released.People, []string{"I27"}) {
		t.Errorf("trashed photo gone: %+v", g)
	}
	f, err := e.svc.OpenTrashed(kept)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(f)
	f.Close()
	if hashOf(data) != kept {
		t.Errorf("OpenTrashed gives other content")
	}
	if _, err := e.svc.OpenTrashed(strings.Repeat("0", 64)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("OpenTrashed of an unknown photo: %v", err)
	}

	// While béla can still undo the removal of "gone" (it is his latest
	// change), the photo stays: the undo needs it.
	rep, err := e.svc.PurgeTrash([]string{gone})
	if err != nil || len(rep.Purged) != 0 || len(rep.Kept) != 1 || rep.Kept[0].Reason != KeptUndo {
		t.Errorf("purge of a photo an undo needs: %+v %v", rep, err)
	}
	e.apply("béla", edit("I28", Facts{BirthPlace: Str("Pécs")}))

	// Purge now: the photo a snapshot mentions stays, with the reason.
	rep, err = e.svc.PurgeTrash([]string{kept, gone, gone, strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep.Purged, []string{gone}) || len(rep.Kept) != 2 ||
		rep.Kept[0].ID != kept || rep.Kept[0].Reason != KeptSnapshot || rep.Kept[0].Snapshots == 0 ||
		rep.Kept[1].Reason != KeptNotInTrash {
		t.Errorf("purge: %+v", rep)
	}
	if e.has(trashedFile(gone)) || !e.has(trashedFile(kept)) {
		t.Errorf("purge deleted the wrong files")
	}

	// Giving the photo to somebody brings it back from the trash.
	e.apply("admin", func(t *Tree) (ChangeSet, error) { return t.AddPhoto("I5", kept) })
	if !e.has(mediaFile(kept)) || e.has(trashedFile(kept)) {
		t.Errorf("the photo did not come back")
	}
	if list, _ := e.svc.Trash(); len(list) != 0 {
		t.Errorf("trash after: %+v", list)
	}
	if rep, err := e.svc.PurgeTrash(nil); err != nil || len(rep.Purged) != 0 || len(rep.Kept) != 0 {
		t.Errorf("purge of an empty trash: %+v %v", rep, err)
	}
	e.consistent()
}

// While the tree is read-only for an administrator nothing is purged.
func TestPurgeTrashRefusedWhileTheTreeIsInDoubt(t *testing.T) {
	e := newEnvWith(t, "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n0 @I1@ INDI\n1 NAME Kovács /Ilona/\n0 TRLR\n")
	if st := e.svc.Status(); st.State != StateNeedsAdmin || st.LoadProblem != LoadNotCanonical && st.LoadProblem != LoadUIDs {
		t.Fatalf("status: %+v", st)
	}
	if _, err := e.svc.PurgeTrash(nil); !errors.Is(err, ErrReadOnly) {
		t.Errorf("purge in needs-admin: %v", err)
	}
}

func TestStatusSaysWhyTheTreeIsReadOnly(t *testing.T) {
	for _, c := range []struct {
		name, ged, want string
	}{
		{"not canonical", "0 HEAD\r\n1 GEDC\r\n2 VERS 5.5.1\r\n0 TRLR\r\n", LoadNotCanonical},
		{"GEDCOM 7", "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 TRLR\n", LoadGedcomVersion},
		{"no _UID", "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ilona /Kovács/\n0 TRLR\n", LoadUIDs},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnvWith(t, c.ged)
			st := e.svc.Status()
			if st.State != StateNeedsAdmin || st.LoadProblem != c.want || st.LoadError == "" {
				t.Errorf("status: state %s problem %q error %q, want %s", st.State, st.LoadProblem, st.LoadError, c.want)
			}
		})
	}
	if st := small(t).svc.Status(); st.LoadProblem != "" || st.LoadError != "" {
		t.Errorf("a good tree: %+v", st)
	}
}

func TestImportPlanNamesTheCharacterSet(t *testing.T) {
	for file, want := range map[string]string{
		"enc-utf8.ged":    "UTF-8",
		"enc-cp1250.ged":  "Windows-1250",
		"enc-ansel.ged":   "ANSEL",
		"enc-utf16le.ged": "UTF-16LE",
		"enc-cp1252.ged":  "Windows-1252",
	} {
		raw, err := os.ReadFile("../../testdata/gedcom/" + file)
		if err != nil {
			t.Fatal(err)
		}
		e := newEnv(t)
		plan, err := e.svc.AnalyzeImport("admin", file, bytes.NewReader(raw), ImportOptions{})
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if plan.Charset != want {
			t.Errorf("%s: charset %q, want %q", file, plan.Charset, want)
		}
	}
	if gb, zb := newEnv(t).svc.ImportLimits(); gb != int64(gedcom.DefaultLimits().MaxBytes) || zb != DefaultMaxZipBytes || DefaultMaxZipBytes != 32<<20 {
		t.Errorf("import limits %d %d", gb, zb)
	}
}

// An announced size books only that much room: a small file is imported
// where the whole limit would not fit, and a stream longer than announced is
// refused as too large.
func TestImportBooksTheAnnouncedSize(t *testing.T) {
	upload := readFixture(t, "small.ged")
	size := int64(len(upload))
	sopt := store.Options{MinFree: -1, Caps: map[string]int64{store.DirImports: 2*size + 100}}
	e := openEnv(t, filepath.Join(t.TempDir(), "data"), &clock{t: testNow()}, sopt)
	var ie *ImportError
	if _, err := e.svc.AnalyzeImport("admin", "", bytes.NewReader(upload), ImportOptions{}); !errors.As(err, &ie) || ie.Code != ImportStorage {
		t.Fatalf("without a size the whole limit is booked: want storage-full, got %v", err)
	}
	plan, err := e.svc.AnalyzeImport("admin", "", bytes.NewReader(upload), ImportOptions{Size: size})
	if err != nil || plan.People == 0 {
		t.Fatalf("with its size: %v", err)
	}
	if _, err := e.svc.AnalyzeImport("admin", "", bytes.NewReader(upload), ImportOptions{Size: size - 10}); !errors.As(err, &ie) || ie.Code != ImportTooLarge {
		t.Errorf("longer than announced: %v", err)
	}
	if _, err := e.svc.AnalyzeImport("admin", "", bytes.NewReader(upload), ImportOptions{Size: DefaultMaxZipBytes + 1}); !errors.As(err, &ie) || ie.Code != ImportTooLarge {
		t.Errorf("announced over the limit: %v", err)
	}
}

// TestRevertByReadsTheJournalOnce: a change whose old records point to
// something the tree does not have (imported files hold such pointers) made
// RevertBy and its dry run read the whole journal again for each change
// they took back, under the tree's lock: thousands of changes times a
// journal of up to 80 MB.
func TestRevertByReadsTheJournalOnce(t *testing.T) {
	const n = 60
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Gergő%d /Bodnár/\n1 ASSO @I999@\n2 RELA Barát\n1 _UID 00000000-0000-4000-8000-%012d\n", i, i, i)
	}
	e := newEnvWith(t, ged(b.String()))
	since := e.clock.Now()
	for i := 1; i <= n; i++ {
		e.apply("zoli", edit(fmt.Sprintf("I%d", i), Facts{BirthPlace: Str("Rossz")}))
	}
	before := e.svc.journalReads.Load()
	plan, err := e.svc.PlanRevertBy("zoli", since)
	if err != nil || len(plan.Reverted) != n {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	planned := e.svc.journalReads.Load() - before
	before = e.svc.journalReads.Load()
	rep, err := e.svc.RevertByAt("admin", "zoli", since, plan.Rev)
	if err != nil || !reflect.DeepEqual(rep.Reverted, plan.Reverted) || len(rep.Skipped) != 0 {
		t.Fatalf("revert: %+v %v", rep, err)
	}
	reverted := e.svc.journalReads.Load() - before
	t.Logf("journal reads: dry run %d, revert %d (%d changes)", planned, reverted, n)
	if planned > 5 || reverted > 5 {
		t.Errorf("the journal was read %d times by the dry run and %d times by the revert of %d changes", planned, reverted, n)
	}
	e.consistent()
}
