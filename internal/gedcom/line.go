package gedcom

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Syntax of one canonical line, without its terminator:
//
//	level SP [ "@" xref "@" SP ] tag [ SP value ]
//
// level is a decimal number without leading zeros, SP is exactly one space,
// tag is 1 to 31 ASCII letters, digits and underscores, and the value runs to
// the end of the line (it may begin or end with spaces and may be empty).
// parseLine and appendLine are exact inverses for every line parseLine
// accepts; FuzzParse checks that.

const (
	// MaxLineLen is the longest line, in bytes and counting the line
	// terminator, that GEDCOM 5.5.1 allows (the standard says 255
	// characters; counting bytes is the strictest reading). Every line of a
	// document returned by Import and every line written through SetText is
	// within it, and Parse refuses a line that is not.
	MaxLineLen = 255

	// wrapLen is where the encoder and Import wrap: bytes of one line
	// without its terminator. The margin below MaxLineLen leaves room for a
	// CR LF terminator and a three-digit level.
	wrapLen = 248

	maxTagLen  = 31
	maxXrefLen = 64

	tagCONC = "CONC"
	tagCONT = "CONT"
)

func isTagByte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'
}

// ValidTag reports whether s can be the tag of a line: 1 to 31 ASCII
// letters, digits and underscores.
func ValidTag(s string) bool {
	if s == "" || len(s) > maxTagLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isTagByte(s[i]) {
			return false
		}
	}
	return true
}

// ValidXref reports whether s (without the @ signs) can identify a record:
// 1 to 64 bytes without "@", white space or control characters, not starting
// with "#" (which marks an escape such as @#DJULIAN@). Outside ASCII it must
// be text that Import would leave alone: composed (NFC) and free of the
// characters Clean removes. Xrefs made by this application are a letter
// prefix and a number, e.g. I12; imported files may use anything this
// function accepts.
func ValidXref(s string) bool {
	if s == "" || len(s) > maxXrefLen || s[0] == '#' {
		return false
	}
	ascii := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c == '@' || c == 0x7f {
			return false
		}
		if c >= 0x80 {
			ascii = false
		}
	}
	if ascii {
		return true
	}
	if !utf8.ValidString(s) || !norm.NFC.IsNormalString(s) {
		return false
	}
	for _, r := range s {
		if r == utf8.RuneError || unicode.IsSpace(r) || unicode.IsControl(r) ||
			classify(r) != keepRune || importClass(r) != keepRune {
			return false
		}
	}
	return true
}

// pointerTarget returns the xref a line value points to, or "" when the
// value is not exactly one pointer.
func pointerTarget(value string) string {
	if len(value) < 3 || value[0] != '@' || value[len(value)-1] != '@' {
		return ""
	}
	x := value[1 : len(value)-1]
	if !ValidXref(x) {
		return ""
	}
	return x
}

// hasLineControl reports whether s holds a byte that must never be inside a
// line: C0 controls other than tab, and DEL.
func hasLineControl(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 && c != '\t' || c == 0x7f {
			return true
		}
	}
	return false
}

// parseLine reads one canonical line. reason is "" on success.
func parseLine(s string) (level int, xref, tag, value string, delim bool, reason string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	switch {
	case i == 0:
		return 0, "", "", "", false, "the line does not start with a level number"
	case i > 2 || i == 2 && s[0] == '0':
		return 0, "", "", "", false, "bad level number"
	}
	level = int(s[0] - '0')
	if i == 2 {
		level = level*10 + int(s[1]-'0')
	}
	if i >= len(s) || s[i] != ' ' {
		return 0, "", "", "", false, "no single space after the level number"
	}
	i++
	if i < len(s) && s[i] == '@' {
		j := strings.IndexByte(s[i+1:], '@')
		if j < 0 {
			return 0, "", "", "", false, "xref without a closing @"
		}
		xref = s[i+1 : i+1+j]
		if !ValidXref(xref) {
			return 0, "", "", "", false, "bad xref"
		}
		i += j + 2
		if i >= len(s) || s[i] != ' ' {
			return 0, "", "", "", false, "no single space after the xref"
		}
		i++
	}
	j := i
	for j < len(s) && isTagByte(s[j]) {
		j++
	}
	tag = s[i:j]
	if tag == "" || len(tag) > maxTagLen {
		return 0, "", "", "", false, "missing or over-long tag"
	}
	if j == len(s) {
		return level, xref, tag, "", false, ""
	}
	if s[j] != ' ' {
		return 0, "", "", "", false, "bad character in the tag"
	}
	value = s[j+1:]
	if hasLineControl(value) {
		return 0, "", "", "", false, "control character in the value"
	}
	return level, xref, tag, value, true, ""
}

// appendLine writes the line of n at the given level, with its terminator.
func appendLine(buf []byte, level int, n *Node) []byte {
	buf = strconv.AppendInt(buf, int64(level), 10)
	buf = append(buf, ' ')
	if n.xref != "" {
		buf = append(buf, '@')
		buf = append(buf, n.xref...)
		buf = append(buf, '@', ' ')
	}
	buf = append(buf, n.tag...)
	if n.value != "" || n.delim {
		buf = append(buf, ' ')
		buf = append(buf, n.value...)
	}
	return append(buf, '\n')
}

// lineLen is the length in bytes of the line of n at the given level,
// without its terminator.
func lineLen(level int, n *Node) int {
	l := digits(level) + 1 + len(n.tag)
	if n.xref != "" {
		l += len(n.xref) + 3
	}
	if n.value != "" || n.delim {
		l += 1 + len(n.value)
	}
	return l
}

func digits(n int) int {
	d := 1
	for n >= 10 {
		n /= 10
		d++
	}
	return d
}
