package tree

import (
	"strings"
	"unicode/utf8"

	"familytree/internal/gedcom"
)

// Date qualifiers as they travel in JSON.
const (
	QualExact  = "exact"
	QualAbout  = "about"
	QualBefore = "before"
	QualAfter  = "after"
)

// Date is a date as the application passes it around: a year, optionally a
// month and a day, and how sure it is. It is never a point in time. The zero
// Date means "not known".
//
// Text is set instead of the numbers for a date another program wrote in a
// form the application does not edit (a range, another calendar). Such a
// date is shown as it is; sending it back unchanged leaves the line alone,
// and it can only be replaced by a date with numbers or by the zero Date.
type Date struct {
	Qualifier string `json:"qualifier,omitempty"` // exact (also ""), about, before, after
	Y         int    `json:"y,omitempty"`
	M         int    `json:"m,omitempty"`
	D         int    `json:"d,omitempty"`
	Text      string `json:"text,omitempty"`
}

// IsZero reports whether the date is unknown.
func (d Date) IsZero() bool { return d.Y == 0 && d.M == 0 && d.D == 0 && d.Text == "" }

func dateFrom(g gedcom.Date) Date {
	if g.IsZero() {
		return Date{}
	}
	if g.IsVerbatim() {
		return Date{Text: g.Verbatim}
	}
	d := Date{Y: g.Year, M: g.Month, D: g.Day, Qualifier: QualExact}
	switch g.Qual {
	case gedcom.About:
		d.Qualifier = QualAbout
	case gedcom.Before:
		d.Qualifier = QualBefore
	case gedcom.After:
		d.Qualifier = QualAfter
	}
	return d
}

// gedcomDate checks d and converts it. A Text date is returned as verbatim.
func (d Date) gedcomDate() (gedcom.Date, error) {
	if d.Text != "" {
		if d.Y != 0 || d.M != 0 || d.D != 0 {
			return gedcom.Date{}, errf(ErrInvalid, "a date is either text or numbers")
		}
		return gedcom.Date{Verbatim: strings.TrimSpace(d.Text)}, nil
	}
	if d.IsZero() {
		return gedcom.Date{}, nil
	}
	g := gedcom.Date{Year: d.Y, Month: d.M, Day: d.D}
	switch d.Qualifier {
	case "", QualExact:
	case QualAbout:
		g.Qual = gedcom.About
	case QualBefore:
		g.Qual = gedcom.Before
	case QualAfter:
		g.Qual = gedcom.After
	default:
		return gedcom.Date{}, errf(ErrInvalid, "unknown date qualifier %q", d.Qualifier)
	}
	if g.Year < 1 || !g.Valid() {
		return gedcom.Date{}, errf(ErrInvalid, "impossible date %d-%d-%d", d.Y, d.M, d.D)
	}
	return g, nil
}

// Facts are a person's own data, for AddPerson, EditPerson and the "new
// person" side of the relationship operations. A nil field is left as it is
// (EditPerson) or unknown (a new person).
type Facts struct {
	// Given names and surname of the primary name. They are kept apart; the
	// order they are shown in is the user interface's business.
	Given   *string `json:"given,omitempty"`
	Surname *string `json:"surname,omitempty"`
	// MarriedName is free text ("Kovács Jánosné"); "" removes it.
	MarriedName *string `json:"marriedName,omitempty"`
	// Sex is M, F or U.
	Sex *string `json:"sex,omitempty"`
	// Birth and Death dates; the zero Date removes the date.
	Birth *Date `json:"birth,omitempty"`
	Death *Date `json:"death,omitempty"`
	// Deceased true without a death date is "deceased, date unknown"
	// (1 DEAT Y). Deceased false means living: the death is removed.
	Deceased *bool `json:"deceased,omitempty"`
	// Places of birth and death; "" removes the place.
	BirthPlace *string `json:"birthPlace,omitempty"`
	DeathPlace *string `json:"deathPlace,omitempty"`
	// Note is the person's note, with line breaks; "" removes it. A note
	// shared with other records is not changed for them: this person gets
	// a copy of their own.
	Note *string `json:"note,omitempty"`
}

// Str, Bool and DatePtr make the pointers Facts wants.
func Str(s string) *string { return &s }

// Bool returns a pointer to b.
func Bool(b bool) *bool { return &b }

// DatePtr returns a pointer to d.
func DatePtr(d Date) *Date { return &d }

// Limits of the text fields, in characters. The user interface should stop
// longer input with a message of its own; here it is refused with
// ErrInvalid instead of being cut silently.
//
// A name, a married name and a place must also fit on one GEDCOM line
// (about 240 bytes; accented Latin letters count two): continuation lines
// below NAME or PLAC are something few programs read.
const (
	MaxNameRunes        = 60    // given names; surname
	MaxMarriedNameRunes = 120   // married name
	MaxPlaceRunes       = 120   // place of birth or death
	MaxNoteRunes        = 32768 // note

	// maxValueBytes is the room for a value on a NAME or PLAC line before
	// the gedcom package would wrap it; maxNameBytes what is left of it
	// for given names plus surname ("given /surname/"). A name suffix an
	// imported file had after the surname takes its share too.
	maxValueBytes = 240
	maxNameBytes  = maxValueBytes - 3
)

// lineBytes is the room a value takes on its line: an at sign is written
// twice.
func lineBytes(s string) int { return len(s) + strings.Count(s, "@") }

// uncapped lets gedcom.Clean do everything but cut, so that over-long input
// can be told from input that fits.
const uncapped = 1 << 24

// cleanLine returns a single-line value in stored form, or an error when it
// is too long.
func cleanLine(what, s string, maxRunes, maxBytes int) (string, error) {
	s = gedcom.Clean(s, gedcom.Field{MaxRunes: uncapped})
	if utf8.RuneCountInString(s) > maxRunes || lineBytes(s) > maxBytes {
		return "", errf(ErrInvalid, "%s is too long", what)
	}
	return s, nil
}

// storedLine returns a single-line value read from the file in the form
// cleanLine gives to what a user typed.
func storedLine(s string) string {
	return gedcom.Clean(s, gedcom.Field{MaxRunes: uncapped})
}

// cleanName returns a part of a name (or a whole married name) as
// gedcom.SetName stores it: cleaned, slashes turned into spaces, runs of
// spaces squeezed.
func cleanName(what, s string, maxRunes, maxBytes int) (string, error) {
	s = strings.ReplaceAll(gedcom.Clean(s, gedcom.Field{MaxRunes: uncapped}), "/", " ")
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxRunes || lineBytes(s) > maxBytes {
		return "", errf(ErrInvalid, "%s is too long", what)
	}
	return s, nil
}

// storedName returns a part of a name read from the file in the form
// cleanName gives to what a user typed, so that the two can be compared: a
// name that comes back unchanged must not be rewritten because another
// program stored it with a tab or a stray control character in it.
func storedName(s string) string {
	s = strings.ReplaceAll(gedcom.Clean(s, gedcom.Field{MaxRunes: uncapped}), "/", " ")
	return strings.Join(strings.Fields(s), " ")
}

// primaryName returns the NAME line that holds the person's own name: the
// first one that is not a married name.
func primaryName(rec *gedcom.Node) *gedcom.Node {
	for _, c := range rec.ChildrenWithTag(tagNAME) {
		if !isMarriedName(c) {
			return c
		}
	}
	return nil
}

func isMarriedName(n *gedcom.Node) bool {
	return strings.EqualFold(strings.TrimSpace(n.ChildText(tagTYPE)), gedcom.NameTypeMarried)
}

// eventDate returns the date of the first event with the tag.
func eventDate(rec *gedcom.Node, tag string) gedcom.Date {
	ev := rec.Child(tag)
	if ev == nil {
		return gedcom.Date{}
	}
	d := ev.Child(tagDATE)
	if d == nil {
		return gedcom.Date{}
	}
	return gedcom.ParseDate(d.Text())
}

// checked is a Facts value after validation, ready to be written: the text
// fields are in stored form, the dates converted. A nil field stays as it
// is.
type checked struct {
	given, surname, married *string
	sex                     string // "" = leave
	birth, death            *gedcom.Date
	birthPlace, deathPlace  *string
	note                    *string
	deceased                *bool
}

// checkFacts validates f against the record it will be applied to (nil for
// a new person) and returns it in checked form. Nothing is changed.
func checkFacts(rec *gedcom.Node, f Facts) (checked, error) {
	var c checked
	var err error
	text := func(in *string, field, what string, clean func(what, s string, maxRunes, maxBytes int) (string, error), maxRunes, maxBytes int) *string {
		if in == nil || err != nil {
			return nil
		}
		var out string
		if out, err = clean(what, *in, maxRunes, maxBytes); err != nil {
			err = inField(field, err)
			return nil
		}
		return &out
	}
	c.given = text(f.Given, "given", "the given name", cleanName, MaxNameRunes, maxNameBytes)
	c.surname = text(f.Surname, "surname", "the surname", cleanName, MaxNameRunes, maxNameBytes)
	c.married = text(f.MarriedName, "marriedName", "the married name", cleanName, MaxMarriedNameRunes, maxValueBytes)
	c.birthPlace = text(f.BirthPlace, "birthPlace", "the place of birth", cleanLine, MaxPlaceRunes, maxValueBytes)
	c.deathPlace = text(f.DeathPlace, "deathPlace", "the place of death", cleanLine, MaxPlaceRunes, maxValueBytes)
	if err != nil {
		return c, err
	}
	if f.Note != nil {
		note := gedcom.Clean(*f.Note, gedcom.Field{Multiline: true, MaxRunes: uncapped})
		if utf8.RuneCountInString(note) > MaxNoteRunes {
			return c, fieldErr("note", "the note is too long")
		}
		c.note = &note
	}
	c.deceased = f.Deceased

	given, surname, suffix := "", "", ""
	if rec != nil {
		if n := primaryName(rec); n != nil {
			nm := gedcom.ReadName(n)
			given, surname = nm.Given, nm.Surname
			_, _, suffix = gedcom.SplitName(n.Text())
		}
	}
	if c.given != nil {
		given = *c.given
	}
	if c.surname != nil {
		surname = *c.surname
	}
	if c.given != nil || c.surname != nil || rec == nil {
		if given == "" && surname == "" {
			return c, fieldErr("name", "a person needs a given name or a surname")
		}
		room := maxNameBytes
		if suffix != "" {
			room -= lineBytes(suffix) + 1
		}
		if lineBytes(given)+lineBytes(surname) > room {
			return c, fieldErr("name", "the name is too long")
		}
	}
	if f.Sex != nil {
		switch *f.Sex {
		case SexMale, SexFemale, SexUnknown:
			c.sex = *f.Sex
		case "":
			c.sex = SexUnknown
		default:
			return c, fieldErr("sex", "sex must be M, F or U")
		}
	}
	var curBirth, curDeath gedcom.Date
	if rec != nil {
		curBirth, curDeath = eventDate(rec, tagBIRT), eventDate(rec, tagDEAT)
	}
	conv := func(in *Date, cur gedcom.Date) (*gedcom.Date, error) {
		if in == nil {
			return nil, nil
		}
		g, err := in.gedcomDate()
		if err != nil {
			return nil, err
		}
		if g.IsVerbatim() {
			if !cur.IsVerbatim() || cur.Verbatim != g.Verbatim {
				return nil, errf(ErrInvalid, "a date must be given as year, month and day")
			}
			return nil, nil // unchanged
		}
		return &g, nil
	}
	if c.birth, err = conv(f.Birth, curBirth); err != nil {
		return c, inField("birth", err)
	}
	if c.death, err = conv(f.Death, curDeath); err != nil {
		return c, inField("death", err)
	}
	living := f.Deceased != nil && !*f.Deceased
	if living {
		if c.death != nil && !c.death.IsZero() {
			return c, fieldErr("death", "a living person cannot have a death date")
		}
		if c.deathPlace != nil && *c.deathPlace != "" {
			return c, fieldErr("deathPlace", "a living person cannot have a place of death")
		}
	}
	// A plain contradiction, usually a typing error (1964 for 1946).
	b, d := curBirth, curDeath
	if c.birth != nil {
		b = *c.birth
	}
	if c.death != nil {
		d = *c.death
	}
	if (c.birth != nil || c.death != nil) && !living && !b.IsVerbatim() && !d.IsVerbatim() &&
		b.Year > 0 && d.Year > 0 && d.Year < b.Year &&
		(b.Qual == gedcom.Exact || b.Qual == gedcom.After) && (d.Qual == gedcom.Exact || d.Qual == gedcom.Before) {
		return c, fieldErr("death", "death (%d) is before birth (%d)", d.Year, b.Year)
	}
	return c, nil
}

// Rank of the lines of a person and of a family: a new line goes behind the
// last line of its own or a lower rank, which gives the order other
// programs write (and tools/fixturegen too).
var (
	indiRank = map[string]int{
		tagNAME: 0, tagSEX: 1, tagBIRT: 2, tagCHR: 2, tagBAPM: 2, tagDEAT: 3, tagBURI: 3, tagCREM: 3,
		"OCCU": 4, "EDUC": 4, "RELI": 4, "RESI": 4, "NATI": 4, "TITL": 4, "EVEN": 4, "FACT": 4,
		tagNOTE: 5, tagOBJE: 6, tagFAMC: 7, tagFAMS: 8, tagUID: 9, "CHAN": 10,
	}
	famRank = map[string]int{tagHUSB: 0, tagWIFE: 1, tagMARR: 2, "DIV": 2, tagCHIL: 3, tagNOTE: 4, tagOBJE: 5, "CHAN": 6}
)

// rankedPos returns the position for a new line with the tag.
func rankedPos(rec *gedcom.Node, tag string, rank map[string]int) int {
	r := rank[tag]
	kids := rec.Children()
	pos := -1
	for i, c := range kids {
		if cr, ok := rank[c.Tag()]; ok && cr <= r {
			pos = i + 1
		}
	}
	if pos >= 0 {
		return pos
	}
	for i, c := range kids {
		if cr, ok := rank[c.Tag()]; ok && cr > r {
			return i
		}
	}
	return len(kids)
}

func insertRanked(rec, line *gedcom.Node, rank map[string]int) {
	rec.Insert(rankedPos(rec, line.Tag(), rank), line)
}

// applyFacts writes checked facts into an INDI record. Only lines whose
// content changes are touched.
func (x *tx) applyFacts(rec *gedcom.Node, c checked, creating bool) {
	if c.given != nil || c.surname != nil {
		n := primaryName(rec)
		given, surname := "", ""
		if n != nil {
			nm := gedcom.ReadName(n)
			given, surname = nm.Given, nm.Surname
		}
		newGiven, newSurname := given, surname
		if c.given != nil {
			newGiven = *c.given
		}
		if c.surname != nil {
			newSurname = *c.surname
		}
		switch {
		case n == nil:
			rec.Insert(0, gedcom.NewName(newGiven, newSurname))
		case newGiven != storedName(given) || newSurname != storedName(surname):
			gedcom.SetName(n, newGiven, newSurname)
		}
	}
	if c.married != nil && *c.married != storedName(marriedNameOf(rec)) {
		gedcom.SetMarriedName(rec, *c.married)
	}
	if c.sex != "" {
		line := rec.Child(tagSEX)
		switch {
		case line == nil && (creating || c.sex != SexUnknown):
			insertRanked(rec, gedcom.NewText(tagSEX, c.sex, gedcom.FieldLine), indiRank)
		case line != nil && normSex(line.Text()) != c.sex:
			line.SetText(c.sex, gedcom.FieldLine)
		}
	}
	if c.birth != nil || c.birthPlace != nil {
		ev := rec.Child(tagBIRT)
		if ev == nil && ((c.birth != nil && !c.birth.IsZero()) || (c.birthPlace != nil && *c.birthPlace != "")) {
			ev = gedcom.NewNode(tagBIRT)
			insertRanked(rec, ev, indiRank)
		}
		if ev != nil {
			had := ev.Len()
			setEventDate(ev, c.birth)
			setEventPlace(ev, c.birthPlace)
			if ev.Len() == 0 && ev.Value() == "" && had > 0 {
				// Emptied by this edit. A bare "1 BIRT" that was like
				// that in the file stays.
				rec.Remove(ev)
			}
		}
	}
	x.applyDeath(rec, c, creating)
	if c.note != nil {
		x.setNote(rec, *c.note)
	}
}

func (x *tx) applyDeath(rec *gedcom.Node, c checked, creating bool) {
	if c.deceased != nil && !*c.deceased {
		for _, tag := range []string{tagDEAT, tagBURI, tagCREM} {
			rec.RemoveAll(tag)
		}
		return
	}
	hasDate := c.death != nil && !c.death.IsZero()
	hasPlace := c.deathPlace != nil && *c.deathPlace != ""
	// "Deceased" said of a person who is shown as deceased already (a
	// burial, or born too long ago) is the form sending back what it was
	// given, and changes nothing. Said of a new person it is written down.
	asserted := c.deceased != nil && *c.deceased && (creating || !isDeceased(rec, x.t.now().Year()))
	if c.death == nil && c.deathPlace == nil && !asserted {
		return
	}
	ev := rec.Child(tagDEAT)
	before := ""
	if ev == nil {
		if !hasDate && !hasPlace && !asserted {
			return
		}
		ev = gedcom.NewNode(tagDEAT)
		insertRanked(rec, ev, indiRank)
	} else {
		before = ev.String()
	}
	setEventDate(ev, c.death)
	setEventPlace(ev, c.deathPlace)
	if ev.String() == before {
		return // nothing new: the event stays as its program wrote it
	}
	switch {
	case ev.Len() == 0 && strings.TrimSpace(ev.Value()) == "":
		// Deceased, nothing more known: the event needs its Y, or it
		// says nothing at all.
		ev.SetText("Y", gedcom.FieldLine)
	case ev.Len() > 0 && (hasDate || hasPlace) && strings.TrimSpace(ev.Value()) == "Y":
		// "1 DEAT Y" is the form for a death without details.
		ev.SetText("", gedcom.FieldLine)
	}
}

// setEventDate sets, changes or (zero date) removes the DATE of an event.
// nil leaves it alone.
func setEventDate(ev *gedcom.Node, d *gedcom.Date) {
	if d == nil {
		return
	}
	line := ev.Child(tagDATE)
	switch {
	case d.IsZero():
		if line != nil && !gedcom.ParseDate(line.Text()).IsZero() {
			ev.Remove(line)
		}
	case line != nil:
		gedcom.SetDate(line, *d)
	default:
		ev.Insert(0, gedcom.NewText(tagDATE, d.String(), gedcom.FieldLine))
	}
}

// setEventPlace sets, changes or ("") removes the PLAC of an event. The
// text is in stored form already (see cleanLine); nil leaves the place alone.
func setEventPlace(ev *gedcom.Node, place *string) {
	if place == nil {
		return
	}
	text := *place
	line := ev.Child(tagPLAC)
	switch {
	case line != nil && storedLine(line.Text()) == text:
		// The place as it is, in whatever spelling of blanks and line
		// wraps its program stored it.
	case text == "":
		if line != nil {
			ev.Remove(line)
		}
	case line != nil:
		line.SetText(text, gedcom.FieldPlace)
	default:
		pos := 0
		if d := ev.Child(tagDATE); d != nil {
			pos = ev.Index(d) + 1
		}
		ev.Insert(pos, gedcom.NewText(tagPLAC, text, gedcom.FieldPlace))
	}
}

// marriedNameOf returns the person's married name, "" if there is none.
func marriedNameOf(rec *gedcom.Node) string {
	for _, nm := range gedcom.ReadNames(rec) {
		if nm.Type == gedcom.NameTypeMarried {
			return nm.Full
		}
	}
	return ""
}

// noteLine returns the person's first NOTE line.
func noteLine(rec *gedcom.Node) *gedcom.Node { return rec.Child(tagNOTE) }

// noteText returns the text of a NOTE line, following a pointer to a NOTE
// record.
func (t *Tree) noteText(line *gedcom.Node) string {
	if line == nil {
		return ""
	}
	if target := line.Pointer(); target != "" {
		if rec := t.doc.Record(target); rec != nil && rec.Tag() == tagNOTE {
			return rec.Text()
		}
		return ""
	}
	return line.Text()
}

// setNote sets the person's note (text is in stored form). An inline note is edited in place. A NOTE
// record that only this line points to is edited in place too; one that is
// shared stays as it is for the others, and this person gets the new text
// as a note of their own (copy on write).
func (x *tx) setNote(rec *gedcom.Node, text string) {
	t := x.t
	line := noteLine(rec)
	if line == nil {
		if text != "" {
			insertRanked(rec, gedcom.NewText(tagNOTE, text, gedcom.FieldNote), indiRank)
		}
		return
	}
	if stored := t.noteText(line); stored == text || gedcom.Clean(stored, gedcom.Field{Multiline: true, MaxRunes: uncapped}) == text {
		// Unchanged. A note another program stored with tabs or blanks
		// at its line ends is not rewritten (and wrapped anew) for being
		// sent back as it was shown.
		return
	}
	target := line.Pointer()
	shared := target != "" && isRecord(t.doc, target, tagNOTE)
	switch {
	case !shared && text == "":
		rec.Remove(line)
	case !shared:
		line.SetText(text, gedcom.FieldNote)
	case t.pointersTo(target, 2) > 1:
		// Shared: leave the record to the others.
		if text == "" {
			rec.Remove(line)
		} else {
			line.SetText(text, gedcom.FieldNote)
		}
	case text == "":
		rec.Remove(line)
		x.remove(target)
	default:
		x.edit(target).SetText(text, gedcom.FieldNote)
	}
}

// pointersTo counts the lines in the whole document that point to xref,
// stopping at limit.
func (t *Tree) pointersTo(xref string, limit int) int {
	n := 0
	for _, rec := range t.doc.Records() {
		walk(rec, func(c *gedcom.Node) {
			if n < limit && c != rec && c.Pointer() == xref {
				n++
			}
		})
		if n >= limit {
			break
		}
	}
	return n
}
