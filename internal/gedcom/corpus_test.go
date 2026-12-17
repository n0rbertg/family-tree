package gedcom

import (
	"bytes"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

// The corpus lives in testdata/gedcom at the root of the repository; its
// README says where each file comes from.
const corpusDir = "../../testdata/gedcom"

// -dump-golden prints what Import makes of every corpus file, base64 encoded,
// instead of comparing. Used once to create ancestry.want.ged and
// long-lines.want.ged, which were then checked by eye.
var dumpGolden = flag.Bool("dump-golden", false, "print the canonical form of the corpus files instead of comparing")

type corpusCase struct {
	file    string
	want    string   // file holding the expected canonical bytes; "" = the file is canonical already
	repairs []string // expected repairs, see repairString
	err     error    // expected error
}

var corpus = []corpusCase{
	// Dialects of the programs relatives are likely to export from.
	{file: "gramps.ged"},
	{file: "webtrees.ged", want: "webtrees.want.ged", repairs: []string{"line-endings x1"}},
	{file: "myheritage.ged", want: "myheritage.want.ged", repairs: []string{"bom x1", "line-endings x1"}},
	{file: "rootsmagic.ged", want: "rootsmagic.want.ged", repairs: []string{"bom x1", "line-endings x1"}},
	{file: "ancestry.ged", want: "ancestry.want.ged", repairs: []string{
		"no-level x4 @41", "line-endings x1", "long-lines x2"}},

	// One text in every character set: all must give enc-utf8.ged.
	{file: "enc-utf8.ged"},
	{file: "enc-utf8-bom.ged", want: "enc-utf8.ged", repairs: []string{"bom x1", "line-endings x1"}},
	{file: "enc-utf8-nfd.ged", want: "enc-utf8.ged", repairs: []string{"unicode-form x1"}},
	{file: "enc-utf16le.ged", want: "enc-utf8.ged", repairs: []string{
		"charset x1 UTF-16LE", "line-endings x1", "head-char x1 UNICODE"}},
	{file: "enc-utf16be.ged", want: "enc-utf8.ged", repairs: []string{
		"charset x1 UTF-16BE", "head-char x1 UNICODE"}},
	{file: "enc-utf16le-nobom.ged", want: "enc-utf8.ged", repairs: []string{
		"charset x1 UTF-16LE", "head-char x1 UNICODE"}},
	{file: "enc-ansel.ged", want: "enc-utf8.ged", repairs: []string{
		"charset x1 ANSEL", "line-endings x1", "head-char x1 ANSEL"}},
	{file: "enc-cp1250.ged", want: "enc-utf8.ged", repairs: []string{
		"charset x1 Windows-1250", "line-endings x1", "head-char x1 ANSI"}},
	{file: "enc-cp1250-declared.ged", want: "enc-utf8.ged", repairs: []string{
		"charset x1 Windows-1250", "head-char x1 WINDOWS-1250"}},
	{file: "enc-cp1250-as-ansel.ged", want: "enc-utf8.ged", repairs: []string{
		"charset-mismatch x1 ANSEL -> Windows-1250", "charset x1 Windows-1250", "line-endings x1", "head-char x1 ANSEL"}},
	{file: "enc-cp1250-as-utf8.ged", want: "enc-utf8.ged", repairs: []string{
		"charset-mismatch x1 UTF-8 -> Windows-1250", "charset x1 Windows-1250"}},
	{file: "enc-cp1252.ged", want: "enc-cp1252.want.ged", repairs: []string{
		"charset x1 Windows-1252", "line-endings x1", "head-char x1 ANSI"}},

	// Characters cut in two by a line wrap, and letters cut off from their
	// accents by one.
	{file: "split-utf8.ged", want: "split-utf8.want.ged", repairs: []string{"split-chars x5 @9"}},
	{file: "split-ansel.ged", want: "split-ansel.want.ged", repairs: []string{
		"split-chars x3 @9", "charset x1 ANSEL", "invalid-bytes x1", "line-endings x1", "head-char x1 ANSEL"}},
	{file: "nfd-conc.ged", want: "nfd-conc.want.ged", repairs: []string{"unicode-form x1"}},

	// Torture files.
	{file: "conc-cont.ged"},
	{file: "at-signs.ged"},
	{file: "custom-tags.ged"},
	{file: "long-lines.ged", want: "long-lines.want.ged", repairs: []string{"long-lines x6"}},
	{file: "duplicate-xrefs.ged", want: "duplicate-xrefs.want.ged", repairs: []string{
		"duplicate-xref x1 @12 @I1@ -> @I10@",
		"duplicate-xref x1 @19 @F1@ -> @F2@",
		"duplicate-xref x1 @23 @UUID-0001@ -> @X1@"}},
	{file: "head-55.ged", want: "head-55.want.ged", repairs: []string{"line-endings x1", "head-char x1 ANSEL"}},
	{file: "no-trailer.ged", want: "no-trailer.want.ged", repairs: []string{"missing-trailer x1"}},
	{file: "mac-cr.ged", want: "mac-cr.want.ged", repairs: []string{"line-endings x1"}},
	{file: "damaged.ged", want: "damaged.want.ged", repairs: []string{
		"control-chars x3 @12", "leading-space x2 @1", "spacing x4 @2", "blank-lines x1 @5",
		"level-jump x3 @9", "after-trailer x1"}},
	{file: "gedcom7.ged", err: ErrGedcom7},
}

// repairString is the compact form the tables in the tests use:
// "code xCOUNT[ @LINE][ detail]".
func repairString(r Repair) string {
	s := fmt.Sprintf("%s x%d", r.Code, r.Count)
	if r.Line > 0 {
		s += fmt.Sprintf(" @%d", r.Line)
	}
	if r.Detail != "" {
		s += " " + r.Detail
	}
	return s
}

func repairStrings(reps []Repair) []string {
	var out []string
	for _, r := range reps {
		out = append(out, repairString(r))
	}
	return out
}

func readCorpus(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(corpusDir, name))
	if err != nil {
		t.Fatalf("corpus file: %v", err)
	}
	return b
}

// checkCanonical checks everything that must hold for a document Import
// returned: lines within the length limit, exact round trip through Parse,
// and a second Import that changes nothing and repairs nothing.
func checkCanonical(t testing.TB, canonical []byte) {
	t.Helper()
	for i, line := range bytes.SplitAfter(canonical, []byte("\n")) {
		if len(line) > MaxLineLen {
			t.Errorf("line %d is %d bytes long (limit %d): %.60q...", i+1, len(line), MaxLineLen, line)
		}
	}
	doc, err := Parse(canonical)
	if err != nil {
		t.Fatalf("Parse of canonical output: %v", err)
	}
	if again := doc.Serialize(); !bytes.Equal(again, canonical) {
		t.Fatalf("Serialize(Parse(x)) != x\n%s", firstDiff(again, canonical))
	}
	doc2, reps, err := Import(canonical)
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	if len(reps) != 0 {
		t.Errorf("second Import reported repairs: %q", repairStrings(reps))
	}
	if again := doc2.Serialize(); !bytes.Equal(again, canonical) {
		t.Fatalf("Import is not idempotent\n%s", firstDiff(again, canonical))
	}
}

func firstDiff(got, want []byte) string {
	g := strings.Split(string(got), "\n")
	w := strings.Split(string(want), "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return fmt.Sprintf("first difference at line %d:\n got  %q\n want %q", i+1, gl, wl)
		}
	}
	return "no difference"
}

func TestCorpus(t *testing.T) {
	for _, c := range corpus {
		t.Run(c.file, func(t *testing.T) {
			raw := readCorpus(t, c.file)
			doc, reps, err := Import(raw)
			if c.err != nil {
				if !errors.Is(err, c.err) {
					t.Fatalf("Import error = %v, want %v", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Import: %v", err)
			}
			got := doc.Serialize()
			if *dumpGolden {
				fmt.Printf("GOLDEN %s %s\n", c.file, base64.StdEncoding.EncodeToString(got))
				for _, r := range reps {
					fmt.Printf("REPAIR %s %s\n", c.file, repairString(r))
				}
				return
			}
			want := raw
			if c.want != "" {
				want = readCorpus(t, c.want)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("canonical form differs from %s\n%s", c.want, firstDiff(got, want))
			}
			if gotReps := repairStrings(reps); !reflect.DeepEqual(gotReps, c.repairs) {
				t.Errorf("repairs:\n got  %q\n want %q", gotReps, c.repairs)
			}
			for _, r := range reps {
				if s := r.String(); s == "" || strings.Contains(s, "%!") {
					t.Errorf("bad repair text %q for %+v", s, r)
				}
			}
			checkCanonical(t, got)
		})
	}
}

// Every .ged file in the corpus is either a case or the expected result of
// one, so a file added to the folder cannot be forgotten.
func TestCorpusIsComplete(t *testing.T) {
	known := map[string]bool{}
	for _, c := range corpus {
		known[c.file] = true
		if c.want != "" {
			known[c.want] = true
		}
	}
	entries, err := os.ReadDir(corpusDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".ged") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) < 30 {
		t.Errorf("only %d corpus files found in %s", len(names), corpusDir)
	}
	for _, n := range names {
		if !known[n] {
			t.Errorf("%s is not in the corpus table", n)
		}
	}
}

// The expected results are canonical themselves.
func TestCorpusWantFilesAreCanonical(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range corpus {
		name := c.want
		if name == "" && c.err == nil {
			name = c.file
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		t.Run(name, func(t *testing.T) {
			checkCanonical(t, readCorpus(t, name))
		})
	}
}

func mustImport(t testing.TB, name string) *Document {
	t.Helper()
	doc, _, err := Import(readCorpus(t, name))
	if err != nil {
		t.Fatalf("Import %s: %v", name, err)
	}
	return doc
}

// What the tricky CONC and CONT lines of conc-cont.ged mean.
func TestCorpusContinuationLines(t *testing.T) {
	doc := mustImport(t, "conc-cont.ged")
	if got, want := doc.Record("N1").Text(), "Első sor a rekord sorában, folytatás szóközzel az elején.\nMásodik sor.\n\nNegyedik sor egy üres után."; got != want {
		t.Errorf("N1 = %q, want %q", got, want)
	}
	indi := doc.Record("I1")
	nm := ReadName(indi.Child("NAME"))
	if nm.Given != "Hosszúnevű Árvíztűrő Tükörfúró" || nm.Surname != "Nagykőrösi-Kiskunfélegyházi" {
		t.Errorf("name split over CONC = %+v", nm)
	}
	notes := indi.ChildrenWithTag("NOTE")
	wantNotes := []string{
		"szó közepén törve, szóköz a végén és utána.",
		"e-mail: valaki@example.hu (a kukac a törésnél)",
		"\nÜres első sor után szöveg.",
		"  három szóközzel kezdődik\n  és a folytatás is",
		"Csak CONT-ok:\n\n",
		"@N1@",
		"CONC a többi sor között is: ez is a szöveg része.",
	}
	if len(notes) != len(wantNotes) {
		t.Fatalf("%d notes, want %d", len(notes), len(wantNotes))
	}
	for i, n := range notes {
		if got := n.Text(); got != wantNotes[i] {
			t.Errorf("note %d = %q, want %q", i, got, wantNotes[i])
		}
	}
	if p := notes[5].Pointer(); p != "N1" {
		t.Errorf("pointer note = %q", p)
	}
}

func TestCorpusAtSigns(t *testing.T) {
	doc := mustImport(t, "at-signs.ged")
	indi := doc.Record("I1")
	checks := []struct {
		node    *Node
		text    string
		pointer string
	}{
		{indi.Child("BIRT", "DATE"), "@#DJULIAN@ 12 FEB 1701", ""},
		{indi.Child("EMAIL"), "beno@racz.example", ""},
		{indi.ChildrenWithTag("NOTE")[0], "Egyetlen kukac: info@example.hu (régi programok nem duplázzák).", ""},
		{indi.ChildrenWithTag("NOTE")[1], "@I2@ nem mutató, csak szöveg; ez sem: @ és ez sem: @@.", ""},
		{indi.ChildrenWithTag("NOTE")[2], "@", ""},
		{indi.Child("FAMS"), " @F1@ ", "F1"},
		{indi.Child("FAMC"), "@F 1@", ""},
		{indi.Child("ASSO"), "@I1@", "I1"},
	}
	for _, c := range checks {
		if got := c.node.Text(); got != c.text {
			t.Errorf("%s text = %q, want %q", c.node.Tag(), got, c.text)
		}
		if got := c.node.Pointer(); got != c.pointer {
			t.Errorf("%s pointer = %q, want %q", c.node.Tag(), got, c.pointer)
		}
	}
	// A calendar escape is not one of the simple dates: kept verbatim, and
	// writing it back unchanged must not double its @ signs.
	date := indi.Child("BIRT", "DATE")
	d := ParseDate(date.Text())
	if !d.IsVerbatim() || d.ApproxYear() != 1701 {
		t.Errorf("julian date = %+v", d)
	}
	if SetDate(date, d) {
		t.Error("SetDate rewrote an unchanged verbatim date")
	}
	if date.Value() != "@#DJULIAN@ 12 FEB 1701" {
		t.Errorf("value = %q", date.Value())
	}
}

// Names and dates as the five programs write them.
func TestCorpusDialectNamesAndDates(t *testing.T) {
	type nameWant struct {
		file, xref string
		names      []Name
	}
	for _, c := range []nameWant{
		{"gramps.ged", "I0002", []Name{
			{Given: "Erzsébet", Surname: "Szűcs", Full: "Erzsébet Szűcs"},
			{Type: "married", Given: "Kovács Jánosné", Full: "Kovács Jánosné"},
		}},
		{"webtrees.ged", "X2", []Name{
			{Type: "birth", Given: "Mária", Surname: "Nagy", Full: "Mária Nagy"},
			{Type: "married", Given: "Mária", Surname: "Kovács", Full: "Mária Kovács"},
		}},
		{"myheritage.ged", "I500001", []Name{
			{Given: "Borbála", Surname: "Takács", Full: "Borbála Takács"},
			{Type: "married", Given: "Borbála", Surname: "Juhász", Full: "Borbála Juhász"},
		}},
		{"rootsmagic.ged", "I2", []Name{
			{Given: "Sándor", Surname: "Molnár", Suffix: "id.", Full: "Sándor Molnár"},
		}},
		{"ancestry.ged", "I152384756101", []Name{
			{Given: "Mihály", Surname: "Varga", Full: "Mihály Varga"},
		}},
	} {
		doc := mustImport(t, c.file)
		rec := doc.Record(c.xref)
		if rec == nil {
			t.Errorf("%s: no record %s", c.file, c.xref)
			continue
		}
		if got := ReadNames(rec); !reflect.DeepEqual(got, c.names) {
			t.Errorf("%s %s names:\n got  %+v\n want %+v", c.file, c.xref, got, c.names)
		}
	}

	type dateWant struct {
		file, xref string
		path       []string
		date       Date
		year       int
	}
	for _, c := range []dateWant{
		{"gramps.ged", "I0001", []string{"BIRT", "DATE"}, Date{Year: 1946, Month: 3, Day: 3}, 1946},
		{"gramps.ged", "I0001", []string{"DEAT", "DATE"}, Date{Qual: About, Year: 2010}, 2010},
		{"gramps.ged", "I0002", []string{"BIRT", "DATE"}, Date{Year: 1948, Month: 6}, 1948},
		{"gramps.ged", "I0003", []string{"BIRT", "DATE"}, Date{Qual: Before, Year: 1972}, 1972},
		{"gramps.ged", "I0005", []string{"BIRT", "DATE"}, Date{Verbatim: "BET 1918 AND 1921"}, 1918},
		{"ancestry.ged", "I152384756101", []string{"BIRT", "DATE"}, Date{Qual: About, Year: 1897}, 1897},
		{"ancestry.ged", "I152384756101", []string{"DEAT", "DATE"}, Date{Year: 1962, Month: 1, Day: 14}, 1962},
		{"rootsmagic.ged", "I2", []string{"BIRT", "DATE"}, Date{Qual: About, Year: 1935}, 1935},
		{"rootsmagic.ged", "I3", []string{"BIRT", "DATE"}, Date{Verbatim: "FROM 1938 TO 1939"}, 1938},
		{"myheritage.ged", "I500001", []string{"BIRT", "DATE"}, Date{Year: 1931, Month: 2, Day: 22}, 1931},
	} {
		doc := mustImport(t, c.file)
		got := ParseDate(doc.Record(c.xref).ChildText(c.path...))
		if got != c.date || got.ApproxYear() != c.year {
			t.Errorf("%s %s %v = %+v (year %d), want %+v (year %d)", c.file, c.xref, c.path, got, got.ApproxYear(), c.date, c.year)
		}
	}
}

// An edit changes the lines it targets and nothing else: every other line
// of the file, custom tags and odd spacing included, is written back as is.
func TestCorpusEditChangesOnlyTargetLines(t *testing.T) {
	for _, name := range []string{"custom-tags.ged", "gramps.ged", "rootsmagic.want.ged", "conc-cont.ged"} {
		before := readCorpus(t, name)
		doc, err := Parse(before)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		indi := doc.RecordsWithTag("INDI")[0]
		nameNode := indi.Child("NAME")
		oldLine := "1 NAME " + nameNode.Value()
		if !nameNode.SetText("Átírt /Név/", FieldLine) {
			t.Fatalf("%s: SetText reported no change", name)
		}
		bl := strings.Split(string(before), "\n")
		al := strings.Split(string(doc.Serialize()), "\n")
		// One block of lines was replaced: everything before and after it
		// must be the same.
		pre := 0
		for pre < len(bl) && pre < len(al) && bl[pre] == al[pre] {
			pre++
		}
		suf := 0
		for suf < len(bl)-pre && suf < len(al)-pre && bl[len(bl)-1-suf] == al[len(al)-1-suf] {
			suf++
		}
		removed := bl[pre : len(bl)-suf]
		added := al[pre : len(al)-suf]
		wantRemoved := []string{oldLine}
		if name == "conc-cont.ged" {
			// This name runs over a CONC line, which goes with it.
			wantRemoved = append(wantRemoved, "2 CONC házi/")
		}
		if !reflect.DeepEqual(removed, wantRemoved) {
			t.Errorf("%s: lines removed %q, want %q", name, removed, wantRemoved)
		}
		if !reflect.DeepEqual(added, []string{"1 NAME Átírt /Név/"}) {
			t.Errorf("%s: lines added %q", name, added)
		}
	}
}

// Damage done to a canonical file must be undone exactly: every canonical
// file of the corpus is re-encoded and roughed up in the ways foreign
// programs do it, and Import has to give back the original bytes.
func TestCorpusDamageIsUndone(t *testing.T) {
	seen := map[string]bool{}
	ran := map[string]int{} // how many files each kind of damage was tried on
	for _, c := range corpus {
		name := c.want
		if name == "" {
			name = c.file
		}
		if c.err != nil || seen[name] {
			continue
		}
		seen[name] = true
		canonical := readCorpus(t, name)
		text := string(canonical)
		lines := strings.SplitAfter(text, "\n")
		each := func(f func(line string) string) string {
			var b strings.Builder
			for _, l := range lines {
				if l != "" {
					b.WriteString(f(l))
				}
			}
			return b.String()
		}
		declared := func(char string) string {
			out, n := text, 0
			if doc, err := Parse(canonical); err == nil {
				if ch := doc.Head().Child("CHAR"); ch != nil {
					old := "1 CHAR " + ch.Value() + "\n"
					out, n = strings.Replace(text, old, "1 CHAR "+char+"\n", 1), 1
				}
			}
			if n == 0 {
				return "" // no CHAR line: Import would add one
			}
			return out
		}
		variants := map[string][]byte{
			"crlf":             []byte(strings.ReplaceAll(text, "\n", "\r\n")),
			"cr":               []byte(strings.ReplaceAll(text, "\n", "\r")),
			"no final newline": []byte(strings.TrimSuffix(text, "\n")),
			"bom":              []byte("\ufeff" + text),
			"indented":         []byte(each(func(l string) string { return "    " + l })),
			"tab indented":     []byte(each(func(l string) string { return "\t" + l })),
			"wide levels":      []byte(each(func(l string) string { return strings.Replace(l, " ", "   ", 1) })),
			"zero levels":      []byte(each(func(l string) string { return "0" + l })),
			"blank lines":      []byte(each(func(l string) string { return l + "\n" })),
			"no trailer":       []byte(strings.TrimSuffix(text, "0 TRLR\n")),
			"trailer twice":    []byte(text + "0 TRLR\n"),
			"ctrl-z":           []byte(text + "\x1a"),
			"nuls":             []byte(strings.ReplaceAll(text, "\n", "\x00\n")),
			"utf-16le":         utf16Bytes(strings.ReplaceAll(text, "\n", "\r\n"), false, true),
			"utf-16be":         utf16Bytes(text, true, true),
			"utf-16le no mark": utf16Bytes(text, false, false),
			"utf-16be no mark": utf16Bytes(text, true, false),
			"decomposed":       []byte(norm.NFD.String(text)),
		}
		// The Windows code pages, when the text fits into one.
		for cp, enc := range map[string]*charmap.Charmap{"cp1250": charmap.Windows1250, "cp1252": charmap.Windows1252} {
			for _, char := range []string{"ANSI", "ANSEL", "ASCII", "UTF-8", "IBM WINDOWS"} {
				b, err := enc.NewEncoder().Bytes([]byte(declared(char)))
				if err != nil || len(b) == 0 || isASCII(b) {
					continue
				}
				if char == "ANSEL" && len(text)-len(b) < 5 {
					// Fewer than five accented letters under a wrong
					// ANSEL header can pass for ANSEL; see anselPlausible.
					continue
				}
				variants[cp+" declared "+char] = b
			}
		}
		// ANSEL, when the text can be written in it.
		if b, ok := anselEncode(declared("ANSEL")); ok && len(b) > 0 && !isASCII(b) {
			variants["ansel"] = b
			variants["ansel, cr"] = bytes.ReplaceAll(b, []byte("\n"), []byte("\r"))
		}
		for what, raw := range variants {
			ran[what]++
			doc, _, err := Import(raw)
			if err != nil {
				t.Errorf("%s, %s: %v", name, what, err)
				continue
			}
			if got := doc.Serialize(); !bytes.Equal(got, canonical) {
				t.Errorf("%s, %s: not the original\n%s", name, what, firstDiff(got, canonical))
			}
		}
	}
	// The re-encoded variants are skipped for files they cannot express;
	// make sure that does not quietly become all of them.
	for what, min := range map[string]int{"crlf": 15, "utf-16le": 15, "ansel": 8, "cp1250 declared ANSI": 8, "cp1250 declared ANSEL": 5, "cp1252 declared ANSI": 3} {
		if ran[what] < min {
			t.Errorf("%q was tried on %d files only, want at least %d", what, ran[what], min)
		}
	}
	t.Logf("variants tried: %v", ran)
}

// anselEncode writes text as ANSEL, the diacritics before their letter. It
// reports false for text ANSEL has no bytes for.
func anselEncode(text string) ([]byte, bool) {
	spacing := map[rune]byte{}
	for b, r := range anselSpacing {
		if old, ok := spacing[r]; !ok || b < old {
			spacing[r] = b
		}
	}
	marks := map[rune]byte{}
	for b, r := range anselCombining {
		marks[r] = b
	}
	var out []byte
	runes := []rune(norm.NFD.String(text))
	for i := 0; i < len(runes); {
		base := runes[i]
		j := i + 1
		for j < len(runes) && marks[runes[j]] != 0 {
			out = append(out, marks[runes[j]])
			j++
		}
		switch b, ok := spacing[base]; {
		case base < 0x80:
			out = append(out, byte(base))
		case ok:
			out = append(out, b)
		default:
			return nil, false
		}
		i = j
	}
	return out, true
}
