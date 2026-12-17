package gedcom

import (
	"fmt"
	"sort"
	"strconv"
	"time"
)

// Header is what RegenerateHead writes into the HEAD record.
type Header struct {
	// System is HEAD.SOUR, the short identifier of the writing program (at
	// most 20 characters, no spaces). Default: "FAMILYTREE".
	System string
	// Version is HEAD.SOUR.VERS and Product HEAD.SOUR.NAME; empty ones are
	// left out.
	Version string
	Product string
	// Time is written as HEAD.DATE and TIME in UTC. The zero time leaves
	// the DATE the header already has alone, which keeps the header
	// byte-identical from one save to the next.
	Time time.Time
	// Language is HEAD.LANG, e.g. "Hungarian". "" leaves it as it is.
	Language string
	// Submitter is the xref of the SUBM record HEAD.SUBM points to. With
	// "" the record the header already points to is kept, else the first
	// SUBM record is used, else one is created, named SubmitterName
	// (default "Unknown").
	Submitter     string
	SubmitterName string
}

// headOrder is the order of the HEAD lines in the GEDCOM 5.5.1 standard.
// Lines with other tags follow, in the order they had.
var headOrder = map[string]int{
	"SOUR": 0, "DEST": 1, "DATE": 2, "SUBM": 3, "SUBN": 4, "FILE": 5,
	"COPR": 6, "GEDC": 7, "CHAR": 8, "LANG": 9, "PLAC": 10, "NOTE": 11,
}

// RegenerateHead rewrites the HEAD record the way this application always
// writes it, to be called before every save:
//
//	0 HEAD
//	1 SOUR <System>
//	2 VERS <Version>
//	2 NAME <Product>
//	1 DATE <day month year>      only when Time is set
//	2 TIME <hh:mm:ss>
//	1 SUBM @<submitter>@
//	1 GEDC
//	2 VERS 5.5.1
//	2 FORM LINEAGE-LINKED
//	1 CHAR UTF-8
//	1 LANG <Language>            only when Language is set
//
// SOUR, GEDC, CHAR and SUBM are always replaced as a whole, so whatever an
// imported file said about its origin, version or character set is gone.
// Every other line the header has (DEST, FILE, COPR, NOTE, custom tags) is
// kept with everything below it. The SUBM record the standard requires is
// created when the document has none. Calling it twice with the same Header
// changes nothing the second time.
func (d *Document) RegenerateHead(h Header) error {
	subm, err := d.ensureSubmitter(h)
	if err != nil {
		return err
	}
	system := Clean(h.System, Field{MaxRunes: 20})
	if system == "" {
		system = "FAMILYTREE"
	}
	sour := NewText("SOUR", system, Field{MaxRunes: 20})
	if v := Clean(h.Version, Field{MaxRunes: 15}); v != "" {
		sour.AddText("VERS", v, Field{MaxRunes: 15})
	}
	if p := Clean(h.Product, Field{MaxRunes: 90}); p != "" {
		sour.AddText("NAME", p, Field{MaxRunes: 90})
	}
	gedc := NewNode("GEDC")
	gedc.AddText("VERS", "5.5.1", FieldLine)
	gedc.AddText("FORM", "LINEAGE-LINKED", FieldLine)
	submPtr, err := NewPointer("SUBM", subm)
	if err != nil {
		return err
	}
	fresh := map[string]*Node{
		"SOUR": sour,
		"GEDC": gedc,
		"CHAR": NewText("CHAR", charsetUTF8, FieldLine),
		"SUBM": submPtr,
	}
	if !h.Time.IsZero() {
		t := h.Time.UTC()
		date := NewText("DATE", strconv.Itoa(t.Day())+" "+monthNames[t.Month()-1]+" "+strconv.Itoa(t.Year()), FieldLine)
		date.AddText("TIME", t.Format("15:04:05"), FieldLine)
		fresh["DATE"] = date
	}
	if l := Clean(h.Language, Field{MaxRunes: 15}); l != "" {
		fresh["LANG"] = NewText("LANG", l, Field{MaxRunes: 15})
	}

	head := d.records[0]
	old := head.children
	out := make([]*Node, 0, len(old)+len(fresh))
	used := map[string]bool{}
	for _, c := range old {
		c.parent = nil
		f, regenerated := fresh[c.tag]
		switch {
		case !regenerated:
			out = append(out, c)
		case !used[c.tag]:
			used[c.tag] = true
			out = append(out, f)
		}
	}
	for _, tag := range []string{"SOUR", "DATE", "SUBM", "GEDC", "CHAR", "LANG"} {
		if f := fresh[tag]; f != nil && !used[tag] {
			out = append(out, f)
		}
	}
	rank := func(n *Node) int {
		if r, ok := headOrder[n.tag]; ok {
			return r
		}
		return len(headOrder)
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	for _, c := range out {
		c.parent = head
	}
	head.children = out
	return nil
}

// ensureSubmitter returns the xref of the SUBM record the header is to point
// to, creating the record if the document has none.
func (d *Document) ensureSubmitter(h Header) (string, error) {
	if h.Submitter != "" {
		if r := d.Record(h.Submitter); r == nil || r.tag != "SUBM" {
			return "", fmt.Errorf("gedcom: no SUBM record @%s@", h.Submitter)
		}
		return h.Submitter, nil
	}
	if p := d.records[0].Child("SUBM"); p != nil {
		if r := d.Record(p.Pointer()); r != nil && r.tag == "SUBM" {
			return r.xref, nil
		}
	}
	for _, r := range d.records {
		if r.tag == "SUBM" && r.xref != "" {
			return r.xref, nil
		}
	}
	name := Clean(h.SubmitterName, FieldName)
	if name == "" {
		name = "Unknown"
	}
	next := d.HighestXref("SUBM") + 1
	xref := "SUBM" + strconv.Itoa(next)
	for d.Record(xref) != nil {
		next++
		xref = "SUBM" + strconv.Itoa(next)
	}
	rec, err := NewRecord(xref, "SUBM")
	if err != nil {
		return "", err
	}
	rec.AddText("NAME", name, FieldName)
	if err := d.InsertAt(1, rec); err != nil {
		return "", err
	}
	return xref, nil
}
