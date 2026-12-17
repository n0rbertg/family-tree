package tree

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"familytree/internal/gedcom"
)

// The line and value forms of strictCheck.
var (
	strictLine  = regexp.MustCompile(`^(0|[1-9][0-9]?) (?:@([A-Za-z0-9_]+)@ )?([A-Z_][A-Z0-9_]*)(?: (.*))?$`)
	strictForms = map[string]*regexp.Regexp{
		"none":  regexp.MustCompile(`^$`),
		"text":  regexp.MustCompile(`^\S(.*\S)?$`),
		"lines": regexp.MustCompile(`^.*$`),
		"yes":   regexp.MustCompile(`^Y?$`),
		"date":  regexp.MustCompile(`^((ABT|BEF|AFT) )?((([1-9]|[12][0-9]|3[01]) )?(JAN|FEB|MAR|APR|MAY|JUN|JUL|AUG|SEP|OCT|NOV|DEC) )?[1-9][0-9]{0,3}$`),
		"time":  regexp.MustCompile(`^[0-2][0-9]:[0-5][0-9]:[0-5][0-9]$`),
		"name":  regexp.MustCompile(`^[^/]*(/[^/]*/)?[^/]*$`),
		"sex":   regexp.MustCompile(`^[MFU]$`),
		"pedi":  regexp.MustCompile(`^(adopted|birth|foster|sealing)$`),
		"file":  regexp.MustCompile(`^media/[0-9a-f]{64}\.jpg$`),
		"jpg":   regexp.MustCompile(`^jpg$`),
		"prim":  regexp.MustCompile(`^Y$`),
		"vers":  regexp.MustCompile(`^5\.5\.1$`),
		"form":  regexp.MustCompile(`^LINEAGE-LINKED$`),
		"char":  regexp.MustCompile(`^UTF-8$`),
	}
)

// strictCheck is a strict reader of what this application writes, written
// for the tests and sharing no code with the engine. It knows the GEDCOM
// 5.5.1 structures the application uses (HEAD, SUBM, INDI, FAM and what may
// stand below each line), allows exactly two custom tags (_UID and _PRIM),
// and reports everything else: an unknown tag, a tag in the wrong place, a
// line used more often than allowed, a value of the wrong form, a pointer to
// the wrong kind of record, an over-long line.
//
// It is not a full GEDCOM validator (no module for one may be added to this
// project), but anything a field could smuggle into the file would have to
// get past it.
func strictCheck(file []byte) []string {
	var errs []string
	bad := func(n int, format string, args ...any) {
		if len(errs) < 20 {
			errs = append(errs, fmt.Sprintf("line %d: ", n)+fmt.Sprintf(format, args...))
		}
	}
	type line struct {
		n            int
		level        int
		xref, tag, v string
	}
	lineRE, forms := strictLine, strictForms
	var lines []line
	text := string(file)
	if !strings.HasSuffix(text, "\n") {
		return []string{"the file does not end in a newline"}
	}
	kind := map[string]string{}
	for i, raw := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		n := i + 1
		if len(raw)+1 > 255 {
			bad(n, "%d bytes long", len(raw)+1)
		}
		if strings.ContainsAny(raw, "\r\t\x00") {
			bad(n, "control character")
		}
		m := lineRE.FindStringSubmatch(raw)
		if m == nil {
			bad(n, "not a GEDCOM line: %q", raw)
			continue
		}
		l := line{n: n, xref: m[2], tag: m[3], v: m[4]}
		fmt.Sscanf(m[1], "%d", &l.level)
		if l.xref != "" {
			if l.level != 0 {
				bad(n, "xref below level 0")
			}
			if _, dup := kind[l.xref]; dup {
				bad(n, "xref %s defined twice", l.xref)
			}
			kind[l.xref] = l.tag
		}
		lines = append(lines, l)
	}
	if len(lines) < 2 || lines[0].tag != "HEAD" || lines[len(lines)-1].tag != "TRLR" || lines[len(lines)-1].level != 0 {
		return append(errs, "the file does not run from HEAD to TRLR")
	}

	type rule struct {
		form string           // a key of forms, or "@TAG" for a pointer to such a record
		max  int              // 0 = any number
		need bool             // must be there
		kids map[string]*rule // nil = nothing may stand below
	}
	cont := map[string]*rule{"CONC": {form: "lines"}, "CONT": {form: "lines"}}
	event := map[string]*rule{"DATE": {form: "date", max: 1}, "PLAC": {form: "text", max: 1}}
	grammar := map[string]*rule{
		"HEAD": {form: "none", kids: map[string]*rule{
			"SOUR": {form: "text", max: 1, need: true, kids: map[string]*rule{"VERS": {form: "text", max: 1}, "NAME": {form: "text", max: 1}}},
			"DATE": {form: "date", max: 1, kids: map[string]*rule{"TIME": {form: "time", max: 1}}},
			"SUBM": {form: "@SUBM", max: 1, need: true},
			"FILE": {form: "text", max: 1},
			"GEDC": {form: "none", max: 1, need: true, kids: map[string]*rule{"VERS": {form: "vers", max: 1, need: true}, "FORM": {form: "form", max: 1, need: true}}},
			"CHAR": {form: "char", max: 1, need: true},
			"LANG": {form: "text", max: 1},
			"NOTE": {form: "lines", max: 1, kids: cont},
		}},
		"SUBM": {form: "none", kids: map[string]*rule{"NAME": {form: "text", max: 1, need: true}}},
		"INDI": {form: "none", kids: map[string]*rule{
			"NAME": {form: "name", need: true, kids: map[string]*rule{
				"GIVN": {form: "text", max: 1}, "SURN": {form: "text", max: 1}, "TYPE": {form: "text", max: 1}}},
			"SEX":  {form: "sex", max: 1},
			"BIRT": {form: "yes", max: 1, kids: event},
			"DEAT": {form: "yes", max: 1, kids: event},
			"OCCU": {form: "text"},
			"NOTE": {form: "lines", kids: cont},
			"OBJE": {form: "none", kids: map[string]*rule{
				"FILE":  {form: "file", max: 1, need: true, kids: map[string]*rule{"FORM": {form: "jpg", max: 1, need: true}}},
				"_PRIM": {form: "prim", max: 1}}},
			"FAMC": {form: "@FAM", kids: map[string]*rule{"PEDI": {form: "pedi", max: 1}}},
			"FAMS": {form: "@FAM"},
			"_UID": {form: "text", max: 1, need: true},
		}},
		"FAM": {form: "none", kids: map[string]*rule{
			"HUSB": {form: "@INDI", max: 1},
			"WIFE": {form: "@INDI", max: 1},
			"CHIL": {form: "@INDI"},
			"MARR": {form: "yes", max: 1, kids: event},
		}},
		"TRLR": {form: "none"},
	}

	// Walk the lines with a stack of the rules in force.
	type frame struct {
		l     line
		rule  *rule
		count map[string]int
	}
	var stack []frame
	closeFrame := func(f frame) {
		if f.rule == nil {
			return
		}
		for tag, r := range f.rule.kids {
			if r.need && f.count[tag] == 0 {
				bad(f.l.n, "%s without %s", f.l.tag, tag)
			}
			if r.max > 0 && f.count[tag] > r.max {
				bad(f.l.n, "%s has %d %s lines, at most %d allowed", f.l.tag, f.count[tag], tag, r.max)
			}
		}
		if f.l.tag == "OBJE" && f.count["FILE"] == 0 {
			bad(f.l.n, "OBJE without FILE")
		}
	}
	for _, l := range lines {
		if l.level > len(stack) {
			bad(l.n, "level %d after level %d", l.level, len(stack)-1)
			continue
		}
		for len(stack) > l.level {
			closeFrame(stack[len(stack)-1])
			stack = stack[:len(stack)-1]
		}
		var r *rule
		if l.level == 0 {
			r = grammar[l.tag]
			if r == nil {
				bad(l.n, "unknown record %s", l.tag)
			}
			if (l.xref == "") != (l.tag == "HEAD" || l.tag == "TRLR") {
				bad(l.n, "record %s with or without xref", l.tag)
			}
		} else if parent := stack[len(stack)-1]; parent.rule != nil {
			r = parent.rule.kids[l.tag]
			if r == nil {
				bad(l.n, "%s is not allowed below %s", l.tag, parent.l.tag)
			}
			parent.count[l.tag]++
		}
		if r != nil {
			if strings.HasPrefix(r.form, "@") {
				target := strings.Trim(l.v, "@")
				if !strings.HasPrefix(l.v, "@") || !strings.HasSuffix(l.v, "@") || kind[target] != r.form[1:] {
					bad(l.n, "%s must point to a %s record: %q", l.tag, r.form[1:], l.v)
				}
			} else {
				if !forms[r.form].MatchString(l.v) {
					bad(l.n, "%s has a value of the wrong form (%s): %q", l.tag, r.form, l.v)
				}
				if r.form != "lines" && strings.Contains(strings.ReplaceAll(l.v, "@@", ""), "@") {
					bad(l.n, "%s has a single @ in its value: %q", l.tag, l.v)
				}
			}
		}
		stack = append(stack, frame{l: l, rule: r, count: map[string]int{}})
	}
	for len(stack) > 0 {
		closeFrame(stack[len(stack)-1])
		stack = stack[:len(stack)-1]
	}
	return errs
}

func regenerated(t *testing.T, tr *Tree) []byte {
	t.Helper()
	if err := tr.Document().RegenerateHead(gedcom.Header{Version: "test", Product: "Családfa", Language: "Hungarian"}); err != nil {
		t.Fatal(err)
	}
	return tr.Serialize()
}

// Strict validation: an empty tree, a one-person tree and the
// fixtures (the 2,000-person one again after 200 random operations, in
// TestRandomOperationsKeepTheTreeValid).
func TestStrictStructure(t *testing.T) {
	empty := New(testOptions())
	for _, e := range strictCheck(regenerated(t, empty)) {
		t.Errorf("empty tree: %s", e)
	}
	one := New(testOptions())
	if _, err := one.AddPerson(Facts{Given: Str("Győző"), Surname: Str("Szűcs"), Sex: Str(SexMale), MarriedName: Str("x"),
		Birth: DatePtr(Date{Qualifier: QualAbout, Y: 1946, M: 3}), BirthPlace: Str("Kecskemét"), Deceased: Bool(true),
		Note: Str("Első sor.\n\n" + strings.Repeat("hosszú @ sor ", 60))}); err != nil {
		t.Fatal(err)
	}
	if _, err := one.AddPhoto("I1", hexID('a')); err != nil {
		t.Fatal(err)
	}
	out := regenerated(t, one)
	for _, e := range strictCheck(out) {
		t.Errorf("one-person tree: %s", e)
	}
	if !strings.Contains(string(out), "0 @SUBM1@ SUBM\n") || !strings.Contains(string(out), "1 SUBM @SUBM1@\n") {
		t.Errorf("no submitter:\n%s", out)
	}
	// The header's SUBM record took an xref of its own; people are not disturbed.
	if cs, err := one.AddChild("I1", NewPerson(named("Kis", "Szűcs")), ChildOptions{}); err != nil || cs.Person != "I2" || cs.Family != "F1" {
		t.Errorf("after the header was regenerated: %+v %v", cs, err)
	}
	for _, e := range strictCheck(one.Serialize()) {
		t.Errorf("after an edit: %s", e)
	}
	for _, name := range []string{"small", "big"} {
		for _, e := range strictCheck(readFixture(t, name+".ged")) {
			t.Errorf("%s fixture: %s", name, e)
		}
	}
}

// The strict check is worth something only if it objects.
func TestStrictCheckObjects(t *testing.T) {
	good := string(regenerated(t, func() *Tree {
		tr := parseTree(t, ged(twoPeople))
		return tr
	}()))
	if errs := strictCheck([]byte(good)); len(errs) != 0 {
		t.Fatalf("the good file fails: %v", errs)
	}
	for name, breakIt := range map[string]func(s string) string{
		"unknown tag":          func(s string) string { return strings.Replace(s, "1 SEX M\n", "1 SEX M\n1 XYZ value\n", 1) },
		"custom tag":           func(s string) string { return strings.Replace(s, "1 SEX M\n", "1 SEX M\n1 _FOO value\n", 1) },
		"tag in a wrong place": func(s string) string { return strings.Replace(s, "1 HUSB @I1@\n", "1 HUSB @I1@\n2 PEDI birth\n", 1) },
		"bad sex":              func(s string) string { return strings.Replace(s, "1 SEX F\n", "1 SEX W\n", 1) },
		"two husbands":         func(s string) string { return strings.Replace(s, "1 WIFE @I2@\n", "1 HUSB @I2@\n", 1) },
		"dangling pointer":     func(s string) string { return strings.Replace(s, "1 CHIL @I3@\n", "1 CHIL @I9@\n", 1) },
		"pointer to a family":  func(s string) string { return strings.Replace(s, "1 CHIL @I3@\n", "1 CHIL @F1@\n", 1) },
		"no _UID":              func(s string) string { return strings.Replace(s, "1 _UID u2\n", "", 1) },
		"bad date": func(s string) string {
			return strings.Replace(s, "1 SEX F\n", "1 SEX F\n1 BIRT\n2 DATE 31 FEBR 1900\n", 1)
		},
		"injected record": func(s string) string { return strings.Replace(s, "1 SEX F\n", "1 SEX F\n0 @I9@ INDI\n", 1) },
		"skipped level":   func(s string) string { return strings.Replace(s, "1 SEX F\n", "1 SEX F\n3 DATE 1900\n", 1) },
		"long line": func(s string) string {
			return strings.Replace(s, "1 NAME Anna /Varga/", "1 NAME "+strings.Repeat("A", 250)+" /Varga/", 1)
		},
		"single at sign":       func(s string) string { return strings.Replace(s, "1 NAME Anna /Varga/", "1 NAME An@na /Varga/", 1) },
		"two slashes too many": func(s string) string { return strings.Replace(s, "1 NAME Anna /Varga/", "1 NAME Anna /Var/ga/ x/", 1) },
		"no header source": func(s string) string {
			return strings.Replace(s, "1 SOUR FAMILYTREE\n2 VERS test\n2 NAME Családfa\n", "", 1)
		},
		"no trailer": func(s string) string { return strings.TrimSuffix(s, "0 TRLR\n") },
		"xref twice": func(s string) string { return strings.Replace(s, "0 @I2@ INDI", "0 @I1@ INDI", 1) },
	} {
		broken := breakIt(good)
		if broken == good {
			t.Errorf("%s: the test did not change the file", name)
			continue
		}
		if errs := strictCheck([]byte(broken)); len(errs) == 0 {
			t.Errorf("%s: not noticed", name)
		}
	}
}
