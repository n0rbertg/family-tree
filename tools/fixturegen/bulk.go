package main

import (
	"fmt"
	"strings"
)

// The simulated families of the big tree: a handful of founder couples born
// around 1780 in a few market towns, followed generation by generation to
// lastYear.
//
//   - Children take the father's surname; given names follow the fashion of
//     their time and are often inherited from a parent.
//   - Child counts, child mortality, life spans and marriage ages change
//     with the period, so generations end up 25 to 35 years apart.
//   - Only part of each generation is "followed" (marriage and children
//     recorded), as in a real researched tree. Most spouses come from
//     outside and have no recorded parents; some marry another descendant
//     who is not a close relative.
//   - Old records are vaguer: year-only and "about" dates, deaths known only
//     as a fact, wives known only by their given name.

// followed is the number of grown children per generation (1 = children of
// the founders) whose own family is recorded. bulk.scale tunes it so the
// tree ends with exactly the number of people asked for. A fixed number per
// generation, instead of a chance per child, keeps the size of the tree
// predictable: with a chance, one large family more or less in 1810 changes
// the size of the whole tree by hundreds.
var followed = []int{0, 24, 48, 75, 95, 115, 135, 110, 40, 10}

const (
	founderCouples = 9
	inTreePermille = 300 // followed men who look for a bride among the descendants first
)

type bulk struct {
	t      *tree
	r      *rng
	scale  int
	target int

	gens [][]*family        // followed couples by generation
	my   map[*family]int    // true marriage year, also when the written date is vague
	home map[*family]string // where the family lives

	surnameW []int
}

func newBulk(t *tree, r *rng, scale, target int) *bulk {
	return &bulk{t: t, r: r, scale: scale, target: target,
		my: map[*family]int{}, home: map[*family]string{}, surnameW: surnameWeights()}
}

func (b *bulk) over() bool { return len(b.t.persons) > b.target }

// --- demography ----------------------------------------------------------------

func childMortality(by int) int {
	switch {
	case by < 1850:
		return 270
	case by < 1900:
		return 210
	case by < 1930:
		return 110
	case by < 1960:
		return 35
	}
	return 6
}

func (b *bulk) adultAge(by int) int {
	switch {
	case by < 1900:
		return 26 + b.r.between(0, 32) + b.r.between(0, 32)
	case by < 1950:
		return 40 + b.r.between(0, 27) + b.r.between(0, 27)
	}
	return 52 + b.r.between(0, 23) + b.r.between(0, 23)
}

// lifespan returns the year of death of someone born in by, 0 when they are
// still alive in lastYear.
func (b *bulk) lifespan(by int) int {
	var dy int
	if b.r.chance(childMortality(by)) {
		switch b.r.weighted([]int{45, 35, 20}) {
		case 0:
			dy = by
		case 1:
			dy = by + b.r.between(1, 5)
		default:
			dy = by + b.r.between(6, 17)
		}
	} else {
		dy = by + b.adultAge(by)
	}
	if dy >= lastYear {
		return 0
	}
	return dy
}

// adultLifespan is lifespan for someone known to be alive after mustSee.
func (b *bulk) adultLifespan(by, mustSee int) int {
	for {
		dy := by + b.adultAge(by)
		if dy > mustSee {
			if dy >= lastYear {
				return 0
			}
			return dy
		}
	}
}

func (b *bulk) marriageAge(sex byte, by int) int {
	modern := by >= 1955
	switch {
	case sex == 'M' && modern:
		return b.r.between(23, 33)
	case sex == 'M':
		return b.r.between(21, 29)
	case modern:
		return b.r.between(21, 31)
	}
	return b.r.between(17, 25)
}

// drawChildren is the number of children a couple married in my would have
// if both lived through the wife's childbearing years.
func (b *bulk) drawChildren(my int) int {
	switch {
	case my < 1880:
		return 1 + b.r.weighted([]int{2, 4, 7, 10, 13, 14, 13, 11, 8, 6, 3, 2})
	case my < 1920:
		return b.r.weighted([]int{2, 5, 9, 13, 15, 14, 12, 9, 6, 4, 2})
	case my < 1950:
		return b.r.weighted([]int{5, 14, 26, 24, 15, 9, 5, 2})
	case my < 1990:
		return b.r.weighted([]int{8, 24, 44, 17, 5, 2})
	}
	return b.r.weighted([]int{14, 30, 40, 13, 3})
}

// --- dates as they would be written down -----------------------------------------

const (
	kExact = iota
	kMonth
	kYear
	kAbout
	kBefore
	kAfter
	kNone
)

func (b *bulk) dateFor(year, kind int) date {
	switch kind {
	case kExact:
		return date{y: year, m: b.r.between(1, 12), d: b.r.between(1, 28)}
	case kMonth:
		return date{y: year, m: b.r.between(1, 12)}
	case kYear:
		return date{y: year}
	case kAbout:
		return date{qual: "ABT", y: year}
	case kBefore:
		return date{qual: "BEF", y: year + b.r.between(1, 2)}
	case kAfter:
		return date{qual: "AFT", y: year - b.r.between(1, 2)}
	}
	return date{}
}

func (b *bulk) writeBirth(p *person, outsider bool) {
	var w []int // exact, month, year, about, (before), (after), none
	switch {
	case outsider && p.by < 1900:
		w = []int{25, 5, 35, 26, 2, 0, 7}
	case outsider && p.by < 1960:
		w = []int{50, 5, 30, 12, 0, 0, 3}
	case outsider:
		w = []int{80, 3, 15, 2, 0, 0, 0}
	case p.by < 1850:
		w = []int{50, 6, 28, 16, 0, 0, 0}
	case p.by < 1950:
		w = []int{76, 5, 14, 5, 0, 0, 0}
	default:
		w = []int{93, 1, 6, 0, 0, 0, 0}
	}
	p.birth = b.dateFor(p.by, b.r.weighted(w))
}

func (b *bulk) writeDeath(p *person, outsider bool) {
	if p.dy == 0 {
		return
	}
	var w []int // exact, month, year, about, before, after, fact only
	switch {
	case outsider && p.dy < 1960:
		w = []int{30, 3, 25, 10, 4, 3, 25}
	case p.dy < 1900:
		w = []int{40, 4, 26, 8, 4, 3, 15}
	case p.dy < 1960:
		w = []int{62, 4, 20, 4, 2, 2, 6}
	default:
		w = []int{88, 2, 8, 0, 0, 0, 2}
	}
	kind := b.r.weighted(w)
	if kind == kAfter && p.dy-2 < p.by {
		kind = kYear
	}
	if kind == kNone {
		p.deathY = true
		return
	}
	d := b.dateFor(p.dy, kind)
	// Someone who died in the year of their birth did not die before it.
	if d.y == p.birth.y && d.m != 0 && p.birth.m != 0 {
		if d.m < p.birth.m {
			d.m = p.birth.m
		}
		if d.m == p.birth.m && d.d != 0 && d.d < p.birth.d {
			d.d = p.birth.d
		}
	}
	p.death = d
	if p.birthPlace != "" && b.r.chance(450) {
		p.deathPlace = p.birthPlace
	}
}

func (b *bulk) marrDate(f *family, year int) {
	var w []int // exact, month, year, about, -, -, undated
	switch {
	case year < 1900:
		w = []int{45, 2, 34, 8, 0, 0, 11}
	case year < 1960:
		w = []int{64, 2, 24, 0, 0, 0, 10}
	default:
		w = []int{80, 0, 12, 0, 0, 0, 8}
	}
	f.marr = b.dateFor(year, b.r.weighted(w))
	// Undated: usually "married, date unknown"; today also couples who are
	// simply not married.
	f.married = f.marr.known() || year < 1990 || b.r.chance(400)
}

// --- people ------------------------------------------------------------------------

func (b *bulk) maybeOccupation(p *person) {
	if p.sex == 'U' || p.by+20 > lastYear || (p.dy != 0 && p.dy-p.by < 20) {
		return
	}
	permille := 380
	if p.sex == 'F' {
		permille = 300
		if p.by < 1900 {
			permille = 60
		}
	}
	if b.r.chance(permille) {
		p.occupation = b.r.pick(occupations[p.sex][period(p.by+25)])
	}
}

func (b *bulk) givenFor(sex byte, year int, surname string) string {
	for {
		g := pickGiven(b.r, sex, year)
		if year >= 1880 && b.r.chance(50) {
			second := pickGiven(b.r, sex, year)
			if second != g {
				g += " " + second
			}
		}
		if !famous[strings.TrimSpace(surname+" "+g)] {
			return g
		}
	}
}

// newborn adds a child born in year to the family. prev is the birth date of
// the previous child (for plausible spacing) or nil.
func (b *bulk) newborn(f *family, year int, prev *date) *person {
	sex := byte('M')
	if b.r.chance(490) {
		sex = 'F'
	}
	var surname string
	var sameSexParent *person
	if f.husb != nil {
		surname = f.husb.surname
	} else if f.wife != nil {
		surname = f.wife.surname
	}
	if sex == 'M' {
		sameSexParent = f.husb
	} else {
		sameSexParent = f.wife
	}
	first := true
	for _, sib := range f.children {
		if sib.sex == sex {
			first = false
		}
	}
	inherit := 110
	if year < 1950 {
		inherit = 300
	}
	given := ""
	if first && sameSexParent != nil && sameSexParent.given != "" && b.r.chance(inherit) &&
		!famous[surname+" "+sameSexParent.given] {
		given = sameSexParent.given
	}
	for tries := 0; given == "" && tries < 50; tries++ {
		g := b.givenFor(sex, year, surname)
		clash := false
		for _, sib := range f.children {
			// The name of a child who died was often given again.
			if sib.given == g && sib.aliveIn(year) {
				clash = true
			}
		}
		if !clash {
			given = g
		}
	}
	p := b.t.newPerson(given, surname, sex)
	p.by = year
	p.dy = b.lifespan(year)
	if p.dy == year && b.r.chance(80) {
		// Died at birth, unnamed.
		p.given, p.sex = "", 'U'
		p.omitSex = b.r.chance(500)
	}
	if b.r.chance(850) {
		p.birthPlace = b.home[f]
	}
	b.writeBirth(p, false)
	if prev != nil && prev.known() && p.birth.m != 0 && prev.m != 0 && p.birth.y == prev.y+1 && p.birth.m < prev.m {
		p.birth.m = prev.m // at least twelve months between siblings
	}
	b.writeDeath(p, false)
	b.maybeOccupation(p)
	b.t.addChild(f, p, "")
	return p
}

// outsider creates a spouse from outside the tree for a marriage in year.
func (b *bulk) outsider(sex byte, spouse *person, year int, withParents bool) *person {
	by := year - b.marriageAge(sex, spouse.by)
	lo, hi := spouse.by-3, spouse.by+12 // a bride
	minAge := 17
	if sex == 'M' {
		lo, hi = spouse.by-12, spouse.by+3
		minAge = 20
	}
	by = min(max(by, lo), hi)
	if year-by < minAge {
		by = year - minAge
	}
	surname := b.surnameNot(spouse.surname)
	p := b.t.newPerson(b.givenFor(sex, by, surname), surname, sex)
	p.by = by
	p.dy = b.adultLifespan(by, year)
	if sex == 'F' && by < 1880 && b.r.chance(50) {
		p.surname = "" // only her given name survived
	}
	switch {
	case spouse.birthPlace != "" && b.r.chance(450):
		p.birthPlace = spouse.birthPlace
	case b.r.chance(700):
		p.birthPlace = b.r.pick(places)
	}
	b.writeBirth(p, true)
	b.writeDeath(p, true)
	b.maybeOccupation(p)
	if withParents && p.surname != "" && b.r.chance(180) {
		b.outsiderParents(p)
	}
	return p
}

func (b *bulk) surnameNot(not string) string {
	for {
		s := surnames[b.r.weighted(b.surnameW)]
		if s != not {
			return s
		}
	}
}

// outsiderParents records the parents of a spouse who married in, and
// nothing more of that family.
func (b *bulk) outsiderParents(p *person) {
	fby := p.by - b.r.between(24, 38)
	mby := p.by - b.r.between(19, 36)
	father := b.t.newPerson(b.givenFor('M', fby, p.surname), p.surname, 'M')
	father.by, father.dy = fby, b.adultLifespan(fby, p.by)
	msurname := b.surnameNot(p.surname)
	mother := b.t.newPerson(b.givenFor('F', mby, msurname), msurname, 'F')
	mother.by, mother.dy = mby, b.adultLifespan(mby, p.by)
	father.birthPlace = p.birthPlace
	for _, x := range []*person{father, mother} {
		b.writeBirth(x, true)
		b.writeDeath(x, true)
		b.maybeOccupation(x)
	}
	f := b.t.newFamily(father, mother)
	year := max(mby+17, p.by-b.r.between(1, 6))
	if year >= p.by {
		year = p.by - 1
	}
	b.marrDate(f, year)
	f.married = true
	mother.married = b.marriedName(father, mother, year)
	b.t.addChild(f, p, "")
}

func (b *bulk) marriedName(h, w *person, year int) string {
	if h.given == "" || h.surname == "" || w.given == "" {
		return ""
	}
	traditional := h.surname + " " + h.given + "né"
	short := h.surname + "né " + strings.TrimSpace(w.surname+" "+w.given)
	switch {
	case year < 1950:
		if b.r.chance(750) {
			return traditional
		}
	case year < 1990:
		switch b.r.weighted([]int{45, 25, 30}) {
		case 0:
			return traditional
		case 1:
			return short
		}
	default:
		switch b.r.weighted([]int{8, 14, 14, 12, 52}) {
		case 0:
			return traditional
		case 1:
			return short
		case 2:
			return h.surname + " " + w.given
		case 3:
			if w.surname != "" {
				return h.surname + "-" + w.surname + " " + w.given
			}
		}
	}
	return ""
}

// --- families ------------------------------------------------------------------------

// marry records a marriage in year and queues the couple in generation g.
func (b *bulk) marry(h, w *person, year, g int) *family {
	f := b.t.newFamily(h, w)
	b.my[f] = year
	b.marrDate(f, year)
	switch {
	case year >= 1950 && b.r.chance(350):
		b.home[f] = b.r.pick(cities)
	case h.birthPlace != "":
		b.home[f] = h.birthPlace
	case w.birthPlace != "":
		b.home[f] = w.birthPlace
	default:
		b.home[f] = b.r.pick(places)
	}
	if f.marr.known() && b.r.chance(600) {
		f.marrPlace = b.home[f]
		if w.birthPlace != "" {
			f.marrPlace = w.birthPlace // weddings were held in the bride's parish
		}
	}
	if f.married {
		if name := b.marriedName(h, w, year); name != "" {
			w.married = name
		}
	}
	for len(b.gens) <= g {
		b.gens = append(b.gens, nil)
	}
	b.gens[g] = append(b.gens[g], f)
	return f
}

func (b *bulk) haveChildren(f *family, n int) {
	h, w := f.husb, f.wife
	year := b.my[f] + 1
	if b.r.chance(300) {
		year++
	}
	var prev *date
	for i := 0; i < n; {
		if year > lastYear || year-w.by > 44 || (w.dy != 0 && year >= w.dy) || (h.dy != 0 && year >= h.dy) {
			break
		}
		c := b.newborn(f, year, prev)
		i++
		if i < n && b.r.chance(15) { // twins
			twin := b.newborn(f, year, nil)
			twin.birth = c.birth
			if twin.death.known() && twin.death.y == twin.birth.y {
				twin.death = date{y: twin.death.y}
			}
			i++
		}
		prev = &c.birth
		year += 1 + b.r.weighted([]int{25, 40, 25, 10})
	}
}

// maybeRemarry gives a young widow or widower a second family.
func (b *bulk) maybeRemarry(f *family, g int) {
	h, w := f.husb, f.wife
	var dead, alive *person
	switch {
	case w.dy != 0 && (h.dy == 0 || w.dy < h.dy):
		dead, alive = w, h
	case h.dy != 0 && (w.dy == 0 || h.dy < w.dy):
		dead, alive = h, w
	default:
		return
	}
	year := dead.dy + b.r.between(1, 3)
	maxAge := 48
	if alive.sex == 'F' {
		maxAge = 38
	}
	if dead.dy < b.my[f] || year-alive.by > maxAge || year > lastYear || !alive.aliveIn(year+1) ||
		len(alive.fams) > 1 || !b.r.chance(450) {
		return
	}
	var nf *family
	if alive.sex == 'M' {
		nf = b.marry(alive, b.outsider('F', alive, year, false), year, g)
	} else {
		nf = b.marry(b.outsider('M', alive, year, false), alive, year, g)
	}
	b.haveChildren(nf, (b.drawChildren(year)+1)/2)
}

// pair forms the couples of generation g from the children of generation g-1.
func (b *bulk) pair(g int) {
	for len(b.gens) <= g {
		b.gens = append(b.gens, nil)
	}
	var pool []*person
	for _, f := range b.gens[g-1] {
		pool = append(pool, f.children...)
	}
	eligible := func(c *person) bool {
		return c.sex != 'U' && len(c.fams) == 0 && c.by+18 <= lastYear && c.aliveIn(c.by+22)
	}
	var grown []*person
	for _, c := range pool {
		if eligible(c) {
			grown = append(grown, c)
		}
	}
	quota := 0
	if g < len(followed) {
		quota = min(followed[g]*b.scale/1000, len(grown)*85/100)
	}
	shuffle(b.r, grown)
	chosen := map[*person]bool{}
	for _, c := range grown[:quota] {
		chosen[c] = true
	}
	// Keep a male line of every protected surname going, so the core family
	// can be attached to it.
	for _, s := range protectedSurnames {
		var spare *person
		followed := false
		for _, c := range pool {
			if c.sex != 'M' || c.surname != s || !eligible(c) || c.by+26 > lastYear {
				continue
			}
			if chosen[c] {
				followed = true
				break
			}
			if spare == nil {
				spare = c
			}
		}
		if !followed && spare != nil {
			chosen[spare] = true
		}
	}
	var men, women []*person
	for _, c := range pool {
		switch {
		case !chosen[c]:
		case c.sex == 'M':
			men = append(men, c)
		default:
			women = append(women, c)
		}
	}
	shuffle(b.r, men)
	shuffle(b.r, women)

	taken := map[*person]bool{}
	for _, m := range men {
		age := b.marriageAge('M', m.by)
		done := false
		if b.r.chance(inTreePermille) {
			for _, w := range women {
				d := w.by - m.by
				if taken[w] || d < -10 || d > 2 || w.surname == m.surname {
					continue
				}
				year := max(m.by+age, w.by+18)
				if year-w.by > 32 || year > lastYear || !m.aliveIn(year+1) || !w.aliveIn(year+1) || related(m, w, 3) {
					continue
				}
				taken[w] = true
				b.marry(m, w, year, g)
				done = true
				break
			}
		}
		if done {
			continue
		}
		year := m.by + age
		if !m.aliveIn(year + 1) {
			year = m.by + 21
		}
		if year > lastYear || !m.aliveIn(year+1) {
			continue
		}
		b.marry(m, b.outsider('F', m, year, true), year, g)
	}
	for _, w := range women {
		if taken[w] {
			continue
		}
		year := w.by + b.marriageAge('F', w.by)
		if year > lastYear || !w.aliveIn(year+1) {
			continue
		}
		b.marry(b.outsider('M', w, year, true), w, year, g)
	}
}

func (b *bulk) found() {
	used := map[string]bool{}
	for _, s := range protectedSurnames {
		used[s] = true
	}
	for i := 0; i < founderCouples; i++ {
		var surname string
		if i < len(protectedSurnames) {
			surname = protectedSurnames[i]
		} else {
			for surname == "" || used[surname] {
				surname = b.surnameNot("")
			}
			used[surname] = true
		}
		by := b.r.between(1776, 1792)
		year := by + b.r.between(22, 28)
		h := b.t.newPerson(b.givenFor('M', by, surname), surname, 'M')
		h.by, h.dy = by, b.adultLifespan(by, year+8)
		h.birthPlace = places[(i*5)%len(places)]
		b.writeBirth(h, true)
		b.writeDeath(h, true)
		b.maybeOccupation(h)
		b.marry(h, b.outsider('F', h, year, false), year, 0)
	}
}

// run simulates until no new couples form. It reports false when the tree
// grew past the target.
func (b *bulk) run() bool {
	b.found()
	for g := 0; g < 16; g++ {
		for _, f := range b.gens[g] { // a snapshot: remarriages append to b.gens[g]
			b.haveChildren(f, b.drawChildren(b.my[f]))
			b.maybeRemarry(f, g)
			if b.over() {
				return false
			}
		}
		b.pair(g + 1)
		if b.over() {
			return false
		}
		if len(b.gens[g+1]) == 0 {
			break
		}
	}
	return true
}

// attach makes each root of the core a child of a simulated family with the
// same surname, so the people around the home person have deep ancestry.
func (b *bulk) attach(c *core) error {
	var hosts []*family
	for _, root := range c.roots {
		var cands []*family
	next:
		for _, f := range b.t.families {
			year, simulated := b.my[f]
			if !simulated || f.husb == nil || f.wife == nil || f.husb.surname != root.surname {
				continue
			}
			age := root.by - f.wife.by
			if year >= root.by || age < 18 || age > 43 || len(f.children) > 8 ||
				!f.wife.aliveIn(root.by+1) || !f.husb.aliveIn(root.by+1) {
				continue
			}
			for _, sib := range f.children {
				if sib.by == root.by || sib.given == root.given {
					continue next
				}
			}
			for _, other := range hosts {
				for _, x := range []*person{f.husb, f.wife} {
					for _, y := range []*person{other.husb, other.wife} {
						if related(x, y, 4) {
							continue next
						}
					}
				}
			}
			cands = append(cands, f)
		}
		if len(cands) == 0 {
			return fmt.Errorf("no family to attach %s (%d) to", root.fullName(), root.by)
		}
		f := cands[b.r.intn(len(cands))]
		hosts = append(hosts, f)
		b.t.insertChild(f, root, "")
	}
	return nil
}

// topUp adds children to young families until the tree has exactly the
// target number of people. It reports false when that is not possible.
func (b *bulk) topUp() bool {
	need := b.target - len(b.t.persons)
	if need < 0 {
		return false
	}
	var cands []*family
	for _, f := range b.t.families {
		if year, simulated := b.my[f]; simulated && f.husb != nil && f.wife != nil && year >= 1992 {
			cands = append(cands, f)
		}
	}
	shuffle(b.r, cands)
	for round := 0; round < 2 && need > 0; round++ {
		for _, f := range cands {
			if need == 0 {
				break
			}
			year := b.my[f] + 1
			if n := len(f.children); n > 0 {
				year = f.children[n-1].by + b.r.between(2, 4)
			}
			if len(f.children) > 2 || year > lastYear || year-f.wife.by > 43 ||
				!f.wife.aliveIn(year+1) || !f.husb.aliveIn(year+1) {
				continue
			}
			b.newborn(f, year, nil)
			need--
		}
	}
	return need == 0
}
