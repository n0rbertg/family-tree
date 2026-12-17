package main

// The scripted core: one hand-written family of 41 people that plants every
// edge case named in the anchors file. The small tree is this core alone;
// the big tree is the core with its oldest members attached to simulated
// families (bulk.go), so the anchors have the same ids in both.

type core struct {
	t *tree

	// people who get parents from the simulation in the big tree
	roots []*person
	// people with portraits, in the order the portraits are generated
	photos []*person
}

// protectedSurnames are the surnames of core.roots. The simulation keeps a
// male line of each alive so the roots can be attached.
var protectedSurnames = []string{"Kovács", "Csizmadia", "Gyurkó", "Fehér", "Hegedűs"}

func buildCore(t *tree) *core {
	c := &core{t: t}

	// p creates a person. Dates use the GEDCOM spelling; death "Y" means
	// deceased with no date.
	p := func(given, surname string, sex byte, birth, death string) *person {
		x := t.newPerson(given, surname, sex)
		x.birth = mustDate(birth)
		x.by = x.birth.y
		if death == "Y" {
			x.deathY = true
		} else {
			x.death = mustDate(death)
			x.dy = x.death.y
		}
		return x
	}
	fam := func(husb, wife *person, marr string) *family {
		f := t.newFamily(husb, wife)
		f.marr = mustDate(marr)
		f.married = f.marr.known()
		return f
	}
	kids := func(f *family, children ...*person) {
		for _, k := range children {
			t.addChild(f, k, "")
		}
	}

	// --- father's side: a family of twelve children --------------------------
	pgf := p("István", "Kovács", 'M', "12 MAR 1912", "3 NOV 1987")
	pgf.birthPlace, pgf.deathPlace, pgf.occupation = "Kecskemét", "Kecskemét", "kovács"
	pgm := p("Erzsébet", "Csizmadia", 'F', "28 JAN 1916", "MAR 1999")
	pgm.married, pgm.birthPlace, pgm.deathPlace = "Kovács Istvánné", "Nagykőrös", "Kecskemét"
	fPat := fam(pgf, pgm, "20 MAY 1933")
	fPat.marrPlace = "Nagykőrös"

	uncle := p("István", "Kovács", 'M', "2 APR 1934", "AFT 2000")
	infant1 := p("Mária", "Kovács", 'F', "1935", "1936")
	aunt := p("Erzsébet", "Kovács", 'F', "17 SEP 1937", "5 FEB 2015")
	aunt.married = "Szentgyörgyvölgyi-Nagy Maximiliánné"
	father := p("János", "Kovács", 'M', "9 OCT 1939", "21 DEC 2010")
	father.birthPlace, father.deathPlace, father.occupation = "Kecskemét", "Budapest", "gépészmérnök"
	infant2 := p("", "Kovács", 'U', "1941", "1941") // died unnamed
	k6 := p("Ilona", "Kovács", 'F', "30 JUN 1943", "")
	k7 := p("József", "Kovács", 'M', "1945", "2019")
	k8 := p("Katalin", "Kovács", 'F', "11 NOV 1947", "")
	k9 := p("László Árpád", "Kovács", 'M', "FEB 1949", "")
	k10 := p("Margit", "Kovács", 'F', "8 AUG 1951", "")
	k11 := p("Zsuzsanna", "Kovács", 'F', "1953", "")
	k12 := p("Gyula", "Kovács", 'M', "19 JAN 1956", "2 JUL 2022")
	twelve := []*person{uncle, infant1, aunt, father, infant2, k6, k7, k8, k9, k10, k11, k12}
	kids(fPat, twelve...)
	for _, k := range twelve {
		k.birthPlace = "Kecskemét"
	}

	// The eldest son's family. Nothing but the name is known about his wife.
	uncleWife := p("Margit", "Gyenes", 'F', "", "")
	uncleWife.by = 1938
	fUncle := fam(uncle, uncleWife, "")
	fUncle.married = true
	cousinY := p("Annamária", "Kovács", 'F', "14 FEB 1962", "")
	cousinY.married = "Szentgyörgyvölgyi-Nagyné Kovács Annamária"
	kids(fUncle, cousinY)

	// The aunt married into a family with very long names.
	auntHusband := p("Maximilián Benedek", "Szentgyörgyvölgyi-Nagy", 'M', "1931", "1998")
	auntHusband.occupation = "gyógyszerész"
	fAunt := fam(auntHusband, aunt, "1958")
	cousinX := p("Bendegúz Maximilián", "Szentgyörgyvölgyi-Nagy", 'M', "3 MAY 1960", "")
	kids(fAunt, cousinX)

	// First cousins marry: their child has the same great-grandparents twice.
	fCousins := fam(cousinX, cousinY, "24 AUG 1985")
	fCousins.marrPlace = "Kecskemét"
	twice := p("Zsombor Levente", "Szentgyörgyvölgyi-Nagy", 'M', "30 NOV 1988", "")
	kids(fCousins, twice)

	// --- mother's side: a grandfather with three marriages --------------------
	mgf := p("Lajos", "Gyurkó", 'M', "ABT 1908", "1979")
	mgf.birthPlace, mgf.occupation = "Szentes", "molnár"
	wife1 := p("Rozália", "Zsoldos", 'F', "ABT 1910", "Y")
	f1 := fam(mgf, wife1, "1930")
	half1 := p("Piroska", "Gyurkó", 'F', "1931", "2004")
	kids(f1, half1)

	mgm := p("Ilona", "Fehér", 'F', "6 DEC 1914", "19 APR 1992")
	mgm.married, mgm.birthPlace, mgm.deathPlace = "Gyurkó Lajosné", "Csongrád", "Szentes"
	f2 := fam(mgf, mgm, "OCT 1938")
	f2.marrPlace = "Szentes"
	mother := p("Mária", "Gyurkó", 'F', "15 AUG 1942", "")
	mother.married, mother.birthPlace, mother.occupation = "Kovács Jánosné", "Szentes", "tanítónő"
	kids(f2, mother)

	wife3 := p("Borbála", "", 'F', "BEF 1930", "2011") // surname unknown
	f3 := fam(mgf, wife3, "1950")
	half3 := p("Dezső", "Gyurkó", 'M', "1952", "")
	kids(f3, half3)

	// --- parents, the home person, a sister and a brother ---------------------
	fParents := fam(father, mother, "14 SEP 1963")
	fParents.marrPlace = "Szentes"
	sister := p("Ildikó", "Kovács", 'F', "2 MAR 1965", "")
	home := p("Zoltán", "Kovács", 'M', "22 JUN 1968", "")
	brother := p("István", "Kovács", 'M', "5 JAN 1972", "")
	kids(fParents, sister, home, brother)
	sister.birthPlace, home.birthPlace, brother.birthPlace = "Budapest", "Budapest", "Budapest"
	home.occupation = "építészmérnök"
	home.note = []string{
		"Kitalált személy: a tesztadatok kiindulópontja.",
		"Két teljes nemzedék van fölötte és alatta.",
	}

	// A single mother: the family has no father.
	fSister := fam(nil, sister, "")
	niece := p("Dóra", "Kovács", 'F', "1990", "")
	kids(fSister, niece)

	// A same-sex couple with an adopted child. The child's birth family (a
	// mother, father unknown) is recorded too, second.
	partner := p("Gábor", "Balogh", 'M', "1970", "")
	fBrother := fam(brother, partner, "")
	adopted := p("Bence", "Kovács", 'M', "11 APR 2008", "")
	t.addChild(fBrother, adopted, "adopted")
	birthMother := p("Tímea", "Orsós", 'F', "1989", "")
	fBirth := fam(nil, birthMother, "")
	t.addChild(fBirth, adopted, "birth")

	// --- the home family: three children, two grandchildren -------------------
	spouse := p("Ágnes", "Hegedűs", 'F', "30 OCT 1970", "")
	spouse.married, spouse.birthPlace, spouse.occupation = "Kovácsné Hegedűs Ágnes", "Szeged", "gyermekorvos"
	fHome := fam(home, spouse, "8 AUG 1992")
	fHome.marrPlace = "Szeged"
	child1 := p("Gergő", "Kovács", 'M', "19 MAY 1993", "")
	child2 := p("Zsófia", "Kovács", 'F', "7 DEC 1996", "")
	child3 := p("Máté", "Kovács", 'M', "2000", "")
	kids(fHome, child1, child2, child3)
	child1.birthPlace, child2.birthPlace, child3.birthPlace = "Budapest", "Budapest", "Budapest"

	// The daughter-in-law and her brother: siblings whose parents are unknown
	// (a family with children and no partners).
	inLaw := p("Csenge", "Szűcs", 'F', "1994", "")
	inLawBrother := p("Áron", "Szűcs", 'M', "1997", "")
	fUnknown := fam(nil, nil, "")
	kids(fUnknown, inLaw, inLawBrother)
	fChild1 := fam(child1, inLaw, "15 JUN 2019")
	fChild1.marrPlace = "Budapest"
	grand1 := p("Lilla", "Kovács", 'F', "3 SEP 2020", "")
	grand2 := p("Zalán", "Kovács", 'M', "27 FEB 2023", "")
	kids(fChild1, grand1, grand2)

	t.anchors = anchors{
		home:           home,
		twiceRelated:   twice,
		twelveChildren: pgf,
		multiMarriage:  mgf,
		sameSexCouple:  brother,
		singleParent:   sister,
		unknownParents: inLaw,
		longNames:      cousinX,
		adopted:        adopted,
		namesakes:      [3]*person{pgf, uncle, brother},
		deceasedNoDate: wife1,
		noDates:        uncleWife,
	}
	c.roots = []*person{pgf, pgm, mgf, mgm, spouse}
	c.photos = []*person{home, spouse, father, mother, pgf, pgm, mgf, mgm, child1, child2, child3, sister}
	return c
}
