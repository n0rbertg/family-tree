package gedcom

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// The fuzz targets. Each states a property that must hold for every input:
//
//	FuzzImport    any bytes: no panic, a typed error or a canonical document
//	              within the limits; importing the result again is a no-op
//	FuzzParse     what Parse accepts, Serialize gives back byte for byte
//	FuzzEncode    any text written into any field stays one value: the same
//	              records, the same lines around it, no line over 255 bytes,
//	              and the text reads back as Clean left it
//	FuzzDate      ParseDate and Date.String agree
//	FuzzName      names split, join and are written without surprises
//	FuzzDecoders  the character set decoders give valid text
//
// Run one with
//
//	make go-test PKG= GO_TEST_FLAGS= ARGS='-run ^$$ -fuzz ^FuzzImport$$ -fuzztime 60s -fuzzminimizetime 1s ./internal/gedcom/'
//
// (without -fuzzminimizetime the fuzzer spends most of its time shrinking
// inputs instead of trying new ones).
//
// The tests run in a build container whose files are thrown away, so a
// failing input is printed (see report) and has to be copied by hand into
// testdata/fuzz/<target>/ to become a regression test.

// report prints the input when the property fails or the code panics.
func report(t *testing.T, input ...any) {
	if r := recover(); r != nil {
		t.Errorf("panic: %v\n%s", r, debug.Stack())
	}
	if t.Failed() {
		for i, in := range input {
			t.Logf("input %d: %q", i, in)
		}
	}
}

var sentinels = []error{ErrNotGedcom, ErrGedcom7, ErrCharset, ErrLimit, ErrSyntax}

func typedError(err error) bool {
	for _, s := range sentinels {
		if errors.Is(err, s) {
			return true
		}
	}
	return false
}

// tightLimits are small enough for the fuzzer to reach every one of them.
var tightLimits = Limits{MaxBytes: 16 << 10, MaxLineBytes: 600, MaxDepth: 5, MaxRecords: 12, MaxLines: 120}

// checkImport imports raw and checks everything Import promises.
func checkImport(t *testing.T, raw []byte, lim Limits) {
	t.Helper()
	doc, reps, err := ImportWithLimits(raw, lim)
	if err != nil {
		if doc != nil || reps != nil {
			t.Errorf("error %v together with a result", err)
		}
		if !typedError(err) {
			t.Errorf("untyped error %v", err)
		}
		return
	}
	out := doc.Serialize()

	// Within the limits.
	if len(out) > lim.MaxBytes {
		t.Errorf("%d bytes, limit %d", len(out), lim.MaxBytes)
	}
	if doc.Len() > lim.MaxRecords {
		t.Errorf("%d records, limit %d", doc.Len(), lim.MaxRecords)
	}
	lines := 0
	for _, r := range doc.Records() {
		r.walk(0, func(n *Node, level int) {
			lines++
			if level > lim.MaxDepth {
				t.Errorf("level %d, limit %d", level, lim.MaxDepth)
			}
			if !ValidTag(n.Tag()) || (n.Xref() != "" && !ValidXref(n.Xref())) {
				t.Errorf("bad tag or xref: %q %q", n.Tag(), n.Xref())
			}
		})
	}
	if lines > lim.MaxLines {
		t.Errorf("%d lines, limit %d", lines, lim.MaxLines)
	}

	// Canonical text.
	if !utf8.Valid(out) || !norm.NFC.IsNormal(out) {
		t.Errorf("output is not valid composed UTF-8")
	}
	for _, line := range bytes.SplitAfter(out, []byte("\n")) {
		if len(line) > MaxLineLen {
			t.Errorf("line of %d bytes: %.50q", len(line), line)
		}
	}
	for _, r := range string(out) {
		// (a tab inside a value is text and stays)
		if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0xfeff) {
			t.Errorf("control character %U in the output", r)
			break
		}
	}
	if recs := doc.Records(); recs[0].Tag() != TagHead || recs[len(recs)-1].Tag() != TagTrailer || len(recs) < 2 {
		t.Errorf("output does not run from HEAD to TRLR")
	}
	if c := doc.Head().Child("CHAR"); c == nil || c.Value() != "UTF-8" {
		t.Errorf("HEAD.CHAR is not UTF-8")
	}

	// Parse reads it back exactly.
	doc2, err := ParseWithLimits(out, lim)
	if err != nil {
		t.Fatalf("Parse of the output: %v", err)
	}
	if again := doc2.Serialize(); !bytes.Equal(again, out) {
		t.Fatalf("Serialize(Parse(x)) != x\n%s", firstDiff(again, out))
	}

	// A second import changes nothing and has nothing to repair.
	doc3, reps3, err := ImportWithLimits(out, lim)
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	if len(reps3) != 0 {
		t.Errorf("second Import reported repairs: %q", repairStrings(reps3))
	}
	if again := doc3.Serialize(); !bytes.Equal(again, out) {
		t.Fatalf("Import is not idempotent\n%s", firstDiff(again, out))
	}

	// The repair list is bounded and readable.
	if len(reps) > 25*(maxDetails+1) {
		t.Errorf("%d repairs", len(reps))
	}
	for _, r := range reps {
		if r.Count < 1 || r.Code == "" || r.String() == "" || r.Line < 0 {
			t.Errorf("odd repair %+v", r)
		}
	}
}

func FuzzImport(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join(corpusDir, "*.ged"))
	for _, name := range files {
		if b, err := os.ReadFile(name); err == nil && len(b) < 8<<10 {
			f.Add(b)
		}
	}
	for _, s := range []string{
		"0 HEAD\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME János /Kovács/\n0 TRLR\n",
		"0 HEAD\r1 CHAR ANSEL\r0 @I1@ INDI\r1 NAME J\xe2anos /Kov\xe2acs/\r0 TRLR\r",
		"0 HEAD\r\n1 CHAR ANSI\r\n0 @I1@ INDI\r\n1 NAME Gy\xf5z\xf5 /Sz\xfbcs/\r\n",
		"\xef\xbb\xbf0 HEAD\n1 GEDC\n2 VERS 5.5\n0 @I1@ INDI\n\n  3 NOTE a\nb\n\nc\n0 TRLR\n0 @I1@ INDI\n",
		"\xff\xfe0\x00 \x00H\x00E\x00A\x00D\x00\n\x000\x00 \x00T\x00R\x00L\x00R\x00\n\x00",
		"0 HEAD\n1 GEDC\n2 VERS 7.0\n0 TRLR\n",
		"0 @I1@ INDI\n0 HEAD\n1 GEDC\n3 VERS 7.0\n0 TRLR\n",
		"0 HEAD\n1 NOTE \tx\t\n1\tNOTE\t\ty \n0 @I1@ INDI\n1 @X1@ OBJE\n0 TRLR\n",
		"0 @I1@ INDI\n1 NOTE " + strings.Repeat("hosszú sor ", 40) + "\n2 CONT @@ @ @#DJULIAN@\n0 HEAD\n0 HEAD\n0 TRLR\n0 TRLR\n",
		"0 HEAD\n1 A\n2 B\n3 C\n4 D\n5 E\n6 F\n7 G\n0 TRLR\n",
		"0 HEAD\n0 @ bad @ INDI\n0 TRLR\n",
		"0 HEAD\n1 CHAR IBMPC\n0 TRLR\n",
		"",
		"0",
		"0 HEAD",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		defer report(t, raw)
		checkImport(t, raw, DefaultLimits())
		checkImport(t, raw, tightLimits)
	})
}

func FuzzParse(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join(corpusDir, "*.ged"))
	for _, name := range files {
		if b, err := os.ReadFile(name); err == nil && len(b) < 8<<10 && utf8.Valid(b) {
			f.Add(b)
		}
	}
	for _, s := range []string{
		"0 HEAD\n0 TRLR\n",
		"0 HEAD\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME János /Kovács/\n2 GIVN János\n1 NOTE \n2 CONT  a  b \n2 CONC @@\n0 TRLR\n",
		"0 @I1@ INDI\n1 FAMS @F1@\n",
		"0 HEAD\n0 @I1@ INDI\n0 @I1@ INDI\n0 TRLR\n",
		"0 HEAD\n2 X\n0 TRLR\n",
		"0 HEAD\n1 X\n0 TRLR",
		"00 HEAD\n0 TRLR\n",
		"0 HEAD \n0 TRLR\n",
		"0 HEAD\n1 GEDC\n2 VERS 7.0\n0 TRLR\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		defer report(t, raw)
		doc, err := Parse(raw)
		if err != nil {
			if doc != nil || !(errors.Is(err, ErrSyntax) || errors.Is(err, ErrLimit)) {
				t.Errorf("Parse: result %v, error %v", doc != nil, err)
			}
		} else {
			if out := doc.Serialize(); !bytes.Equal(out, raw) {
				t.Fatalf("Serialize(Parse(x)) != x\n%s", firstDiff(out, raw))
			}
			if out := doc.Clone().Serialize(); !bytes.Equal(out, raw) {
				t.Fatalf("Clone changes the text")
			}
			seen := map[string]bool{}
			for i, r := range doc.Records() {
				if r.Xref() != "" {
					if seen[r.Xref()] || doc.Record(r.Xref()) != r || doc.IndexOf(r.Xref()) != i {
						t.Errorf("xref index is wrong for @%s@", r.Xref())
					}
					seen[r.Xref()] = true
				}
				back, err := ParseRecord(r.String())
				if err != nil || !back.Equal(r) || back.String() != r.String() {
					t.Fatalf("record %d does not survive String and ParseRecord: %v", i, err)
				}
				r.walk(0, func(n *Node, _ int) {
					_ = n.Text()
					_ = n.Pointer()
				})
			}
			for _, n := range doc.XrefNumbers() {
				if n < 0 {
					t.Errorf("negative xref number")
				}
			}
		}
		// One record on its own, as the journal stores it.
		if rec, err := ParseRecord(string(raw)); err == nil {
			if rec.String() != string(raw) {
				t.Fatalf("ParseRecord then String changes the text")
			}
		} else if !(errors.Is(err, ErrSyntax) || errors.Is(err, ErrLimit)) {
			t.Errorf("ParseRecord: %v", err)
		}
		// Whatever Parse thinks of it, Import must cope.
		checkImport(t, raw, tightLimits)
	})
}

const encodeBase = "0 HEAD\n1 SOUR TEST\n1 SUBM @U1@\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n" +
	"0 @U1@ SUBM\n1 NAME Teszt Elek\n" +
	"0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n2 GIVN Erzsébet\n2 SURN Szűcs\n1 SEX F\n1 BIRT\n2 DATE 3 MAR 1946\n2 PLAC Szeged\n" +
	"1 NOTE régi\n2 CONT megjegyzés\n1 FAMS @F1@\n1 _KEEP  as  it is \n" +
	"0 @I2@ INDI\n1 NAME János /Kovács/\n1 FAMS @F1@\n" +
	"0 @F1@ FAM\n1 HUSB @I2@\n1 WIFE @I1@\n1 _CUSTOM x\n2 _SUB y\n" +
	"0 TRLR\n"

func cleanProperties(t *testing.T, text string, f Field) string {
	t.Helper()
	c := Clean(text, f)
	if !utf8.ValidString(c) || !norm.NFC.IsNormalString(c) {
		t.Errorf("Clean gives text that is not valid composed UTF-8: %q", c)
	}
	if again := Clean(c, f); again != c {
		t.Errorf("Clean is not idempotent: %q then %q", c, again)
	}
	max := f.MaxRunes
	if max <= 0 {
		max = defaultLineRunes
	}
	if n := utf8.RuneCountInString(c); n > max {
		t.Errorf("Clean gives %d runes, cap %d", n, max)
	}
	for _, r := range c {
		if (r == '\n' && !f.Multiline) || (r != '\n' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f))) {
			t.Errorf("Clean leaves %U in %q", r, c)
			break
		}
	}
	return c
}

func FuzzEncode(f *testing.F) {
	for _, s := range encoderSamples() {
		f.Add(s, s)
	}
	for _, s := range []string{
		"", " ", "@", "@@", "@I2@", "a\nb", "a\r\nb\rc", "\n\n", " \n ", "x\n0 @I9@ INDI\n1 NAME Be /Szúrt/\n0 TRLR",
		"/", "//", "a/b/c", "0 TRLR", "2 CONC x", "\x00\x01\x1f\x7f\u0085\u2028\u2029\ufeff", "\xff\xfe\xc3", "e\u0301\u0301\u0301",
		strings.Repeat("@", 300), strings.Repeat(" ", 300) + "x", strings.Repeat("a ", 200), strings.Repeat("ő", 400),
		strings.Repeat("x", 247) + " " + strings.Repeat("y", 10), strings.Repeat("x", 246) + "@" + strings.Repeat("y", 10),
		strings.Repeat("a\u0301", 200), strings.Repeat("😀", 100), strings.Repeat("\n", 50) + "x" + strings.Repeat("\n", 50),
	} {
		f.Add(s, "Kovács")
		f.Add("Erzsébet", s)
	}
	base, err := Parse([]byte(encodeBase))
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, text, other string) {
		defer report(t, text, other)
		doc := base.Clone()
		indi := doc.Record("I1")

		// Every way text gets into a line, all with the same hostile text.
		SetName(indi.Child("NAME"), text, other)
		SetMarriedName(indi, text)
		SetDate(indi.Child("BIRT", "DATE"), ParseDate(text))
		indi.Child("BIRT", "PLAC").SetText(text, FieldPlace)
		indi.Child("NOTE").SetText(text, FieldNote)
		indi.AddText("_LINE", text, FieldLine)
		indi.AddText("_TEXT", other, Field{Multiline: true, MaxRunes: 700})
		// Pointers and xrefs take nothing but a well-formed identifier.
		if err := indi.Child("FAMS").SetPointer(text); (err == nil) != ValidXref(text) {
			t.Errorf("SetPointer(%q): %v", text, err)
		}
		if _, err := indi.AddPointer("ASSO", other); (err == nil) != ValidXref(other) {
			t.Errorf("AddPointer(%q): %v", other, err)
		}
		if _, err := NewRecord(text, "INDI"); (err == nil) != ValidXref(text) {
			t.Errorf("NewRecord(%q): %v", text, err)
		}

		out := doc.Serialize()
		for _, line := range bytes.SplitAfter(out, []byte("\n")) {
			if len(line) > MaxLineLen {
				t.Errorf("line of %d bytes: %.50q", len(line), line)
			}
		}
		back, err := Parse(out)
		if err != nil {
			t.Fatalf("Parse after the edit: %v\n%s", err, out)
		}

		// The same records, and the others untouched.
		if back.Len() != base.Len() {
			t.Fatalf("%d records, were %d", back.Len(), base.Len())
		}
		for i, r := range back.Records() {
			was := base.Records()[i]
			if r.Xref() != was.Xref() || r.Tag() != was.Tag() {
				t.Fatalf("record %d is now @%s@ %s", i, r.Xref(), r.Tag())
			}
			if r.Xref() != "I1" && r.String() != was.String() {
				t.Errorf("record @%s@ %s changed", r.Xref(), r.Tag())
			}
		}

		// The same lines directly below the person, plus what was added.
		got := back.Record("I1")
		if !got.Equal(indi) {
			t.Fatalf("the record reads back differently\n%s", got.String())
		}
		var tags []string
		for _, c := range got.Children() {
			tags = append(tags, c.Tag())
		}
		want := "NAME SEX BIRT NOTE FAMS _KEEP _LINE _TEXT"
		if marriedText(text) != "" {
			want = "NAME NAME SEX BIRT NOTE FAMS _KEEP _LINE _TEXT"
		}
		if ValidXref(other) {
			want += " ASSO"
		}
		if strings.Join(tags, " ") != want {
			t.Errorf("lines below the person: %q, want %q", tags, want)
		}
		if b := got.Child("BIRT"); b.Len() != 2 || b.Child("DATE") == nil || b.Child("PLAC") == nil {
			t.Errorf("lines below BIRT changed:\n%s", b.String())
		}
		if k := got.Child("_KEEP"); k.Value() != " as  it is " {
			t.Errorf("untouched line changed: %q", k.Value())
		}
		// A pointer was written only for a real identifier.
		if p := got.Child("FAMS").Pointer(); ValidXref(text) && p != text || !ValidXref(text) && p != "F1" {
			t.Errorf("FAMS points to %q", p)
		}
		pointers := 0
		got.walk(0, func(n *Node, _ int) {
			if n.Pointer() != "" {
				pointers++
				if n.Tag() != "FAMS" && n.Tag() != "ASSO" {
					t.Errorf("%s line became a pointer: %q", n.Tag(), n.Value())
				}
			}
		})
		if pointers > 2 {
			t.Errorf("%d pointers in the record", pointers)
		}

		// The text reads back as Clean left it.
		if c := cleanProperties(t, text, FieldPlace); got.Child("BIRT", "PLAC").Text() != c {
			t.Errorf("PLAC reads %q, want %q", got.Child("BIRT", "PLAC").Text(), c)
		}
		if c := cleanProperties(t, text, FieldNote); got.Child("NOTE").Text() != c {
			t.Errorf("NOTE reads %q, want %q", got.Child("NOTE").Text(), c)
		}
		if c := cleanProperties(t, text, FieldLine); got.Child("_LINE").Text() != c {
			t.Errorf("_LINE reads %q, want %q", got.Child("_LINE").Text(), c)
		}
		if c := cleanProperties(t, other, Field{Multiline: true, MaxRunes: 700}); got.Child("_TEXT").Text() != c {
			t.Errorf("_TEXT reads %q, want %q", got.Child("_TEXT").Text(), c)
		}
		name := got.Child("NAME")
		if nm := ReadName(name); nm.Given != name.ChildText("GIVN") || nm.Surname != name.ChildText("SURN") ||
			strings.ContainsAny(nm.Given+nm.Surname, "/\n") {
			t.Errorf("name reads %+v, pieces %q %q", nm, name.ChildText("GIVN"), name.ChildText("SURN"))
		}
		if m := marriedText(text); m != "" {
			names := ReadNames(got)
			if len(names) != 2 || names[1].Type != NameTypeMarried || names[1].Full != m {
				t.Errorf("married name reads %+v, want %q", names, m)
			}
		}
		if d, was := ParseDate(got.Child("BIRT", "DATE").Text()), ParseDate(text); !d.Valid() || (!was.IsVerbatim() && d != was) {
			t.Errorf("date reads %+v, want %+v", d, was)
		}

		// What the encoder writes is canonical: importing it is a no-op.
		doc2, reps, err := Import(out)
		if err != nil {
			t.Fatalf("Import of our own output: %v", err)
		}
		if len(reps) != 0 || !bytes.Equal(doc2.Serialize(), out) {
			t.Errorf("Import changes our own output: %q\n%s", repairStrings(reps), firstDiff(doc2.Serialize(), out))
		}
	})
}

func FuzzDate(f *testing.F) {
	for _, s := range []string{
		"", "1946", "MAR 1946", "3 MAR 1946", "ABT 1946", "BEF 3 MAR 1946", "AFT MAR 1946", "abt. 03 mar. 1946", "CAL 1946", "EST 1",
		"BET 1900 AND 1905", "FROM 1 JAN 1900 TO 1901", "@#DJULIAN@ 12 FEB 1701", "@#DGREGORIAN@ 1 JAN 2000", "29 FEB 1900", "29 FEB 2000",
		"31 APR 1946", "0 JAN 1", "10000", "(ismeretlen)", "INT 1946 (x)", "1923/24", "44 B.C.", "  3   MAR   1946  ", "3\tMAR\n1946", "ABT ABT 1946",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		defer report(t, s)
		d := ParseDate(s)
		if !d.Valid() {
			t.Fatalf("ParseDate gives an invalid date: %+v", d)
		}
		if d.IsVerbatim() && (d.Qual != Exact || d.Year != 0 || d.Month != 0 || d.Day != 0) {
			t.Errorf("verbatim date with fields: %+v", d)
		}
		if strings.TrimSpace(s) == "" && !d.IsZero() {
			t.Errorf("empty text gives %+v", d)
		}
		str := d.String()
		if again := ParseDate(str); again != d {
			t.Errorf("ParseDate(%q) = %+v, was %+v", str, again, d)
		}
		if y := d.ApproxYear(); y < 0 || y > 9999 || (!d.IsVerbatim() && y != d.Year) {
			t.Errorf("ApproxYear = %d for %+v", y, d)
		}
		// Written to a line and read back.
		n := NewNode("DATE")
		SetDate(n, d)
		if !d.IsVerbatim() && (n.Value() != str || n.Len() != 0) {
			t.Errorf("SetDate wrote %q, want %q", n.String(), str)
		}
		if got, want := ParseDate(n.Text()), ParseDate(Clean(str, FieldLine)); got != want {
			t.Errorf("date line reads %+v, want %+v", got, want)
		}
		rec := n.String()
		if back, err := ParseRecord(rec); err != nil || back.String() != rec {
			t.Errorf("date line %q: %v", rec, err)
		}
	})
}

func FuzzName(f *testing.F) {
	for _, s := range []string{
		"János /Kovács/", "/Kovács/ János", "János Péter /Nagy Kovács/ ifj.", "János", "/Kovács/", "János //", "//", "/", "", "a/b",
		"a /b/ c /d/ e", " / / ", "János /Kovács", "Kovács Jánosné", "a\n/b/", "@I1@ /@/", "\xff/\xfe/",
	} {
		f.Add(s, "Erzsébet", "Szűcs")
		f.Add("Mária /Nagy/", s, s)
	}
	f.Fuzz(func(t *testing.T, value, given, surname string) {
		defer report(t, value, given, surname)
		g, s, x := SplitName(value)
		for _, part := range []string{g, s, x} {
			if part != squeeze(part) {
				t.Errorf("SplitName(%q) gives an untidy part %q", value, part)
			}
		}
		if strings.Contains(s, "/") || strings.Contains(g, "/") {
			t.Errorf("SplitName(%q) leaves a slash: %q %q", value, g, s)
		}
		// Joining what was split and splitting again is stable.
		j := JoinName(g, s)
		if g2, s2, x2 := SplitName(j); g2 != g || s2 != s || x2 != "" {
			t.Errorf("SplitName(JoinName(%q, %q)) = %q, %q, %q", g, s, g2, s2, x2)
		}

		// A person as another program wrote it.
		indi, _ := NewRecord("I1", "INDI")
		name := indi.AddText("NAME", value, FieldLine)
		name.AddText("_MARNM", given, FieldLine)
		indi.AddText("_MARNM", surname, FieldLine)
		for _, nm := range ReadNames(indi) {
			if strings.ContainsAny(nm.Given+nm.Surname+nm.Full, "/\n") {
				t.Errorf("ReadNames leaves a slash or line break: %+v", nm)
			}
		}

		// Written by us.
		SetName(name, given, surname)
		SetMarriedName(indi, value)
		nm := ReadName(name)
		if nm.Given != name.ChildText("GIVN") || nm.Surname != name.ChildText("SURN") {
			t.Errorf("name reads %+v, pieces %q %q", nm, name.ChildText("GIVN"), name.ChildText("SURN"))
		}
		if want := squeeze(strings.ReplaceAll(Clean(given, FieldName), "/", " ")); nm.Given != want {
			t.Errorf("given name %q reads %q, want %q", given, nm.Given, want)
		}
		if want := squeeze(strings.ReplaceAll(Clean(surname, FieldName), "/", " ")); nm.Surname != want {
			t.Errorf("surname %q reads %q, want %q", surname, nm.Surname, want)
		}
		if indi.Child("_MARNM") != nil || name.Child("_MARNM") != nil {
			t.Errorf("_MARNM lines survive SetMarriedName")
		}
		names := ReadNames(indi)
		if m := marriedText(value); m == "" {
			if len(names) != 1 {
				t.Errorf("%d names, want 1: %+v", len(names), names)
			}
		} else if len(names) != 2 || names[1].Type != NameTypeMarried || names[1].Full != m {
			t.Errorf("married name reads %+v, want %q", names, m)
		}
		rec := indi.String()
		for _, line := range strings.SplitAfter(rec, "\n") {
			if len(line) > MaxLineLen {
				t.Errorf("line of %d bytes", len(line))
			}
		}
		if back, err := ParseRecord(rec); err != nil || !back.Equal(indi) {
			t.Errorf("record does not read back: %v\n%s", err, rec)
		}
	})
}

func FuzzDecoders(f *testing.F) {
	for _, s := range []string{
		"", "abc", "Gy\xeeoz\xeeo /Sz\xeeucs/", "\xe2\xe2\xe2", "a\xe2\nb", "\xa1\xb1\xcf\xff\x80", "Gy\xf5z\xf5 /Sz\xfbcs/", "\x81\x83\x88\x8d\x90\x98",
		"\xff\xfe0\x00 \x00", "\xfe\xff\x000\x00 ", "\x00\xd8\x00\xdc\x3d\xd8", "\xd8", "1 CHAR ANSEL\n1 LANG Hungarian\n", "0 HEAD\n1 CHAR\n", "Győző",
		"\xb9A0", "\xa9koda \xaeofia", "1 NOTE Gy\xc5\n2 CONC \x91r\r\n2 CONC \xf0\x9d\n 2\tCONC \x84\x9e", "1 NOTE Gy\xee\r2 CONC o\xe2\n2 CONC \xe2a",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		defer report(t, raw)
		valid := func(what, s string, bad int) {
			if !utf8.ValidString(s) || bad < 0 {
				t.Errorf("%s gives invalid text or count %d", what, bad)
			}
			if bad == 0 && strings.ContainsRune(s, utf8.RuneError) && !bytes.Contains(raw, []byte("\xef\xbf\xbd")) {
				t.Errorf("%s gives a placeholder without counting it", what)
			}
		}
		s, bad := decodeANSEL(raw)
		valid("ANSEL", s, bad)
		for name, tab := range map[string]*[256]rune{"1250": &tab1250, "1252": &tab1252, "latin2": &tabLatin2} {
			s, bad := decodeTable(raw, tab)
			valid(name, s, bad)
			if utf8.RuneCountInString(s) != len(raw) {
				t.Errorf("%s: %d bytes became %d characters", name, len(raw), utf8.RuneCountInString(s))
			}
		}
		s, bad = decodeUTF8(raw)
		valid("UTF-8", s, bad)
		if utf8.Valid(raw) && (s != string(raw) || bad != 0) {
			t.Errorf("valid UTF-8 was changed")
		}
		for _, be := range []bool{false, true} {
			rep := &repairLog{}
			if s := decodeUTF16(raw, be, rep); !utf8.ValidString(s) {
				t.Errorf("UTF-16 gives invalid text")
			}
		}
		_ = anselPlausible(raw)
		_, _ = looksUTF16(raw)
		h := sniffHeader(raw)
		d := classifyDeclared(h.char)
		if cp := guessCodePage(raw, d, h.hungarian); cp != charset1250 && cp != charset1252 && cp != charsetLatin2 {
			t.Errorf("guessCodePage = %q", cp)
		} else if cp == charsetLatin2 && d == decl1250 {
			t.Errorf("a declared Windows-1250 was overruled")
		}
		// Mending cut characters only moves bytes from the end of a line
		// to the CONC line below: nothing is added and nothing is lost.
		for _, m := range []struct {
			tail  splitTail
			joins splitJoins
		}{{utf8Tail, utf8Joins}, {anselTail, anselJoins}} {
			out, n, line := mendSplitChars(raw, m.tail, m.joins)
			var count [256]int
			for _, c := range raw {
				count[c]++
			}
			for _, c := range out {
				count[c]--
			}
			if len(out) != len(raw) || count != [256]int{} {
				t.Errorf("mending changed the bytes: %q -> %q", raw, out)
			}
			if (n == 0) != (line == 0) || n == 0 && !bytes.Equal(out, raw) || n < 0 {
				t.Errorf("mended %d at line %d: %q -> %q", n, line, raw, out)
			}
			if lines := func(b []byte) int { return bytes.Count(b, []byte("\n")) + bytes.Count(b, []byte("\r")) }; lines(out) != lines(raw) {
				t.Errorf("mending changed the lines: %q -> %q", raw, out)
			}
		}
		rep := &repairLog{}
		if text, err := decodeText(raw, rep); err != nil {
			if !errors.Is(err, ErrCharset) {
				t.Errorf("decodeText: %v", err)
			}
		} else if !utf8.ValidString(text) {
			t.Errorf("decodeText gives invalid text")
		}
		for _, fld := range []Field{FieldLine, FieldName, FieldPlace, FieldNote, {MaxRunes: 3}, {Multiline: true, MaxRunes: 5}} {
			cleanProperties(t, string(raw), fld)
		}
	})
}
