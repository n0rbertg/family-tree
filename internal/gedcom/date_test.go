package gedcom

import "testing"

func TestParseDate(t *testing.T) {
	v := func(s string) Date { return Date{Verbatim: s} }
	for _, c := range []struct {
		in   string
		want Date
		out  string // String(); "" = same as in
		year int
	}{
		{"1946", Date{Year: 1946}, "", 1946},
		{"MAR 1946", Date{Year: 1946, Month: 3}, "", 1946},
		{"3 MAR 1946", Date{Year: 1946, Month: 3, Day: 3}, "", 1946},
		{"ABT 1946", Date{Qual: About, Year: 1946}, "", 1946},
		{"ABT MAR 1946", Date{Qual: About, Year: 1946, Month: 3}, "", 1946},
		{"ABT 3 MAR 1946", Date{Qual: About, Year: 1946, Month: 3, Day: 3}, "", 1946},
		{"BEF 1946", Date{Qual: Before, Year: 1946}, "", 1946},
		{"BEF 31 DEC 1946", Date{Qual: Before, Year: 1946, Month: 12, Day: 31}, "", 1946},
		{"AFT JUN 1946", Date{Qual: After, Year: 1946, Month: 6}, "", 1946},
		{"CAL 1946", Date{Qual: About, Year: 1946}, "ABT 1946", 1946},
		{"EST 1946", Date{Qual: About, Year: 1946}, "ABT 1946", 1946},
		{"  3   mar  1946 ", Date{Year: 1946, Month: 3, Day: 3}, "3 MAR 1946", 1946},
		{"abt. 03 Mar. 1946", Date{Qual: About, Year: 1946, Month: 3, Day: 3}, "ABT 3 MAR 1946", 1946},
		{"Bef 1946", Date{Qual: Before, Year: 1946}, "BEF 1946", 1946},
		{"@#DGREGORIAN@ 3 MAR 1946", Date{Year: 1946, Month: 3, Day: 3}, "3 MAR 1946", 1946},
		{"986", Date{Year: 986}, "", 986},
		{"0986", Date{Year: 986}, "986", 986},
		{"29 FEB 1904", Date{Year: 1904, Month: 2, Day: 29}, "", 1904},
		{"29 FEB 1700", Date{Year: 1700, Month: 2, Day: 29}, "", 1700}, // a leap year in the old calendar
		{"1 JAN 1", Date{Year: 1, Month: 1, Day: 1}, "", 1},
		{"", Date{}, "", 0},
		{"   ", Date{}, "", 0},

		// Everything else is kept as it is.
		{"BET 1900 AND 1905", v("BET 1900 AND 1905"), "", 1900},
		{"FROM 3 MAR 1946 TO 1950", v("FROM 3 MAR 1946 TO 1950"), "", 1946},
		{"FROM 1946", v("FROM 1946"), "", 1946},
		{"TO 1946", v("TO 1946"), "", 1946},
		{"INT 1946 (a templom leégése után)", v("INT 1946 (a templom leégése után)"), "", 1946},
		{"(nem ismert)", v("(nem ismert)"), "", 0},
		{"@#DJULIAN@ 12 FEB 1701", v("@#DJULIAN@ 12 FEB 1701"), "", 1701},
		{"@#DHEBREW@ 2 TVT 5522", v("@#DHEBREW@ 2 TVT 5522"), "", 0},
		{"@#DFRENCH R@ 1 VEND 11", v("@#DFRENCH R@ 1 VEND 11"), "", 0},
		{"1923/24", v("1923/24"), "", 1923},
		{"5 MAR 1923/24", v("5 MAR 1923/24"), "", 1923},
		{"44 B.C.", v("44 B.C."), "", 0},
		{"300 BC", v("300 BC"), "", 0},
		{"30 FEB 1946", v("30 FEB 1946"), "", 1946},
		{"31 APR 1946", v("31 APR 1946"), "", 1946},
		{"29 FEB 1901", v("29 FEB 1901"), "", 1901},
		{"0 MAR 1946", v("0 MAR 1946"), "", 1946},
		{"3 MÁR 1946", v("3 MÁR 1946"), "", 1946},
		{"3 MARCH 1946", v("3 MARCH 1946"), "", 1946},
		{"1946. március 3.", v("1946. március 3."), "", 1946},
		{"1946-03-03", v("1946-03-03"), "", 1946},
		{"3 MAR", v("3 MAR"), "", 0},
		{"MAR", v("MAR"), "", 0},
		{"ABT", v("ABT"), "", 0},
		{"ABT BEF 1946", v("ABT BEF 1946"), "", 1946},
		{"12345", v("12345"), "", 0},
		{"0", v("0"), "", 0},
		{"0000", v("0000"), "", 0},
		{"3 3 MAR 1946", v("3 3 MAR 1946"), "", 1946},
		{"  régen  ", v("régen"), "régen", 0},
	} {
		got := ParseDate(c.in)
		if got != c.want {
			t.Errorf("ParseDate(%q) = %+v, want %+v", c.in, got, c.want)
			continue
		}
		out := c.out
		if out == "" {
			out = c.in
			if got.IsZero() {
				out = ""
			}
		}
		if s := got.String(); s != out {
			t.Errorf("ParseDate(%q).String() = %q, want %q", c.in, s, out)
		}
		if y := got.ApproxYear(); y != c.year {
			t.Errorf("ParseDate(%q).ApproxYear() = %d, want %d", c.in, y, c.year)
		}
		if !got.Valid() {
			t.Errorf("ParseDate(%q) is not Valid: %+v", c.in, got)
		}
		if again := ParseDate(got.String()); again != got {
			t.Errorf("ParseDate(String(%q)) = %+v, want %+v", c.in, again, got)
		}
		if got.IsVerbatim() != (got.Verbatim != "") || got.IsZero() != (c.want == Date{}) {
			t.Errorf("ParseDate(%q): IsVerbatim / IsZero", c.in)
		}
	}
}

func TestDateValidAndString(t *testing.T) {
	for _, c := range []struct {
		d     Date
		valid bool
		s     string
	}{
		{Date{}, true, ""},
		{Date{Year: 1946}, true, "1946"},
		{Date{Qual: After, Year: 1946, Month: 12, Day: 31}, true, "AFT 31 DEC 1946"},
		{Date{Year: 9999, Month: 12}, true, "DEC 9999"},
		{Date{Verbatim: "BET 1 AND 2"}, true, "BET 1 AND 2"},
		{Date{Month: 3}, false, ""},
		{Date{Day: 3}, false, ""},
		{Date{Qual: About}, false, ""},
		{Date{Year: 1946, Day: 3}, false, ""},
		{Date{Year: 1946, Month: 13}, false, ""},
		{Date{Year: 1946, Month: 2, Day: 30}, false, ""},
		{Date{Year: 10000}, false, ""},
		{Date{Year: -5}, false, ""},
		{Date{Year: 1946, Month: -1}, false, ""},
		{Date{Qual: 9, Year: 1946}, false, ""},
	} {
		if got := c.d.Valid(); got != c.valid {
			t.Errorf("%+v.Valid() = %v", c.d, got)
		}
		if got := c.d.String(); got != c.s {
			t.Errorf("%+v.String() = %q, want %q", c.d, got, c.s)
		}
	}
	if Exact.String() != "" || About.String() != "ABT" || Before.String() != "BEF" || After.String() != "AFT" {
		t.Error("Qualifier.String")
	}
}

func TestSetDate(t *testing.T) {
	n := NewNode("DATE")
	if !SetDate(n, Date{Qual: About, Year: 1946, Month: 3}) || n.Value() != "ABT MAR 1946" {
		t.Errorf("value %q", n.Value())
	}
	if SetDate(n, Date{Qual: About, Year: 1946, Month: 3}) {
		t.Error("same date reported as a change")
	}
	// An invalid date empties the line rather than writing nonsense.
	SetDate(n, Date{Year: 1946, Day: 40})
	if n.Value() != "" {
		t.Errorf("invalid date written as %q", n.Value())
	}
	// Free text a person typed as a date is ordinary text: @ is doubled.
	SetDate(n, Date{Verbatim: "kb. @1946"})
	if n.Value() != "kb. @@1946" || ParseDate(n.Text()).Verbatim != "kb. @1946" {
		t.Errorf("verbatim date %q", n.Value())
	}
	// A date another program spelt its own way stays as it is until it
	// really changes: writing back what ParseDate read touches nothing.
	for _, spelt := range []string{"CAL 1935", "EST 1935", "14 Jan 1962", "abt 1897", "03 JAN 1962", "Abt. 3 Mar. 1946", " BEF  1900 ", "@#DGREGORIAN@ 5 MAY 1901"} {
		line := NewNode("DATE")
		line.value = spelt
		d := ParseDate(line.Text())
		if d.IsVerbatim() || d.IsZero() {
			t.Fatalf("%q is not one of the simple forms: %+v", spelt, d)
		}
		if SetDate(line, d) || line.Value() != spelt {
			t.Errorf("unchanged date %q rewritten as %q", spelt, line.Value())
		}
		d.Year++
		if !SetDate(line, d) || line.Value() != d.String() {
			t.Errorf("changed date %q not written: %q", spelt, line.Value())
		}
	}
	// An imported calendar escape stays as it is when the date is not edited.
	rec, _ := ParseRecord("0 DATE  @#DFRENCH R@ 1 VEND 11 \n")
	if SetDate(rec, ParseDate(rec.Text())) || rec.String() != "0 DATE  @#DFRENCH R@ 1 VEND 11 \n" {
		t.Errorf("unchanged verbatim date rewritten: %q", rec.String())
	}
}
