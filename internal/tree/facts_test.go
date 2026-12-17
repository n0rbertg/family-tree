package tree

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const homePhoto = "6458840643b48b4c4abf447471749b8b077f342a41ad330237e44491a9230d53"

func TestPersonReadsTheFacts(t *testing.T) {
	tr := loadFixture(t, "small")
	got := mustPerson(t, tr, "I28")
	want := Person{
		ID: "I28", UID: "ec28cb32-3f79-40a0-a00b-ae8ff41c45ce",
		Given: "Zoltán", Surname: "Kovács", Sex: SexMale,
		Birth: Date{Qualifier: QualExact, Y: 1968, M: 6, D: 22}, BirthPlace: "Budapest",
		Note:   "Kitalált személy: a tesztadatok kiindulópontja.\nKét teljes nemzedék van fölötte és alatta.",
		Photos: []Photo{{ID: homePhoto, Main: true}},
		Famc:   []string{"F8"}, Fams: []string{"F12"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if p := mustPerson(t, tr, "I34"); p.MarriedName != "Kovácsné Hegedűs Ágnes" || p.Given != "Ágnes" {
		t.Errorf("married name: %+v", p)
	}
	if p := mustPerson(t, tr, "I21"); !p.Deceased || !p.Death.IsZero() {
		t.Errorf("1 DEAT Y: %+v", p)
	}
	if p := mustPerson(t, tr, "I20"); p.Birth != (Date{Qualifier: QualAbout, Y: 1908}) {
		t.Errorf("ABT: %+v", p.Birth)
	}
	if _, ok := tr.Person("F1"); ok {
		t.Errorf("a family is not a person")
	}
}

func TestEditPersonNames(t *testing.T) {
	tr := loadFixture(t, "small")

	// Setting every field to what it is changes nothing at all.
	cur := mustPerson(t, tr, "I28")
	run(t, tr, func() (ChangeSet, error) {
		return tr.EditPerson("I28", Facts{Given: &cur.Given, Surname: &cur.Surname, MarriedName: Str(""), Sex: &cur.Sex,
			Birth: &cur.Birth, BirthPlace: &cur.BirthPlace, Death: &cur.Death, DeathPlace: Str(""), Note: &cur.Note})
	}).expect(t, ``)

	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Given: Str("Zoltán Béla")}) }).expect(t, `
		I28
		- 1 NAME Zoltán /Kovács/
		- 2 GIVN Zoltán
		+ 1 NAME Zoltán Béla /Kovács/
		+ 2 GIVN Zoltán Béla`)

	// "Borbála //" has no surname and no SURN line.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I25", Facts{Surname: Str("Tóth")}) }).expect(t, `
		I25
		- 1 NAME Borbála //
		+ 1 NAME Borbála /Tóth/
		+ 2 SURN Tóth`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I25", Facts{Surname: Str("")}) }).expect(t, `
		I25
		+ 1 NAME Borbála //
		- 1 NAME Borbála /Tóth/
		- 2 SURN Tóth`)

	// Married name: set, change, remove.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I4", Facts{MarriedName: Str("Nyári Ákosné")}) }).expect(t, `
		I4
		+ 1 NAME Nyári Ákosné
		+ 2 TYPE married`)
	if got := recordText(t, tr, "I4"); !strings.HasPrefix(got, "0 @I4@ INDI\n1 NAME Mária /Kovács/\n2 GIVN Mária\n2 SURN Kovács\n1 NAME Nyári Ákosné\n2 TYPE married\n1 SEX F\n") {
		t.Errorf("I4:\n%s", got)
	}
	run(t, tr, func() (ChangeSet, error) {
		return tr.EditPerson("I4", Facts{MarriedName: Str("Nyáriné Kovács Mária")})
	}).expect(t, `
		I4
		- 1 NAME Nyári Ákosné
		+ 1 NAME Nyáriné Kovács Mária`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I4", Facts{MarriedName: Str("")}) }).expect(t, `
		I4
		- 1 NAME Nyáriné Kovács Mária
		- 2 TYPE married`)

	refuse(t, tr, ErrNotFound, func() (ChangeSet, error) { return tr.EditPerson("I99", Facts{Given: Str("X")}) })
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Given: Str(""), Surname: Str(" ")}) })
	// I7 is "/Kovács/": taking the surname away would leave nothing.
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I7", Facts{Surname: Str("")}) })
}

func TestEditPersonSex(t *testing.T) {
	tr := loadFixture(t, "small")
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I7", Facts{Sex: Str(SexMale)}) }).expect(t, `
		I7
		- 1 SEX U
		+ 1 SEX M`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I7", Facts{Sex: Str(SexUnknown)}) }).expect(t, `
		I7
		- 1 SEX M
		+ 1 SEX U`)
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I7", Facts{Sex: Str("X")}) })

	// A person without a SEX line: "unknown" writes nothing, "F" adds the line.
	tr = parseTree(t, ged("0 @I1@ INDI\n1 NAME Kis /Baba/\n1 _CUSTOM kept\n1 _UID u1\n"))
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Sex: Str(SexUnknown)}) }).expect(t, ``)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Sex: Str(SexFemale)}) }).expect(t, `
		I1
		+ 1 SEX F`)
	if got, want := recordText(t, tr, "I1"), "0 @I1@ INDI\n1 NAME Kis /Baba/\n1 SEX F\n1 _CUSTOM kept\n1 _UID u1\n"; got != want {
		t.Errorf("I1:\n%s", got)
	}
}

func TestEditPersonBirthAndDeath(t *testing.T) {
	tr := loadFixture(t, "small")
	// Every form of date the application offers.
	for _, c := range []struct {
		d    Date
		line string
	}{
		{Date{Y: 1968, M: 6, D: 23}, "23 JUN 1968"},
		{Date{Qualifier: QualExact, Y: 1968, M: 6}, "JUN 1968"},
		{Date{Y: 1968}, "1968"},
		{Date{Qualifier: QualAbout, Y: 1968}, "ABT 1968"},
		{Date{Qualifier: QualBefore, Y: 1968, M: 6}, "BEF JUN 1968"},
		{Date{Qualifier: QualAfter, Y: 1968, M: 2, D: 29}, "AFT 29 FEB 1968"},
	} {
		before := recordText(t, tr, "I28")
		r := run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Birth: &c.d}) })
		rem, add := lineDiff(before, recordText(t, tr, "I28"))
		if len(rem) != 1 || len(add) != 1 || add[0] != "2 DATE "+c.line || len(r.diff) != 1 {
			t.Errorf("%+v: removed %v, added %v", c.d, rem, add)
		}
		want := c.d
		want.Qualifier = map[string]string{"": QualExact}[c.d.Qualifier] + c.d.Qualifier
		if got := mustPerson(t, tr, "I28").Birth; got != want {
			t.Errorf("read back %+v, want %+v", got, want)
		}
	}
	for _, bad := range []Date{
		{Y: 1968, M: 2, D: 30}, {Y: 1968, M: 13}, {Y: 1968, D: 5}, {Y: -4}, {Y: 10000}, {M: 5}, {D: 5},
		{Qualifier: "circa", Y: 1968}, {Y: 1968, Text: "1968"}, {Text: "sometime"},
	} {
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Birth: &bad}) })
	}

	// Removing the date keeps the place; removing both removes the event.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Birth: &Date{}}) }).expect(t, `
		I28
		- 2 DATE AFT 29 FEB 1968`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{BirthPlace: Str("")}) }).expect(t, `
		I28
		- 1 BIRT
		- 2 PLAC Budapest`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{BirthPlace: Str("Kiskunfélegyháza")}) }).expect(t, `
		I28
		+ 1 BIRT
		+ 2 PLAC Kiskunfélegyháza`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Birth: &Date{Y: 1968}}) }).expect(t, `
		I28
		+ 2 DATE 1968`)
	if got := recordText(t, tr, "I28"); !strings.Contains(got, "1 SEX M\n1 BIRT\n2 DATE 1968\n2 PLAC Kiskunfélegyháza\n1 OCCU") {
		t.Errorf("order of the birth lines:\n%s", got)
	}

	// Living -> deceased, date unknown -> date -> date removed -> living.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Deceased: Bool(true)}) }).expect(t, `
		I28
		+ 1 DEAT Y`)
	if got := recordText(t, tr, "I28"); !strings.Contains(got, "2 PLAC Kiskunfélegyháza\n1 DEAT Y\n1 OCCU") {
		t.Errorf("place of the death line:\n%s", got)
	}
	if p := mustPerson(t, tr, "I28"); !p.Deceased || !p.Death.IsZero() {
		t.Errorf("deceased, date unknown: %+v", p)
	}
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Deceased: Bool(true)}) }).expect(t, ``)
	run(t, tr, func() (ChangeSet, error) {
		return tr.EditPerson("I28", Facts{Death: &Date{Y: 2020, M: 11}, DeathPlace: Str("Szeged")})
	}).expect(t, `
		I28
		- 1 DEAT Y
		+ 1 DEAT
		+ 2 DATE NOV 2020
		+ 2 PLAC Szeged`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Death: &Date{}}) }).expect(t, `
		I28
		- 2 DATE NOV 2020`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{DeathPlace: Str("")}) }).expect(t, `
		I28
		- 1 DEAT
		- 2 PLAC Szeged
		+ 1 DEAT Y`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Deceased: Bool(false)}) }).expect(t, `
		I28
		- 1 DEAT Y`)
	if p := mustPerson(t, tr, "I28"); p.Deceased {
		t.Errorf("still deceased")
	}
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Deceased: Bool(false)}) }).expect(t, ``)

	// "Living" removes a death with all its details.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Deceased: Bool(false)}) }).expect(t, `
		I1
		- 1 DEAT
		- 2 DATE 3 NOV 1987
		- 2 PLAC Kecskemét`)

	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) {
		return tr.EditPerson("I28", Facts{Deceased: Bool(false), Death: &Date{Y: 2020}})
	})
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) {
		return tr.EditPerson("I28", Facts{Deceased: Bool(false), DeathPlace: Str("Szeged")})
	})
	// Died before born: a typing error.
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Death: &Date{Y: 1946}}) })
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I2", Facts{Birth: &Date{Y: 2001}}) })
	// ...but "born before 1930, died 1925" is no contradiction.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I25", Facts{Death: &Date{Y: 1925}}) })
}

func TestEditPersonKeepsWhatItDoesNotKnow(t *testing.T) {
	rec := "0 @I1@ INDI\n1 NAME /Tóth/ Pál\n2 NICK Pali\n2 SOUR @S1@\n1 SEX M\n" +
		"1 BIRT\n2 DATE BET 1900 AND 1905\n2 PLAC Makó\n3 MAP\n4 LATI N46.2\n2 SOUR @S1@\n3 PAGE 12\n" +
		"1 DEAT\n2 DATE @#DJULIAN@ 3 MAR 1950\n2 CAUS influenza\n" +
		"1 _CUSTOM  spaced   value\n1 RESI\n2 ADDR Fő utca 1.\n1 _UID u1\n"
	tr := parseTree(t, ged(rec+"0 @S1@ SOUR\n1 TITL Anyakönyv\n"))
	p := mustPerson(t, tr, "I1")
	if p.Given != "Pál" || p.Surname != "Tóth" || p.Birth != (Date{Text: "BET 1900 AND 1905"}) || p.Death != (Date{Text: "@#DJULIAN@ 3 MAR 1950"}) {
		t.Fatalf("read: %+v", p)
	}
	// Sending back what was read changes nothing: not the surname-first
	// name, not the dates the application cannot edit.
	run(t, tr, func() (ChangeSet, error) {
		return tr.EditPerson("I1", Facts{Given: &p.Given, Surname: &p.Surname, Birth: &p.Birth, Death: &p.Death, BirthPlace: &p.BirthPlace})
	}).expect(t, ``)
	// Such a date cannot be typed in...
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Birth: &Date{Text: "BET 1901 AND 1905"}}) })
	// ...only replaced. Everything else under BIRT stays where it is.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Birth: &Date{Y: 1902}}) }).expect(t, `
		I1
		- 2 DATE BET 1900 AND 1905
		+ 2 DATE 1902`)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{BirthPlace: Str("Szeged")}) }).expect(t, `
		I1
		- 2 PLAC Makó
		+ 2 PLAC Szeged`)
	want := "0 @I1@ INDI\n1 NAME /Tóth/ Pál\n2 NICK Pali\n2 SOUR @S1@\n1 SEX M\n" +
		"1 BIRT\n2 DATE 1902\n2 PLAC Szeged\n3 MAP\n4 LATI N46.2\n2 SOUR @S1@\n3 PAGE 12\n" +
		"1 DEAT\n2 DATE @#DJULIAN@ 3 MAR 1950\n2 CAUS influenza\n" +
		"1 _CUSTOM  spaced   value\n1 RESI\n2 ADDR Fő utca 1.\n1 _UID u1\n"
	if got := recordText(t, tr, "I1"); got != want {
		t.Errorf("record:\n%s", got)
	}
	// A real change of the name rewrites the NAME line and keeps its sub-lines.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Given: Str("Pál István")}) }).expect(t, `
		I1
		- 1 NAME /Tóth/ Pál
		+ 1 NAME Pál István /Tóth/
		+ 2 GIVN Pál István
		+ 2 SURN Tóth`)
	// "Deceased" on a death that has details changes nothing; the cause stays.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Deceased: Bool(true)}) }).expect(t, ``)
}

func TestEditPersonNote(t *testing.T) {
	tr := loadFixture(t, "small")
	long := strings.Repeat("Hosszú megjegyzés, amely több sorba törik. ", 12)
	run(t, tr, func() (ChangeSet, error) {
		return tr.EditPerson("I28", Facts{Note: Str("Első sor.\r\n\r\nHarmadik sor @ jellel.\n" + long)})
	})
	p := mustPerson(t, tr, "I28")
	if want := "Első sor.\n\nHarmadik sor @ jellel.\n" + strings.TrimSpace(long); p.Note != want {
		t.Errorf("note read back:\n%q\nwant\n%q", p.Note, want)
	}
	if got := recordText(t, tr, "I28"); !strings.Contains(got, "1 NOTE Első sor.\n2 CONT\n2 CONT Harmadik sor @@ jellel.\n2 CONT Hosszú") || !strings.Contains(got, "\n2 CONC ") {
		t.Errorf("note lines:\n%s", got)
	}
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", Facts{Note: Str("")}) })
	if got := recordText(t, tr, "I28"); strings.Contains(got, "NOTE") || strings.Contains(got, "CONT") || strings.Contains(got, "CONC") {
		t.Errorf("note not removed:\n%s", got)
	}
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I4", Facts{Note: Str("Csecsemőként halt meg.")}) }).expect(t, `
		I4
		+ 1 NOTE Csecsemőként halt meg.`)
}

func TestSharedNoteIsCopiedOnWrite(t *testing.T) {
	text := ged("0 @I1@ INDI\n1 NAME Pál /Tóth/\n1 NOTE @N1@\n1 _UID u1\n" +
		"0 @I2@ INDI\n1 NAME Anna /Tóth/\n1 NOTE @N1@\n1 _UID u2\n" +
		"0 @I3@ INDI\n1 NAME Béla /Tóth/\n1 NOTE @N2@\n2 SOUR @S1@\n1 _UID u3\n" +
		"0 @N1@ NOTE A család Makóról származik.\n1 CONT Második sor.\n" +
		"0 @N2@ NOTE Csak Béláé.\n0 @S1@ SOUR\n1 TITL Forrás\n")
	tr := parseTree(t, text)
	if got := mustPerson(t, tr, "I1").Note; got != "A család Makóról származik.\nMásodik sor." {
		t.Fatalf("shared note read as %q", got)
	}
	// Shared by two: the editor gets a copy, the record and the other
	// person are untouched.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Note: Str("Pál megjegyzése.")}) }).expect(t, `
		I1
		- 1 NOTE @N1@
		+ 1 NOTE Pál megjegyzése.`)
	if got := mustPerson(t, tr, "I2").Note; got != "A család Makóról származik.\nMásodik sor." {
		t.Errorf("the other person's note changed: %q", got)
	}
	// Now only one line points to N1: it is edited in place.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I2", Facts{Note: Str("Anna megjegyzése.")}) }).expect(t, `
		N1
		- 0 @N1@ NOTE A család Makóról származik.
		- 1 CONT Második sor.
		+ 0 @N1@ NOTE Anna megjegyzése.`)
	// Emptying a note record nobody else uses removes line and record.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I3", Facts{Note: Str("")}) }).expect(t, `
		I3
		- 1 NOTE @N2@
		- 2 SOUR @S1@
		N2 deleted`)
	// Emptying a shared one removes only the line.
	tr = parseTree(t, text)
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Note: Str("")}) }).expect(t, `
		I1
		- 1 NOTE @N1@`)
}

// Whatever is typed into a field ends up as the value of that field and
// nowhere else: no new line, no new record.
func TestFieldsCannotInjectLines(t *testing.T) {
	evil := []string{
		"X\n0 @I99@ INDI\n1 NAME Evil /Twin/",
		"X\r\n1 FAMS @F1@",
		"@I1@",
		"@@I1@@ /a/b/ //",
		"1 DEAT Y",
		"A\x00B\x1b[31mC\u202eD\ufeffE",
		"\t  tabs\tand  spaces \t",
		strings.Repeat("Ő", 50),
		strings.Repeat("@", 50),
		"valid\xff\xfebytes",
		"0 TRLR",
	}
	for _, s := range evil {
		tr := loadFixture(t, "small")
		people, families := tr.Size()
		r := run(t, tr, func() (ChangeSet, error) {
			return tr.EditPerson("I28", Facts{Given: Str(s), Surname: Str(s), MarriedName: Str(s),
				BirthPlace: Str(s), DeathPlace: Str(s), Note: Str(s)})
		})
		if len(r.diff) != 1 || r.diff["I28"][1] == "" {
			t.Errorf("%q: changed records %v", s, keys(r.diff))
		}
		if p, f := tr.Size(); p != people || f != families {
			t.Errorf("%q: %d people, %d families", s, p, f)
		}
		got := mustPerson(t, tr, "I28")
		if !reflect.DeepEqual(got.Famc, []string{"F8"}) || !reflect.DeepEqual(got.Fams, []string{"F12"}) || got.Sex != SexMale {
			t.Errorf("%q: links or sex changed: %+v", s, got)
		}
		for _, v := range []string{got.Given, got.Surname, got.MarriedName, got.BirthPlace, got.DeathPlace} {
			if strings.ContainsAny(v, "\n\r\x00\x1b") {
				t.Errorf("%q: control characters stored: %q", s, v)
			}
		}
		// The new person of a relationship operation goes the same way.
		r = run(t, tr, func() (ChangeSet, error) {
			return tr.AddChild("I28", NewPerson(Facts{Given: Str(s), Surname: Str(s), BirthPlace: Str(s)}), ChildOptions{})
		})
		if len(r.diff) != 2 {
			t.Errorf("%q: add child changed %v", s, keys(r.diff))
		}
	}
}

// Over-long text is refused, not cut, and what is accepted never needs a
// continuation line below NAME or PLAC.
func TestTextLimits(t *testing.T) {
	tr := loadFixture(t, "small")
	ok := func(f Facts) {
		t.Helper()
		run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I28", f) })
		// The strict check lets CONC stand below a NOTE and nowhere else.
		for _, e := range strictCheck(tr.Serialize()) {
			t.Errorf("strict check: %s", e)
		}
	}
	no := func(f Facts) {
		t.Helper()
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I28", f) })
		refuse(t, tr, ErrInvalid, func() (ChangeSet, error) {
			if f.Given == nil && f.Surname == nil {
				f.Given = Str("X")
			}
			return tr.AddChild("I28", NewPerson(f), ChildOptions{})
		})
	}
	ok(Facts{Given: Str(strings.Repeat("a", MaxNameRunes)), Surname: Str(strings.Repeat("b", MaxNameRunes))})
	ok(Facts{Given: Str(strings.Repeat("ő", MaxNameRunes)), Surname: Str(strings.Repeat("ű", 50))})
	no(Facts{Given: Str(strings.Repeat("a", MaxNameRunes+1))})
	no(Facts{Surname: Str(strings.Repeat("a", MaxNameRunes+1))})
	// Sixty letters each, but two bytes a letter: together more than a line.
	no(Facts{Given: Str(strings.Repeat("ő", MaxNameRunes)), Surname: Str(strings.Repeat("ű", MaxNameRunes))})
	no(Facts{Given: Str(strings.Repeat("\U0001F600", 40)), Surname: Str(strings.Repeat("\U0001F600", 40))})
	ok(Facts{MarriedName: Str(strings.Repeat("ő", MaxMarriedNameRunes))})
	no(Facts{MarriedName: Str(strings.Repeat("a", MaxMarriedNameRunes+1))})
	no(Facts{MarriedName: Str(strings.Repeat("\U0001F600", 61))})
	ok(Facts{BirthPlace: Str(strings.Repeat("ő", MaxPlaceRunes)), DeathPlace: Str(strings.Repeat("ű", MaxPlaceRunes))})
	no(Facts{BirthPlace: Str(strings.Repeat("a", MaxPlaceRunes+1))})
	no(Facts{DeathPlace: Str(strings.Repeat("a", MaxPlaceRunes+1))})
	ok(Facts{Note: Str(strings.Repeat("ő", MaxNoteRunes))})
	no(Facts{Note: Str(strings.Repeat("a", MaxNoteRunes+1))})
	// An at sign takes two bytes in the file.
	ok(Facts{Given: Str(strings.Repeat("@", 58) + "a"), Surname: Str(strings.Repeat("@", 60))})
	no(Facts{Given: Str(strings.Repeat("@", 59)), Surname: Str(strings.Repeat("@", 60))})
	// Spaces around and inside do not count against the limit.
	ok(Facts{Given: Str("   " + strings.Repeat("a  ", 20) + "   ")})

	// A suffix after the surname (only an imported file has one) stays
	// and takes its share of the line.
	tr = parseTree(t, ged("0 @I1@ INDI\n1 NAME János /Kovács/ ifj.\n1 _UID u1\n"))
	long := strings.Repeat("ő", 58)
	run(t, tr, func() (ChangeSet, error) {
		return tr.EditPerson("I1", Facts{Given: Str(long), Surname: Str(long[:2*58-6])})
	})
	if got := recordText(t, tr, "I1"); !strings.Contains(got, "/ ifj.\n") || strings.Contains(got, "CONC") {
		t.Errorf("suffix lost or name wrapped:\n%s", got)
	}
	// 58 + 58 letters, the slashes and the suffix fill the line to the last byte.
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Surname: Str(long)}) })
	if got := recordText(t, tr, "I1"); !strings.Contains(got, "/ ifj.\n") || strings.Contains(got, "CONC") {
		t.Errorf("suffix lost or name wrapped:\n%s", got)
	}
	refuse(t, tr, ErrInvalid, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Surname: Str(long + "ő")}) })
}

// Every refusal of checkFacts names the field of Facts it is about (the
// page shows its message beside that field), and still matches ErrInvalid.
func TestFactsRefusalsNameTheirField(t *testing.T) {
	tr := loadFixture(t, "small")
	long := func(n int) *string { return Str(strings.Repeat("a", n)) }
	cases := []struct {
		field string
		facts Facts
	}{
		{"given", Facts{Given: long(MaxNameRunes + 1)}},
		{"surname", Facts{Surname: long(MaxNameRunes + 1)}},
		{"name", Facts{Given: Str(""), Surname: Str("")}},
		{"marriedName", Facts{MarriedName: long(MaxMarriedNameRunes + 1)}},
		{"sex", Facts{Sex: Str("X")}},
		{"birth", Facts{Birth: &Date{Y: 1970, M: 2, D: 30}}},
		{"birth", Facts{Birth: &Date{Text: "BET 1901 AND 1905"}}},
		{"death", Facts{Death: &Date{Qualifier: "soon", Y: 1990}}},
		{"death", Facts{Deceased: Bool(false), Death: &Date{Y: 1990}}},
		{"deathPlace", Facts{Deceased: Bool(false), DeathPlace: Str("Szeged")}},
		{"birthPlace", Facts{BirthPlace: long(MaxPlaceRunes + 1)}},
		{"deathPlace", Facts{DeathPlace: long(MaxPlaceRunes + 1)}},
		{"note", Facts{Note: long(MaxNoteRunes + 1)}},
		{"death", Facts{Birth: &Date{Y: 1970}, Death: &Date{Y: 1960}}},
	}
	for _, c := range cases {
		_, err := tr.EditPerson("I28", c.facts)
		var fe *FieldError
		if !errors.Is(err, ErrInvalid) || !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%+v: got %v (field %v), want ErrInvalid naming %q", c.facts, err, fe, c.field)
		}
	}
}
