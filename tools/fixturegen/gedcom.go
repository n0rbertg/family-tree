package main

import (
	"bytes"
	"fmt"
	"strings"
)

// gedcom writes the tree as GEDCOM 5.5.1: UTF-8 without a byte order mark,
// LF line ends, HEAD, one SUBM, every INDI, every FAM, TRLR.
//
// This emitter and viewModel (viewmodel.go) both read the in-memory tree and
// share no code, so a test can hold one against the other.
func (t *tree) gedcom() []byte {
	var b bytes.Buffer
	line := func(level int, tag, value string) {
		if strings.ContainsAny(value, "\r\n@") {
			panic(fmt.Sprintf("value of %s needs escaping, which this generator does not do: %q", tag, value))
		}
		start := b.Len()
		fmt.Fprintf(&b, "%d %s", level, tag)
		if value != "" {
			b.WriteByte(' ')
			b.WriteString(value)
		}
		b.WriteByte('\n')
		if b.Len()-start > 255 {
			panic(fmt.Sprintf("line longer than 255 bytes: %s %s", tag, value))
		}
	}
	xref := func(id string) string { return "@" + id + "@" }
	// record and pointer lines carry @, so they bypass the check above
	raw := func(s string) { b.WriteString(s); b.WriteByte('\n') }

	line(0, "HEAD", "")
	line(1, "SOUR", "FTFIXTUREGEN")
	line(2, "VERS", "1")
	line(2, "NAME", "Családfa fixture generator")
	line(1, "DATE", "1 JAN 2026")
	raw("1 SUBM @SUBM1@")
	line(1, "FILE", t.file)
	line(1, "GEDC", "")
	line(2, "VERS", "5.5.1")
	line(2, "FORM", "LINEAGE-LINKED")
	line(1, "CHAR", "UTF-8")
	line(1, "LANG", "Hungarian")
	line(1, "NOTE", "Synthetic test data. Every person in this file is invented.")
	raw("0 @SUBM1@ SUBM")
	line(1, "NAME", "Fixture Generator")

	for _, p := range t.persons {
		raw("0 " + xref(p.id()) + " INDI")
		switch {
		case p.given != "" && p.surname != "":
			line(1, "NAME", p.given+" /"+p.surname+"/")
		case p.surname != "":
			line(1, "NAME", "/"+p.surname+"/")
		default:
			line(1, "NAME", p.given+" //")
		}
		if p.given != "" {
			line(2, "GIVN", p.given)
		}
		if p.surname != "" {
			line(2, "SURN", p.surname)
		}
		if p.married != "" {
			line(1, "NAME", p.married)
			line(2, "TYPE", "married")
		}
		if !(p.sex == 'U' && p.omitSex) {
			line(1, "SEX", string(p.sex))
		}
		if p.birth.known() || p.birthPlace != "" {
			line(1, "BIRT", "")
			if p.birth.known() {
				line(2, "DATE", p.birth.String())
			}
			if p.birthPlace != "" {
				line(2, "PLAC", p.birthPlace)
			}
		}
		switch {
		case p.death.known():
			line(1, "DEAT", "")
			line(2, "DATE", p.death.String())
			if p.deathPlace != "" {
				line(2, "PLAC", p.deathPlace)
			}
		case p.deathY:
			line(1, "DEAT", "Y")
		}
		if p.occupation != "" {
			line(1, "OCCU", p.occupation)
		}
		for i, text := range p.note {
			if i == 0 {
				line(1, "NOTE", text)
			} else {
				line(2, "CONT", text)
			}
		}
		if p.photo != "" {
			line(1, "OBJE", "")
			line(2, "FILE", "media/"+p.photo+".jpg")
			line(3, "FORM", "jpg")
			line(2, "_PRIM", "Y")
		}
		for _, l := range p.famc {
			raw("1 FAMC " + xref(l.fam.id()))
			if l.pedi != "" {
				line(2, "PEDI", l.pedi)
			}
		}
		for _, f := range p.fams {
			raw("1 FAMS " + xref(f.id()))
		}
		line(1, "_UID", p.uid)
	}

	for _, f := range t.families {
		raw("0 " + xref(f.id()) + " FAM")
		if f.husb != nil {
			raw("1 HUSB " + xref(f.husb.id()))
		}
		if f.wife != nil {
			raw("1 WIFE " + xref(f.wife.id()))
		}
		switch {
		case f.marr.known():
			line(1, "MARR", "")
			line(2, "DATE", f.marr.String())
			if f.marrPlace != "" {
				line(2, "PLAC", f.marrPlace)
			}
		case f.married:
			line(1, "MARR", "Y")
		}
		for _, c := range f.children {
			raw("1 CHIL " + xref(c.id()))
		}
	}
	line(0, "TRLR", "")
	return b.Bytes()
}
