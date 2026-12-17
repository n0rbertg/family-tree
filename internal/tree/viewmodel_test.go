package tree

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

// The engine reads the fixture's GEDCOM and must arrive at the view-model
// that tools/fixturegen wrote with its own, separate emitter. The two are
// compared as JSON values, so field names, nulls and empty lists count.
// Nothing is left out of the comparison: "rev" is 1 on both sides (a freshly
// loaded tree starts at revision 1) and "deceased" needs no allowance, as
// the test clock is the day the fixtures were made (and the fixtures leave
// nobody born before 1932 without a death anyway).
func TestViewModelMatchesFixtures(t *testing.T) {
	for _, name := range []string{"big", "small"} {
		t.Run(name, func(t *testing.T) {
			tr := loadFixture(t, name)
			var want, got any
			if err := json.Unmarshal(readFixture(t, name+".viewmodel.json"), &want); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(tr.ViewModel())
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if reflect.DeepEqual(got, want) {
				return
			}
			// Say where.
			g, w := got.(map[string]any), want.(map[string]any)
			if !reflect.DeepEqual(g["rev"], w["rev"]) {
				t.Errorf("rev: %v, want %v", g["rev"], w["rev"])
			}
			for _, key := range []string{"persons", "families"} {
				gl, wl := g[key].([]any), w[key].([]any)
				if len(gl) != len(wl) {
					t.Errorf("%s: %d, want %d", key, len(gl), len(wl))
					continue
				}
				shown := 0
				for i := range gl {
					if !reflect.DeepEqual(gl[i], wl[i]) && shown < 5 {
						a, _ := json.Marshal(gl[i])
						b, _ := json.Marshal(wl[i])
						t.Errorf("%s[%d]:\n got %s\nwant %s", key, i, a, b)
						shown++
					}
				}
			}
		})
	}
}

// With the real clock the result is the same: the deceased rule cannot make
// the fixtures depend on the day the tests run (until 2042).
func TestViewModelOfFixturesWithTheRealClock(t *testing.T) {
	doc, err := gedcom.Parse(readFixture(t, "big.ged"))
	if err != nil {
		t.Fatal(err)
	}
	real := Load(doc, Options{})
	fixed := loadFixture(t, "big")
	if a, b := vmJSON(t, real.ViewModel()), vmJSON(t, fixed.ViewModel()); a != b && time.Now().Year() < 2042 {
		t.Errorf("the view-model depends on the clock")
	}
}

func TestViewModelOfTheAnchors(t *testing.T) {
	tr := loadFixture(t, "big")
	var anchors struct {
		Home, TwelveChildren, MultiMarriage, SameSexCouple, SingleParent, UnknownParents string
		Adopted, DeceasedNoDate, NoDates, LongNames                                      string
		Namesakes                                                                        []string
	}
	if err := json.Unmarshal(readFixture(t, "big.anchors.json"), &anchors); err != nil {
		t.Fatal(err)
	}
	vm := tr.ViewModel()
	checkViewModel(t, vm)
	people, fams := map[string]VMPerson{}, map[string]VMFamily{}
	for _, p := range vm.Persons {
		people[p.ID] = p
	}
	for _, f := range vm.Families {
		fams[f.ID] = f
	}
	if len(people) != 2000 {
		t.Fatalf("%d people", len(people))
	}
	home := people[anchors.Home]
	if home.Photo == nil || len(home.Famc) != 1 || len(home.Fams) != 1 || *home.Names[0].Given != "Zoltán" {
		t.Errorf("home: %+v", home)
	}
	if f := fams[people[anchors.TwelveChildren].Fams[0]]; len(f.Children) != 12 {
		t.Errorf("twelve children: %d", len(f.Children))
	}
	if p := people[anchors.MultiMarriage]; len(p.Fams) != 3 {
		t.Errorf("three marriages: %v", p.Fams)
	}
	if f := fams[people[anchors.SameSexCouple].Fams[0]]; f.Partners[0] == nil || f.Partners[1] == nil ||
		people[*f.Partners[0]].Sex != SexMale || people[*f.Partners[1]].Sex != SexMale || f.MarrYear != nil {
		t.Errorf("same-sex couple: %+v", f)
	}
	if f := fams[people[anchors.SingleParent].Fams[0]]; f.Partners[0] != nil || *f.Partners[1] != anchors.SingleParent {
		t.Errorf("single parent: %+v", f)
	}
	if f := fams[people[anchors.UnknownParents].Famc[0]]; f.Partners != [2]*string{nil, nil} || len(f.Children) != 2 {
		t.Errorf("unknown parents: %+v", f)
	}
	// Adoption: both parent families, the adoptive one first; PEDI is in
	// the file and stays there.
	if p := people[anchors.Adopted]; len(p.Famc) != 2 {
		t.Errorf("adopted: %v", p.Famc)
	}
	if text := recordText(t, tr, anchors.Adopted); !reflect.DeepEqual(pediLines(text), []string{"2 PEDI adopted", "2 PEDI birth"}) {
		t.Errorf("PEDI lines: %v", pediLines(text))
	}
	if p := people[anchors.DeceasedNoDate]; !p.Deceased || p.DeathYear != nil {
		t.Errorf("deceased, no date: %+v", p)
	}
	if p := people[anchors.NoDates]; p.Deceased || p.BirthYear != nil || p.DeathYear != nil {
		t.Errorf("no dates: %+v", p)
	}
	if p := people[anchors.LongNames]; *p.Names[0].Surname != "Szentgyörgyvölgyi-Nagy" || *p.Names[0].Given != "Bendegúz Maximilián" {
		t.Errorf("long names: %+v", p.Names[0])
	}
	for _, id := range anchors.Namesakes {
		if p := people[id]; *p.Names[0].Given != "István" || *p.Names[0].Surname != "Kovács" {
			t.Errorf("namesake %s: %+v", id, p.Names[0])
		}
	}
}

func pediLines(record string) []string {
	var out []string
	for _, l := range splitLines(record) {
		if len(l) > 7 && l[:7] == "2 PEDI " {
			out = append(out, l)
		}
	}
	return out
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

func TestViewModelOfAnEmptyTree(t *testing.T) {
	if got := vmJSON(t, New(Options{}).ViewModel()); got != `{"rev":1,"persons":[],"families":[]}` {
		t.Errorf("%s", got)
	}
	if got := vmJSON(t, New(Options{Rev: 41}).ViewModel()); got != `{"rev":41,"persons":[],"families":[]}` {
		t.Errorf("%s", got)
	}
}

// What other programs write, as the view-model shows it.
func TestViewModelReadsForeignForms(t *testing.T) {
	a, b := hexID('a'), hexID('b')
	tr := parseTree(t, ged(
		// surname first, _MARNM, lower-case sex, a range for a birth date
		"0 @I1@ INDI\n1 NAME /Kovács/ Mária\n2 _MARNM Tóthné\n1 SEX f\n1 BIRT\n2 DATE BET 1900 AND 1905\n1 FAMS @F1@\n1 _UID u1\n"+
			// no slashes, no SEX, buried without a death line; two photos, the second is the main one
			"0 @I2@ INDI\n1 NAME Tóth Pál\n1 BURI\n2 DATE 1970\n1 OBJE\n2 FILE media/"+a+".jpg\n1 OBJE\n2 FILE media/"+b+".jpg\n2 _PRIM Y\n1 FAMS @F1@\n1 _UID u2\n"+
			// only a married name; born 111 years before the test clock, no death recorded
			"0 @I3@ INDI\n1 NAME Tóth Pálné\n2 TYPE MARRIED\n1 SEX X\n1 BIRT\n2 DATE 1915\n1 FAMC @F1@\n1 _UID u3\n"+
			// born 110 years before: not "more than 110"
			"0 @I4@ INDI\n1 NAME Anna /Tóth/\n1 NAME Anna /Szabó/\n2 TYPE aka\n1 BIRT\n2 DATE 31 DEC 1916\n1 FAMC @F1@\n1 _UID u4\n"+
			// christened long ago, cremated, a photo with a path that is not ours
			"0 @I5@ INDI\n1 NAME Béla /Tóth/\n1 CHR\n2 DATE 1850\n1 OBJE\n2 FILE C:\\photos\\bela.jpg\n1 _UID u5\n"+
			"0 @I6@ INDI\n1 NAME Cili /Tóth/\n1 CREM\n1 _UID u6\n"+
			// two HUSB lines; a marriage date in the Julian calendar
			"0 @F1@ FAM\n1 WIFE @I1@\n1 HUSB @I2@\n1 MARR\n2 DATE @#DJULIAN@ 12 FEB 1925\n1 CHIL @I3@\n1 CHIL @I4@\n"+
			"0 @I7@ INDI\n1 NAME Dani /Kis/\n1 SEX M\n1 FAMS @F2@\n1 _UID u7\n"+
			"0 @I8@ INDI\n1 NAME Ede /Kis/\n1 SEX M\n1 FAMS @F2@\n1 _UID u8\n"+
			"0 @F2@ FAM\n1 HUSB @I7@\n1 HUSB @I8@\n"))
	if !tr.Writable() {
		t.Fatal(tr.Problems())
	}
	got := vmJSON(t, tr.ViewModel())
	want := `{"rev":1,"persons":[` +
		`{"id":"I1","uid":"u1","names":[{"type":"birth","given":"Mária","surname":"Kovács"},{"type":"married","full":"Tóthné Mária"}],"sex":"F","birthYear":1900,"deathYear":null,"deceased":true,"photo":null,"famc":[],"fams":["F1"]},` +
		`{"id":"I2","uid":"u2","names":[{"type":"birth","given":"Tóth Pál","surname":""}],"sex":"U","birthYear":null,"deathYear":null,"deceased":true,"photo":"` + b + `","famc":[],"fams":["F1"]},` +
		`{"id":"I3","uid":"u3","names":[{"type":"birth","given":"","surname":""},{"type":"married","full":"Tóth Pálné"}],"sex":"U","birthYear":1915,"deathYear":null,"deceased":true,"photo":null,"famc":["F1"],"fams":[]},` +
		`{"id":"I4","uid":"u4","names":[{"type":"birth","given":"Anna","surname":"Tóth"}],"sex":"U","birthYear":1916,"deathYear":null,"deceased":false,"photo":null,"famc":["F1"],"fams":[]},` +
		`{"id":"I5","uid":"u5","names":[{"type":"birth","given":"Béla","surname":"Tóth"}],"sex":"U","birthYear":null,"deathYear":null,"deceased":true,"photo":null,"famc":[],"fams":[]},` +
		`{"id":"I6","uid":"u6","names":[{"type":"birth","given":"Cili","surname":"Tóth"}],"sex":"U","birthYear":null,"deathYear":null,"deceased":true,"photo":null,"famc":[],"fams":[]},` +
		`{"id":"I7","uid":"u7","names":[{"type":"birth","given":"Dani","surname":"Kis"}],"sex":"M","birthYear":null,"deathYear":null,"deceased":false,"photo":null,"famc":[],"fams":["F2"]},` +
		`{"id":"I8","uid":"u8","names":[{"type":"birth","given":"Ede","surname":"Kis"}],"sex":"M","birthYear":null,"deathYear":null,"deceased":false,"photo":null,"famc":[],"fams":["F2"]}` +
		`],"families":[` +
		`{"id":"F1","partners":["I2","I1"],"children":["I3","I4"],"marrYear":1925},` +
		`{"id":"F2","partners":["I7","I8"],"children":[],"marrYear":null}` +
		`]}`
	if got != want {
		t.Errorf("view-model:\n got %s\nwant %s", got, want)
	}
	// A family that came with two HUSB lines is full; a new partner is refused.
	refuse(t, tr, ErrFull, func() (ChangeSet, error) {
		return tr.AddSpouse("I7", NewPerson(named("X", "Y")), SpouseOptions{Family: "F2"})
	})
}

func TestCountersNeverGiveAnXrefTwice(t *testing.T) {
	tr := loadFixture(t, "small")
	if got := tr.Counters(); got["I"] != 41 || got["F"] != 14 {
		t.Fatalf("seeded counters: %v", got)
	}
	// Delete the newest person and family: their numbers are not free.
	run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I41") })
	run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I40") })
	run(t, tr, func() (ChangeSet, error) { return tr.RemoveFromFamily("F14", "I38") })
	if tr.HasFamily("F14") {
		t.Fatal("F14 should be gone")
	}
	r := run(t, tr, func() (ChangeSet, error) {
		return tr.AddSpouse("I39", NewPerson(named("Új", "Ember")), SpouseOptions{})
	})
	if r.cs.Person != "I42" || r.cs.Family != "F15" {
		t.Errorf("new ids %s, %s; want I42, F15", r.cs.Person, r.cs.Family)
	}
	// A refused operation does not use up a number.
	refuse(t, tr, ErrFull, func() (ChangeSet, error) {
		return tr.AddParent("I28", Father, NewPerson(named("X", "Y")), ParentOptions{})
	})
	r = run(t, tr, func() (ChangeSet, error) { return tr.AddPerson(named("Még", "Egy")) })
	if r.cs.Person != "I43" {
		t.Errorf("after a refusal the next id is %s, want I43", r.cs.Person)
	}

	// Across a restart: the file alone would allow I42 again after the
	// newest people are deleted; the persisted counters do not.
	run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I43") })
	run(t, tr, func() (ChangeSet, error) { return tr.DeletePerson("I42") })
	st, err := store.Open(t.TempDir(), store.Options{DiskFree: func() (int64, error) { return 1 << 40, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if c, err := LoadCounters(st); err != nil || len(c) != 0 {
		t.Fatalf("counters of a new data folder: %v %v", c, err)
	}
	if err := SaveCounters(st, tr.Counters()); err != nil {
		t.Fatal(err)
	}
	saved, err := LoadCounters(st)
	if err != nil || !saved.equal(tr.Counters()) {
		t.Fatalf("saved %v, loaded %v (%v)", tr.Counters(), saved, err)
	}
	doc, err := gedcom.Parse(tr.Serialize())
	if err != nil {
		t.Fatal(err)
	}
	forgetful := Load(doc.Clone(), testOptions())
	if cs, _ := forgetful.AddPerson(named("X", "Y")); cs.Person != "I40" {
		t.Errorf("without counters the file's highest number decides: %s", cs.Person)
	}
	restarted := Load(doc, Options{Counters: saved, UID: seqUID(), Now: testNow})
	cs, err := restarted.AddChild("I39", NewPerson(named("X", "Y")), ChildOptions{})
	if err != nil || cs.Person != "I44" || cs.Family != "F16" {
		t.Errorf("after a restart: %s, %s (%v); want I44, F16", cs.Person, cs.Family, err)
	}
	// Counters behind the file are raised, never trusted blindly.
	behind := Load(gedcomMust(t, readFixture(t, "small.ged")), Options{Counters: Counters{"I": 3, "F": 99}})
	if c := behind.Counters(); c["I"] != 41 || c["F"] != 99 {
		t.Errorf("counters: %v", c)
	}
}

func gedcomMust(t testing.TB, raw []byte) *gedcom.Document {
	t.Helper()
	doc, err := gedcom.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// Xrefs of other shapes (imported files) are left alone and never collide.
func TestForeignXrefs(t *testing.T) {
	tr := parseTree(t, ged("0 @I0007@ INDI\n1 NAME Pál /Tóth/\n1 FAMS @FAM_A@\n1 _UID u1\n"+
		"0 @P-anna@ INDI\n1 NAME Anna /Tóth/\n1 FAMC @FAM_A@\n1 _UID u2\n"+
		"0 @FAM_A@ FAM\n1 HUSB @I0007@\n1 CHIL @P-anna@\n"))
	if !tr.Writable() {
		t.Fatal(tr.Problems())
	}
	r := run(t, tr, func() (ChangeSet, error) {
		return tr.AddChild("I0007", NewPerson(named("Béla", "Tóth")), ChildOptions{})
	})
	r.expect(t, `
		I8 created
		FAM_A
		+ 1 CHIL @I8@`)
	r = run(t, tr, func() (ChangeSet, error) {
		return tr.AddSpouse("P-anna", NewPerson(named("Ede", "Kis")), SpouseOptions{})
	})
	if r.cs.Person != "I9" || r.cs.Family != "F1" {
		t.Errorf("ids: %s %s", r.cs.Person, r.cs.Family)
	}
}

func TestRandomUID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		u := randomUID()
		if len(u) != 36 || u[14] != '4' || u[8] != '-' || u[13] != '-' || u[18] != '-' || u[23] != '-' || seen[u] {
			t.Fatalf("bad or repeated UUID %q", u)
		}
		if c := u[19]; c != '8' && c != '9' && c != 'a' && c != 'b' {
			t.Fatalf("bad variant in %q", u)
		}
		seen[u] = true
	}
	// A generator that repeats itself is not trusted.
	n := 0
	tr := Load(gedcomMust(t, readFixture(t, "small.ged")), Options{UID: func() string {
		n++
		if n < 4 {
			return "372a4396-1b34-40eb-a215-afd07d61eb35" // the _UID of I1
		}
		return "fresh"
	}})
	cs, err := tr.AddPerson(named("X", "Y"))
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := tr.Person(cs.Person); p.UID != "fresh" {
		t.Errorf("uid %q", p.UID)
	}
}

// hasNote is in the view-model (only when true) for a person whose note,
// inline or shared, holds more than white space, and follows an edit of the
// note at once (the side panel keeps the note's room from the first frame).
func TestViewModelHasNote(t *testing.T) {
	tr := parseTree(t, ged(
		"0 @I1@ INDI\n1 NAME Ilona /Kerekes/\n1 NOTE Varrónő volt.\n1 _UID u1\n"+
			"0 @I2@ INDI\n1 NAME Gábor /Kerekes/\n1 NOTE @N1@\n1 _UID u2\n"+
			"0 @I3@ INDI\n1 NAME Rozália /Kerekes/\n1 NOTE \n2 CONT  \n1 _UID u3\n"+
			"0 @I4@ INDI\n1 NAME Ödön /Kerekes/\n1 _UID u4\n"+
			"0 @N1@ NOTE Közös megjegyzés.\n"))
	if !tr.Writable() {
		t.Fatal(tr.Problems())
	}
	has := func() map[string]bool {
		out := map[string]bool{}
		for _, p := range tr.ViewModel().Persons {
			out[p.ID] = p.HasNote
		}
		return out
	}
	if got, want := has(), (map[string]bool{"I1": true, "I2": true, "I3": false, "I4": false}); !reflect.DeepEqual(got, want) {
		t.Errorf("hasNote %v, want %v", got, want)
	}
	if got := vmJSON(t, tr.ViewModel()); strings.Count(got, `"hasNote":true`) != 2 || strings.Contains(got, `"hasNote":false`) {
		t.Errorf("hasNote is written only when true:\n%s", got)
	}
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I1", Facts{Note: Str("")}) })
	run(t, tr, func() (ChangeSet, error) { return tr.EditPerson("I4", Facts{Note: Str("Kántor volt.")}) })
	if got := has(); got["I1"] || !got["I4"] {
		t.Errorf("after the edits: %v", got)
	}
}
