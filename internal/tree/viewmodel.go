package tree

import (
	"strings"

	"familytree/internal/gedcom"
)

// deceasedAfterYears is the cut-off for living people: a person without a recorded death
// who was born more than this many years ago counts as deceased.
const deceasedAfterYears = 110

// ViewModel is the whole tree reduced to what the tree view draws; it is
// the body of GET /api/tree. Ids are xrefs without the @ signs.
type ViewModel struct {
	Rev      int64      `json:"rev"`
	Persons  []VMPerson `json:"persons"`
	Families []VMFamily `json:"families"`
}

// VMName is one name of a person. The primary name (type "birth") has Given
// and Surname, either of which may be empty; a married name is free text in
// Full.
type VMName struct {
	Type    string  `json:"type"`
	Given   *string `json:"given,omitempty"`
	Surname *string `json:"surname,omitempty"`
	Full    *string `json:"full,omitempty"`
}

// Name types of the view-model.
const (
	NameBirth   = "birth"
	NameMarried = "married"
)

// VMPerson is one person card.
type VMPerson struct {
	ID  string `json:"id"`
	UID string `json:"uid"`
	// Names[0] is always the primary name.
	Names     []VMName `json:"names"`
	Sex       string   `json:"sex"`
	BirthYear *int     `json:"birthYear"`
	DeathYear *int     `json:"deathYear"`
	Deceased  bool     `json:"deceased"`
	Photo     *string  `json:"photo"`
	// HasNote: the person has a note that is not only white space (its text
	// is in GET /api/people/{id}); left out when false. The side panel keeps
	// the note's room from the first frame, so nothing under it moves when
	// the text comes.
	HasNote bool `json:"hasNote,omitempty"`
	// Famc are the families the person is a child of; the first is the one
	// displayed. Fams are the families the person is a partner in.
	Famc []string `json:"famc"`
	Fams []string `json:"fams"`
}

// VMFamily is one family: up to two partners (null for an empty slot) and
// the children in file order.
type VMFamily struct {
	ID       string     `json:"id"`
	Partners [2]*string `json:"partners"`
	Children []string   `json:"children"`
	MarrYear *int       `json:"marrYear"`
}

func yearPtr(d gedcom.Date) *int {
	y := d.ApproxYear()
	if y == 0 {
		return nil
	}
	return &y
}

func strPtr(s string) *string { return &s }

// vmNames returns the names of the view-model: the primary name, then the
// married names.
func vmNames(rec *gedcom.Node) []VMName {
	given, surname := "", ""
	if n := primaryName(rec); n != nil {
		nm := gedcom.ReadName(n)
		given, surname = nm.Given, nm.Surname
	}
	out := []VMName{{Type: NameBirth, Given: &given, Surname: &surname}}
	for _, nm := range gedcom.ReadNames(rec) {
		if nm.Type == gedcom.NameTypeMarried && nm.Full != "" {
			out = append(out, VMName{Type: NameMarried, Full: strPtr(nm.Full)})
		}
	}
	return out
}

// isDeceased is the rule for "deceased": a DEAT or BURI line (a cremation counts
// too), or born more than 110 years ago. Without a birth date a christening
// date stands in for it.
func isDeceased(rec *gedcom.Node, year int) bool {
	if rec.Child(tagDEAT) != nil || rec.Child(tagBURI) != nil || rec.Child(tagCREM) != nil {
		return true
	}
	born := eventDate(rec, tagBIRT).ApproxYear()
	for _, tag := range []string{tagCHR, tagBAPM} {
		if born == 0 {
			born = eventDate(rec, tag).ApproxYear()
		}
	}
	return born > 0 && year-born > deceasedAfterYears
}

// links is the family structure the view-model shows.
type links struct {
	famc, fams map[string][]string  // person -> families
	slots      map[string][2]string // family -> partners
	children   map[string][]string  // family -> children
}

// effectiveLinks returns the links of a tree that failed validation in a
// form that is consistent whatever the file says: the FAM records decide
// (first two partners, each child once, only people who exist), and a
// person's lists follow from them, in the order of the person's own lines
// where they have them. For a valid tree this is exactly what the lines say.
func (t *Tree) effectiveLinks() links {
	l := links{
		famc:     map[string][]string{},
		fams:     map[string][]string{},
		slots:    map[string][2]string{},
		children: map[string][]string{},
	}
	for _, fid := range t.FamilyIDs() {
		f := t.families[fid]
		if f == nil {
			continue
		}
		var ps []partnerLine
		seenP := map[string]bool{}
		for _, p := range f.partners {
			if t.people[p.id] != nil && !seenP[p.id] {
				seenP[p.id] = true
				ps = append(ps, p)
			}
		}
		slots := (&family{partners: ps}).slots()
		l.slots[fid] = slots
		for _, id := range slots {
			if id != "" {
				l.fams[id] = append(l.fams[id], fid)
			}
		}
		kids := []string{}
		seenC := map[string]bool{}
		for _, c := range f.children {
			if t.people[c] != nil && !seenC[c] {
				seenC[c] = true
				kids = append(kids, c)
				l.famc[c] = append(l.famc[c], fid)
			}
		}
		l.children[fid] = kids
	}
	// The person's own order first.
	// Sets for long lists: a person may have thousands of families.
	reorder := func(own, eff []string) []string {
		out := make([]string, 0, len(eff))
		if len(eff) <= setFrom && len(own) <= setFrom {
			for _, f := range own {
				if contains(eff, f) && !contains(out, f) {
					out = append(out, f)
				}
			}
			for _, f := range eff {
				if !contains(out, f) {
					out = append(out, f)
				}
			}
			return out
		}
		inEff := make(map[string]bool, len(eff))
		for _, f := range eff {
			inEff[f] = true
		}
		inOut := make(map[string]bool, len(eff))
		for _, f := range own {
			if inEff[f] && !inOut[f] {
				inOut[f] = true
				out = append(out, f)
			}
		}
		for _, f := range eff {
			if !inOut[f] {
				inOut[f] = true
				out = append(out, f)
			}
		}
		return out
	}
	for id, p := range t.people {
		if eff := l.famc[id]; len(eff) > 0 {
			l.famc[id] = reorder(p.famc, eff)
		}
		if eff := l.fams[id]; len(eff) > 0 {
			l.fams[id] = reorder(p.fams, eff)
		}
	}
	return l
}

// ViewModel builds the view-model of the whole tree. People and families
// come in file order.
//
// A tree that failed validation is still shown (read-only), and its
// view-model is consistent all the same: it never names a person or family
// that does not exist and every link in it has both ends. A loop of
// ancestors, however, is passed on as it is; the tree view has to stop at
// people it has already drawn.
func (t *Tree) ViewModel() ViewModel {
	year := t.now().Year()
	vm := ViewModel{Rev: t.rev, Persons: []VMPerson{}, Families: []VMFamily{}}
	eff := t.effLinks()
	for _, rec := range t.doc.Records() {
		id := rec.Xref()
		switch {
		case rec.Tag() == tagINDI && t.people[id] != nil:
			vm.Persons = append(vm.Persons, t.vmPerson(id, year, eff))
		case rec.Tag() == tagFAM && t.families[id] != nil:
			vm.Families = append(vm.Families, t.vmFamily(id, eff))
		}
	}
	return vm
}

// vmPerson builds one person card. eff is nil for a tree that passed
// validation (the links are then what the lines say).
func (t *Tree) vmPerson(id string, year int, eff *links) VMPerson {
	p := t.people[id]
	rec := p.rec
	v := VMPerson{
		ID:        id,
		UID:       p.uid,
		Names:     vmNames(rec),
		Sex:       sexOf(rec),
		BirthYear: yearPtr(eventDate(rec, tagBIRT)),
		DeathYear: yearPtr(eventDate(rec, tagDEAT)),
		Deceased:  isDeceased(rec, year),
		Famc:      []string{},
		Fams:      []string{},
	}
	if refs := t.photoRefs(rec); len(refs) > 0 {
		v.Photo = strPtr(refs[mainPhoto(refs)].id)
	}
	v.HasNote = strings.TrimSpace(t.noteText(noteLine(rec))) != ""
	if eff != nil {
		v.Famc = append(v.Famc, eff.famc[id]...)
		v.Fams = append(v.Fams, eff.fams[id]...)
	} else {
		v.Famc = append(v.Famc, p.famc...)
		v.Fams = append(v.Fams, p.fams...)
	}
	return v
}

// vmFamily builds one family of the view-model; eff as for vmPerson.
func (t *Tree) vmFamily(id string, eff *links) VMFamily {
	f := t.families[id]
	v := VMFamily{ID: id, Children: []string{}, MarrYear: yearPtr(eventDate(f.rec, tagMARR))}
	slots := f.slots()
	if eff != nil {
		slots = eff.slots[id]
		v.Children = append(v.Children, eff.children[id]...)
	} else {
		v.Children = append(v.Children, f.children...)
	}
	for i, pid := range slots {
		if pid != "" {
			v.Partners[i] = strPtr(pid)
		}
	}
	return v
}

// ViewPerson returns one person as the view-model has them: exactly the
// element of ViewModel().Persons with this id. The answer to a change sends
// the people it touched in this form, so that the browser can bring the
// tree it holds up to date without fetching all of it again.
func (t *Tree) ViewPerson(id string) (VMPerson, bool) {
	if t.people[id] == nil {
		return VMPerson{}, false
	}
	return t.vmPerson(id, t.now().Year(), t.effLinks()), true
}

// ViewFamily returns one family as the view-model has it: exactly the
// element of ViewModel().Families with this id.
func (t *Tree) ViewFamily(id string) (VMFamily, bool) {
	if t.families[id] == nil {
		return VMFamily{}, false
	}
	return t.vmFamily(id, t.effLinks()), true
}

// effLinks returns the effective links of a tree that failed validation,
// nil for one that passed.
func (t *Tree) effLinks() *links {
	if !t.readOnly {
		return nil
	}
	l := t.effectiveLinks()
	return &l
}

// Person is one person in full, for the person page and the edit form.
type Person struct {
	ID          string   `json:"id"`
	UID         string   `json:"uid"`
	Given       string   `json:"given"`
	Surname     string   `json:"surname"`
	MarriedName string   `json:"marriedName"`
	Sex         string   `json:"sex"`
	Birth       Date     `json:"birth"`
	BirthPlace  string   `json:"birthPlace"`
	Death       Date     `json:"death"`
	DeathPlace  string   `json:"deathPlace"`
	Deceased    bool     `json:"deceased"`
	Note        string   `json:"note"`
	Photos      []Photo  `json:"photos"`
	Famc        []string `json:"famc"`
	Fams        []string `json:"fams"`
}

// Person returns one person's facts as the application edits them.
func (t *Tree) Person(id string) (Person, bool) {
	p := t.people[id]
	if p == nil {
		return Person{}, false
	}
	rec := p.rec
	out := Person{
		ID:          id,
		UID:         p.uid,
		MarriedName: marriedNameOf(rec),
		Sex:         sexOf(rec),
		Birth:       dateFrom(eventDate(rec, tagBIRT)),
		BirthPlace:  rec.ChildText(tagBIRT, tagPLAC),
		Death:       dateFrom(eventDate(rec, tagDEAT)),
		DeathPlace:  rec.ChildText(tagDEAT, tagPLAC),
		Deceased:    isDeceased(rec, t.now().Year()),
		Note:        t.noteText(noteLine(rec)),
		Photos:      t.photosOf(rec),
		Famc:        append([]string{}, p.famc...),
		Fams:        append([]string{}, p.fams...),
	}
	if n := primaryName(rec); n != nil {
		nm := gedcom.ReadName(n)
		out.Given, out.Surname = nm.Given, nm.Surname
	}
	return out, true
}

// Family is one family in full.
type Family struct {
	ID string `json:"id"`
	// Partners are the HUSB and WIFE slots, "" for an empty one.
	Partners [2]string `json:"partners"`
	Children []string  `json:"children"`
	// Married is true when the family has a MARR line, with or without a
	// date.
	Married  bool `json:"married"`
	Marriage Date `json:"marriage"`
}

// Family returns one family.
func (t *Tree) Family(id string) (Family, bool) {
	f := t.families[id]
	if f == nil {
		return Family{}, false
	}
	return Family{
		ID:       id,
		Partners: f.slots(),
		Children: append([]string{}, f.children...),
		Married:  f.rec.Child(tagMARR) != nil,
		Marriage: dateFrom(eventDate(f.rec, tagMARR)),
	}, true
}
