package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

var generated = sync.OnceValue(generate)

func fileOf(t *testing.T, name string) []byte {
	t.Helper()
	for _, f := range generated().files {
		if f.name == name {
			return f.data
		}
	}
	t.Fatalf("the generator did not produce %s", name)
	return nil
}

// TestCommittedFixturesAreCurrent fails when testdata/fixtures is not exactly
// what this generator writes. Fix: make fixtures.
func TestCommittedFixturesAreCurrent(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "fixtures")
	want := map[string][]byte{}
	for _, f := range generated().files {
		want[f.name] = f.data
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.name)))
		switch {
		case err != nil:
			t.Errorf("%s: %v (run `make fixtures`)", f.name, err)
		case !bytes.Equal(got, f.data):
			t.Errorf("%s differs from the generator's output (run `make fixtures`)", f.name)
		}
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		rel = filepath.ToSlash(rel)
		if _, ok := want[rel]; !ok && rel != "README.md" {
			t.Errorf("%s is in testdata/fixtures but the generator does not produce it (run `make fixtures`)", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	a, b := generated().files, generate().files
	if len(a) != len(b) {
		t.Fatalf("%d files, then %d", len(a), len(b))
	}
	for i := range a {
		if a[i].name != b[i].name || !bytes.Equal(a[i].data, b[i].data) {
			t.Errorf("%s differs between two runs", a[i].name)
		}
	}
}

// --- a minimal GEDCOM reader, written for this test only -----------------------

type gedNode struct {
	level    int
	xref     string // without the @ signs
	tag      string
	value    string
	children []*gedNode
}

func (n *gedNode) child(tag string) *gedNode {
	for _, c := range n.children {
		if c.tag == tag {
			return c
		}
	}
	return nil
}

func (n *gedNode) all(tag string) []*gedNode {
	var out []*gedNode
	for _, c := range n.children {
		if c.tag == tag {
			out = append(out, c)
		}
	}
	return out
}

var gedLineRE = regexp.MustCompile(`^(0|[1-9][0-9]?) (?:@([A-Z][A-Z0-9]*)@ )?([A-Z_][A-Z0-9_]*)(?: (.+))?$`)

func parseGed(t *testing.T, name string, data []byte) []*gedNode {
	t.Helper()
	if !utf8.Valid(data) {
		t.Fatalf("%s is not valid UTF-8", name)
	}
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || bytes.ContainsRune(data, '\r') {
		t.Fatalf("%s has a byte order mark or CR line ends", name)
	}
	if !bytes.HasSuffix(data, []byte("0 TRLR\n")) {
		t.Fatalf("%s does not end with TRLR and a line feed", name)
	}
	var records []*gedNode
	var stack []*gedNode
	for i, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if len(line)+1 > 255 {
			t.Fatalf("%s:%d: line longer than 255 bytes", name, i+1)
		}
		m := gedLineRE.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("%s:%d: not a GEDCOM line: %q", name, i+1, line)
		}
		level, _ := strconv.Atoi(m[1])
		n := &gedNode{level: level, xref: m[2], tag: m[3], value: m[4]}
		if level > len(stack) {
			t.Fatalf("%s:%d: level jumps from %d to %d", name, i+1, len(stack)-1, level)
		}
		stack = stack[:level]
		if level == 0 {
			records = append(records, n)
		} else {
			parent := stack[level-1]
			parent.children = append(parent.children, n)
		}
		stack = append(stack, n)
	}
	return records
}

func pointer(t *testing.T, n *gedNode) string {
	t.Helper()
	v := n.value
	if len(v) < 3 || v[0] != '@' || v[len(v)-1] != '@' {
		t.Fatalf("%s %q is not a pointer", n.tag, v)
	}
	return v[1 : len(v)-1]
}

var gedDateRE = regexp.MustCompile(`^(?:(?:ABT|BEF|AFT) )?(?:(?:(?:[1-9]|[12][0-9]|3[01]) )?(?:JAN|FEB|MAR|APR|MAY|JUN|JUL|AUG|SEP|OCT|NOV|DEC) )?([0-9]{4})$`)

func gedYear(t *testing.T, event *gedNode) *int {
	t.Helper()
	if event == nil || event.child("DATE") == nil {
		return nil
	}
	m := gedDateRE.FindStringSubmatch(event.child("DATE").value)
	if m == nil {
		t.Fatalf("unexpected DATE %q", event.child("DATE").value)
	}
	y, _ := strconv.Atoi(m[1])
	return &y
}

// viewFromGed derives the view-model from the GEDCOM text alone.
func viewFromGed(t *testing.T, name string, data []byte) (persons []vmPerson, families []vmFamily, records []*gedNode) {
	t.Helper()
	records = parseGed(t, name, data)
	for _, r := range records {
		switch r.tag {
		case "INDI":
			p := vmPerson{ID: r.xref, Sex: "U", Famc: []string{}, Fams: []string{}}
			for _, n := range r.all("NAME") {
				if typ := n.child("TYPE"); typ != nil && typ.value == "married" {
					full := n.value
					p.Names = append(p.Names, vmName{Type: "married", Full: &full})
					continue
				}
				open, close := strings.Index(n.value, "/"), strings.LastIndex(n.value, "/")
				if open < 0 || close <= open-1 || close != len(n.value)-1 {
					t.Fatalf("%s: NAME %q has no /surname/ at the end", r.xref, n.value)
				}
				given, surname := strings.TrimSpace(n.value[:open]), n.value[open+1:close]
				if g := n.child("GIVN"); (g == nil) != (given == "") || (g != nil && g.value != given) {
					t.Errorf("%s: GIVN does not match NAME %q", r.xref, n.value)
				}
				if s := n.child("SURN"); (s == nil) != (surname == "") || (s != nil && s.value != surname) {
					t.Errorf("%s: SURN does not match NAME %q", r.xref, n.value)
				}
				p.Names = append([]vmName{{Type: "birth", Given: &given, Surname: &surname}}, p.Names...)
			}
			if s := r.child("SEX"); s != nil {
				p.Sex = s.value
			}
			if u := r.all("_UID"); len(u) == 1 {
				p.UID = u[0].value
			} else {
				t.Errorf("%s has %d _UID lines, want 1", r.xref, len(u))
			}
			p.BirthYear = gedYear(t, r.child("BIRT"))
			if d := r.child("DEAT"); d != nil {
				p.Deceased = true
				p.DeathYear = gedYear(t, d)
				if (d.value == "Y") == (d.child("DATE") != nil) {
					t.Errorf("%s: DEAT must have either a DATE or the value Y", r.xref)
				}
			}
			if o := r.child("OBJE"); o != nil {
				file := o.child("FILE")
				if file == nil || file.child("FORM") == nil || file.child("FORM").value != "jpg" ||
					o.child("_PRIM") == nil || o.child("_PRIM").value != "Y" {
					t.Fatalf("%s: OBJE must have FILE with FORM jpg, and _PRIM Y", r.xref)
				}
				m := regexp.MustCompile(`^media/([0-9a-f]{64})\.jpg$`).FindStringSubmatch(file.value)
				if m == nil {
					t.Fatalf("%s: unexpected FILE %q", r.xref, file.value)
				}
				p.Photo = &m[1]
			}
			// The generator writes notes inline (NOTE with CONT lines).
			if n := r.child("NOTE"); n != nil {
				text := n.value
				for _, c := range n.all("CONT") {
					text += "\n" + c.value
				}
				p.HasNote = strings.TrimSpace(text) != ""
			}
			for _, n := range r.all("FAMC") {
				p.Famc = append(p.Famc, pointer(t, n))
				if pedi := n.child("PEDI"); pedi != nil && pedi.value != "birth" && pedi.value != "adopted" {
					t.Errorf("%s: PEDI %q", r.xref, pedi.value)
				}
			}
			for _, n := range r.all("FAMS") {
				p.Fams = append(p.Fams, pointer(t, n))
			}
			persons = append(persons, p)
		case "FAM":
			f := vmFamily{ID: r.xref, Children: []string{}}
			if n := r.child("HUSB"); n != nil {
				id := pointer(t, n)
				f.Partners[0] = &id
			}
			if n := r.child("WIFE"); n != nil {
				id := pointer(t, n)
				f.Partners[1] = &id
			}
			for _, n := range r.all("CHIL") {
				f.Children = append(f.Children, pointer(t, n))
			}
			f.MarrYear = gedYear(t, r.child("MARR"))
			families = append(families, f)
		}
	}
	return persons, families, records
}

type viewModel struct {
	Rev      int        `json:"rev"`
	Persons  []vmPerson `json:"persons"`
	Families []vmFamily `json:"families"`
}

type loaded struct {
	name    string
	vm      viewModel
	person  map[string]*vmPerson
	family  map[string]*vmFamily
	records map[string]*gedNode // GEDCOM records by xref
	anchors map[string]any
}

func load(t *testing.T, stem string) *loaded {
	t.Helper()
	l := &loaded{name: stem, person: map[string]*vmPerson{}, family: map[string]*vmFamily{}, records: map[string]*gedNode{}}
	dec := json.NewDecoder(bytes.NewReader(fileOf(t, stem+".viewmodel.json")))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l.vm); err != nil {
		t.Fatalf("%s.viewmodel.json: %v", stem, err)
	}
	for i := range l.vm.Persons {
		l.person[l.vm.Persons[i].ID] = &l.vm.Persons[i]
	}
	for i := range l.vm.Families {
		l.family[l.vm.Families[i].ID] = &l.vm.Families[i]
	}
	if err := json.Unmarshal(fileOf(t, stem+".anchors.json"), &l.anchors); err != nil {
		t.Fatalf("%s.anchors.json: %v", stem, err)
	}
	for _, r := range parseGed(t, stem+".ged", fileOf(t, stem+".ged")) {
		if r.xref != "" {
			l.records[r.xref] = r
		}
	}
	return l
}

func (l *loaded) anchor(t *testing.T, name string) *vmPerson {
	t.Helper()
	id, _ := l.anchors[name].(string)
	p := l.person[id]
	if p == nil {
		t.Fatalf("%s: anchor %q (%v) is not a person in the tree", l.name, name, l.anchors[name])
	}
	return p
}

func both(t *testing.T, fn func(t *testing.T, l *loaded)) {
	for _, stem := range []string{"small", "big"} {
		t.Run(stem, func(t *testing.T) { fn(t, load(t, stem)) })
	}
}

// --- the two emitters agree -------------------------------------------------------

func TestGedcomAndViewModelAgree(t *testing.T) {
	both(t, func(t *testing.T, l *loaded) {
		persons, families, records := viewFromGed(t, l.name+".ged", fileOf(t, l.name+".ged"))
		if l.vm.Rev != 1 {
			t.Errorf("rev = %d, want 1", l.vm.Rev)
		}
		if len(persons) != len(l.vm.Persons) || len(families) != len(l.vm.Families) {
			t.Fatalf("GEDCOM has %d people and %d families, the view-model %d and %d",
				len(persons), len(families), len(l.vm.Persons), len(l.vm.Families))
		}
		for i := range persons {
			if !reflect.DeepEqual(persons[i], l.vm.Persons[i]) {
				a, _ := json.Marshal(persons[i])
				b, _ := json.Marshal(l.vm.Persons[i])
				t.Errorf("person %d differs:\n  from GEDCOM: %s\n  view-model:  %s", i, a, b)
			}
		}
		for i := range families {
			if !reflect.DeepEqual(families[i], l.vm.Families[i]) {
				a, _ := json.Marshal(families[i])
				b, _ := json.Marshal(l.vm.Families[i])
				t.Errorf("family %d differs:\n  from GEDCOM: %s\n  view-model:  %s", i, a, b)
			}
		}
		head := records[0]
		if head.tag != "HEAD" || head.child("CHAR").value != "UTF-8" || head.child("GEDC").child("VERS").value != "5.5.1" ||
			head.child("SOUR") == nil || head.child("SUBM") == nil || head.child("GEDC").child("FORM").value != "LINEAGE-LINKED" {
			t.Errorf("HEAD is not a GEDCOM 5.5.1 UTF-8 header")
		}
		if records[1].tag != "SUBM" || records[1].xref != pointer(t, head.child("SUBM")) {
			t.Errorf("HEAD.SUBM does not point at the SUBM record")
		}
	})
}

func TestSizes(t *testing.T) {
	if n := len(load(t, "big").vm.Persons); n != 2000 {
		t.Errorf("big tree has %d people, want 2000", n)
	}
	if n := len(load(t, "small").vm.Persons); n < 35 || n > 50 {
		t.Errorf("small tree has %d people, want about 40", n)
	}
}

// --- structure ----------------------------------------------------------------------

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestLinksAreConsistent(t *testing.T) {
	both(t, func(t *testing.T, l *loaded) {
		uids := map[string]bool{}
		for i, p := range l.vm.Persons {
			if p.ID != "I"+strconv.Itoa(i+1) {
				t.Fatalf("person %d has id %s", i, p.ID)
			}
			if !uuidRE.MatchString(p.UID) || uids[p.UID] {
				t.Errorf("%s: uid %q is malformed or not unique", p.ID, p.UID)
			}
			uids[p.UID] = true
			if len(p.Names) == 0 || p.Names[0].Type != "birth" || p.Names[0].Given == nil || p.Names[0].Surname == nil {
				t.Fatalf("%s: names[0] must be the birth name with given and surname", p.ID)
			}
			if *p.Names[0].Given == "" && *p.Names[0].Surname == "" {
				t.Errorf("%s has no name at all", p.ID)
			}
			for _, id := range p.Famc {
				if f := l.family[id]; f == nil || !contains(f.Children, p.ID) {
					t.Errorf("%s: famc %s does not list them as a child", p.ID, id)
				}
			}
			for _, id := range p.Fams {
				f := l.family[id]
				if f == nil || !((f.Partners[0] != nil && *f.Partners[0] == p.ID) || (f.Partners[1] != nil && *f.Partners[1] == p.ID)) {
					t.Errorf("%s: fams %s does not list them as a partner", p.ID, id)
				}
			}
			if p.DeathYear != nil && !p.Deceased {
				t.Errorf("%s has a death year but is not deceased", p.ID)
			}
			if p.BirthYear != nil && p.DeathYear != nil && *p.DeathYear < *p.BirthYear {
				t.Errorf("%s died (%d) before being born (%d)", p.ID, *p.DeathYear, *p.BirthYear)
			}
			if p.BirthYear != nil && (*p.BirthYear < 1740 || *p.BirthYear > lastYear) {
				t.Errorf("%s born in %d", p.ID, *p.BirthYear)
			}
			// The application calls anyone born over 110 years ago deceased;
			// the fixtures must not depend on the day the tests run.
			if p.BirthYear != nil && *p.BirthYear <= lastYear-95 && !p.Deceased {
				t.Errorf("%s was born in %d and is not marked deceased", p.ID, *p.BirthYear)
			}
		}
		for i, f := range l.vm.Families {
			if f.ID != "F"+strconv.Itoa(i+1) {
				t.Fatalf("family %d has id %s", i, f.ID)
			}
			if f.Partners[0] == nil && f.Partners[1] == nil && len(f.Children) == 0 {
				t.Errorf("%s is empty", f.ID)
			}
			if f.Partners[0] != nil && f.Partners[1] != nil && *f.Partners[0] == *f.Partners[1] {
				t.Errorf("%s has the same partner twice", f.ID)
			}
			for _, slot := range f.Partners {
				if slot == nil {
					continue
				}
				if p := l.person[*slot]; p == nil || !contains(p.Fams, f.ID) {
					t.Errorf("%s: partner %s has no FAMS back to it", f.ID, *slot)
				}
				if contains(f.Children, *slot) {
					t.Errorf("%s: %s is both partner and child", f.ID, *slot)
				}
			}
			seen := map[string]bool{}
			lastBirth := 0
			for _, id := range f.Children {
				c := l.person[id]
				if c == nil || !contains(c.Famc, f.ID) || seen[id] {
					t.Fatalf("%s: child %s is unknown, listed twice or has no FAMC back", f.ID, id)
				}
				seen[id] = true
				if c.BirthYear != nil {
					if *c.BirthYear < lastBirth {
						t.Errorf("%s: children are not in birth order at %s", f.ID, id)
					}
					lastBirth = *c.BirthYear
				}
			}
		}
		// Nobody is their own ancestor.
		for _, p := range l.vm.Persons {
			seen := map[string]bool{}
			queue := []string{p.ID}
			for len(queue) > 0 {
				id := queue[0]
				queue = queue[1:]
				for _, fid := range l.person[id].Famc {
					for _, slot := range l.family[fid].Partners {
						if slot == nil || seen[*slot] {
							continue
						}
						if *slot == p.ID {
							t.Fatalf("%s is their own ancestor", p.ID)
						}
						seen[*slot] = true
						queue = append(queue, *slot)
					}
				}
			}
		}
	})
}

func TestFamiliesAreBelievable(t *testing.T) {
	l := load(t, "big")
	earliest, latest := 9999, 0
	gapSum, gapN := 0, 0
	sameSurname, withFather := 0, 0
	sizes := map[int]int{}
	for _, f := range l.vm.Families {
		sizes[len(f.Children)]++
		for _, id := range f.Children {
			c := l.person[id]
			for slot, pid := range f.Partners {
				if pid == nil {
					continue
				}
				parent := l.person[*pid]
				if slot == 0 && *parent.Names[0].Surname != "" && c.Famc[0] == f.ID {
					withFather++
					if *parent.Names[0].Surname == *c.Names[0].Surname {
						sameSurname++
					}
				}
				if parent.BirthYear == nil || c.BirthYear == nil {
					continue
				}
				age := *c.BirthYear - *parent.BirthYear
				lo, hi := 15, 47
				if parent.Sex == "M" {
					hi = 72
				}
				// The adoptive parents of the adopted anchor are not bound by biology.
				if (age < lo || age > hi) && id != l.anchors["adopted"] {
					t.Errorf("%s: parent %s was %d when %s was born", f.ID, parent.ID, age, id)
				}
				gapSum += age
				gapN++
			}
		}
	}
	for _, p := range l.vm.Persons {
		if p.BirthYear != nil {
			earliest, latest = min(earliest, *p.BirthYear), max(latest, *p.BirthYear)
		}
	}
	if earliest > 1790 || earliest < 1740 || latest < lastYear-3 {
		t.Errorf("births run from %d to %d, want about 1780 to today", earliest, latest)
	}
	if mean := float64(gapSum) / float64(gapN); mean < 25 || mean > 35 {
		t.Errorf("generations are %.1f years apart on average, want 25 to 35", mean)
	}
	if sameSurname*100 < withFather*98 {
		t.Errorf("only %d of %d children carry their father's surname", sameSurname, withFather)
	}
	for n := range sizes {
		if n > 12 {
			t.Errorf("a family with %d children", n)
		}
	}
	if sizes[2] < sizes[6] || sizes[1] < sizes[9] || sizes[5]+sizes[6]+sizes[7] < 20 {
		t.Errorf("unlikely spread of family sizes: %v", sizes)
	}
}

func TestNamesAreHungarianAndInvented(t *testing.T) {
	both(t, func(t *testing.T, l *loaded) {
		var all strings.Builder
		initials := map[string]bool{}
		for _, p := range l.vm.Persons {
			given, surname := *p.Names[0].Given, *p.Names[0].Surname
			if famous[strings.TrimSpace(surname+" "+given)] {
				t.Errorf("%s is named like a well-known person: %s %s", p.ID, surname, given)
			}
			for _, part := range append(strings.Fields(given), surname) {
				if len(part) >= 2 {
					initials[part[:2]] = true
				}
			}
			all.WriteString(given + " " + surname + " ")
			if len(p.Names) > 2 {
				t.Errorf("%s has %d names", p.ID, len(p.Names))
			}
			if len(p.Names) == 2 && (p.Names[1].Type != "married" || p.Names[1].Full == nil || *p.Names[1].Full == "") {
				t.Errorf("%s: second name must be a married name with full text", p.ID)
			}
		}
		for _, r := range "őűáé" {
			if !strings.ContainsRune(all.String(), r) {
				t.Errorf("no name contains %c", r)
			}
		}
		for _, d := range []string{"Cs", "Gy", "Sz", "Zs"} {
			if !initials[d] {
				t.Errorf("no name starts with %s", d)
			}
		}
	})
}

// --- anchors --------------------------------------------------------------------------

func (l *loaded) partnersOf(f *vmFamily) []*vmPerson {
	var out []*vmPerson
	for _, slot := range f.Partners {
		if slot != nil {
			out = append(out, l.person[*slot])
		}
	}
	return out
}

func (l *loaded) depth(id string, memo map[string]int) int {
	if d, ok := memo[id]; ok {
		return d
	}
	best := 0
	for _, fid := range l.person[id].Famc {
		for _, parent := range l.partnersOf(l.family[fid]) {
			best = max(best, l.depth(parent.ID, memo)+1)
		}
	}
	memo[id] = best
	return best
}

func longest(p *vmPerson) int {
	n := utf8.RuneCountInString(*p.Names[0].Surname + " " + *p.Names[0].Given)
	for _, name := range p.Names[1:] {
		n = max(n, utf8.RuneCountInString(*name.Full))
	}
	return n
}

func TestAnchors(t *testing.T) {
	both(t, func(t *testing.T, l *loaded) {
		want := []string{"home", "twiceRelated", "twelveChildren", "multiMarriage", "sameSexCouple", "singleParent",
			"unknownParents", "longNames", "adopted", "namesakes", "deceasedNoDate", "noDates", "deepest"}
		if len(l.anchors) != len(want) {
			t.Errorf("%d anchors, want %d", len(l.anchors), len(want))
		}

		t.Run("home", func(t *testing.T) {
			home := l.anchor(t, "home")
			if home.Photo == nil || len(home.Famc) == 0 {
				t.Fatal("home needs a photo and parents")
			}
			grandparents := map[string]bool{}
			parents := l.partnersOf(l.family[home.Famc[0]])
			for _, parent := range parents {
				if len(parent.Famc) == 0 {
					t.Fatalf("parent %s has no parents", parent.ID)
				}
				for _, gp := range l.partnersOf(l.family[parent.Famc[0]]) {
					grandparents[gp.ID] = true
				}
			}
			if len(parents) != 2 || len(grandparents) != 4 {
				t.Errorf("home has %d parents and %d grandparents, want 2 and 4", len(parents), len(grandparents))
			}
			children, grandchildren := 0, 0
			for _, fid := range home.Fams {
				for _, cid := range l.family[fid].Children {
					children++
					for _, cf := range l.person[cid].Fams {
						grandchildren += len(l.family[cf].Children)
					}
				}
			}
			if children < 2 || grandchildren < 2 {
				t.Errorf("home has %d children and %d grandchildren, want at least 2 of each", children, grandchildren)
			}
		})

		t.Run("twiceRelated", func(t *testing.T) {
			paths := map[string]int{}
			level := []string{l.anchor(t, "twiceRelated").ID}
			twice := false
			for gen := 1; gen <= 4; gen++ {
				var next []string
				for _, id := range level {
					if famc := l.person[id].Famc; len(famc) > 0 {
						for _, parent := range l.partnersOf(l.family[famc[0]]) {
							paths[parent.ID]++
							twice = twice || paths[parent.ID] > 1
							next = append(next, parent.ID)
						}
					}
				}
				level = next
			}
			if !twice {
				t.Error("no ancestor appears twice within four generations")
			}
		})

		t.Run("twelveChildren", func(t *testing.T) {
			p := l.anchor(t, "twelveChildren")
			for _, fid := range p.Fams {
				if len(l.family[fid].Children) == 12 {
					return
				}
			}
			t.Error("not a parent in a family of twelve children")
		})

		t.Run("multiMarriage", func(t *testing.T) {
			p := l.anchor(t, "multiMarriage")
			spouses := map[string]bool{}
			for _, fid := range p.Fams {
				f := l.family[fid]
				if len(f.Children) == 0 {
					t.Errorf("%s has no children", fid)
				}
				for _, sp := range l.partnersOf(f) {
					if sp.ID != p.ID {
						spouses[sp.ID] = true
					}
				}
			}
			if len(p.Fams) != 3 || len(spouses) != 3 {
				t.Errorf("%d families with %d different spouses, want 3 and 3", len(p.Fams), len(spouses))
			}
		})

		t.Run("sameSexCouple", func(t *testing.T) {
			p := l.anchor(t, "sameSexCouple")
			for _, fid := range p.Fams {
				if pair := l.partnersOf(l.family[fid]); len(pair) == 2 && pair[0].Sex == pair[1].Sex && pair[0].Sex != "U" {
					return
				}
			}
			t.Error("no family with two partners of the same sex")
		})

		t.Run("singleParent", func(t *testing.T) {
			p := l.anchor(t, "singleParent")
			for _, fid := range p.Fams {
				f := l.family[fid]
				if len(l.partnersOf(f)) == 1 && len(f.Children) > 0 && l.person[f.Children[0]].Famc[0] == fid {
					return
				}
			}
			t.Error("no family with one parent and a child shown in it")
		})

		t.Run("unknownParents", func(t *testing.T) {
			p := l.anchor(t, "unknownParents")
			if len(p.Famc) != 1 {
				t.Fatalf("famc = %v", p.Famc)
			}
			if f := l.family[p.Famc[0]]; len(l.partnersOf(f)) != 0 || len(f.Children) < 2 {
				t.Error("want a parent family with no partners and at least one sibling")
			}
		})

		t.Run("longNames", func(t *testing.T) {
			p := l.anchor(t, "longNames")
			if longest(p) < 35 || !strings.Contains(*p.Names[0].Surname, "-") {
				t.Errorf("name is not long and double-barrelled: %s %s", *p.Names[0].Surname, *p.Names[0].Given)
			}
			relatives := map[string]bool{}
			for _, fid := range p.Famc {
				for _, x := range l.partnersOf(l.family[fid]) {
					relatives[x.ID] = true
				}
			}
			for _, fid := range p.Fams {
				for _, x := range l.partnersOf(l.family[fid]) {
					relatives[x.ID] = true
				}
				for _, cid := range l.family[fid].Children {
					relatives[cid] = true
				}
			}
			delete(relatives, p.ID)
			long := 0
			for id := range relatives {
				if longest(l.person[id]) >= 30 {
					long++
				}
			}
			if long < 3 {
				t.Errorf("only %d close relatives with a long name, want at least 3", long)
			}
		})

		t.Run("adopted", func(t *testing.T) {
			p := l.anchor(t, "adopted")
			var pedi []string
			for _, n := range l.records[p.ID].all("FAMC") {
				if c := n.child("PEDI"); c != nil {
					pedi = append(pedi, c.value)
				}
			}
			if !reflect.DeepEqual(pedi, []string{"adopted", "birth"}) || len(p.Famc) != 2 {
				t.Errorf("want two parent families, PEDI adopted first and birth second; got %v", pedi)
			}
		})

		t.Run("namesakes", func(t *testing.T) {
			ids, _ := l.anchors["namesakes"].([]any)
			if len(ids) != 3 {
				t.Fatalf("namesakes = %v", l.anchors["namesakes"])
			}
			names, years := map[string]bool{}, map[int]bool{}
			for _, id := range ids {
				p := l.person[id.(string)]
				if p == nil || p.BirthYear == nil {
					t.Fatalf("namesake %v is unknown or has no birth year", id)
				}
				names[*p.Names[0].Surname+" "+*p.Names[0].Given] = true
				years[*p.BirthYear] = true
			}
			if len(names) != 1 || len(years) != 3 {
				t.Errorf("want one name and three birth years, got %v and %v", names, years)
			}
		})

		t.Run("deceasedNoDate", func(t *testing.T) {
			p := l.anchor(t, "deceasedNoDate")
			deat := l.records[p.ID].child("DEAT")
			if !p.Deceased || p.DeathYear != nil || deat == nil || deat.value != "Y" || len(deat.children) != 0 {
				t.Error("want `1 DEAT Y` and nothing else about the death")
			}
		})

		t.Run("noDates", func(t *testing.T) {
			p := l.anchor(t, "noDates")
			r := l.records[p.ID]
			if p.BirthYear != nil || p.DeathYear != nil || p.Deceased || r.child("BIRT") != nil || r.child("DEAT") != nil {
				t.Error("want no BIRT and no DEAT")
			}
		})

		t.Run("deepest", func(t *testing.T) {
			memo := map[string]int{}
			deepest := 0
			for _, p := range l.vm.Persons {
				deepest = max(deepest, l.depth(p.ID, memo))
			}
			if got := l.depth(l.anchor(t, "deepest").ID, memo); got != deepest {
				t.Errorf("anchor has %d generations above, the deepest person has %d", got, deepest)
			}
			if l.name == "big" && deepest < 7 {
				t.Errorf("the big tree is only %d generations deep", deepest)
			}
		})
	})
}

// The scripted family comes first in both trees, so every anchor but the
// computed one names the same person in both.
func TestAnchorsMatchBetweenTrees(t *testing.T) {
	small, big := load(t, "small"), load(t, "big")
	for name, id := range small.anchors {
		if name != "deepest" && !reflect.DeepEqual(id, big.anchors[name]) {
			t.Errorf("anchor %s: %v in the small tree, %v in the big one", name, id, big.anchors[name])
		}
	}
	for i, p := range small.vm.Persons {
		if b := big.vm.Persons[i]; p.UID != b.UID || !reflect.DeepEqual(p.Names, b.Names) || !reflect.DeepEqual(p.Photo, b.Photo) {
			t.Errorf("%s is not the same person in both trees", p.ID)
		}
	}
}

// --- portraits ------------------------------------------------------------------------

func TestPortraits(t *testing.T) {
	files := map[string][]byte{}
	for _, f := range generated().files {
		if id, ok := strings.CutPrefix(f.name, "media/"); ok {
			id = strings.TrimSuffix(id, ".jpg")
			files[id] = f.data
			sum := sha256.Sum256(f.data)
			if hex.EncodeToString(sum[:]) != id {
				t.Errorf("%s is not named after the SHA-256 of its content", f.name)
			}
			img, err := jpeg.Decode(bytes.NewReader(f.data))
			if err != nil {
				t.Fatalf("%s: %v", f.name, err)
			}
			if b := img.Bounds(); b.Dx() != portraitW || b.Dy() != portraitH {
				t.Errorf("%s is %dx%d", f.name, b.Dx(), b.Dy())
			}
			if len(f.data) > 40<<10 {
				t.Errorf("%s is %d bytes; fixtures must stay small", f.name, len(f.data))
			}
		}
	}
	if len(files) < 10 || len(files) > 14 {
		t.Errorf("%d portraits, want about a dozen", len(files))
	}
	both(t, func(t *testing.T, l *loaded) {
		used := map[string]bool{}
		for _, p := range l.vm.Persons {
			if p.Photo == nil {
				continue
			}
			if files[*p.Photo] == nil || used[*p.Photo] {
				t.Errorf("%s: photo %s has no file or is used twice", p.ID, *p.Photo)
			}
			used[*p.Photo] = true
		}
		if len(used) != len(files) {
			t.Errorf("%d of %d portraits are referenced", len(used), len(files))
		}
	})
}
