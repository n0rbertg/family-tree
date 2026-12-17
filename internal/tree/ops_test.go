package tree

import (
	"reflect"
	"testing"
)

// The small fixture, for orientation (see testdata/fixtures/README.md):
//
//	F1   I1 + I2            -> I3 ... I14 (twelve children)
//	F2   I3 + I15           -> I16
//	F3   I17 + I5           -> I18
//	F4   I18 + I16          -> I19 (cousins)
//	F5-7 I20 + I21/I23/I25  -> I22 / I24 / I26
//	F8   I6 + I24           -> I27, I28, I29
//	F9   I27 alone          -> I30
//	F10  I29 + I31 (two men)-> I32 (adopted)
//	F11  I33 alone          -> I32 (birth)
//	F12  I28 + I34          -> I35, I36, I37
//	F13  no parents         -> I38, I39
//	F14  I35 + I38          -> I40, I41
//
// The next free ids are I42 and F15.

func TestAddPerson(t *testing.T) {
	tr := New(testOptions())
	r := run(t, tr, func() (ChangeSet, error) {
		return tr.AddPerson(Facts{Given: Str("Győző"), Surname: Str("Szűcs"), Sex: Str(SexMale),
			Birth: DatePtr(Date{Y: 1946, M: 3, D: 3}), BirthPlace: Str("Kecskemét")})
	})
	r.expect(t, `
		I1 created
		+ 0 @I1@ INDI
		+ 1 NAME Győző /Szűcs/
		+ 2 GIVN Győző
		+ 2 SURN Szűcs
		+ 1 SEX M
		+ 1 BIRT
		+ 2 DATE 3 MAR 1946
		+ 2 PLAC Kecskemét
		+ 1 _UID 00000000-0000-4000-8000-000000000001`)
	if r.cs.Person != "I1" || r.cs.Op != "add-person" || !reflect.DeepEqual(r.cs.Created("INDI"), []string{"I1"}) {
		t.Errorf("change set: %+v", r.cs)
	}
	if id, ok := tr.PersonByUID("00000000-0000-4000-8000-000000000001"); !ok || id != "I1" {
		t.Errorf("PersonByUID: %q %v", id, ok)
	}
	// Nothing but a name: sex is written as unknown.
	r = run(t, tr, func() (ChangeSet, error) { return tr.AddPerson(Facts{Surname: Str("Kovács")}) })
	r.expect(t, `
		I2 created
		+ 0 @I2@ INDI
		+ 1 NAME /Kovács/
		+ 2 SURN Kovács
		+ 1 SEX U
		+ 1 _UID 00000000-0000-4000-8000-000000000002`)

	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddPerson(Facts{}) })
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddPerson(named("  ", "/")) })
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) {
		return tr.AddPerson(Facts{Given: Str("X"), Sex: Str("male")})
	})
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) {
		return tr.AddPerson(Facts{Given: Str("X"), Birth: DatePtr(Date{Y: 1946, M: 2, D: 30})})
	})
}

func TestAddParent(t *testing.T) {
	father := Facts{Given: Str("Mihály"), Surname: Str("Kovács"), Birth: DatePtr(Date{Qualifier: QualAbout, Y: 1880}), Deceased: Bool(true)}

	t.Run("no parent family: one is created", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddParent("I1", Father, NewPerson(father), ParentOptions{}) })
		r.expect(t, `
			I42 created
			+ 0 @I42@ INDI
			+ 1 NAME Mihály /Kovács/
			+ 2 GIVN Mihály
			+ 2 SURN Kovács
			+ 1 SEX M
			+ 1 BIRT
			+ 2 DATE ABT 1880
			+ 1 DEAT Y
			+ 1 FAMS @F15@
			+ 1 _UID 00000000-0000-4000-8000-000000000001
			F15 created
			+ 0 @F15@ FAM
			+ 1 HUSB @I42@
			+ 1 CHIL @I1@
			I1
			+ 1 FAMC @F15@`)
		if r.cs.Person != "I42" || r.cs.Family != "F15" {
			t.Errorf("change set names %q, %q", r.cs.Person, r.cs.Family)
		}
		// The lines of the new person stand in the order other programs use.
		want := "0 @I42@ INDI\n1 NAME Mihály /Kovács/\n2 GIVN Mihály\n2 SURN Kovács\n1 SEX M\n1 BIRT\n2 DATE ABT 1880\n1 DEAT Y\n1 FAMS @F15@\n1 _UID 00000000-0000-4000-8000-000000000001\n"
		if got := recordText(t, tr, "I42"); got != want {
			t.Errorf("new person:\n%s", got)
		}
		if !reflect.DeepEqual(r.cs.Counters, Counters{"I": 42, "F": 15, "SUBM": 1}) {
			t.Errorf("counters in the change set: %v", r.cs.Counters)
		}
	})

	t.Run("free slot of the existing family is filled, the child is not touched", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) {
			return tr.AddParent("I30", Father, NewPerson(named("Ákos", "Nyári")), ParentOptions{})
		})
		r.expect(t, `
			I42 created
			F9
			+ 1 HUSB @I42@`)
		if got, want := recordText(t, tr, "F9"), "0 @F9@ FAM\n1 HUSB @I42@\n1 WIFE @I27@\n1 CHIL @I30@\n"; got != want {
			t.Errorf("F9:\n%s", got)
		}
		if r.cs.Family != "F9" {
			t.Errorf("family %q", r.cs.Family)
		}
	})

	t.Run("a second mother takes the free slot (labels come from SEX, not the slot)", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) {
			return tr.AddParent("I30", Mother, NewPerson(named("Emese", "Nyári")), ParentOptions{})
		})
		r.expect(t, `
			I42 created
			F9
			+ 1 HUSB @I42@`)
		if p, _ := tr.Person("I42"); p.Sex != SexFemale {
			t.Errorf("sex %q", p.Sex)
		}
		vm := tr.ViewModel()
		for _, f := range vm.Families {
			if f.ID == "F9" && (*f.Partners[0] != "I42" || *f.Partners[1] != "I27") {
				t.Errorf("partners of F9")
			}
		}
	})

	t.Run("unknown sex goes to the slot of the role", func(t *testing.T) {
		tr := loadFixture(t, "small")
		who := named("Ismeretlen", "Szülő")
		who.Sex = Str(SexUnknown)
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddParent("I38", Mother, NewPerson(who), ParentOptions{}) })
		r.expect(t, `
			I42 created
			F13
			+ 1 WIFE @I42@`)
		if got, want := recordText(t, tr, "F13"), "0 @F13@ FAM\n1 WIFE @I42@\n1 CHIL @I38@\n1 CHIL @I39@\n"; got != want {
			t.Errorf("F13:\n%s", got)
		}
		// It applies to the sibling too: same family.
		if p, _ := tr.Person("I39"); !reflect.DeepEqual(p.Famc, []string{"F13"}) {
			t.Errorf("sibling: %v", p.Famc)
		}
	})

	t.Run("link an existing person: new family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddParent("I1", Father, Existing("I20"), ParentOptions{}) })
		r.expect(t, `
			F15 created
			+ 0 @F15@ FAM
			+ 1 HUSB @I20@
			+ 1 CHIL @I1@
			I20
			+ 1 FAMS @F15@
			I1
			+ 1 FAMC @F15@`)
		if p, _ := tr.Person("I20"); !reflect.DeepEqual(p.Fams, []string{"F5", "F6", "F7", "F15"}) {
			t.Errorf("fams of I20: %v", p.Fams)
		}
	})

	t.Run("link an existing single parent: their family is used", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddParent("I34", Mother, Existing("I33"), ParentOptions{}) })
		r.expect(t, `
			F11
			+ 1 CHIL @I34@
			I34
			+ 1 FAMC @F11@`)
		// Born 1970, so in front of the child born 2008.
		if got, want := recordText(t, tr, "F11"), "0 @F11@ FAM\n1 WIFE @I33@\n1 CHIL @I34@\n1 CHIL @I32@\n"; got != want {
			t.Errorf("F11:\n%s", got)
		}
	})

	t.Run("the couple already has a family: the children move there", func(t *testing.T) {
		tr := loadFixture(t, "small")
		// I27 (single mother of I30 in F9) marries; "not the parent of I30".
		run(t, tr, func() (ChangeSet, error) {
			return tr.AddSpouse("I27", NewPerson(named("Ákos", "Nyári")), SpouseOptions{})
		}).expect(t, `
			I42 created
			F15 created
			I27
			+ 1 FAMS @F15@`)
		// Later: he is the father of I30 after all.
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddParent("I30", Father, Existing("I42"), ParentOptions{}) })
		r.expect(t, `
			I30
			- 1 FAMC @F9@
			+ 1 FAMC @F15@
			F15
			+ 1 CHIL @I30@
			F9 deleted
			I27
			- 1 FAMS @F9@`)
		if r.cs.Family != "F15" {
			t.Errorf("family %q", r.cs.Family)
		}
	})

	t.Run("a named family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		// I32 has two parent families: F10 (adoptive, full) and F11 (birth mother).
		refuse(t, tr, ErrFull, func() (ChangeSet, error) {
			return tr.AddParent("I32", Father, NewPerson(named("X", "Y")), ParentOptions{})
		})
		r := run(t, tr, func() (ChangeSet, error) {
			return tr.AddParent("I32", Father, NewPerson(named("Ákos", "Nyári")), ParentOptions{Family: "F11"})
		})
		r.expect(t, `
			I42 created
			F11
			+ 1 HUSB @I42@`)
	})

	t.Run("refusals", func(t *testing.T) {
		tr := loadFixture(t, "small")
		np := NewPerson(named("X", "Y"))
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddParent("I99", Father, np, ParentOptions{}) })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddParent("I1", Father, Existing("I99"), ParentOptions{}) })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddParent("I28", Father, np, ParentOptions{Family: "F99"}) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddParent("I1", "uncle", np, ParentOptions{}) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddParent("I1", Father, Target{}, ParentOptions{}) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) {
			return tr.AddParent("I1", Father, Target{ID: "I20", New: &Facts{Given: Str("X")}}, ParentOptions{})
		})
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddParent("I1", Father, NewPerson(Facts{}), ParentOptions{}) })
		refuse(t, tr, ErrFull, func() (ChangeSet, error) { return tr.AddParent("I28", Father, np, ParentOptions{}) })
		refuse(t, tr, ErrFull, func() (ChangeSet, error) { return tr.AddParent("I28", Mother, Existing("I2"), ParentOptions{}) })
		refuse(t, tr, ErrNotLinked, func() (ChangeSet, error) { return tr.AddParent("I28", Father, np, ParentOptions{Family: "F9"}) })
		refuse(t, tr, ErrAlreadyLinked, func() (ChangeSet, error) { return tr.AddParent("I30", Mother, Existing("I27"), ParentOptions{}) })
		refuse(t, tr, ErrCycle, func() (ChangeSet, error) { return tr.AddParent("I1", Father, Existing("I1"), ParentOptions{}) })
	})
}

func TestAddSpouse(t *testing.T) {
	husband := Facts{Given: Str("Ákos"), Surname: Str("Nyári"), Sex: Str(SexMale)}

	t.Run("new family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSpouse("I4", NewPerson(husband), SpouseOptions{}) })
		r.expect(t, `
			I42 created
			+ 0 @I42@ INDI
			+ 1 NAME Ákos /Nyári/
			+ 2 GIVN Ákos
			+ 2 SURN Nyári
			+ 1 SEX M
			+ 1 FAMS @F15@
			+ 1 _UID 00000000-0000-4000-8000-000000000001
			F15 created
			+ 0 @F15@ FAM
			+ 1 HUSB @I42@
			+ 1 WIFE @I4@
			I4
			+ 1 FAMS @F15@`)
		if got, want := recordText(t, tr, "F15"), "0 @F15@ FAM\n1 HUSB @I42@\n1 WIFE @I4@\n"; got != want {
			t.Errorf("F15:\n%s", got)
		}
	})

	t.Run("single parent with children: 'not their parent' makes a new family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSpouse("I27", NewPerson(husband), SpouseOptions{}) })
		r.expect(t, `
			I42 created
			F15 created
			+ 0 @F15@ FAM
			+ 1 HUSB @I42@
			+ 1 WIFE @I27@
			I27
			+ 1 FAMS @F15@`)
		if p, _ := tr.Person("I27"); !reflect.DeepEqual(p.Fams, []string{"F9", "F15"}) {
			t.Errorf("fams: %v", p.Fams)
		}
	})

	t.Run("single parent with children: 'also the parent of ...' joins the family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSpouse("I27", NewPerson(husband), SpouseOptions{Family: "F9"}) })
		r.expect(t, `
			I42 created
			F9
			+ 1 HUSB @I42@`)
		if r.cs.Family != "F9" || r.cs.Person != "I42" {
			t.Errorf("change set: %+v", r.cs)
		}
	})

	t.Run("two men, two unknowns, unknown and known", func(t *testing.T) {
		tr := loadFixture(t, "small")
		run(t, tr, func() (ChangeSet, error) { return tr.AddSpouse("I26", NewPerson(husband), SpouseOptions{}) })
		if got, want := recordText(t, tr, "F15"), "0 @F15@ FAM\n1 HUSB @I26@\n1 WIFE @I42@\n"; got != want {
			t.Errorf("two men:\n%s", got)
		}
		// I7 has no known sex.
		run(t, tr, func() (ChangeSet, error) {
			return tr.AddSpouse("I7", NewPerson(named("Valaki", "Más")), SpouseOptions{})
		})
		if got, want := recordText(t, tr, "F16"), "0 @F16@ FAM\n1 HUSB @I7@\n1 WIFE @I43@\n"; got != want {
			t.Errorf("two unknowns:\n%s", got)
		}
		tr2 := loadFixture(t, "small")
		run(t, tr2, func() (ChangeSet, error) { return tr2.AddSpouse("I7", NewPerson(husband), SpouseOptions{}) })
		if got, want := recordText(t, tr2, "F15"), "0 @F15@ FAM\n1 HUSB @I42@\n1 WIFE @I7@\n"; got != want {
			t.Errorf("unknown and man:\n%s", got)
		}
	})

	t.Run("link an existing person", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSpouse("I4", Existing("I26"), SpouseOptions{}) })
		r.expect(t, `
			F15 created
			+ 0 @F15@ FAM
			+ 1 HUSB @I26@
			+ 1 WIFE @I4@
			I4
			+ 1 FAMS @F15@
			I26
			+ 1 FAMS @F15@`)
		if r.cs.Created("INDI") != nil {
			t.Errorf("a person was created")
		}
	})

	t.Run("a family with one partner and no children is reused", func(t *testing.T) {
		tr := parseTree(t, ged("0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 SEX M\n1 FAMS @F1@\n1 _UID u1\n"+
			"0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 DATE 1900\n"))
		r := run(t, tr, func() (ChangeSet, error) {
			return tr.AddSpouse("I1", NewPerson(named("Anna", "Varga")), SpouseOptions{})
		})
		r.expect(t, `
			I2 created
			F1
			+ 1 WIFE @I2@`)
		if got, want := recordText(t, tr, "F1"), "0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n1 MARR\n2 DATE 1900\n"; got != want {
			t.Errorf("F1:\n%s", got)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		tr := loadFixture(t, "small")
		np := NewPerson(husband)
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddSpouse("I99", np, SpouseOptions{}) })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddSpouse("I4", Existing("I99"), SpouseOptions{}) })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddSpouse("I4", np, SpouseOptions{Family: "F99"}) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddSpouse("I4", NewPerson(Facts{}), SpouseOptions{}) })
		refuse(t, tr, ErrAlreadyLinked, func() (ChangeSet, error) { return tr.AddSpouse("I28", Existing("I34"), SpouseOptions{}) })
		refuse(t, tr, ErrAlreadyLinked, func() (ChangeSet, error) { return tr.AddSpouse("I34", Existing("I28"), SpouseOptions{}) })
		refuse(t, tr, ErrFull, func() (ChangeSet, error) { return tr.AddSpouse("I28", np, SpouseOptions{Family: "F12"}) })
		refuse(t, tr, ErrNotLinked, func() (ChangeSet, error) { return tr.AddSpouse("I28", np, SpouseOptions{Family: "F9"}) })
		refuse(t, tr, ErrCycle, func() (ChangeSet, error) { return tr.AddSpouse("I4", Existing("I4"), SpouseOptions{}) })
	})
}

func TestAddChild(t *testing.T) {
	baby := Facts{Given: Str("Hanna"), Surname: Str("Kovács"), Sex: Str(SexFemale), Birth: DatePtr(Date{Y: 1998, M: 4, D: 9})}

	t.Run("no family: a single-parent family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddChild("I4", NewPerson(baby), ChildOptions{}) })
		r.expect(t, `
			I42 created
			+ 0 @I42@ INDI
			+ 1 NAME Hanna /Kovács/
			+ 2 GIVN Hanna
			+ 2 SURN Kovács
			+ 1 SEX F
			+ 1 BIRT
			+ 2 DATE 9 APR 1998
			+ 1 FAMC @F15@
			+ 1 _UID 00000000-0000-4000-8000-000000000001
			F15 created
			+ 0 @F15@ FAM
			+ 1 WIFE @I4@
			+ 1 CHIL @I42@
			I4
			+ 1 FAMS @F15@`)
	})

	t.Run("one family: it is used, and the child takes its place by age", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddChild("I28", NewPerson(baby), ChildOptions{}) })
		r.expect(t, `
			I42 created
			F12
			+ 1 CHIL @I42@`)
		want := "0 @F12@ FAM\n1 HUSB @I28@\n1 WIFE @I34@\n1 MARR\n2 DATE 8 AUG 1992\n2 PLAC Szeged\n" +
			"1 CHIL @I35@\n1 CHIL @I36@\n1 CHIL @I42@\n1 CHIL @I37@\n"
		if got := recordText(t, tr, "F12"); got != want {
			t.Errorf("F12:\n%s", got)
		}
		// The same from the other parent.
		r = run(t, tr, func() (ChangeSet, error) {
			return tr.AddChild("I34", NewPerson(named("Kinga", "Kovács")), ChildOptions{})
		})
		r.expect(t, `
			I43 created
			F12
			+ 1 CHIL @I43@`)
		if f, _ := tr.Family("F12"); !reflect.DeepEqual(f.Children, []string{"I35", "I36", "I42", "I37", "I43"}) {
			t.Errorf("children: %v", f.Children)
		}
	})

	t.Run("several families: the caller has to choose", func(t *testing.T) {
		tr := loadFixture(t, "small")
		refuse(t, tr, ErrChoose, func() (ChangeSet, error) { return tr.AddChild("I20", NewPerson(baby), ChildOptions{}) })

		run(t, tr, func() (ChangeSet, error) { return tr.AddChild("I20", NewPerson(baby), ChildOptions{Family: "F6"}) }).expect(t, `
			I42 created
			F6
			+ 1 CHIL @I42@`)
		run(t, tr, func() (ChangeSet, error) {
			return tr.AddChild("I20", NewPerson(baby), ChildOptions{OtherParent: "I25"})
		}).expect(t, `
			I43 created
			F7
			+ 1 CHIL @I43@`)
		// Another partner altogether: a family for the two.
		run(t, tr, func() (ChangeSet, error) {
			return tr.AddChild("I20", NewPerson(baby), ChildOptions{OtherParent: "I15"})
		}).expect(t, `
			I44 created
			F15 created
			+ 0 @F15@ FAM
			+ 1 HUSB @I20@
			+ 1 WIFE @I15@
			+ 1 CHIL @I44@
			I20
			+ 1 FAMS @F15@
			I15
			+ 1 FAMS @F15@`)
		// Other parent unknown: a single-parent family, shared by later
		// children of unknown other parent.
		run(t, tr, func() (ChangeSet, error) { return tr.AddChild("I20", NewPerson(baby), ChildOptions{Unknown: true}) }).expect(t, `
			I45 created
			F16 created
			+ 0 @F16@ FAM
			+ 1 HUSB @I20@
			+ 1 CHIL @I45@
			I20
			+ 1 FAMS @F16@`)
		run(t, tr, func() (ChangeSet, error) { return tr.AddChild("I20", NewPerson(baby), ChildOptions{Unknown: true}) }).expect(t, `
			I46 created
			F16
			+ 1 CHIL @I46@`)
	})

	t.Run("link an existing person", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddChild("I4", Existing("I31"), ChildOptions{}) })
		r.expect(t, `
			F15 created
			+ 0 @F15@ FAM
			+ 1 WIFE @I4@
			+ 1 CHIL @I31@
			I4
			+ 1 FAMS @F15@
			I31
			+ 1 FAMC @F15@`)
	})

	t.Run("a second parent family goes behind the first, which stays the displayed one", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddChild("I27", Existing("I41"), ChildOptions{}) })
		r.expect(t, `
			F9
			+ 1 CHIL @I41@
			I41
			+ 1 FAMC @F9@`)
		if p, _ := tr.Person("I41"); !reflect.DeepEqual(p.Famc, []string{"F14", "F9"}) {
			t.Errorf("famc: %v", p.Famc)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		tr := loadFixture(t, "small")
		np := NewPerson(baby)
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddChild("I99", np, ChildOptions{}) })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddChild("I4", Existing("I99"), ChildOptions{}) })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddChild("I28", np, ChildOptions{Family: "F99"}) })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddChild("I28", np, ChildOptions{OtherParent: "I99"}) })
		refuse(t, tr, ErrNotLinked, func() (ChangeSet, error) { return tr.AddChild("I28", np, ChildOptions{Family: "F9"}) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddChild("I28", np, ChildOptions{Family: "F12", Unknown: true}) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddChild("I28", np, ChildOptions{OtherParent: "I28"}) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddChild("I28", NewPerson(Facts{}), ChildOptions{}) })
		refuse(t, tr, ErrAlreadyLinked, func() (ChangeSet, error) { return tr.AddChild("I28", Existing("I35"), ChildOptions{}) })
		refuse(t, tr, ErrCycle, func() (ChangeSet, error) { return tr.AddChild("I28", Existing("I28"), ChildOptions{}) })
		refuse(t, tr, ErrCycle, func() (ChangeSet, error) { return tr.AddChild("I28", Existing("I4"), ChildOptions{OtherParent: "I4"}) })
	})
}

func TestAddSibling(t *testing.T) {
	sister := Facts{Given: Str("Réka"), Surname: Str("Kovács"), Sex: Str(SexFemale), Birth: DatePtr(Date{Y: 1970})}

	t.Run("the parent family is reused", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSibling("I28", NewPerson(sister)) })
		r.expect(t, `
			I42 created
			F8
			+ 1 CHIL @I42@`)
		// Born 1970: between I28 (1968) and I29 (1972).
		if f, _ := tr.Family("F8"); !reflect.DeepEqual(f.Children, []string{"I27", "I28", "I42", "I29"}) {
			t.Errorf("children: %v", f.Children)
		}
		if p, _ := tr.Person("I42"); !reflect.DeepEqual(p.Famc, []string{"F8"}) {
			t.Errorf("famc: %v", p.Famc)
		}
	})

	t.Run("no parent family: one without parents, both as children", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSibling("I34", NewPerson(sister)) })
		r.expect(t, `
			I42 created
			F15 created
			+ 0 @F15@ FAM
			+ 1 CHIL @I34@
			+ 1 CHIL @I42@
			I34
			+ 1 FAMC @F15@`)
		// I34 was born on 30 OCT 1970 and the sister "1970": no telling,
		// so the order of entry stands.
		if got, want := recordText(t, tr, "F15"), "0 @F15@ FAM\n1 CHIL @I34@\n1 CHIL @I42@\n"; got != want {
			t.Errorf("F15:\n%s", got)
		}
	})

	t.Run("an existing person with parents: the other one joins that family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSibling("I34", Existing("I39")) })
		r.expect(t, `
			F13
			+ 1 CHIL @I34@
			I34
			+ 1 FAMC @F13@`)
		if r.cs.Family != "F13" || r.cs.Person != "I39" {
			t.Errorf("change set: %+v", r.cs)
		}
	})

	t.Run("an existing person without parents joins the person's family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSibling("I28", Existing("I31")) })
		r.expect(t, `
			F8
			+ 1 CHIL @I31@
			I31
			+ 1 FAMC @F8@`)
	})

	t.Run("two existing people without parents", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.AddSibling("I34", Existing("I31")) })
		r.expect(t, `
			F15 created
			+ 0 @F15@ FAM
			+ 1 CHIL @I34@
			+ 1 CHIL @I31@
			I34
			+ 1 FAMC @F15@
			I31
			+ 1 FAMC @F15@`)
	})

	t.Run("refusals", func(t *testing.T) {
		tr := loadFixture(t, "small")
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddSibling("I99", NewPerson(sister)) })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.AddSibling("I28", Existing("I99")) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.AddSibling("I28", NewPerson(Facts{})) })
		refuse(t, tr, ErrAlreadyLinked, func() (ChangeSet, error) { return tr.AddSibling("I28", Existing("I29")) })
		refuse(t, tr, ErrBothHaveParents, func() (ChangeSet, error) { return tr.AddSibling("I28", Existing("I38")) })
		refuse(t, tr, ErrCycle, func() (ChangeSet, error) { return tr.AddSibling("I28", Existing("I28")) })
	})
}

func TestRemoveFromFamily(t *testing.T) {
	t.Run("a child leaves; nobody is deleted", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.RemoveFromFamily("F12", "I36") })
		r.expect(t, `
			F12
			- 1 CHIL @I36@
			I36
			- 1 FAMC @F12@`)
		if !tr.HasPerson("I36") {
			t.Errorf("the person is gone")
		}
	})

	t.Run("a parent leaves a family with children: the family stays", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.RemoveFromFamily("F12", "I34") })
		r.expect(t, `
			F12
			- 1 WIFE @I34@
			I34
			- 1 FAMS @F12@`)
		if f, _ := tr.Family("F12"); f.Partners != [2]string{"I28", ""} || len(f.Children) != 3 {
			t.Errorf("F12: %+v", f)
		}
	})

	t.Run("a couple without children: the family goes, both people stay", func(t *testing.T) {
		tr := loadFixture(t, "small")
		run(t, tr, func() (ChangeSet, error) { return tr.AddSpouse("I4", Existing("I26"), SpouseOptions{}) })
		r := run(t, tr, func() (ChangeSet, error) { return tr.RemoveFromFamily("F15", "I26") })
		r.expect(t, `
			F15 deleted
			I26
			- 1 FAMS @F15@
			I4
			- 1 FAMS @F15@`)
		if !tr.HasPerson("I4") || !tr.HasPerson("I26") || tr.HasFamily("F15") {
			t.Errorf("wrong records left")
		}
	})

	t.Run("the only child of a single parent: the family goes", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.RemoveFromFamily("F9", "I30") })
		r.expect(t, `
			F9 deleted
			I30
			- 1 FAMC @F9@
			I27
			- 1 FAMS @F9@`)
	})

	t.Run("one of two siblings without parents: the family goes", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.RemoveFromFamily("F13", "I39") })
		r.expect(t, `
			F13 deleted
			I39
			- 1 FAMC @F13@
			I38
			- 1 FAMC @F13@`)
	})

	t.Run("one of three siblings without parents: the group stays", func(t *testing.T) {
		tr := loadFixture(t, "small")
		run(t, tr, func() (ChangeSet, error) { return tr.AddSibling("I38", NewPerson(named("Emma", "Szűcs"))) })
		r := run(t, tr, func() (ChangeSet, error) { return tr.RemoveFromFamily("F13", "I38") })
		r.expect(t, `
			F13
			- 1 CHIL @I38@
			I38
			- 1 FAMC @F13@`)
	})

	t.Run("the adoption link goes with its PEDI line, the other FAMC is not touched", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.RemoveFromFamily("F10", "I32") })
		r.expect(t, `
			F10
			- 1 CHIL @I32@
			I32
			- 1 FAMC @F10@
			- 2 PEDI adopted`)
		if p, _ := tr.Person("I32"); !reflect.DeepEqual(p.Famc, []string{"F11"}) {
			t.Errorf("famc: %v", p.Famc)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		tr := loadFixture(t, "small")
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.RemoveFromFamily("F99", "I1") })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.RemoveFromFamily("F1", "I99") })
		refuse(t, tr, ErrNotLinked, func() (ChangeSet, error) { return tr.RemoveFromFamily("F1", "I28") })
	})
}

func TestDeletePerson(t *testing.T) {
	t.Run("a child", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I41") })
		r.expect(t, `
			I41 deleted
			F14
			- 1 CHIL @I41@`)
		if tr.HasPerson("I41") || !reflect.DeepEqual(r.cs.Deleted("INDI"), []string{"I41"}) {
			t.Errorf("not deleted")
		}
		if _, ok := tr.PersonByUID("no such"); ok {
			t.Errorf("PersonByUID finds nonsense")
		}
	})

	t.Run("a parent: the family stays with the other parent and the children", func(t *testing.T) {
		tr := loadFixture(t, "small")
		before, _ := tr.Person("I34")
		r := run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I34") })
		r.expect(t, `
			I34 deleted
			F12
			- 1 WIFE @I34@`)
		var photos []string
		for _, ph := range before.Photos {
			photos = append(photos, ph.ID)
		}
		if len(photos) != 1 || !reflect.DeepEqual(r.cs.ReleasedMedia, photos) {
			t.Errorf("released media %v, the person had %v", r.cs.ReleasedMedia, photos)
		}
		if tr.MediaReferenced(photos[0]) {
			t.Errorf("the photo still counts as referenced")
		}
		if _, ok := tr.PersonByUID(before.UID); ok {
			t.Errorf("the _UID still resolves")
		}
	})

	t.Run("a single parent of one child: the family is dropped, the child keeps the other family", func(t *testing.T) {
		tr := loadFixture(t, "small")
		r := run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I33") })
		r.expect(t, `
			I33 deleted
			F11 deleted
			I32
			- 1 FAMC @F11@
			- 2 PEDI birth`)
		if p := mustPerson(t, tr, "I32"); !reflect.DeepEqual(p.Famc, []string{"F10"}) {
			t.Errorf("famc of I32: %v", p.Famc)
		}
	})

	t.Run("both parents: the sibling group stays", func(t *testing.T) {
		tr := loadFixture(t, "small")
		run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I1") }).expect(t, `
			I1 deleted
			F1
			- 1 HUSB @I1@`)
		run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I2") }).expect(t, `
			I2 deleted
			F1
			- 1 WIFE @I2@`)
		f, ok := tr.Family("F1")
		if !ok || f.Partners != [2]string{"", ""} || len(f.Children) != 12 {
			t.Errorf("F1: %+v", f)
		}
	})

	t.Run("three marriages", func(t *testing.T) {
		tr := loadFixture(t, "small")
		run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I20") }).expect(t, `
			I20 deleted
			F5
			- 1 HUSB @I20@
			F6
			- 1 HUSB @I20@
			F7
			- 1 HUSB @I20@`)
	})

	t.Run("a spouse without children: the family is dropped", func(t *testing.T) {
		tr := loadFixture(t, "small")
		run(t, tr, func() (ChangeSet, error) {
			return tr.AddSpouse("I4", NewPerson(named("Ákos", "Nyári")), SpouseOptions{})
		})
		run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I42") }).expect(t, `
			I42 deleted
			F15 deleted
			I4
			- 1 FAMS @F15@`)
	})

	t.Run("other pointers to the person go too; shared records stay, private ones go", func(t *testing.T) {
		tr := parseTree(t, ged(
			"0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 ASSO @I2@\n2 RELA godparent\n1 NOTE @N1@\n1 _UID u1\n"+
				"0 @I2@ INDI\n1 NAME Anna /Varga/\n1 NOTE @N1@\n1 NOTE @N2@\n1 OBJE @M1@\n1 FAMC @F1@\n1 _UID u2\n"+
				"0 @I3@ INDI\n1 NAME Béla /Varga/\n1 ADOP\n2 FAMC @F1@\n1 FAMC @F1@\n1 _UID u3\n"+
				"0 @F1@ FAM\n1 CHIL @I2@\n1 CHIL @I3@\n"+
				"0 @N1@ NOTE shared\n0 @N2@ NOTE private\n"+
				"0 @M1@ OBJE\n1 FILE media/"+hexID('a')+".jpg\n2 FORM jpg\n"))
		if !tr.Writable() {
			t.Fatal(tr.Problems())
		}
		r := run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I2") })
		r.expect(t, `
			I2 deleted
			I1
			- 1 ASSO @I2@
			- 2 RELA godparent
			F1 deleted
			I3
			- 1 FAMC @F1@
			- 2 FAMC @F1@
			N2 deleted
			M1 deleted`)
		if !reflect.DeepEqual(r.cs.ReleasedMedia, []string{hexID('a')}) {
			t.Errorf("released: %v", r.cs.ReleasedMedia)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		tr := loadFixture(t, "small")
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.DeletePerson("I99") })
		refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.DeletePerson("F1") })
	})
}

func TestSetMarriage(t *testing.T) {
	tr := loadFixture(t, "small")
	run(t, tr, func() (ChangeSet, error) { return tr.SetMarriage("F10", true, Date{}) }).expect(t, `
		F10
		+ 1 MARR Y`)
	if got, want := recordText(t, tr, "F10"), "0 @F10@ FAM\n1 HUSB @I29@\n1 WIFE @I31@\n1 MARR Y\n1 CHIL @I32@\n"; got != want {
		t.Errorf("F10:\n%s", got)
	}
	run(t, tr, func() (ChangeSet, error) { return tr.SetMarriage("F10", true, Date{Y: 2015, M: 6}) }).expect(t, `
		F10
		- 1 MARR Y
		+ 1 MARR
		+ 2 DATE JUN 2015`)
	run(t, tr, func() (ChangeSet, error) { return tr.SetMarriage("F10", true, Date{Y: 2015, M: 6}) }).expect(t, ``)
	run(t, tr, func() (ChangeSet, error) { return tr.SetMarriage("F1", true, Date{Y: 1933, M: 5, D: 21}) }).expect(t, `
		F1
		- 2 DATE 20 MAY 1933
		+ 2 DATE 21 MAY 1933`)
	run(t, tr, func() (ChangeSet, error) { return tr.SetMarriage("F1", true, Date{}) }).expect(t, `
		F1
		- 2 DATE 21 MAY 1933`)
	run(t, tr, func() (ChangeSet, error) { return tr.SetMarriage("F10", false, Date{}) }).expect(t, `
		F10
		- 1 MARR
		- 2 DATE JUN 2015`)
	if f, _ := tr.Family("F1"); !f.Married || !f.Marriage.IsZero() {
		t.Errorf("F1: %+v", f)
	}
	refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.SetMarriage("F99", true, Date{}) })
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.SetMarriage("F1", false, Date{Y: 1933}) })
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.SetMarriage("F1", true, Date{Y: 1933, M: 13}) })
}

func mustPerson(t testing.TB, tr *Tree, id string) Person {
	t.Helper()
	p, ok := tr.Person(id)
	if !ok {
		t.Fatalf("no person %s", id)
	}
	return p
}

// hexID returns a media id made of one digit.
func hexID(c byte) string {
	b := make([]byte, 64)
	for i := range b {
		b[i] = c
	}
	return string(b)
}

// Deleting a person removes the lines that point to them, wherever they
// are, but an identifier that merely looks like a pointer is not a link.
func TestDeletePersonKeepsLookalikeUIDs(t *testing.T) {
	tr := parseTree(t, ged("0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 _UID u1\n"+
		"0 @I2@ INDI\n1 NAME Anna /Varga/\n1 _UID @I1@\n1 ASSO @I1@\n2 RELA godparent\n1 ALIA  @I1@\n"))
	run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I1") }).expect(t, `
		I1 deleted
		I2
		- 1 ASSO @I1@
		- 2 RELA godparent
		- 1 ALIA  @I1@`)
	if p := mustPerson(t, tr, "I2"); p.UID != "@I1@" {
		t.Errorf("the _UID is %q", p.UID)
	}
}
