package gedcom

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const tinyDoc = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Anna /Papp/\n0 @I2@ INDI\n1 NAME Béla /Papp/\n0 @F1@ FAM\n1 HUSB @I2@\n1 WIFE @I1@\n0 TRLR\n"

func mustParse(t testing.TB, s string) *Document {
	t.Helper()
	doc, err := Parse([]byte(s))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

// Parse keeps every byte of a canonical document, however odd its values.
func TestParseSerializeIsExact(t *testing.T) {
	for _, s := range []string{
		tinyDoc,
		"0 HEAD\n0 TRLR\n",
		"0 HEAD\n1 NOTE  two leading spaces\n1 NOTE trailing spaces   \n1 NOTE \n1 NOTE  \n1 BIRT \n0 TRLR\n",
		"0 HEAD\n1 NOTE tab\tinside\n1 _lower x\n1 Mixed x\n1 123 digits as tag\n0 TRLR\n",
		"0 HEAD\n0 @a.b-c:d!e@ _X value on the record line\n1 @sub@ ODD xref below level 0\n0 NOXREF\n0 TRLR\n1 NOTE below the trailer\n",
		"0 HEAD\n1 A\n2 B\n3 C\n4 D\n5 E\n6 F\n7 G\n8 H\n9 I\n10 J\n11 K\n1 L\n0 TRLR\n",
		"0 HEAD\n1 NOTE @@ @ @@@ @#DJULIAN@ @I1@ @\n1 FAMS @F1@\n1 FAMS  @F1@ \n0 TRLR\n",
		"0 HEAD\n1 NOTE " + strings.Repeat("x", MaxLineLen-len("1 NOTE \n")) + "\n0 TRLR\n", // exactly 255 bytes with its line end
	} {
		doc, err := Parse([]byte(s))
		if err != nil {
			t.Errorf("Parse(%.50q): %v", s, err)
			continue
		}
		if got := string(doc.Serialize()); got != s {
			t.Errorf("round trip changed the text:\n got %q\nwant %q", got, s)
		}
		if got := string(doc.Clone().Serialize()); got != s {
			t.Errorf("clone serializes differently: %q", got)
		}
	}
}

// Parse accepts canonical form only.
func TestParseRejectsNonCanonical(t *testing.T) {
	for _, c := range []struct {
		name, in string
	}{
		{"empty", ""},
		{"no final newline", "0 HEAD\n0 TRLR"},
		{"crlf", "0 HEAD\r\n0 TRLR\r\n"},
		{"cr inside", "0 HEAD\n1 NOTE a\rb\n0 TRLR\n"},
		{"byte order mark", "\ufeff0 HEAD\n0 TRLR\n"},
		{"blank line", "0 HEAD\n\n0 TRLR\n"},
		{"leading space", " 0 HEAD\n0 TRLR\n"},
		{"two spaces after level", "0  HEAD\n0 TRLR\n"},
		{"tab after level", "0\tHEAD\n0 TRLR\n"},
		{"leading zero", "00 HEAD\n0 TRLR\n"},
		{"three digit level", "0 HEAD\n100 X\n0 TRLR\n"},
		{"level jump", "0 HEAD\n2 VERS 5.5.1\n0 TRLR\n"},
		{"first line not level 0", "1 HEAD\n0 TRLR\n"},
		{"no tag", "0 HEAD\n1 \n0 TRLR\n"},
		{"no level", "0 HEAD\nNOTE x\n0 TRLR\n"},
		{"bad tag character", "0 HEAD\n1 NÉV x\n0 TRLR\n"},
		{"tag too long", "0 HEAD\n1 " + strings.Repeat("A", 32) + "\n0 TRLR\n"},
		{"xref unterminated", "0 HEAD\n0 @I1 INDI\n0 TRLR\n"},
		{"xref empty", "0 HEAD\n0 @@ INDI\n0 TRLR\n"},
		{"xref with space", "0 HEAD\n0 @I 1@ INDI\n0 TRLR\n"},
		{"xref without tag", "0 HEAD\n0 @I1@\n0 TRLR\n"},
		{"xref too long", "0 HEAD\n0 @" + strings.Repeat("I", 65) + "@ INDI\n0 TRLR\n"},
		{"control character", "0 HEAD\n1 NOTE a\x00b\n0 TRLR\n"},
		{"delete character", "0 HEAD\n1 NOTE a\x7fb\n0 TRLR\n"},
		{"invalid utf-8", "0 HEAD\n1 NOTE a\xffb\n0 TRLR\n"},
		{"no head", "0 @I1@ INDI\n0 TRLR\n"},
		{"head with xref", "0 @H@ HEAD\n0 TRLR\n"},
		{"no trailer", "0 HEAD\n0 @I1@ INDI\n"},
		{"only head", "0 HEAD\n"},
		{"two heads", "0 HEAD\n0 HEAD\n0 TRLR\n"},
		{"trailer in the middle", "0 HEAD\n0 TRLR\n0 @I1@ INDI\n0 TRLR\n"},
		{"duplicate xref", "0 HEAD\n0 @I1@ INDI\n0 @I1@ INDI\n0 TRLR\n"},
		// GEDCOM's 255 bytes hold for canonical text: a tree.ged put in
		// place by hand must not smuggle longer lines past Import.
		{"line of 256 bytes", "0 HEAD\n1 NOTE " + strings.Repeat("x", MaxLineLen-len("1 NOTE \n")+1) + "\n0 TRLR\n"},
		{"very long line", "0 HEAD\n1 NOTE " + strings.Repeat("hosszú sor ", 200) + "\n0 TRLR\n"},
	} {
		doc, err := Parse([]byte(c.in))
		if err == nil {
			t.Errorf("%s: accepted, serializes to %q", c.name, doc.Serialize())
			continue
		}
		if !errors.Is(err, ErrSyntax) {
			t.Errorf("%s: error %v is not ErrSyntax", c.name, err)
		}
		var se *SyntaxError
		if !errors.As(err, &se) || se.Reason == "" {
			t.Errorf("%s: error %v is not a *SyntaxError with a reason", c.name, err)
		}
	}
}

func TestLimits(t *testing.T) {
	lim := Limits{MaxBytes: 1000, MaxLineBytes: 40, MaxDepth: 3, MaxRecords: 5, MaxLines: 20}
	head := "0 HEAD\n1 CHAR UTF-8\n"
	for _, c := range []struct {
		name string
		in   string
		kind LimitKind
		line int
	}{
		{"file size", head + strings.Repeat("0 @I1@ INDI\n", 90), LimitFileSize, 0},
		{"line length", head + "1 NOTE " + strings.Repeat("x", 40) + "\n0 TRLR\n", LimitLineLength, 3},
		{"depth", head + "0 @I1@ INDI\n1 A\n2 B\n3 C\n4 D\n0 TRLR\n", LimitDepth, 7},
		{"records", head + "0 @I1@ A\n0 @I2@ A\n0 @I3@ A\n0 @I4@ A\n0 @I5@ A\n0 TRLR\n", LimitRecords, 7},
		{"lines", head + "0 @I1@ INDI\n" + strings.Repeat("1 NOTE x\n", 18) + "0 TRLR\n", LimitLines, 21},
	} {
		for _, fn := range []string{"Parse", "Import"} {
			var err error
			if fn == "Parse" {
				_, err = ParseWithLimits([]byte(c.in), lim)
			} else {
				_, _, err = ImportWithLimits([]byte(c.in), lim)
			}
			var le *LimitError
			if !errors.As(err, &le) || !errors.Is(err, ErrLimit) {
				t.Errorf("%s/%s: error %v, want a *LimitError", fn, c.name, err)
				continue
			}
			if le.Kind != c.kind || le.Line != c.line {
				t.Errorf("%s/%s: got %s at line %d, want %s at line %d", fn, c.name, le.Kind, le.Line, c.kind, c.line)
			}
			if le.Max == 0 || le.Error() == "" {
				t.Errorf("%s/%s: incomplete error %+v", fn, c.name, le)
			}
		}
	}
	// Exactly at the limits is fine.
	ok := head + "0 @I1@ INDI\n1 A\n2 B\n3 C " + strings.Repeat("x", 36) + "\n0 @I2@ A\n0 @I3@ A\n0 TRLR\n"
	if _, err := ParseWithLimits([]byte(ok), lim); err != nil {
		t.Errorf("at the limits: %v", err)
	}
	if _, _, err := ImportWithLimits([]byte(ok), lim); err != nil {
		t.Errorf("at the limits: %v", err)
	}
	// The documented default limits.
	d := DefaultLimits()
	if d.MaxBytes != 20<<20 || d.MaxLineBytes != 64<<10 || d.MaxDepth != 32 || d.MaxRecords != 200000 || d.MaxLines != 1000000 {
		t.Errorf("default limits changed: %+v", d)
	}
	// A continuation line that Import has to invent counts for the depth too.
	deep := "0 HEAD\n1 A\n2 B\n3 C\nfolytatás\n0 TRLR\n"
	if _, _, err := ImportWithLimits([]byte(deep), lim); !errors.Is(err, ErrLimit) {
		t.Errorf("invented CONT below the depth limit: %v", err)
	}
	long := "0 HEAD\n1 A\n2 B\n3 NOTE " + strings.Repeat("x", 300) + "\n0 TRLR\n"
	big := lim
	big.MaxLineBytes = 1000
	if _, _, err := ImportWithLimits([]byte(long), big); !errors.Is(err, ErrLimit) {
		t.Errorf("CONC below the depth limit: %v", err)
	}
}

func TestDocumentRecords(t *testing.T) {
	doc := mustParse(t, tinyDoc)
	if doc.Len() != 5 || doc.Head().Tag() != "HEAD" {
		t.Fatalf("Len %d", doc.Len())
	}
	if doc.Record("I2").ChildText("NAME") != "Béla /Papp/" || doc.Record("nope") != nil || doc.Record("") != nil {
		t.Error("Record lookup")
	}
	if got := doc.RecordsWithTag("INDI"); len(got) != 2 || got[0].Xref() != "I1" || got[1].Xref() != "I2" {
		t.Errorf("RecordsWithTag: %v", got)
	}
	if doc.IndexOf("I1") != 1 || doc.IndexOf("F1") != 3 || doc.IndexOf("x") != -1 {
		t.Error("IndexOf")
	}

	// Add goes before TRLR.
	rec, err := NewRecord("I3", "INDI")
	if err != nil {
		t.Fatal(err)
	}
	rec.Add(NewName("Csilla", "Papp"))
	if err := doc.Add(rec); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(tinyDoc, "0 TRLR\n", "0 @I3@ INDI\n1 NAME Csilla /Papp/\n2 GIVN Csilla\n2 SURN Papp\n0 TRLR\n", 1)
	if got := string(doc.Serialize()); got != want {
		t.Errorf("after Add:\n%s", got)
	}

	// What Add refuses.
	dup, _ := NewRecord("I3", "INDI")
	noXref := NewNode("INDI")
	child := rec.Child("NAME")
	trlr, _ := NewRecord("T1", "TRLR")
	for name, r := range map[string]*Node{"duplicate": dup, "no xref": noXref, "not a record": child, "trailer": trlr, "nil": nil} {
		if err := doc.Add(r); err == nil {
			t.Errorf("Add accepted %s", name)
		}
	}
	if err := doc.InsertAt(0, dup); err == nil {
		t.Error("InsertAt(0) accepted: HEAD must stay first")
	}
	if err := doc.InsertAt(doc.Len(), dup); err == nil {
		t.Error("InsertAt(Len) accepted: TRLR must stay last")
	}

	// Remove and put back in the same place: byte-identical (undo of a delete).
	before := string(doc.Serialize())
	at := doc.IndexOf("I2")
	gone := doc.Remove("I2")
	if gone == nil || doc.Record("I2") != nil || doc.Remove("I2") != nil {
		t.Fatal("Remove")
	}
	if strings.Contains(string(doc.Serialize()), "Béla") {
		t.Error("removed record still written")
	}
	back, err := ParseRecord(gone.String())
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.InsertAt(at, back); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Serialize()); got != before {
		t.Errorf("remove + insert is not the identity:\n%s", got)
	}

	// Replace swaps a record in place (undo of an edit).
	old := doc.Record("I1").String()
	edited := doc.Record("I1").Clone()
	edited.Child("NAME").SetText("Annamária /Papp/", FieldLine)
	if err := doc.Replace(edited); err != nil {
		t.Fatal(err)
	}
	if doc.Record("I1") != edited || !strings.Contains(string(doc.Serialize()), "Annamária") {
		t.Error("Replace")
	}
	restored, _ := ParseRecord(old)
	if err := doc.Replace(restored); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Serialize()); got != before {
		t.Errorf("replace back is not the identity:\n%s", got)
	}
	missing, _ := NewRecord("I99", "INDI")
	if err := doc.Replace(missing); err == nil {
		t.Error("Replace of a missing record accepted")
	}
}

func TestCloneIsIndependent(t *testing.T) {
	doc := mustParse(t, tinyDoc)
	c := doc.Clone()
	c.Record("I1").Child("NAME").SetText("Más /Név/", FieldLine)
	c.Remove("I2")
	if got := string(doc.Serialize()); got != tinyDoc {
		t.Errorf("editing the clone changed the original:\n%s", got)
	}
	if c.Record("I1") == doc.Record("I1") || c.Len() != doc.Len()-1 {
		t.Error("clone shares records")
	}
	if c.Record("I1").Child("NAME").Parent() != c.Record("I1") {
		t.Error("clone has wrong parents")
	}
}

func TestParseRecord(t *testing.T) {
	src := "0 @I1@ INDI\n1 NAME Anna /Papp/\n2 GIVN Anna\n1 BIRT \n2 DATE 1900\n"
	rec, err := ParseRecord(src)
	if err != nil {
		t.Fatal(err)
	}
	if rec.String() != src || rec.Xref() != "I1" || rec.Len() != 2 {
		t.Errorf("got %q", rec.String())
	}
	if rec.Child("BIRT").String() != "0 BIRT \n1 DATE 1900\n" {
		t.Errorf("a sub-node prints from level 0: %q", rec.Child("BIRT").String())
	}
	for _, bad := range []string{"", "0 @I1@ INDI", "1 NAME x\n", "0 @I1@ INDI\n0 @I2@ INDI\n", "0 @I1@ INDI\n2 X\n", "0 @I1@ INDI\r\n", "0 @I1@ INDI\n1 NOTE \xff\n"} {
		if _, err := ParseRecord(bad); !errors.Is(err, ErrSyntax) {
			t.Errorf("ParseRecord(%q) = %v, want ErrSyntax", bad, err)
		}
	}
}

func TestNodeTree(t *testing.T) {
	rec, _ := NewRecord("I1", "INDI")
	name := rec.Add(NewName("Anna", "Papp"))
	birt := rec.Add(NewNode("BIRT"))
	birt.AddText("DATE", "1900", FieldLine)
	plac := birt.AddText("PLAC", "Pécs", FieldPlace)
	if _, err := rec.AddPointer("FAMS", "F1"); err != nil {
		t.Fatal(err)
	}
	rec.Insert(0, NewText("_UID", "ABC", FieldLine))
	rec.Insert(99, NewText("NOTE", "végére", FieldNote))
	rec.Insert(-5, NewNode("_FIRST"))
	want := "0 @I1@ INDI\n1 _FIRST\n1 _UID ABC\n1 NAME Anna /Papp/\n2 GIVN Anna\n2 SURN Papp\n1 BIRT\n2 DATE 1900\n2 PLAC Pécs\n1 FAMS @F1@\n1 NOTE végére\n"
	if got := rec.String(); got != want {
		t.Fatalf("got:\n%s", got)
	}
	if rec.Child("BIRT", "PLAC") != plac || rec.Child("BIRT", "NOPE") != nil || rec.Child() != nil || rec.Child("NOPE", "PLAC") != nil {
		t.Error("Child")
	}
	if rec.ChildText("BIRT", "DATE") != "1900" || rec.ChildText("DEAT", "DATE") != "" {
		t.Error("ChildText")
	}
	if plac.Parent() != birt || birt.Parent() != rec || rec.Parent() != nil {
		t.Error("Parent")
	}
	if rec.Index(birt) != 3 || rec.Index(plac) != -1 || rec.Len() != 6 {
		t.Error("Index / Len")
	}
	kids := rec.Children()
	kids[0] = nil
	if rec.Children()[0] == nil {
		t.Error("Children returned the internal slice")
	}

	// Moving a subtree: remove, then add elsewhere; levels follow.
	if !birt.Remove(plac) || birt.Remove(plac) || plac.Parent() != nil {
		t.Error("Remove")
	}
	name.Add(plac)
	if !strings.Contains(rec.String(), "1 NAME Anna /Papp/\n2 GIVN Anna\n2 SURN Papp\n2 PLAC Pécs\n1 BIRT\n2 DATE 1900\n") {
		t.Errorf("after move:\n%s", rec.String())
	}
	rec.AddText("NOTE", "második", FieldNote)
	if n := rec.RemoveAll("NOTE"); n != 2 || rec.Child("NOTE") != nil {
		t.Errorf("RemoveAll = %d", n)
	}
	if !rec.Equal(rec.Clone()) || rec.Equal(birt) || rec.Clone().Parent() != nil {
		t.Error("Equal / Clone")
	}

	// A node lives in one place.
	for name, fn := range map[string]func(){
		"second parent": func() { rec.Add(plac) },
		"below itself":  func() { birt.Add(rec) },
		"itself":        func() { rec.Add(rec) },
		"nil":           func() { rec.Add(nil) },
		"bad tag":       func() { NewNode("NA ME") },
		"empty tag":     func() { NewNode("") },
		"newline tag":   func() { NewText("NOTE\n0 @I9@ INDI", "x", FieldLine) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		}()
	}
}

func TestRemoveAllAndInsertAll(t *testing.T) {
	text := "0 HEAD\n1 CHAR UTF-8\n0 @I1@ INDI\n0 @I2@ INDI\n0 @F1@ FAM\n0 @I3@ INDI\n0 @N1@ NOTE x\n0 TRLR\n"
	doc, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	recs, at := doc.RemoveAll([]string{"N1", "I1", "X9", "I3", "I1"})
	if len(recs) != 3 || recs[0].Xref() != "I1" || recs[1].Xref() != "I3" || recs[2].Xref() != "N1" ||
		!reflect.DeepEqual(at, []int{1, 4, 5}) {
		t.Fatalf("removed %v at %v", recs, at)
	}
	if got := string(doc.Serialize()); got != "0 HEAD\n1 CHAR UTF-8\n0 @I2@ INDI\n0 @F1@ FAM\n0 TRLR\n" {
		t.Fatalf("after RemoveAll:\n%s", got)
	}
	if doc.Record("I1") != nil || doc.Record("I2") == nil {
		t.Fatalf("index not updated")
	}
	if err := doc.InsertAll(recs[:2], []int{4, 1}); err == nil {
		t.Fatalf("positions out of order accepted")
	}
	if err := doc.InsertAll(recs, at); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Serialize()); got != text {
		t.Fatalf("after InsertAll:\n%s", got)
	}
	if doc.Record("N1") == nil || doc.InsertAll(recs[:1], []int{1}) == nil {
		t.Fatalf("index not updated, or a record inserted twice")
	}
}

func TestNodeInsertAll(t *testing.T) {
	rec, err := ParseRecord("0 @I1@ INDI\n1 NAME A /B/\n1 FAMS @F1@\n")
	if err != nil {
		t.Fatal(err)
	}
	var lines []*Node
	for _, f := range []string{"F2", "F3"} {
		n, _ := NewPointer("FAMC", f)
		lines = append(lines, n)
	}
	rec.InsertAll(1, lines)
	if got := rec.String(); got != "0 @I1@ INDI\n1 NAME A /B/\n1 FAMC @F2@\n1 FAMC @F3@\n1 FAMS @F1@\n" {
		t.Fatalf("got\n%s", got)
	}
	if lines[0].Parent() != rec {
		t.Fatalf("parent not set")
	}
	defer func() {
		if recover() == nil {
			t.Fatalf("a line that has a parent was inserted again")
		}
	}()
	rec.InsertAll(0, lines[:1])
}
