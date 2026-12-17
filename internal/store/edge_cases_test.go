package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file renamed onto itself is still there and still counted once.
func TestRenameOntoItselfKeepsTheBooks(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{Quota: 100000})
	mustWrite(t, s, "media/a.jpg", make([]byte, 5000))
	for range 3 {
		if err := s.Rename("media/a.jpg", "media/a.jpg"); err != nil {
			t.Fatalf("rename onto itself: %v", err)
		}
	}
	if got := s.Usage().Folders[DirMedia].Used; got != 5000 {
		t.Errorf("media holds %d bytes after renaming a file onto itself, want 5000", got)
	}
	if got := len(mustRead(t, s, "media/a.jpg")); got != 5000 {
		t.Errorf("the file is %d bytes after renaming it onto itself", got)
	}
	checkAccounting(t, s)
	// The books still refuse what does not fit, which a negative count
	// would let through.
	wantErr(t, s.WriteFile("media/b.jpg", make([]byte, 99000)), ErrQuota, "a write over the quota")
	// A file that is not there is still an error.
	if err := s.Rename("media/none.jpg", "media/none.jpg"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("renaming a missing file onto itself: %v", err)
	}
}

// When only the flush of the folder fails, the caller is told that the new
// content is in place.
func TestWriteReportsAFailedFolderFlushAsNotSynced(t *testing.T) {
	fail := false
	boom := errors.New("input/output error")
	s := openStore(t, t.TempDir(), Options{SyncFail: func(dir string) error {
		if fail && dir == "." {
			return boom
		}
		return nil
	}})
	mustWrite(t, s, "tree.ged", []byte("old\n"))
	fail = true
	err := s.WriteFile("tree.ged", []byte("new content\n"))
	if !errors.Is(err, ErrNotSynced) {
		t.Fatalf("WriteFile with a failing folder flush: %v, want ErrNotSynced", err)
	}
	if !strings.Contains(err.Error(), "input/output error") {
		t.Errorf("the cause is not in the message: %v", err)
	}
	fail = false
	if got := string(mustRead(t, s, "tree.ged")); got != "new content\n" {
		t.Errorf("the file holds %q", got)
	}
	if left := tempFiles(t, s.Dir()); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	checkAccounting(t, s)

	// A failure before the rename is not ErrNotSynced: the old file stays.
	err = s.WriteFile("tree.ged/x", []byte("y"))
	if err == nil || errors.Is(err, ErrNotSynced) {
		t.Errorf("a write that cannot happen: %v", err)
	}
}

// A rotation that was interrupted leaves a gap in the row of rotated files.
// Everything behind the gap is still read, and the next rotation fills it.
func TestLogReadsAndRotatesAcrossAGap(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	rec := func(i int) event { return event{N: i, Text: strings.Repeat("x", 11)} } // 30 bytes
	const name = "journal/journal.jsonl"
	l, err := s.OpenLog(name, LogOptions{MaxBytes: 100, Keep: 5})
	if err != nil {
		t.Fatal(err)
	}
	for i := 10; i < 25; i++ { // five files of three records
		if err := l.Append(rec(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	// The crash: .2 had moved to .3 already, .1 had not yet moved to .2.
	// Here that is: the file .2 is missing, its records live on in none.
	dir := filepath.Join(s.Dir(), "journal")
	if err := os.Remove(filepath.Join(dir, "journal.jsonl.2")); err != nil {
		t.Fatal(err)
	}
	// Names that only look like rotated files are not part of the log.
	for _, stray := range []string{"journal.jsonl.bak", "journal.jsonl.01", "journal.jsonl.-1", "journal.jsonl.", "journal.jsonl.1x"} {
		if err := os.WriteFile(filepath.Join(dir, stray), []byte("{\"n\":999,\"text\":\"stray\"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Rescan(); err != nil {
		t.Fatal(err)
	}

	ns := func() []int {
		var out []int
		for _, e := range readEvents(t, s, name) {
			out = append(out, e.N)
		}
		return out
	}
	// Files: .4 = 10-12, .3 = 13-15, .2 = gone (16-18), .1 = 19-21, current = 22-24.
	want := "[10 11 12 13 14 15 19 20 21 22 23 24]"
	if got := fmt.Sprint(ns()); got != want {
		t.Fatalf("read across the gap:\n got %s\nwant %s", got, want)
	}

	// The next rotation moves .1 into the gap and leaves .3 and .4 alone.
	l, err = s.OpenLog(name, LogOptions{MaxBytes: 100, Keep: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Append(rec(25)); err != nil {
		t.Fatal(err)
	}
	want = "[10 11 12 13 14 15 19 20 21 22 23 24 25]"
	if got := fmt.Sprint(ns()); got != want {
		t.Fatalf("after the rotation that fills the gap:\n got %s\nwant %s", got, want)
	}
	files := onDisk(t, dir)
	for _, f := range []string{"journal.jsonl", "journal.jsonl.1", "journal.jsonl.2", "journal.jsonl.3", "journal.jsonl.4"} {
		if _, ok := files[f]; !ok {
			t.Errorf("%s is missing after the rotation: %v", f, files)
		}
	}
	if _, ok := files["journal.jsonl.5"]; ok {
		t.Errorf("the rotation pushed the gap along instead of filling it: %v", files)
	}

	// With the row full again the oldest file is dropped, as always, and
	// nothing above Keep is ever left behind.
	for i := 26; i < 26+12; i++ {
		if err := l.Append(rec(i)); err != nil {
			t.Fatal(err)
		}
	}
	got := ns()
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("records out of order after more rotations: %v", got)
		}
	}
	if got[len(got)-1] != 37 {
		t.Errorf("last record %d, want 37", got[len(got)-1])
	}
	for f := range onDisk(t, dir) {
		if f == "journal.jsonl.6" || f == "journal.jsonl.7" {
			t.Errorf("%s exists with Keep 5", f)
		}
	}
	checkAccounting(t, s)
}

// A rotated file left above Keep (Keep was lowered) is read while it is
// there and removed by the next rotation.
func TestLogDropsFilesAboveKeep(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	const name = "logs/audit.jsonl"
	line := func(i int) []byte {
		b, _ := json.Marshal(event{N: i, Text: strings.Repeat("x", 11)})
		return append(b, '\n')
	}
	dir := filepath.Join(s.Dir(), "logs")
	for n, i := range map[int]int{7: 1, 3: 2, 1: 3} {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("audit.jsonl.%d", n)), line(i), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "audit.jsonl"), line(4), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Rescan(); err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, e := range readEvents(t, s, name) {
		got = append(got, e.N)
	}
	if fmt.Sprint(got) != "[1 2 3 4]" {
		t.Fatalf("read %v, want [1 2 3 4]", got)
	}
	l, err := s.OpenLog(name, LogOptions{MaxBytes: 40, Keep: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Append(event{N: 5, Text: strings.Repeat("x", 11)}); err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, e := range readEvents(t, s, name) {
		got = append(got, e.N)
	}
	// .7 is above Keep and goes; .1 moves into the free .2; .3 stays.
	if fmt.Sprint(got) != "[2 3 4 5]" {
		t.Errorf("after a rotation with Keep 3: %v, want [2 3 4 5]", got)
	}
	if files := onDisk(t, dir); len(files) != 4 {
		t.Errorf("files: %v", files)
	}
	checkAccounting(t, s)
}

// ReadLog names the file it could not read, and passes an error of the
// callback on unchanged.
func TestReadLogNamesTheFileItCannotRead(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	dir := filepath.Join(s.Dir(), "journal")
	if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), []byte("{\"n\":2}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "journal.jsonl.1"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := s.ReadLog("journal/journal.jsonl", func([]byte) error { return nil })
	var le *LogError
	if !errors.As(err, &le) || le.File != "journal/journal.jsonl.1" {
		t.Fatalf("ReadLog with a folder in place of a rotated file: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "journal.jsonl.1")); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop")
	err = s.ReadLog("journal/journal.jsonl", func([]byte) error { return stop })
	if err != stop {
		t.Errorf("an error of the callback came back as %v", err)
	}
}
