package gedcom

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Field says how a piece of text is stored on a line.
type Field struct {
	// Multiline keeps line breaks; they are written as CONT lines. Only
	// notes are multi-line. In every other field a line break becomes a
	// space.
	Multiline bool
	// MaxRunes caps the length in Unicode code points; longer text is cut.
	// 0 means the default: 248 for a single line, 32,768 for multi-line.
	MaxRunes int
}

// Ready-made fields. The API layer should reject over-long input with a
// message before it gets here; these caps are the last line of defence.
var (
	// FieldLine is a short single-line value (dates, types, titles).
	FieldLine = Field{MaxRunes: 248}
	// FieldName is one part of a personal name: given names or surname.
	FieldName = Field{MaxRunes: 120}
	// FieldPlace is a place name.
	FieldPlace = Field{MaxRunes: 120}
	// FieldNote is free text with line breaks.
	FieldNote = Field{Multiline: true, MaxRunes: 32768}
)

const (
	defaultLineRunes = 248
	defaultNoteRunes = 32768
)

// Clean returns text in the one form that is ever written to a line. It is
// the first half of the value encoder; SetText does the second half
// (escaping "@" and wrapping with CONC and CONT).
//
//   - Bytes that are not UTF-8 become U+FFFD.
//   - CR LF, CR, NEL, U+2028, U+2029, vertical tab and form feed count as a
//     line break. A multi-line field keeps line breaks as "\n"; in any other
//     field each becomes a space.
//   - Tabs become spaces. All other control characters (C0, DEL, C1), byte
//     order marks, non-characters and the bidirectional override, embedding
//     and isolate characters are removed.
//   - The text is put into Unicode composed form (NFC).
//   - A single-line field loses leading and trailing spaces. A multi-line
//     field loses trailing spaces on every line and line breaks at the end.
//   - Text longer than f.MaxRunes is cut at a code point.
//
// Clean is idempotent: Clean(Clean(s, f), f) == Clean(s, f).
func Clean(text string, f Field) string {
	max := f.MaxRunes
	if max <= 0 {
		max = defaultLineRunes
		if f.Multiline {
			max = defaultNoteRunes
		}
	}
	s := text
	if needsScrub(s, f.Multiline) {
		s = scrub(s, f.Multiline)
	}
	if !norm.NFC.IsNormalString(s) {
		s = norm.NFC.String(s)
	}
	s = trimField(s, f.Multiline)
	if len(s) > max { // fewer bytes than the cap means fewer runes too
		if cut := runeOffset(s, max); cut < len(s) {
			s = trimField(s[:cut], f.Multiline)
		}
	}
	return s
}

// runeOffset returns the byte offset of the n-th rune of s, or len(s) when s
// has no more than n runes.
func runeOffset(s string, n int) int {
	i := 0
	for ; n > 0 && i < len(s); n-- {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return i
}

func needsScrub(s string, multiline bool) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			// Non-ASCII: let scrub look at the runes.
			return true
		}
		if c < 0x20 || c == 0x7f {
			if c == '\n' && multiline {
				continue
			}
			return true
		}
	}
	return false
}

// runeClass sorts a rune into: keep, drop, turn into a space, line break.
type runeClass uint8

const (
	keepRune runeClass = iota
	dropRune
	spaceRune
	breakRune
)

func classify(r rune) runeClass {
	switch {
	case r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == 0x85 || r == 0x2028 || r == 0x2029:
		return breakRune
	case r == '\t':
		return spaceRune
	case r < 0x20 || r >= 0x7f && r <= 0x9f:
		return dropRune
	case r < 0x2000:
		return keepRune
	case r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069:
		return dropRune // bidirectional embedding, override, isolate
	case r == 0xfeff || r >= 0xfdd0 && r <= 0xfdef || r&0xfffe == 0xfffe:
		return dropRune // byte order mark, non-characters
	}
	return keepRune
}

func scrub(s string, multiline bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			b.WriteRune(utf8.RuneError)
			i++
			continue
		}
		switch classify(r) {
		case keepRune:
			b.WriteString(s[i : i+size])
		case spaceRune:
			b.WriteByte(' ')
		case breakRune:
			if r == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				break // CR LF: the LF that follows is the line break
			}
			if multiline {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		}
		i += size
	}
	return b.String()
}

func trimField(s string, multiline bool) string {
	if !multiline {
		return strings.Trim(s, " ")
	}
	if strings.Contains(s, " \n") {
		lines := strings.Split(s, "\n")
		for i, l := range lines {
			lines[i] = strings.TrimRight(l, " ")
		}
		s = strings.Join(lines, "\n")
	}
	return strings.TrimRight(s, " \n")
}

// unescape turns the escaped form of a value back into text.
func unescape(s string) string {
	if !strings.Contains(s, "@@") {
		return s
	}
	return strings.ReplaceAll(s, "@@", "@")
}

type contPiece struct{ tag, value string }

// encodeText turns clean text into the value of a line and its continuation
// lines. firstBudget is the room in bytes for the value on the line itself,
// contBudget the room on a CONC or CONT line.
//
// Every "@" is doubled. A "\n" starts a CONT line. A piece that does not fit
// is continued on CONC lines; see splitPoint for where it is cut. Joining
// the pieces again (Node.Text) gives back the text exactly.
func encodeText(clean string, firstBudget, contBudget int) (first string, rest []contPiece) {
	if clean == "" {
		return "", nil
	}
	if firstBudget < 16 {
		firstBudget = 16
	}
	if contBudget < 16 {
		contBudget = 16
	}
	escaped := clean
	if strings.Contains(clean, "@") {
		escaped = strings.ReplaceAll(clean, "@", "@@")
	}
	for lineNo, line := range strings.Split(escaped, "\n") {
		budget, tag := contBudget, tagCONT
		if lineNo == 0 {
			budget = firstBudget
		}
		for pieceNo := 0; ; pieceNo++ {
			cut := splitPoint(line, budget)
			piece := line[:cut]
			line = line[cut:]
			if lineNo == 0 && pieceNo == 0 {
				first = piece
			} else {
				rest = append(rest, contPiece{tag, piece})
			}
			if line == "" {
				break
			}
			budget, tag = contBudget, tagCONC
		}
	}
	return first, rest
}

// splitPoint returns where to cut s so that the first part is at most max
// bytes: len(s) when it fits, else an offset in (0, max].
//
// The cut is always between code points and never inside an "@@" pair. It
// prefers a place in the middle of a word: other programs may trim spaces
// at the ends of lines, so a piece should neither end nor begin with one,
// and a combining mark stays with its letter. If the last half of the
// allowed stretch has no such place (a very long run of spaces), it cuts at
// the limit; Node.Text still rejoins such pieces exactly.
func splitPoint(s string, max int) int {
	if len(s) <= max {
		return len(s)
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	limit := cut
	for c := limit; c > max/2; {
		if goodCut(s, c) {
			return c
		}
		c--
		for c > 0 && !utf8.RuneStart(s[c]) {
			c--
		}
	}
	// No good place: cut at the limit, but not through an "@@" pair.
	if limit > 0 && s[limit-1] == '@' && s[limit] == '@' {
		run := 0
		for i := limit - 1; i >= 0 && s[i] == '@'; i-- {
			run++
		}
		if run%2 == 1 && limit > 1 {
			limit--
		}
	}
	if limit <= 0 {
		// Cannot happen for max >= 4; never return an empty piece.
		_, size := utf8.DecodeRuneInString(s)
		return size
	}
	return limit
}

func goodCut(s string, c int) bool {
	if c <= 0 || c >= len(s) {
		return false
	}
	before, after := s[c-1], s[c]
	if before == ' ' || before == '\t' || after == ' ' || after == '\t' {
		return false
	}
	if before == '@' && after == '@' {
		return false
	}
	if after >= 0x80 {
		r, _ := utf8.DecodeRuneInString(s[c:])
		if unicode.Is(unicode.M, r) || r == 0x200d {
			return false
		}
	}
	return true
}
