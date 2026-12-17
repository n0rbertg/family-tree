package gedcom

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func utf16Bytes(s string, bigEndian, bom bool) []byte {
	var out []byte
	put := func(u uint16) {
		if bigEndian {
			out = append(out, byte(u>>8), byte(u))
		} else {
			out = append(out, byte(u), byte(u>>8))
		}
	}
	if bom {
		put(0xFEFF)
	}
	for _, u := range utf16.Encode([]rune(s)) {
		put(u)
	}
	return out
}

func TestImportRefusals(t *testing.T) {
	g7 := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Péter /Tóth/\n0 TRLR\n"
	for _, c := range []struct {
		name string
		in   []byte
		want error
	}{
		{"empty", nil, ErrNotGedcom},
		{"white space", []byte(" \r\n\t\n"), ErrNotGedcom},
		{"only a byte order mark", []byte("\xef\xbb\xbf"), ErrNotGedcom},
		{"prose", []byte("Kedves Mária!\nItt küldöm a családfát.\n"), ErrNotGedcom},
		{"prose starting with a number", []byte("0 results found\n"), ErrNotGedcom},
		{"level 1 first", []byte("1 NAME János /Kovács/\n0 TRLR\n"), ErrNotGedcom},
		{"record without xref first", []byte("0 NOTE x\n0 TRLR\n"), ErrNotGedcom},
		{"jpeg", []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00\xff\xdb\x00C\x00\x08\x06\x06"), ErrNotGedcom},
		{"zip", []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00tree.ged0 HEAD\n"), ErrNotGedcom},
		{"html", []byte("<!DOCTYPE html>\n<html><body>0 HEAD</body></html>\n"), ErrNotGedcom},
		{"json", []byte(`{"0 HEAD": 1}`), ErrNotGedcom},
		{"zeros", make([]byte, 64), ErrNotGedcom},

		{"gedcom 7.0", []byte(g7), ErrGedcom7},
		{"gedcom 7.0.14", []byte(strings.Replace(g7, "7.0", "7.0.14", 1)), ErrGedcom7},
		{"gedcom 7.1", []byte(strings.Replace(g7, "7.0", "7.1", 1)), ErrGedcom7},
		{"gedcom 8", []byte(strings.Replace(g7, "7.0", "8", 1)), ErrGedcom7},
		{"gedcom 7 with bom and crlf", []byte("\xef\xbb\xbf" + strings.ReplaceAll(g7, "\n", "\r\n")), ErrGedcom7},
		{"gedcom 7 in utf-16", utf16Bytes(g7, false, true), ErrGedcom7},
		{"gedcom 7 indented", []byte(strings.ReplaceAll(g7, "\n", "\n  ")), ErrGedcom7},
		// Found only once the header is mended.
		{"gedcom 7, header second", []byte("0 @I1@ INDI\n0 HEAD\n1 GEDC\n2 VERS 7.0\n0 TRLR\n"), ErrGedcom7},
		{"gedcom 7, version line too deep", []byte("0 HEAD\n1 GEDC\n3 VERS 7.0\n0 TRLR\n"), ErrGedcom7},
		{"gedcom 7, levels with leading zeros", []byte("0 HEAD\n01 GEDC\n02 VERS 7.0\n0 TRLR\n"), ErrGedcom7},
		{"gedcom 7, tabs", []byte("0 HEAD\n1\tGEDC\n2\tVERS\t7.0\n0 TRLR\n"), ErrGedcom7},
		// A GEDCOM 7 file may have lines no 5.5.1 limit allows; it must
		// still be recognised for what it is.
		{"gedcom 7 with a very long line", []byte(strings.Replace(g7, "0 TRLR", "0 @N1@ SNOTE "+strings.Repeat("x", 70000)+"\n0 TRLR", 1)), ErrGedcom7},

		{"unreadable record line", []byte("0 HEAD\n0 @I1 INDI\n1 NAME x\n0 TRLR\n"), ErrSyntax},
		{"xref without tag", []byte("0 HEAD\n0 @I1@\n0 TRLR\n"), ErrSyntax},
		{"xref with a space", []byte("0 HEAD\n0 @I 1@ INDI\n0 TRLR\n"), ErrSyntax},
		{"xref too long", []byte("0 HEAD\n0 @" + strings.Repeat("I", 65) + "@ INDI\n0 TRLR\n"), ErrSyntax},
		{"xref like an escape", []byte("0 HEAD\n0 @#I1@ INDI\n0 TRLR\n"), ErrSyntax},

		{"dos code page", []byte("0 HEAD\n1 CHAR IBMPC\n0 @I1@ INDI\n1 NAME J\xa0nos /Kov\xa0cs/\n0 TRLR\n"), ErrCharset},
		{"macintosh", []byte("0 HEAD\n1 CHAR MACINTOSH\n0 @I1@ INDI\n1 NAME J\x87nos /Kov\x87cs/\n0 TRLR\n"), ErrCharset},
	} {
		doc, reps, err := Import(c.in)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: error %v, want %v", c.name, err, c.want)
		}
		if doc != nil || reps != nil {
			t.Errorf("%s: a document or repairs came back with the error", c.name)
		}
	}

	// The typed errors carry what the user interface needs.
	_, _, err := Import([]byte(strings.Replace(g7, "7.0", "7.0.14", 1)))
	var ve *VersionError
	if !errors.As(err, &ve) || ve.Version != "7.0.14" {
		t.Errorf("VersionError: %v", err)
	}
	_, _, err = Import([]byte("0 HEAD\n1 CHAR IBMPC\n1 NOTE \x82\n0 TRLR\n"))
	var ce *CharsetError
	if !errors.As(err, &ce) || ce.Declared != "IBMPC" {
		t.Errorf("CharsetError: %v", err)
	}
	_, _, err = Import([]byte("0 HEAD\n1 NOTE x\n0 @I1 INDI\n0 TRLR\n"))
	var se *SyntaxError
	if !errors.As(err, &se) || se.Line != 3 {
		t.Errorf("SyntaxError: %v", err)
	}

	// Versions that are fine, and a DOS header over plain ASCII.
	for _, ok := range []string{
		"0 HEAD\n1 GEDC\n2 VERS 5.5\n0 TRLR\n",
		"0 HEAD\n1 GEDC\n2 VERS 5.5.1\n0 TRLR\n",
		"0 HEAD\n1 GEDC\n2 VERS 5.5.5\n0 TRLR\n",
		"0 HEAD\n1 GEDC\n2 VERS 4.0\n0 TRLR\n",
		"0 HEAD\n0 TRLR\n",
		"0 HEAD\n1 SOUR X\n2 VERS 7.0\n1 GEDC\n2 VERS 5.5.1\n0 TRLR\n", // the program's version, not GEDCOM's
		"0 HEAD\n1 GEDC\n2 VERS 5.5.1\n0 @I1@ INDI\n1 GEDC\n2 VERS 7.0\n0 TRLR\n",
		"0 HEAD\n1 CHAR IBMPC\n0 @I1@ INDI\n1 NAME Janos /Kovacs/\n0 TRLR\n",
	} {
		if _, _, err := Import([]byte(ok)); err != nil {
			t.Errorf("Import(%q): %v", ok, err)
		}
	}
}

// Each kind of line and record damage, what comes out, and what is reported.
func TestImportRepairs(t *testing.T) {
	const h = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n"
	for _, c := range []struct {
		name    string
		in      string
		want    string
		repairs []string
	}{
		{"nothing to do", h + "0 TRLR\n", h + "0 TRLR\n", nil},
		{"no final newline", h + "0 TRLR", h + "0 TRLR\n", nil},
		{"mixed line ends", "0 HEAD\r\n1 GEDC\r2 VERS 5.5.1\n1 CHAR UTF-8\n\r0 TRLR\r\n", h + "0 TRLR\n",
			[]string{"blank-lines x1 @5", "line-endings x1"}},
		{"missing head", "0 @I1@ INDI\n1 NAME Ödön /Tóth/\n0 TRLR\n",
			"0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ödön /Tóth/\n0 TRLR\n",
			[]string{"missing-head x1"}},
		{"head not first", "0 @I1@ INDI\n" + h + "0 TRLR\n", h + "0 @I1@ INDI\n0 TRLR\n", []string{"head-moved x1"}},
		{"two files glued together", h + "0 @I1@ INDI\n0 TRLR\n" + h + "0 @I2@ INDI\n0 TRLR\n",
			h + "0 @I1@ INDI\n0 @I2@ INDI\n0 TRLR\n",
			[]string{"extra-head x1", "after-trailer x1", "extra-trailer x1"}},
		{"no char line", "0 HEAD\n1 SOUR X\n1 GEDC\n2 VERS 5.5.1\n1 SUBM @U@\n0 TRLR\n",
			"0 HEAD\n1 SOUR X\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n1 SUBM @U@\n0 TRLR\n", []string{"head-char x1"}},
		{"no char and no gedc line", "0 HEAD\n1 SOUR X\n0 TRLR\n", "0 HEAD\n1 SOUR X\n1 CHAR UTF-8\n0 TRLR\n", []string{"head-char x1"}},
		{"char spelt differently", "0 HEAD\n1 CHAR utf8\n0 TRLR\n", "0 HEAD\n1 CHAR UTF-8\n0 TRLR\n", []string{"head-char x1 utf8"}},
		{"ascii header", "0 HEAD\n1 CHAR ASCII\n0 TRLR\n", "0 HEAD\n1 CHAR UTF-8\n0 TRLR\n", []string{"head-char x1 ASCII"}},

		{"indented", "0 HEAD\n  1 CHAR UTF-8\n\t0 @I1@ INDI\n    1 NAME x\n0 TRLR\n", "0 HEAD\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME x\n0 TRLR\n",
			[]string{"leading-space x3 @2"}},
		{"tabs and runs of spaces", "0 HEAD\n1\tCHAR\tUTF-8\n0  @I1@\tINDI\n1  NAME  x\n0 TRLR\n", "0 HEAD\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME  x\n0 TRLR\n",
			[]string{"spacing x3 @2"}},
		{"levels with leading zeros", "00 HEAD\n01 CHAR UTF-8\n000 TRLR\n", "0 HEAD\n1 CHAR UTF-8\n0 TRLR\n", []string{"spacing x3 @1"}},
		{"level jumps", h + "0 @I1@ INDI\n2 NAME x\n4 GIVN x\n4 SURN y\n3 NICK z\n1 SEX M\n5 X\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NAME x\n2 GIVN x\n2 SURN y\n2 NICK z\n1 SEX M\n2 X\n0 TRLR\n", []string{"level-jump x4 @6"}},
		{"control characters", h + "0 @I1@ INDI\n1 NAME a\x00b\x1fc\x7fd\u0085e\u2028f\ufeffg\n0 TRLR\n\x1a",
			h + "0 @I1@ INDI\n1 NAME abcd e fg\n0 TRLR\n", []string{"control-chars x7 @6"}},
		{"trailing spaces are kept", h + "0 @I1@ INDI\n1 BIRT \n1 NOTE a  \n2 CONC b\n0 TRLR\n", h + "0 @I1@ INDI\n1 BIRT \n1 NOTE a  \n2 CONC b\n0 TRLR\n", nil},
		{"tab as only delimiter keeps an empty value", h + "0 @I1@ INDI\n1 BIRT\t\n0 TRLR\n", h + "0 @I1@ INDI\n1 BIRT \n0 TRLR\n", []string{"spacing x1 @6"}},
		{"lower-case record tag", h + "0 @I1@ indi\n1 _lower x\n0 TRLR\n", h + "0 @I1@ indi\n1 _lower x\n0 TRLR\n", nil},

		{"raw line breaks in a note", h + "0 @I1@ INDI\n1 NOTE első sor\nmásodik sor\n  behúzott harmadik\n1 SEX F\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE első sor\n2 CONT második sor\n2 CONT   behúzott harmadik\n1 SEX F\n0 TRLR\n", []string{"no-level x2 @7"}},
		{"raw line breaks after cont", h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\nc\nd\n2 CONC e\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\n2 CONT c\n2 CONT d\n2 CONC e\n0 TRLR\n", []string{"no-level x2 @8"}},
		{"raw line breaks in a note record", h + "0 @N1@ NOTE a\nb\n\nc\n0 TRLR\n", h + "0 @N1@ NOTE a\n1 CONT b\n1 CONT\n1 CONT c\n0 TRLR\n",
			[]string{"no-level x3 @6"}},
		{"text that starts with a number", h + "0 @I1@ INDI\n1 NOTE gyerekek:\n2 fiú és 1 lány\n1946 nyarán\n3 sons were born\n12\n1 SEX F\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE gyerekek:\n2 CONT 2 fiú és 1 lány\n2 CONT 1946 nyarán\n2 CONT 3 sons were born\n2 CONT 12\n1 SEX F\n0 TRLR\n",
			[]string{"no-level x4 @7"}},
		{"blank lines between records are dropped", h + "\n0 @I1@ INDI\n\n\n1 SEX F\n0 TRLR\n\n", h + "0 @I1@ INDI\n1 SEX F\n0 TRLR\n",
			[]string{"blank-lines x4 @5"}},
		{"text below the trailer", h + "0 TRLR\nvége\n", h + "0 TRLR\n", []string{"trailing-text x1 @6"}},
		{"the rest of a web page below the trailer", h + "0 @I1@ INDI\n0 TRLR\n</pre>\n\n</body></html>\n",
			h + "0 @I1@ INDI\n0 TRLR\n", []string{"trailing-text x2 @7", "blank-lines x1 @8"}},
		{"text below a trailer in the middle", h + "0 TRLR\nvége\n0 @I1@ INDI\n1 NOTE a\nb\n", h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\n0 TRLR\n",
			[]string{"trailing-text x1 @6", "no-level x1 @9", "after-trailer x1"}},

		// Running text that looks like a line: a number, a word in
		// capitals. It stays in the note it belongs to.
		{"prose in a note with raw line breaks", h + "0 @I1@ INDI\n1 NOTE Jegyzet:\nmásodik sor\n3 MAR 1900 he was born\n2 SONS and 1 daughter\n1 SEX M\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE Jegyzet:\n2 CONT második sor\n2 CONT 3 MAR 1900 he was born\n2 CONT 2 SONS and 1 daughter\n1 SEX M\n0 TRLR\n",
			[]string{"no-level x3 @7"}},
		{"prose right below the line it continues", h + "0 @I1@ INDI\n1 NOTE He married twice.\n3 MAR 1900 he was born\n1 SEX M\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE He married twice.\n2 CONT 3 MAR 1900 he was born\n1 SEX M\n0 TRLR\n", []string{"no-level x1 @7"}},
		{"prose after CONT lines", h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\nc\n4 KIDS in all\n2 CONT d\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\n2 CONT c\n2 CONT 4 KIDS in all\n2 CONT d\n0 TRLR\n", []string{"no-level x2 @8"}},
		// What is not taken for text: a known tag, a custom tag, a line of
		// level 0, an unknown tag where a sub-line may stand, and a level
		// jump below a line that has no text to continue.
		{"known and custom tags after running text", h + "0 @I1@ INDI\n1 NOTE a\nb\n2 SOUR @S1@\n1 NOTE c\nd\n1 _FOO and so on\n1 NOTE e\nf\n0 @S1@ SOUR\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\n2 SOUR @S1@\n1 NOTE c\n2 CONT d\n1 _FOO and so on\n1 NOTE e\n2 CONT f\n0 @S1@ SOUR\n0 TRLR\n",
			[]string{"no-level x3 @7"}},
		// A fact with a tag of the program's own, written without an
		// underscore (older Family Tree Maker files: MILI, ELEC, MDCL),
		// right after a note with raw line breaks: at the level of the note
		// or above it the line is structure again, and keeps its sub-lines.
		{"unknown tag at the level of the note after running text", h + "0 @I1@ INDI\n1 NOTE first line\nsecond raw line\n1 MILI Served 1914-1918\n2 DATE 1914\n1 SEX M\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE first line\n2 CONT second raw line\n1 MILI Served 1914-1918\n2 DATE 1914\n1 SEX M\n0 TRLR\n",
			[]string{"no-level x1 @7"}},
		{"unknown tag above the level of the note after running text", h + "0 @I1@ INDI\n1 BIRT\n2 NOTE first line\nsecond raw line\n1 ELEC Town council 1922\n2 PLAC Győr\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 BIRT\n2 NOTE first line\n3 CONT second raw line\n1 ELEC Town council 1922\n2 PLAC Győr\n0 TRLR\n",
			[]string{"no-level x1 @8"}},
		{"unknown tag at the level of the note after CONT and running text", h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\nc\n1 MDCL Tüdőgyulladás 1931\n2 SONS and 1 daughter\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\n2 CONT c\n1 MDCL Tüdőgyulladás 1931\n2 SONS and 1 daughter\n0 TRLR\n",
			[]string{"no-level x1 @8"}},
		// Below the note such a line is still its text, also when the note
		// already has CONT lines of that level.
		{"unknown tag below the note after CONT and running text", h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\nc\n2 SONS and 1 daughter\n1 SEX M\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\n2 CONT c\n2 CONT 2 SONS and 1 daughter\n1 SEX M\n0 TRLR\n",
			[]string{"no-level x2 @8"}},
		{"record of unknown type after running text", h + "0 @I1@ INDI\n1 NOTE a\nb\n0 KIDS and all\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE a\n2 CONT b\n0 KIDS and all\n0 TRLR\n", []string{"no-level x1 @7"}},
		{"unknown tag one level down", h + "0 @I1@ INDI\n1 NOTE a\n2 SONS and 1 daughter\n1 EVEN x\n2 MYTAG some value\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE a\n2 SONS and 1 daughter\n1 EVEN x\n2 MYTAG some value\n0 TRLR\n", nil},
		{"unknown tag after a level jump, nothing to continue", h + "0 @I1@ INDI\n1 BIRT\n3 MYTAG some value\n1 SEX M\n4 X\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 BIRT\n2 MYTAG some value\n1 SEX M\n2 X\n0 TRLR\n", []string{"level-jump x2 @7"}},

		// A letter and its accent on two sides of a CONC line.
		{"decomposed letter split by CONC", h + "0 @I1@ INDI\n1 NOTE Gyo\n2 CONC \u030bzo\u030b, e\n2 CONC \u0301s \n2 CONC \u0301\n2 CONT o\n2 CONC \u030b\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE Győ\n2 CONC ző, é\n2 CONC s \n2 CONC \u0301\n2 CONT ő\n2 CONC\n0 TRLR\n", []string{"unicode-form x1"}},
		{"composed letters and a CONC that starts with one", h + "0 @I1@ INDI\n1 NOTE Gy\n2 CONC őző\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE Gy\n2 CONC őző\n0 TRLR\n", nil},

		{"missing trailer", h + "0 @I1@ INDI\n", h + "0 @I1@ INDI\n0 TRLR\n", []string{"missing-trailer x1"}},
		{"records after the trailer", h + "0 TRLR\n0 @I1@ INDI\n", h + "0 @I1@ INDI\n0 TRLR\n", []string{"after-trailer x1"}},
		{"duplicate xrefs", h + "0 @I1@ INDI\n0 @I1@ INDI\n0 @I1@ INDI\n0 @I2@ INDI\n1 FAMS @F7@\n0 @F7@ FAM\n0 @F7@ FAM\n0 @1@ X\n0 @1@ X\n0 @abc@ Y\n0 @abc@ Y\n0 TRLR\n",
			h + "0 @I1@ INDI\n0 @I3@ INDI\n0 @I4@ INDI\n0 @I2@ INDI\n1 FAMS @F7@\n0 @F7@ FAM\n0 @F8@ FAM\n0 @1@ X\n0 @2@ X\n0 @abc@ Y\n0 @X1@ Y\n0 TRLR\n",
			[]string{"duplicate-xref x1 @6 @I1@ -> @I3@", "duplicate-xref x1 @7 @I1@ -> @I4@", "duplicate-xref x1 @11 @F7@ -> @F8@",
				"duplicate-xref x1 @13 @1@ -> @2@", "duplicate-xref x1 @15 @abc@ -> @X1@"}},
		{"long line", h + "0 @I1@ INDI\n1 NOTE " + strings.Repeat("a", 300) + "\n0 TRLR\n",
			h + "0 @I1@ INDI\n1 NOTE " + strings.Repeat("a", 241) + "\n2 CONC " + strings.Repeat("a", 59) + "\n0 TRLR\n", []string{"long-lines x1"}},
	} {
		doc, reps, err := Import([]byte(c.in))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := string(doc.Serialize())
		if got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
		if gr := repairStrings(reps); !reflect.DeepEqual(gr, c.repairs) {
			t.Errorf("%s: repairs\n got  %q\n want %q", c.name, gr, c.repairs)
		}
		checkCanonical(t, []byte(got))
	}
}

// With more than twenty repairs that each have their own detail, the rest
// are counted in one entry.
func TestImportRepairListIsBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("0 HEAD\n1 CHAR UTF-8\n")
	for i := 0; i < 500; i++ {
		b.WriteString("0 @I1@ INDI\n")
	}
	b.WriteString("0 TRLR\n")
	doc, reps, err := Import([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Len() != 502 || len(doc.XrefNumbers()) != 1 || doc.HighestXref("I") != 500 {
		t.Errorf("records %d, highest %d", doc.Len(), doc.HighestXref("I"))
	}
	if len(reps) != maxDetails+1 {
		t.Fatalf("%d repairs listed, want %d", len(reps), maxDetails+1)
	}
	total := 0
	for _, r := range reps {
		total += r.Count
	}
	if last := reps[len(reps)-1]; total != 499 || last.Detail != detailMore || last.Count != 499-maxDetails || !strings.Contains(last.String(), "479 more records") {
		t.Errorf("total %d, last %+v: %s", total, last, last)
	}
	if !HasDamage(reps) || HasDamage([]Repair{{Code: RepairLineEndings, Count: 1, Info: true}}) || HasDamage(nil) {
		t.Error("HasDamage")
	}
	if s := Summary(reps); strings.Count(s, "\n") != len(reps) {
		t.Errorf("Summary:\n%s", s)
	}
}

// A big file: 2,000 people import in one piece and stay canonical.
func TestImportLargeFile(t *testing.T) {
	var b strings.Builder
	b.WriteString("0 HEAD\r\n1 GEDC\r\n2 VERS 5.5.1\r\n1 CHAR UTF-8\r\n")
	for i := 1; i <= 2000; i++ {
		fmt.Fprintf(&b, "0 @I%04d@ INDI\r\n1 NAME Győző /Szűcs/\r\n2 GIVN Győző\r\n2 SURN Szűcs\r\n1 SEX M\r\n1 BIRT\r\n2 DATE 7 OCT 1921\r\n2 PLAC Hódmezővásárhely\r\n", i)
	}
	b.WriteString("0 TRLR\r\n")
	doc, reps, err := Import([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Len() != 2002 || doc.HighestXref("I") != 2000 {
		t.Errorf("records %d, highest xref %d", doc.Len(), doc.HighestXref("I"))
	}
	if gr := repairStrings(reps); !reflect.DeepEqual(gr, []string{"line-endings x1"}) {
		t.Errorf("repairs %q", gr)
	}
	checkCanonical(t, doc.Serialize())
}
