package gedcom

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitAndJoinName(t *testing.T) {
	for _, c := range []struct {
		in                     string
		given, surname, suffix string
	}{
		{"János /Kovács/", "János", "Kovács", ""},
		{"/Kovács/ János", "János", "Kovács", ""},
		{"János Péter /Kovács/", "János Péter", "Kovács", ""},
		{"János /Kovács/ ifj.", "János", "Kovács", "ifj."},
		{"János/Kovács/", "János", "Kovács", ""},
		{"  János   Péter  /  Nagy   Kovács  /  ", "János Péter", "Nagy Kovács", ""},
		{"/Kovács/", "", "Kovács", ""},
		{"János //", "János", "", ""},
		{"János", "János", "", ""},
		{"Kovács Jánosné", "Kovács Jánosné", "", ""},
		{"János /Kovács", "János", "Kovács", ""},
		{"/Kovács", "", "Kovács", ""},
		{"Ludwig /van Beethoven/", "Ludwig", "van Beethoven", ""},
		{"János /Kovács/ /Nagy/", "János", "Kovács", "Nagy"},
		{"//", "", "", ""},
		{"", "", "", ""},
	} {
		g, s, x := SplitName(c.in)
		if g != c.given || s != c.surname || x != c.suffix {
			t.Errorf("SplitName(%q) = %q, %q, %q; want %q, %q, %q", c.in, g, s, x, c.given, c.surname, c.suffix)
		}
	}
	for _, c := range []struct{ given, surname, want string }{
		{"János", "Kovács", "János /Kovács/"},
		{"", "Kovács", "/Kovács/"},
		{"János", "", "János //"},
		{"", "", ""},
		{" János  Péter ", " Nagy  Kovács ", "János Péter /Nagy Kovács/"},
		{"Já/nos", "Ko/vács", "Já nos /Ko vács/"},
	} {
		got := JoinName(c.given, c.surname)
		if got != c.want {
			t.Errorf("JoinName(%q, %q) = %q, want %q", c.given, c.surname, got, c.want)
		}
		g, s, _ := SplitName(got)
		if g != squeeze(strings.ReplaceAll(c.given, "/", " ")) || s != squeeze(strings.ReplaceAll(c.surname, "/", " ")) {
			t.Errorf("SplitName(JoinName(%q, %q)) = %q, %q", c.given, c.surname, g, s)
		}
	}
}

func record(t *testing.T, s string) *Node {
	t.Helper()
	n, err := ParseRecord(s)
	if err != nil {
		t.Fatalf("ParseRecord: %v", err)
	}
	return n
}

func TestReadNames(t *testing.T) {
	for _, c := range []struct {
		name string
		rec  string
		want []Name
	}{
		{"given first with pieces", "0 @I1@ INDI\n1 NAME János /Kovács/\n2 GIVN János\n2 SURN Kovács\n",
			[]Name{{Given: "János", Surname: "Kovács", Full: "János Kovács"}}},
		{"surname first", "0 @I1@ INDI\n1 NAME /Kovács/ János\n",
			[]Name{{Given: "János", Surname: "Kovács", Full: "Kovács János"}}},
		{"no slashes, pieces decide", "0 @I1@ INDI\n1 NAME Kovács János\n2 GIVN János\n2 SURN Kovács\n",
			[]Name{{Given: "János", Surname: "Kovács", Full: "Kovács János"}}},
		{"no slashes, only a surname piece", "0 @I1@ INDI\n1 NAME János Kovács\n2 SURN Kovács\n",
			[]Name{{Given: "János", Surname: "Kovács", Full: "János Kovács"}}},
		{"empty name line, pieces only", "0 @I1@ INDI\n1 NAME\n2 GIVN János\n2 SURN Kovács\n",
			[]Name{{Given: "János", Surname: "Kovács", Full: "János Kovács"}}},
		{"the line wins over the pieces", "0 @I1@ INDI\n1 NAME János /Kovács/\n2 GIVN Jani\n2 SURN Kovacs\n",
			[]Name{{Given: "János", Surname: "Kovács", Full: "János Kovács"}}},
		{"suffix on the line and as a piece", "0 @I1@ INDI\n1 NAME János /Kovács/ ifj.\n1 NAME Béla /Kovács/\n2 NSFX id.\n",
			[]Name{{Given: "János", Surname: "Kovács", Suffix: "ifj.", Full: "János Kovács ifj."}, {Given: "Béla", Surname: "Kovács", Suffix: "id.", Full: "Béla Kovács"}}},
		{"long name over a conc line", "0 @I1@ INDI\n1 NAME Mária Terézia /Nagykőrösi-Kiskun\n2 CONC félegyházi/\n",
			[]Name{{Given: "Mária Terézia", Surname: "Nagykőrösi-Kiskunfélegyházi", Full: "Mária Terézia Nagykőrösi-Kiskunfélegyházi"}}},
		{"married name as a second name", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 NAME Kovács Jánosné\n2 TYPE married\n",
			[]Name{{Given: "Erzsébet", Surname: "Szűcs", Full: "Erzsébet Szűcs"}, {Type: "married", Given: "Kovács Jánosné", Full: "Kovács Jánosné"}}},
		{"type in capitals", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n2 TYPE BIRTH\n1 NAME Erzsébet /Kovács/\n2 TYPE  Married \n",
			[]Name{{Type: "birth", Given: "Erzsébet", Surname: "Szűcs", Full: "Erzsébet Szűcs"}, {Type: "married", Given: "Erzsébet", Surname: "Kovács", Full: "Erzsébet Kovács"}}},
		{"myheritage: married surname", "0 @I1@ INDI\n1 NAME Borbála /Takács/\n2 _MARNM Juhász\n",
			[]Name{{Given: "Borbála", Surname: "Takács", Full: "Borbála Takács"}, {Type: "married", Given: "Borbála", Surname: "Juhász", Full: "Borbála Juhász"}}},
		{"myheritage on a surname-first name", "0 @I1@ INDI\n1 NAME /Takács/ Borbála\n2 _MARNM Juhász\n",
			[]Name{{Given: "Borbála", Surname: "Takács", Full: "Takács Borbála"}, {Type: "married", Given: "Borbála", Surname: "Juhász", Full: "Juhász Borbála"}}},
		{"webtrees: whole married name", "0 @I1@ INDI\n1 NAME Mária /Nagy/\n2 _MARNM Mária /Kovács/\n",
			[]Name{{Given: "Mária", Surname: "Nagy", Full: "Mária Nagy"}, {Type: "married", Given: "Mária", Surname: "Kovács", Full: "Mária Kovács"}}},
		{"free-text _MARNM", "0 @I1@ INDI\n1 NAME Mária /Nagy/\n2 _MARNM Kovács Jánosné\n",
			[]Name{{Given: "Mária", Surname: "Nagy", Full: "Mária Nagy"}, {Type: "married", Given: "Kovács Jánosné", Full: "Kovács Jánosné"}}},
		{"_MARNM under the person", "0 @I1@ INDI\n1 NAME Mária /Nagy/\n1 _MARNM Kovács\n",
			[]Name{{Given: "Mária", Surname: "Nagy", Full: "Mária Nagy"}, {Type: "married", Given: "Mária", Surname: "Kovács", Full: "Mária Kovács"}}},
		{"the same married name twice", "0 @I1@ INDI\n1 NAME Mária /Nagy/\n2 _MARNM Mária /Kovács/\n1 NAME Mária /Kovács/\n2 TYPE married\n1 _MARNM   \n",
			[]Name{{Given: "Mária", Surname: "Nagy", Full: "Mária Nagy"}, {Type: "married", Given: "Mária", Surname: "Kovács", Full: "Mária Kovács"}}},
		{"no name", "0 @I1@ INDI\n1 SEX F\n", nil},
		// A title named by NPFX is not a given name; a surname prefix
		// (SPFX) stays with the surname.
		{"title and surname prefix", "0 @I1@ INDI\n1 NAME Dr. János /van Kovács/ ifj.\n2 NPFX Dr.\n2 GIVN János\n2 SPFX van\n2 SURN Kovács\n2 NSFX ifj.\n",
			[]Name{{Prefix: "Dr.", Given: "János", Surname: "van Kovács", Suffix: "ifj.", Full: "Dr. János van Kovács ifj."}}},
		{"title, surname first", "0 @I1@ INDI\n1 NAME /Kovács/ özv. Mária\n2 NPFX özv.\n",
			[]Name{{Prefix: "özv.", Given: "Mária", Surname: "Kovács", Full: "Kovács özv. Mária"}}},
		{"title that the line does not have", "0 @I1@ INDI\n1 NAME János /Kovács/\n2 NPFX Dr.\n",
			[]Name{{Prefix: "Dr.", Given: "János", Surname: "Kovács", Full: "János Kovács"}}},
		{"title only", "0 @I1@ INDI\n1 NAME Dr. /Kovács/\n2 NPFX Dr.\n",
			[]Name{{Prefix: "Dr.", Given: "", Surname: "Kovács", Full: "Dr. Kovács"}}},
		{"a given name that only starts like the title", "0 @I1@ INDI\n1 NAME Drága /Kovács/\n2 NPFX Dr\n",
			[]Name{{Prefix: "Dr", Given: "Drága", Surname: "Kovács", Full: "Drága Kovács"}}},
	} {
		if got := ReadNames(record(t, c.rec)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %+v\n want %+v", c.name, got, c.want)
		}
	}
}

func TestSetName(t *testing.T) {
	for _, c := range []struct {
		name           string
		rec            string
		given, surname string
		want           string
	}{
		{"new", "0 NAME\n", "János", "Kovács", "0 NAME János /Kovács/\n1 GIVN János\n1 SURN Kovács\n"},
		{"change both, keep the rest", "0 NAME János /Kovács/\n1 TYPE birth\n1 GIVN János\n1 NICK Jani\n1 SURN Kovács\n1 SOUR @S1@\n2 PAGE 12\n", "Janó", "Kovách",
			"0 NAME Janó /Kovách/\n1 TYPE birth\n1 GIVN Janó\n1 NICK Jani\n1 SURN Kovách\n1 SOUR @S1@\n2 PAGE 12\n"},
		{"pieces are added where missing", "0 NAME János /Kovács/\n1 SOUR @S1@\n", "János", "Kovách",
			"0 NAME János /Kovách/\n1 GIVN János\n1 SURN Kovách\n1 SOUR @S1@\n"},
		{"surname piece goes after the given piece", "0 NAME János\n1 NICK Jani\n1 GIVN János\n", "János", "Kovács",
			"0 NAME János /Kovács/\n1 NICK Jani\n1 GIVN János\n1 SURN Kovács\n"},
		{"surname first becomes given first", "0 NAME /Kovács/ János\n", "János", "Kovács", "0 NAME János /Kovács/\n1 GIVN János\n1 SURN Kovács\n"},
		{"suffix stays", "0 NAME János /Kovács/ ifj.\n1 NSFX ifj.\n", "Jani", "Kovács", "0 NAME Jani /Kovács/ ifj.\n1 GIVN Jani\n1 SURN Kovács\n1 NSFX ifj.\n"},
		{"suffix goes when there is no given name left", "0 NAME János /Kovács/ ifj.\n1 NSFX ifj.\n", "", "Kovács", "0 NAME /Kovács/\n1 SURN Kovács\n1 NSFX ifj.\n"},
		{"no surname", "0 NAME János /Kovács/\n1 GIVN János\n1 SURN Kovács\n", "János", "", "0 NAME János //\n1 GIVN János\n"},
		{"no given name", "0 NAME János /Kovács/\n1 GIVN János\n1 SURN Kovács\n", "", "Kovács", "0 NAME /Kovács/\n1 SURN Kovács\n"},
		{"both empty", "0 NAME János /Kovács/\n1 GIVN János\n1 SURN Kovács\n1 NOTE marad\n", "", "", "0 NAME\n1 NOTE marad\n"},
		{"a double space is tidied", "0 NAME János  /Kovács/\n1 GIVN János\n1 SURN Kovács\n", "János", "Kovács", "0 NAME János /Kovács/\n1 GIVN János\n1 SURN Kovács\n"},
		{"slashes and line breaks in the parts", "0 NAME\n", "Já/nos\nPéter", " Ko/vács\r\n", "0 NAME Já nos Péter /Ko vács/\n1 GIVN Já nos Péter\n1 SURN Ko vács\n"},
		// NPFX and SPFX: the title stays on the line and out of GIVN, the
		// surname prefix stays out of SURN.
		{"title and surname prefix, unchanged name", "0 NAME Dr. János /van Kovács/ ifj.\n1 NPFX Dr.\n1 GIVN János\n1 SPFX van\n1 SURN Kovács\n1 NSFX ifj.\n", "János", "van Kovács",
			"0 NAME Dr. János /van Kovács/ ifj.\n1 NPFX Dr.\n1 GIVN János\n1 SPFX van\n1 SURN Kovács\n1 NSFX ifj.\n"},
		{"title and surname prefix, both parts change", "0 NAME Dr. János /van Kovács/\n1 NPFX Dr.\n1 GIVN János\n1 SPFX van\n1 SURN Kovács\n", "Jani", "van Kovách",
			"0 NAME Dr. Jani /van Kovách/\n1 NPFX Dr.\n1 GIVN Jani\n1 SPFX van\n1 SURN Kovách\n"},
		{"given name passed with its title", "0 NAME Dr. János /Kovács/\n1 NPFX Dr.\n1 GIVN János\n1 SURN Kovács\n", "Dr. Jani", "Kovács",
			"0 NAME Dr. Jani /Kovács/\n1 NPFX Dr.\n1 GIVN Jani\n1 SURN Kovács\n"},
		{"pieces written by a program that ignores them", "0 NAME Dr. János /van Kovács/\n1 NPFX Dr.\n1 SPFX van\n", "János", "van Kovács",
			"0 NAME Dr. János /van Kovács/\n1 NPFX Dr.\n1 GIVN János\n1 SPFX van\n1 SURN Kovács\n"},
		{"surname prefix no longer there", "0 NAME János /van Kovács/\n1 GIVN János\n1 SPFX van\n1 SURN Kovács\n", "János", "Kovács",
			"0 NAME János /Kovács/\n1 GIVN János\n1 SURN Kovács\n"},
		{"surname prefix with another surname", "0 NAME János /van Kovács/\n1 GIVN János\n1 SPFX van\n1 SURN Kovács\n", "János", "van Nagy",
			"0 NAME János /van Nagy/\n1 GIVN János\n1 SPFX van\n1 SURN Nagy\n"},
		{"title that the line never had", "0 NAME János /Kovács/\n1 NPFX Dr.\n1 GIVN János\n1 SURN Kovács\n", "Jani", "Kovács",
			"0 NAME Jani /Kovács/\n1 NPFX Dr.\n1 GIVN Jani\n1 SURN Kovács\n"},
		{"title, no given name", "0 NAME Dr. János /Kovács/\n1 NPFX Dr.\n1 GIVN János\n1 SURN Kovács\n", "", "Kovács",
			"0 NAME Dr. /Kovács/\n1 NPFX Dr.\n1 SURN Kovács\n"},
		{"conc lines of the old name go", "0 NAME Mária /Nagykőrösi-Kiskun\n1 CONC félegyházi/\n1 GIVN Mária\n", "Mária", "Nagy", "0 NAME Mária /Nagy/\n1 GIVN Mária\n1 SURN Nagy\n"},
	} {
		n := record(t, c.rec)
		SetName(n, c.given, c.surname)
		if got := n.String(); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}

	// Very long names stay within the line limit and read back whole.
	given := strings.Repeat("Árvíztűrő ", 30)
	surname := strings.Repeat("Tükörfúró-", 30)
	n := NewName(given, surname)
	nm := ReadName(n)
	if nm.Given != Clean(given, FieldName) || nm.Surname != Clean(surname, FieldName) {
		t.Errorf("long name read back as %q / %q", nm.Given, nm.Surname)
	}
	if nm.Given != n.ChildText("GIVN") || nm.Surname != n.ChildText("SURN") {
		t.Error("pieces differ from the line")
	}
	for _, l := range strings.SplitAfter(n.String(), "\n") {
		if len(l) > MaxLineLen {
			t.Errorf("line of %d bytes", len(l))
		}
	}
}

// What ReadName returns can be written back with SetName without changing a
// byte, pieces and all.
func TestNameEchoChangesNothing(t *testing.T) {
	for _, rec := range []string{
		"0 NAME János /Kovács/\n1 GIVN János\n1 SURN Kovács\n",
		"0 NAME Dr. János /van Kovács/ ifj.\n1 NPFX Dr.\n1 GIVN János\n1 SPFX van\n1 SURN Kovács\n1 NSFX ifj.\n",
		"0 NAME Dr. /Kovács/\n1 NPFX Dr.\n1 SURN Kovács\n",
		"0 NAME id. Kovács János /de Kovács/\n1 NPFX id.\n1 GIVN Kovács János\n1 SPFX de\n1 SURN Kovács\n",
	} {
		n := record(t, rec)
		nm := ReadName(n)
		SetName(n, nm.Given, nm.Surname)
		if got := n.String(); got != rec {
			t.Errorf("echo changed the name:\n got  %q\n want %q", got, rec)
		}
		if again := ReadName(n); again != nm {
			t.Errorf("read back as %+v, was %+v", again, nm)
		}
	}
}

func TestSetMarriedName(t *testing.T) {
	const base = "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n2 GIVN Erzsébet\n2 SURN Szűcs\n1 SEX F\n"
	for _, c := range []struct {
		name, rec, full, want string
	}{
		{"add", base, "Kovács Jánosné", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n2 GIVN Erzsébet\n2 SURN Szűcs\n1 NAME Kovács Jánosné\n2 TYPE married\n1 SEX F\n"},
		{"change", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 NAME Kovács Jánosné\n2 TYPE married\n2 SOUR @S1@\n1 SEX F\n", "Kovácsné Szűcs Erzsébet",
			"0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 NAME Kovácsné Szűcs Erzsébet\n2 TYPE married\n2 SOUR @S1@\n1 SEX F\n"},
		{"remove", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 NAME Kovács Jánosné\n2 TYPE MARRIED\n1 SEX F\n", "  ", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 SEX F\n"},
		{"remove when there is none", base, "", base},
		{"same name: nothing rewritten", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 NAME Kovács Jánosné\n2 TYPE married\n", "Kovács Jánosné", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 NAME Kovács Jánosné\n2 TYPE married\n"},
		{"replaces _MARNM lines", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n2 _MARNM Kovács\n1 _MARNM Kovács\n1 SEX F\n", "Kovács Jánosné",
			"0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 NAME Kovács Jánosné\n2 TYPE married\n1 SEX F\n"},
		{"clearing removes _MARNM lines too", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n2 _MARNM Kovács\n1 SEX F\n", "", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n1 SEX F\n"},
		{"after the last name", "0 @I1@ INDI\n1 SEX F\n1 NAME Erzsébet /Szűcs/\n1 NAME Bözsi //\n2 TYPE aka\n1 BIRT\n", "Kovács Jánosné",
			"0 @I1@ INDI\n1 SEX F\n1 NAME Erzsébet /Szűcs/\n1 NAME Bözsi //\n2 TYPE aka\n1 NAME Kovács Jánosné\n2 TYPE married\n1 BIRT\n"},
		{"slashes are not kept", base, "Kovács/Jánosné\n0 @I9@ INDI", "0 @I1@ INDI\n1 NAME Erzsébet /Szűcs/\n2 GIVN Erzsébet\n2 SURN Szűcs\n1 NAME Kovács Jánosné 0 @@I9@@ INDI\n2 TYPE married\n1 SEX F\n"},
	} {
		n := record(t, c.rec)
		SetMarriedName(n, c.full)
		if got := n.String(); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
	// What was written is read back as the married name.
	n := record(t, base)
	SetMarriedName(n, "Kovács Jánosné")
	names := ReadNames(n)
	if len(names) != 2 || names[1].Type != NameTypeMarried || names[1].Full != "Kovács Jánosné" {
		t.Errorf("read back: %+v", names)
	}
}
