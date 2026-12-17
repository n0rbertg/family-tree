package gedcom

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewDocument(t *testing.T) {
	doc := New()
	const want = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n0 TRLR\n"
	if got := string(doc.Serialize()); got != want {
		t.Errorf("New():\n%s", got)
	}
	checkCanonical(t, doc.Serialize())
}

func TestRegenerateHead(t *testing.T) {
	when := time.Date(2026, time.December, 12, 22, 45, 10, 0, time.FixedZone("CET", 3600))
	h := Header{System: "CSALADFA", Version: "1.0", Product: "Családfa", Time: when, Language: "Hungarian", SubmitterName: "Kovács család"}

	// An empty tree gets the complete header and the SUBM record.
	doc := New()
	if err := doc.RegenerateHead(h); err != nil {
		t.Fatal(err)
	}
	want := "0 HEAD\n1 SOUR CSALADFA\n2 VERS 1.0\n2 NAME Családfa\n1 DATE 12 DEC 2026\n2 TIME 21:45:10\n1 SUBM @SUBM1@\n" +
		"1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n1 LANG Hungarian\n" +
		"0 @SUBM1@ SUBM\n1 NAME Kovács család\n0 TRLR\n"
	if got := string(doc.Serialize()); got != want {
		t.Errorf("empty tree:\n got  %q\n want %q", got, want)
	}
	// A second run changes nothing.
	if err := doc.RegenerateHead(h); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Serialize()); got != want {
		t.Errorf("second run:\n%s", got)
	}
	checkCanonical(t, doc.Serialize())

	// Without a time the DATE the header has is left alone, so that saving
	// twice gives the same bytes.
	h.Time = time.Time{}
	if err := doc.RegenerateHead(h); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Serialize()); got != want {
		t.Errorf("without a time:\n%s", got)
	}

	// An imported header: what belongs to the other program goes, the
	// rest stays, in the order of the standard.
	src := "0 HEAD\n1 CHAR ANSEL\n2 VERS ANSI Z39.47-1985\n1 _CUSTOM megmarad\n2 _SUB ez is\n1 SOUR OTHER\n2 VERS 9\n2 CORP Other Inc.\n3 ADDR Somewhere\n" +
		"1 NOTE megjegyzés a fájlról\n2 CONT két sorban\n1 DEST ANSTFILE\n1 DATE 1 JAN 2001\n2 TIME 01:02:03\n1 FILE regi.ged\n1 GEDC\n2 VERS 5.5\n2 FORM LINEAGE-LINKED\n" +
		"1 SUBM @U1@\n1 COPR (c) valaki\n1 LANG English\n1 SOUR SECOND\n1 CHAR UTF-8\n1 PLAC\n2 FORM City, County\n1 SUBN @N1@\n" +
		"0 @I1@ INDI\n1 NAME János /Kovács/\n0 @U1@ SUBM\n1 NAME Régi Beküldő\n0 @U2@ SUBM\n1 NAME Másik\n0 @N1@ SUBN\n0 TRLR\n"
	doc = mustParse(t, src)
	if err := doc.RegenerateHead(Header{System: "CSALADFA", Version: "1.0"}); err != nil {
		t.Fatal(err)
	}
	want = "0 HEAD\n1 SOUR CSALADFA\n2 VERS 1.0\n1 DEST ANSTFILE\n1 DATE 1 JAN 2001\n2 TIME 01:02:03\n1 SUBM @U1@\n1 SUBN @N1@\n1 FILE regi.ged\n1 COPR (c) valaki\n" +
		"1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n1 LANG English\n1 PLAC\n2 FORM City, County\n1 NOTE megjegyzés a fájlról\n2 CONT két sorban\n" +
		"1 _CUSTOM megmarad\n2 _SUB ez is\n" +
		"0 @I1@ INDI\n1 NAME János /Kovács/\n0 @U1@ SUBM\n1 NAME Régi Beküldő\n0 @U2@ SUBM\n1 NAME Másik\n0 @N1@ SUBN\n0 TRLR\n"
	if got := string(doc.Serialize()); got != want {
		t.Errorf("imported header:\n got  %q\n want %q", got, want)
	}
	if err := doc.RegenerateHead(Header{System: "CSALADFA", Version: "1.0"}); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Serialize()); got != want {
		t.Errorf("imported header, second run:\n%s", got)
	}

	// Which SUBM record the header points to.
	for _, c := range []struct {
		name, src string
		h         Header
		subm      string
		created   bool
		wantErr   bool
	}{
		{"kept", "0 HEAD\n1 SUBM @U2@\n0 @U1@ SUBM\n0 @U2@ SUBM\n0 TRLR\n", Header{}, "U2", false, false},
		{"dangling pointer: first SUBM record", "0 HEAD\n1 SUBM @U9@\n0 @I1@ INDI\n0 @U1@ SUBM\n0 TRLR\n", Header{}, "U1", false, false},
		{"pointer to something else", "0 HEAD\n1 SUBM @I1@\n0 @I1@ INDI\n0 TRLR\n", Header{}, "SUBM1", true, false},
		{"asked for", "0 HEAD\n1 SUBM @U1@\n0 @U1@ SUBM\n0 @U2@ SUBM\n0 TRLR\n", Header{Submitter: "U2"}, "U2", false, false},
		{"asked for, missing", "0 HEAD\n0 @U1@ SUBM\n0 TRLR\n", Header{Submitter: "U7"}, "", false, true},
		{"asked for, not a SUBM", "0 HEAD\n0 @I1@ INDI\n0 TRLR\n", Header{Submitter: "I1"}, "", false, true},
		{"created, number not reused", "0 HEAD\n0 @I1@ INDI\n1 NOTE @SUBM4@\n0 TRLR\n", Header{}, "SUBM5", true, false},
		{"created with the default name", "0 HEAD\n0 TRLR\n", Header{}, "SUBM1", true, false},
	} {
		doc := mustParse(t, c.src)
		before := doc.Len()
		err := doc.RegenerateHead(c.h)
		if (err != nil) != c.wantErr {
			t.Errorf("%s: error %v", c.name, err)
			continue
		}
		if err != nil {
			if string(doc.Serialize()) != c.src {
				t.Errorf("%s: document changed although RegenerateHead failed", c.name)
			}
			continue
		}
		if got := doc.Head().Child("SUBM").Pointer(); got != c.subm {
			t.Errorf("%s: HEAD.SUBM = %q, want %q", c.name, got, c.subm)
		}
		if (doc.Len() == before+1) != c.created {
			t.Errorf("%s: created = %v", c.name, doc.Len() == before+1)
		}
		rec := doc.Record(c.subm)
		if rec == nil || rec.Tag() != "SUBM" {
			t.Errorf("%s: no SUBM record %s", c.name, c.subm)
		} else if c.created && (rec.ChildText("NAME") != "Unknown" || doc.IndexOf(c.subm) != 1) {
			t.Errorf("%s: created record %q at %d", c.name, rec.String(), doc.IndexOf(c.subm))
		}
		checkCanonical(t, doc.Serialize())
	}

	// The default system name, and over-long values are cut.
	doc = New()
	if err := doc.RegenerateHead(Header{Version: strings.Repeat("9", 40), Product: strings.Repeat("ő", 200)}); err != nil {
		t.Fatal(err)
	}
	if s := doc.Head().Child("SOUR"); s.Text() != "FAMILYTREE" || len(s.ChildText("VERS")) != 15 || len([]rune(s.ChildText("NAME"))) != 90 {
		t.Errorf("SOUR:\n%s", s.String())
	}
}

func TestXrefNumbers(t *testing.T) {
	for in, want := range map[string]struct {
		prefix string
		n      int
		ok     bool
	}{
		"I12": {"I", 12, true}, "F0007": {"F", 7, true}, "42": {"", 42, true}, "SUBM1": {"SUBM", 1, true}, "_x9": {"_x", 9, true}, "I0": {"I", 0, true},
		"I": {"", 0, false}, "": {"", 0, false}, "I12a": {"", 0, false}, "I-12": {"", 0, false}, "Í12": {"", 0, false},
		"I1234567890123456": {"", 0, false}, "3f2a-uuid": {"", 0, false},
	} {
		p, n, ok := SplitXref(in)
		if p != want.prefix || n != want.n || ok != want.ok {
			t.Errorf("SplitXref(%q) = %q, %d, %v", in, p, n, ok)
		}
	}

	doc := mustParse(t, "0 HEAD\n1 SUBM @SUBM1@\n0 @SUBM1@ SUBM\n0 @I1@ INDI\n1 FAMS @F12@\n1 FAMC  @F300@ \n1 NOTE @@I999@@ csak szöveg\n1 OBJE @M0042@\n"+
		"0 @I7@ INDI\n1 ASSO @I0019@\n0 @F12@ FAM\n1 CHIL @I7@\n0 @abc@ _X\n0 @3f2a-uuid@ _X\n0 @9@ _X\n0 TRLR\n")
	want := map[string]int{"SUBM": 1, "I": 19, "F": 300, "M": 42, "": 9}
	if got := doc.XrefNumbers(); !reflect.DeepEqual(got, want) {
		t.Errorf("XrefNumbers = %v, want %v", got, want)
	}
	if doc.HighestXref("I") != 19 || doc.HighestXref("F") != 300 || doc.HighestXref("Q") != 0 {
		t.Error("HighestXref")
	}
	// Deleting the highest record does not free its number while something
	// still points to it.
	doc.Remove("I1")
	if doc.Record("I7") == nil || doc.HighestXref("I") != 19 {
		t.Error("after removing I1")
	}
	doc.Remove("I7")
	if got := doc.HighestXref("I"); got != 7 { // F12 still names I7 as a child
		t.Errorf("after removing I7: %d", got)
	}
	if got := New().XrefNumbers(); len(got) != 0 {
		t.Errorf("empty document: %v", got)
	}
}

func TestValidators(t *testing.T) {
	for s, want := range map[string]bool{
		"NAME": true, "_UID": true, "_lower": true, "A1": true, "1A": true, strings.Repeat("A", 31): true,
		"": false, "NA ME": false, "NÉV": false, "A-B": false, "A\n": false, "@A@": false, strings.Repeat("A", 32): false,
	} {
		if ValidTag(s) != want {
			t.Errorf("ValidTag(%q) = %v", s, !want)
		}
	}
	for s, want := range map[string]bool{
		"I1": true, "F0007": true, "a.b-c:d!e": true, "Ő1": true, strings.Repeat("x", 64): true, "X#1": true,
		"": false, "I 1": false, "I\t1": false, "I@1": false, "#I1": false, "I\n1": false, "I 1": false, "I\u00851": false,
		"I\xff": false, "I\ufffd": false, strings.Repeat("x", 65): false,
		"e\u0301": false, "I\ufeff1": false, "I\u202e1": false, "I\u20281": false, "I\u30001": false, "I\x7f": false, "I\x001": false,
	} {
		if ValidXref(s) != want {
			t.Errorf("ValidXref(%q) = %v", s, !want)
		}
	}
}
