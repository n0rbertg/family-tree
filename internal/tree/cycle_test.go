package tree

import (
	"fmt"
	"strings"
	"testing"
)

// Nobody becomes their own ancestor, through whichever operation it is
// tried. Line of descent in the small fixture:
//
//	I1 -> I6 -> I28 -> I35 -> I40, I41        (I38 is the mother of I40, I41;
//	                                           F13 is I38's parentless family)
func TestCycleAttempts(t *testing.T) {
	attempts := map[string]func(tr *Tree) (ChangeSet, error){
		// AddParent: the parent would be a descendant of the child.
		"parent: own child, no family yet": func(tr *Tree) (ChangeSet, error) { return tr.AddParent("I1", Father, Existing("I6"), ParentOptions{}) },
		"parent: great-great-grandchild":   func(tr *Tree) (ChangeSet, error) { return tr.AddParent("I1", Mother, Existing("I41"), ParentOptions{}) },
		"parent: own child, existing family": func(tr *Tree) (ChangeSet, error) {
			return tr.AddParent("I38", Father, Existing("I40"), ParentOptions{})
		},
		"parent: a sibling's grandchild": func(tr *Tree) (ChangeSet, error) {
			return tr.AddParent("I39", Mother, Existing("I41"), ParentOptions{})
		},
		"parent: a sibling": func(tr *Tree) (ChangeSet, error) {
			return tr.AddParent("I38", Father, Existing("I39"), ParentOptions{})
		},
		"parent: the child itself": func(tr *Tree) (ChangeSet, error) {
			return tr.AddParent("I38", Father, Existing("I38"), ParentOptions{})
		},
		"parent: named family, a grandchild": func(tr *Tree) (ChangeSet, error) {
			return tr.AddParent("I38", Mother, Existing("I41"), ParentOptions{Family: "F13"})
		},
		// AddSpouse into a family with children: the spouse would become
		// a parent of their own ancestors.
		"spouse: the family's own child": func(tr *Tree) (ChangeSet, error) {
			return tr.AddSpouse("I27", Existing("I30"), SpouseOptions{Family: "F9"})
		},
		"spouse: oneself": func(tr *Tree) (ChangeSet, error) { return tr.AddSpouse("I27", Existing("I27"), SpouseOptions{}) },
		// AddChild: the child would be an ancestor of a parent.
		"child: own father":                   func(tr *Tree) (ChangeSet, error) { return tr.AddChild("I28", Existing("I6"), ChildOptions{}) },
		"child: own great-grandfather":        func(tr *Tree) (ChangeSet, error) { return tr.AddChild("I35", Existing("I1"), ChildOptions{}) },
		"child: ancestor of the other parent": func(tr *Tree) (ChangeSet, error) { return tr.AddChild("I34", Existing("I1"), ChildOptions{}) },
		"child: oneself":                      func(tr *Tree) (ChangeSet, error) { return tr.AddChild("I28", Existing("I28"), ChildOptions{}) },
		"child: named family": func(tr *Tree) (ChangeSet, error) {
			return tr.AddChild("I38", Existing("I24"), ChildOptions{Family: "F14"})
		},
		"child: new family with other parent": func(tr *Tree) (ChangeSet, error) {
			return tr.AddChild("I26", Existing("I1"), ChildOptions{OtherParent: "I41"})
		},
		"child: the other parent": func(tr *Tree) (ChangeSet, error) {
			return tr.AddChild("I26", Existing("I4"), ChildOptions{OtherParent: "I4"})
		},
		"child: unknown other parent": func(tr *Tree) (ChangeSet, error) {
			return tr.AddChild("I41", Existing("I6"), ChildOptions{Unknown: true})
		},
		"child: no family yet": func(tr *Tree) (ChangeSet, error) { return tr.AddChild("I40", Existing("I2"), ChildOptions{}) },
		// AddSibling: joining a family means becoming a child of its parents.
		"sibling: ancestor joins the family":   func(tr *Tree) (ChangeSet, error) { return tr.AddSibling("I40", Existing("I1")) },
		"sibling: person joins a descendant's": func(tr *Tree) (ChangeSet, error) { return tr.AddSibling("I1", Existing("I40")) },
		"sibling: a parent of the family":      func(tr *Tree) (ChangeSet, error) { return tr.AddSibling("I30", Existing("I2")) },
		"sibling: oneself":                     func(tr *Tree) (ChangeSet, error) { return tr.AddSibling("I30", Existing("I30")) },
	}
	for name, attempt := range attempts {
		t.Run(name, func(t *testing.T) {
			tr := loadFixture(t, "small")
			refuse(t, tr, ErrCycle, func() (ChangeSet, error) { return attempt(tr) })
			checkTree(t, tr)
		})
	}
}

// What looks like a loop and is none must go through: relatives may marry,
// and somebody may be related to the same ancestor twice.
func TestNoFalseCycles(t *testing.T) {
	allowed := map[string]func(tr *Tree) (ChangeSet, error){
		"marry an aunt":       func(tr *Tree) (ChangeSet, error) { return tr.AddSpouse("I30", Existing("I4"), SpouseOptions{}) },
		"marry a grandparent": func(tr *Tree) (ChangeSet, error) { return tr.AddSpouse("I30", Existing("I6"), SpouseOptions{}) },
		"second cousins have a child": func(tr *Tree) (ChangeSet, error) {
			return tr.AddChild("I19", NewPerson(named("X", "Y")), ChildOptions{OtherParent: "I36"})
		},
		"a nephew as a child (adoption)": func(tr *Tree) (ChangeSet, error) { return tr.AddChild("I29", Existing("I35"), ChildOptions{}) },
		"a cousin as sibling's parent": func(tr *Tree) (ChangeSet, error) {
			return tr.AddParent("I38", Father, Existing("I19"), ParentOptions{})
		},
	}
	for name, op := range allowed {
		t.Run(name, func(t *testing.T) {
			tr := loadFixture(t, "small")
			run(t, tr, func() (ChangeSet, error) { return op(tr) })
		})
	}
}

// A line of 20,000 generations: validation and the loop check walk it with
// a loop of their own, so the depth of the tree is not the depth of the
// stack.
func TestDeepTreeDoesNotRecurse(t *testing.T) {
	const depth = 20000
	var b strings.Builder
	for i := 1; i <= depth; i++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME G%d /Hosszú/\n", i, i)
		if i > 1 {
			fmt.Fprintf(&b, "1 FAMC @F%d@\n", i-1)
		}
		if i < depth {
			fmt.Fprintf(&b, "1 FAMS @F%d@\n", i)
		}
		fmt.Fprintf(&b, "1 _UID u%d\n", i)
	}
	for i := 1; i < depth; i++ {
		fmt.Fprintf(&b, "0 @F%d@ FAM\n1 HUSB @I%d@\n1 CHIL @I%d@\n", i, i, i+1)
	}
	tr := parseTree(t, ged(b.String()))
	if !tr.Writable() || len(tr.Problems()) != 0 {
		t.Fatalf("problems: %v", tr.Problems())
	}
	last := fmt.Sprintf("I%d", depth)
	if _, err := tr.AddChild(last, Existing("I1"), ChildOptions{}); err == nil || !strings.Contains(err.Error(), "ancestor") {
		t.Errorf("the first of the line as child of the last: %v", err)
	}
	if _, err := tr.AddParent("I1", Father, Existing(last), ParentOptions{}); err == nil {
		t.Errorf("the last of the line as father of the first was accepted")
	}
	if _, err := tr.AddChild(last, NewPerson(named("Új", "Hosszú")), ChildOptions{}); err != nil {
		t.Errorf("a new child at the end: %v", err)
	}
	if vm := tr.ViewModel(); len(vm.Persons) != depth+1 {
		t.Errorf("view-model has %d people", len(vm.Persons))
	}
	// The same line closed into a ring is found, as one problem.
	ring := strings.Replace(b.String(), "0 @I1@ INDI\n1 NAME G1 /Hosszú/\n", fmt.Sprintf("0 @I1@ INDI\n1 NAME G1 /Hosszú/\n1 FAMC @F%d@\n", depth), 1)
	ring = strings.Replace(ring, fmt.Sprintf("1 FAMC @F%d@\n1 _UID u%d\n", depth-1, depth), fmt.Sprintf("1 FAMC @F%d@\n1 FAMS @F%d@\n1 _UID u%d\n", depth-1, depth, depth), 1)
	ring += fmt.Sprintf("0 @F%d@ FAM\n1 HUSB @I%d@\n1 CHIL @I1@\n", depth, depth)
	tr = parseTree(t, ged(ring))
	probs := tr.Problems()
	if tr.Writable() || len(probs) != 1 || probs[0].Code != ProblemCycle || !strings.Contains(probs[0].Detail, "20000 people") {
		t.Errorf("ring: writable %v, problems %v", tr.Writable(), probs)
	}
}
