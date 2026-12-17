package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// The view-model is what GET /api/tree will return: the whole tree, reduced
// to what the tree view draws. See testdata/fixtures/README.md.

type vmName struct {
	Type    string  `json:"type"`
	Given   *string `json:"given,omitempty"`
	Surname *string `json:"surname,omitempty"`
	Full    *string `json:"full,omitempty"`
}

type vmPerson struct {
	ID        string   `json:"id"`
	UID       string   `json:"uid"`
	Names     []vmName `json:"names"`
	Sex       string   `json:"sex"`
	BirthYear *int     `json:"birthYear"`
	DeathYear *int     `json:"deathYear"`
	Deceased  bool     `json:"deceased"`
	Photo     *string  `json:"photo"`
	HasNote   bool     `json:"hasNote,omitempty"`
	Famc      []string `json:"famc"`
	Fams      []string `json:"fams"`
}

type vmFamily struct {
	ID       string     `json:"id"`
	Partners [2]*string `json:"partners"`
	Children []string   `json:"children"`
	MarrYear *int       `json:"marrYear"`
}

func yearOrNil(d date) *int {
	if !d.known() {
		return nil
	}
	y := d.y
	return &y
}

func idOrNil(p *person) *string {
	if p == nil {
		return nil
	}
	id := p.id()
	return &id
}

// viewModel writes one person or family per line, so a change in the
// generator shows up as a readable diff.
func (t *tree) viewModel() []byte {
	var b bytes.Buffer
	enc := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			panic(err)
		}
		b.Write(raw)
	}
	b.WriteString("{\"rev\":1,\"persons\":[\n")
	for i, p := range t.persons {
		given, surname := p.given, p.surname
		v := vmPerson{
			ID:        p.id(),
			UID:       p.uid,
			Names:     []vmName{{Type: "birth", Given: &given, Surname: &surname}},
			Sex:       string(p.sex),
			BirthYear: yearOrNil(p.birth),
			DeathYear: yearOrNil(p.death),
			Deceased:  p.deceased(),
			HasNote:   strings.TrimSpace(strings.Join(p.note, "\n")) != "",
			Famc:      []string{},
			Fams:      []string{},
		}
		if p.married != "" {
			full := p.married
			v.Names = append(v.Names, vmName{Type: "married", Full: &full})
		}
		if p.photo != "" {
			photo := p.photo
			v.Photo = &photo
		}
		for _, l := range p.famc {
			v.Famc = append(v.Famc, l.fam.id())
		}
		for _, f := range p.fams {
			v.Fams = append(v.Fams, f.id())
		}
		enc(v)
		if i < len(t.persons)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("],\"families\":[\n")
	for i, f := range t.families {
		v := vmFamily{
			ID:       f.id(),
			Partners: [2]*string{idOrNil(f.husb), idOrNil(f.wife)},
			Children: []string{},
			MarrYear: yearOrNil(f.marr),
		}
		for _, c := range f.children {
			v.Children = append(v.Children, c.id())
		}
		enc(v)
		if i < len(t.families)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]}\n")
	return b.Bytes()
}

// anchorsJSON lists the people who exercise the edge cases, in a fixed order.
func (t *tree) anchorsJSON() []byte {
	a := t.anchors
	var b bytes.Buffer
	one := func(name string, p *person, last bool) {
		if p == nil {
			panic("anchor " + name + " is not set")
		}
		comma := ","
		if last {
			comma = ""
		}
		fmt.Fprintf(&b, "  %q: %q%s\n", name, p.id(), comma)
	}
	b.WriteString("{\n")
	one("home", a.home, false)
	one("twiceRelated", a.twiceRelated, false)
	one("twelveChildren", a.twelveChildren, false)
	one("multiMarriage", a.multiMarriage, false)
	one("sameSexCouple", a.sameSexCouple, false)
	one("singleParent", a.singleParent, false)
	one("unknownParents", a.unknownParents, false)
	one("longNames", a.longNames, false)
	one("adopted", a.adopted, false)
	fmt.Fprintf(&b, "  \"namesakes\": [%q, %q, %q],\n", a.namesakes[0].id(), a.namesakes[1].id(), a.namesakes[2].id())
	one("deceasedNoDate", a.deceasedNoDate, false)
	one("noDates", a.noDates, false)
	one("deepest", a.deepest, true)
	b.WriteString("}\n")
	return b.Bytes()
}
