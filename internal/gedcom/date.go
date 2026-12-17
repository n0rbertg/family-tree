package gedcom

import (
	"strconv"
	"strings"
)

// Qualifier says how sure a date is.
type Qualifier uint8

// The qualifiers the application offers. Exact is the zero value.
const (
	Exact  Qualifier = iota // the date itself
	About                   // ABT; also read from CAL and EST
	Before                  // BEF
	After                   // AFT
)

// String returns the GEDCOM keyword: "", "ABT", "BEF" or "AFT".
func (q Qualifier) String() string {
	switch q {
	case About:
		return "ABT"
	case Before:
		return "BEF"
	case After:
		return "AFT"
	}
	return ""
}

// Date is the value of a DATE line as the application handles it: a year,
// optionally with month and day, optionally qualified. It is never a point in
// time and never passes through a time zone.
//
// A date in any other form (a range, a period, another calendar, free text)
// is kept as it is in Verbatim, and the other fields are zero.
type Date struct {
	Qual     Qualifier
	Year     int    // 1 to 9999; 0 = no date
	Month    int    // 1 to 12; 0 = unknown
	Day      int    // 1 to 31; 0 = unknown
	Verbatim string // the whole value, when it is not one of the simple forms
}

var monthNames = [...]string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}

// ParseDate reads the text of a DATE line. The simple forms are
//
//	1946        MAR 1946        3 MAR 1946
//
// each optionally after ABT, BEF or AFT (CAL and EST are read as ABT).
// Keywords and months may be in any letter case, with or without a full stop
// ("Abt. 3 Mar. 1946"), and the Gregorian calendar escape is accepted. An
// impossible day (31 APR) and everything else comes back in Verbatim. The
// empty string gives the zero Date.
func ParseDate(value string) Date {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return Date{}
	}
	verbatim := Date{Verbatim: trimmed}
	f := strings.Fields(strings.ToUpper(trimmed))
	if f[0] == "@#DGREGORIAN@" {
		f = f[1:]
	}
	if len(f) == 0 {
		return verbatim
	}
	var d Date
	switch strings.TrimSuffix(f[0], ".") {
	case "ABT", "CAL", "EST":
		d.Qual = About
	case "BEF":
		d.Qual = Before
	case "AFT":
		d.Qual = After
	}
	if d.Qual != Exact {
		f = f[1:]
	}
	if len(f) < 1 || len(f) > 3 {
		return verbatim
	}
	y := f[len(f)-1]
	if len(y) > 4 || !allDigits(y) {
		return verbatim
	}
	d.Year, _ = strconv.Atoi(y)
	if d.Year == 0 {
		return verbatim
	}
	if len(f) >= 2 {
		m := strings.TrimSuffix(f[len(f)-2], ".")
		for i, name := range monthNames {
			if m == name {
				d.Month = i + 1
			}
		}
		if d.Month == 0 {
			return verbatim
		}
	}
	if len(f) == 3 {
		day := f[0]
		if len(day) > 2 || !allDigits(day) {
			return verbatim
		}
		d.Day, _ = strconv.Atoi(day)
		if d.Day < 1 || d.Day > daysIn(d.Month, d.Year) {
			return verbatim
		}
	}
	return d
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// daysIn is lenient about February: every fourth year may have a 29th, so
// that dates from before the Gregorian reform are accepted.
func daysIn(month, year int) int {
	switch month {
	case 4, 6, 9, 11:
		return 30
	case 2:
		if year%4 == 0 {
			return 29
		}
		return 28
	}
	return 31
}

// IsZero reports whether there is no date at all.
func (d Date) IsZero() bool { return d == Date{} }

// IsVerbatim reports whether the date is kept as text because it is not one
// of the simple forms. The user interface shows such a date as it is.
func (d Date) IsVerbatim() bool { return d.Verbatim != "" }

// Valid reports whether the fields make a date that String can write: the
// zero date, a verbatim date, or a year from 1 to 9999 with an optional
// month and, only with a month, a day that exists in it.
func (d Date) Valid() bool {
	if d.Verbatim != "" {
		return d.Qual == Exact && d.Year == 0 && d.Month == 0 && d.Day == 0
	}
	if d.Year == 0 {
		return d == Date{}
	}
	if d.Qual > After || d.Year < 0 || d.Year > 9999 || d.Month < 0 || d.Month > 12 || d.Day < 0 {
		return false
	}
	if d.Day > 0 && (d.Month == 0 || d.Day > daysIn(d.Month, d.Year)) {
		return false
	}
	return true
}

// String returns the date as the text of a DATE line: "3 MAR 1946",
// "ABT 1946", a verbatim date unchanged, "" for the zero date. A date that
// is not Valid gives "".
func (d Date) String() string {
	if d.Verbatim != "" {
		return d.Verbatim
	}
	if d.Year == 0 || !d.Valid() {
		return ""
	}
	var b strings.Builder
	if q := d.Qual.String(); q != "" {
		b.WriteString(q)
		b.WriteByte(' ')
	}
	if d.Month > 0 {
		if d.Day > 0 {
			b.WriteString(strconv.Itoa(d.Day))
			b.WriteByte(' ')
		}
		b.WriteString(monthNames[d.Month-1])
		b.WriteByte(' ')
	}
	b.WriteString(strconv.Itoa(d.Year))
	return b.String()
}

// ApproxYear returns a year to show on a card or to sort by: Year for a
// simple date, and for a verbatim date the first number of three or four
// digits in it ("BET 1900 AND 1905" gives 1900), unless the text says B.C.
// or uses the Hebrew or French republican calendar. It returns 0 when there
// is none.
func (d Date) ApproxYear() int {
	if d.Verbatim == "" {
		return d.Year
	}
	s := strings.ToUpper(d.Verbatim)
	if strings.Contains(s, "B.C") || strings.Contains(s, " BC") {
		return 0
	}
	if i := strings.Index(s, "@#D"); i >= 0 {
		// Another calendar: only Julian years are close enough to show.
		if !strings.HasPrefix(s[i:], "@#DJULIAN@") && !strings.HasPrefix(s[i:], "@#DGREGORIAN@") {
			return 0
		}
	}
	for i := 0; i < len(s); {
		if s[i] < '0' || s[i] > '9' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j-i == 3 || j-i == 4 {
			y, _ := strconv.Atoi(s[i:j])
			if y > 0 {
				return y
			}
		}
		i = j
	}
	return 0
}

// SetDate writes d as the text of a DATE line n. A line that already means
// d is left untouched, whatever its spelling: "14 Jan 1962", "03 JAN 1962",
// "abt 1897" and "CAL 1935" (read as ABT) stay as their program wrote them
// until the date really changes, and so does a verbatim date with its
// escapes such as @#DJULIAN@. Any other value goes through the value
// encoder. It reports whether the line changed.
func SetDate(n *Node, d Date) (changed bool) {
	if ParseDate(n.Text()) == d {
		return false
	}
	return n.SetText(d.String(), FieldLine)
}
