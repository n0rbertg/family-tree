package main

import (
	"fmt"
	"strconv"
	"strings"
)

// lastYear is "today" for the generated families. It is a constant, not the
// clock, so the output never changes by itself.
const lastYear = 2026

// date is a GEDCOM date in one of the precisions the application edits:
// exact, month and year, year only, each optionally "about", "before" or
// "after".
type date struct {
	qual    string // "", "ABT", "BEF" or "AFT"
	y, m, d int    // m and d are 0 when unknown; y == 0 means "no date"
}

var monthNames = [...]string{"", "JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}

func (d date) known() bool { return d.y != 0 }

func (d date) String() string {
	var b strings.Builder
	if d.qual != "" {
		b.WriteString(d.qual)
		b.WriteByte(' ')
	}
	if d.m != 0 {
		if d.d != 0 {
			b.WriteString(strconv.Itoa(d.d))
			b.WriteByte(' ')
		}
		b.WriteString(monthNames[d.m])
		b.WriteByte(' ')
	}
	b.WriteString(strconv.Itoa(d.y))
	return b.String()
}

// mustDate reads the spelling used in core.go: "", "1946", "MAR 1946",
// "12 MAR 1946", each optionally after ABT, BEF or AFT.
func mustDate(s string) date {
	var d date
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return d
	}
	switch fields[0] {
	case "ABT", "BEF", "AFT":
		d.qual = fields[0]
		fields = fields[1:]
	}
	var err error
	switch len(fields) {
	case 1:
		d.y, err = strconv.Atoi(fields[0])
	case 2:
		d.m = monthNumber(fields[0])
		d.y, err = strconv.Atoi(fields[1])
	case 3:
		d.d, err = strconv.Atoi(fields[0])
		if err == nil {
			d.m = monthNumber(fields[1])
			d.y, err = strconv.Atoi(fields[2])
		}
	default:
		err = fmt.Errorf("too many fields")
	}
	if err != nil || d.y == 0 {
		panic(fmt.Sprintf("bad date %q", s))
	}
	return d
}

func monthNumber(s string) int {
	for i, m := range monthNames {
		if i > 0 && m == s {
			return i
		}
	}
	panic(fmt.Sprintf("bad month %q", s))
}

type famcLink struct {
	fam  *family
	pedi string // "", "birth" or "adopted"
}

type person struct {
	n   int // number in the xref: I<n>
	uid string

	given, surname string // either may be empty
	married        string // free-text married name, "" when there is none
	sex            byte   // 'M', 'F' or 'U'
	omitSex        bool   // unknown sex written as a missing SEX line instead of "SEX U"

	birth, death date
	deathY       bool // deceased, date unknown: "1 DEAT Y"
	birthPlace   string
	deathPlace   string
	occupation   string
	note         []string // lines of one NOTE
	photo        string   // 64 hex, "" when there is none

	famc []famcLink
	fams []*family

	// by and dy are the years the simulation works with. They are set even
	// when the written date is vague or missing; dy == 0 means alive in
	// lastYear (or simply unknown for people without dates).
	by, dy int
}

func (p *person) id() string { return "I" + strconv.Itoa(p.n) }

func (p *person) deceased() bool { return p.death.known() || p.deathY }

func (p *person) aliveIn(year int) bool { return p.dy == 0 || p.dy >= year }

// fullName is the Hungarian order, for messages and checks only.
func (p *person) fullName() string {
	return strings.TrimSpace(p.surname + " " + p.given)
}

type family struct {
	n          int
	husb, wife *person // either may be nil
	children   []*person
	marr       date
	marrPlace  string
	married    bool // a marriage is known to have happened ("1 MARR Y" when undated)
}

func (f *family) id() string { return "F" + strconv.Itoa(f.n) }

type anchors struct {
	home, twiceRelated, twelveChildren, multiMarriage, sameSexCouple *person
	singleParent, unknownParents, longNames, adopted                 *person
	namesakes                                                        [3]*person
	deceasedNoDate, noDates, deepest                                 *person
}

type tree struct {
	file     string // name written into HEAD.FILE
	persons  []*person
	families []*family
	anchors  anchors
	uidSeed  uint64
}

func (t *tree) newPerson(given, surname string, sex byte) *person {
	p := &person{n: len(t.persons) + 1, given: given, surname: surname, sex: sex}
	p.uid = uidFor(t.uidSeed, p.n)
	t.persons = append(t.persons, p)
	return p
}

// newFamily creates a family and the FAMS side of it.
func (t *tree) newFamily(husb, wife *person) *family {
	f := &family{n: len(t.families) + 1, husb: husb, wife: wife}
	t.families = append(t.families, f)
	if husb != nil {
		husb.fams = append(husb.fams, f)
	}
	if wife != nil {
		wife.fams = append(wife.fams, f)
	}
	return f
}

// addChild appends c to the family (CHIL) and the family to c (FAMC).
func (t *tree) addChild(f *family, c *person, pedi string) {
	f.children = append(f.children, c)
	c.famc = append(c.famc, famcLink{fam: f, pedi: pedi})
}

// insertChild adds c to the family at its place in birth order.
func (t *tree) insertChild(f *family, c *person, pedi string) {
	at := len(f.children)
	for i, sib := range f.children {
		if sib.by > c.by {
			at = i
			break
		}
	}
	f.children = append(f.children, nil)
	copy(f.children[at+1:], f.children[at:])
	f.children[at] = c
	c.famc = append(c.famc, famcLink{fam: f, pedi: pedi})
}

// uidFor is a stable identifier in UUID spelling. The same person number
// gets the same value in the small and the big tree.
func uidFor(seed uint64, n int) string {
	r := newRNG(seed ^ (uint64(n) * 0x9e3779b97f4a7c15))
	a, b := r.next(), r.next()
	return fmt.Sprintf("%08x-%04x-4%03x-%04x-%012x",
		uint32(a>>32), uint16(a>>16), uint16(a)&0x0fff,
		0x8000|(uint16(b>>48)&0x3fff), b&0xffffffffffff)
}

// parents returns the people in the partner slots of every family p is a
// child of, the displayed family first.
func (p *person) parents() []*person {
	var out []*person
	for _, l := range p.famc {
		if l.fam.husb != nil {
			out = append(out, l.fam.husb)
		}
		if l.fam.wife != nil {
			out = append(out, l.fam.wife)
		}
	}
	return out
}

// ancestors returns p's ancestors up to depth generations (1 = parents).
func ancestors(p *person, depth int) map[*person]bool {
	seen := map[*person]bool{}
	level := []*person{p}
	for d := 0; d < depth && len(level) > 0; d++ {
		var next []*person
		for _, q := range level {
			for _, par := range q.parents() {
				if !seen[par] {
					seen[par] = true
					next = append(next, par)
				}
			}
		}
		level = next
	}
	return seen
}

// related reports whether a and b are the same person, one is an ancestor of
// the other, or they share an ancestor, all within depth generations.
func related(a, b *person, depth int) bool {
	if a == b {
		return true
	}
	aa, bb := ancestors(a, depth), ancestors(b, depth)
	if aa[b] || bb[a] {
		return true
	}
	for p := range aa {
		if bb[p] {
			return true
		}
	}
	return false
}
