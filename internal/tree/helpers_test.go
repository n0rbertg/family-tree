package tree

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"familytree/internal/gedcom"
)

const fixtureDir = "../../testdata/fixtures/"

// testNow is the clock of the tests: the day the fixtures were made.
func testNow() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC) }

// seqUID returns predictable _UID values, so tests can spell out records.
func seqUID() func() string {
	n := 0
	return func() string {
		n++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
	}
}

func testOptions() Options { return Options{UID: seqUID(), Now: testNow} }

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(fixtureDir + name)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// loadFixture parses testdata/fixtures/<name>.ged into a tree.
func loadFixture(t testing.TB, name string) *Tree {
	t.Helper()
	doc, err := gedcom.Parse(readFixture(t, name+".ged"))
	if err != nil {
		t.Fatal(err)
	}
	tr := Load(doc, testOptions())
	if !tr.Writable() || len(tr.Problems()) != 0 {
		t.Fatalf("fixture %s has problems: %v", name, tr.Problems())
	}
	return tr
}

// ged wraps records in a header and trailer.
func ged(body string) string {
	return "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n" + body + "0 TRLR\n"
}

// parseTree loads GEDCOM text (canonical form) into a tree, valid or not.
func parseTree(t testing.TB, text string) *Tree {
	t.Helper()
	doc, err := gedcom.Parse([]byte(text))
	if err != nil {
		t.Fatalf("test input does not parse: %v", err)
	}
	return Load(doc, testOptions())
}

// splitRecords cuts GEDCOM text into records without using the gedcom
// package: a record starts at each line of level 0. The key is the xref, or
// the tag for HEAD and TRLR.
func splitRecords(b []byte) (order []string, by map[string]string) {
	by = map[string]string{}
	key := ""
	var cur strings.Builder
	flush := func() {
		if key != "" {
			by[key] = cur.String()
		}
		cur.Reset()
	}
	for _, line := range strings.SplitAfter(string(b), "\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "0 ") {
			flush()
			f := strings.Fields(line)
			key = f[1]
			if strings.HasPrefix(key, "@") {
				key = strings.Trim(key, "@")
			}
			order = append(order, key)
		}
		cur.WriteString(line)
	}
	flush()
	return order, by
}

// lineDiff returns the lines (as multisets, sorted) that are only in before
// and only in after.
func lineDiff(before, after string) (removed, added []string) {
	count := map[string]int{}
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	for _, l := range lines(before) {
		count[l]++
	}
	for _, l := range lines(after) {
		count[l]--
	}
	for l, n := range count {
		for ; n > 0; n-- {
			removed = append(removed, l)
		}
		for ; n < 0; n++ {
			added = append(added, l)
		}
	}
	sort.Strings(removed)
	sort.Strings(added)
	return removed, added
}

// result is one operation as the bytes of the file show it.
type result struct {
	cs            ChangeSet
	before, after []byte
	diff          map[string][2]string // xref -> record text before, after
}

// run performs an operation that must succeed and checks everything that
// holds for every operation:
//
//   - the ChangeSet lists exactly the records whose bytes differ between
//     the file before and the file after (found by cutting the two files
//     into records, independently of the engine), with those very texts;
//   - records that did not change kept their order;
//   - the revision went up by one, or stayed for a change of nothing;
//   - the tree is valid, re-parses, has no over-long line, and its index
//     agrees with a fresh load of the bytes.
func run(t *testing.T, tr *Tree, op func() (ChangeSet, error)) result {
	t.Helper()
	r, err := attempt(t, tr, op, true)
	if err != nil {
		t.Fatalf("operation failed: %v", err)
	}
	return r
}

// attempt is run for an operation that may be refused. A refusal is
// returned after checking that it left no trace. With deep false the
// comparison of the index with a fresh load of the written file is left
// out (the property test does it every few operations; on 2,000 people it
// is most of the cost); everything else is checked all the same.
func attempt(t *testing.T, tr *Tree, op func() (ChangeSet, error), deep bool) (result, error) {
	t.Helper()
	before := tr.Serialize()
	rev, counters := tr.Rev(), tr.Counters()
	cs, err := op()
	if err != nil {
		if !cs.Empty() || !bytes.Equal(before, tr.Serialize()) || tr.Rev() != rev || !tr.Counters().equal(counters) {
			t.Fatalf("a refused operation (%v) left a trace", err)
		}
		return result{}, err
	}
	after := tr.Serialize()
	r := result{cs: cs, before: before, after: after, diff: map[string][2]string{}}
	bo, bb := splitRecords(before)
	ao, ab := splitRecords(after)
	for id, text := range bb {
		if ab[id] != text {
			r.diff[id] = [2]string{text, ab[id]}
		}
	}
	for id, text := range ab {
		if _, ok := bb[id]; !ok {
			r.diff[id] = [2]string{"", text}
		}
	}
	if len(cs.Records) != len(r.diff) {
		t.Errorf("change set has %d records, the file differs in %d: %v", len(cs.Records), len(r.diff), keys(r.diff))
	}
	for _, rc := range cs.Records {
		d, ok := r.diff[rc.Xref]
		if !ok {
			t.Errorf("change set lists %s, which did not change in the file", rc.Xref)
			continue
		}
		if d[0] != rc.Before || d[1] != rc.After {
			t.Errorf("change set texts of %s differ from the file:\nbefore %q\n   got %q\nafter  %q\n   got %q", rc.Xref, d[0], rc.Before, d[1], rc.After)
		}
	}
	var keptBefore, keptAfter []string
	for _, id := range bo {
		if _, ok := r.diff[id]; !ok {
			keptBefore = append(keptBefore, id)
		}
	}
	for _, id := range ao {
		if _, ok := r.diff[id]; !ok {
			keptAfter = append(keptAfter, id)
		}
	}
	if !reflect.DeepEqual(keptBefore, keptAfter) {
		t.Errorf("untouched records changed their order")
	}
	wantRev := rev
	if len(r.diff) > 0 {
		wantRev++
	}
	if tr.Rev() != wantRev || cs.Rev != wantRev {
		t.Errorf("revision: tree %d, change set %d, want %d", tr.Rev(), cs.Rev, wantRev)
	}
	if deep {
		checkTree(t, tr)
	} else {
		checkFile(t, tr)
	}
	return r, nil
}

func keys(m map[string][2]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// expect compares the record-by-record, line-by-line difference of the file
// with a specification:
//
//	F8                      a record that changed
//	+ 1 CHIL @I42@          a line it gained
//	- 1 CHIL @I29@          a line it lost
//	I42 created             a new record; its lines, if given, are all of it
//	I5 deleted              a record that is gone
//
// Every changed record must be named and no other.
func (r result) expect(t *testing.T, spec string) {
	t.Helper()
	type want struct {
		state          string
		removed, added []string
		lines          bool
	}
	wants := map[string]*want{}
	var cur *want
	for _, line := range strings.Split(spec, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "+ "):
			cur.added = append(cur.added, line[2:])
			cur.lines = true
		case strings.HasPrefix(line, "- "):
			cur.removed = append(cur.removed, line[2:])
			cur.lines = true
		default:
			f := strings.Fields(line)
			cur = &want{}
			if len(f) > 1 {
				cur.state = f[1]
			}
			wants[f[0]] = cur
		}
	}
	for id, d := range r.diff {
		w := wants[id]
		if w == nil {
			rem, add := lineDiff(d[0], d[1])
			t.Errorf("record %s changed unexpectedly:\n- %s\n+ %s", id, strings.Join(rem, "\n- "), strings.Join(add, "\n+ "))
			continue
		}
		state := ""
		switch {
		case d[0] == "":
			state = "created"
		case d[1] == "":
			state = "deleted"
		}
		if state != w.state {
			t.Errorf("record %s: got %q, want %q", id, state, w.state)
		}
		if !w.lines {
			continue
		}
		rem, add := lineDiff(d[0], d[1])
		sort.Strings(w.removed)
		sort.Strings(w.added)
		if !reflect.DeepEqual(rem, w.removed) || !reflect.DeepEqual(add, w.added) {
			t.Errorf("record %s:\n got - %s\n     + %s\nwant - %s\n     + %s", id,
				strings.Join(rem, "\n     - "), strings.Join(add, "\n     + "),
				strings.Join(w.removed, "\n     - "), strings.Join(w.added, "\n     + "))
		}
	}
	for id := range wants {
		if _, ok := r.diff[id]; !ok {
			t.Errorf("record %s did not change", id)
		}
	}
}

// refuse runs an operation that must be refused with the given error and
// checks that it left no trace: same bytes, same revision, same counters.
func refuse(t *testing.T, tr *Tree, want error, op func() (ChangeSet, error)) {
	t.Helper()
	before := tr.Serialize()
	rev, counters := tr.Rev(), tr.Counters()
	cs, err := op()
	if !errors.Is(err, want) {
		t.Errorf("got error %v, want %v", err, want)
	}
	if err != nil && !cs.Empty() {
		t.Errorf("a refused operation returned a change set")
	}
	if !bytes.Equal(before, tr.Serialize()) {
		t.Errorf("a refused operation changed the file")
	}
	if tr.Rev() != rev || !tr.Counters().equal(counters) {
		t.Errorf("a refused operation changed the revision or the counters")
	}
}

// checkFile checks what the task's property asks of every state: the tree
// validates, no line of the file is longer than 255 bytes, and FAMS/FAMC
// mirror HUSB/WIFE/CHIL in the text.
func checkFile(t testing.TB, tr *Tree) []byte {
	t.Helper()
	if probs := tr.Validate(); len(probs) != 0 {
		t.Fatalf("the tree is not valid: %v", probs)
	}
	out := tr.Serialize()
	if !utf8.Valid(out) {
		t.Fatalf("the file is not valid UTF-8")
	}
	for i, line := range bytes.SplitAfter(out, []byte("\n")) {
		if len(line) > 255 {
			t.Fatalf("line %d has %d bytes", i+1, len(line))
		}
	}
	checkSymmetry(t, out)
	return out
}

// checkTree is checkFile plus: the file parses again, and a tree loaded
// from it has the same view-model, media ids and _UID index as the one in
// memory (the index did not drift from the lines).
func checkTree(t testing.TB, tr *Tree) {
	t.Helper()
	out := checkFile(t, tr)
	doc, err := gedcom.Parse(out)
	if err != nil {
		t.Fatalf("the file no longer parses: %v", err)
	}
	fresh := Load(doc, Options{Rev: tr.Rev(), Now: testNow})
	if a, b := vmJSON(t, tr.ViewModel()), vmJSON(t, fresh.ViewModel()); a != b {
		t.Fatalf("the index and the file disagree:\nindex %s\nfile  %s", a, b)
	}
	if !reflect.DeepEqual(tr.MediaIDs(), fresh.MediaIDs()) {
		t.Fatalf("media index and file disagree: %v, %v", tr.MediaIDs(), fresh.MediaIDs())
	}
	for _, id := range fresh.PersonIDs() {
		p, _ := fresh.Person(id)
		if got, ok := tr.PersonByUID(p.UID); !ok || got != id {
			t.Fatalf("_UID index: %s -> %q, want %s", p.UID, got, id)
		}
	}
}

func vmJSON(t testing.TB, vm ViewModel) string {
	t.Helper()
	b, err := json.Marshal(vm)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// checkSymmetry reads the links straight from the text, without the engine,
// and requires every FAMS to have its HUSB or WIFE, every FAMC its CHIL, and
// the other way round, each exactly once, all pointing to records that exist.
func checkSymmetry(t testing.TB, out []byte) {
	t.Helper()
	type pair struct{ person, family string }
	fams, famc, partner, child := map[pair]int{}, map[pair]int{}, map[pair]int{}, map[pair]int{}
	kind := map[string]string{}
	cur, curTag := "", ""
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.SplitN(line, " ", 3)
		if len(f) < 2 {
			continue
		}
		if f[0] == "0" {
			cur, curTag = "", ""
			if len(f) == 3 && strings.HasPrefix(f[1], "@") {
				// "0 @I1@ INDI " (a value, even an empty one, after the
				// tag) is still a person.
				curTag, _, _ = strings.Cut(f[2], " ")
				cur = strings.Trim(f[1], "@")
				kind[cur] = curTag
			}
			continue
		}
		if f[0] != "1" || len(f) != 3 {
			continue
		}
		// An imported line may have spaces around its pointer; the gedcom
		// package reads it as a pointer all the same (Node.Pointer).
		value := strings.Trim(f[2], " \t")
		if len(value) < 3 || value[0] != '@' || value[len(value)-1] != '@' {
			continue
		}
		target := strings.Trim(value, "@")
		switch {
		case curTag == "INDI" && f[1] == "FAMS":
			fams[pair{cur, target}]++
		case curTag == "INDI" && f[1] == "FAMC":
			famc[pair{cur, target}]++
		case curTag == "FAM" && (f[1] == "HUSB" || f[1] == "WIFE"):
			partner[pair{target, cur}]++
		case curTag == "FAM" && f[1] == "CHIL":
			child[pair{target, cur}]++
		}
	}
	same := func(name string, a, b map[pair]int) {
		for k, n := range a {
			if n != 1 || b[k] != 1 {
				t.Fatalf("%s: person %s, family %s: %d on one side, %d on the other", name, k.person, k.family, n, b[k])
			}
			if kind[k.person] != "INDI" || kind[k.family] != "FAM" {
				t.Fatalf("%s: %s or %s is missing", name, k.person, k.family)
			}
		}
		for k, n := range b {
			if a[k] != n {
				t.Fatalf("%s: person %s, family %s: %d on one side, %d on the other", name, k.person, k.family, a[k], n)
			}
		}
	}
	same("FAMS and HUSB/WIFE", fams, partner)
	same("FAMC and CHIL", famc, child)
	perFamily := map[string]int{}
	for k := range partner {
		if perFamily[k.family]++; perFamily[k.family] > 2 {
			t.Fatalf("family %s has more than two partners", k.family)
		}
	}
}

// recordText returns one record of the tree or fails.
func recordText(t testing.TB, tr *Tree, xref string) string {
	t.Helper()
	text, ok := tr.RecordText(xref)
	if !ok {
		t.Fatalf("no record %s", xref)
	}
	return text
}

func named(given, surname string) Facts {
	return Facts{Given: Str(given), Surname: Str(surname)}
}
