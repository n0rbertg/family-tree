package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var allowed = map[string]bool{"_UID": true, "_PRIM": true}

// good is a small file with everything the application writes: header,
// people with names, events, notes with continuation lines, a photo with the
// custom _PRIM tag, _UID, both directions of the family links, a marriage.
const good = `0 HEAD
1 SOUR FAMILYTREE
2 NAME Családfa
1 SUBM @SUBM1@
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @SUBM1@ SUBM
1 NAME Unknown
0 @I1@ INDI
1 NAME Győző /Szűcs/
2 GIVN Győző
2 SURN Szűcs
1 SEX M
1 BIRT
2 DATE 7 OCT 1921
2 PLAC Hódmezővásárhely
1 DEAT Y
1 NOTE Első sor, benne kukac: info@@example.hu
2 CONT Második sor.
1 OBJE
2 FILE media/984c73453e2f26f3c846aff28d71dac5298e7ab773f4ecf02fc616df55dfb2bd.jpg
3 FORM jpg
2 _PRIM Y
1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e6f
1 FAMS @F1@
0 @I2@ INDI
1 NAME Ágnes /Őri/
2 GIVN Ágnes
2 SURN Őri
1 SEX F
1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e70
1 FAMS @F1@
0 @I3@ INDI
1 NAME Ernő /Szűcs/
1 SEX M
1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e71
1 FAMC @F1@
2 PEDI adopted
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 CHIL @I3@
1 MARR
2 DATE ABT 1948
0 TRLR
`

// withOther is good plus a custom tag of another program.
var withOther = strings.Replace(good, "2 SURN Őri\n", "2 SURN Őri\n2 _MARNM Szűcs Győzőné\n", 1)

func check(t *testing.T, text string, allow map[string]bool) []Finding {
	t.Helper()
	findings, _, err := Check([]byte(text), allow)
	if err != nil {
		t.Fatal(err)
	}
	return findings
}

func TestGoodFilePasses(t *testing.T) {
	if findings := check(t, good, allowed); len(findings) != 0 {
		t.Errorf("a valid file has findings:\n%v", findings)
	}
}

// replace returns good with one piece of text exchanged; the test fails if
// the piece is not there, so a control cannot silently test nothing.
func replace(t *testing.T, old, new string) string {
	t.Helper()
	if !strings.Contains(good, old) {
		t.Fatalf("test setup: %q is not in the good file", old)
	}
	return strings.Replace(good, old, new, 1)
}

// Negative controls: every one of these files is wrong in one way, and the
// tool must say so. Without them "zero errors" would prove nothing.
func TestBrokenFilesAreReported(t *testing.T) {
	cases := []struct {
		name     string
		old, new string
		stage    string // the stage that must report it; "" for any
		code     string // the code that must be among the findings; "" for any
	}{
		// The form of the file (stage 1, this tool's own checks).
		{name: "byte order mark", old: "0 HEAD\n", new: "\xef\xbb\xbf0 HEAD\n", stage: "form", code: "BYTE_ORDER_MARK"},
		{name: "CRLF line ends", old: "1 SEX M\n1 BIRT\n", new: "1 SEX M\r\n1 BIRT\n", stage: "form", code: "CONTROL_CHARACTER"},
		{name: "no final newline", old: "0 TRLR\n", new: "0 TRLR", stage: "form", code: "NO_FINAL_NEWLINE"},
		{name: "invalid UTF-8", old: "2 PLAC Hódmezővásárhely", new: "2 PLAC H\xf3dmez\xf5v\xe1s\xe1rhely", stage: "form", code: "NOT_UTF8"},
		{name: "line over 255 bytes", old: "2 CONT Második sor.", new: "2 CONT " + strings.Repeat("ő", 125), stage: "form", code: "LINE_TOO_LONG"},
		{name: "level jump", old: "2 DATE 7 OCT 1921", new: "3 DATE 7 OCT 1921", stage: "form", code: "LEVEL_JUMP"},
		{name: "leading zero in a level", old: "1 SEX F", new: "01 SEX F", stage: "form", code: "NOT_A_GEDCOM_LINE"},
		{name: "lower-case tag", old: "1 SEX F", new: "1 sex F", stage: "form", code: "NOT_A_GEDCOM_LINE"},
		{name: "two spaces", old: "1 SEX F", new: "1  SEX F", stage: "form", code: "NOT_A_GEDCOM_LINE"},
		{name: "tab", old: "1 SEX F", new: "1 SEX\tF", stage: "form", code: "CONTROL_CHARACTER"},
		{name: "trailing space", old: "1 BIRT\n", new: "1 BIRT \n", stage: "form", code: "TRAILING_SPACE"},
		{name: "value ending in a space", old: "1 NAME Ernő /Szűcs/", new: "1 NAME Ernő /Szűcs/ ", stage: "form", code: "TRAILING_SPACE"},
		{name: "empty line", old: "1 SEX F\n", new: "1 SEX F\n\n", stage: "form", code: "NOT_A_GEDCOM_LINE"},
		{name: "single at sign", old: "info@@example.hu", new: "info@example.hu", stage: "form", code: "SINGLE_AT_SIGN"},
		{name: "custom tag not on the list", old: "1 SEX F\n", new: "1 SEX F\n1 _FSFTID KWZ1-123\n", stage: "form", code: "CUSTOM_TAG_NOT_ALLOWED"},
		{name: "duplicate xref", old: "0 @I3@ INDI", new: "0 @I2@ INDI", stage: "form", code: "DUPLICATE_XREF"},
		{name: "record without xref", old: "0 @I3@ INDI", new: "0 INDI", stage: "form", code: "RECORD_WITHOUT_XREF"},
		{name: "xref too long", old: "@I3@", new: "@I3456789012345678901234@", stage: "form", code: "NOT_A_GEDCOM_LINE"},
		{name: "no trailer", old: "0 TRLR\n", new: "", stage: "form", code: "TRLR_NOT_LAST"},
		{name: "records after the trailer", old: "0 TRLR\n", new: "0 TRLR\n0 @N1@ NOTE utána\n0 TRLR\n", stage: "form", code: "SECOND_TRLR"},
		{name: "no header", old: "0 HEAD\n1 SOUR FAMILYTREE\n2 NAME Családfa\n1 SUBM @SUBM1@\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n", new: "", stage: "form", code: "HEAD_NOT_FIRST"},

		// The links and values the library lets pass (stage 1 as well).
		{name: "the same child twice", old: "1 CHIL @I3@\n", new: "1 CHIL @I3@\n1 CHIL @I3@\n", stage: "form", code: "DUPLICATE_LINK"},
		{name: "the same family twice on a partner", old: "1 FAMS @F1@\n0 @I2@ INDI", new: "1 FAMS @F1@\n1 FAMS @F1@\n0 @I2@ INDI", stage: "form", code: "DUPLICATE_LINK"},
		{name: "the same family twice on a child", old: "2 PEDI adopted\n", new: "2 PEDI adopted\n1 FAMC @F1@\n", stage: "form", code: "DUPLICATE_LINK"},
		{name: "both partners are one person", old: "1 WIFE @I2@", new: "1 WIFE @I1@", stage: "form", code: "DUPLICATE_LINK"},
		{name: "name with one slash", old: "1 NAME Ernő /Szűcs/", new: "1 NAME Ernő /Szűcs", stage: "form", code: "BAD_NAME_SLASHES"},
		{name: "name with three slashes", old: "1 NAME Ernő /Szűcs/", new: "1 NAME Ernő /Szűcs/ ifj./", stage: "form", code: "BAD_NAME_SLASHES"},
		{name: "value on a person's record line", old: "0 @I3@ INDI\n", new: "0 @I3@ INDI valami\n", stage: "form", code: "RECORD_WITH_VALUE"},
		{name: "value on a family's record line", old: "0 @F1@ FAM\n", new: "0 @F1@ FAM Szűcs\n", stage: "form", code: "RECORD_WITH_VALUE"},
		{name: "pointer where text belongs", old: "1 NAME Ernő /Szűcs/", new: "1 NAME @I2@", stage: "form", code: "POINTER_WHERE_TEXT_BELONGS"},
		{name: "pointer as a place", old: "2 PLAC Hódmezővásárhely", new: "2 PLAC @F1@", stage: "form", code: "POINTER_WHERE_TEXT_BELONGS"},
		{name: "text where a pointer belongs", old: "1 CHIL @I3@", new: "1 CHIL Ernő", stage: "form", code: "POINTER_EXPECTED"},
		{name: "husband without a value", old: "1 HUSB @I1@", new: "1 HUSB", stage: "form", code: "POINTER_EXPECTED"},
		{name: "submitter pointer to a person", old: "1 SUBM @SUBM1@", new: "1 SUBM @I1@", stage: "form", code: "POINTER_TO_WRONG_RECORD"},
		{name: "husband that is a family", old: "1 HUSB @I1@", new: "1 HUSB @F1@", stage: "form", code: "POINTER_TO_WRONG_RECORD"},
		{name: "child that is the submitter", old: "1 CHIL @I3@", new: "1 CHIL @SUBM1@", stage: "form", code: "POINTER_TO_WRONG_RECORD"},
		{name: "family link to a person", old: "1 FAMC @F1@", new: "1 FAMC @I1@", stage: "form", code: "POINTER_TO_WRONG_RECORD"},
		{name: "note pointer to a person", old: "1 NOTE Első sor, benne kukac: info@@example.hu\n2 CONT Második sor.", new: "1 NOTE @I2@", stage: "form", code: "POINTER_TO_WRONG_RECORD"},
		{name: "version that is none", old: "2 VERS 5.5.1", new: "2 VERS 9.9", stage: "form", code: "BAD_GEDCOM_VERSION"},
		{name: "version 5.5", old: "2 VERS 5.5.1", new: "2 VERS 5.5", stage: "form", code: "BAD_GEDCOM_VERSION"},
		{name: "GEDCOM 7, by form", old: "2 VERS 5.5.1\n2 FORM LINEAGE-LINKED", new: "2 VERS 7.0", stage: "form", code: "BAD_GEDCOM_VERSION"},
		{name: "lower-case sex", old: "1 SEX F", new: "1 SEX f", stage: "form", code: "BAD_SEX"},
		{name: "sex spelt out", old: "1 SEX F", new: "1 SEX Female", stage: "form", code: "BAD_SEX"},
		{name: "main photo mark on the person", old: "1 SEX F\n", new: "1 SEX F\n1 _PRIM Y\n", stage: "form", code: "MISPLACED_PRIM"},
		{name: "main photo mark that says nothing", old: "2 _PRIM Y", new: "2 _PRIM igen", stage: "form", code: "MISPLACED_PRIM"},
		{name: "one _UID for two people", old: "1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e70", new: "1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e6f", stage: "form", code: "DUPLICATE_UID"},
		{name: "the same _UID line twice", old: "1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e70\n", new: "1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e70\n1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e70\n", stage: "form", code: "DUPLICATE_UID"},

		// The structure of the records (the library's validator).
		{name: "unknown tag", old: "1 SEX F\n", new: "1 SEX F\n1 XYZZY valami\n", stage: "validate"},
		{name: "tag in the wrong record", old: "1 SEX F\n", new: "1 SEX F\n1 HUSB @I1@\n", stage: "validate"},
		{name: "tag on the wrong level", old: "2 DATE 7 OCT 1921\n", new: "2 DATE 7 OCT 1921\n2 SEX M\n", stage: "validate"},
		{name: "pointer to nothing", old: "1 CHIL @I3@", new: "1 CHIL @I9@", stage: "validate"},
		{name: "pointer to nothing, by form", old: "1 CHIL @I3@", new: "1 CHIL @I9@", stage: "form", code: "DANGLING_POINTER"},
		{name: "family pointer to nothing", old: "1 FAMC @F1@", new: "1 FAMC @F7@", stage: "validate"},
		{name: "second sex", old: "1 SEX F\n", new: "1 SEX F\n1 SEX M\n", stage: "validate"},
		{name: "sex that is none", old: "1 SEX F", new: "1 SEX Q", stage: "validate"},
		{name: "two husbands", old: "1 WIFE @I2@", new: "1 HUSB @I2@", stage: "validate"},
		{name: "pedigree that is none", old: "2 PEDI adopted", new: "2 PEDI lelenc", stage: "validate"},
		{name: "photo without a file", old: "2 FILE media/984c73453e2f26f3c846aff28d71dac5298e7ab773f4ecf02fc616df55dfb2bd.jpg\n3 FORM jpg\n", new: "", stage: "validate"},
		{name: "file without a format", old: "3 FORM jpg\n", new: "", stage: "validate"},
		{name: "header without a version", old: "1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n", new: "", stage: ""},
		{name: "header without a source", old: "1 SOUR FAMILYTREE\n2 NAME Családfa\n", new: "", stage: "validate"},
		{name: "header without a character set", old: "1 CHAR UTF-8\n", new: "", stage: "validate"},
		{name: "header without a submitter", old: "1 SUBM @SUBM1@\n", new: "", stage: "validate", code: "MISSING_SUBM"},
		{name: "submitter that is not there", old: "0 @SUBM1@ SUBM\n1 NAME Unknown\n", new: "", stage: "form", code: "DANGLING_POINTER"},
		{name: "submitter without a name", old: "0 @SUBM1@ SUBM\n1 NAME Unknown\n", new: "0 @SUBM1@ SUBM\n", stage: "validate"},
		{name: "GEDCOM 7", old: "2 VERS 5.5.1\n2 FORM LINEAGE-LINKED", new: "2 VERS 7.0", stage: ""},
		{name: "one-sided link", old: "1 FAMC @F1@\n2 PEDI adopted\n", new: "", stage: "validate"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			findings := check(t, replace(t, c.old, c.new), allowed)
			if len(findings) == 0 {
				t.Fatalf("no findings")
			}
			ok := false
			for _, f := range findings {
				if (c.stage == "" || f.Stage == c.stage) && (c.code == "" || f.Code == c.code) {
					ok = true
				}
			}
			if !ok {
				t.Errorf("want a finding of stage %q, code %q; got:\n%v", c.stage, c.code, findings)
			}
			t.Logf("%v", findings)
		})
	}
}

// What is legal, if unusual, must not be reported by the checks of the
// links: they are there to find what is wrong, not what is rare.
func TestUnusualButValidFilesPass(t *testing.T) {
	cases := []struct{ name, old, new string }{
		{"name without a surname", "1 NAME Ernő /Szűcs/", "1 NAME Ernő"},
		{"surname only", "1 NAME Ernő /Szűcs/", "1 NAME /Szűcs/"},
		{"surname first", "1 NAME Ernő /Szűcs/", "1 NAME /Szűcs/ Ernő"},
		{"unknown sex", "1 SEX F", "1 SEX U"},
		{"note record with a pointer to it", "1 NOTE Első sor, benne kukac: info@@example.hu\n2 CONT Második sor.", "1 NOTE @N1@"},
		{"text that looks like a pointer, escaped", "2 PLAC Hódmezővásárhely", "2 PLAC @@I1@@"},
		{"two children", "1 CHIL @I3@\n", "1 CHIL @I3@\n1 CHIL @I4@\n"},
		{"main photo mark N", "2 _PRIM Y", "2 _PRIM N"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := replace(t, c.old, c.new)
			switch c.name {
			case "note record with a pointer to it":
				text = strings.Replace(text, "0 TRLR\n", "0 @N1@ NOTE A közös jegyzet\n1 CONT két sorban\n0 TRLR\n", 1)
			case "two children":
				text = strings.Replace(text, "0 @F1@ FAM\n", "0 @I4@ INDI\n1 NAME Irén /Szűcs/\n1 SEX F\n1 _UID 6f1c1a52-5a0e-4d0f-9d6e-1c2b3a4d5e72\n1 FAMC @F1@\n0 @F1@ FAM\n", 1)
			}
			for _, f := range check(t, text, allowed) {
				if f.Stage == "form" {
					t.Errorf("reported: %v", f)
				}
			}
		})
	}
}

// The allow-list is exact: a tag on it passes, the same file fails without.
func TestAllowList(t *testing.T) {
	with := map[string]bool{"_UID": true, "_PRIM": true, "_MARNM": true}
	if findings := check(t, withOther, with); len(findings) != 0 {
		t.Errorf("an allow-listed tag is reported:\n%v", findings)
	}
	findings := check(t, withOther, allowed)
	if len(findings) == 0 {
		t.Fatal("_MARNM passed without being on the allow-list")
	}
	for _, f := range findings {
		if !strings.Contains(f.String(), "_MARNM") {
			t.Errorf("a finding that is not about _MARNM: %v", f)
		}
	}
	if findings := check(t, good, map[string]bool{}); len(findings) < 4 {
		t.Errorf("with an empty allow-list _UID and _PRIM must be reported, got:\n%v", findings)
	}
}

// Findings about the family data itself do not fail a file, but are counted.
func TestContentFindingsAreCountedNotFailed(t *testing.T) {
	text := replace(t, "1 DEAT Y\n", "1 DEAT\n2 DATE 1 JAN 1900\n")
	findings, skipped, err := Check([]byte(text), allowed)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Errorf("a death before the birth fails the file:\n%v", findings)
	}
	if skipped["DEATH_BEFORE_BIRTH"] != 1 {
		t.Errorf("skipped: %v, want one DEATH_BEFORE_BIRTH", skipped)
	}
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	goodFile, badFile := filepath.Join(dir, "good.ged"), filepath.Join(dir, "bad.ged")
	if err := os.WriteFile(goodFile, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badFile, []byte(replace(t, "1 SEX F", "1 SEX Q")), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"-v", goodFile}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "ok    "+goodFile) || !strings.Contains(out.String(), "all valid GEDCOM 5.5.1") {
		t.Errorf("good file: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := run([]string{goodFile, badFile}, &out, &errOut); code != 1 || !strings.Contains(out.String(), "FAIL  "+badFile) || !strings.Contains(out.String(), "1 of 2 files failed") {
		t.Errorf("good and bad file: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := run([]string{filepath.Join(dir, "nincs.ged")}, &out, &errOut); code != 1 {
		t.Errorf("missing file: exit %d", code)
	}
	if code := run(nil, &out, &errOut); code != 2 {
		t.Errorf("no arguments: exit %d", code)
	}
	// The allow-list comes from the command line.
	out.Reset()
	otherFile := filepath.Join(dir, "other.ged")
	if err := os.WriteFile(otherFile, []byte(withOther), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{otherFile}, &out, &errOut); code != 1 {
		t.Errorf("_MARNM without being allowed: exit %d\n%s", code, out.String())
	}
	if code := run([]string{"-allow", "_UID, _PRIM,_MARNM", otherFile}, &out, &errOut); code != 0 {
		t.Errorf("_MARNM allowed on the command line: exit %d\n%s", code, out.String())
	}
}
