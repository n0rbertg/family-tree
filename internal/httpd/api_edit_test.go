package httpd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"familytree/internal/auth"
	"familytree/internal/tree"
)

// site is a site with the small sample tree, an administrator with the
// admin window open, two editors and a viewer.
type site struct {
	*apiEnv
	admin, reka, bence, viewer *client
}

func newSite(t *testing.T, opt envOptions) *site {
	t.Helper()
	if opt.fixture == "" && opt.treeGed == "" {
		opt.fixture = "small"
	}
	e := newAPIEnv(t, opt)
	s := &site{apiEnv: e}
	s.admin = e.firstAdmin()
	s.reka = e.member(s.admin, "Nagy Réka", auth.RoleEditor, uaPixel)
	s.bence = e.member(s.admin, "Tóth Bence", auth.RoleEditor, uaIPhone)
	s.viewer = e.member(s.admin, "Szabó Ilona", auth.RoleViewer, uaWindows)
	return s
}

// changed posts a change of the tree that must succeed.
func (c *client) changed(target string, body map[string]any) changeJSON {
	c.e.t.Helper()
	if _, ok := body["rev"]; !ok && target != "/api/undo" && target != "/api/tree/start" {
		body["rev"] = c.e.rev()
	}
	before := c.e.rev()
	var out changeJSON
	c.post(target, body).ok().into(&out)
	if out.Rev != c.e.rev() {
		c.e.t.Fatalf("POST %s: the answer says revision %d, the tree is at %d", target, out.Rev, c.e.rev())
	}
	if out.Seq != 0 && (out.Rev != before+1 || out.Changed == nil) {
		c.e.t.Fatalf("POST %s: revision %d -> %d, changed %v", target, before, out.Rev, out.Changed)
	}
	return out
}

func (c *client) person(id string) personJSON {
	c.e.t.Helper()
	var out personJSON
	c.get("/api/people/" + id).ok().into(&out)
	return out
}

func (c *client) viewModel() tree.ViewModel {
	c.e.t.Helper()
	var out tree.ViewModel
	c.get("/api/tree").ok().into(&out)
	return out
}

func relIDs(list []relativeJSON) string {
	var out []string
	for _, r := range list {
		s := r.ID + "@" + r.Family
		if r.Half {
			s += "(half)"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func deltaIDs(d *deltaJSON) (persons, families string) {
	var p, f []string
	for _, x := range d.Persons {
		p = append(p, x.ID)
	}
	for _, x := range d.DeletedPersons {
		p = append(p, "-"+x)
	}
	for _, x := range d.Families {
		f = append(f, x.ID)
	}
	for _, x := range d.DeletedFamilies {
		f = append(f, "-"+x)
	}
	sort.Strings(p)
	sort.Strings(f)
	return strings.Join(p, " "), strings.Join(f, " ")
}

func partnersOf(f tree.VMFamily) string {
	out := make([]string, 2)
	for i, p := range f.Partners {
		out[i] = "-"
		if p != nil {
			out[i] = *p
		}
	}
	return strings.Join(out, " ")
}

func facts(given, surname, sex string) map[string]any {
	return map[string]any{"given": given, "surname": surname, "sex": sex}
}

// GET /api/tree is the view-model of the fixture contract, for both sample
// trees, and answers 304 to the ETag of the tree the client holds.
func TestTreeIsTheFixtureContract(t *testing.T) {
	for _, name := range []string{"small", "big"} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, envOptions{fixture: name})
			raw, err := os.ReadFile(fixtureDir + name + ".viewmodel.json")
			if err != nil {
				t.Fatal(err)
			}
			var want, got map[string]any
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatal(err)
			}
			r := s.viewer.get("/api/tree").ok().into(&got)
			if got["rev"] != float64(s.rev()) {
				t.Errorf("rev %v, the tree is at %d", got["rev"], s.rev())
			}
			delete(want, "rev")
			delete(got, "rev")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("GET /api/tree is not %s.viewmodel.json", name)
				for _, key := range []string{"persons", "families"} {
					g, w := got[key].([]any), want[key].([]any)
					if len(g) != len(w) {
						t.Errorf("%s: %d, want %d", key, len(g), len(w))
						continue
					}
					for i := range g {
						if !reflect.DeepEqual(g[i], w[i]) {
							t.Errorf("%s[%d]:\n got  %v\n want %v", key, i, g[i], w[i])
							break
						}
					}
				}
			}
			if len(got) != 2 {
				t.Errorf("top-level fields besides rev: %d", len(got))
			}
			if enc := r.header.Get("Content-Encoding"); enc != "" {
				t.Errorf("Content-Encoding %q: compression is nginx's business", enc)
			}
		})
	}
}

func TestTreeETag(t *testing.T) {
	s := newSite(t, envOptions{})
	r := s.viewer.get("/api/tree").ok()
	etag := r.header.Get("ETag")
	if len(etag) < 8 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		t.Fatalf("ETag %q", etag)
	}
	for _, inm := range []string{etag, "W/" + etag, `"x", ` + etag, "*"} {
		r := s.viewer.get("/api/tree", header("If-None-Match", inm))
		if r.status != http.StatusNotModified || r.raw != "" || r.header.Get("ETag") != etag || r.header.Get("Cache-Control") != "no-store" {
			t.Errorf("If-None-Match %s: %d, %d bytes, ETag %q", inm, r.status, len(r.raw), r.header.Get("ETag"))
		}
	}
	for _, inm := range []string{`"x"`, strings.Trim(etag, `"`), `"` + strings.Repeat("9", 30) + `"`} {
		if r := s.viewer.get("/api/tree", header("If-None-Match", inm)).ok(); r.header.Get("ETag") != etag || len(r.raw) < 1000 {
			t.Errorf("If-None-Match %s: ETag %q, %d bytes", inm, r.header.Get("ETag"), len(r.raw))
		}
	}
	// Somebody who is not signed in learns nothing from an ETag.
	anon := s.browser(uaWindows)
	if r := anon.get("/api/tree", header("If-None-Match", etag)).refused(http.StatusUnauthorized, CodeNotSignedIn); r.header.Get("ETag") != "" {
		t.Errorf("a 401 carries an ETag")
	}

	// A change: a new ETag, the old one gets the tree.
	s.reka.changed("/api/people/"+homePerson, map[string]any{"facts": map[string]any{"given": "Zolika"}})
	r = s.viewer.get("/api/tree", header("If-None-Match", etag)).ok()
	etag2 := r.header.Get("ETag")
	if etag2 == etag || !strings.Contains(r.raw, "Zolika") {
		t.Errorf("after a change: ETag %q (before %q)", etag2, etag)
	}
	// A change that changes nothing: the same ETag.
	if out := s.reka.changed("/api/people/"+homePerson, map[string]any{"facts": map[string]any{"given": "Zolika"}}); out.Seq != 0 || out.Changed == nil ||
		len(out.Changed.Persons) != 0 {
		t.Errorf("an edit that changes nothing: %+v", out)
	}
	if r := s.viewer.get("/api/tree", header("If-None-Match", etag2)); r.status != http.StatusNotModified {
		t.Errorf("after an edit that changed nothing: %d", r.status)
	}
	// New year: who counts as deceased may have changed.
	s.clock.Add(30 * day)
	if r := s.viewer.get("/api/tree", header("If-None-Match", etag2)).ok(); r.header.Get("ETag") == etag2 {
		t.Errorf("the ETag is the same in the new year")
	}
	// A server started again has ETags of its own (revisions start over
	// when the data folder is replaced).
	again, err := New(Options{Config: testConfig(), Web: testWeb(), Auth: s.auth, Tree: s.tree, Now: s.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if again.boot == s.srv.boot || len(again.boot) != 12 {
		t.Errorf("boot ids %q and %q", again.boot, s.srv.boot)
	}
}

func TestPersonDetail(t *testing.T) {
	s := newSite(t, envOptions{})
	got := s.viewer.person(homePerson)
	p := got.Person
	if got.Rev != s.rev() || p.ID != homePerson || p.Given != "Zoltán" || p.Surname != "Kovács" || p.MarriedName != "" || p.Sex != "M" ||
		p.Birth != (tree.Date{Qualifier: "exact", Y: 1968, M: 6, D: 22}) || p.BirthPlace != "Budapest" || !p.Death.IsZero() || p.DeathPlace != "" || p.Deceased ||
		p.Note != "Kitalált személy: a tesztadatok kiindulópontja.\nKét teljes nemzedék van fölötte és alatta." ||
		p.UID != "ec28cb32-3f79-40a0-a00b-ae8ff41c45ce" || len(p.Photos) != 1 || !p.Photos[0].Main || len(p.Photos[0].ID) != 64 {
		t.Errorf("the home person: %+v", p)
	}
	if relIDs(got.Relatives.Parents) != "I6@F8 I24@F8" || relIDs(got.Relatives.Siblings) != "I27@F8 I29@F8" ||
		relIDs(got.Relatives.Spouses) != "I34@F12" || relIDs(got.Relatives.Children) != "I35@F12 I36@F12 I37@F12" {
		t.Errorf("relatives of the home person: %+v", got.Relatives)
	}
	if len(got.Families) != 1 || got.Families[0].ID != "F12" || got.Families[0].Partner == nil || *got.Families[0].Partner != "I34" ||
		strings.Join(got.Families[0].Children, " ") != "I35 I36 I37" || !got.Families[0].Married || got.Families[0].Marriage.Y != 1992 {
		t.Errorf("families of the home person: %+v", got.Families)
	}
	// Nobody here made the last change: the tree was imported.
	if got.LastChange != nil || got.CanDelete {
		t.Errorf("an imported person, seen by a viewer: lastChange %+v, canDelete %v", got.LastChange, got.CanDelete)
	}
	raw := s.viewer.get("/api/people/" + homePerson).ok().raw
	for _, want := range []string{`"birth":{"qualifier":"exact","y":1968,"m":6,"d":22}`, `"death":{}`, `"lastChange":null`, `"canDelete":false`, `"photos":[{"id":"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("person detail lacks %s:\n%s", want, raw)
		}
	}

	// Half siblings: the children of a parent's other families.
	if got := s.viewer.person("I24"); relIDs(got.Relatives.Siblings) != "I22@F5(half) I26@F7(half)" || relIDs(got.Relatives.Parents) != "I20@F6 I23@F6" {
		t.Errorf("relatives of I24: %+v", got.Relatives)
	}
	// Three families, each with its partner and child.
	if got := s.viewer.person("I20"); len(got.Families) != 3 || relIDs(got.Relatives.Spouses) != "I21@F5 I23@F6 I25@F7" ||
		relIDs(got.Relatives.Children) != "I22@F5 I24@F6 I26@F7" || len(got.Relatives.Parents) != 0 || len(got.Relatives.Siblings) != 0 {
		t.Errorf("the man with three families: %+v", got)
	}
	// Two parent families (adoptive first), a single mother, no partner.
	if got := s.viewer.person("I32"); relIDs(got.Relatives.Parents) != "I29@F10 I31@F10 I33@F11" || len(got.Families) != 0 {
		t.Errorf("the adopted child: %+v", got.Relatives)
	}
	if got := s.viewer.person("I27"); len(got.Families) != 1 || got.Families[0].Partner != nil || got.Families[0].Married ||
		relIDs(got.Relatives.Children) != "I30@F9" || len(got.Relatives.Spouses) != 0 {
		t.Errorf("the single mother: %+v", got)
	}
	if raw := s.viewer.get("/api/people/I27").ok().raw; !strings.Contains(raw, `"partner":null`) || !strings.Contains(raw, `"spouses":[]`) {
		t.Errorf("the single mother: %s", raw)
	}
	// Parents unknown, siblings known.
	if got := s.viewer.person("I38"); len(got.Relatives.Parents) != 0 || relIDs(got.Relatives.Siblings) != "I39@F13" {
		t.Errorf("the woman with unknown parents: %+v", got.Relatives)
	}

	for _, id := range []string{"I999", "F1", "i28", "I28x", "@I28@", "..", strings.Repeat("I", 200), "I28%20"} {
		s.viewer.get("/api/people/"+id).refused(http.StatusNotFound, CodeNotFound)
	}

	// After an edit: who and when, and whether the caller may undo it.
	s.clock.Add(time.Hour)
	out := s.reka.changed("/api/people/"+homePerson, map[string]any{"facts": map[string]any{"deathPlace": "Szeged", "deceased": true}})
	for c, want := range map[*client]lastChangeJSON{
		s.reka:   {Mine: true, CanUndo: true},
		s.bence:  {},
		s.viewer: {},
		s.admin:  {},
	} {
		got := c.person(homePerson)
		lc := got.LastChange
		if lc == nil || lc.Seq != out.Seq || !lc.Time.Equal(s.clock.Now()) || lc.Account != s.reka.account || lc.Name != "Nagy Réka" ||
			lc.Kind != "change" || lc.Op != "edit-person" || lc.Mine != want.Mine || lc.CanUndo != want.CanUndo {
			t.Errorf("lastChange as seen by %s: %+v", c.account, lc)
		}
		// What the change was about goes only to whoever may undo it.
		if lc != nil && ((lc.Subject != nil) != lc.CanUndo || lc.Subject != nil && (lc.Subject.Person != homePerson || lc.Subject.Created)) {
			t.Errorf("lastChange subject as seen by %s: %+v", c.account, lc.Subject)
		}
		if got.CanDelete != (c == s.admin) {
			t.Errorf("canDelete of an imported person as seen by %s: %v", c.account, got.CanDelete)
		}
		if !got.Person.Deceased || got.Person.DeathPlace != "Szeged" {
			t.Errorf("the edit is not in the detail: %+v", got.Person)
		}
	}
	// Réka changes somebody else: her change of the home person is no
	// longer her latest, so no longer hers to undo.
	s.reka.changed("/api/people/I27", map[string]any{"facts": map[string]any{"note": "Tanárnő."}})
	if lc := s.reka.person(homePerson).LastChange; lc == nil || !lc.Mine || lc.CanUndo {
		t.Errorf("lastChange after a later change elsewhere: %+v", lc)
	}
	// The account that made a change is disabled: still named.
	s.admin.unlock(adminPassword)
	s.admin.post("/api/admin/accounts/"+s.reka.account+"/disable", nil).ok()
	if lc := s.viewer.person("I27").LastChange; lc == nil || lc.Name != "Nagy Réka" {
		t.Errorf("lastChange by a disabled account: %+v", lc)
	}
}

func TestEditPerson(t *testing.T) {
	s := newSite(t, envOptions{})
	base := s.rev()
	out := s.reka.changed("/api/people/I34", map[string]any{"rev": base, "facts": map[string]any{
		"given": "Erzsébet", "surname": "Hegedűs", "marriedName": "Kovácsné Hegedűs Erzsébet", "sex": "F",
		"birth": map[string]any{"qualifier": "about", "y": 1970}, "birthPlace": "Kolozsvár",
		"death": map[string]any{"y": 2020, "m": 3}, "deathPlace": "Győr",
		"note": "Szeretett kertészkedni.\nÉs sütni.",
	}})
	if out.Rev != base+1 || out.Seq == 0 || out.Person != "I34" || out.Undone != 0 || out.Linked != nil {
		t.Errorf("the answer to an edit: %+v", out)
	}
	if p, f := deltaIDs(out.Changed); p != "I34" || f != "" {
		t.Errorf("the delta of an edit: persons %q, families %q", p, f)
	}
	vp := out.Changed.Persons[0]
	if len(vp.Names) != 2 || *vp.Names[0].Given != "Erzsébet" || *vp.Names[1].Full != "Kovácsné Hegedűs Erzsébet" ||
		vp.BirthYear == nil || *vp.BirthYear != 1970 || vp.DeathYear == nil || *vp.DeathYear != 2020 || !vp.Deceased {
		t.Errorf("the changed person as the view-model has her: %+v", vp)
	}
	// The delta is what GET /api/tree now has for her.
	for _, p := range s.viewer.viewModel().Persons {
		if p.ID == "I34" && !reflect.DeepEqual(p, vp) {
			t.Errorf("the delta differs from the tree:\n delta %+v\n tree  %+v", vp, p)
		}
	}
	got := s.viewer.person("I34").Person
	if got.Given != "Erzsébet" || got.Surname != "Hegedűs" || got.MarriedName != "Kovácsné Hegedűs Erzsébet" ||
		got.Birth != (tree.Date{Qualifier: "about", Y: 1970}) || got.BirthPlace != "Kolozsvár" || got.Death != (tree.Date{Qualifier: "exact", Y: 2020, M: 3}) ||
		got.DeathPlace != "Győr" || !got.Deceased || got.Note != "Szeretett kertészkedni.\nÉs sütni." {
		t.Errorf("the edited person: %+v", got)
	}

	// Removing: "" a text, {} a date; what is not sent stays.
	s.reka.changed("/api/people/I34", map[string]any{"facts": map[string]any{"marriedName": "", "death": map[string]any{}, "deathPlace": "", "deceased": false, "note": ""}})
	got = s.viewer.person("I34").Person
	if got.MarriedName != "" || !got.Death.IsZero() || got.Deceased || got.Note != "" || got.Given != "Erzsébet" || got.BirthPlace != "Kolozsvár" {
		t.Errorf("after removing facts: %+v", got)
	}

	// Refused, and nothing changes.
	rev := s.rev()
	bad := func(target string, body map[string]any, status int, code, field string) {
		t.Helper()
		r := s.reka.post(target, body).refused(status, code)
		if _, f := r.errCode(); field != "" && f["field"] != field {
			t.Errorf("POST %s %v: %s, want field %q", target, body, r.raw, field)
		}
	}
	bad("/api/people/I34", map[string]any{"facts": facts("A", "B", "F")}, 400, CodeInvalidInput, "rev")
	bad("/api/people/I34", map[string]any{"rev": -1, "facts": facts("A", "B", "F")}, 400, CodeInvalidInput, "rev")
	bad("/api/people/I34", map[string]any{"rev": "7", "facts": facts("A", "B", "F")}, 400, CodeInvalidJSON, "")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"sex": "X"}}, 400, CodeInvalidInput, "sex")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"given": strings.Repeat("a", 61)}}, 400, CodeInvalidInput, "given")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"birth": map[string]any{"y": 1970, "m": 2, "d": 30}}}, 400, CodeInvalidInput, "birth")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"birth": map[string]any{"y": 1970}, "death": map[string]any{"y": 1960}}}, 400, CodeInvalidInput, "death")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"nickname": "Böbe"}}, 400, CodeInvalidJSON, "")
	// Every refused field of the facts is named, so that the form can show its message beside it.
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"surname": strings.Repeat("b", 61)}}, 400, CodeInvalidInput, "surname")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"given": "", "surname": ""}}, 400, CodeInvalidInput, "name")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"marriedName": strings.Repeat("c", 121)}}, 400, CodeInvalidInput, "marriedName")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"birthPlace": strings.Repeat("d", 121)}}, 400, CodeInvalidInput, "birthPlace")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"deathPlace": strings.Repeat("e", 121)}}, 400, CodeInvalidInput, "deathPlace")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"note": strings.Repeat("f", 32769)}}, 400, CodeInvalidInput, "note")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"death": map[string]any{"qualifier": "soon", "y": 1990}}}, 400, CodeInvalidInput, "death")
	bad("/api/people/I34", map[string]any{"rev": rev, "facts": map[string]any{"deceased": false, "deathPlace": "Szeged"}}, 400, CodeInvalidInput, "deathPlace")
	bad("/api/people/I34/relatives", map[string]any{"rev": rev, "relation": "child", "new": map[string]any{"given": strings.Repeat("g", 61)}}, 400, CodeInvalidInput, "given")
	bad("/api/people/I999", map[string]any{"rev": rev, "facts": facts("A", "B", "F")}, 404, CodeNotFound, "")
	bad("/api/people/F12", map[string]any{"rev": rev, "facts": facts("A", "B", "F")}, 404, CodeNotFound, "")
	s.viewer.post("/api/people/I34", map[string]any{"rev": rev, "facts": facts("A", "B", "F")}).refused(http.StatusForbidden, CodeForbidden)
	if s.rev() != rev {
		t.Errorf("refused edits moved the tree from revision %d to %d", rev, s.rev())
	}
}

// Every request carries the revision it was made against; a stale one gets
// 409 with the revision the tree is at, and nothing is changed.
func TestConcurrentEdits(t *testing.T) {
	s := newSite(t, envOptions{})
	base := s.rev()
	first := s.reka.changed("/api/people/"+homePerson, map[string]any{"rev": base, "facts": map[string]any{"note": "Réka írta."}})

	stale := func(c *client, target string, body map[string]any) {
		t.Helper()
		r := c.post(target, body).refused(http.StatusConflict, CodeStaleRevision)
		if _, f := r.errCode(); f["rev"] != float64(s.rev()) {
			t.Errorf("POST %s with a stale revision: %s, want rev %d", target, r.raw, s.rev())
		}
	}
	// Bence still has the tree as it was: whatever he sends is refused.
	stale(s.bence, "/api/people/"+homePerson, map[string]any{"rev": base, "facts": map[string]any{"note": "Bence írta."}})
	stale(s.bence, "/api/people/I1", map[string]any{"rev": base, "facts": map[string]any{"note": "Másvalaki."}})
	stale(s.bence, "/api/people/"+homePerson+"/relatives", map[string]any{"rev": base, "relation": "child", "new": facts("Lili", "Kovács", "F")})
	stale(s.bence, "/api/families/F12", map[string]any{"rev": base, "married": false})
	stale(s.bence, "/api/families/F12/remove", map[string]any{"rev": base, "person": "I35"})
	stale(s.admin, "/api/people/I41/delete", map[string]any{"rev": base})
	// A revision the tree has not reached is as stale as an old one.
	stale(s.bence, "/api/people/"+homePerson, map[string]any{"rev": first.Rev + 5, "facts": map[string]any{"note": "Bence írta."}})
	if s.rev() != first.Rev || s.viewer.person(homePerson).Person.Note != "Réka írta." {
		t.Fatalf("a stale request changed the tree")
	}

	// With the revision of the answer (or of a fresh GET /api/tree) it
	// goes through.
	var e struct {
		Error struct {
			Rev int64 `json:"rev"`
		} `json:"error"`
	}
	s.bence.post("/api/people/"+homePerson, map[string]any{"rev": base, "facts": map[string]any{"note": "Bence írta."}}).into(&e)
	second := s.bence.changed("/api/people/"+homePerson, map[string]any{"rev": e.Error.Rev, "facts": map[string]any{"note": "Bence írta."}})
	if second.Rev != first.Rev+1 || s.viewer.viewModel().Rev != second.Rev {
		t.Errorf("revisions: %d then %d, the tree says %d", first.Rev, second.Rev, s.viewer.viewModel().Rev)
	}

	// Many at once with the same revision: exactly one wins.
	const n = 8
	rev := s.rev()
	results := make(chan int, n)
	for i := 0; i < n; i++ {
		c := s.reka
		if i%2 == 1 {
			c = s.bence
		}
		go func(c *client, i int) {
			req := map[string]any{"rev": rev, "relation": "child", "new": facts("Gyerek", "Kovács", "U")}
			results <- c.raw(http.MethodPost, "/api/people/"+homePerson+"/relatives", req)
		}(c, i)
	}
	counts := map[int]int{}
	for i := 0; i < n; i++ {
		counts[<-results]++
	}
	if counts[200] != 1 || counts[409] != n-1 || s.rev() != rev+1 {
		t.Errorf("%d requests at revision %d: %v, the tree is at %d", n, rev, counts, s.rev())
	}
}

// Every row of the relationship table: add father or mother, spouse, child
// and sibling, link an existing person, remove a relationship, delete.
func TestRelationshipTable(t *testing.T) {
	s := newSite(t, envOptions{})
	ed := s.reka
	refuse := func(target string, body map[string]any, status int, code string) *reply {
		t.Helper()
		body["rev"] = s.rev()
		before := s.rev()
		r := ed.post(target, body).refused(status, code)
		if s.rev() != before {
			t.Fatalf("a refused request moved the tree")
		}
		return r
	}

	// Add a father, new: the child had no parents, so a family is made.
	father := ed.changed("/api/people/I1/relatives", map[string]any{"relation": "father", "new": map[string]any{"given": "Mihály", "surname": "Kovács"}})
	if father.Person == "" || father.Family == "" || father.Person == "I1" {
		t.Fatalf("add father: %+v", father)
	}
	if p, f := deltaIDs(father.Changed); p != "I1 "+father.Person || f != father.Family {
		t.Errorf("add father: delta persons %q, families %q", p, f)
	}
	if fam := father.Changed.Families[0]; partnersOf(fam) != father.Person+" -" || strings.Join(fam.Children, " ") != "I1" {
		t.Errorf("the new family: %+v", fam)
	}
	if got := s.viewer.person(father.Person); got.Person.Sex != "M" || got.Person.Given != "Mihály" || relIDs(got.Relatives.Children) != "I1@"+father.Family ||
		got.Person.UID == "" || got.LastChange == nil || got.LastChange.Op != "add-parent" || got.LastChange.Subject != nil {
		t.Errorf("the new father: %+v", got)
	}
	// To whoever may undo it, the change says whom it added: on his own
	// line and on the line of the child he was added to.
	for _, id := range []string{father.Person, "I1"} {
		if lc := ed.person(id).LastChange; lc == nil || lc.Seq != father.Seq || !lc.CanUndo || lc.Subject == nil ||
			lc.Subject.Person != father.Person || !lc.Subject.Created || lc.Subject.Family != nil {
			t.Errorf("%s after adding a father: %+v", id, lc)
		}
	}
	// Add a mother by linking somebody who is in the tree: she takes the
	// free place beside the father.
	mother := ed.changed("/api/people/I1/relatives", map[string]any{"relation": "mother", "existing": "I15"})
	if mother.Person != "I15" || mother.Family != father.Family {
		t.Errorf("add mother (existing): %+v", mother)
	}
	if got := s.viewer.person("I1"); relIDs(got.Relatives.Parents) != father.Person+"@"+father.Family+" I15@"+father.Family {
		t.Errorf("parents of I1: %+v", got.Relatives.Parents)
	}
	// Linked, not added: she was in the tree before (the child's own
	// record did not change: she was in the family already).
	for _, id := range []string{"I15"} {
		if lc := ed.person(id).LastChange; lc == nil || lc.Seq != mother.Seq || lc.Subject == nil || lc.Subject.Person != "I15" || lc.Subject.Created {
			t.Errorf("%s after linking a mother: %+v", id, lc)
		}
	}
	if raw := ed.get("/api/people/I15").ok().raw; strings.Contains(raw, `"created"`) || !strings.Contains(raw, `"subject":{"person":"I15"}`) {
		t.Errorf("created is left out when false: %s", raw)
	}
	// A third parent in the same family there is no place for.
	refuse("/api/people/I1/relatives", map[string]any{"relation": "father", "new": facts("Harmadik", "Szülő", "M")}, 409, CodeFamilyFull)
	// One's own descendant as a parent.
	refuse("/api/people/"+father.Person+"/relatives", map[string]any{"relation": "father", "existing": "I3"}, 409, CodeCycle)
	refuse("/api/people/I28/relatives", map[string]any{"relation": "child", "existing": "I6"}, 409, CodeCycle)
	refuse("/api/people/I28/relatives", map[string]any{"relation": "spouse", "existing": "I28"}, 409, CodeCycle)

	// Add a spouse, new: a new family for the couple.
	spouse := ed.changed("/api/people/I32/relatives", map[string]any{"relation": "spouse", "new": facts("Dóra", "Molnár", "F")})
	if fam := spouse.Changed.Families[0]; partnersOf(fam) != "I32 "+spouse.Person || len(fam.Children) != 0 || fam.ID != spouse.Family {
		t.Errorf("add spouse: %+v", spouse.Changed.Families)
	}
	refuse("/api/people/I32/relatives", map[string]any{"relation": "spouse", "existing": spouse.Person}, 409, CodeAlreadyLinked)
	// A spouse for a single mother. "Also the parent of I30?" No: a
	// family of their own, the child stays hers alone.
	no := ed.changed("/api/people/I27/relatives", map[string]any{"relation": "spouse", "new": facts("Gábor", "Papp", "M")})
	if no.Family == "F9" || len(no.Changed.Families[0].Children) != 0 {
		t.Errorf("add spouse, not the parent of her child: %+v", no)
	}
	if got := s.viewer.person("I30"); relIDs(got.Relatives.Parents) != "I27@F9" {
		t.Errorf("parents of the single mother's child: %+v", got.Relatives.Parents)
	}
	ed.changed("/api/undo", map[string]any{"seq": no.Seq})
	// Yes: he takes the free place in her family.
	yes := ed.changed("/api/people/I27/relatives", map[string]any{"relation": "spouse", "new": facts("Gábor", "Papp", "M"), "family": "F9"})
	if yes.Family != "F9" || partnersOf(yes.Changed.Families[0]) != yes.Person+" I27" {
		t.Errorf("add spouse, also the parent of her child: %+v", yes.Changed.Families)
	}
	if got := s.viewer.person("I30"); relIDs(got.Relatives.Parents) != yes.Person+"@F9 I27@F9" {
		t.Errorf("parents of the child after 'also the parent': %+v", got.Relatives.Parents)
	}
	refuse("/api/people/I27/relatives", map[string]any{"relation": "spouse", "new": facts("Más", "Valaki", "M"), "family": "F12"}, 409, CodeNotLinked)

	// Add a child. One family: that is where the child goes.
	child := ed.changed("/api/people/I28/relatives", map[string]any{"relation": "child", "new": facts("Lili", "Kovács", "F")})
	if child.Family != "F12" || strings.Join(child.Changed.Families[0].Children, " ") != "I35 I36 I37 "+child.Person {
		t.Errorf("add child: %+v", child)
	}
	// Several families: "who is the other parent?"
	r := refuse("/api/people/I20/relatives", map[string]any{"relation": "child", "new": facts("Pál", "Gyurkó", "M")}, 409, CodeChooseFamily)
	if _, f := r.errCode(); !reflect.DeepEqual(f["families"], []any{"F5", "F6", "F7"}) {
		t.Errorf("choose-family: %s", r.raw)
	}
	// ... this family,
	c1 := ed.changed("/api/people/I20/relatives", map[string]any{"relation": "child", "new": facts("Pál", "Gyurkó", "M"), "family": "F6"})
	// ... this person (the family they share is found),
	c2 := ed.changed("/api/people/I20/relatives", map[string]any{"relation": "child", "new": facts("Péter", "Gyurkó", "M"), "otherParent": "I25"})
	// ... somebody he has no family with yet (one is made),
	c3 := ed.changed("/api/people/I20/relatives", map[string]any{"relation": "child", "new": facts("Anna", "Gyurkó", "F"), "otherParent": "I15"})
	// ... or nobody known.
	c4 := ed.changed("/api/people/I20/relatives", map[string]any{"relation": "child", "new": facts("Márta", "Gyurkó", "F"), "otherParentUnknown": true})
	if c1.Family != "F6" || c2.Family != "F7" || c3.Family == "" || c3.Family == c4.Family || partnersOf(c3.Changed.Families[0]) != "I20 I15" ||
		partnersOf(c4.Changed.Families[0]) != "I20 -" {
		t.Errorf("add child with a choice: %+v / %+v / %+v / %+v", c1, c2, c3.Changed.Families, c4.Changed.Families)
	}
	if got := s.viewer.person("I20"); len(got.Families) != 5 {
		t.Errorf("families of I20: %+v", got.Families)
	}
	// An existing person as the child.
	linked := ed.changed("/api/people/"+spouse.Person+"/relatives", map[string]any{"relation": "child", "existing": c4.Person, "otherParentUnknown": true})
	if linked.Person != c4.Person || len(s.viewer.person(c4.Person).Person.Famc) != 2 {
		t.Errorf("add an existing child: %+v", linked)
	}
	refuse("/api/people/I28/relatives", map[string]any{"relation": "child", "existing": "I35"}, 409, CodeAlreadyLinked)
	refuse("/api/people/I28/relatives", map[string]any{"relation": "child", "new": facts("X", "Y", "U"), "family": "F1"}, 409, CodeNotLinked)

	// Add a sibling: into the person's parent family.
	sib := ed.changed("/api/people/I28/relatives", map[string]any{"relation": "sibling", "new": facts("Tamás", "Kovács", "M")})
	if sib.Family != "F8" || strings.Join(sib.Changed.Families[0].Children, " ") != "I27 I28 I29 "+sib.Person {
		t.Errorf("add sibling: %+v", sib)
	}
	// Somebody without parents: the two become children of a family
	// without parents.
	sib2 := ed.changed("/api/people/I21/relatives", map[string]any{"relation": "sibling", "new": facts("Etelka", "Zsoldos", "F")})
	if partnersOf(sib2.Changed.Families[0]) != "- -" || strings.Join(sib2.Changed.Families[0].Children, " ") != "I21 "+sib2.Person {
		t.Errorf("add sibling without parents: %+v", sib2.Changed.Families)
	}
	refuse("/api/people/I28/relatives", map[string]any{"relation": "sibling", "existing": "I38"}, 409, CodeBothHaveParents)

	// What is no row of the table.
	for _, body := range []map[string]any{
		{"relation": "cousin", "new": facts("X", "Y", "U")},
		{"relation": "", "new": facts("X", "Y", "U")},
		{"relation": "child"},
		{"relation": "child", "new": facts("X", "Y", "U"), "existing": "I1"},
		{"relation": "spouse", "new": facts("X", "Y", "U"), "otherParent": "I1"},
		{"relation": "father", "new": facts("X", "Y", "U"), "otherParentUnknown": true},
		{"relation": "sibling", "new": facts("X", "Y", "U"), "family": "F8"},
		{"relation": "child", "new": facts("X", "Y", "Q")},
		{"relation": "child", "new": map[string]any{}},
	} {
		refuse("/api/people/I28/relatives", body, 400, CodeInvalidInput)
	}
	refuse("/api/people/I28/relatives", map[string]any{"relation": "child", "existing": "I999"}, 404, CodeNotFound)
	refuse("/api/people/I999/relatives", map[string]any{"relation": "child", "new": facts("X", "Y", "U")}, 404, CodeNotFound)

	// Remove a relationship: both people stay.
	removed := ed.changed("/api/families/F12/remove", map[string]any{"person": "I35"})
	if p, f := deltaIDs(removed.Changed); p != "I35" || f != "F12" {
		t.Errorf("remove a child from a family: persons %q, families %q", p, f)
	}
	if got := s.viewer.person("I35"); len(got.Relatives.Parents) != 0 || got.Person.Given == "" {
		t.Errorf("after removing the relationship: %+v", got)
	}
	refuse("/api/families/F12/remove", map[string]any{"person": "I35"}, 409, CodeNotLinked)
	refuse("/api/families/F12/remove", map[string]any{}, 400, CodeInvalidInput)
	refuse("/api/families/F999/remove", map[string]any{"person": "I35"}, 404, CodeNotFound)
	refuse("/api/families/F12/remove", map[string]any{"person": "I999"}, 404, CodeNotFound)
	// The only partner of a family without children leaves: the family
	// is gone.
	gone := ed.changed("/api/families/"+spouse.Family+"/remove", map[string]any{"person": spouse.Person})
	if p, f := deltaIDs(gone.Changed); !strings.Contains(p, "I32") || !strings.Contains(f, spouse.Family) {
		t.Errorf("remove a spouse: persons %q, families %q", p, f)
	}

	// The marriage of a family.
	m := ed.changed("/api/families/F9", map[string]any{"married": true, "date": map[string]any{"y": 1990, "m": 8, "d": 20}})
	if y := m.Changed.Families[0].MarrYear; y == nil || *y != 1990 || m.Family != "F9" {
		t.Errorf("set a marriage: %+v", m.Changed.Families)
	}
	if got := s.viewer.person("I27").Families[0]; !got.Married || got.Marriage != (tree.Date{Qualifier: "exact", Y: 1990, M: 8, D: 20}) {
		t.Errorf("the marriage in the detail: %+v", got)
	}
	m = ed.changed("/api/families/F9", map[string]any{"married": true})
	if got := s.viewer.person("I27").Families[0]; !got.Married || !got.Marriage.IsZero() || m.Changed.Families[0].MarrYear != nil {
		t.Errorf("married, date unknown: %+v", got)
	}
	ed.changed("/api/families/F9", map[string]any{"married": false})
	if got := s.viewer.person("I27").Families[0]; got.Married {
		t.Errorf("not married: %+v", got)
	}
	refuse("/api/families/F9", map[string]any{}, 400, CodeInvalidInput)
	refuse("/api/families/F9", map[string]any{"married": false, "date": map[string]any{"y": 1990}}, 400, CodeInvalidInput)
	refuse("/api/families/F9", map[string]any{"married": true, "date": map[string]any{"y": 1990, "m": 13}}, 400, CodeInvalidInput)
	refuse("/api/families/F999", map[string]any{"married": true}, 404, CodeNotFound)

	// After all of it the tree in the file is one the application reads
	// back as it has it.
	vm := s.viewer.viewModel()
	if vm.Rev != s.rev() || len(vm.Persons) != 41+10 {
		t.Errorf("the tree has %d people at revision %d", len(vm.Persons), vm.Rev)
	}
	if st := s.tree.Status(); st.State != tree.StateReady {
		t.Errorf("the tree is %q after the edits", st.State)
	}
}

// An editor may delete only people they added themselves in the last 24
// hours; an administrator anybody, with the admin window open.
func TestEditorDeleteRule(t *testing.T) {
	s := newSite(t, envOptions{})
	del := func(c *client, id string) *reply {
		t.Helper()
		return c.post("/api/people/"+id+"/delete", map[string]any{"rev": s.rev()})
	}
	added := s.reka.changed("/api/people/"+homePerson+"/relatives", map[string]any{"relation": "child", "new": facts("Lili", "Kovács", "F")})
	lili := added.Person

	// What the side panel is told.
	for c, want := range map[*client]bool{s.reka: true, s.bence: false, s.viewer: false, s.admin: true} {
		if got := c.person(lili).CanDelete; got != want {
			t.Errorf("canDelete of a person Réka added, as seen by %s: %v", c.account, got)
		}
		if got := c.person("I41").CanDelete; got != (c == s.admin) {
			t.Errorf("canDelete of an imported person, as seen by %s: %v", c.account, got)
		}
	}

	// Refusals.
	rev := s.rev()
	del(s.viewer, lili).refused(http.StatusForbidden, CodeForbidden)
	del(s.bence, lili).refused(http.StatusForbidden, CodeNotYours)
	del(s.reka, "I41").refused(http.StatusForbidden, CodeNotYours)
	del(s.reka, homePerson).refused(http.StatusForbidden, CodeNotYours)
	del(s.reka, "I999").refused(http.StatusForbidden, CodeNotYours)
	// Editing somebody does not make them one's own.
	s.bence.changed("/api/people/"+lili, map[string]any{"facts": map[string]any{"note": "Bence is ismeri."}})
	del(s.bence, lili).refused(http.StatusForbidden, CodeNotYours)
	// The administrator on a device where the admin window is not open.
	s.admin.post("/api/admin/stepup/end", nil).ok()
	del(s.admin, lili).refused(http.StatusForbidden, CodeStepUpRequired)
	if got := s.admin.person(lili).CanDelete; !got {
		t.Errorf("canDelete for an administrator whose admin window is closed: %v", got)
	}
	if s.rev() != rev+1 {
		t.Fatalf("a refused delete changed the tree")
	}
	if !s.audited(auditEventRefused, auth.OutcomeRefused, auditDetailRoute, "POST /api/people/{id}/delete", auditDetailReason, CodeNotYours) {
		t.Errorf("no audit entry for the refused delete: %+v", s.audit())
	}

	// Her own, within 24 hours: yes. The base revision still counts.
	s.clock.Add(24*time.Hour - time.Second)
	s.reka.post("/api/people/"+lili+"/delete", map[string]any{}).refused(http.StatusBadRequest, CodeInvalidInput)
	r := s.reka.post("/api/people/"+lili+"/delete", map[string]any{"rev": rev}).refused(http.StatusConflict, CodeStaleRevision)
	if _, f := r.errCode(); f["rev"] != float64(s.rev()) {
		t.Errorf("stale delete: %s", r.raw)
	}
	out := s.reka.changed("/api/people/"+lili+"/delete", map[string]any{})
	if p, f := deltaIDs(out.Changed); p != "-"+lili || f != "F12" || out.Person != lili {
		t.Errorf("delete: persons %q, families %q, %+v", p, f, out)
	}
	s.viewer.get("/api/people/"+lili).refused(http.StatusNotFound, CodeNotFound)
	for _, p := range s.viewer.viewModel().Persons {
		if p.ID == lili {
			t.Errorf("the deleted person is in the tree")
		}
	}
	// Her undo brings the person back, and she is hers again.
	s.reka.changed("/api/undo", map[string]any{"seq": out.Seq})
	if got := s.reka.person(lili); got.Person.Given != "Lili" || !got.CanDelete || relIDs(got.Relatives.Parents) != "I28@F12 I34@F12" {
		t.Errorf("the person after undoing the delete: %+v", got)
	}

	// A second later the 24 hours are over.
	s.clock.Add(time.Second)
	if s.reka.person(lili).CanDelete {
		t.Errorf("canDelete after 24 hours")
	}
	del(s.reka, lili).refused(http.StatusForbidden, CodeNotYours)

	// The administrator, with the admin window open: anybody.
	s.admin.unlock(adminPassword)
	del(s.admin, "I999").refused(http.StatusNotFound, CodeNotFound)
	s.admin.changed("/api/people/"+lili+"/delete", map[string]any{})
	// Somebody in the middle of the tree: the families lose him, the
	// people stay.
	out = s.admin.changed("/api/people/"+homePerson+"/delete", map[string]any{})
	if p, f := deltaIDs(out.Changed); p != "-"+homePerson || f != "F12 F8" {
		t.Errorf("delete the home person: persons %q, families %q", p, f)
	}
	if got := s.viewer.person("I35"); relIDs(got.Relatives.Parents) != "I34@F12" {
		t.Errorf("a child of the deleted person: %+v", got.Relatives)
	}
}

// Undo: one's own latest change, administrators too.
func TestUndoRules(t *testing.T) {
	s := newSite(t, envOptions{})
	undo := func(c *client, seq int64) *reply {
		t.Helper()
		return c.post("/api/undo", map[string]any{"seq": seq})
	}
	before := s.viewer.viewModel()

	// Nothing to undo yet.
	undo(s.reka, 0).refused(http.StatusConflict, CodeNothingToUndo)
	s.reka.post("/api/undo", map[string]any{}).refused(http.StatusConflict, CodeNothingToUndo)
	undo(s.reka, -1).refused(http.StatusBadRequest, CodeInvalidInput)
	undo(s.reka, 12345).refused(http.StatusForbidden, CodeNotYours)
	s.reka.post("/api/undo", map[string]any{"seq": 0, "rev": s.rev()}).refused(http.StatusBadRequest, CodeInvalidJSON)

	added := s.reka.changed("/api/people/"+homePerson+"/relatives", map[string]any{"relation": "child", "new": facts("Lili", "Kovács", "F")})
	// Not hers: nobody else's to undo, whatever their role.
	rev := s.rev()
	undo(s.viewer, added.Seq).refused(http.StatusForbidden, CodeForbidden)
	undo(s.viewer, 0).refused(http.StatusForbidden, CodeForbidden)
	undo(s.bence, added.Seq).refused(http.StatusForbidden, CodeNotYours)
	undo(s.admin, added.Seq).refused(http.StatusForbidden, CodeNotYours)
	undo(s.bence, 0).refused(http.StatusConflict, CodeNothingToUndo)
	undo(s.admin, 0).refused(http.StatusConflict, CodeNothingToUndo)
	if s.rev() != rev {
		t.Fatalf("a refused undo changed the tree")
	}
	if !s.audited(auditEventRefused, auth.OutcomeRefused, auditDetailRoute, "POST /api/undo", auditDetailReason, CodeNotYours) {
		t.Errorf("no audit entry for the refused undo")
	}

	// Her own, by its handle: the tree is as it was.
	out := s.reka.changed("/api/undo", map[string]any{"seq": added.Seq})
	if out.Undone != added.Seq || out.Seq == 0 || out.Seq == added.Seq || out.Rev != rev+1 {
		t.Errorf("the answer to an undo: %+v", out)
	}
	if p, f := deltaIDs(out.Changed); p != "-"+added.Person || f != "F12" {
		t.Errorf("the delta of an undo: persons %q, families %q", p, f)
	}
	after := s.viewer.viewModel()
	after.Rev = before.Rev
	if !reflect.DeepEqual(after, before) {
		t.Errorf("the tree after the undo is not the tree before the change")
	}
	// An undo is not undone, and a change is not undone twice.
	undo(s.reka, 0).refused(http.StatusConflict, CodeNothingToUndo)
	undo(s.reka, out.Seq).refused(http.StatusConflict, CodeNothingToUndo)
	undo(s.reka, added.Seq).refused(http.StatusForbidden, CodeNotYours)
	if lc := s.reka.person(homePerson).LastChange; lc != nil {
		t.Errorf("lastChange of a person whose record the undone change never touched: %+v", lc)
	}
	if lc := s.reka.person("I34"); lc.Rev != s.rev() {
		t.Errorf("person detail at revision %d, the tree is at %d", lc.Rev, s.rev())
	}

	// "My latest change", without a handle.
	first := s.reka.changed("/api/people/I1", map[string]any{"facts": map[string]any{"note": "Első."}})
	second := s.reka.changed("/api/people/I2", map[string]any{"facts": map[string]any{"note": "Második."}})
	// Only the latest: the one before is no longer hers to take back.
	undo(s.reka, first.Seq).refused(http.StatusForbidden, CodeNotYours)
	out = s.reka.changed("/api/undo", map[string]any{"seq": 0})
	if out.Undone != second.Seq || s.viewer.person("I2").Person.Note != "" || s.viewer.person("I1").Person.Note != "Első." {
		t.Errorf("undo without a handle: %+v", out)
	}
	if lc := s.viewer.person("I2").LastChange; lc == nil || lc.Kind != "undo" || lc.Account != s.reka.account || lc.CanUndo {
		t.Errorf("lastChange after an undo: %+v", lc)
	}
	undo(s.reka, first.Seq).refused(http.StatusForbidden, CodeNotYours)

	// Somebody changed the same person since: a conflict, nothing happens.
	mine := s.reka.changed("/api/people/I3", map[string]any{"facts": map[string]any{"note": "Réka jegyzete."}})
	s.bence.changed("/api/people/I3", map[string]any{"facts": map[string]any{"birthPlace": "Miskolc"}})
	rev = s.rev()
	undo(s.reka, mine.Seq).refused(http.StatusConflict, CodeUndoConflict)
	undo(s.reka, 0).refused(http.StatusConflict, CodeUndoConflict)
	if got := s.viewer.person("I3").Person; got.Note != "Réka jegyzete." || got.BirthPlace != "Miskolc" || s.rev() != rev {
		t.Errorf("after a refused undo: %+v", got)
	}
	// Bence's own latest change is his to undo. With it gone the person
	// is again exactly as her change left him, and hers can go too.
	if lc := s.bence.person("I3").LastChange; lc == nil || !lc.Mine || !lc.CanUndo {
		t.Errorf("Bence's lastChange: %+v", lc)
	}
	s.bence.changed("/api/undo", map[string]any{"seq": 0})
	if out := s.reka.changed("/api/undo", map[string]any{"seq": mine.Seq}); out.Undone != mine.Seq {
		t.Errorf("undo after the other change was taken back: %+v", out)
	}
	if got := s.viewer.person("I3").Person; got.Note != "" || got.BirthPlace == "Miskolc" {
		t.Errorf("after both undos: %+v", got)
	}

	// A change elsewhere by somebody else does not stand in the way.
	mine = s.reka.changed("/api/people/I4", map[string]any{"facts": map[string]any{"note": "Negyedik."}})
	s.bence.changed("/api/people/I5", map[string]any{"facts": map[string]any{"note": "Ötödik."}})
	s.reka.changed("/api/undo", map[string]any{"seq": mine.Seq})
	if s.viewer.person("I4").Person.Note != "" || s.viewer.person("I5").Person.Note != "Ötödik." {
		t.Errorf("undo beside somebody else's change")
	}

	// Administrators undo their own changes like everybody else, with or
	// without the admin window.
	s.admin.post("/api/admin/stepup/end", nil).ok()
	own := s.admin.changed("/api/people/I6", map[string]any{"facts": map[string]any{"note": "Az adminé."}})
	undo(s.bence, own.Seq).refused(http.StatusForbidden, CodeNotYours)
	if out := s.admin.changed("/api/undo", map[string]any{"seq": own.Seq}); out.Undone != own.Seq {
		t.Errorf("the administrator's undo: %+v", out)
	}

	// A viewer who was an editor cannot undo what they did then.
	last := s.bence.changed("/api/people/I7", map[string]any{"facts": map[string]any{"note": "Hetedik."}})
	s.admin.unlock(adminPassword)
	s.admin.post("/api/admin/accounts/"+s.bence.account+"/role", map[string]string{"role": "viewer"}).ok()
	undo(s.bence, last.Seq).refused(http.StatusForbidden, CodeForbidden)
	if lc := s.bence.person("I7").LastChange; lc == nil || !lc.Mine || lc.CanUndo {
		t.Errorf("lastChange for a former editor: %+v", lc)
	}
}

const brokenTree = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n" +
	"0 @I1@ INDI\n1 NAME Ferenc /Szabó/\n1 SEX M\n1 FAMS @F1@\n1 FAMS @F9@\n" +
	"0 @I2@ INDI\n1 NAME Ilona /Varga/\n1 SEX F\n1 FAMS @F1@\n" +
	"0 @I3@ INDI\n1 NAME Lili /Szabó/\n1 FAMC @F1@\n" +
	"0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n1 CHIL @I3@\n1 CHIL @I7@\n" +
	"0 TRLR\n"

// A tree that failed validation is shown and not changed.
func TestNeedsAdminTreeIsReadOnly(t *testing.T) {
	for name, ged := range map[string]string{"fails validation": brokenTree, "is not GEDCOM": "ez nem családfa\n\x00\x01"} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, envOptions{treeGed: ged})
			file := filepath.Join(s.dir, tree.TreeFile)
			for _, c := range []*client{s.admin, s.reka, s.viewer} {
				if me := c.me(); me.Tree.State != "needs-admin" {
					t.Fatalf("me: tree %+v", me.Tree)
				}
			}
			// Reading works, with what could be read.
			vm := s.viewer.viewModel()
			if ged == brokenTree {
				if len(vm.Persons) != 3 || len(vm.Families) != 1 || strings.Join(vm.Families[0].Children, " ") != "I3" {
					t.Errorf("the tree as shown: %+v", vm)
				}
				got := s.viewer.person("I1")
				if got.Person.Given != "Ferenc" || relIDs(got.Relatives.Spouses) != "I2@F1" || relIDs(got.Relatives.Children) != "I3@F1" || len(got.Families) != 1 {
					t.Errorf("a person of the broken tree: %+v", got)
				}
				if got := s.viewer.person("I3"); relIDs(got.Relatives.Parents) != "I1@F1 I2@F1" || len(got.Relatives.Siblings) != 0 {
					t.Errorf("the child in the broken tree: %+v", got.Relatives)
				}
			} else if len(vm.Persons) != 0 || vm.Persons == nil || vm.Families == nil {
				t.Errorf("an unreadable tree is shown as %+v", vm)
			}
			if r := s.viewer.get("/api/tree", header("If-None-Match", s.viewer.get("/api/tree").header.Get("ETag"))); r.status != http.StatusNotModified {
				t.Errorf("If-None-Match on a read-only tree: %d", r.status)
			}

			// Every change is answered 503, by everybody who may try.
			rev := s.rev()
			for _, c := range []*client{s.admin, s.reka} {
				for target, body := range map[string]map[string]any{
					"/api/people/I1":           {"rev": rev, "facts": map[string]any{"note": "x"}},
					"/api/people/I1/relatives": {"rev": rev, "relation": "child", "new": facts("Új", "Gyerek", "U")},
					"/api/families/F1":         {"rev": rev, "married": true},
					"/api/families/F1/remove":  {"rev": rev, "person": "I3"},
					"/api/undo":                {"seq": 0},
				} {
					c.post(target, body).refused(http.StatusServiceUnavailable, CodeNeedsAdmin)
				}
			}
			s.admin.post("/api/people/I1/delete", map[string]any{"rev": rev}).refused(http.StatusServiceUnavailable, CodeNeedsAdmin)
			s.admin.post("/api/tree/start", map[string]any{"facts": facts("Géza", "Kovács", "M")}).refused(http.StatusServiceUnavailable, CodeNeedsAdmin)
			s.viewer.post("/api/people/I1", map[string]any{"rev": rev, "facts": map[string]any{"note": "x"}}).refused(http.StatusForbidden, CodeForbidden)
			// The file is exactly what it was.
			if raw, err := os.ReadFile(file); err != nil || string(raw) != ged {
				t.Errorf("tree.ged was touched (%v)", err)
			}
			if s.rev() != rev {
				t.Errorf("the revision moved from %d to %d", rev, s.rev())
			}
			// Everything that is not the tree works as ever.
			s.admin.post("/api/admin/accounts", map[string]string{"name": "Varga Pál"}).ok()
			s.reka.post("/api/me", map[string]string{"textSize": "large"}).ok()
		})
	}
}

// An empty tree: only "start with yourself" fills it, only an administrator
// may, and the new person is the administrator.
func TestStartWithYourself(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	ed := e.member(admin, "Nagy Réka", auth.RoleEditor, uaPixel)
	if me := admin.me(); me.Tree.State != "empty" || me.Person != nil {
		t.Errorf("me on a new site: %+v", me)
	}
	if vm := ed.viewModel(); len(vm.Persons) != 0 || vm.Persons == nil || vm.Families == nil {
		t.Errorf("the empty tree: %+v", vm)
	}
	if raw := ed.get("/api/tree").ok().raw; !strings.Contains(raw, `"persons":[]`) || !strings.Contains(raw, `"families":[]`) {
		t.Errorf("the empty tree: %s", raw)
	}
	body := map[string]any{"facts": map[string]any{"given": "Géza", "surname": "Kovács", "sex": "M", "birth": map[string]any{"y": 1975, "m": 4, "d": 2}}}
	ed.post("/api/tree/start", body).refused(http.StatusForbidden, CodeForbidden)
	ed.post("/api/people/I1", map[string]any{"rev": e.rev(), "facts": facts("A", "B", "U")}).refused(http.StatusNotFound, CodeNotFound)
	admin.post("/api/tree/start", map[string]any{"facts": map[string]any{"sex": "Q"}}).refused(http.StatusBadRequest, CodeInvalidInput)
	admin.post("/api/tree/start", map[string]any{"facts": map[string]any{}}).refused(http.StatusBadRequest, CodeInvalidInput)
	admin.post("/api/tree/start", map[string]any{}).refused(http.StatusBadRequest, CodeInvalidInput)
	if e.tree.Status().State != tree.StateEmpty {
		t.Fatalf("a refused start filled the tree")
	}

	out := admin.changed("/api/tree/start", body)
	if out.Person == "" || out.Linked == nil || !*out.Linked || out.Seq == 0 || len(out.Changed.Persons) != 1 || out.Changed.Persons[0].ID != out.Person {
		t.Fatalf("start with yourself: %+v", out)
	}
	me := admin.me()
	if me.Person == nil || *me.Person != out.Person || me.Tree.State != "ready" || me.Tree.Rev != out.Rev {
		t.Errorf("me after the start: %+v", me)
	}
	if got := ed.person(out.Person); got.Person.Given != "Géza" || got.Person.Birth.Y != 1975 || got.LastChange == nil || got.LastChange.Kind != "start" ||
		got.LastChange.Account != admin.account {
		t.Errorf("the first person: %+v", got)
	}
	if acc := admin.accountDetail(admin.account).Account; acc.Person == nil || *acc.Person != out.Person {
		t.Errorf("the administrator's account: %+v", acc)
	}
	if !e.audited(auditEventTreeStart, auth.OutcomeOK, auditDetailPerson, out.Person, auditDetailLinked, "true") {
		t.Errorf("no audit entry for the start: %+v", e.audit())
	}
	// Once only.
	admin.post("/api/tree/start", body).refused(http.StatusConflict, CodeTreeNotEmpty)
	// From here the tree grows the ordinary way.
	ed.changed("/api/people/"+out.Person+"/relatives", map[string]any{"relation": "mother", "new": facts("Ilona", "Varga", "F")})
	if n := len(ed.viewModel().Persons); n != 2 {
		t.Errorf("%d people after adding the mother", n)
	}
}

func TestEditRateLimit(t *testing.T) {
	s := newSite(t, envOptions{limits: auth.Limits{Edit: auth.Rate{Burst: 3, Every: 2 * time.Second}}})
	// (Setting up the site spent some of the administrator's budget, none
	// of Réka's.)
	note := func(c *client, text string) *reply {
		return c.post("/api/people/"+homePerson, map[string]any{"rev": s.rev(), "facts": map[string]any{"note": text}})
	}
	for i := 0; i < 3; i++ {
		note(s.reka, strings.Repeat("a", i+1)).ok()
	}
	rev := s.rev()
	r := note(s.reka, "negyedik").refused(http.StatusTooManyRequests, CodeRateLimited)
	if _, f := r.errCode(); r.header.Get("Retry-After") != "2" || f["retryAfter"] != float64(2) {
		t.Errorf("429: Retry-After %q, %s", r.header.Get("Retry-After"), r.raw)
	}
	// Every editing route draws on the same budget, also when the request
	// would be refused for another reason; reading is not counted.
	s.reka.post("/api/undo", map[string]any{"seq": 0}).refused(http.StatusTooManyRequests, CodeRateLimited)
	s.reka.post("/api/people/I999/delete", map[string]any{"rev": rev}).refused(http.StatusTooManyRequests, CodeRateLimited)
	s.reka.get("/api/tree").ok()
	s.reka.person(homePerson)
	s.reka.post("/api/me", map[string]string{"lang": "en"}).ok()
	if s.rev() != rev {
		t.Errorf("a rate-limited request changed the tree")
	}
	// The budget is the account's, not the device's, and nobody else's.
	note(s.bence, "Bence").ok()
	s.clock.Add(2 * time.Second)
	note(s.reka, "ötödik").ok()
	note(s.reka, "hatodik").refused(http.StatusTooManyRequests, CodeRateLimited)
	// A viewer's attempts do not reach the limiter: 403, however many.
	for i := 0; i < 6; i++ {
		note(s.viewer, "x").refused(http.StatusForbidden, CodeForbidden)
	}
	found := 0
	for _, en := range s.audit() {
		if en.Event == auditEventRateLimit {
			found++
			if en.Actor != s.reka.account || en.Outcome != auth.OutcomeRefused || !strings.HasPrefix(en.Detail[auditDetailRoute], "POST /api/") {
				t.Errorf("audit entry of a rate-limited request: %+v", en)
			}
		}
	}
	if found == 0 || found > 4 {
		t.Errorf("%d audit entries for 4 rate-limited requests", found)
	}
}

// The whole way, as the family will go it.
func TestFullFlow(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	anon := e.browser(uaWindows)
	var pub publicJSON
	anon.get("/api/public").ok().into(&pub)
	if pub.Initialised || pub.Lang != "hu" || strings.Join(pub.Langs, ",") != "hu,en" {
		t.Fatalf("public before the bootstrap: %+v", pub)
	}

	// 1. The administrator's account is made on the server, with a link.
	_, adminToken := e.bootstrap("Kovács Géza")
	anon.get("/api/public").ok().into(&pub)
	if !pub.Initialised {
		t.Fatalf("public after the bootstrap: %+v", pub)
	}

	// 2. He opens the link and presses the button.
	geza := e.browser(uaWindows)
	joined, r := geza.press(adminToken)
	if joined.Outcome != "ok" || joined.Me == nil || joined.Me.Account.Name != "Kovács Géza" || joined.Me.Account.Role != auth.RoleAdmin ||
		joined.Me.Tree.State != "empty" || joined.Me.StepUp.HasPassword || joined.Me.StepUp.Active || r.setCookie == nil {
		t.Fatalf("the administrator's join: %s", r.raw)
	}
	geza.account = joined.Me.Account.ID

	// 3. He sets the admin password, which opens the admin window.
	geza.post("/api/admin/accounts", map[string]string{"name": "Nagy Réka"}).refused(http.StatusForbidden, CodeStepUpRequired)
	var su stepUpJSON
	geza.post("/api/admin/stepup/password", map[string]string{"new": adminPassword}).ok().into(&su)
	if !su.Active || !su.HasPassword {
		t.Fatalf("after setting the password: %+v", su)
	}

	// 4. He starts the tree with himself.
	start := geza.changed("/api/tree/start", map[string]any{"facts": map[string]any{
		"given": "Géza", "surname": "Kovács", "sex": "M", "birth": map[string]any{"y": 1975, "m": 4, "d": 2}, "birthPlace": "Debrecen"}})
	if me := geza.me(); me.Person == nil || *me.Person != start.Person || me.Tree.State != "ready" {
		t.Fatalf("me after starting the tree: %+v", me)
	}

	// 5. He makes an account for his sister, an editor, and gets a link.
	var inv invitedJSON
	geza.post("/api/admin/accounts", map[string]any{"name": "Nagy Réka", "role": "editor"}).ok().into(&inv)
	if !strings.HasPrefix(inv.Invite.Link, "https://"+testHost+"/join#") || inv.Account.State != auth.StateNeverOpened {
		t.Fatalf("the invite: %+v", inv)
	}
	rekaToken := e.tokenOf(inv.Invite.Link)

	// 6. She opens it on her phone: another cookie jar.
	reka := e.browser(uaPixel)
	joined, _ = reka.press(rekaToken)
	if joined.Outcome != "ok" || joined.Me.Account.Role != auth.RoleEditor || joined.Me.Account.Name != "Nagy Réka" || joined.Me.Person != nil ||
		joined.Me.UnreadNotices != nil {
		t.Fatalf("the editor's join: %+v", joined)
	}
	reka.account = joined.Me.Account.ID
	if reka.cookie == geza.cookie || reka.cookie == "" {
		t.Fatalf("the two browsers share a session")
	}
	tr := reka.get("/api/tree").ok()
	etag := tr.header.Get("ETag")
	var vm tree.ViewModel
	tr.into(&vm)
	if len(vm.Persons) != 1 || vm.Persons[0].ID != start.Person || vm.Rev != start.Rev {
		t.Fatalf("the tree she sees: %+v", vm)
	}
	reka.get("/api/admin/accounts").refused(http.StatusForbidden, CodeForbidden)

	// 7. She adds his child.
	child := reka.changed("/api/people/"+start.Person+"/relatives", map[string]any{"rev": vm.Rev, "relation": "child",
		"new": map[string]any{"given": "Zsófia", "surname": "Kovács", "sex": "F", "birth": map[string]any{"y": 2004}}})
	if child.Person == "" || child.Family == "" || child.Rev != vm.Rev+1 {
		t.Fatalf("add child: %+v", child)
	}
	if p, f := deltaIDs(child.Changed); p != start.Person+" "+child.Person || f != child.Family {
		t.Errorf("add child: delta persons %q, families %q", p, f)
	}
	// He sees it: the ETag he held is stale, the child is his.
	tr = geza.get("/api/tree", header("If-None-Match", etag)).ok()
	tr.into(&vm)
	if len(vm.Persons) != 2 || len(vm.Families) != 1 || vm.Rev != child.Rev {
		t.Fatalf("the tree after the child: %+v", vm)
	}
	detail := geza.person(start.Person)
	if relIDs(detail.Relatives.Children) != child.Person+"@"+child.Family || detail.LastChange == nil || detail.LastChange.Name != "Nagy Réka" ||
		detail.LastChange.Mine {
		t.Errorf("his detail after the child: %+v", detail)
	}
	if got := reka.person(child.Person); !got.CanDelete || got.LastChange == nil || !got.LastChange.CanUndo || got.Person.Birth.Y != 2004 {
		t.Errorf("the child as she sees her: %+v", got)
	}

	// 8. She takes it back.
	undone := reka.changed("/api/undo", map[string]any{"seq": child.Seq})
	if undone.Undone != child.Seq {
		t.Errorf("undo: %+v", undone)
	}
	if p, f := deltaIDs(undone.Changed); p != "-"+child.Person+" "+start.Person || f != "-"+child.Family {
		t.Errorf("undo: delta persons %q, families %q", p, f)
	}
	vm = geza.viewModel()
	if len(vm.Persons) != 1 || len(vm.Families) != 0 || vm.Rev != child.Rev+1 {
		t.Errorf("the tree after the undo: %+v", vm)
	}
	reka.get("/api/people/"+child.Person).refused(http.StatusNotFound, CodeNotFound)

	// The administrator's page: who is here, what happened.
	var list accountsJSON
	geza.get("/api/admin/accounts").ok().into(&list)
	if len(list.Accounts) != 2 || list.Accounts[1].State != auth.StateSignedIn || list.Accounts[1].Devices != 1 || list.Accounts[0].Person == nil {
		t.Errorf("accounts: %+v", list.Accounts)
	}
	var notices noticesJSON
	geza.get("/api/admin/notices").ok().into(&notices)
	if len(notices.Notices) != 3 || notices.Unread != 3 || notices.Notices[0].Name != "Nagy Réka" || notices.Notices[0].Kind != auth.NoticeNewDevice ||
		notices.Notices[1].Kind != auth.NoticePasswordSet {
		t.Errorf("notices: %+v", notices)
	}

	// She signs out; her cookie is worth nothing afterwards.
	value := reka.cookie
	reka.post("/api/signout", nil).ok()
	reka.cookie = value
	reka.get("/api/tree").refused(http.StatusUnauthorized, CodeNotSignedIn)

	// The services start again on the same folder: everything is there.
	if st := e.tree.Status(); st.State != tree.StateReady || st.Rev != vm.Rev {
		t.Errorf("tree status: %+v", st)
	}

	// Nothing secret, and no name, is in the server's log or the audit
	// log; no token or cookie value is in any file at all.
	logs := e.logs.String()
	files := e.dataFiles()
	for _, secret := range []string{adminToken, rekaToken, geza.cookie, value, adminPassword} {
		if strings.Contains(logs, secret) {
			t.Errorf("a token, cookie value or password is in the server log")
		}
		for name, content := range files {
			if strings.Contains(content, secret) {
				t.Errorf("a token, cookie value or password is in %s", name)
			}
		}
	}
	audit := geza.get("/api/admin/audit?limit=1000").ok().raw
	for _, name := range []string{"Kovács", "Géza", "Réka", "Nagy", "Zsófia", "Debrecen"} {
		if strings.Contains(logs, name) {
			t.Errorf("the name %q is in the server log", name)
		}
		if strings.Contains(audit, name) {
			t.Errorf("the name %q is in the audit log", name)
		}
		for file, content := range files {
			if strings.HasPrefix(filepath.Base(file), "audit") && strings.Contains(content, name) {
				t.Errorf("the name %q is in %s", name, file)
			}
		}
	}
	events := map[string]int{}
	for _, en := range e.audit() {
		events[en.Event]++
	}
	for _, want := range []string{auth.EventBootstrap, auth.EventSignIn, auth.EventPasswordSet, auditEventTreeStart, auth.EventAccountCreate, auth.EventSignOut, auditEventRefused} {
		if events[want] == 0 {
			t.Errorf("the audit log has no %q entry: %v", want, events)
		}
	}
}

// A change sent again with the same "request" id, because its answer was
// lost on the way back, is answered from the first sending and not made
// twice, even though its revision is stale by now (docs/API.md, "Changing
// the tree": sending again safely).
func TestRequestIDMakesSendingAgainSafe(t *testing.T) {
	s := newSite(t, envOptions{})
	base := s.rev()
	target := "/api/people/" + homePerson + "/relatives"
	body := map[string]any{"rev": base, "request": "k3x9-q_1", "relation": "child", "new": facts("Lili", "Kovács", "F")}
	first := s.reka.changed(target, body)
	if first.Seq == 0 || first.Person == "" || first.Changed == nil {
		t.Fatalf("first sending: %+v", first)
	}
	people := len(s.viewer.viewModel().Persons)

	var again changeJSON
	raw := s.reka.post(target, body).ok().into(&again)
	if again.Seq != first.Seq || again.Person != first.Person || again.Family != first.Family || again.Rev != first.Rev {
		t.Errorf("the same request again: %s, first %+v", raw.raw, first)
	}
	if again.Changed != nil {
		t.Errorf("the answer to a request made before must tell the client to fetch the tree: %s", raw.raw)
	}
	if s.rev() != first.Rev || len(s.viewer.viewModel().Persons) != people {
		t.Fatalf("the request was made twice: rev %d (want %d), %d people (want %d)", s.rev(), first.Rev, len(s.viewer.viewModel().Persons), people)
	}

	// An edit and the removal of a relationship: the same.
	edit := map[string]any{"rev": s.rev(), "request": "edit-1", "facts": map[string]any{"birthPlace": "Szeged"}}
	e1 := s.reka.changed("/api/people/"+homePerson, edit)
	var e2 changeJSON
	s.reka.post("/api/people/"+homePerson, edit).ok().into(&e2)
	if e2.Seq != e1.Seq || s.rev() != e1.Rev {
		t.Errorf("an edit sent again: seq %d (first %d), rev %d (want %d)", e2.Seq, e1.Seq, s.rev(), e1.Rev)
	}
	// Another account's request with the same id is its own request: here
	// against a stale revision, so it is refused as any other.
	s.bence.post("/api/people/"+homePerson, edit).refused(http.StatusConflict, CodeStaleRevision)

	// Without the id a stale request is refused as before.
	delete(body, "request")
	s.reka.post(target, body).refused(http.StatusConflict, CodeStaleRevision)

	// An id that is not one.
	for _, bad := range []any{"van szóköz", strings.Repeat("x", 65), 7} {
		body := map[string]any{"rev": s.rev(), "request": bad, "facts": map[string]any{"note": "x"}}
		r := s.reka.post("/api/people/"+homePerson, body)
		if r.status != http.StatusBadRequest {
			t.Errorf("request %v: %d %s, want 400", bad, r.status, r.raw)
		}
	}
	if s.rev() != e1.Rev {
		t.Errorf("a refused request changed the tree")
	}
}
