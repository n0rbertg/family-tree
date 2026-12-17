package tree

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"familytree/internal/gedcom"
)

// Undo of every kind of operation gives back the file byte for byte.
func TestRevertRestoresTheFileExactly(t *testing.T) {
	baby := NewPerson(Facts{Given: Str("Hanna"), Surname: Str("Kovács"), Birth: DatePtr(Date{Y: 1998})})
	ops := map[string]func(tr *Tree) (ChangeSet, error){
		"add person":            func(tr *Tree) (ChangeSet, error) { return tr.AddPerson(named("Új", "Ember")) },
		"add child":             func(tr *Tree) (ChangeSet, error) { return tr.AddChild("I28", baby, ChildOptions{}) },
		"add child, new family": func(tr *Tree) (ChangeSet, error) { return tr.AddChild("I20", baby, ChildOptions{OtherParent: "I2"}) },
		"add parent":            func(tr *Tree) (ChangeSet, error) { return tr.AddParent("I1", Father, baby, ParentOptions{}) },
		"add parent, existing person": func(tr *Tree) (ChangeSet, error) {
			return tr.AddParent("I32", Father, Existing("I31"), ParentOptions{Family: "F11"})
		},
		"add spouse":                      func(tr *Tree) (ChangeSet, error) { return tr.AddSpouse("I27", baby, SpouseOptions{Family: "F9"}) },
		"add sibling":                     func(tr *Tree) (ChangeSet, error) { return tr.AddSibling("I34", baby) },
		"remove child":                    func(tr *Tree) (ChangeSet, error) { return tr.RemoveFromFamily("F1", "I7") },
		"remove, family dropped":          func(tr *Tree) (ChangeSet, error) { return tr.RemoveFromFamily("F9", "I30") },
		"delete the home person":          func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson("I28") },
		"delete a single parent":          func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson("I33") },
		"delete a man of three marriages": func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson("I20") },
		"delete the first person":         func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson("I1") },
		"delete the last person":          func(tr *Tree) (ChangeSet, error) { return tr.DeletePerson("I41") },
		"edit": func(tr *Tree) (ChangeSet, error) {
			return tr.EditPerson("I28", Facts{Given: Str("Zoli"), Deceased: Bool(true), Note: Str("")})
		},
		"photo":    func(tr *Tree) (ChangeSet, error) { return tr.RemovePhoto("I28", homePhoto) },
		"marriage": func(tr *Tree) (ChangeSet, error) { return tr.SetMarriage("F8", false, Date{}) },
	}
	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			tr := loadFixture(t, "small")
			original := tr.Serialize()
			done := run(t, tr, func() (ChangeSet, error) { return op(tr) })
			if done.cs.Empty() {
				t.Fatal("the operation changed nothing")
			}
			changed := tr.Serialize()
			// The change set survives the journal: JSON and back.
			var stored ChangeSet
			raw, err := json.Marshal(done.cs)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &stored); err != nil {
				t.Fatal(err)
			}
			undone := run(t, tr, func() (ChangeSet, error) { return tr.Revert(stored) })
			if !bytes.Equal(tr.Serialize(), original) {
				t.Errorf("the file differs from the original after undo")
			}
			if undone.cs.Op != "revert" || len(undone.cs.Records) != len(done.cs.Records) {
				t.Errorf("revert change set: %+v", undone.cs)
			}
			// Undo of the undo is the change again.
			run(t, tr, func() (ChangeSet, error) { return tr.Revert(undone.cs) })
			if !bytes.Equal(tr.Serialize(), changed) {
				t.Errorf("redo differs from the change")
			}
		})
	}
}

// The folded case of AddParent moves children between families and deletes
// one; undo puts all of it back.
func TestRevertOfMergedFamilies(t *testing.T) {
	tr := loadFixture(t, "small")
	run(t, tr, func() (ChangeSet, error) {
		return tr.AddSpouse("I27", NewPerson(named("Ákos", "Nyári")), SpouseOptions{})
	})
	original := tr.Serialize()
	done := run(t, tr, func() (ChangeSet, error) { return tr.AddParent("I30", Father, Existing("I42"), ParentOptions{}) })
	if tr.HasFamily("F9") {
		t.Fatal("F9 should have been folded into F15")
	}
	run(t, tr, func() (ChangeSet, error) { return tr.Revert(done.cs) })
	if !bytes.Equal(tr.Serialize(), original) {
		t.Errorf("the file differs from the original after undo")
	}
}

func TestRevertDoesNotGiveXrefsBack(t *testing.T) {
	tr := loadFixture(t, "small")
	cs, err := tr.AddChild("I28", NewPerson(named("Hanna", "Kovács")), ChildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Revert(cs); err != nil {
		t.Fatal(err)
	}
	cs, err = tr.AddChild("I28", NewPerson(named("Hanna", "Kovács")), ChildOptions{})
	if err != nil || cs.Person != "I43" {
		t.Errorf("after an undone I42 the next person is %q (%v), want I43", cs.Person, err)
	}
}

func TestRevertConflicts(t *testing.T) {
	t.Run("a record of the change was edited since", func(t *testing.T) {
		tr := loadFixture(t, "small")
		cs, err := tr.AddChild("I28", NewPerson(named("Hanna", "Kovács")), ChildOptions{})
		if err != nil {
			t.Fatal(err)
		}
		run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I42", Facts{Given: Str("Hanga")}) })
		refuse(t, tr, ErrConflict, func() (ChangeSet, error) { return tr.Revert(cs) })
	})
	t.Run("a deleted person's family was changed since", func(t *testing.T) {
		tr := loadFixture(t, "small")
		cs, err := tr.DeletePerson("I36")
		if err != nil {
			t.Fatal(err)
		}
		run(t, tr, func() (ChangeSet, error) {
			return tr.AddChild("I28", NewPerson(named("Hanna", "Kovács")), ChildOptions{})
		})
		refuse(t, tr, ErrConflict, func() (ChangeSet, error) { return tr.Revert(cs) })
	})
	t.Run("a created record is already gone", func(t *testing.T) {
		tr := loadFixture(t, "small")
		cs, err := tr.AddPerson(named("Hanna", "Kovács"))
		if err != nil {
			t.Fatal(err)
		}
		run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I42") })
		refuse(t, tr, ErrConflict, func() (ChangeSet, error) { return tr.Revert(cs) })
	})
	t.Run("unrelated changes in between are fine", func(t *testing.T) {
		tr := loadFixture(t, "small")
		cs, err := tr.DeletePerson("I33")
		if err != nil {
			t.Fatal(err)
		}
		run(t, tr, func() (ChangeSet, error) {
			return tr.AddChild("I28", NewPerson(named("Hanna", "Kovács")), ChildOptions{})
		})
		run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I2") })
		run(t, tr, func() (ChangeSet, error) { return tr.Revert(cs) })
		if p := mustPerson(t, tr, "I32"); !reflect.DeepEqual(p.Famc, []string{"F10", "F11"}) {
			t.Errorf("famc of I32: %v", p.Famc)
		}
		// The records are back where they were: I33 behind I32, F11 behind F10.
		ids := tr.PersonIDs()
		for i, id := range ids {
			if id == "I33" && ids[i-1] != "I32" {
				t.Errorf("I33 stands behind %s", ids[i-1])
			}
		}
		fams := tr.FamilyIDs()
		for i, id := range fams {
			if id == "F11" && fams[i-1] != "F10" {
				t.Errorf("F11 stands behind %s", fams[i-1])
			}
		}
	})
	t.Run("the old links would close a loop now", func(t *testing.T) {
		tr := loadFixture(t, "small")
		// I28 stops being the child of I6 ...
		cs, err := tr.RemoveFromFamily("F8", "I28")
		if err != nil {
			t.Fatal(err)
		}
		// ... and I6 becomes a child of I28's son, which is allowed now and
		// touches neither F8 nor I28.
		run(t, tr, func() (ChangeSet, error) { return tr.AddChild("I35", Existing("I6"), ChildOptions{}) })
		refuse(t, tr, ErrCycle, func() (ChangeSet, error) { return tr.Revert(cs) })
		checkTree(t, tr)
	})
	t.Run("nonsense", func(t *testing.T) {
		tr := loadFixture(t, "small")
		text := recordText(t, tr, "I1")
		for _, cs := range []ChangeSet{
			{Records: []RecordChange{{Xref: "", Before: "x", After: "y"}}},
			{Records: []RecordChange{{Xref: "I1"}}},
			{Records: []RecordChange{{Xref: "I1", Before: "garbage", After: text}}},
			{Records: []RecordChange{{Xref: "I1", Before: recordText(t, tr, "I2"), After: text}}},
			{Records: []RecordChange{{Xref: "I1", Before: text + "0 @I99@ INDI\n", After: text}}},
			{Records: []RecordChange{{Xref: "I1", Before: "x", After: text}, {Xref: "I1", Before: "x", After: text}}},
		} {
			refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.Revert(cs) })
		}
		// Old text that would break a link is a conflict, not a crash.
		broken := "0 @I1@ INDI\n1 NAME X /Y/\n1 FAMS @F1@\n1 FAMS @F9@\n"
		refuse(t, tr, ErrConflict, func() (ChangeSet, error) {
			return tr.Revert(ChangeSet{Records: []RecordChange{{Xref: "I1", Tag: "INDI", Before: broken, After: text}}})
		})
		// An empty change set is a change of nothing.
		run(t, tr, func() (ChangeSet, error) { return tr.Revert(ChangeSet{}) }).expect(t, ``)
	})
}

// A transaction that fails after it has created records and taken xrefs
// puts everything back: file, index, counters, revision. No operation can
// be made to fail that late with valid input (they validate first), so the
// failures here are forced: a _UID source that is stuck, and a transaction
// that leaves a one-sided link behind.
func TestFailedTransactionLeavesNoTrace(t *testing.T) {
	stuck := false
	next := seqUID()
	doc, err := gedcom.Parse(readFixture(t, "small.ged"))
	if err != nil {
		t.Fatal(err)
	}
	var tr *Tree
	tr = Load(doc, Options{Now: testNow, UID: func() string {
		if stuck {
			p, _ := tr.Person("I1")
			return p.UID // always one that is taken
		}
		return next()
	}})
	vm := vmJSON(t, tr.ViewModel())
	stuck = true
	refuse(t, tr, ErrInternal, func() (ChangeSet, error) {
		return tr.AddChild("I28", NewPerson(named("Kata", "Új")), ChildOptions{Unknown: true})
	})
	refuse(t, tr, ErrInternal, func() (ChangeSet, error) {
		return tr.AddParent("I38", Father, NewPerson(named("Ákos", "Új")), ParentOptions{})
	})

	// A new person and a new family, linked from the family's side only:
	// commit must notice and undo all of it.
	refuse(t, tr, ErrInternal, func() (ChangeSet, error) {
		stuck = false
		defer func() { stuck = true }()
		x := tr.begin("test")
		w := &who{isNew: true}
		if w.c, err = checkFacts(nil, named("Fél", "Kapcsolat")); err != nil {
			t.Fatal(err)
		}
		id := x.materialize(w)
		fid := x.newFamily()
		if id != "I42" || fid != "F15" {
			t.Fatalf("created %q and %q", id, fid)
		}
		x.edit(fid).Add(x.pointer(tagCHIL, id))
		x.linkPartner(fid, "I41", tagHUSB)
		return x.finish()
	})
	// An existing record changed and one removed, then a failed step.
	refuse(t, tr, ErrNotFound, func() (ChangeSet, error) {
		x := tr.begin("test")
		x.unlink("F12", "I35")
		x.deleteRecord("I40")
		x.remove("F14")
		x.newFamily()
		x.fault(errf(ErrNotFound, "forced"))
		return x.finish()
	})
	if got := vmJSON(t, tr.ViewModel()); got != vm {
		t.Errorf("the index changed:\n%s\n%s", vm, got)
	}
	checkTree(t, tr)

	// The numbers the failed transactions took were never written
	// anywhere, so the next real record gets them.
	stuck = false
	cs, err := tr.AddChild("I28", NewPerson(named("Kata", "Új")), ChildOptions{Unknown: true})
	if err != nil || cs.Person != "I42" || cs.Family != "F15" {
		t.Errorf("after the failures: %+v %v", cs, err)
	}
	checkTree(t, tr)
}
