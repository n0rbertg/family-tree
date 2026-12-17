package tree

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// agree checks, for every person and family of the tree, that the index in
// memory (Trail, LatestBy) says what a full read of the journal says
// (CreatedBy, History, LastChange).
func (e *env) agree(actors ...string) {
	e.t.Helper()
	var ids []string
	e.svc.View(func(tr *Tree, _ int64) {
		ids = append(ids, tr.PersonIDs()...)
		ids = append(ids, tr.FamilyIDs()...)
	})
	floor := int64(0)
	for _, l := range e.lines() {
		if l.replacesTree() {
			floor = l.Seq
		}
	}
	for _, id := range ids {
		trail := e.svc.Trail(id)
		actor, when, ok, err := e.svc.CreatedBy(id)
		if err != nil {
			e.t.Fatal(err)
		}
		switch {
		case ok != (trail.Created != nil):
			e.t.Errorf("%s: CreatedBy ok=%v, Trail.Created=%v", id, ok, trail.Created)
		case ok && (trail.Created.Actor != actor || !trail.Created.Time.Equal(when)):
			e.t.Errorf("%s: CreatedBy %s at %s, Trail.Created %+v", id, actor, when, *trail.Created)
		}
		hist, err := e.svc.History(HistoryQuery{Record: id, Limit: 1, Records: true})
		if err != nil {
			e.t.Fatal(err)
		}
		var want *Touch
		if len(hist) == 1 && hist[0].Seq > floor {
			h := hist[0]
			want = &Touch{Seq: h.Seq, Actor: h.Actor, Time: h.Time, Kind: h.Kind, Op: h.Op}
			if h.Kind == KindChange || h.Kind == KindStart {
				want.Subject = subjectOf(&h.Entry)
			}
		}
		if !reflect.DeepEqual(trail.Last, want) {
			e.t.Errorf("%s: Trail.Last %+v, the journal says %+v", id, trail.Last, want)
		}
	}
	for _, a := range actors {
		last, canUndo, ok, err := e.svc.LastChange(a)
		if err != nil {
			e.t.Fatal(err)
		}
		got, gotUndo, gotOK := e.svc.LatestBy(a)
		if ok != gotOK || canUndo != gotUndo {
			e.t.Errorf("%s: LastChange ok=%v canUndo=%v, LatestBy ok=%v canUndo=%v", a, ok, canUndo, gotOK, gotUndo)
		}
		if ok && (got.Seq != last.Seq || got.Kind != last.Kind || got.Op != last.Op || !got.Time.Equal(last.Time) || got.Actor != a) {
			e.t.Errorf("%s: LastChange %+v, LatestBy %+v", a, last.Entry, got)
		}
	}
}

// The index in memory answers "who added this person" and "who changed them
// last" exactly as the journal does, through changes, undo, a restart and
// the replacement of the whole tree.
func TestTrailAgreesWithTheJournal(t *testing.T) {
	e := small(t)
	actors := []string{"admin", "réka", "bence", "nobody"}
	e.agree(actors...)
	if tr := e.svc.Trail("I28"); tr.Created != nil || tr.Last != nil {
		t.Errorf("an imported person has a trail: %+v", tr)
	}
	if _, _, ok := e.svc.LatestBy("nobody"); ok {
		t.Errorf("an account without changes has a latest change")
	}

	added := e.apply("réka", addChildOf("I28", named("Zsófia", "Kovács")))
	child := added.Change.Person
	e.clock.add(time.Hour)
	tr := e.svc.Trail(child)
	if tr.Created == nil || tr.Created.Actor != "réka" || tr.Created.Seq != added.Seq || tr.Last == nil || tr.Last.Seq != added.Seq {
		t.Fatalf("trail of a new child: %+v", tr)
	}
	// The family the child joined was touched by the same change, but not
	// created by it; the parent's own record did not change at all.
	if tr := e.svc.Trail(added.Change.Family); tr.Created != nil || tr.Last == nil || tr.Last.Seq != added.Seq || tr.Last.Op != "add-child" {
		t.Errorf("trail of the family: %+v", tr)
	}
	if tr := e.svc.Trail("I28"); tr.Created != nil || tr.Last != nil {
		t.Errorf("trail of the parent, whose record was not touched: %+v", tr)
	}
	if got, canUndo, ok := e.svc.LatestBy("réka"); !ok || !canUndo || got.Seq != added.Seq {
		t.Errorf("LatestBy after a change: %+v canUndo=%v ok=%v", got, canUndo, ok)
	}
	e.agree(actors...)

	// Somebody else edits the child: created stays, last moves.
	edited := e.apply("bence", edit(child, Facts{Given: Str("Zsófi")}))
	e.clock.add(time.Hour)
	tr = e.svc.Trail(child)
	if tr.Created.Actor != "réka" || tr.Last.Actor != "bence" || tr.Last.Seq != edited.Seq || tr.Last.Op != "edit-person" {
		t.Errorf("trail after an edit by somebody else: created %+v last %+v", tr.Created, tr.Last)
	}
	e.agree(actors...)

	// A deletion takes the record out of "last"; its undo brings it back,
	// and the person is still the one réka added.
	del := e.apply("bence", deletePerson(child))
	if tr := e.svc.Trail(child); tr.Last != nil {
		t.Errorf("a deleted person still has a last change: %+v", tr.Last)
	}
	e.agree(actors...)
	e.clock.add(time.Hour)
	undo, err := e.svc.Undo("bence", del.Seq)
	if err != nil {
		t.Fatal(err)
	}
	tr = e.svc.Trail(child)
	if tr.Created == nil || tr.Created.Actor != "réka" || tr.Created.Seq != added.Seq {
		t.Errorf("after delete and undo the person has another author: %+v", tr.Created)
	}
	if tr.Last == nil || tr.Last.Seq != undo.Seq || tr.Last.Kind != KindUndo || tr.Last.Actor != "bence" {
		t.Errorf("after delete and undo, last is %+v", tr.Last)
	}
	if got, canUndo, ok := e.svc.LatestBy("bence"); !ok || canUndo || got.Kind != KindUndo {
		t.Errorf("an undo can be undone: %+v canUndo=%v ok=%v", got, canUndo, ok)
	}
	e.agree(actors...)

	// The same after a restart: the index is rebuilt from the journal.
	e = e.reopen()
	tr = e.svc.Trail(child)
	if tr.Created == nil || tr.Created.Seq != added.Seq || tr.Last == nil || tr.Last.Seq != undo.Seq {
		t.Errorf("after a restart: %+v", tr)
	}
	e.agree(actors...)

	// A new tree: nobody in it was added or changed by anybody.
	e.load("admin", "small.ged", readFixture(t, "small.ged"))
	if tr := e.svc.Trail("I28"); tr.Created != nil || tr.Last != nil {
		t.Errorf("after an import a person has a trail: %+v", tr)
	}
	if _, canUndo, ok := e.svc.LatestBy("réka"); !ok || canUndo {
		t.Errorf("a change from before an import can be undone: canUndo=%v ok=%v", canUndo, ok)
	}
	e.agree(actors...)
	e = e.reopen()
	e.agree(actors...)
}

// ViewPerson and ViewFamily are the elements of the view-model, for a tree
// that passed validation and for one that did not.
func TestViewPersonAndFamilyAreTheViewModelsElements(t *testing.T) {
	broken := parseTree(t, ged(
		"0 @I1@ INDI\n1 NAME Ferenc /Szabó/\n1 SEX M\n1 FAMS @F1@\n1 FAMS @F9@\n"+
			"0 @I2@ INDI\n1 NAME Ilona /Varga/\n1 SEX F\n"+
			"0 @I3@ INDI\n1 NAME Lili /Szabó/\n1 FAMC @F1@\n"+
			"0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n1 CHIL @I3@\n1 CHIL @I7@\n"))
	if broken.Writable() {
		t.Fatal("the broken tree passed validation")
	}
	for name, tr := range map[string]*Tree{"small": loadFixture(t, "small"), "big": loadFixture(t, "big"), "broken": broken} {
		vm := tr.ViewModel()
		for _, want := range vm.Persons {
			got, ok := tr.ViewPerson(want.ID)
			if a, b := asJSON(t, got), asJSON(t, want); !ok || a != b {
				t.Fatalf("%s: ViewPerson(%s) = %s, the view-model has %s", name, want.ID, a, b)
			}
		}
		for _, want := range vm.Families {
			got, ok := tr.ViewFamily(want.ID)
			if a, b := asJSON(t, got), asJSON(t, want); !ok || a != b {
				t.Fatalf("%s: ViewFamily(%s) = %s, the view-model has %s", name, want.ID, a, b)
			}
		}
		if _, ok := tr.ViewPerson("I99999"); ok {
			t.Errorf("%s: ViewPerson of nobody", name)
		}
		if _, ok := tr.ViewFamily("I1"); ok {
			t.Errorf("%s: ViewFamily of a person", name)
		}
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The subject of a change, for the question before its undo: who it added
// or linked (and whether it added them), the family a link came out of as
// it was, the name of a person deleted. The same on every record the change
// touched, and after a restart.
func TestTrailSubject(t *testing.T) {
	e := small(t)
	subject := func(xref string, seq int64) *Subject {
		t.Helper()
		tr := e.svc.Trail(xref)
		if tr.Last == nil || tr.Last.Seq != seq {
			t.Fatalf("%s: last change %+v, want seq %d", xref, tr.Last, seq)
		}
		return tr.Last.Subject
	}

	// A new child of Zoltán: on her record and on the family's, she was added.
	added := e.apply("réka", addChildOf("I28", named("Zsófia", "Kovács")))
	child := added.Change.Person
	want := &Subject{Person: child, Created: true}
	for _, xref := range []string{child, added.Change.Family} {
		if got := subject(xref, added.Seq); !reflect.DeepEqual(got, want) {
			t.Errorf("%s after add-child: %+v, want %+v", xref, got, want)
		}
	}

	// Maximilián linked as Piroska's spouse: linked, not added.
	linked := e.apply("réka", func(tr *Tree) (ChangeSet, error) {
		return tr.AddSpouse("I22", Existing("I17"), SpouseOptions{})
	})
	want = &Subject{Person: "I17"}
	for _, xref := range []string{"I17", "I22"} {
		if got := subject(xref, linked.Seq); !reflect.DeepEqual(got, want) {
			t.Errorf("%s after linking: %+v, want %+v", xref, got, want)
		}
	}

	// Máté out of Zoltán and Ágnes's family: the family as it was.
	removed := e.apply("réka", func(tr *Tree) (ChangeSet, error) { return tr.RemoveFromFamily("F12", "I37") })
	want = &Subject{Person: "I37", Family: &FamilyBefore{ID: "F12", Partners: []string{"I28", "I34"}, Children: []string{"I35", "I36", "I37", child}}}
	for _, xref := range []string{"I37", "F12"} {
		if got := subject(xref, removed.Seq); !reflect.DeepEqual(got, want) {
			t.Errorf("%s after remove-relationship: %+v, want %+v", xref, got, want)
		}
	}

	// A marriage: no person, the family.
	married := e.apply("réka", func(tr *Tree) (ChangeSet, error) { return tr.SetMarriage("F12", false, Date{}) })
	if got := subject("F12", married.Seq); got == nil || got.Person != "" || got.Family == nil ||
		!reflect.DeepEqual(got.Family.Partners, []string{"I28", "I34"}) {
		t.Errorf("after set-marriage: %+v", got)
	}

	// Zsófia deleted: her parents' family keeps her name.
	del := e.apply("réka", deletePerson(child))
	want = &Subject{Person: child, Given: "Zsófia", Surname: "Kovács"}
	if got := subject("F12", del.Seq); !reflect.DeepEqual(got, want) {
		t.Errorf("after delete-person: %+v, want %+v", got, want)
	}

	// An undo is about nothing: it cannot be undone.
	undo, err := e.svc.Undo("réka", del.Seq)
	if err != nil {
		t.Fatal(err)
	}
	if got := subject(child, undo.Seq); got != nil {
		t.Errorf("an undo has a subject: %+v", got)
	}
	e.agree("réka")
	e = e.reopen()
	if got := subject("I17", linked.Seq); !reflect.DeepEqual(got, &Subject{Person: "I17"}) {
		t.Errorf("after a restart: %+v", got)
	}
	e.agree("réka")
}
