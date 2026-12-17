package gedcom

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// file builds a small GEDCOM file around body lines given as raw bytes.
func file(char string, body ...string) []byte {
	var b strings.Builder
	b.WriteString("0 HEAD\n")
	if char != "" {
		b.WriteString("1 CHAR " + char + "\n")
	}
	b.WriteString("0 @I1@ INDI\n")
	for _, l := range body {
		b.WriteString(l + "\n")
	}
	b.WriteString("0 TRLR\n")
	return []byte(b.String())
}

// importBody imports raw and returns the lines of record I1 and the repairs.
func importBody(t *testing.T, raw []byte) (string, []string) {
	t.Helper()
	doc, reps, err := Import(raw)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	checkCanonical(t, doc.Serialize())
	rec := doc.Record("I1")
	if rec == nil {
		t.Fatalf("no record I1 in\n%s", doc.Serialize())
	}
	s := rec.String()
	return strings.TrimSuffix(strings.TrimPrefix(s, "0 @I1@ INDI\n"), "\n"), repairStrings(reps)
}

// Windows-1250 or Windows-1252: Hungarian text decides.
func TestCodePageDecision(t *testing.T) {
	for _, c := range []struct {
		name    string
		raw     []byte
		want    string
		charset string
		more    []string // repairs besides charset and head-char
	}{
		{"hungarian with ő and ű", file("ANSI", "1 NOTE Gy\xF5z\xF5 \xE9s Ern\xF5 f\xFBszeres"),
			"1 NOTE Győző és Ernő fűszeres", "Windows-1250", nil},
		{"hungarian, capitals", file("ANSI", "1 NOTE \xD5RI \xDBRHAJ\xD3S"),
			"1 NOTE ÕRI ÛRHAJÓS", "Windows-1252", nil}, // two bytes and no other hint: not enough
		{"hungarian, capitals and a digraph", file("ANSI", "1 NOTE \xD5RI SZ\xDBCS"),
			"1 NOTE ŐRI SZŰCS", "Windows-1250", nil},
		{"hungarian, one name", file("ANSI", "1 NAME Ern\xF5 /Sz\xFBcs/"),
			"1 NAME Ernő /Szűcs/", "Windows-1250", nil},
		{"hungarian, one ő and a known word", file("ANSI", "1 NAME Jen\xF5 /Kov\xE1cs/"),
			"1 NAME Jenő /Kovács/", "Windows-1250", nil},
		{"no header line at all", file("", "1 NAME Gy\xF5z\xF5 /Sz\xFBcs/"),
			"1 NAME Győző /Szűcs/", "Windows-1250", nil},
		{"ascii declared", file("ASCII", "1 NAME Gy\xF5z\xF5 /Sz\xFBcs/"),
			"1 NAME Győző /Szűcs/", "Windows-1250", nil},
		{"french", file("ANSI", "1 NOTE Il co\xFBta cher \xE0 sa m\xE8re, d\xFB \xE0 No\xEBl; \xE9lev\xE9 \xE0 Besan\xE7on"),
			"1 NOTE Il coûta cher à sa mère, dû à Noël; élevé à Besançon", "Windows-1252", nil},
		{"french, thin evidence", file("ANSI", "1 NOTE ao\xFBt, \xE9t\xE9, br\xFBl\xE9"),
			"1 NOTE août, été, brûlé", "Windows-1252", nil},
		{"portuguese", file("ANSI", "1 NOTE Jo\xE3o e Sim\xE3o p\xF5em o p\xE3o no cora\xE7\xE3o"),
			"1 NOTE João e Simão põem o pão no coração", "Windows-1252", nil},
		{"scandinavian", file("ANSI", "1 NAME Bj\xF8rn /\xC5kesson/", "1 NOTE F\xF8dt p\xE5 F\xE6r\xF8yene"),
			"1 NAME Bjørn /Åkesson/\n1 NOTE Født på Færøyene", "Windows-1252", nil},
		{"spanish", file("ANSI", "1 NAME Bego\xF1a /Mu\xF1oz/"),
			"1 NAME Begoña /Muñoz/", "Windows-1252", nil},
		{"hungarian words, slovak letters, no ő", file("ANSI",
			"1 NAME J\xE1nos /Kov\xE1\xE8/", "1 NOTE Istv\xE1n, Erzs\xE9bet, M\xE1ria \xE9s Katalin Budapest mellett \xE9lt."),
			"1 NAME János /Kováč/\n1 NOTE István, Erzsébet, Mária és Katalin Budapest mellett élt.", "Windows-1250", nil},
		{"western letters, no hungarian words", file("ANSI", "1 NAME Ren\xE9 /Lef\xE8vre/"),
			"1 NAME René /Lefèvre/", "Windows-1252", nil},
		{"lang hungarian settles it", []byte("0 HEAD\n1 CHAR ANSI\n1 LANG Hungarian\n0 @I1@ INDI\n1 NAME Vojtech /Kov\xE1\xE8/\n0 TRLR\n"),
			"1 NAME Vojtech /Kováč/", "Windows-1250", nil},
		{"declared 1250 is believed", file("WINDOWS-1250", "1 NAME Ren\xE9 /Lef\xE8vre/"),
			"1 NAME René /Lefčvre/", "Windows-1250", nil},
		{"declared 1252 but hungarian", file("WINDOWS-1252", "1 NAME Gy\xF5z\xF5 /Sz\xFBcs/"),
			"1 NAME Győző /Szűcs/", "Windows-1250", []string{"charset-mismatch x1 WINDOWS-1252 -> Windows-1250"}},
		{"declared latin-1, western", file("ISO-8859-1", "1 NAME Ren\xE9 /Lef\xE8vre/"),
			"1 NAME René /Lefèvre/", "Windows-1252", nil},
		{"a byte only 1250 has", file("ANSI", "1 NOTE \x8Dahanovce"),
			"1 NOTE Ťahanovce", "Windows-1250", nil},
		{"a byte only 1252 has", file("ANSI", "1 NOTE 5 \x83 \xF5"),
			"1 NOTE 5 ƒ õ", "Windows-1252", nil},
		{"only letters both agree on", file("ANSI", "1 NAME J\xE1nos /T\xF3th/"),
			"1 NAME János /Tóth/", "Windows-1252", nil},
		{"only letters both agree on, 1250 declared", file("CP1250", "1 NAME J\xE1nos /T\xF3th/"),
			"1 NAME János /Tóth/", "Windows-1250", nil},
		{"typographic quotes are the same in both", file("ANSI", "1 NOTE \x84id\xE9zet\x94 \x96 \x85"),
			"1 NOTE „idézet” – …", "Windows-1252", nil},
		{"latin-2", file("ISO-8859-2", "1 NAME Gy\xF5z\xF5 /\xA9af\xE1rik/", "1 NOTE \xB9\xBB\xBE \xFB"),
			"1 NAME Győző /Šafárik/\n1 NOTE šťž ű", "ISO-8859-2", nil},
		{"undefined byte", file("WINDOWS-1250", "1 NOTE a\x81b \xF5"),
			"1 NOTE a\ufffdb ő", "Windows-1250", []string{"invalid-bytes x1"}},

		// The neighbours of Hungarian, labelled "ANSI" like everything
		// else Windows programs write.
		{"czech", file("ANSI", "1 NAME Ji\xF8\xED /Dvo\xF8\xE1k/", "1 NOTE P\xF8\xEDbram, Plze\xF2, \x9Eena R\xF9\x9Eena"),
			"1 NAME Jiří /Dvořák/\n1 NOTE Příbram, Plzeň, žena Růžena", "Windows-1250", nil},
		{"czech, two words", file("ANSI", "1 NAME Bo\xF8ivoj /\xC8ern\xFD/"),
			"1 NAME Bořivoj /Černý/", "Windows-1250", nil},
		{"slovak", file("ANSI", "1 NAME \xBCubom\xEDr /Kov\xE1\xE8/", "1 NOTE ve\xBEk\xFD, \xE8erven\xFD"),
			"1 NAME Ľubomír /Kováč/\n1 NOTE veľký, červený", "Windows-1250", nil},
		{"polish", file("ANSI", "1 NAME Micha\xB3 /Kami\xF1ski/", "1 NOTE W\xB3oc\xB3awek, \xA3\xF3d\x9F"),
			"1 NAME Michał /Kamiński/\n1 NOTE Włocławek, Łódź", "Windows-1250", nil},
		{"croatian", file("ANSI", "1 NAME \xD0uro /Petrovi\xE6/", "1 NOTE ro\xF0en u Vara\x9Edinu; \xC8akovec"),
			"1 NAME Đuro /Petrović/\n1 NOTE rođen u Varaždinu; Čakovec", "Windows-1250", nil},
		{"romanian", file("ANSI", "1 NAME Ion /B\xE3lan/", "1 NOTE n\xE3scut la Bra\xBAov, Constan\xFEa"),
			"1 NAME Ion /Bălan/\n1 NOTE născut la Braşov, Constanţa", "Windows-1250", nil},
		{"declared 1252 but czech", file("WINDOWS-1252", "1 NAME Ji\xF8\xED /Dvo\xF8\xE1k/"),
			"1 NAME Jiří /Dvořák/", "Windows-1250", []string{"charset-mismatch x1 WINDOWS-1252 -> Windows-1250"}},
		// The same bytes where they are western letters and signs.
		{"italian", file("ANSI", "1 NOTE Nicol\xF2 nacque luned\xEC a Cefal\xF9; perch\xE8 pi\xF9"),
			"1 NOTE Nicolò nacque lunedì a Cefalù; perchè più", "Windows-1252", nil},
		{"spanish with signs", file("ANSI", "1 NAME M\xAA Bego\xF1a /Mu\xF1oz/", "1 NOTE n\xBA 5, \xBFd\xF3nde?"),
			"1 NAME Mª Begoña /Muñoz/\n1 NOTE nº 5, ¿dónde?", "Windows-1252", nil},
		{"danish", file("ANSI", "1 NAME S\xF8ren /\xD8stergaard/", "1 NOTE f\xF8dt i K\xF8benhavn, d\xF8d p\xE5 Lolland; pr\xE6st"),
			"1 NAME Søren /Østergaard/\n1 NOTE født i København, død på Lolland; præst", "Windows-1252", nil},
		{"norwegian", file("ANSI", "1 NAME \xD8yvind /B\xF8e/", "1 NOTE fra Karm\xF8y, gift p\xE5 Bj\xF8rn\xF8ya"),
			"1 NAME Øyvind /Bøe/\n1 NOTE fra Karmøy, gift på Bjørnøya", "Windows-1252", nil},
		{"fractions and money", file("ANSI", "1 NOTE 2\xBC acres for \xA35, 3 m\xB3, see note\xB9"),
			"1 NOTE 2¼ acres for £5, 3 m³, see note¹", "Windows-1252", nil},

		// ISO-8859-2 without saying so: Š and Ž are where Windows has © and ®.
		{"latin-2 as ANSI, hungarian and slovak", file("ANSI", "1 NAME Gy\xF5z\xF5 /Sz\xFBcs/", "1 NOTE \xA9koda \xA9\xE1rka \xAEofia \xA5ubica"),
			"1 NAME Győző /Szűcs/\n1 NOTE Škoda Šárka Žofia Ľubica", "ISO-8859-2", nil},
		{"latin-2, no header, lower case", file("", "1 NOTE \xB9\xBBastn\xFD \xBEivot, \xE8erven\xFD"),
			"1 NOTE šťastný život, červený", "ISO-8859-2", nil},
		{"latin-2 declared as latin-1", file("ISO-8859-1", "1 NAME \xA9tefan /\xAEiak/", "1 NOTE Ko\xB9ice"),
			"1 NAME Štefan /Žiak/\n1 NOTE Košice", "ISO-8859-2", []string{"charset-mismatch x1 ISO-8859-1 -> ISO-8859-2"}},
		{"copyright sign in front of a word", file("ANSI", "1 NOTE \xA9Ancestry.com, Ren\xE9 Lef\xE8vre"),
			"1 NOTE ©Ancestry.com, René Lefèvre", "Windows-1252", nil},
		{"hungarian 1250 with signs", file("ANSI", "1 NOTE \xA9 2004 Sz\xFBcs Gy\xF5z\xF5, \xABf\xFBszeres\xBB, TreeMaker\xAE"),
			"1 NOTE © 2004 Szűcs Győző, «fűszeres», TreeMaker®", "Windows-1250", nil},
		{"hungarian 1250 with quotation marks", file("ANSI", "1 NOTE \xA9Sz\xFBcs \xA9Gy\xF5z\xF5 \x84f\xFBszeres\x94"),
			"1 NOTE ©Szűcs ©Győző „fűszeres”", "Windows-1250", nil},
		{"declared 1250 is not second-guessed", file("WINDOWS-1250", "1 NOTE \xA9koda \xAEofia Gy\xF5z\xF5"),
			"1 NOTE ©koda ®ofia Győző", "Windows-1250", nil},
	} {
		got, reps := importBody(t, c.raw)
		if got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
		var charset string
		var more []string
		for _, r := range reps {
			switch {
			case strings.HasPrefix(r, "charset x1 "):
				charset = strings.TrimPrefix(r, "charset x1 ")
			case strings.HasPrefix(r, "head-char "):
			default:
				more = append(more, r)
			}
		}
		if charset != c.charset {
			t.Errorf("%s: decoded as %q, want %q", c.name, charset, c.charset)
		}
		if !reflect.DeepEqual(more, c.more) {
			t.Errorf("%s: other repairs %q, want %q", c.name, more, c.more)
		}
	}
}

// A character cut in two by a byte-counting line wrap is put back together.
func TestSplitCharacters(t *testing.T) {
	const want = "A nagymama Kecskeméten született, majd Győrbe költözött."
	note := func(t *testing.T, raw []byte) (string, []string) {
		t.Helper()
		doc, reps, err := Import(raw)
		if err != nil {
			t.Fatalf("Import: %v", err)
		}
		checkCanonical(t, doc.Serialize())
		return doc.Record("I99").Child("NOTE").Text(), repairStrings(reps)
	}
	cutNote := "0 @I99@ INDI\n1 NAME Erzs\xc3\xa9bet /Kov\xc3\xa1cs/\n1 NOTE A nagymama Kecskem\xc3\xa9ten sz\xc3\n2 CONC \xbcletett, majd Gy\xc5\n2 CONC \x91rbe k\xc3\xb6lt\xc3\xb6z\xc3\xb6tt.\n0 TRLR\n"
	const head = "0 HEAD\n1 SOUR FTM\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n"

	// In a file with plenty of other UTF-8 text.
	var b strings.Builder
	b.WriteString(head)
	for i := range 30 {
		b.WriteString("0 @I" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "@ INDI\n1 NAME Győző /Szűcs/\n1 BIRT\n2 PLAC Hódmezővásárhely, Csongrád\n")
	}
	b.WriteString(cutNote)
	got, reps := note(t, []byte(b.String()))
	if got != want || !reflect.DeepEqual(reps, []string{"split-chars x2 @129"}) {
		t.Errorf("large file: %q, repairs %q", got, reps)
	}

	// Where the cut characters are the only ones outside ASCII: the file
	// must not be taken for a code page because of them.
	small := head + "0 @I99@ INDI\n1 NAME Anna /Nagy/\n1 NOTE A nagymama Kecskemeten sz\xc3\n2 CONC \xbcletett, majd Gy\xc5\n2 CONC \x91rbe koltozott.\n0 TRLR\n"
	got, reps = note(t, []byte(small))
	if got != "A nagymama Kecskemeten született, majd Győrbe koltozott." || !reflect.DeepEqual(reps, []string{"split-chars x2 @9"}) {
		t.Errorf("small file: %q, repairs %q", got, reps)
	}

	// With a byte order mark, CR LF and an indented CONC line.
	bom := "\xef\xbb\xbf" + strings.ReplaceAll(strings.ReplaceAll(small, "2 CONC", "  2  CONC"), "\n", "\r\n")
	got, reps = note(t, []byte(bom))
	if got != "A nagymama Kecskemeten született, majd Győrbe koltozott." ||
		!reflect.DeepEqual(reps, []string{"bom x1", "split-chars x2 @9", "leading-space x2 @10", "spacing x2 @10", "line-endings x1"}) {
		t.Errorf("with BOM: %q, repairs %q", got, reps)
	}

	// ANSEL: the diacritic ends a line, its letter starts the CONC line.
	ansel := "0 HEAD\n1 GEDC\n2 VERS 5.5\n2 FORM LINEAGE-LINKED\n1 CHAR ANSEL\n0 @I99@ INDI\n1 NAME J\xe2anos /Kov\xe2acs/\n1 NOTE sz\xe8uletett Gy\xee\n2 CONC orben, \xe2\n2 CONC Arp\xe2ad\n0 TRLR\n"
	got, reps = note(t, []byte(ansel))
	if got != "született Győrben, Árpád" || !reflect.DeepEqual(reps, []string{"split-chars x2 @8", "charset x1 ANSEL", "head-char x1 ANSEL"}) {
		t.Errorf("ANSEL: %q, repairs %q", got, reps)
	}

	// Every place a wrap can cut, also two at once and inside characters
	// of three and four bytes.
	text := "Győző 𝄞 és € meg árvíztűrő 🌳"
	for i := 1; i < len(text); i++ {
		for j := i + 1; j <= len(text); j++ {
			if j < len(text) && !utf8.RuneStart(text[j]) && strings.IndexFunc(text[i:j], func(r rune) bool { return r != utf8.RuneError }) < 0 {
				// Both cuts inside one character: a CONC line of one or
				// two bytes, which no wrap produces.
				continue
			}
			in := head + "0 @I1@ INDI\n1 NAME Győző /Szűcs/\n0 @I99@ INDI\n1 NOTE " + text[:i] + "\n2 CONC " + text[i:j] + "\n"
			if j < len(text) {
				in += "2 CONC " + text[j:] + "\n"
			}
			in += "0 TRLR\n"
			doc, reps, err := Import([]byte(in))
			if err != nil {
				t.Fatalf("cuts at %d and %d: %v", i, j, err)
			}
			if got := doc.Record("I99").Child("NOTE").Text(); got != text {
				t.Fatalf("cuts at %d and %d: %q, repairs %q", i, j, got, repairStrings(reps))
			}
			for _, r := range reps {
				if r.Code != RepairSplitChars {
					t.Fatalf("cuts at %d and %d: repairs %q", i, j, repairStrings(reps))
				}
			}
		}
	}

	// Not a cut: the second half is not on a CONC line. The halves stay
	// what they are, damage.
	for _, in := range []string{
		"1 NOTE Gy\xc5\n2 CONT \x91r",   // a line break in between
		"1 NOTE Gy\xc5\n1 NOTE \x91r",   // another line
		"1 NOTE Gy\xc5\n2 CONC",         // nothing follows
		"1 NOTE Gy\xc5\n2 CONC r",       // no second half
		"1 NOTE Gy\xe2\x82\n2 CONC r",   // two of three bytes, then a letter
		"1 NOTE Gy\xc5\n\n2 CONC \x91r", // an empty line in between
	} {
		raw := head + "0 @I1@ INDI\n1 NAME Győző /Szűcs/\n2 GIVN Győző\n2 SURN Szűcs\n1 NOTE árvíztűrő tükörfúrógép\n0 @I99@ INDI\n" + in + "\n0 TRLR\n"
		doc, reps, err := Import([]byte(raw))
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		damaged := false
		for _, r := range reps {
			if r.Code == RepairSplitChars {
				t.Errorf("%q: mended as a cut character: %q", in, repairStrings(reps))
			}
			damaged = damaged || r.Code == RepairInvalidBytes
		}
		if !damaged || !strings.Contains(string(doc.Serialize()), "\ufffd") {
			t.Errorf("%q: the damage is not reported: %q", in, repairStrings(reps))
		}
	}

	// A code page file is not touched by it, whatever its bytes look like:
	// Ĺ (C5) ends a line and ‘ (91) starts the CONC line.
	cp := file("ANSI", "1 NOTE Gy\xF5z\xF5 f\xFBszeres \xC5", "2 CONC \x91x")
	body, reps := importBody(t, cp)
	if body != "1 NOTE Győző fűszeres Ĺ\n2 CONC ‘x" || !reflect.DeepEqual(reps, []string{"charset x1 Windows-1250", "head-char x1 ANSI"}) {
		t.Errorf("code page: %q, repairs %q", body, reps)
	}
}

func TestUTF8Detection(t *testing.T) {
	for _, c := range []struct {
		name    string
		raw     []byte
		want    string
		repairs []string
	}{
		{"plain", file("UTF-8", "1 NAME Győző /Szűcs/"), "1 NAME Győző /Szűcs/", nil},
		{"ascii under any header", file("ANSEL", "1 NAME Janos /Kovacs/"), "1 NAME Janos /Kovacs/", []string{"head-char x1 ANSEL"}},
		{"utf-8 under an ansel header", file("ANSEL", "1 NAME Győző /Szűcs/"), "1 NAME Győző /Szűcs/",
			[]string{"charset-mismatch x1 ANSEL -> UTF-8", "head-char x1 ANSEL"}},
		{"utf-8 under an ansi header", file("ANSI", "1 NAME Győző /Szűcs/"), "1 NAME Győző /Szűcs/", []string{"head-char x1 ANSI"}},
		{"utf-8 called unicode", file("UNICODE", "1 NAME Győző /Szűcs/"), "1 NAME Győző /Szűcs/", []string{"head-char x1 UNICODE"}},
		{"a damaged byte in utf-8", file("UTF-8", "1 NAME Győző /Szűcs/", "1 NOTE hib\xE1s bájt, de a többi rendes: árvíztűrő"),
			"1 NAME Győző /Szűcs/\n1 NOTE hib\ufffds bájt, de a többi rendes: árvíztűrő", []string{"invalid-bytes x1"}},
		{"a cut-off sequence at the end of a line", file("UTF-8", "1 NAME Győző /Szűcs/", "1 NOTE árvíztűrő tükörfúrógé\xC3"),
			"1 NAME Győző /Szűcs/\n1 NOTE árvíztűrő tükörfúrógé\ufffd", []string{"invalid-bytes x1"}},
		{"bom then damage", append([]byte("\xef\xbb\xbf"), file("UTF-8", "1 NOTE \xff ő")...), "1 NOTE \ufffd ő",
			[]string{"bom x1", "invalid-bytes x1"}},
		{"four-byte characters", file("UTF-8", "1 NOTE 😀 𝄞"), "1 NOTE 😀 𝄞", nil},
	} {
		got, reps := importBody(t, c.raw)
		if got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
		if !reflect.DeepEqual(reps, c.repairs) {
			t.Errorf("%s: repairs %q, want %q", c.name, reps, c.repairs)
		}
	}
}

func TestUTF16(t *testing.T) {
	text := string(file("UNICODE", "1 NAME Győző /Szűcs/", "1 NOTE 😀 𝄞 Ł"))
	const want = "1 NAME Győző /Szűcs/\n1 NOTE 😀 𝄞 Ł"
	for _, c := range []struct {
		name    string
		raw     []byte
		charset string
	}{
		{"little endian with mark", utf16Bytes(text, false, true), "UTF-16LE"},
		{"big endian with mark", utf16Bytes(text, true, true), "UTF-16BE"},
		{"little endian without mark", utf16Bytes(text, false, false), "UTF-16LE"},
		{"big endian without mark", utf16Bytes(text, true, false), "UTF-16BE"},
		{"crlf", utf16Bytes(strings.ReplaceAll(text, "\n", "\r\n"), false, true), "UTF-16LE"},
	} {
		got, reps := importBody(t, c.raw)
		if got != want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, want)
		}
		if len(reps) == 0 || reps[0] != "charset x1 "+c.charset {
			t.Errorf("%s: repairs %q", c.name, reps)
		}
	}

	// Damage: half a character at the end, and surrogates without partner.
	odd := append(utf16Bytes(text, false, true), 0x41)
	if _, reps := importBody(t, odd); !reflect.DeepEqual(reps, []string{"charset x1 UTF-16LE", "invalid-bytes x1", "head-char x1 UNICODE"}) {
		t.Errorf("odd length: %q", reps)
	}
	lone := utf16Bytes(string(file("UNICODE", "1 NOTE a")), true, true)
	lone = append(lone[:len(lone)-16], append([]byte{0xD8, 0x3D, 0x00, 'b', 0xDC, 0x00}, lone[len(lone)-16:]...)...)
	got, reps := importBody(t, lone)
	if got != "1 NOTE a\ufffdb\ufffd" || !reflect.DeepEqual(reps, []string{"charset x1 UTF-16BE", "invalid-bytes x2", "head-char x1 UNICODE"}) {
		t.Errorf("lone surrogates: %q %q", got, reps)
	}
}

func TestANSEL(t *testing.T) {
	// byte sequences and what they are
	for in, want := range map[string]string{
		"\xE2a": "á", "\xE2e": "é", "\xE2i": "í", "\xE2o": "ó", "\xE8o": "ö", "\xEEo": "ő", "\xE2u": "ú", "\xE8u": "ü", "\xEEu": "ű",
		"\xE2A": "Á", "\xE2E": "É", "\xE2I": "Í", "\xE2O": "Ó", "\xE8O": "Ö", "\xEEO": "Ő", "\xE2U": "Ú", "\xE8U": "Ü", "\xEEU": "Ű",
		"\xE1a": "à", "\xE3e": "ê", "\xE4n": "ñ", "\xE9c": "č", "\xE9s": "š", "\xE9z": "ž", "\xEAa": "å", "\xF0c": "ç",
		"\xF1a": "ą", "\xE6a": "ă", "\xE7z": "ż", "\xE5a": "ā", "\xF2a": "ạ", "\xE8a": "ä", "\xF7s": "ș",
		"\xA1": "Ł", "\xB1": "ł", "\xA2": "Ø", "\xB2": "ø", "\xA3": "Đ", "\xB3": "đ", "\xA4": "Þ", "\xB4": "þ",
		"\xA5": "Æ", "\xB5": "æ", "\xA6": "Œ", "\xB6": "œ", "\xBA": "ð", "\xB8": "ı", "\xB9": "£", "\xC3": "©",
		"\xC0": "°", "\xCF": "ß", "\xC7": "ß", "\xC5": "¿", "\xC6": "¡", "\xAA": "®", "\xAB": "±", "\xC8": "€",
		"\xA8": "·", "\xA9": "♭", "\xC4": "♯", "\xC1": "ℓ", "\xC2": "℗", "\xAC": "Ơ", "\xBD": "ư",
		"Gy\xEEoz\xEEo Sz\xEEucs":   "Győző Szűcs",
		"\xE2Arv\xE2izt\xEEur\xEEo": "Árvíztűrő",
		"\xE2\xF2a":                 "\u1ea1\u0301",   // two diacritics on one letter: both survive
		"\xEBt\xECs":                "t\ufe20s\ufe21", // ligature halves
		"a\xE2 b":                   "a \u0301b",      // a diacritic before a space stands on the space
	} {
		got, bad := decodeANSEL([]byte(in))
		if got != want || bad != 0 {
			t.Errorf("decodeANSEL(%q) = %q (%d bad), want %q", in, got, bad, want)
		}
	}
	// Every table entry gives valid, composed text.
	for b := 0x80; b < 0x100; b++ {
		got, _ := decodeANSEL([]byte{byte(b), 'o'})
		if !utf8.ValidString(got) || got == "" {
			t.Errorf("byte %#x: %q", b, got)
		}
	}
	// Damage.
	for in, want := range map[string]string{
		"a\xE2\nb":   "a\nb",     // diacritic at the end of a line: dropped
		"ab\xEE":     "ab",       // ... and at the end of the file
		"a\x80b":     "a\ufffdb", // not an ANSEL byte
		"a\xFFb\xD0": "a\ufffdb\ufffd",
	} {
		got, bad := decodeANSEL([]byte(in))
		if got != want || bad == 0 {
			t.Errorf("decodeANSEL(%q) = %q (%d bad), want %q and a count", in, got, bad, want)
		}
	}

	// Through Import, with the repairs.
	got, reps := importBody(t, file("ANSEL", "1 NAME Gy\xEEoz\xEEo /Sz\xEEucs/", "1 NOTE \xA1\xE2od\xE2z, stra\xCFe, 21 \xC0C \xE2", "1 NOTE v\xE2eg\xE2e"))
	if want := "1 NAME Győző /Szűcs/\n1 NOTE Łódź, straße, 21 °C \n1 NOTE végé"; got != want {
		t.Errorf("ANSEL import:\n got  %q\n want %q", got, want)
	}
	if want := []string{"charset x1 ANSEL", "invalid-bytes x1", "head-char x1 ANSEL"}; !reflect.DeepEqual(reps, want) {
		t.Errorf("ANSEL repairs %q, want %q", reps, want)
	}
}

// A header that says ANSEL is believed only as far as the bytes allow.
func TestANSELOrCodePage(t *testing.T) {
	for _, c := range []struct {
		name    string
		body    []string
		want    string
		charset string
	}{
		{"ansel", []string{"1 NAME J\xE2anos /Kov\xE2acs/"}, "1 NAME János /Kovács/", "ANSEL"},
		{"ansel with a stray accent", []string{"1 NAME J\xE2anos /Kov\xE2acs/", "1 NOTE v\xE2eg\xE2"}, "1 NAME János /Kovács/\n1 NOTE vég", "ANSEL"},
		{"ansel, german", []string{"1 NAME J\xE8urgen /M\xE8uller/", "1 NOTE Stra\xCFe, K\xE8oln"}, "1 NAME Jürgen /Müller/\n1 NOTE Straße, Köln", "ANSEL"},
		{"ansel, polish and czech", []string{"1 NAME Stanis\xB1aw /\xE9Capek/", "1 NOTE \xA1\xE2od\xE2z, Plze\xE9n, W\xF1egr\xF2ow"}, "1 NAME Stanisław /Čapek/\n1 NOTE Łódź, Plzeň, Węgrọw", "ANSEL"},
		{"ansel, two accents on one letter", []string{"1 NAME Nguy\xE3\xF2en /Vi\xE3\xF2et/"}, "1 NAME Nguyện /Việt/", "ANSEL"},
		{"code page: accents before consonants", []string{"1 NAME Zolt\xE1n /Moln\xE1r/"}, "1 NAME Zoltán /Molnár/", "Windows-1252"},
		{"code page: accents at the end of words", []string{"1 NAME Ren\xE9 /Dupr\xE9/"}, "1 NAME René /Dupré/", "Windows-1252"},
		{"code page: hungarian", []string{"1 NAME Gy\xF5z\xF5 /Sz\xFBcs/", "1 NOTE \xC9desanyja \xD6rd\xF6g Vikt\xF3ria, sz\xFClet\xE9si helye Ny\xEDregyh\xE1za."},
			"1 NAME Győző /Szűcs/\n1 NOTE Édesanyja Ördög Viktória, születési helye Nyíregyháza.", "Windows-1250"},
		{"code page: french", []string{"1 NOTE N\xE9 \xE0 Besan\xE7on, \xE9lev\xE9 par sa m\xE8re; d\xE9c\xE9d\xE9 en ao\xFBt."},
			"1 NOTE Né à Besançon, élevé par sa mère; décédé en août.", "Windows-1252"},
		// Known limit: so little text that every byte also makes sense as ANSEL.
		{"too little to tell", []string{"1 NOTE K\xE9t sor"}, "1 NOTE Kť sor", "ANSEL"},
	} {
		got, reps := importBody(t, file("ANSEL", c.body...))
		if got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
		charset, mismatch := "", false
		for _, r := range reps {
			if strings.HasPrefix(r, "charset x1 ") {
				charset = strings.TrimPrefix(r, "charset x1 ")
			}
			if strings.HasPrefix(r, "charset-mismatch ") {
				mismatch = true
			}
		}
		if charset != c.charset || mismatch != (c.charset != "ANSEL") {
			t.Errorf("%s: decoded as %q (mismatch reported: %v), want %q; repairs %q", c.name, charset, mismatch, c.charset, reps)
		}
	}
}

func TestClassifyDeclared(t *testing.T) {
	for in, want := range map[string]declaredClass{
		"": declNone, "ANSI": declNone, "ASCII": declNone, "whatever": declNone,
		"UTF-8": declUTF8, "utf8": declUTF8, "UTF 8": declUTF8, "UNICODE": declUTF8, "UTF-16": declUTF8,
		"ANSEL": declANSEL, "ansel": declANSEL,
		"WINDOWS-1250": decl1250, "CP1250": decl1250, "windows 1250": decl1250, "Win1250": decl1250,
		"WINDOWS-1252": decl1252, "CP1252": decl1252, "ISO-8859-1": decl1252, "ISO8859-1": decl1252, "LATIN1": decl1252, "IBM WINDOWS": decl1252,
		"ISO-8859-2": declLatin2, "Latin-2": declLatin2,
		"IBMPC": declForeign, "IBM DOS": declForeign, "MSDOS": declForeign, "MACINTOSH": declForeign, "CP437": declForeign, "CP852": declForeign, "OEM": declForeign,
	} {
		if got := classifyDeclared(in); got != want {
			t.Errorf("classifyDeclared(%q) = %d, want %d", in, got, want)
		}
	}
	h := sniffHeader([]byte("0 HEAD\r\n1 SOUR X\r\n  1 char  IBM WINDOWS \r\n1 LANG Hungarian\r\n0 @I1@ INDI\r\n1 CHAR ANSEL\r\n"))
	if h.char != "IBM WINDOWS" || !h.hungarian {
		t.Errorf("sniffHeader = %+v", h)
	}
	if h := sniffHeader([]byte("0 HEAD\n0 @I1@ INDI\n1 CHAR ANSEL\n1 LANG Hungarian\n")); h.char != "" || h.hungarian {
		t.Errorf("sniffHeader read past the header: %+v", h)
	}
}
