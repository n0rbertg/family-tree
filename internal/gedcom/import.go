package gedcom

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Import reads a GEDCOM 5.5 or 5.5.1 file as other programs write it and
// returns it in canonical form, together with the list of everything it had
// to change. It is the only way foreign bytes get into a Document.
//
// What Import does, in this order:
//
//  1. Character set. UTF-8 (with or without byte order mark), UTF-16 (either
//     byte order, with or without mark), ANSEL, Windows-1250, Windows-1252
//     and ISO-8859-2 are converted to UTF-8. The HEAD.CHAR line is a hint,
//     not the truth: the bytes decide (see guessCodePage for how Hungarian
//     text settles 1250 against 1252).
//  2. Control characters inside lines are removed and decomposed letters are
//     composed (Unicode NFC), also where a CONC line separates a letter
//     from its accent. A character that a line wrap cut in two bytes (one
//     at the end of a line, the rest on its CONC line) is put back together
//     before anything is decoded.
//  3. A header that announces GEDCOM 7 stops the import with a VersionError.
//  4. Lines. CR LF, CR and LF all end a line. Indented lines, empty lines,
//     tabs or several spaces between the parts of a line, level numbers with
//     leading zeros and levels that skip a generation are mended. A line
//     that does not start with a level number and a tag (a note with raw
//     line breaks, as Ancestry writes them) becomes a CONT line of the line
//     above it, and an empty line inside such text an empty CONT. So does a
//     line of such text that only looks like a GEDCOM line ("3 MAR 1900 he
//     was born", see isProse). Text after TRLR is dropped.
//  5. Records. HEAD is made the first record and TRLR the last, added when
//     missing; further HEAD and TRLR records are dropped. HEAD.CHAR is set
//     to UTF-8. A record whose xref is already taken gets a new one.
//  6. Lines longer than MaxLineLen are wrapped with CONC lines.
//
// Every change is reported as a Repair. Nothing else is touched: unknown and
// custom tags, the order of records and lines, and the spelling of values
// stay as they are. Import does not look at what the records mean; broken
// family links are the tree layer's business.
//
// The result is canonical: Parse accepts its Serialize output, and importing
// that output again changes nothing and reports no repairs. The limits hold
// for the file as given and for the document after conversion, which can be
// larger (two bytes per accented letter in UTF-8, added CONC lines).
//
// Errors: ErrNotGedcom, ErrGedcom7 (*VersionError), ErrCharset
// (*CharsetError), ErrLimit (*LimitError) and ErrSyntax (*SyntaxError, only
// for a record line that cannot be read, where guessing would glue two
// people together).
func Import(raw []byte) (*Document, []Repair, error) {
	return ImportWithLimits(raw, DefaultLimits())
}

// ImportWithLimits is Import with other limits than DefaultLimits.
func ImportWithLimits(raw []byte, lim Limits) (*Document, []Repair, error) {
	if len(raw) > lim.MaxBytes {
		return nil, nil, &LimitError{Kind: LimitFileSize, Max: lim.MaxBytes}
	}
	rep := &repairLog{}
	text, err := decodeText(raw, rep)
	if err != nil {
		return nil, nil, err
	}
	text = stripControls(text, rep)
	if !norm.NFC.IsNormalString(text) {
		text = norm.NFC.String(text)
		rep.add(RepairUnicodeForm, 0, "")
	}
	if v := sniffVersion(text); isGedcom7(v) {
		return nil, nil, &VersionError{Version: v}
	}
	im := &importer{lim: lim, rep: rep}
	recs, dups, err := im.scan(text)
	if err != nil {
		return nil, nil, err
	}
	recs = im.fixStructure(recs)
	im.renumber(recs, dups)
	for _, r := range recs {
		im.joinMarks(r)
	}
	for _, r := range recs {
		im.wrap(r, 0)
	}
	if im.err != nil {
		return nil, nil, im.err
	}
	// The version again, now that the header is where it belongs and its
	// lines are mended: a GEDCOM 7 file whose HEAD came second, or whose
	// VERS line was indented or misnumbered, is refused as well.
	if v := sniffVersion(recs[0].String()); isGedcom7(v) {
		return nil, nil, &VersionError{Version: v}
	}
	// Conversion to UTF-8, wrapping and an added HEAD or TRLR can make the
	// document larger than the file was. What Import returns must be
	// within the limits, or Parse would refuse our own tree.ged later.
	size, lines := 0, 0
	for _, r := range recs {
		r.walk(0, func(n *Node, level int) {
			size += lineLen(level, n) + 1
			lines++
		})
	}
	switch {
	case size > lim.MaxBytes:
		return nil, nil, &LimitError{Kind: LimitFileSize, Max: lim.MaxBytes}
	case lines > lim.MaxLines:
		return nil, nil, &LimitError{Kind: LimitLines, Max: lim.MaxLines}
	case len(recs) > lim.MaxRecords:
		return nil, nil, &LimitError{Kind: LimitRecords, Max: lim.MaxRecords}
	}
	doc, err := newDocument(recs)
	if err != nil {
		return nil, nil, err
	}
	return doc, rep.list, nil
}

// importClass says what Import does with a rune inside a line.
func importClass(r rune) runeClass {
	switch {
	case r == '\n' || r == '\r' || r == '\t':
		return keepRune
	case r < 0x20 || r == 0x7f:
		return dropRune
	case r < 0x80:
		return keepRune
	case r == 0x85 || r == 0x2028 || r == 0x2029:
		return spaceRune // line separators inside a line
	case r <= 0x9f:
		return dropRune
	case r == 0xfeff || r == 0xfffe || r == 0xffff:
		return dropRune
	}
	return keepRune
}

// stripControls removes control characters from valid UTF-8 text, leaving
// line ends and tabs.
func stripControls(text string, rep *repairLog) string {
	first := -1
scan:
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c < 0x20 && c != '\n' && c != '\r' && c != '\t' || c == 0x7f:
			first = i
			break scan
		case c == 0xC2 || c == 0xE2 || c == 0xEF:
			// The only lead bytes of the runes importClass changes.
			r, _ := utf8.DecodeRuneInString(text[i:])
			if importClass(r) != keepRune {
				first = i
				break scan
			}
		}
	}
	if first < 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	b.WriteString(text[:first])
	n := 0
	for i := first; i < len(text); {
		c := text[i]
		if c >= 0x20 && c < 0x7f || c == '\n' || c == '\r' || c == '\t' {
			b.WriteByte(c)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		switch importClass(r) {
		case keepRune:
			b.WriteString(text[i : i+size])
		case spaceRune:
			b.WriteByte(' ')
			n++
		default:
			n++
		}
		i += size
	}
	rep.addN(RepairControlChars, lineAt(text, first), "", n)
	return b.String()
}

// lineAt returns the 1-based number of the line that holds offset pos.
func lineAt(text string, pos int) int {
	line := 1
	for i := 0; i < pos && i < len(text); i++ {
		switch text[i] {
		case '\n':
			line++
		case '\r':
			if i+1 >= len(text) || text[i+1] != '\n' {
				line++
			}
		}
	}
	return line
}

// sniffVersion returns HEAD.GEDC.VERS, read loosely from the start of the
// text before any line is parsed, so that a GEDCOM 7 file is recognised as
// such even where its syntax differs.
func sniffVersion(text string) string {
	const window = 64 << 10
	if len(text) > window {
		text = text[:window]
	}
	inGedc := false
	records := 0
	for len(text) > 0 {
		var line string
		if end := strings.IndexAny(text, "\r\n"); end < 0 {
			line, text = text, ""
		} else {
			line, text = text[:end], text[end+1:]
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "0":
			records++
			if records > 1 {
				return ""
			}
			inGedc = false
		case "1":
			inGedc = strings.EqualFold(f[1], "GEDC")
		case "2":
			if inGedc && len(f) >= 3 && strings.EqualFold(f[1], "VERS") {
				return f[2]
			}
		}
	}
	return ""
}

// isGedcom7 reports whether a version string names GEDCOM 7 or later.
func isGedcom7(v string) bool {
	v = strings.TrimLeft(v, "vV")
	major := 0
	i := 0
	for ; i < len(v) && i < 4 && v[i] >= '0' && v[i] <= '9'; i++ {
		major = major*10 + int(v[i]-'0')
	}
	return i > 0 && major >= 7
}

type importer struct {
	lim   Limits
	rep   *repairLog
	lines int
	err   error
	// createdHead: the file had no HEAD, so its CHAR line is new too.
	createdHead bool
}

// looseLine is a line as scanLoose reads it.
type looseLine struct {
	level            int
	xref, tag, value string
	delim            bool
	leading          bool // white space before the level number
	spacing          bool // tabs, several spaces, leading zeros
	recordStart      bool // starts like "0 @": the first line of a record
}

func isWS(c byte) bool { return c == ' ' || c == '\t' }

// tagLike reports whether a word after a level number is a tag rather than
// a word of running text: it starts with a capital letter or an underscore,
// and has no lower-case letters unless it is a custom tag (underscore).
// "2 CONT", "1 _UID" and "1 _Custom" are lines; "2 sons were born" and
// "1946 in Budapest" are text.
func tagLike(tag string) bool {
	if tag == "" || len(tag) > maxTagLen {
		return false
	}
	if tag[0] == '_' {
		return true
	}
	if tag[0] < 'A' || tag[0] > 'Z' {
		return false
	}
	for i := 1; i < len(tag); i++ {
		if tag[i] >= 'a' && tag[i] <= 'z' {
			return false
		}
	}
	return true
}

// scanLoose reads a line the tolerant way. ok is false when the line does
// not have the shape "level [xref] tag [value]".
func scanLoose(s string) (ll looseLine, ok bool) {
	i := 0
	for i < len(s) && isWS(s[i]) {
		i++
	}
	ll.leading = i > 0
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	nd := i - start
	if nd == 0 || nd > 3 {
		return ll, false
	}
	for k := start; k < i; k++ {
		ll.level = ll.level*10 + int(s[k]-'0')
	}
	if ll.level > 99 {
		return ll, false
	}
	if nd > 1 && s[start] == '0' {
		ll.spacing = true
	}
	j := i
	for j < len(s) && isWS(s[j]) {
		j++
	}
	if j == i || j == len(s) {
		return ll, false
	}
	if j-i != 1 || s[i] != ' ' {
		ll.spacing = true
	}
	i = j
	if s[i] == '@' {
		ll.recordStart = ll.level == 0
		k := strings.IndexByte(s[i+1:], '@')
		if k <= 0 {
			return ll, false
		}
		ll.xref = s[i+1 : i+1+k]
		if strings.ContainsAny(ll.xref, " \t") {
			return ll, false
		}
		i += k + 2
		j = i
		for j < len(s) && isWS(s[j]) {
			j++
		}
		if j == i || j == len(s) {
			return ll, false
		}
		if j-i != 1 || s[i] != ' ' {
			ll.spacing = true
		}
		i = j
	}
	j = i
	for j < len(s) && isTagByte(s[j]) {
		j++
	}
	ll.tag = s[i:j]
	if ll.xref != "" && ll.level == 0 {
		// "0 @I1@ indi" can hardly be running text.
		if !ValidTag(ll.tag) {
			return ll, false
		}
	} else if !tagLike(ll.tag) {
		return ll, false
	}
	if j == len(s) {
		return ll, true
	}
	if !isWS(s[j]) {
		return ll, false
	}
	if s[j] == '\t' {
		ll.spacing = true
	}
	ll.delim = true
	ll.value = s[j+1:]
	return ll, true
}

// knownTags are the tags of GEDCOM 5.5.1 (and BLOB of 5.5). They matter in
// one place only: telling a line from running text that happens to start
// with a number and a word in capitals, see isProse.
var knownTags = func() map[string]bool {
	m := map[string]bool{}
	for _, t := range strings.Fields(`
		ABBR ADDR ADR1 ADR2 ADR3 ADOP AFN AGE AGNC ALIA ANCE ANCI ANUL ASSO AUTH
		BAPL BAPM BARM BASM BIRT BLES BLOB BURI CALN CAST CAUS CENS CHAN CHAR CHIL
		CHR CHRA CITY CONC CONF CONL CONT COPR CORP CREM CTRY DATA DATE DEAT DESC
		DESI DEST DIV DIVF DSCR EDUC EMAI EMAIL EMIG ENDL ENGA EVEN FACT FAM FAMC
		FAMF FAMS FAX FCOM FILE FONE FORM GEDC GIVN GRAD HEAD HUSB IDNO IMMI INDI
		LANG LATI LEGA LONG MAP MARB MARC MARL MARR MARS MEDI NAME NATI NATU NCHI
		NICK NMR NOTE NPFX NSFX OBJE OCCU ORDI ORDN PAGE PEDI PHON PLAC POST PROB
		PROP PUBL QUAY REFN RELA RELI REPO RESI RESN RETI RFN RIN ROLE ROMN SEX
		SLGC SLGS SOUR SPFX SSN STAE STAT SUBM SUBN SURN TEMP TEXT TIME TITL TRLR
		TYPE VERS WIFE WILL WWW`) {
		m[t] = true
	}
	return m
}()

// isProse reports whether a line that has the shape of a GEDCOM line is
// more likely a line of running text: "3 MAR 1900 he was born" or "2 SONS
// and 1 daughter" inside a note with raw line breaks. Such a line would
// otherwise become a structure of its own, with the first word of the
// sentence as its tag, and vanish from the note.
//
// A line is text when its tag is not one GEDCOM knows, is not a custom tag
// (underscore) either, and one of these holds:
//
//   - the line above it was running text, and its level number is higher
//     than that of the line the text belongs to (the NOTE), or
//   - it is more than one level below the line above it, has more words
//     after its first, and the line above has text for it to continue.
//
// Lines of level 0 are never text: they start a record, and taking one for
// text would glue two records together. Nor is a line at the level of the
// note or above it: "1 MILI Served 1914-1918" after a level 1 note with raw
// line breaks is the next fact of the person (older programs write their own
// events without an underscore), and its sub-lines belong to it, not to the
// note.
func (im *importer) isProse(ll looseLine, stack []frame, last *Node, lastText bool) bool {
	if ll.level == 0 || ll.xref != "" || ll.tag[0] == '_' || knownTags[ll.tag] {
		return false
	}
	if lastText {
		return ll.level > textOwnerLevel(stack)
	}
	if last.value == "" || ll.value == "" {
		return false
	}
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].written < ll.level {
			return ll.level > stack[i].written+1
		}
	}
	return false
}

// textOwnerLevel returns the level number, as the file wrote it, of the line
// that running text below the innermost open line belongs to: that line
// itself, or its parent when it is a CONC or CONT line (the text then
// continues the same value).
func textOwnerLevel(stack []frame) int {
	if len(stack) == 0 {
		return 0
	}
	top := stack[len(stack)-1]
	if (top.node.tag == tagCONC || top.node.tag == tagCONT) && top.node.parent != nil {
		for i := len(stack) - 2; i >= 0; i-- {
			if stack[i].node == top.node.parent {
				return stack[i].written
			}
		}
	}
	return top.written
}

// frame is an open line while scanning: the level the file gave it and the
// level it really has.
type frame struct {
	written int
	level   int
	node    *Node
}

type dupRecord struct {
	node *Node
	line int
}

// scan turns text into records, mending line-level damage.
func (im *importer) scan(text string) (recs []*Node, dups []dupRecord, err error) {
	var (
		stack     []frame
		last      *Node // the line above the current one
		lastLevel int
		lastText  bool // the line above was running text (no level and tag)
		lineNo    int
		sawCR     bool
		blanks    int // empty lines seen since the last line that was kept
		blankAt   int // line number of the first of them
		seen      = map[string]bool{}
	)
	for pos := 0; pos < len(text); {
		var line string
		if end := strings.IndexAny(text[pos:], "\r\n"); end < 0 {
			line = text[pos:]
			pos = len(text)
		} else {
			line = text[pos : pos+end]
			pos += end
			if text[pos] == '\r' {
				sawCR = true
				pos++
				if pos < len(text) && text[pos] == '\n' {
					pos++
				}
			} else {
				pos++
			}
		}
		lineNo++
		if len(line) > im.lim.MaxLineBytes {
			return nil, nil, &LimitError{Kind: LimitLineLength, Max: im.lim.MaxLineBytes, Line: lineNo}
		}
		if strings.Trim(line, " \t") == "" {
			// Dropped, unless running text follows: then it is an empty
			// line of that text (a paragraph break in a note).
			if blanks == 0 {
				blankAt = lineNo
			}
			blanks++
			continue
		}
		ll, ok := scanLoose(line)
		if ok && last != nil && im.isProse(ll, stack, last, lastText) {
			ok = false
		}
		if !ok && !ll.recordStart && len(stack) > 0 && stack[0].node.tag == TagTrailer && stack[0].node.xref == "" {
			// Text after the end of the file: the footer of a web page
			// the file was saved from, "</pre>". It belongs to nothing.
			im.rep.addN(RepairBlankLines, blankAt, "", blanks)
			blanks = 0
			im.rep.add(RepairTrailingText, lineNo, "")
			continue
		}
		if blanks > 0 && (ok || last == nil || ll.recordStart) {
			im.rep.addN(RepairBlankLines, blankAt, "", blanks)
			blanks = 0
		}
		if last == nil && (!ok || ll.level != 0 || ll.tag != TagHead && ll.xref == "") {
			// A GEDCOM file starts with "0 HEAD"; one that lost its
			// header starts with a record.
			return nil, nil, ErrNotGedcom
		}
		im.lines++
		if im.lines > im.lim.MaxLines {
			return nil, nil, &LimitError{Kind: LimitLines, Max: im.lim.MaxLines, Line: lineNo}
		}
		if !ok {
			if ll.recordStart {
				return nil, nil, &SyntaxError{Line: lineNo, Reason: "the first line of a record cannot be read"}
			}
			// Running text: continue the line above.
			parent, level := last, lastLevel+1
			if (last.tag == tagCONC || last.tag == tagCONT) && last.parent != nil {
				parent, level = last.parent, lastLevel
			}
			if level > im.lim.MaxDepth {
				return nil, nil, &LimitError{Kind: LimitDepth, Max: im.lim.MaxDepth, Line: lineNo}
			}
			im.lines += blanks
			if im.lines > im.lim.MaxLines {
				return nil, nil, &LimitError{Kind: LimitLines, Max: im.lim.MaxLines, Line: lineNo}
			}
			for ; blanks > 0; blanks-- {
				parent.children = append(parent.children, &Node{tag: tagCONT, parent: parent})
				im.rep.add(RepairNoLevel, blankAt, "")
			}
			n := &Node{tag: tagCONT, value: line, parent: parent}
			parent.children = append(parent.children, n)
			last, lastLevel, lastText = n, level, true
			im.rep.add(RepairNoLevel, lineNo, "")
			continue
		}
		lastText = false
		if ll.xref != "" && !ValidXref(ll.xref) {
			return nil, nil, &SyntaxError{Line: lineNo, Reason: "bad xref"}
		}
		for len(stack) > 0 && stack[len(stack)-1].written >= ll.level {
			stack = stack[:len(stack)-1]
		}
		level := 0
		var parent *Node
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			level, parent = top.level+1, top.node
			if ll.level > top.written+1 {
				im.rep.add(RepairLevelJump, lineNo, "")
			}
		}
		if level > im.lim.MaxDepth {
			return nil, nil, &LimitError{Kind: LimitDepth, Max: im.lim.MaxDepth, Line: lineNo}
		}
		n := &Node{xref: ll.xref, tag: ll.tag, value: ll.value, delim: ll.delim && ll.value == "", parent: parent}
		if parent == nil {
			if len(recs) >= im.lim.MaxRecords {
				return nil, nil, &LimitError{Kind: LimitRecords, Max: im.lim.MaxRecords, Line: lineNo}
			}
			recs = append(recs, n)
			if n.xref != "" {
				if seen[n.xref] {
					dups = append(dups, dupRecord{n, lineNo})
				} else {
					seen[n.xref] = true
				}
			}
		} else {
			parent.children = append(parent.children, n)
		}
		stack = append(stack, frame{written: ll.level, level: level, node: n})
		last, lastLevel = n, level
		if ll.leading {
			im.rep.add(RepairLeadingSpace, lineNo, "")
		}
		if ll.spacing {
			im.rep.add(RepairSpacing, lineNo, "")
		}
	}
	if last == nil {
		return nil, nil, ErrNotGedcom
	}
	im.rep.addN(RepairBlankLines, blankAt, "", blanks)
	if sawCR {
		im.rep.add(RepairLineEndings, 0, "")
	}
	return recs, dups, nil
}

func newHead() *Node {
	head := &Node{tag: TagHead}
	gedc := head.Add(&Node{tag: "GEDC"})
	gedc.Add(&Node{tag: "VERS", value: "5.5.1"})
	gedc.Add(&Node{tag: "FORM", value: "LINEAGE-LINKED"})
	head.Add(&Node{tag: "CHAR", value: charsetUTF8})
	return head
}

// fixStructure makes HEAD the first record and TRLR the last, and makes
// HEAD.CHAR say UTF-8.
func (im *importer) fixStructure(recs []*Node) []*Node {
	var head, trlr *Node
	headAt, trlrAt, lastOther := -1, -1, -1
	extraHead, extraTrlr := 0, 0
	out := make([]*Node, 1, len(recs)+2)
	for i, r := range recs {
		switch {
		case r.tag == TagHead && r.xref == "":
			if head == nil {
				head, headAt = r, i
			} else {
				extraHead++
			}
		case r.tag == TagTrailer && r.xref == "":
			if trlr == nil {
				trlr, trlrAt = r, i
			} else {
				extraTrlr++
			}
		default:
			out = append(out, r)
			lastOther = i
		}
	}
	switch {
	case head == nil:
		head = newHead()
		im.createdHead = true
		im.rep.add(RepairMissingHead, 0, "")
	case headAt != 0:
		im.rep.add(RepairHeadMoved, 0, "")
	}
	im.rep.addN(RepairExtraHead, 0, "", extraHead)
	switch {
	case trlr == nil:
		trlr = &Node{tag: TagTrailer}
		im.rep.add(RepairMissingTrailer, 0, "")
	case lastOther > trlrAt:
		im.rep.add(RepairAfterTrailer, 0, "")
	}
	im.rep.addN(RepairExtraTrailer, 0, "", extraTrlr)
	out[0] = head
	out = append(out, trlr)

	char := head.Child("CHAR")
	switch {
	case char == nil:
		pos := len(head.children)
		if g := head.Child("GEDC"); g != nil {
			pos = head.Index(g) + 1
		}
		head.Insert(pos, &Node{tag: "CHAR", value: charsetUTF8})
		im.rep.add(RepairHeadChar, 0, "")
	case char.value != charsetUTF8:
		old := char.value
		if len(old) > 40 {
			old = old[:runeOffset(old, 40)]
		}
		for _, c := range char.children {
			c.parent = nil
		}
		char.value, char.delim, char.children = charsetUTF8, false, nil
		if !im.createdHead {
			im.rep.add(RepairHeadChar, 0, old)
		}
	}
	return out
}

// renumber gives every record whose xref is already taken a new one.
func (im *importer) renumber(recs []*Node, dups []dupRecord) {
	if len(dups) == 0 {
		return
	}
	high := xrefNumbers(recs)
	used := make(map[string]bool, len(recs))
	for _, r := range recs {
		if r.xref != "" {
			used[r.xref] = true
		}
	}
	for _, d := range dups {
		old := d.node.xref
		prefix, _, ok := SplitXref(old)
		if !ok {
			prefix = "X"
		}
		if len(prefix) > 16 {
			prefix = prefix[:16]
		}
		var fresh string
		for {
			high[prefix]++
			fresh = prefix + strconv.Itoa(high[prefix])
			if !used[fresh] {
				break
			}
		}
		used[fresh] = true
		d.node.xref = fresh
		im.rep.add(RepairDuplicateXref, d.line, "@"+old+"@ -> @"+fresh+"@")
	}
}

func isContinuation(n *Node) bool {
	return (n.tag == tagCONC || n.tag == tagCONT) && n.parent != nil
}

// joinMarks finishes the composition of letters (NFC) where a CONC line
// stands in the way: a program that writes decomposed text and wraps it
// between a letter and its accent leaves the accent at the start of the
// CONC line. The text as a whole is "o" + accent there, but no line holds
// both, so composing the lines one by one leaves it decomposed. The accents
// are moved up to their letter, which then composes.
func (im *importer) joinMarks(n *Node) {
	prev := n // the line whose text a CONC child continues
	for _, c := range n.children {
		if !isContinuation(c) {
			continue
		}
		if c.tag == tagCONC && len(c.value) > 1 && c.value[0] >= 0xCC && prev.value != "" {
			// 0xCC: the first byte of U+0300, the lowest character that
			// composes with the one before it.
			k := norm.NFC.FirstBoundaryInString(c.value)
			if k < 0 {
				k = len(c.value)
			}
			if k > 0 {
				joined := norm.NFC.String(prev.value + c.value[:k])
				if joined != prev.value+c.value[:k] {
					prev.value = joined
					c.value = c.value[k:]
					if !im.rep.has(RepairUnicodeForm) {
						im.rep.add(RepairUnicodeForm, 0, "")
					}
				}
			}
		}
		prev = c
	}
	for _, c := range n.children {
		im.joinMarks(c)
	}
}

// wrap splits every line below and including n that is longer than
// MaxLineLen, adding CONC lines so that Text() of the line stays the same.
func (im *importer) wrap(n *Node, level int) {
	if !isContinuation(n) {
		if extra := im.wrapValue(n, level, level+1); extra != nil {
			for _, e := range extra {
				e.parent = n
			}
			n.children = append(extra, n.children...)
		}
	}
	long := false
	for _, c := range n.children {
		if isContinuation(c) && lineLen(level+1, c)+1 > MaxLineLen {
			long = true
			break
		}
	}
	if long {
		out := make([]*Node, 0, len(n.children)+4)
		for _, c := range n.children {
			out = append(out, c)
			if isContinuation(c) {
				for _, e := range im.wrapValue(c, level+1, level+1) {
					e.parent = n
					out = append(out, e)
				}
			}
		}
		n.children = out
	}
	for _, c := range n.children {
		im.wrap(c, level+1)
	}
}

// wrapValue shortens the value of n if its line is too long and returns the
// CONC lines that carry the rest; contLevel is the level those will have.
func (im *importer) wrapValue(n *Node, level, contLevel int) []*Node {
	total := lineLen(level, n)
	if total+1 <= MaxLineLen {
		return nil
	}
	if contLevel > im.lim.MaxDepth && im.err == nil {
		im.err = &LimitError{Kind: LimitDepth, Max: im.lim.MaxDepth}
	}
	value := n.value
	budget := wrapLen - (total - len(value))
	if budget < 16 {
		budget = 16
	}
	cut := splitPoint(value, budget)
	n.value = value[:cut]
	value = value[cut:]
	contBudget := wrapLen - (digits(contLevel) + 1 + len(tagCONC) + 1)
	var extra []*Node
	for value != "" {
		cut = splitPoint(value, contBudget)
		extra = append(extra, &Node{tag: tagCONC, value: value[:cut]})
		value = value[cut:]
	}
	im.rep.add(RepairLongLines, 0, "")
	return extra
}
