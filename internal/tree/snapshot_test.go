package tree

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"familytree/internal/store"
)

const day = 24 * time.Hour

func gunzip(t testing.TB, data string) string {
	t.Helper()
	zr, err := gzip.NewReader(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func (e *env) maintain() MaintainReport {
	e.t.Helper()
	rep, err := e.svc.Maintain()
	if err != nil {
		e.t.Fatalf("Maintain: %v", err)
	}
	return rep
}

func (e *env) snapshots(kind string) []SnapshotInfo {
	e.t.Helper()
	all, err := e.svc.Snapshots()
	if err != nil {
		e.t.Fatal(err)
	}
	var out []SnapshotInfo
	for _, s := range all {
		if kind == "" || s.Kind == kind {
			out = append(out, s)
		}
	}
	return out
}

func TestDailySnapshot(t *testing.T) {
	e := newEnv(t)
	// Nothing to snapshot before there is a tree.
	if rep := e.maintain(); rep.Snapshot != "" || len(e.snapshots("")) != 0 {
		t.Fatalf("a snapshot of nothing: %+v", rep)
	}
	e.load("admin", "small.ged", readFixture(t, "small.ged"))
	e.clock.add(90 * time.Minute)

	rep := e.maintain()
	if rep.Snapshot != "20261213T133000.000Z-daily.ged.gz" {
		t.Fatalf("first daily snapshot: %+v", rep)
	}
	if got := gunzip(t, e.disk("snapshots/"+rep.Snapshot)); got != e.disk(TreeFile) {
		t.Errorf("the snapshot is not tree.ged, gzipped")
	}
	raw, err := e.svc.ReadSnapshot(rep.Snapshot)
	if err != nil || string(raw) != e.disk(TreeFile) {
		t.Errorf("ReadSnapshot: %v", err)
	}
	list := e.snapshots("")
	if len(list) != 2 || list[0].Name != rep.Snapshot || list[0].Kind != SnapshotDaily || list[0].Size == 0 ||
		!list[0].Time.Equal(e.clock.Now()) || list[1].Kind != SnapshotForced || list[1].Reason != "import" {
		t.Errorf("snapshot list: %+v", list)
	}

	// One a day: a change later the same day does not make another.
	e.clock.add(time.Hour)
	e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	if rep := e.maintain(); rep.Snapshot != "" {
		t.Errorf("a second daily snapshot on the same day: %+v", rep)
	}
	// The next day it is due, and holds the change.
	e.clock.add(day)
	rep = e.maintain()
	if rep.Snapshot == "" || !strings.Contains(gunzip(t, e.disk("snapshots/"+rep.Snapshot)), "2 PLAC Győr\n") {
		t.Errorf("the next day's snapshot: %+v", rep)
	}
	// Days on which nothing changed add nothing.
	for range 5 {
		e.clock.add(day)
		if rep := e.maintain(); rep.Snapshot != "" {
			t.Errorf("a snapshot of an unchanged tree: %+v", rep)
		}
	}
	if n := len(e.snapshots(SnapshotDaily)); n != 2 {
		t.Errorf("%d daily snapshots, want 2", n)
	}
	// After a restart the rule is the same: the snapshots are the memory.
	e = e.reopen()
	if rep := e.maintain(); rep.Snapshot != "" {
		t.Errorf("a snapshot after a restart without a change: %+v", rep)
	}
}

// Snapshot retention: 60 daily snapshots are kept.
func TestSnapshotRetention(t *testing.T) {
	e := small(t)
	if o := e.svc.opt; o.KeepDaily != 60 || o.KeepForced != 20 || o.KeepImports != 5 || o.TrashGrace != 30*day {
		t.Fatalf("defaults: %+v", o)
	}
	var names []string
	for i := range 75 {
		e.clock.add(day)
		e.apply("anna", edit("I28", Facts{BirthPlace: Str("Hely " + strconv.Itoa(i))}))
		rep := e.maintain()
		if rep.Snapshot == "" {
			t.Fatalf("day %d: no daily snapshot", i)
		}
		names = append(names, rep.Snapshot)
		wantDeleted := 0
		if i >= 60 {
			wantDeleted = 1
		}
		if len(rep.SnapshotsDeleted) != wantDeleted || (wantDeleted == 1 && rep.SnapshotsDeleted[0] != names[i-60]) {
			t.Fatalf("day %d: deleted %v", i, rep.SnapshotsDeleted)
		}
	}
	daily := e.snapshots(SnapshotDaily)
	if len(daily) != 60 || daily[0].Name != names[74] || daily[59].Name != names[15] {
		t.Errorf("%d daily snapshots kept, newest %s, oldest %s", len(daily), daily[0].Name, daily[len(daily)-1].Name)
	}
	// The forced snapshot of the import is not counted with the daily ones.
	if forced := e.snapshots(SnapshotForced); len(forced) != 1 || forced[0].Reason != "import" {
		t.Errorf("forced snapshots: %+v", forced)
	}
	// The oldest kept one still restores.
	if _, err := e.svc.Restore("admin", names[15]); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.svc.Person("I28"); p.BirthPlace != "Hely 15" {
		t.Errorf("restored the wrong day: %q", p.BirthPlace)
	}
	if _, err := e.svc.Restore("admin", names[14]); !errors.Is(err, ErrNoSnapshot) {
		t.Errorf("restore of a deleted snapshot: %v", err)
	}
}

func TestForcedSnapshotRetention(t *testing.T) {
	e := small(t, func(o *ServiceOptions) { o.KeepForced = 3 })
	var names []string
	for range 5 {
		e.clock.add(time.Second)
		name, err := e.svc.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	// Two in the same millisecond get names of their own.
	twin, err := e.svc.Snapshot()
	if err != nil || twin == names[4] {
		t.Fatalf("second snapshot in the same instant: %q, %v", twin, err)
	}
	e.maintain()
	forced := e.snapshots(SnapshotForced)
	if len(forced) != 3 || forced[0].Name != twin || forced[2].Name != names[3] || forced[0].Reason != "manual" {
		t.Errorf("forced snapshots kept: %+v", forced)
	}
}

func TestRestore(t *testing.T) {
	e := small(t)
	first := e.disk(TreeFile)
	snap, err := e.svc.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	e.apply("anna", deletePerson("I28"))
	e.apply("béla", addChildOf("I27", named("Zsófia", "Kovács")))
	second, rev := e.disk(TreeFile), e.svc.Rev()

	// Names that are not snapshots never reach the disk.
	for _, name := range []string{"", "nincs", "../state/accounts.json", "../../etc/passwd", "20261213T120000.000Z-daily.ged.gz/../../tree.ged",
		"20191213T120000.000Z-forced-import.ged.gz"} {
		if _, err := e.svc.Restore("admin", name); !errors.Is(err, ErrNoSnapshot) {
			t.Errorf("Restore(%q): %v, want ErrNoSnapshot", name, err)
		}
		if _, err := e.svc.ReadSnapshot(name); !errors.Is(err, ErrNoSnapshot) {
			t.Errorf("ReadSnapshot(%q): %v, want ErrNoSnapshot", name, err)
		}
	}
	// A snapshot that does not hold a tree of ours is refused whole.
	for name, content := range map[string][]byte{
		"20200101T000000.000Z-forced-manual.ged.gz": []byte("ez nem gzip"),
		"20200102T000000.000Z-forced-manual.ged.gz": gz(t, "0 HEAD\r\n1 CHAR ANSEL\r\n0 TRLR\r\n"),
		"20200103T000000.000Z-forced-manual.ged.gz": gz(t, first)[:200],
	} {
		if err := os.WriteFile(filepath.Join(e.dir, store.DirSnapshots, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Restore("admin", name); !errors.Is(err, ErrSnapshotInvalid) {
			t.Errorf("Restore(%s): %v, want ErrSnapshotInvalid", name, err)
		}
	}
	if e.disk(TreeFile) != second || e.svc.Rev() != rev {
		t.Fatalf("a refused restore changed the tree")
	}

	rep, err := e.svc.Restore("admin", snap)
	if err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) != first {
		t.Errorf("the restored file is not byte-identical to the snapshot")
	}
	if rep.Rev != rev+1 || rep.People != 41 || rep.State != StateReady || rep.Snapshot == "" || rep.Snapshot == snap {
		t.Errorf("result: %+v", rep)
	}
	lines := e.lines()
	last := lines[len(lines)-1]
	if last.Kind != KindRestore || last.Actor != "admin" || last.Note != snap || last.Snapshot != rep.Snapshot || last.Records != nil ||
		last.Before != hashOf([]byte(second)) || last.After != hashOf([]byte(first)) {
		t.Errorf("journal entry: %+v", last)
	}
	// The photo of the person who was deleted is back with them.
	home, _ := e.svc.Person("I28")
	if !e.has(mediaFile(home.Photos[0].ID)) {
		t.Errorf("the photo did not come back with the restored tree")
	}
	// Changes from before the restore are not offered for undo: their
	// records are gone or different.
	if _, err := e.svc.Undo("béla", 0); err == nil {
		t.Errorf("undo of a change from before the restore went through")
	}
	// A restore is taken back by restoring what it replaced.
	if _, err := e.svc.Restore("admin", rep.Snapshot); err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) != second {
		t.Errorf("restoring the pre-restore snapshot does not give the tree back")
	}
	if e.has(mediaFile(home.Photos[0].ID)) || !e.has(trashedFile(home.Photos[0].ID)) {
		t.Errorf("the photo of the person deleted again is not in the trash")
	}
	// New people never get a number the restored tree had used.
	res := e.apply("anna", addChildOf("I27", named("Ádám", "Kovács")))
	if res.Change.Person != "I43" {
		t.Errorf("new person %s, want I43", res.Change.Person)
	}
	e.consistent()
}

func gz(t testing.TB, text string) []byte {
	t.Helper()
	out, err := gzipBytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Trash retention is tied to the snapshots: a removed photo is deleted for
// good only when the grace period is over and no snapshot that can still be
// restored mentions it.
func TestTrashRetention(t *testing.T) {
	e := small(t, func(o *ServiceOptions) { o.KeepDaily, o.TrashGrace = 3, 10*day })
	home, _ := e.svc.Person("I28")
	photo := home.Photos[0].ID
	d0 := e.maintain().Snapshot // holds the home person and the photo
	if d0 == "" {
		t.Fatal("no daily snapshot")
	}
	e.apply("anna", deletePerson("I28"))
	if !e.has(trashedFile(photo)) {
		t.Fatal("the photo is not in the trash")
	}
	// Something else put a file there too: its time starts when it is seen.
	stray := strings.Repeat("cd", 32)
	if err := e.st.WriteFile(trashedFile(stray), []byte{0xFF, 0xD8, 0xFF}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.WriteFile("trash/README.txt", []byte("nem kép")); err != nil {
		t.Fatal(err)
	}

	// Twelve days on which nothing else happens: the grace period is over,
	// but the snapshot of day 0 still mentions the photo.
	e.clock.add(12 * day)
	if rep := e.maintain(); len(rep.TrashPurged) != 0 || rep.Snapshot == "" {
		t.Fatalf("day 12: %+v", rep)
	}
	if !e.has(trashedFile(photo)) {
		t.Fatal("a photo a snapshot still needs was deleted")
	}
	// Two more days with changes: three daily snapshots are newer than day
	// 0, it is deleted, and with it the last mention of the photo. The
	// stray file has been seen for two days only.
	for i := range 2 {
		e.clock.add(day)
		e.apply("anna", edit("I27", Facts{BirthPlace: Str("Hely " + strconv.Itoa(i))}))
		rep := e.maintain()
		if i == 0 && (len(rep.SnapshotsDeleted) != 0 || len(rep.TrashPurged) != 0) {
			t.Fatalf("day 13: %+v", rep)
		}
		if i == 1 && (len(rep.SnapshotsDeleted) != 1 || rep.SnapshotsDeleted[0] != d0 || len(rep.TrashPurged) != 1 || rep.TrashPurged[0] != photo) {
			t.Fatalf("day 14: %+v", rep)
		}
	}
	if e.has(trashedFile(photo)) || strings.Contains(e.disk(trashFile), photo) {
		t.Errorf("the photo is still in the trash or on its list")
	}
	if !e.has(trashedFile(stray)) || !e.has("trash/README.txt") {
		t.Errorf("a file that was not due was deleted")
	}
	// Ten days after it was first seen the stray photo goes too; what is
	// not a photo is never touched.
	e.clock.add(9 * day)
	if rep := e.maintain(); len(rep.TrashPurged) != 1 || rep.TrashPurged[0] != stray {
		t.Errorf("day 23: %+v", rep)
	}
	if !e.has("trash/README.txt") {
		t.Errorf("a file that is not a photo was deleted from the trash")
	}
	e.consistent()
}

// As long as a snapshot can be restored, its photos can be too.
func TestTrashKeepsWhatSnapshotsNeed(t *testing.T) {
	e := small(t, func(o *ServiceOptions) { o.TrashGrace = 2 * day })
	home, _ := e.svc.Person("I28")
	photo := home.Photos[0].ID
	res := e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto("I28", photo) })
	if len(res.Change.ReleasedMedia) != 1 || !e.has(trashedFile(photo)) {
		t.Fatalf("removing the photo did not send it to the trash: %+v", res.Change)
	}
	// The only snapshot is the one of the empty tree before the import:
	// nothing mentions the photo, but the grace period protects the undo.
	e.clock.add(day)
	if rep := e.maintain(); len(rep.TrashPurged) != 0 {
		t.Fatalf("purged within the grace period: %+v", rep)
	}
	if _, err := e.svc.Undo("anna", res.Seq); err != nil {
		t.Fatal(err)
	}
	if !e.has(mediaFile(photo)) {
		t.Fatal("undo did not bring the photo back")
	}
	// Back in the tree: daily snapshots mention it from now on.
	e.clock.add(day)
	withPhoto := e.maintain().Snapshot
	e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto("I28", photo) })
	e.clock.add(40 * day)
	if rep := e.maintain(); len(rep.TrashPurged) != 0 {
		t.Fatalf("purged a photo a snapshot mentions: %+v", rep)
	}
	e = e.reopen() // the trash list is on disk
	if rep := e.maintain(); len(rep.TrashPurged) != 0 {
		t.Fatalf("purged after a restart: %+v", rep)
	}
	if _, err := e.svc.Restore("admin", withPhoto); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.svc.Person("I28"); len(p.Photos) == 0 || p.Photos[0].ID != photo || !e.has(mediaFile(photo)) {
		t.Errorf("the restored tree did not get its photo back")
	}
	e.consistent()
}

// A photo two people share stays in media/ until the last reference goes.
func TestSharedPhotoStaysUntilTheLastReference(t *testing.T) {
	e := small(t)
	home, _ := e.svc.Person("I28")
	photo := home.Photos[0].ID
	e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.AddPhoto("I27", photo) })
	e.apply("anna", deletePerson("I28"))
	if !e.has(mediaFile(photo)) || e.has(trashedFile(photo)) {
		t.Fatalf("a photo somebody still has went to the trash")
	}
	e.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto("I27", photo) })
	if e.has(mediaFile(photo)) || !e.has(trashedFile(photo)) {
		t.Fatalf("the photo nobody has is not in the trash")
	}
	e.consistent()
}

func writeTree(t testing.TB, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, TreeFile), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// If tree.ged fails validation at start, the service comes up read-only in
// a "needs admin" state instead of failing (a crash loop would help nobody).
func TestNeedsAdmin(t *testing.T) {
	uid := func(n int) string { return "1 _UID 22222222-0000-4000-8000-00000000000" + strconv.Itoa(n) + "\n" }
	oneSided := ged("0 @I1@ INDI\n1 NAME Rezső /Lakatos/\n" + uid(1) + "1 FAMS @F1@\n" +
		"0 @I2@ INDI\n1 NAME Dezső /Lakatos/\n" + uid(2) +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I2@\n")
	loop := loopFile()

	t.Run("repairable", func(t *testing.T) {
		e := small(t)
		e.close()
		writeTree(t, e.dir, oneSided)
		e = openEnv(t, e.dir, e.clock, e.sopt)

		st := e.svc.Status()
		if st.State != StateNeedsAdmin || st.Writable || st.People != 2 || st.LoadError != "" || len(st.Problems) == 0 || st.Problems[0].Code != ProblemOneSidedLink {
			t.Fatalf("status: %+v", st)
		}
		// Reading works: the family sees the tree as it is.
		if vm := e.svc.ViewModel(); len(vm.Persons) != 2 || vm.Rev != st.Rev {
			t.Errorf("view-model in needs-admin: %+v", vm)
		}
		if data, _, err := e.svc.Export(); err != nil || string(data) != oneSided {
			t.Errorf("export in needs-admin is not the file as it is: %v", err)
		}
		// Writing does not.
		rev := e.svc.Rev()
		if _, err := e.svc.Apply("anna", rev, edit("I1", Facts{BirthPlace: Str("Győr")})); !errors.Is(err, ErrReadOnly) {
			t.Errorf("edit in needs-admin: %v, want ErrReadOnly", err)
		}
		if _, err := e.svc.Undo("admin", 0); !errors.Is(err, ErrReadOnly) && !errors.Is(err, ErrNothingToUndo) {
			t.Errorf("undo in needs-admin: %v", err)
		}
		if _, err := e.svc.StartWithYourself("admin", named("Ilona", "Szűcs")); err == nil {
			t.Errorf("start-with-yourself in needs-admin went through")
		}
		if _, err := e.svc.RevertBy("admin", "anna", time.Time{}); !errors.Is(err, ErrReadOnly) {
			t.Errorf("revert in needs-admin: %v, want ErrReadOnly", err)
		}
		if e.disk(TreeFile) != oneSided {
			t.Fatalf("the file was changed while read-only")
		}
		// Maintain still runs, and snapshots the file as it is.
		e.clock.add(day)
		if rep := e.maintain(); rep.Snapshot == "" || gunzip(t, e.disk("snapshots/"+rep.Snapshot)) != oneSided {
			t.Errorf("daily snapshot in needs-admin: %+v", rep)
		}

		// The administrator repairs it.
		rep, err := e.svc.RepairTree("admin")
		if err != nil {
			t.Fatal(err)
		}
		if rep.State != StateReady || rep.People != 2 || len(rep.Repairs) != 1 || rep.Repairs[0].Code != RepairLinkCompleted || rep.Repairs[0].Stage != "tree" {
			t.Errorf("repair report: %+v", rep)
		}
		if got, err := e.svc.ReadSnapshot(rep.Snapshot); err != nil || string(got) != oneSided || !strings.Contains(rep.Snapshot, "-forced-repair") {
			t.Errorf("the file as it was is not kept as a forced snapshot: %q, %v", rep.Snapshot, err)
		}
		if !strings.Contains(e.disk(TreeFile), "1 FAMC @F1@\n") {
			t.Errorf("the link was not completed in the file")
		}
		lines := e.lines()
		if last := lines[len(lines)-1]; last.Kind != KindRepair || last.Actor != "admin" || last.Snapshot != rep.Snapshot {
			t.Errorf("journal entry: %+v", last)
		}
		e.apply("anna", edit("I1", Facts{BirthPlace: Str("Győr")}))
		// A second repair finds nothing to do and writes nothing.
		n := len(e.lines())
		if rep, err := e.svc.RepairTree("admin"); err != nil || len(rep.Repairs) != 0 || len(e.lines()) != n {
			t.Errorf("repair of a good tree: %+v, %v", rep, err)
		}
		e.consistent()
	})

	t.Run("not repairable", func(t *testing.T) {
		e := small(t)
		good := e.disk(TreeFile)
		snap, err := e.svc.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		e.close()
		writeTree(t, e.dir, loop)
		e = openEnv(t, e.dir, e.clock, e.sopt)
		st := e.svc.Status()
		if st.State != StateNeedsAdmin || st.Writable || st.People != 2 {
			t.Fatalf("status: %+v", st)
		}
		found := false
		for _, p := range st.Problems {
			found = found || p.Code == ProblemCycle
		}
		if !found {
			t.Errorf("the problems do not name the loop: %+v", st.Problems)
		}
		n := len(e.lines())
		rep, err := e.svc.RepairTree("admin")
		if !errors.Is(err, ErrReadOnly) || len(rep.Problems) == 0 || rep.State != StateNeedsAdmin {
			t.Errorf("repair of a loop: %+v, %v", rep, err)
		}
		if e.disk(TreeFile) != loop || len(e.lines()) != n {
			t.Errorf("the failed repair wrote something")
		}
		// The way out: back to a snapshot.
		back, err := e.svc.Restore("admin", snap)
		if err != nil {
			t.Fatal(err)
		}
		if back.State != StateReady || e.disk(TreeFile) != good || !e.svc.Status().Writable {
			t.Errorf("after the restore: %+v", back)
		}
		// What was there is kept, and can be looked at.
		if raw, err := e.svc.ReadSnapshot(back.Snapshot); err != nil || string(raw) != loop {
			t.Errorf("the replaced file is not in the pre-restore snapshot: %v", err)
		}
		e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
		e.consistent()
	})

	t.Run("not canonical", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		crlf := strings.ReplaceAll(string(readFixture(t, "small.ged")), "\n", "\r\n")
		writeTree(t, dir, crlf)
		e := openEnv(t, dir, &clock{t: testNow()}, store.Options{MinFree: -1})
		st := e.svc.Status()
		if st.State != StateNeedsAdmin || st.Writable || st.People != 41 || !strings.Contains(st.LoadError, "canonical") {
			t.Fatalf("status: %+v", st)
		}
		sameViewModel(t, e.svc.ViewModel(), "small.viewmodel.json")
		if _, err := e.svc.Apply("anna", AnyRev, edit("I28", Facts{BirthPlace: Str("Győr")})); !errors.Is(err, ErrReadOnly) {
			t.Errorf("edit of a file we did not write: %v", err)
		}
		if e.disk(TreeFile) != crlf {
			t.Fatalf("the file was touched")
		}
		rep, err := e.svc.RepairTree("admin")
		if err != nil {
			t.Fatal(err)
		}
		if rep.State != StateReady || len(rep.Repairs) == 0 || rep.Repairs[0].Stage != "file" {
			t.Errorf("repair report: %+v", rep)
		}
		if strings.Contains(e.disk(TreeFile), "\r") {
			t.Errorf("the repaired file still has CRLF")
		}
		sameViewModel(t, e.svc.ViewModel(), "small.viewmodel.json")
		if errs := strictCheck([]byte(e.disk(TreeFile))); len(errs) != 0 {
			t.Errorf("strict check of the repaired file: %v", errs)
		}
		// The CRLF original is kept, though it cannot be restored as is.
		if raw, err := e.svc.ReadSnapshot(rep.Snapshot); err != nil || string(raw) != crlf {
			t.Errorf("the original is not in the snapshot: %v", err)
		}
		if _, err := e.svc.Restore("admin", rep.Snapshot); !errors.Is(err, ErrSnapshotInvalid) {
			t.Errorf("restore of a file that is not canonical: %v", err)
		}
		e.consistent()
	})

	t.Run("not a tree at all", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		garbage := "\x00\x01\x02 ez nem GEDCOM\n"
		writeTree(t, dir, garbage)
		e := openEnv(t, dir, &clock{t: testNow()}, store.Options{MinFree: -1})
		st := e.svc.Status()
		if st.State != StateNeedsAdmin || st.Writable || st.People != 0 || st.LoadError == "" {
			t.Fatalf("status: %+v", st)
		}
		if vm := e.svc.ViewModel(); len(vm.Persons) != 0 {
			t.Errorf("people out of garbage: %+v", vm)
		}
		if _, err := e.svc.StartWithYourself("admin", named("Ilona", "Szűcs")); !errors.Is(err, ErrReadOnly) {
			t.Errorf("start over garbage: %v, want ErrReadOnly", err)
		}
		if _, err := e.svc.RepairTree("admin"); !errors.Is(err, ErrImport) {
			t.Errorf("repair of garbage: %v", err)
		}
		if e.disk(TreeFile) != garbage {
			t.Fatal("the file was touched")
		}
		// The way out: import a tree. The garbage is kept as a snapshot.
		rep := e.load("admin", "small.ged", readFixture(t, "small.ged"))
		if rep.State != StateReady || rep.People != 41 {
			t.Errorf("import over garbage: %+v", rep)
		}
		if raw, err := e.svc.ReadSnapshot(rep.Snapshot); err != nil || string(raw) != garbage {
			t.Errorf("the replaced file is not in the snapshot: %v", err)
		}
		e.consistent()
	})
}

// The file a snapshot holds is read with a limit.
func TestSnapshotSizeLimit(t *testing.T) {
	old := maxSnapshotBytes
	maxSnapshotBytes = 1 << 20
	defer func() { maxSnapshotBytes = old }()

	e := small(t)
	if _, err := e.svc.Restore("admin", e.snapshots("")[0].Name); err != nil {
		t.Fatalf("a snapshot under the limit: %v", err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	chunk := bytes.Repeat([]byte("0 @N1@ NOTE x\n"), 1<<12)
	for written := int64(0); written <= maxSnapshotBytes; written += int64(len(chunk)) {
		if _, err := zw.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	zw.Close()
	name := "20200101T000000.000Z-forced-manual.ged.gz"
	if err := os.WriteFile(filepath.Join(e.dir, store.DirSnapshots, name), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Restore("admin", name); !errors.Is(err, ErrSnapshotInvalid) || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("restore of an oversized snapshot: %v, want ErrSnapshotInvalid for its size", err)
	}
}
