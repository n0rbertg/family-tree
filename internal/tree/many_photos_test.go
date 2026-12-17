package tree

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// cpuTime is the processor time this test process has used so far, user
// and system. The tests below compare the work of one operation at two
// sizes by it rather than by the wall clock: other builds on the same host
// (two cores, several agents) stretch the wall-clock time of whichever run
// they overlap with, and made the comparison fail under load, while the
// processor time of this process is what the operation itself costs. The
// package's tests do not run in parallel, so nothing else of the process
// is busy meanwhile.
func cpuTime(t testing.TB) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatalf("getrusage: %v", err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// release closes the service and lets go of its tree at once (not at the
// end of the test), so that the next run's processor time does not include
// collecting garbage among this one's heap. Closing again is a no-op.
func (e *env) release() {
	e.close()
	e.svc.t, e.svc.recent = nil, nil
}

// manyPhotos is a GEDCOM file with one person whose record has n photos,
// each its own OBJE/FILE line, a file well within the import limits.
func manyPhotos(n int) []byte {
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n")
	b.WriteString("0 @I1@ INDI\n1 NAME Ferenc /Kerekes/\n1 SEX M\n")
	for i := 0; i < n; i++ {
		sum := sha256.Sum256([]byte(fmt.Sprint(i)))
		fmt.Fprintf(&b, "1 OBJE\n2 FILE media/%s.jpg\n3 FORM jpg\n", hex.EncodeToString(sum[:]))
	}
	b.WriteString("0 TRLR\n")
	return []byte(b.String())
}

// manyPhotosRun imports the file through the service (analysis and
// confirmation) and then edits the person once, and returns the processor
// time (cpuTime) the import, the edit and the new order of the photos took.
func manyPhotosRun(t *testing.T, n int) (imp, edited, ordered time.Duration) {
	t.Helper()
	e := newEnv(t)
	defer e.release()
	data := manyPhotos(n)
	runtime.GC()
	start := cpuTime(t)
	plan, err := e.svc.AnalyzeImport("admin", "", bytes.NewReader(data), ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CommitImport("admin", plan.Token); err != nil {
		t.Fatal(err)
	}
	imp = cpuTime(t) - start
	if got := len(e.svc.t.MediaIDs()); got != n {
		t.Fatalf("%d photos referenced, want %d", got, n)
	}
	given := "Nagy"
	runtime.GC()
	start = cpuTime(t)
	e.apply("admin", edit("I1", Facts{Given: &given}))
	edited = cpuTime(t) - start
	// The photos in the opposite order: each photo line was looked up
	// in the record, taken out and put back one by one.
	photos := e.svc.t.photosOf(e.svc.t.people["I1"].rec)
	ids := make([]string, len(photos))
	for i, p := range photos {
		ids[len(photos)-1-i] = p.ID
	}
	runtime.GC()
	start = cpuTime(t)
	e.apply("admin", func(tr *Tree) (ChangeSet, error) { return tr.OrderPhotos("I1", ids) })
	ordered = cpuTime(t) - start
	if got := e.svc.t.photosOf(e.svc.t.people["I1"].rec); got[0].ID != ids[0] || !got[0].Main {
		t.Fatalf("n=%d: the order did not take", n)
	}
	return imp, edited, ordered
}

// TestManyPhotosInOneRecordIsNotQuadratic: one person with 100,000 photo
// lines (10 MB) kept the server busy for most of a minute on the import's
// analysis, again on its confirmation, and on every later save of that
// person, which holds the tree's write lock: every FILE line was looked up
// in the list of the ones before it. The test uses 40,000.
//
// Each size runs twice, the two in turns, and the cheaper of its two runs
// counts: what is left of the noise (the garbage collector, the first run
// warming caches) then lands on both sizes alike. The bounds are the ones
// the wall-clock version had.
func TestManyPhotosInOneRecordIsNotQuadratic(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	type run struct{ imp, edit, order time.Duration }
	best := func(a, b run) run {
		return run{min(a.imp, b.imp), min(a.edit, b.edit), min(a.order, b.order)}
	}
	measure := func(n int) run {
		var r run
		r.imp, r.edit, r.order = manyPhotosRun(t, n)
		return r
	}
	small, big := measure(5_000), measure(40_000)
	small, big = best(small, measure(5_000)), best(big, measure(40_000))
	t.Logf("processor time: 5,000 photos: import %v, edit %v, order %v; 40,000 photos: import %v, edit %v, order %v",
		small.imp, small.edit, small.order, big.imp, big.edit, big.order)
	// Linear is 8; quadratic is 64. Small runs are noisy (and -race slows
	// everything down several times), hence the room, and absolute bounds
	// besides.
	if big.imp > 24*small.imp+2*time.Second || big.imp > 90*time.Second {
		t.Errorf("import: 40,000 photos took %v, 5,000 took %v: not linear", big.imp, small.imp)
	}
	if big.edit > 24*small.edit+2*time.Second || big.edit > 60*time.Second {
		t.Errorf("edit: 40,000 photos took %v, 5,000 took %v: not linear", big.edit, small.edit)
	}
	if big.order > 24*small.order+2*time.Second || big.order > 60*time.Second {
		t.Errorf("order: 40,000 photos took %v, 5,000 took %v: not linear", big.order, small.order)
	}
}

// photoLookup answers the same whether it lists the folder (many ids) or
// looks each photo up (few).
func TestPhotoLookupListsOrLooks(t *testing.T) {
	e := newEnv(t)
	inMedia := e.fakePhoto("esküvői kép")
	other := e.fakePhoto("ballagás")
	if err := e.st.Rename(mediaFile(other), trashedFile(other)); err != nil {
		t.Fatal(err)
	}
	absent := strings.Repeat("ab", 32)
	for _, n := range []int{1, listFrom, 10 * listFrom} {
		media, trash := e.svc.photoLookup("media", n), e.svc.photoLookup("trash", n)
		if !media(inMedia) || media(other) || media(absent) || trash(inMedia) || !trash(other) || trash(absent) {
			t.Errorf("n=%d: wrong answers", n)
		}
	}
}

// manyPhotoRecords is a GEDCOM file with one person whose record has n
// photo lines in pointer form ("1 OBJE @Oj@"), each to an OBJE record of its
// own, all with the same photo.
func manyPhotoRecords(n int, id string) []byte {
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n")
	b.WriteString("0 @I1@ INDI\n1 NAME Ferenc /Kerekes/\n1 SEX M\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "1 OBJE @O%d@\n", i)
	}
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "0 @O%d@ OBJE\n1 FILE media/%s.jpg\n2 FORM jpg\n", i, id)
	}
	b.WriteString("0 TRLR\n")
	return []byte(b.String())
}

// manyPhotoRecordsRun imports the file and returns the processor time
// (cpuTime) of one operation on it.
func manyPhotoRecordsRun(t *testing.T, n int, op func(photo string) func(*Tree) (ChangeSet, error)) time.Duration {
	t.Helper()
	e := newEnv(t)
	defer e.release()
	photo := e.fakePhoto("egy kép")
	data := manyPhotoRecords(n, photo)
	plan, err := e.svc.AnalyzeImport("admin", "", bytes.NewReader(data), ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CommitImport("admin", plan.Token); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	start := cpuTime(t)
	e.apply("admin", op(photo))
	took := cpuTime(t) - start
	if e.svc.t.MediaReferenced(photo) {
		t.Fatalf("n=%d: the photo is still referenced", n)
	}
	if got := len(e.svc.t.doc.RecordsWithTag(tagOBJE)); got != 0 {
		t.Fatalf("n=%d: %d OBJE records left", n, got)
	}
	return took
}

// TestManyPhotoRecordsAreNotQuadratic: the same as above (processor time,
// the cheaper of two runs per size) with the photos as OBJE records. Removing the photo, or deleting the person, looked every
// record up in the list of the ones before it, walked the whole file once
// per record to see whether anybody else still pointed to it, and searched
// the file for each record it took out, all under the tree's write lock:
// 100,000 records did not finish in six minutes.
func TestManyPhotoRecordsAreNotQuadratic(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	ops := []struct {
		name string
		op   func(photo string) func(*Tree) (ChangeSet, error)
	}{
		{"remove-photo", func(photo string) func(*Tree) (ChangeSet, error) {
			return func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto("I1", photo) }
		}},
		{"delete-person", func(string) func(*Tree) (ChangeSet, error) {
			return func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson("I1") }
		}},
	}
	for _, o := range ops {
		small := manyPhotoRecordsRun(t, 5_000, o.op)
		big := manyPhotoRecordsRun(t, 40_000, o.op)
		small = min(small, manyPhotoRecordsRun(t, 5_000, o.op))
		big = min(big, manyPhotoRecordsRun(t, 40_000, o.op))
		t.Logf("%s: processor time: 5,000 records %v, 40,000 records %v", o.name, small, big)
		// Linear is 8; quadratic is 64. Hence the room, as above.
		if big > 24*small+2*time.Second || big > 60*time.Second {
			t.Errorf("%s: 40,000 records took %v, 5,000 took %v: not linear", o.name, big, small)
		}
	}
}
