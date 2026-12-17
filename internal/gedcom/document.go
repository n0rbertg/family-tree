package gedcom

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Tags of the two records every document has.
const (
	TagHead    = "HEAD"
	TagTrailer = "TRLR"
)

// Document is a whole GEDCOM file as an ordered list of records. The first
// record is always HEAD and the last always TRLR; records that define an xref
// are also reachable by it. A Document is not safe for concurrent use: the
// tree layer serializes access (or works on a Clone).
type Document struct {
	records []*Node
	byXref  map[string]*Node
}

// New returns the smallest valid document: a HEAD that announces GEDCOM
// 5.5.1 in UTF-8, and TRLR. Call RegenerateHead before saving to fill in the
// rest of the header.
func New() *Document {
	head := &Node{tag: TagHead}
	gedc := head.Add(&Node{tag: "GEDC"})
	gedc.Add(&Node{tag: "VERS", value: "5.5.1"})
	gedc.Add(&Node{tag: "FORM", value: "LINEAGE-LINKED"})
	head.Add(&Node{tag: "CHAR", value: "UTF-8"})
	return &Document{
		records: []*Node{head, {tag: TagTrailer}},
		byXref:  map[string]*Node{},
	}
}

// Parse reads a document in canonical form: what Import returns and what
// Serialize writes. Canonical means UTF-8 without a byte order mark, LF line
// ends (also after the last line), the line syntax described at the top of
// line.go, no line longer than MaxLineLen with its line end, no level that
// skips a generation, HEAD first, TRLR last and no xref defined twice.
// Anything else is an error; run foreign files through Import instead.
//
// For every b that Parse accepts, Serialize gives back exactly b.
func Parse(b []byte) (*Document, error) {
	return ParseWithLimits(b, DefaultLimits())
}

// ParseWithLimits is Parse with other limits than DefaultLimits.
func ParseWithLimits(b []byte, lim Limits) (*Document, error) {
	if len(b) > lim.MaxBytes {
		return nil, &LimitError{Kind: LimitFileSize, Max: lim.MaxBytes}
	}
	if !utf8.Valid(b) {
		return nil, &SyntaxError{Reason: "the text is not valid UTF-8"}
	}
	recs, err := parseLines(string(b), lim)
	if err != nil {
		return nil, err
	}
	return newDocument(recs)
}

// ParseRecord reads one record in canonical form, as written by Node.String:
// a level-0 line and the lines below it, each ending in LF.
func ParseRecord(s string) (*Node, error) {
	if !utf8.ValidString(s) {
		return nil, &SyntaxError{Reason: "the text is not valid UTF-8"}
	}
	recs, err := parseLines(s, DefaultLimits())
	if err != nil {
		return nil, err
	}
	if len(recs) != 1 {
		return nil, &SyntaxError{Reason: fmt.Sprintf("expected one record, found %d", len(recs))}
	}
	return recs[0], nil
}

// parseLines reads canonical lines into records.
func parseLines(s string, lim Limits) ([]*Node, error) {
	if s == "" {
		return nil, &SyntaxError{Reason: "empty"}
	}
	if s[len(s)-1] != '\n' {
		return nil, &SyntaxError{Reason: "the last line does not end in a newline"}
	}
	var recs []*Node
	var stack []*Node
	lineNo := 0
	for len(s) > 0 {
		end := strings.IndexByte(s, '\n')
		line := s[:end]
		s = s[end+1:]
		lineNo++
		if lineNo > lim.MaxLines {
			return nil, &LimitError{Kind: LimitLines, Max: lim.MaxLines, Line: lineNo}
		}
		if len(line) > lim.MaxLineBytes {
			return nil, &LimitError{Kind: LimitLineLength, Max: lim.MaxLineBytes, Line: lineNo}
		}
		if len(line)+1 > MaxLineLen {
			// Canonical lines fit GEDCOM's 255 bytes; Import wraps what
			// does not. MaxLineBytes above is the looser bound for input
			// that Import still has to wrap.
			return nil, &SyntaxError{Line: lineNo, Reason: fmt.Sprintf("the line is longer than %d bytes", MaxLineLen)}
		}
		level, xref, tag, value, delim, reason := parseLine(line)
		if reason != "" {
			return nil, &SyntaxError{Line: lineNo, Reason: reason}
		}
		if level > len(stack) {
			return nil, &SyntaxError{Line: lineNo, Reason: "the level skips a generation"}
		}
		if level > lim.MaxDepth {
			return nil, &LimitError{Kind: LimitDepth, Max: lim.MaxDepth, Line: lineNo}
		}
		n := &Node{xref: xref, tag: tag, value: value, delim: delim && value == ""}
		if level == 0 {
			if len(recs) >= lim.MaxRecords {
				return nil, &LimitError{Kind: LimitRecords, Max: lim.MaxRecords, Line: lineNo}
			}
			recs = append(recs, n)
		} else {
			p := stack[level-1]
			n.parent = p
			p.children = append(p.children, n)
		}
		stack = append(stack[:level], n)
	}
	return recs, nil
}

// newDocument checks the document-level rules and builds the xref index.
func newDocument(recs []*Node) (*Document, error) {
	if len(recs) < 2 {
		return nil, &SyntaxError{Reason: "a document needs at least HEAD and TRLR"}
	}
	if h := recs[0]; h.tag != TagHead || h.xref != "" {
		return nil, &SyntaxError{Line: 1, Reason: "the first record is not HEAD"}
	}
	if t := recs[len(recs)-1]; t.tag != TagTrailer || t.xref != "" {
		return nil, &SyntaxError{Reason: "the last record is not TRLR"}
	}
	d := &Document{records: recs, byXref: make(map[string]*Node, len(recs))}
	for i, r := range recs {
		if r.xref == "" {
			if (r.tag == TagHead && i != 0) || (r.tag == TagTrailer && i != len(recs)-1) {
				return nil, &SyntaxError{Reason: "more than one " + r.tag + " record"}
			}
			continue
		}
		if _, dup := d.byXref[r.xref]; dup {
			return nil, &SyntaxError{Reason: "xref @" + r.xref + "@ is defined twice"}
		}
		d.byXref[r.xref] = r
	}
	return d, nil
}

// Serialize returns the document as GEDCOM text: UTF-8, LF line ends, no
// byte order mark. Records that were not changed since Parse or Import come
// out byte for byte as they went in.
func (d *Document) Serialize() []byte {
	size := 0
	for _, r := range d.records {
		r.walk(0, func(n *Node, level int) { size += lineLen(level, n) + 1 })
	}
	buf := make([]byte, 0, size)
	for _, r := range d.records {
		buf = r.appendTo(buf, 0)
	}
	return buf
}

// WriteTo writes Serialize() to w.
func (d *Document) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(d.Serialize())
	return int64(n), err
}

// Len returns the number of records, HEAD and TRLR included.
func (d *Document) Len() int { return len(d.records) }

// Records returns all records in file order, HEAD first and TRLR last. The
// slice is a copy.
func (d *Document) Records() []*Node {
	out := make([]*Node, len(d.records))
	copy(out, d.records)
	return out
}

// RecordsWithTag returns the records with the tag (e.g. "INDI") in file
// order.
func (d *Document) RecordsWithTag(tag string) []*Node {
	var out []*Node
	for _, r := range d.records {
		if r.tag == tag {
			out = append(out, r)
		}
	}
	return out
}

// Record returns the record that defines xref (without @ signs), or nil.
func (d *Document) Record(xref string) *Node { return d.byXref[xref] }

// Head returns the HEAD record.
func (d *Document) Head() *Node { return d.records[0] }

// IndexOf returns the position of the record that defines xref among
// Records(), or -1.
func (d *Document) IndexOf(xref string) int {
	r := d.byXref[xref]
	if r == nil {
		return -1
	}
	for i, c := range d.records {
		if c == r {
			return i
		}
	}
	return -1
}

func (d *Document) checkNew(rec *Node) error {
	switch {
	case rec == nil:
		return fmt.Errorf("gedcom: nil record")
	case rec.parent != nil:
		return fmt.Errorf("gedcom: the node is a line of another record")
	case rec.xref == "":
		return fmt.Errorf("gedcom: a record needs an xref")
	case rec.tag == TagHead || rec.tag == TagTrailer:
		return fmt.Errorf("gedcom: %s cannot be added", rec.tag)
	case d.byXref[rec.xref] != nil:
		return fmt.Errorf("gedcom: xref @%s@ is already in use", rec.xref)
	}
	return nil
}

// Add puts a new record at the end of the document, before TRLR. The record
// needs an xref that is not in use.
func (d *Document) Add(rec *Node) error {
	return d.InsertAt(len(d.records)-1, rec)
}

// InsertAt puts a new record at position i of Records(). HEAD stays first
// and TRLR last, so i must be between 1 and Len()-1. Undoing a deletion uses
// this to put a record back where it was.
func (d *Document) InsertAt(i int, rec *Node) error {
	if err := d.checkNew(rec); err != nil {
		return err
	}
	if i < 1 || i > len(d.records)-1 {
		return fmt.Errorf("gedcom: record position %d is out of range", i)
	}
	d.records = append(d.records, nil)
	copy(d.records[i+1:], d.records[i:])
	d.records[i] = rec
	d.byXref[rec.xref] = rec
	return nil
}

// Remove takes the record that defines xref out of the document and returns
// it, or nil when there is none. Lines in other records that point to it are
// not touched; that is the tree layer's job.
func (d *Document) Remove(xref string) *Node {
	i := d.IndexOf(xref)
	if i < 0 {
		return nil
	}
	rec := d.records[i]
	copy(d.records[i:], d.records[i+1:])
	d.records[len(d.records)-1] = nil
	d.records = d.records[:len(d.records)-1]
	delete(d.byXref, xref)
	return rec
}

// RemoveAll takes the records that define the xrefs out of the document in
// one pass and returns them in document order, each with the position it
// had among Records() before the call. Xrefs that define nothing are
// skipped. Removing one record at a time costs a pass over the document
// each; this is for removing thousands.
func (d *Document) RemoveAll(xrefs []string) (removed []*Node, positions []int) {
	drop := make(map[*Node]bool, len(xrefs))
	for _, x := range xrefs {
		if r := d.byXref[x]; r != nil {
			drop[r] = true
		}
	}
	if len(drop) == 0 {
		return nil, nil
	}
	kept := d.records[:0]
	for i, r := range d.records {
		if drop[r] {
			removed = append(removed, r)
			positions = append(positions, i)
			delete(d.byXref, r.xref)
			continue
		}
		kept = append(kept, r)
	}
	for i := len(kept); i < len(d.records); i++ {
		d.records[i] = nil
	}
	d.records = kept
	return removed, positions
}

// InsertAll undoes RemoveAll: it puts the records back so that each ends up
// at its position among Records(). The positions must be ascending and the
// records new to the document, as RemoveAll returned them; on an error
// nothing is changed.
func (d *Document) InsertAll(recs []*Node, positions []int) error {
	if len(recs) != len(positions) {
		return fmt.Errorf("gedcom: %d records for %d positions", len(recs), len(positions))
	}
	total := len(d.records) + len(recs)
	seen := make(map[string]bool, len(recs))
	for i, rec := range recs {
		if err := d.checkNew(rec); err != nil {
			return err
		}
		if seen[rec.xref] {
			return fmt.Errorf("gedcom: xref @%s@ is given twice", rec.xref)
		}
		seen[rec.xref] = true
		if p := positions[i]; p < 1 || p > total-2 || (i > 0 && p <= positions[i-1]) {
			return fmt.Errorf("gedcom: record position %d is out of range", p)
		}
	}
	out := make([]*Node, 0, total)
	old := 0
	for i, rec := range recs {
		for len(out) < positions[i] {
			out = append(out, d.records[old])
			old++
		}
		out = append(out, rec)
		d.byXref[rec.xref] = rec
	}
	out = append(out, d.records[old:]...)
	d.records = out
	return nil
}

// Replace swaps the record that defines rec's xref for rec, at the same
// position. Undo uses this to put an earlier version of a record back.
func (d *Document) Replace(rec *Node) error {
	if rec == nil || rec.parent != nil || rec.xref == "" {
		return fmt.Errorf("gedcom: not a record")
	}
	i := d.IndexOf(rec.xref)
	if i < 0 {
		return fmt.Errorf("gedcom: no record @%s@", rec.xref)
	}
	d.records[i] = rec
	d.byXref[rec.xref] = rec
	return nil
}

// Clone returns a deep copy of the document. Editing the copy and swapping
// it in on success is the simplest way to make an edit all-or-nothing.
func (d *Document) Clone() *Document {
	c := &Document{
		records: make([]*Node, len(d.records)),
		byXref:  make(map[string]*Node, len(d.byXref)),
	}
	for i, r := range d.records {
		rc := r.Clone()
		c.records[i] = rc
		if rc.xref != "" {
			c.byXref[rc.xref] = rc
		}
	}
	return c
}
