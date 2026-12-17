package gedcom

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClean(t *testing.T) {
	line, note := FieldLine, FieldNote
	for _, c := range []struct {
		name string
		in   string
		f    Field
		want string
	}{
		{"plain", "Kovács János", line, "Kovács János"},
		{"trim", "  Kovács János \t", line, "Kovács János"},
		{"inner spaces stay", "Kovács  János", line, "Kovács  János"},
		{"newline in a single line", "Kovács\nJános", line, "Kovács János"},
		{"crlf in a single line", "Kovács\r\nJános", line, "Kovács János"},
		{"injection", "X\n0 @I9@ INDI\n1 NAME Hamis /Ember/", line, "X 0 @I9@ INDI 1 NAME Hamis /Ember/"},
		{"cr only", "a\rb", line, "a b"},
		{"unicode line separators", "a\u2028b\u2029c\u0085d", line, "a b c d"},
		{"vertical tab and form feed", "a\vb\fc", line, "a b c"},
		{"tab", "a\tb", line, "a b"},
		{"controls", "a\x00b\x07c\x1bd\x7fe", line, "abcde"},
		{"c1 controls", "a\u0080b\u009fc", line, "abc"},
		{"byte order mark", "\ufeffKovács", line, "Kovács"},
		{"non-characters", "a\ufffeb\uffffc\ufdd0d", line, "abcd"},
		{"bidi override", "abc\u202edef\u2066x\u2069", line, "abcdefx"},
		{"invalid utf-8", "a\xffb\xc3", line, "a�b�"},
		{"decomposed to composed", "Gyo\u030bzo\u030b", line, "Győző"},
		{"at sign is text here", "a@b", line, "a@b"},
		{"zero width joiner stays", "a\u200db", line, "a\u200db"},
		{"only spaces", "   ", line, ""},
		{"cap", strings.Repeat("ő", 300), line, strings.Repeat("ő", 248)},
		{"cap then trim", strings.Repeat("a", 247) + " b", line, strings.Repeat("a", 247)},
		{"name cap", strings.Repeat("x", 200), FieldName, strings.Repeat("x", 120)},
		{"default cap", strings.Repeat("x", 300), Field{}, strings.Repeat("x", 248)},

		{"note keeps newlines", "első\nmásodik", note, "első\nmásodik"},
		{"note crlf", "első\r\nmásodik\rharmadik", note, "első\nmásodik\nharmadik"},
		{"note line separators", "a\u2028b\u2029c\u0085d\ve\ff", note, "a\nb\nc\nd\ne\nf"},
		{"note trailing spaces per line", "a  \nb \n", note, "a\nb"},
		{"note trailing newlines", "a\n\n\n", note, "a"},
		{"note inner empty lines", "a\n\nb", note, "a\n\nb"},
		{"note leading spaces", "  a\n  b", note, "  a\n  b"},
		{"note leading newline", "\na", note, "\na"},
		{"note controls", "a\x00\nb\x08", note, "a\nb"},
		{"note tab", "a\tb", note, "a b"},
		{"note injection stays text", "x\n0 @I9@ INDI", note, "x\n0 @I9@ INDI"},
		{"note cap", strings.Repeat("a\n", 40000), note, strings.TrimRight(strings.Repeat("a\n", 16384), "\n")},
		{"note default cap", strings.Repeat("é", 40000), Field{Multiline: true}, strings.Repeat("é", 32768)},
	} {
		got := Clean(c.in, c.f)
		if got != c.want {
			t.Errorf("%s: Clean(%.40q) = %.60q, want %.60q", c.name, c.in, got, c.want)
		}
		if again := Clean(got, c.f); again != got {
			t.Errorf("%s: Clean is not idempotent: %.60q -> %.60q", c.name, got, again)
		}
	}
}

// texts that stress the encoder: long, accented, with @ signs, spaces and
// line breaks in awkward places.
func encoderSamples() []string {
	long := strings.Repeat("Árvíztűrő tükörfúrógép, hódmezővásárhelyi kőműves. ", 40)
	return []string{
		"",
		"x",
		"@",
		"@@",
		"@I1@",
		"valaki@example.hu",
		strings.Repeat("@", 700),
		strings.Repeat("a@", 400),
		strings.Repeat("ő", 1000),
		strings.Repeat("😀", 300),
		strings.Repeat("o\u030b\u0301", 300), // letters with two combining marks each
		strings.Repeat(" ", 600) + "x",
		"x" + strings.Repeat(" ", 600) + "y",
		strings.Repeat("szó ", 300),
		strings.Repeat("a", 247) + " " + strings.Repeat("b", 300),
		long,
		long + "\n\n" + long + "\n   behúzva\n" + strings.Repeat("@", 9),
		"\n\nkét üres sor után",
		"sor\n" + strings.Repeat("\n", 5) + "vége",
		"0 @I9@ INDI\n1 NAME Hamis /Ember/\n0 TRLR",
		"a\r\nb\rc\u2028d",
		"\x00\x01\x02 vezérlők \x1f\x7f",
		"\xff\xfe\xfd nem UTF-8 \xc3",
	}
}

// Whatever goes in, SetText gives lines of legal length that decode to
// exactly Clean(text), and the record re-parses to the same.
func TestSetTextRoundTrip(t *testing.T) {
	fields := []Field{FieldLine, FieldName, FieldPlace, FieldNote, {Multiline: true, MaxRunes: 100000}, {MaxRunes: 100000}}
	for _, text := range encoderSamples() {
		for _, f := range fields {
			for _, withXref := range []bool{false, true} {
				n := NewNode("NOTE")
				if withXref {
					n.xref = strings.Repeat("N", 20)
				}
				n.SetText(text, f)
				want := Clean(text, f)
				if got := n.Text(); got != want {
					t.Fatalf("Text() = %.80q, want %.80q (field %+v)", got, want, f)
				}
				s := n.String()
				for _, l := range strings.SplitAfter(s, "\n") {
					if len(l) > MaxLineLen {
						t.Fatalf("line of %d bytes: %.60q (field %+v)", len(l), l, f)
					}
					if !utf8.ValidString(l) {
						t.Fatalf("line is not UTF-8: %q", l)
					}
				}
				back, err := ParseRecord(s)
				if err != nil {
					t.Fatalf("ParseRecord: %v\n%.200s", err, s)
				}
				if back.Text() != want || back.String() != s {
					t.Fatalf("re-parsed record differs for %.40q", text)
				}
				for _, c := range back.Children() {
					if c.Tag() != "CONC" && c.Tag() != "CONT" {
						t.Fatalf("unexpected line %s below the value", c.Tag())
					}
					if !f.Multiline && c.Tag() == "CONT" {
						t.Fatalf("CONT line in a single-line field for %.40q", text)
					}
				}
			}
		}
	}
}

// The pieces of a wrapped value: never cut inside "@@", never inside a
// code point, and in ordinary text never next to a space.
func TestWrappingCutsInSafePlaces(t *testing.T) {
	prose := strings.Repeat("Árvíztűrő tükörfúrógép @ hódmezővásárhelyi kőműves. ", 60)
	n := NewText("NOTE", prose, Field{Multiline: true, MaxRunes: 100000})
	lines := append([]*Node{n}, n.Children()...)
	if len(lines) < 10 {
		t.Fatalf("only %d lines", len(lines))
	}
	for i, l := range lines {
		v := l.Value()
		if !utf8.ValidString(v) {
			t.Fatalf("piece %d is not UTF-8", i)
		}
		if strings.Count(v, "@")%2 != 0 {
			t.Errorf("piece %d splits an @@ pair: %q", i, v)
		}
		last := i == len(lines)-1
		if strings.HasPrefix(v, " ") || (!last && strings.HasSuffix(v, " ")) {
			t.Errorf("piece %d starts or ends with a space: %q", i, v)
		}
		if i > 0 && l.Tag() != "CONC" {
			t.Errorf("piece %d is %s, want CONC", i, l.Tag())
		}
	}
	// A combining mark stays with its letter.
	marks := NewText("NOTE", strings.Repeat("o\u0323\u030b", 400), Field{MaxRunes: 100000})
	for _, c := range marks.Children() {
		r, _ := utf8.DecodeRuneInString(c.Value())
		if r == 0x0323 || r == 0x030b {
			t.Fatalf("a CONC line starts with a combining mark: %q", c.Value()[:8])
		}
	}
}

func TestSplitPoint(t *testing.T) {
	for _, c := range []struct {
		s    string
		max  int
		want int
	}{
		{"short", 10, 5},          // fits
		{"abcdefghij", 4, 4},      // at the limit
		{"ab@@cdefgh", 3, 2},      // not between the two @
		{"aőőőő", 4, 3},           // not inside a two-byte letter
		{"@@@@@@@@@@", 5, 4},      // a run of @: an even offset
		{"          ", 4, 4},      // only spaces: at the limit
		{"abcdefgo\u030bh", 8, 7}, // o and its combining mark stay together
		{"abcdefgh ijkl", 9, 7},   // not after the space ...
		{"abcdefgh ijkl", 8, 7},   // ... and not before it
	} {
		if got := splitPoint(c.s, c.max); got != c.want {
			t.Errorf("splitPoint(%q, %d) = %d, want %d", c.s, c.max, got, c.want)
		}
	}
}

// Setting the text a line already has rewrites nothing, so the wrapping
// another program chose is kept.
func TestSetTextUnchangedKeepsLines(t *testing.T) {
	src := "0 @N1@ NOTE els\n1 CONC ő sor\n1 CONT második\n1 SOUR @S1@\n"
	n, err := ParseRecord(src)
	if err != nil {
		t.Fatal(err)
	}
	if n.SetText("első sor\nmásodik", FieldNote) {
		t.Error("SetText reported a change")
	}
	if n.String() != src {
		t.Errorf("record changed:\n%s", n.String())
	}
	if !n.SetText("első sor\nmásodik!", FieldNote) {
		t.Error("SetText reported no change")
	}
	if got, want := n.String(), "0 @N1@ NOTE első sor\n1 CONT második!\n1 SOUR @S1@\n"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// Emptying a value removes its continuation lines and nothing else.
	n.SetText("", FieldNote)
	if got, want := n.String(), "0 @N1@ NOTE\n1 SOUR @S1@\n"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Text that looks like a pointer is written as text, and a pointer line can
// be turned into text and back.
func TestTextAndPointerDoNotMix(t *testing.T) {
	n := NewText("NOTE", "@I1@", FieldLine)
	if n.Value() != "@@I1@@" || n.Pointer() != "" || n.Text() != "@I1@" {
		t.Errorf("value %q pointer %q text %q", n.Value(), n.Pointer(), n.Text())
	}
	if err := n.SetPointer("I1"); err != nil {
		t.Fatal(err)
	}
	if n.Value() != "@I1@" || n.Pointer() != "I1" {
		t.Errorf("value %q pointer %q", n.Value(), n.Pointer())
	}
	// The same characters as text again: must be re-encoded, not skipped
	// as "unchanged".
	if !n.SetText("@I1@", FieldLine) || n.Value() != "@@I1@@" || n.Pointer() != "" {
		t.Errorf("after SetText: value %q pointer %q", n.Value(), n.Pointer())
	}
	for _, bad := range []string{"", "I 1", "I@1", "#X", "I1\n0 @I9@ INDI", strings.Repeat("x", 65), "a\x00b", "\xff"} {
		if err := n.SetPointer(bad); err == nil {
			t.Errorf("SetPointer(%q) accepted", bad)
		}
		if _, err := NewPointer("FAMS", bad); err == nil {
			t.Errorf("NewPointer(%q) accepted", bad)
		}
		if _, err := NewRecord(bad, "INDI"); err == nil {
			t.Errorf("NewRecord(%q) accepted", bad)
		}
	}
}

// No value, whatever it holds, can create a line or a record of its own.
func TestValuesCannotInjectLines(t *testing.T) {
	attacks := []string{
		"X\n0 @I9@ INDI\n1 NAME Hamis /Ember/",
		"X\r0 @I9@ INDI",
		"X\r\n0 @I9@ INDI",
		"X\u20280 @I9@ INDI",
		"X\u00850 @I9@ INDI",
		"X\v0 @I9@ INDI",
		"X\f0 @I9@ INDI",
		"X\x000 @I9@ INDI",
		"@F1@",
		"@I9@\n1 FAMS @F1@",
		strings.Repeat("A", 400) + "\n0 TRLR\n0 @I9@ INDI",
		"/\n0 @I9@ INDI\n/",
	}
	base := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Régi /Név/\n1 FAMS @F1@\n0 @F1@ FAM\n1 HUSB @I1@\n0 TRLR\n"
	for _, a := range attacks {
		doc, err := Parse([]byte(base))
		if err != nil {
			t.Fatal(err)
		}
		indi := doc.Record("I1")
		SetName(indi.Child("NAME"), a, a)
		SetMarriedName(indi, a)
		indi.AddText("OCCU", a, FieldLine)
		indi.AddText("NOTE", a, FieldNote)
		birt := indi.Add(NewNode("BIRT"))
		birt.AddText("PLAC", a, FieldPlace)
		SetDate(birt.Add(NewNode("DATE")), Date{Verbatim: a})
		if err := doc.RegenerateHead(Header{System: a, Version: a, Product: a, Language: a, SubmitterName: a}); err != nil {
			t.Fatal(err)
		}
		out := doc.Serialize()
		back, err := Parse(out)
		if err != nil {
			t.Fatalf("attack %.20q: output does not parse: %v\n%s", a, err, out)
		}
		// HEAD, the SUBM RegenerateHead adds, I1, F1, TRLR.
		if back.Len() != 5 {
			t.Errorf("attack %.20q: %d records, want 5\n%s", a, back.Len(), out)
		}
		if back.Record("I9") != nil {
			t.Errorf("attack %.20q created @I9@", a)
		}
		if got := back.Record("I1").ChildrenWithTag("FAMS"); len(got) != 1 || got[0].Pointer() != "F1" {
			t.Errorf("attack %.20q changed the family links", a)
		}
		if f := back.Record("F1").String(); f != "0 @F1@ FAM\n1 HUSB @I1@\n" {
			t.Errorf("attack %.20q changed another record:\n%s", a, f)
		}
		for _, l := range bytes.SplitAfter(out, []byte("\n")) {
			if len(l) > MaxLineLen {
				t.Errorf("attack %.20q: line of %d bytes", a, len(l))
			}
		}
	}
}
