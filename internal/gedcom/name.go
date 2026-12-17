package gedcom

import "strings"

// Name is one name of a person, read from a NAME line.
//
// GEDCOM writes a personal name on one line with the surname between
// slashes: "János /Kovács/". Hungarian files may have the surname first
// ("/Kovács/ János"); both are read into the same Given and Surname, so the
// user interface can order them by its own language. Full is the name in the
// order the file has it, for names that are not split (a married name such
// as "Kovács Jánosné").
type Name struct {
	// Type is the lower-cased TYPE of the name: "" for an untyped name,
	// "birth", "married", "aka" and so on. Names read from _MARNM lines
	// have Type "married".
	Type string
	// Prefix is a title in front of the given names that the name's NPFX
	// line names: "Dr.", "özv.". It is not part of Given, so that a name
	// ordered surname first does not come out as "Kovács Dr. János".
	Prefix  string
	Given   string // given names, without Prefix; may be empty
	Surname string // surname, including a prefix such as "van"; may be empty
	Suffix  string // what follows the surname after given names: "ifj.", "Jr"
	Full    string // all parts in stored order, without the slashes
}

// Name types this application writes.
const (
	NameTypeMarried = "married"

	tagName  = "NAME"
	tagGivn  = "GIVN"
	tagSurn  = "SURN"
	tagNsfx  = "NSFX"
	tagNpfx  = "NPFX"
	tagSpfx  = "SPFX"
	tagType  = "TYPE"
	tagMarnm = "_MARNM"
)

func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// cutWords takes the words of prefix off the front of s. Both are squeezed.
// ok is false when s does not start with them as whole words.
func cutWords(s, prefix string) (rest string, ok bool) {
	switch {
	case prefix == "":
		return s, false
	case s == prefix:
		return "", true
	case strings.HasPrefix(s, prefix+" "):
		return s[len(prefix)+1:], true
	}
	return s, false
}

// SplitName takes the text of a NAME line apart.
//
//	"János /Kovács/"          given "János", surname "Kovács"
//	"/Kovács/ János"          the same (surname first)
//	"János /Kovács/ ifj."     suffix "ifj."
//	"János"                   given only
//	"János /Kovács"           the closing slash may be missing
//
// Runs of spaces are squeezed to one.
func SplitName(value string) (given, surname, suffix string) {
	open := strings.IndexByte(value, '/')
	if open < 0 {
		return squeeze(value), "", ""
	}
	before := squeeze(value[:open])
	rest := value[open+1:]
	after := ""
	if end := strings.IndexByte(rest, '/'); end >= 0 {
		surname = squeeze(rest[:end])
		after = squeeze(strings.ReplaceAll(rest[end+1:], "/", " "))
	} else {
		surname = squeeze(rest)
	}
	if before == "" {
		return after, surname, ""
	}
	return before, surname, after
}

// JoinName builds the text of a NAME line, given names first:
// "János /Kovács/". A person without surname is written "János //", which
// keeps other programs from taking the last given name for a surname.
// Slashes inside the parts are replaced by spaces.
func JoinName(given, surname string) string {
	given = squeeze(strings.ReplaceAll(given, "/", " "))
	surname = squeeze(strings.ReplaceAll(surname, "/", " "))
	switch {
	case given == "" && surname == "":
		return ""
	case given == "":
		return "/" + surname + "/"
	}
	return given + " /" + surname + "/"
}

func fullName(value string) string {
	return squeeze(strings.ReplaceAll(value, "/", " "))
}

// ReadName reads a NAME line with its NPFX, GIVN, SURN, NSFX and TYPE lines.
// The NAME line itself is the authority; the pieces fill in what it lacks (a
// name written without slashes, or an empty NAME line) and say which words
// at its start are a title rather than given names (NPFX). A surname prefix
// (SPFX, "van") stays part of Surname.
func ReadName(n *Node) Name {
	value := n.Text()
	var out Name
	out.Given, out.Surname, out.Suffix = SplitName(value)
	out.Full = fullName(value)
	out.Type = strings.ToLower(strings.TrimSpace(n.ChildText(tagType)))
	givn := squeeze(n.ChildText(tagGivn))
	surn := squeeze(n.ChildText(tagSurn))
	if !strings.Contains(value, "/") && (givn != "" || surn != "") {
		// No slashes: the line cannot tell surname from given names.
		out.Surname = surn
		switch {
		case givn != "":
			out.Given = givn
		case surn != "":
			out.Given = squeeze(strings.Replace(out.Full, surn, "", 1))
		}
		if out.Full == "" {
			out.Full = squeeze(givn + " " + surn)
		}
	}
	if out.Suffix == "" {
		out.Suffix = squeeze(n.ChildText(tagNsfx))
	}
	if out.Prefix = squeeze(n.ChildText(tagNpfx)); out.Prefix != "" {
		if rest, ok := cutWords(out.Given, out.Prefix); ok {
			out.Given = rest
		}
	}
	return out
}

// ReadNames returns every name of a person (an INDI record), the primary
// name first: each NAME line in file order, and after each the married names
// other programs attach to it with _MARNM (MyHeritage writes the married
// surname there, webtrees a whole name). A _MARNM directly under the person
// is read too. The same married name is returned once.
func ReadNames(indi *Node) []Name {
	var out []Name
	seen := map[string]bool{}
	add := func(nm Name) {
		key := nm.Type + "\x00" + nm.Full
		if nm.Type == NameTypeMarried {
			if seen[key] {
				return
			}
			seen[key] = true
		}
		out = append(out, nm)
	}
	var primary Name
	for _, c := range indi.children {
		switch c.tag {
		case tagName:
			nm := ReadName(c)
			if len(out) == 0 {
				primary = nm
			}
			add(nm)
			for _, m := range c.children {
				if m.tag == tagMarnm {
					if mn, ok := marriedName(m.Text(), nm); ok {
						add(mn)
					}
				}
			}
		case tagMarnm:
			if mn, ok := marriedName(c.Text(), primary); ok {
				add(mn)
			}
		}
	}
	return out
}

// marriedName reads the text of a _MARNM line. One word without slashes is a
// married surname and replaces the surname of the name it belongs to (as
// Gramps reads it); anything longer is a whole name.
func marriedName(text string, base Name) (Name, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Name{}, false
	}
	nm := Name{Type: NameTypeMarried}
	if !strings.Contains(text, "/") && len(strings.Fields(text)) == 1 {
		nm.Surname = text
		nm.Given = base.Given
		switch {
		case base.Surname != "" && strings.Contains(base.Full, base.Surname):
			nm.Full = squeeze(strings.Replace(base.Full, base.Surname, text, 1))
		default:
			nm.Full = squeeze(base.Given + " " + text)
		}
		return nm, true
	}
	nm.Given, nm.Surname, nm.Suffix = SplitName(text)
	nm.Full = fullName(text)
	return nm, true
}

// nameLine is the NAME line as a whole: two parts of up to FieldName each,
// the slashes and a suffix.
var nameLine = Field{MaxRunes: 2*120 + 60}

// NewName returns a NAME line for given names and surname with its GIVN and
// SURN lines:
//
//	1 NAME János /Kovács/
//	2 GIVN János
//	2 SURN Kovács
//
// Both parts go through Clean with FieldName.
func NewName(given, surname string) *Node {
	n := NewNode(tagName)
	SetName(n, given, surname)
	return n
}

// SetName changes the given names and the surname of a NAME line. The line
// is rewritten as "Given /Surname/" and its GIVN and SURN lines are updated,
// added or, when a part is empty, removed. What the line says besides the
// two stays:
//
//   - a suffix after the surname, as long as there are given names;
//   - a title in front of the given names that an NPFX line names ("Dr."):
//     it stays on the NAME line and out of GIVN. given may be passed with
//     or without it;
//   - a surname prefix that an SPFX line names ("van"): SURN gets the
//     surname without it. When the new surname no longer starts with it,
//     the SPFX line is removed.
//
// Every other line below it (TYPE, NICK, NSFX, SOUR, notes) is kept.
func SetName(n *Node, given, surname string) {
	given = squeeze(strings.ReplaceAll(Clean(given, FieldName), "/", " "))
	surname = squeeze(strings.ReplaceAll(Clean(surname, FieldName), "/", " "))
	oldGiven, _, suffix := SplitName(n.Text())

	// The title: on the NAME line when it was there, or when given brings
	// it along; never in GIVN.
	lineGiven, givn := given, given
	if npfx := squeeze(n.ChildText(tagNpfx)); npfx != "" {
		_, onLine := cutWords(oldGiven, npfx)
		if rest, ok := cutWords(given, npfx); ok {
			givn = rest
		} else if onLine {
			lineGiven = squeeze(npfx + " " + given)
		}
	}
	surn := surname
	if spfx := squeeze(n.ChildText(tagSpfx)); spfx != "" {
		if rest, ok := cutWords(surname, spfx); ok && rest != "" {
			surn = rest
		} else {
			n.RemoveAll(tagSpfx)
		}
	}

	value := JoinName(lineGiven, surname)
	if suffix != "" && lineGiven != "" {
		// Without given names the text after the surname would be read
		// as the given names ("/Kovács/ János"), so the suffix goes.
		value += " " + suffix
	}
	n.SetText(value, nameLine)
	after := 0
	if p := n.Child(tagNpfx); p != nil {
		after = n.Index(p) + 1
	}
	setPiece(n, tagGivn, givn, after)
	if g := n.Child(tagGivn); g != nil {
		after = n.Index(g) + 1
	}
	if p := n.Child(tagSpfx); p != nil && n.Index(p) >= after {
		after = n.Index(p) + 1
	}
	setPiece(n, tagSurn, surn, after)
}

// setPiece sets, adds or removes the first child with the tag. A new child
// goes to position pos among the lines that are not CONC or CONT.
func setPiece(n *Node, tag, text string, pos int) {
	c := n.Child(tag)
	switch {
	case text == "" && c != nil:
		n.Remove(c)
	case text == "":
	case c != nil:
		c.SetText(text, FieldName)
	default:
		for pos < len(n.children) && (n.children[pos].tag == tagCONC || n.children[pos].tag == tagCONT) {
			pos++
		}
		n.Insert(pos, NewText(tag, text, FieldName))
	}
}

// NewMarriedName returns a NAME line for a married name, which is free text
// and is not split into parts:
//
//	1 NAME Kovács Jánosné
//	2 TYPE married
func NewMarriedName(full string) *Node {
	n := NewNode(tagName)
	n.SetText(marriedText(full), FieldName)
	n.Add(&Node{tag: tagType, value: NameTypeMarried})
	return n
}

func marriedText(full string) string {
	return squeeze(strings.ReplaceAll(Clean(full, FieldName), "/", " "))
}

// SetMarriedName sets, changes or (with "") removes the married name of a
// person (an INDI record). It is stored as a NAME line of TYPE married after
// the person's other names. _MARNM lines that other programs wrote for the
// same purpose are removed, so that the person has one married name.
func SetMarriedName(indi *Node, full string) {
	full = marriedText(full)
	var married *Node
	for _, c := range indi.children {
		if c.tag == tagName && strings.EqualFold(strings.TrimSpace(c.ChildText(tagType)), NameTypeMarried) {
			married = c
			break
		}
	}
	for _, c := range indi.children {
		if c.tag == tagName {
			c.RemoveAll(tagMarnm)
		}
	}
	indi.RemoveAll(tagMarnm)
	switch {
	case full == "" && married != nil:
		indi.Remove(married)
	case full == "":
	case married != nil:
		married.SetText(full, FieldName)
	default:
		pos := 0
		for i, c := range indi.children {
			if c.tag == tagName {
				pos = i + 1
			}
		}
		indi.Insert(pos, NewMarriedName(full))
	}
}
