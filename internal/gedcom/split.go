package gedcom

import (
	"unicode/utf8"
)

// Characters cut in two by a line wrap.
//
// A program that wraps long lines by counting bytes can put its cut in the
// middle of a character: the first byte of "ő" (C5 91 in UTF-8) ends one
// line and the second byte starts the CONC line that continues it. In ANSEL
// the same happens between a diacritic and the letter it belongs to. Decoded
// line by line the two halves are rubbish; a CONC line continues the text of
// the line above without anything in between, so moving the first half down
// to its second half changes nothing about the text and makes it readable.

// splitTail says how many bytes at the end of a line are the beginning of a
// character that is not complete, 0 when the line ends in a whole one.
type splitTail func(line []byte) int

// splitJoins says whether tail (the unfinished end of a line) and the value
// of the CONC line after it make a character together.
type splitJoins func(tail, value []byte) bool

// utf8Tail finds a UTF-8 lead byte, with fewer continuation bytes behind it
// than it announces, at the end of a line.
func utf8Tail(line []byte) int {
	for k := 1; k <= 3 && k <= len(line); k++ {
		c := line[len(line)-k]
		if c&0xC0 == 0x80 {
			continue // a continuation byte: look further left for its lead
		}
		need := 0
		switch {
		case c >= 0xC2 && c <= 0xDF:
			need = 2
		case c >= 0xE0 && c <= 0xEF:
			need = 3
		case c >= 0xF0 && c <= 0xF4:
			need = 4
		}
		if need > k {
			return k
		}
		return 0
	}
	return 0
}

// utf8Joins: the continuation bytes the tail lacks are the first bytes of
// the value, and the whole is a well-formed character.
func utf8Joins(tail, value []byte) bool {
	var buf [utf8.UTFMax]byte
	n := copy(buf[:], tail)
	n += copy(buf[n:], value)
	r, size := utf8.DecodeRune(buf[:n])
	return size > len(tail) && r != utf8.RuneError
}

// anselTail counts the diacritics at the end of a line: in ANSEL they stand
// before their letter, so at the end of a line they have none.
func anselTail(line []byte) int {
	k := 0
	for k < len(line) && anselCombiningTab[line[len(line)-1-k]] != 0 {
		k++
	}
	return k
}

// anselJoins: the value starts with something a diacritic can sit on.
func anselJoins(_, value []byte) bool {
	c := value[0]
	return c >= 0x21 && c < 0x7f || anselSpacingTab[c] != 0 || anselCombiningTab[c] != 0
}

// concValue returns where the value of a CONC line starts, counted from the
// start of the line, or -1 when the line is not a CONC line with a value.
// It reads as tolerantly as the importer does: indented, with tabs or
// several spaces between level and tag.
func concValue(line []byte) int {
	i := 0
	for i < len(line) && isWS(line[i]) {
		i++
	}
	start := i
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i == start || i-start > 3 {
		return -1
	}
	j := i
	for j < len(line) && isWS(line[j]) {
		j++
	}
	if j == i || len(line)-j < len(tagCONC)+2 || string(line[j:j+len(tagCONC)]) != tagCONC || !isWS(line[j+len(tagCONC)]) {
		return -1
	}
	return j + len(tagCONC) + 1
}

// mendSplitChars moves the unfinished character at the end of a line to the
// start of the CONC line that follows it, wherever the two halves fit. It
// returns raw itself when there is nothing to mend; otherwise a copy, the
// number of characters put back together and the line number of the first.
func mendSplitChars(raw []byte, tail splitTail, joins splitJoins) (out []byte, n, firstLine int) {
	out = raw
	copied := false
	lineNo := 0
	for pos := 0; pos < len(raw); {
		end := pos
		for end < len(raw) && raw[end] != '\n' && raw[end] != '\r' {
			end++
		}
		next := end
		if next < len(raw) {
			if raw[next] == '\r' && next+1 < len(raw) && raw[next+1] == '\n' {
				next++
			}
			next++
		}
		lineNo++
		line := raw[pos:end]
		k := 0
		if len(line) > 0 && line[len(line)-1] >= 0x80 && next < len(raw) {
			k = tail(line)
		}
		if k == 0 {
			if copied {
				out = append(out, raw[pos:next]...)
			}
			pos = next
			continue
		}
		// The line after this one.
		nend := next
		for nend < len(raw) && raw[nend] != '\n' && raw[nend] != '\r' {
			nend++
		}
		following := raw[next:nend]
		v := concValue(following)
		if v < 0 || v >= len(following) || !joins(line[len(line)-k:], following[v:]) {
			if copied {
				out = append(out, raw[pos:next]...)
			}
			pos = next
			continue
		}
		if !copied {
			out = make([]byte, 0, len(raw))
			out = append(out, raw[:pos]...)
			copied = true
			firstLine = lineNo
		}
		n++
		// This line without its tail, its line end, the start of the CONC
		// line up to its value, then the tail.
		out = append(out, line[:len(line)-k]...)
		out = append(out, raw[end:next]...)
		out = append(out, following[:v]...)
		out = append(out, line[len(line)-k:]...)
		// Go on behind what was copied of the CONC line. What is left of
		// it is the next line of the loop, as it is for the line count.
		pos = next + v
	}
	return out, n, firstLine
}
