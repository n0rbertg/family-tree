package tree

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression tests for the revision after a restart: the revision
// after a start is never a number a browser may hold for another tree.

// staleSaveRefused is what every case ends with: Béla changes the tree
// after the restart, then Anna saves what she typed before it, against the
// revision her browser loaded then.
func staleSaveRefused(t *testing.T, e *env, held int64) {
	t.Helper()
	st := e.svc.Status()
	if st.State != StateReady || !st.Writable {
		t.Fatalf("status after the restart: %+v", st)
	}
	if st.Rev <= held {
		t.Errorf("revision %d after the restart; browsers hold %d for another tree", st.Rev, held)
	}
	bela := e.apply("béla", edit("I27", Facts{BirthPlace: Str("Vác")}))
	if bela.Rev <= held {
		t.Errorf("Béla's change after the restart got revision %d; browsers hold %d", bela.Rev, held)
	}
	_, err := e.svc.Apply("anna", held, edit("I27", Facts{BirthPlace: Str("Eger")}))
	if !errors.Is(err, ErrStale) {
		t.Errorf("Anna's save against revision %d, loaded before the restart: %v, want ErrStale", held, err)
	}
	if p, _ := e.svc.Person("I27"); p.BirthPlace != "Vác" {
		t.Errorf("Béla's change was overwritten: birth place %q", p.BirthPlace)
	}
	e.consistent()
	// And the number holds across a further start.
	rev := e.svc.Rev()
	e = e.reopen()
	if got := e.svc.Rev(); got != rev {
		t.Errorf("revision after another start: %d, want %d", got, rev)
	}
}

func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if !strings.Contains(s, old) {
		t.Fatalf("test setup: %q is not in the file", old)
	}
	return strings.Replace(s, old, new, 1)
}

// The runbook's way out of "needs admin": tree.ged was changed
// outside the application (the start records that and serves the file under
// a new revision), then the earlier file is put back by hand. The revision
// must go on, not back to the number the other file was served under.
func TestRevisionGoesOnWhenAFileIsPutBackByHand(t *testing.T) {
	cases := map[string]func(t *testing.T, before string) string{
		"valid outside edit": func(t *testing.T, before string) string {
			return replaceOnce(t, before, "Győr", "Sopron")
		},
		"outside edit that fails validation": func(t *testing.T, before string) string {
			return replaceOnce(t, before, "0 TRLR", "0 @I999@ INDI\n1 NAME Hiba /Teszt/\n1 FAMC @F999@\n0 TRLR")
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			e := small(t)
			e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
			before := e.disk(TreeFile)
			rev0 := e.svc.Rev()
			e.close()

			if err := os.WriteFile(filepath.Join(e.dir, TreeFile), []byte(change(t, before)), 0o600); err != nil {
				t.Fatal(err)
			}
			e = openEnv(t, e.dir, e.clock, e.sopt)
			held := e.svc.Rev() // browsers load the other file at this revision
			if held <= rev0 {
				t.Fatalf("revision %d with the file changed outside, %d before", held, rev0)
			}
			e.close()

			// Steps 2 to 6 of the runbook: stop, put the good file back, start.
			if err := os.WriteFile(filepath.Join(e.dir, TreeFile), []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			e = openEnv(t, e.dir, e.clock, e.sopt)
			if e.disk(TreeFile) != before {
				t.Errorf("the file that was put back was changed by the start")
			}
			// The journal says what happened: two outside changes, no
			// change "that never reached the file".
			var kinds []string
			if _, err := e.svc.scan(func(en *Entry) error { kinds = append(kinds, en.Kind); return nil }); err != nil {
				t.Fatal(err)
			}
			if n := len(kinds); n < 2 || kinds[n-1] != KindExternal || kinds[n-2] != KindExternal {
				t.Errorf("journal ends with %v, want two outside-change markers", kinds)
			}
			staleSaveRefused(t, e, held)
		})
	}
}

// A journal written before that fix has the pair "outside change, then its
// abort marker" with the revision set back. Reading it must not end below
// the revision the outside change was served under.
func TestRevisionNotBelowAnAbortedOutsideChange(t *testing.T) {
	e := small(t)
	e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	rev, seq, hash := e.svc.Rev(), e.svc.seq, e.svc.hash
	e.close()

	file := filepath.Join(e.dir, "journal", "journal.jsonl")
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	now := e.clock.Now().UTC()
	for _, en := range []Entry{
		{Seq: seq + 1, Time: now, Kind: KindExternal, Rev: rev + 1, Before: hash, After: strings.Repeat("ab", 32)},
		{Seq: seq + 2, Time: now, Kind: KindAbort, Aborts: seq + 1, Rev: rev, Before: hash, After: hash},
	} {
		line, err := json.Marshal(en)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	e = openEnv(t, e.dir, e.clock, e.sopt)
	if got := e.svc.Rev(); got < rev+1 {
		t.Errorf("revision %d after the start; %d was served for the other file", got, rev+1)
	}
	if st := e.svc.Status(); st.State != StateReady {
		t.Errorf("state %s", st.State)
	}
}

// The newest lines of the journal are gone without a trace: cut off,
// or zero-filled up to the end of the file with no final newline (what a
// lost last disk block leaves). The store drops such a tail when it opens
// the log, so no unreadable line is ever seen.
func TestRevisionNeverGoesBackAfterALostJournalTail(t *testing.T) {
	damage := func(t *testing.T, dir string, lines int, zero bool) {
		t.Helper()
		file := filepath.Join(dir, "journal", "journal.jsonl")
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		all := bytes.SplitAfter(raw, []byte("\n"))
		all = all[:len(all)-1] // the empty piece after the last newline
		if lines >= len(all) {
			t.Fatalf("test setup: the journal has %d lines", len(all))
		}
		keep := bytes.Join(all[:len(all)-lines], nil)
		out := append([]byte{}, keep...)
		if zero {
			out = append(out, make([]byte, len(raw)-len(keep))...)
		}
		if err := os.WriteFile(file, out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"cut off", "zero-filled to the end"} {
		t.Run(mode+", changes in the file", func(t *testing.T) {
			e := small(t)
			for _, place := range []string{"Győr", "Sopron", "Pécs"} {
				e.apply("anna", edit("I28", Facts{BirthPlace: Str(place)}))
			}
			held, tree := e.svc.Rev(), e.disk(TreeFile)
			e.close()
			damage(t, e.dir, 2, mode != "cut off")

			e = openEnv(t, e.dir, e.clock, e.sopt)
			if e.disk(TreeFile) != tree {
				t.Errorf("the tree file changed")
			}
			staleSaveRefused(t, e, held)
		})
	}

	// The lost lines cancel out (a change and its undo), so the file is what
	// the last line still there left. Only the torn end of the journal says
	// that something is missing.
	t.Run("zero-filled to the end, file as the last line left it", func(t *testing.T) {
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
		damage(t, e.dir, 2, true)

		e = openEnv(t, e.dir, e.clock, e.sopt)
		staleSaveRefused(t, e, held)
	})

	// A journal that ends cleanly and leads to the file is left alone: no
	// marker, no jump.
	t.Run("clean journal", func(t *testing.T) {
		e := small(t)
		e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
		rev, seq := e.svc.Rev(), e.svc.seq
		e = e.reopen()
		if e.svc.Rev() != rev || e.svc.seq != seq {
			t.Errorf("after a clean restart: rev %d seq %d, want %d and %d", e.svc.Rev(), e.svc.seq, rev, seq)
		}
	})
}
