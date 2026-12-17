package tree

import (
	"strings"
	"testing"
)

// A request sent again with the same id (its answer was lost on the way
// back) is answered from the first sending, not applied twice; also after a
// restart, and whatever the base revision says by then.
func TestApplyRequestIsMadeOnce(t *testing.T) {
	e := small(t)
	rev := e.svc.Rev()
	first, replayed, err := e.svc.ApplyRequest("réka", "add-1", rev, addChildOf("I28", named("Zsófia", "Kovács")))
	if err != nil || replayed || first.Seq == 0 || first.Change.Person == "" {
		t.Fatalf("first sending: %+v, replayed %v, %v", first, replayed, err)
	}
	children := func() int {
		n := 0
		p, _ := e.svc.Person("I28")
		for _, f := range p.Fams {
			fam, _ := e.svc.Family(f)
			n += len(fam.Children)
		}
		return n
	}
	before := children()

	again, replayed, err := e.svc.ApplyRequest("réka", "add-1", rev, addChildOf("I28", named("Zsófia", "Kovács")))
	if err != nil || !replayed {
		t.Fatalf("the same request again: %+v, replayed %v, %v", again, replayed, err)
	}
	if again.Seq != first.Seq || again.Rev != first.Rev || again.Change.Person != first.Change.Person || len(again.Change.Records) != 0 {
		t.Errorf("the answer to the request again: %+v, first %+v", again, first)
	}
	if e.svc.Rev() != first.Rev || children() != before {
		t.Errorf("the request was applied twice: rev %d, children %d (were %d)", e.svc.Rev(), children(), before)
	}

	// The id belongs to the account: another account's request with the
	// same id is a request of its own.
	other, replayed, err := e.svc.ApplyRequest("béla", "add-1", e.svc.Rev(), addChildOf("I28", named("Lili", "Kovács")))
	if err != nil || replayed || other.Seq == first.Seq {
		t.Fatalf("another account, the same id: %+v, replayed %v, %v", other, replayed, err)
	}
	// Without an id nothing is remembered.
	if _, replayed, err := e.svc.ApplyRequest("réka", "", e.svc.Rev(), edit("I28", Facts{BirthPlace: Str("Győr")})); err != nil || replayed {
		t.Fatalf("no id: replayed %v, %v", replayed, err)
	}
	lines := e.lines()
	if got := lines[len(lines)-1].Request; got != "" {
		t.Errorf("a change without an id has request %q in the journal", got)
	}
	found := false
	for _, l := range lines {
		if l.Seq == first.Seq {
			found = l.Request == "add-1"
		}
	}
	if !found {
		t.Errorf("the journal entry of the first sending does not keep its id")
	}

	// A restart does not forget it: the journal keeps the id.
	e = e.reopen()
	rev = e.svc.Rev()
	again, replayed, err = e.svc.ApplyRequest("réka", "add-1", first.Rev, addChildOf("I28", named("Zsófia", "Kovács")))
	if err != nil || !replayed || again.Seq != first.Seq || e.svc.Rev() != rev {
		t.Fatalf("after a restart: %+v, replayed %v, %v", again, replayed, err)
	}
	e.consistent()
}

func TestValidRequestID(t *testing.T) {
	for id, want := range map[string]bool{
		"":                      false,
		"a":                     true,
		"k3x-9_Q":               true,
		strings.Repeat("a", 64): true,
		strings.Repeat("a", 65): false,
		"van szóköz":            false,
		"ékezet":                false,
		"a/b":                   false,
	} {
		if got := ValidRequestID(id); got != want {
			t.Errorf("ValidRequestID(%q) = %v, want %v", id, got, want)
		}
	}
}
