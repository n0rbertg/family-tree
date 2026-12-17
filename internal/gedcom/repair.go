package gedcom

import (
	"fmt"
	"strings"
)

// RepairCode identifies one kind of change Import made to a file. The codes
// are stable: the user interface keys its own (Hungarian and English) wording
// on them and uses Repair.String only as a fallback.
type RepairCode string

// What Import can change. The first group is ordinary conversion (Info is
// true); the second group is damage that was mended.
const (
	// RepairCharset: the text was converted to UTF-8. Detail names the
	// character set it was in, e.g. "ANSEL" or "Windows-1250".
	RepairCharset RepairCode = "charset"
	// RepairBOM: a byte order mark was removed.
	RepairBOM RepairCode = "bom"
	// RepairLineEndings: CR LF or CR line ends became LF.
	RepairLineEndings RepairCode = "line-endings"
	// RepairUnicodeForm: decomposed letters (o + combining double acute)
	// were composed (ő).
	RepairUnicodeForm RepairCode = "unicode-form"
	// RepairHeadChar: HEAD.CHAR now says UTF-8. Detail is what it said.
	RepairHeadChar RepairCode = "head-char"
	// RepairLongLines: lines longer than 255 bytes were wrapped with CONC.
	RepairLongLines RepairCode = "long-lines"

	// RepairCharsetMismatch: the header named one character set but the
	// text is in another. Detail is "declared -> used".
	RepairCharsetMismatch RepairCode = "charset-mismatch"
	// RepairInvalidBytes: bytes that mean nothing in the file's character
	// set were replaced by U+FFFD.
	RepairInvalidBytes RepairCode = "invalid-bytes"
	// RepairSplitChars: characters that a line wrap had cut in two (one
	// half at the end of a line, the other at the start of its CONC line)
	// were put back together. Nothing is lost by it.
	RepairSplitChars RepairCode = "split-chars"
	// RepairControlChars: control characters inside lines were removed.
	RepairControlChars RepairCode = "control-chars"
	// RepairLeadingSpace: lines were indented.
	RepairLeadingSpace RepairCode = "leading-space"
	// RepairBlankLines: empty lines were dropped.
	RepairBlankLines RepairCode = "blank-lines"
	// RepairSpacing: tabs or several spaces between the parts of a line, or
	// level numbers with leading zeros.
	RepairSpacing RepairCode = "spacing"
	// RepairNoLevel: a line without level number and tag (a note with raw
	// line breaks) became a CONT line of the line above it.
	RepairNoLevel RepairCode = "no-level"
	// RepairLevelJump: a line was more than one level below the line above
	// it and was moved up.
	RepairLevelJump RepairCode = "level-jump"
	// RepairDuplicateXref: a second record with an xref already in use got
	// a new one. Detail is "@old@ -> @new@". Pointers are left alone: they
	// refer to the first record.
	RepairDuplicateXref RepairCode = "duplicate-xref"
	// RepairMissingHead: the file had no HEAD record; a minimal one was added.
	RepairMissingHead RepairCode = "missing-head"
	// RepairHeadMoved: HEAD was not the first record.
	RepairHeadMoved RepairCode = "head-moved"
	// RepairExtraHead: further HEAD records were dropped.
	RepairExtraHead RepairCode = "extra-head"
	// RepairMissingTrailer: the file did not end with TRLR.
	RepairMissingTrailer RepairCode = "missing-trailer"
	// RepairAfterTrailer: records followed TRLR; they were kept and TRLR
	// moved to the end.
	RepairAfterTrailer RepairCode = "after-trailer"
	// RepairExtraTrailer: further TRLR records were dropped.
	RepairExtraTrailer RepairCode = "extra-trailer"
	// RepairTrailingText: lines after TRLR that are not GEDCOM lines (the
	// footer of a web page the file was saved from, "</pre>") were dropped.
	RepairTrailingText RepairCode = "trailing-text"
)

// Repair is one kind of change Import made, with how often it was needed.
type Repair struct {
	Code   RepairCode `json:"code"`
	Line   int        `json:"line,omitempty"`   // first source line concerned (1-based), 0 if none
	Count  int        `json:"count"`            // how many times
	Detail string     `json:"detail,omitempty"` // see the codes
	Info   bool       `json:"info,omitempty"`   // ordinary conversion, not damage
}

// String describes the repair in plain English.
func (r Repair) String() string {
	var s string
	n := r.Count
	switch r.Code {
	case RepairCharset:
		s = fmt.Sprintf("The text was converted from %s to UTF-8.", r.Detail)
	case RepairBOM:
		s = "A byte order mark at the start of the file was removed."
	case RepairLineEndings:
		s = "Line endings were converted to LF."
	case RepairUnicodeForm:
		s = "Accented letters stored as letter plus separate accent were joined."
	case RepairHeadChar:
		s = fmt.Sprintf("The header now names UTF-8 as character set (it said %q).", r.Detail)
	case RepairLongLines:
		s = fmt.Sprintf("%s longer than 255 bytes %s wrapped.", plural(n, "line"), wasWere(n))
	case RepairCharsetMismatch:
		s = fmt.Sprintf("The header and the text disagree about the character set (%s).", r.Detail)
	case RepairInvalidBytes:
		s = fmt.Sprintf("%s that %s not valid in the file's character set %s replaced by a placeholder.",
			plural(n, "byte"), isAre(n), wasWere(n))
	case RepairSplitChars:
		s = fmt.Sprintf("%s cut in two by a line break %s put back together.", plural(n, "character"), wasWere(n))
	case RepairTrailingText:
		s = fmt.Sprintf("%s of text after the end of the file %s dropped.", plural(n, "line"), wasWere(n))
	case RepairControlChars:
		s = fmt.Sprintf("%s %s removed.", plural(n, "control character"), wasWere(n))
	case RepairLeadingSpace:
		s = fmt.Sprintf("%s started with spaces, which were removed.", plural(n, "line"))
	case RepairBlankLines:
		s = fmt.Sprintf("%s %s dropped.", plural(n, "empty line"), wasWere(n))
	case RepairSpacing:
		s = fmt.Sprintf("%s had irregular spacing, which was tidied.", plural(n, "line"))
	case RepairNoLevel:
		s = fmt.Sprintf("%s without a level number %s kept as continuation text of the line above.",
			plural(n, "line"), wasWere(n))
	case RepairLevelJump:
		s = fmt.Sprintf("%s skipped a level and %s moved up.", plural(n, "line"), wasWere(n))
	case RepairDuplicateXref:
		if r.Detail == detailMore {
			s = fmt.Sprintf("%s with an identifier already in use got a new one.", plural(n, "more record"))
		} else {
			s = fmt.Sprintf("A second record used an identifier already in use and got a new one (%s).", r.Detail)
		}
	case RepairMissingHead:
		s = "The file had no header record; one was added."
	case RepairHeadMoved:
		s = "The header record was not at the start and was moved there."
	case RepairExtraHead:
		s = fmt.Sprintf("%s %s dropped.", plural(n, "extra header record"), wasWere(n))
	case RepairMissingTrailer:
		s = "The file did not end with a trailer record; one was added."
	case RepairAfterTrailer:
		s = "Records after the trailer record were kept."
	case RepairExtraTrailer:
		s = fmt.Sprintf("%s %s dropped.", plural(n, "extra trailer record"), wasWere(n))
	default:
		s = string(r.Code)
		if r.Detail != "" {
			s += " (" + r.Detail + ")"
		}
	}
	if r.Line > 0 {
		s += fmt.Sprintf(" First at line %d.", r.Line)
	}
	return s
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func wasWere(n int) string {
	if n == 1 {
		return "was"
	}
	return "were"
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func isInfo(c RepairCode) bool {
	switch c {
	case RepairCharset, RepairBOM, RepairLineEndings, RepairUnicodeForm, RepairHeadChar, RepairLongLines:
		return true
	}
	return false
}

// HasDamage reports whether any of the repairs is more than ordinary
// conversion, i.e. whether the file was damaged or irregular.
func HasDamage(repairs []Repair) bool {
	for _, r := range repairs {
		if !r.Info {
			return true
		}
	}
	return false
}

const (
	// maxDetails is how many repairs with their own Detail are listed per
	// code; the rest are counted in one entry with Detail detailMore.
	maxDetails = 20
	detailMore = "..."
)

// repairLog collects repairs, one entry per code and detail, in the order
// they first happened.
type repairLog struct {
	list    []Repair
	index   map[string]int
	details map[RepairCode]int
}

// has reports whether a repair with this code and no detail is listed.
func (l *repairLog) has(code RepairCode) bool {
	_, ok := l.index[string(code)+"\x00"]
	return ok
}

func (l *repairLog) add(code RepairCode, line int, detail string) {
	l.addN(code, line, detail, 1)
}

func (l *repairLog) addN(code RepairCode, line int, detail string, n int) {
	if n <= 0 {
		return
	}
	if l.index == nil {
		l.index = map[string]int{}
		l.details = map[RepairCode]int{}
	}
	key := string(code) + "\x00" + detail
	i, ok := l.index[key]
	if !ok && detail != "" && l.details[code] >= maxDetails {
		detail, line = detailMore, 0
		key = string(code) + "\x00" + detail
		i, ok = l.index[key]
	}
	if !ok {
		if detail != "" {
			l.details[code]++
		}
		l.index[key] = len(l.list)
		l.list = append(l.list, Repair{Code: code, Line: line, Count: n, Detail: detail, Info: isInfo(code)})
		return
	}
	l.list[i].Count += n
}

// Summary joins the repairs into one line per repair.
func Summary(repairs []Repair) string {
	var b strings.Builder
	for _, r := range repairs {
		b.WriteString(r.String())
		b.WriteByte('\n')
	}
	return b.String()
}
