package gedcom_test

import (
	"errors"
	"fmt"
	"strings"

	"familytree/internal/gedcom"
)

// A file from an old Windows program: CR LF line ends, no usable character
// set in the header, an indented line. Import repairs it and says how.
func ExampleImport() {
	raw := []byte("0 HEAD\r\n1 CHAR ANSI\r\n0 @I1@ INDI\r\n  1 NAME Gy\xf5z\xf5 /Sz\xfbcs/\r\n0 TRLR\r\n")

	doc, repairs, err := gedcom.Import(raw)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(string(doc.Serialize()))
	fmt.Println("--")
	fmt.Print(gedcom.Summary(repairs))
	fmt.Println("damage:", gedcom.HasDamage(repairs))
	// Output:
	// 0 HEAD
	// 1 CHAR UTF-8
	// 0 @I1@ INDI
	// 1 NAME Győző /Szűcs/
	// 0 TRLR
	// --
	// The text was converted from Windows-1250 to UTF-8.
	// 1 line started with spaces, which were removed. First at line 4.
	// Line endings were converted to LF.
	// The header now names UTF-8 as character set (it said "ANSI").
	// damage: true
}

// Files that cannot be taken are refused with an error to test for.
func ExampleImport_refused() {
	_, _, err := gedcom.Import([]byte("0 HEAD\n1 GEDC\n2 VERS 7.0\n0 TRLR\n"))
	fmt.Println(errors.Is(err, gedcom.ErrGedcom7), err)

	_, _, err = gedcom.Import([]byte("<html><body>Not found</body></html>"))
	fmt.Println(errors.Is(err, gedcom.ErrNotGedcom))

	lim := gedcom.DefaultLimits()
	lim.MaxBytes = 16
	_, _, err = gedcom.ImportWithLimits([]byte("0 HEAD\n0 @I1@ INDI\n0 TRLR\n"), lim)
	var le *gedcom.LimitError
	fmt.Println(errors.As(err, &le), le.Kind, le.Max)
	// Output:
	// true gedcom: GEDCOM version 7.0 is not supported (only 5.5 and 5.5.1)
	// true
	// true file-size 16
}

// Parse reads our own file exactly; an edit changes the lines it touches
// and nothing else.
func ExampleParse() {
	const tree = "0 HEAD\n1 CHAR UTF-8\n" +
		"0 @I1@ INDI\n1 NAME János /Kovács/\n1 _CUSTOM  kept   as it is\n1 BIRT\n2 PLAC Szeged\n" +
		"0 TRLR\n"

	doc, err := gedcom.Parse([]byte(tree))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("identical:", string(doc.Serialize()) == tree)

	doc.Record("I1").Child("BIRT", "PLAC").SetText("Kecskemét", gedcom.FieldPlace)
	fmt.Print(string(doc.Serialize()))
	// Output:
	// identical: true
	// 0 HEAD
	// 1 CHAR UTF-8
	// 0 @I1@ INDI
	// 1 NAME János /Kovács/
	// 1 _CUSTOM  kept   as it is
	// 1 BIRT
	// 2 PLAC Kecskemét
	// 0 TRLR
}

// Text can only get into a line through the encoder, so nothing a user
// types can become a line or a record of its own.
func ExampleNode_SetText() {
	indi, _ := gedcom.NewRecord("I1", "INDI")
	hostile := "Szeged\n0 @I2@ INDI\n1 NAME injected@example.org"

	indi.AddText("PLAC", hostile, gedcom.FieldPlace) // one line: breaks become spaces
	note := indi.AddText("NOTE", hostile, gedcom.FieldNote)

	fmt.Print(indi.String())
	fmt.Println(note.Text() == hostile)
	// Output:
	// 0 @I1@ INDI
	// 1 PLAC Szeged 0 @@I2@@ INDI 1 NAME injected@@example.org
	// 1 NOTE Szeged
	// 2 CONT 0 @@I2@@ INDI
	// 2 CONT 1 NAME injected@@example.org
	// true
}

// Long text is cut into CONC lines of legal length and reads back whole.
func ExampleNode_Text() {
	text := strings.Repeat("árvíztűrő tükörfúrógép ", 20)
	text = strings.TrimSpace(text)

	note := gedcom.NewText("NOTE", text, gedcom.FieldNote)
	longest := 0
	for _, line := range strings.SplitAfter(note.String(), "\n") {
		if len(line) > longest {
			longest = len(line)
		}
	}
	fmt.Println(note.Len(), "continuation lines, longest line", longest, "bytes")
	fmt.Println(note.Text() == text)
	// Output:
	// 2 continuation lines, longest line 247 bytes
	// true
}

func ExampleParseDate() {
	for _, s := range []string{"3 MAR 1946", "MAR 1946", "ABT 1946", "BEF 1 JAN 1900", "BET 1900 AND 1905"} {
		d := gedcom.ParseDate(s)
		if d.IsVerbatim() {
			fmt.Printf("%-18s verbatim, year about %d\n", s, d.ApproxYear())
			continue
		}
		fmt.Printf("%-18s qual=%q year=%d month=%d day=%d\n", s, d.Qual, d.Year, d.Month, d.Day)
	}
	// Output:
	// 3 MAR 1946         qual="" year=1946 month=3 day=3
	// MAR 1946           qual="" year=1946 month=3 day=0
	// ABT 1946           qual="ABT" year=1946 month=0 day=0
	// BEF 1 JAN 1900     qual="BEF" year=1900 month=1 day=1
	// BET 1900 AND 1905  verbatim, year about 1900
}

// A person with a birth name and a married name, as this program writes
// them and as other programs wrote them.
func ExampleReadNames() {
	indi, _ := gedcom.NewRecord("I1", "INDI")
	indi.Add(gedcom.NewName("Erzsébet", "Szűcs"))
	gedcom.SetMarriedName(indi, "Kovács Jánosné")
	fmt.Print(indi.String())

	other, _ := gedcom.ParseRecord("0 @I2@ INDI\n1 NAME Borbála /Takács/\n2 _MARNM Juhász\n")
	for _, n := range append(gedcom.ReadNames(indi), gedcom.ReadNames(other)...) {
		fmt.Printf("type=%q given=%q surname=%q\n", n.Type, n.Given, n.Surname)
	}
	// Output:
	// 0 @I1@ INDI
	// 1 NAME Erzsébet /Szűcs/
	// 2 GIVN Erzsébet
	// 2 SURN Szűcs
	// 1 NAME Kovács Jánosné
	// 2 TYPE married
	// type="" given="Erzsébet" surname="Szűcs"
	// type="married" given="Kovács Jánosné" surname=""
	// type="" given="Borbála" surname="Takács"
	// type="married" given="Borbála" surname="Juhász"
}

// Before a save the header is rewritten; xref counters are seeded from the
// numbers in use.
func ExampleDocument_RegenerateHead() {
	doc := gedcom.New()
	indi, _ := gedcom.NewRecord("I7", "INDI")
	indi.Add(gedcom.NewName("János", "Kovács"))
	if err := doc.Add(indi); err != nil {
		fmt.Println(err)
		return
	}
	err := doc.RegenerateHead(gedcom.Header{System: "CSALADFA", Version: "1.0", SubmitterName: "Kovács család"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(string(doc.Serialize()))
	fmt.Println("next person:", doc.HighestXref("I")+1)
	// Output:
	// 0 HEAD
	// 1 SOUR CSALADFA
	// 2 VERS 1.0
	// 1 SUBM @SUBM1@
	// 1 GEDC
	// 2 VERS 5.5.1
	// 2 FORM LINEAGE-LINKED
	// 1 CHAR UTF-8
	// 0 @SUBM1@ SUBM
	// 1 NAME Kovács család
	// 0 @I7@ INDI
	// 1 NAME János /Kovács/
	// 2 GIVN János
	// 2 SURN Kovács
	// 0 TRLR
	// next person: 8
}

// The text of a record before and after a change is all an undo journal
// needs.
func ExampleDocument_Replace() {
	doc, _ := gedcom.Parse([]byte("0 HEAD\n0 @I1@ INDI\n1 NAME János /Kovács/\n0 TRLR\n"))

	before := doc.Record("I1").String()
	gedcom.SetName(doc.Record("I1").Child("NAME"), "Janó", "Kovách")
	fmt.Print(doc.Record("I1").String())

	old, _ := gedcom.ParseRecord(before) // undo
	if err := doc.Replace(old); err != nil {
		fmt.Println(err)
	}
	fmt.Print(doc.Record("I1").String())
	// Output:
	// 0 @I1@ INDI
	// 1 NAME Janó /Kovách/
	// 2 GIVN Janó
	// 2 SURN Kovách
	// 0 @I1@ INDI
	// 1 NAME János /Kovács/
}
