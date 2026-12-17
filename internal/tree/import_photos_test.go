package tree

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"familytree/internal/store"
)

// A ZIP import books only each photo's own size in media/ while it copies
// it, as the analysis counts it: with less than MaxMediaBytes (32 MiB) free
// but room for the photos, the confirmation must not answer storage-full.
func TestZipImportBooksOnlyThePhotosOwnSize(t *testing.T) {
	a := small(t)
	var buf bytes.Buffer
	info, err := a.svc.ExportZIP(&buf)
	if err != nil || info.Photos == 0 {
		t.Fatalf("export: %+v %v", info, err)
	}
	var total int64
	for id := range a.mediaOnDisk() {
		total += int64(len(a.disk(mediaFile(id))))
	}
	sopt := store.Options{MinFree: -1, Caps: map[string]int64{store.DirMedia: total + 4096}}
	b := openEnv(t, filepath.Join(t.TempDir(), "data"), &clock{t: testNow()}, sopt)
	plan, err := b.analyse("admin", "export.zip", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.svc.CommitImport("admin", plan.Token); err != nil {
		t.Fatalf("confirm with room for the photos but not for 32 MiB: %v", err)
	}
	if got := len(b.mediaOnDisk()); got != info.Photos {
		t.Errorf("%d photos stored, want %d", got, info.Photos)
	}
}

// An import turns the file into a tree only while it holds Exclusive (the
// photo pipeline's decode slot), in the analysis and in the confirmation,
// and lets go afterwards. When it cannot get it in time, the import is
// refused as busy and nothing changes.
func TestImportHoldsExclusive(t *testing.T) {
	var held, taken atomic.Int32
	free := make(chan struct{}, 1)
	free <- struct{}{}
	e := small(t, func(o *ServiceOptions) {
		o.Exclusive = func(ctx context.Context) (func(), error) {
			select {
			case <-free:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			held.Add(1)
			taken.Add(1)
			return func() { held.Add(-1); free <- struct{}{} }, nil
		}
	})
	upload := []byte(e.disk(TreeFile))
	taken.Store(0) // small loads its fixture by an import too
	e.load("admin", "a.ged", upload)
	if taken.Load() != 2 || held.Load() != 0 {
		t.Errorf("Exclusive taken %d times (want 2: analysis and confirmation), %d still held", taken.Load(), held.Load())
	}

	// The slot is busy (a photo is being decoded) and stays so.
	<-free
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	before := e.disk(TreeFile)
	_, err := e.svc.AnalyzeImport("admin", "b.ged", bytes.NewReader(upload), ImportOptions{Context: ctx})
	var ie *ImportError
	if !errors.As(err, &ie) || ie.Code != ImportBusy {
		t.Fatalf("analysis while the slot is busy: %v, want ImportBusy", err)
	}
	if e.disk(TreeFile) != before || e.svc.pending != nil {
		t.Errorf("a busy analysis changed something")
	}
	free <- struct{}{}
}

// The administrator cannot purge a photo that an undo still needs, and an
// undo or revert whose photo is gone anyway (deleted from the trash) is
// refused instead of leaving the person with a photo that cannot be shown.
func TestUndoAndRevertRefuseAPhotoThatIsGone(t *testing.T) {
	e := small(t)
	id := e.fakePhoto("keresztelői kép")
	e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPhoto("I28", id) })
	e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.RemovePhoto("I28", id) })
	if !e.has(trashedFile(id)) {
		t.Fatal("the removed photo is not in the trash")
	}
	rep, err := e.svc.PurgeTrash(nil)
	if err != nil || len(rep.Purged) != 0 || len(rep.Kept) != 1 || rep.Kept[0].Reason != KeptUndo {
		t.Fatalf("purge-now of a photo zoli can still undo: %+v %v", rep, err)
	}

	// Gone all the same (a purge by an older version, a hand on the disk).
	if err := e.st.Remove(trashedFile(id)); err != nil {
		t.Fatal(err)
	}
	before, rev := e.disk(TreeFile), e.svc.Rev()
	_, err = e.svc.Undo("zoli", 0)
	if !errors.Is(err, ErrPhotoGone) || !errors.Is(err, ErrConflict) {
		t.Fatalf("undo of the removal of a photo that is gone: %v, want ErrPhotoGone", err)
	}
	if e.disk(TreeFile) != before || e.svc.Rev() != rev {
		t.Errorf("the refused undo changed the tree")
	}
	plan, err := e.svc.PlanRevertBy("zoli", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.RevertBy("admin", "zoli", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []RevertReport{plan, got} {
		if len(r.Skipped) == 0 || r.Skipped[0].Reason != "photo-gone" {
			t.Errorf("revert of the removal: %+v, want it skipped as photo-gone", r)
		}
	}
	if p, _ := e.svc.Person("I28"); len(p.Photos) > 0 && p.Photos[0].ID == id {
		t.Errorf("the person has a photo that is gone")
	}
	e.consistent()
}

// A photo uploaded again while its earlier copy lies in the trash ends up
// once, in media/: the trash copy is dropped when the tree refers to the
// photo again, and by Maintain when both copies are found.
func TestReuploadOfATrashedPhoto(t *testing.T) {
	e := small(t)
	id := e.fakePhoto("ballagás 1964")
	e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPhoto("I28", id) })
	e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.RemovePhoto("I28", id) })
	if e.has(mediaFile(id)) || !e.has(trashedFile(id)) {
		t.Fatal("not in the trash")
	}
	if again := e.fakePhoto("ballagás 1964"); again != id {
		t.Fatal("not the same id")
	}
	e.apply("anna", func(t *Tree) (ChangeSet, error) { return t.AddPhoto("I5", id) })
	if !e.has(mediaFile(id)) || e.has(trashedFile(id)) {
		t.Errorf("after the upload was attached: media %v, trash %v; want only media", e.has(mediaFile(id)), e.has(trashedFile(id)))
	}
	if list, _ := e.svc.Trash(); len(list) != 0 {
		t.Errorf("trash list: %+v", list)
	}

	// Both copies found by the housekeeping (left by an older version).
	if err := e.st.WriteFile(trashedFile(id), []byte(e.disk(mediaFile(id)))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Maintain(); err != nil {
		t.Fatal(err)
	}
	if !e.has(mediaFile(id)) || e.has(trashedFile(id)) {
		t.Errorf("after Maintain: media %v, trash %v; want only media", e.has(mediaFile(id)), e.has(trashedFile(id)))
	}
	e.consistent()
}

// mediaNames finds what the regular expression it replaced found.
func TestMediaNames(t *testing.T) {
	re := regexp.MustCompile(`[0-9A-Fa-f]{64}\.[Jj][Pp][Gg]`)
	a, b := strings.Repeat("ab", 32), strings.Repeat("0F", 32)
	text := "2 FILE media/" + a + ".jpg\n2 FILE C:\\x\\" + b + ".JPG\n" +
		"2 FILE media/" + a + ".jpg\n2 FILE " + strings.Repeat("1", 70) + ".Jpg\n" +
		"2 FILE " + strings.Repeat("9", 63) + ".jpg\n2 NOTE ." + a + ".jp\n" + a + ".jpg"
	var want []string
	seen := map[string]bool{}
	for _, m := range re.FindAllString(text, -1) {
		id := strings.ToLower(m[:64])
		if !seen[id] {
			seen[id] = true
			want = append(want, id)
		}
	}
	if got := mediaNames([]byte(text)); !reflect.DeepEqual(got, want) {
		t.Errorf("mediaNames:\n got %v\nwant %v", got, want)
	}
}

// A tree file beyond what Open reads back is refused as too large, never
// saved: an import with the code too-large, a save with ErrTreeTooLarge.
func TestCanonicalFits(t *testing.T) {
	big := bytes.Repeat([]byte("0 @I1@ INDI\n"), (20<<20)/12+1)
	err := canonicalFits(big)
	var ie *ImportError
	if !errors.As(err, &ie) || ie.Code != ImportTooLarge || !errors.Is(err, ErrTreeTooLarge) {
		t.Errorf("20 MiB and more: %v", err)
	}
	lines := bytes.Repeat([]byte("1\n"), 1_000_001)
	if err := canonicalFits(lines); !errors.Is(err, ErrTreeTooLarge) {
		t.Errorf("a million lines and one: %v", err)
	}
	recs := bytes.Repeat([]byte("0 @I1@ INDI\n"), 200_001)
	if err := canonicalFits(recs); !errors.Is(err, ErrTreeTooLarge) {
		t.Errorf("200,000 records and one: %v", err)
	}
	if err := canonicalFits(recs[len("0 @I1@ INDI\n"):]); err != nil {
		t.Errorf("200,000 records: %v", err)
	}
	if err := canonicalFits([]byte("0 HEAD\n0 TRLR\n")); err != nil {
		t.Errorf("a small file: %v", err)
	}
}

// Hold names the photos the kept snapshots need besides the tree's own, for
// the backup's manifest.
func TestHoldListsSnapshotPhotos(t *testing.T) {
	e := small(t)
	id := e.fakePhoto("anyakönyvi kivonat")
	e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.AddPhoto("I28", id) })
	if _, err := e.svc.Snapshot(); err != nil {
		t.Fatal(err)
	}
	e.apply("zoli", func(t *Tree) (ChangeSet, error) { return t.RemovePhoto("I28", id) })
	var h Held
	if err := e.svc.Hold(func(got Held) error { h = got; return nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.SnapshotMedia, []string{id}) {
		t.Errorf("snapshot photos: %v, want [%s]", h.SnapshotMedia, id)
	}
	for _, m := range h.Media {
		if m == id {
			t.Errorf("the removed photo is listed as the tree's")
		}
	}
}
