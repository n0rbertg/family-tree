package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type account struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

type accounts struct {
	Version int       `json:"version"`
	List    []account `json:"list"`
}

func TestTypedState(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	st := NewState[accounts](s, "state/accounts.json")

	v, found, err := st.Load()
	if err != nil || found || v.Version != 0 || v.List != nil {
		t.Fatalf("Load of a missing file: %+v, %v, %v", v, found, err)
	}
	if err := st.Save(accounts{Version: 1, List: []account{{"Kovács Mária", "admin"}}}); err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(a *accounts) error {
		a.Version++
		a.List = append(a.List, account{"Szűcs Áron", "viewer"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	v, found, err = st.Load()
	if err != nil || !found || v.Version != 2 || len(v.List) != 2 || v.List[1].Name != "Szűcs Áron" {
		t.Fatalf("Load: %+v, %v, %v", v, found, err)
	}
	// Readable by a person, UTF-8 as written, newline at the end.
	raw := string(mustRead(t, s, "state/accounts.json"))
	if !strings.Contains(raw, "\n  \"version\": 2,\n") || !strings.Contains(raw, "Szűcs Áron") || !strings.HasSuffix(raw, "}\n") {
		t.Errorf("file content:\n%s", raw)
	}

	// An update that fails writes nothing.
	boom := errors.New("validation failed")
	err = st.Update(func(a *accounts) error { a.List = nil; return boom })
	wantErr(t, err, boom, "Update with a failing function")
	if got := string(mustRead(t, s, "state/accounts.json")); got != raw {
		t.Errorf("a failed update changed the file")
	}

	// Update on a missing file starts from the zero value.
	fresh := NewState[map[string]int](s, "state/counters.json")
	if err := fresh.Update(func(m *map[string]int) error {
		if *m == nil {
			*m = map[string]int{}
		}
		(*m)["I"]++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if m, found, err := fresh.Load(); err != nil || !found || m["I"] != 1 {
		t.Errorf("counters: %v, %v, %v", m, found, err)
	}
	checkAccounting(t, s)
}

func TestCorruptStateIsReportedAndNotOverwritten(t *testing.T) {
	for name, content := range map[string]string{
		"truncated":     `{"version": 3, "list": [{"name": "Kov`,
		"empty":         ``,
		"wrong shape":   `{"version": "three"}`,
		"trailing data": `{"version": 3}{"version": 4}`,
		"not json":      "0 HEAD\n",
	} {
		t.Run(name, func(t *testing.T) {
			s := openStore(t, t.TempDir(), Options{})
			mustWrite(t, s, "state/accounts.json", []byte(content))
			st := NewState[accounts](s, "state/accounts.json")
			v, found, err := st.Load()
			if !errors.Is(err, ErrCorrupt) || !found || v.Version != 0 || v.List != nil {
				t.Errorf("Load: %+v, %v, %v; want the zero value and ErrCorrupt", v, found, err)
			}
			called := false
			err = st.Update(func(*accounts) error { called = true; return nil })
			if !errors.Is(err, ErrCorrupt) || called {
				t.Errorf("Update on a corrupt file: %v (function called: %v)", err, called)
			}
			if got := string(mustRead(t, s, "state/accounts.json")); got != content {
				t.Errorf("the corrupt file was overwritten: %q", got)
			}
		})
	}
}

func TestStateUpdatesAreSerialised(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	st := NewState[struct{ N int }](s, "state/n.json")
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.Update(func(v *struct{ N int }) error { v.N++; return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if v, _, err := st.Load(); err != nil || v.N != 50 {
		t.Errorf("N = %d, %v; want 50", v.N, err)
	}
	checkAccounting(t, s)
}

type event struct {
	N    int    `json:"n"`
	Text string `json:"text"`
}

func readEvents(t *testing.T, s *Store, name string) []event {
	t.Helper()
	var out []event
	err := s.ReadLog(name, func(line []byte) error {
		var e event
		if err := json.Unmarshal(line, &e); err != nil {
			return fmt.Errorf("line %q: %w", line, err)
		}
		out = append(out, e)
		return nil
	})
	if err != nil {
		t.Fatalf("ReadLog: %v", err)
	}
	return out
}

func TestLogAppendAndRead(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	if got := readEvents(t, s, "logs/audit.jsonl"); len(got) != 0 {
		t.Fatalf("a log that does not exist reads as %v", got)
	}
	l, err := s.OpenLog("logs/audit.jsonl", LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		// Text that would break a line-based file if it were written raw.
		if err := l.Append(event{i, "első sor\nmásodik sor   \"idézet\""}); err != nil {
			t.Fatal(err)
		}
	}
	raw := mustRead(t, s, "logs/audit.jsonl")
	if bytes.Count(raw, []byte("\n")) != 5 || int64(len(raw)) != l.Size() {
		t.Errorf("5 records must be 5 lines; file:\n%s", raw)
	}
	got := readEvents(t, s, "logs/audit.jsonl")
	if len(got) != 5 || got[4].N != 4 || got[0].Text != "első sor\nmásodik sor   \"idézet\"" {
		t.Errorf("read back: %+v", got)
	}

	// Reopening appends; nothing is overwritten.
	_ = l.Close()
	wantErr(t, l.Append(event{}), ErrClosed, "Append after Close")
	l, err = s.OpenLog("logs/audit.jsonl", LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Append(event{N: 5}); err != nil {
		t.Fatal(err)
	}
	if got := readEvents(t, s, "logs/audit.jsonl"); len(got) != 6 || got[5].N != 5 {
		t.Errorf("after reopening: %+v", got)
	}

	// A record over 4 MiB is refused and leaves no trace.
	size := l.Size()
	wantErr(t, l.Append(event{Text: strings.Repeat("x", maxLogLine)}), ErrTooLarge, "an oversized record")
	if l.Size() != size || len(readEvents(t, s, "logs/audit.jsonl")) != 6 {
		t.Errorf("a refused record changed the log")
	}
	// What cannot be encoded is an error, not a broken line.
	if err := l.Append(func() {}); err == nil {
		t.Error("Append of a function succeeded")
	}
	checkAccounting(t, s)
}

func TestLogRotation(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	// Every record is 30 bytes with its newline, so three fit into 100.
	rec := func(i int) event { return event{N: i, Text: strings.Repeat("x", 11)} }
	if line, _ := json.Marshal(rec(10)); len(line)+1 != 30 {
		t.Fatalf("test record is %d bytes", len(line)+1)
	}
	l, err := s.OpenLog("journal/journal.jsonl", LogOptions{MaxBytes: 100, Keep: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for i := 10; i < 22; i++ { // 12 records: 4 files' worth
		if err := l.Append(rec(i)); err != nil {
			t.Fatal(err)
		}
	}
	files := onDisk(t, filepath.Join(s.Dir(), "journal"))
	want := map[string]int64{"journal.jsonl": 90, "journal.jsonl.1": 90, "journal.jsonl.2": 90}
	if fmt.Sprint(files) != fmt.Sprint(want) {
		t.Errorf("files after rotation: %v, want %v", files, want)
	}
	// The oldest file's worth is gone; the rest reads oldest first.
	got := readEvents(t, s, "journal/journal.jsonl")
	if len(got) != 9 {
		t.Fatalf("%d records kept, want 9", len(got))
	}
	for i, e := range got {
		if e.N != 13+i {
			t.Fatalf("record %d has n=%d, want %d (order across rotated files)", i, e.N, 13+i)
		}
	}
	checkAccounting(t, s)

	// A record larger than MaxBytes still goes in, alone in its file.
	if err := l.Append(event{N: 99, Text: strings.Repeat("y", 300)}); err != nil {
		t.Fatal(err)
	}
	if err := l.Append(rec(98)); err != nil {
		t.Fatal(err)
	}
	got = readEvents(t, s, "journal/journal.jsonl")
	if n := len(got); n != 5 || got[n-2].N != 99 || got[n-1].N != 98 || got[0].N != 19 {
		t.Errorf("after an oversized record: %+v", got)
	}
	checkAccounting(t, s)

	// Without MaxBytes nothing rotates.
	never, err := s.OpenLog("logs/never.jsonl", LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer never.Close()
	for i := range 50 {
		if err := never.Append(rec(10 + i)); err != nil {
			t.Fatal(err)
		}
	}
	if files := onDisk(t, filepath.Join(s.Dir(), "logs")); len(files) != 1 || files["never.jsonl"] != 1500 {
		t.Errorf("unrotated log: %v", files)
	}
}

func TestLogCountsAgainstItsFolderCap(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{Quota: 100000, Caps: map[string]int64{DirLogs: 100}})
	rec := event{N: 10, Text: strings.Repeat("x", 11)} // 30 bytes
	plain, err := s.OpenLog("logs/plain.jsonl", LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	for range 3 {
		if err := plain.Append(rec); err != nil {
			t.Fatal(err)
		}
	}
	wantErr(t, plain.Append(rec), ErrQuota, "the append that passes the cap")
	if plain.Size() != 90 || len(readEvents(t, s, "logs/plain.jsonl")) != 3 {
		t.Errorf("a refused append changed the log")
	}
	checkAccounting(t, s)
	if err := s.Remove("logs/plain.jsonl"); err != nil {
		t.Fatal(err)
	}

	// With rotation the same cap is never reached: old files make room.
	rot, err := s.OpenLog("logs/rot.jsonl", LogOptions{MaxBytes: 45, Keep: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer rot.Close()
	for range 20 {
		if err := rot.Append(rec); err != nil {
			t.Fatal(err)
		}
	}
	if used := s.Usage().Folders[DirLogs].Used; used != 60 {
		t.Errorf("logs hold %d bytes, want 60 (one rotated file and the current one)", used)
	}
	checkAccounting(t, s)
}

func TestLogTornLastLineIsRepaired(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, Options{})
	l, err := s.OpenLog("logs/audit.jsonl", LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := l.Append(event{N: i}); err != nil {
			t.Fatal(err)
		}
	}
	_ = l.Close()
	whole := mustRead(t, s, "logs/audit.jsonl")
	_ = s.Close()

	// A crash in the middle of an append: half a record, no newline.
	f, err := os.OpenFile(filepath.Join(dir, "logs", "audit.jsonl"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"n":3,"text":"half a rec`); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	s = openStore(t, dir, Options{})
	// Readers skip the torn line even before anyone repairs it.
	if got := readEvents(t, s, "logs/audit.jsonl"); len(got) != 3 {
		t.Fatalf("with a torn tail: %+v", got)
	}
	l, err = s.OpenLog("logs/audit.jsonl", LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if got := mustRead(t, s, "logs/audit.jsonl"); !bytes.Equal(got, whole) {
		t.Errorf("after the repair the file is\n%s\nwant\n%s", got, whole)
	}
	if err := l.Append(event{N: 3}); err != nil {
		t.Fatal(err)
	}
	got := readEvents(t, s, "logs/audit.jsonl")
	if len(got) != 4 || got[3].N != 3 {
		t.Errorf("after repair and append: %+v", got)
	}
	checkAccounting(t, s)

	// A file that is nothing but a torn line becomes empty.
	mustWrite(t, s, "logs/other.jsonl", []byte(`{"n":`))
	o, err := s.OpenLog("logs/other.jsonl", LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if o.Size() != 0 {
		t.Errorf("size after repairing a log with only a torn line: %d", o.Size())
	}
	checkAccounting(t, s)
}

func TestLogConcurrentAppends(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	l, err := s.OpenLog("logs/audit.jsonl", LogOptions{MaxBytes: 2000, Keep: 50, NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				if err := l.Append(event{N: g*1000 + i, Text: "párhuzamos"}); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	got := readEvents(t, s, "logs/audit.jsonl") // fails on any interleaved line
	last := map[int]int{}
	for _, e := range got {
		g := e.N / 1000
		if prev, ok := last[g]; ok && e.N <= prev {
			t.Fatalf("records of writer %d are out of order", g)
		}
		last[g] = e.N
	}
	if len(got) != 400 {
		t.Errorf("%d records, want 400", len(got))
	}
	checkAccounting(t, s)
}

func TestListStatRemoveRename(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	mustWrite(t, s, "media/b.jpg", []byte("bb"))
	mustWrite(t, s, "media/a.jpg", []byte("a"))
	mustWrite(t, s, "cache/ab/t.jpg", []byte("thumb"))
	// Debris that a listing must not show.
	if err := os.WriteFile(filepath.Join(s.Dir(), "media", ".tmp-0123456789abcdef"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	entries, err := s.List("media")
	if err != nil || len(entries) != 2 || entries[0].Name != "a.jpg" || entries[1].Name != "b.jpg" || entries[1].Size != 2 || entries[0].IsDir {
		t.Errorf("List(media) = %+v, %v", entries, err)
	}
	entries, err = s.List("cache")
	if err != nil || len(entries) != 1 || !entries[0].IsDir || entries[0].Name != "ab" {
		t.Errorf("List(cache) = %+v, %v", entries, err)
	}
	if entries, err := s.List("cache/none"); err != nil || len(entries) != 0 {
		t.Errorf("List of a missing folder = %+v, %v", entries, err)
	}
	e, err := s.Stat("media/b.jpg")
	if err != nil || e.Size != 2 || e.IsDir || e.Name != "b.jpg" || e.ModTime.IsZero() {
		t.Errorf("Stat = %+v, %v", e, err)
	}
	if e, err := s.Stat("media"); err != nil || !e.IsDir {
		t.Errorf("Stat(media) = %+v, %v", e, err)
	}

	// To the trash and back, replacing what is there.
	if err := s.Rename("media/a.jpg", "trash/2026/a.jpg"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stat("media/a.jpg"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the source of a rename still exists: %v", err)
	}
	if got := string(mustRead(t, s, "trash/2026/a.jpg")); got != "a" {
		t.Errorf("moved file = %q", got)
	}
	if err := s.Rename("trash/2026/a.jpg", "media/b.jpg"); err != nil {
		t.Fatal(err)
	}
	if got := string(mustRead(t, s, "media/b.jpg")); got != "a" {
		t.Errorf("replaced file = %q", got)
	}
	wantErr(t, s.Rename("media/none.jpg", "trash/none.jpg"), fs.ErrNotExist, "Rename of a missing file")
	wantErr(t, s.Rename("cache/ab", "trash/ab"), ErrPath, "Rename of a folder")
	wantErr(t, s.Remove("media/none.jpg"), fs.ErrNotExist, "Remove of a missing file")
	wantErr(t, s.Remove("cache/ab"), ErrPath, "Remove of a folder")
	wantErr(t, s.WriteFile("cache/ab", []byte("x")), ErrPath, "WriteFile over a folder")
	wantErr(t, s.WriteFile("media/b.jpg/x", []byte("x")), ErrPath, "WriteFile below a file")
	_, err = s.ReadFile("cache/ab")
	wantErr(t, err, ErrPath, "ReadFile of a folder")

	if err := s.Remove("media/b.jpg"); err != nil {
		t.Fatal(err)
	}
	if err := s.Rescan(); err != nil { // removes the planted temporary file
		t.Fatal(err)
	}
	if got := onDisk(t, filepath.Join(s.Dir(), "media")); len(got) != 0 {
		t.Errorf("media after remove and rescan: %v", got)
	}
	checkAccounting(t, s)
}

// Rescan deletes left-over temporary files, so it must never run while a
// write still owns one.
func TestRescanDoesNotDisturbRunningWrites(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	l, err := s.OpenLog("logs/audit.jsonl", LogOptions{MaxBytes: 500, Keep: 3, NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				name := fmt.Sprintf("cache/%d/%d.jpg", g, i%7)
				if err := s.WriteFile(name, bytes.Repeat([]byte("t"), 100+i%50)); err != nil {
					t.Errorf("WriteFile during Rescan: %v", err)
					return
				}
				if err := l.Append(event{N: i}); err != nil {
					t.Errorf("Append during Rescan: %v", err)
					return
				}
				if i%5 == 0 {
					if err := s.Remove(name); err != nil {
						t.Errorf("Remove during Rescan: %v", err)
						return
					}
				}
			}
		}()
	}
	for range 25 {
		if err := s.Rescan(); err != nil {
			t.Errorf("Rescan: %v", err)
		}
	}
	close(stop)
	wg.Wait()
	checkAccounting(t, s)
}
