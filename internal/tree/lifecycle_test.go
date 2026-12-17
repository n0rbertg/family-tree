package tree

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

func readCorpus(t testing.TB, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/gedcom/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (e *env) analyse(actor, name string, data []byte) (*ImportPlan, error) {
	return e.svc.AnalyzeImport(actor, name, bytes.NewReader(data), ImportOptions{})
}

// importsOnDisk lists what is in imports/.
func (e *env) importsOnDisk() []string {
	e.t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.dir, store.DirImports))
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, en := range entries {
		out = append(out, en.Name())
	}
	return out
}

// sameViewModel compares a view-model with a fixture's, revision aside.
func sameViewModel(t *testing.T, vm ViewModel, fixture string) {
	t.Helper()
	var want, got map[string]any
	if err := json.Unmarshal(readFixture(t, fixture), &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(vmJSON(t, vm)), &got); err != nil {
		t.Fatal(err)
	}
	delete(want, "rev")
	delete(got, "rev")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the view-model is not the one of %s", fixture)
	}
}

func TestImportInTwoSteps(t *testing.T) {
	e := newEnv(t)
	me, err := e.svc.StartWithYourself("admin", named("Szilveszter", "Bükkösdi"))
	if err != nil {
		t.Fatal(err)
	}
	before, rev := e.disk(TreeFile), e.svc.Rev()
	upload := readFixture(t, "small.ged")

	// Step one: analysis. Nothing changes.
	plan, err := e.analyse("admin", `C:\Users\Nagyi\Családfa\small.ged`, upload)
	if err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) != before || e.svc.Rev() != rev || len(e.lines()) != 1 {
		t.Fatalf("the analysis changed the tree or the journal")
	}
	if plan.Token == "" || plan.Format != "gedcom" || plan.FileName != "small" || plan.Size != int64(len(upload)) || plan.SHA256 != hashOf(upload) {
		t.Errorf("plan: %+v", plan)
	}
	if plan.People != 41 || plan.Families != 14 || !reflect.DeepEqual(plan.Other, map[string]int{"SUBM": 1}) {
		t.Errorf("counts: %d people, %d families, other %v", plan.People, plan.Families, plan.Other)
	}
	if plan.Source.System != "FTFIXTUREGEN" || plan.Source.Gedcom != "5.5.1" || plan.Source.Product != "Családfa fixture generator" {
		t.Errorf("source: %+v", plan.Source)
	}
	if plan.Photos.Referenced != 12 || plan.Photos.Missing != 12 || plan.Photos.Stored != 0 || plan.Photos.InFile != 0 {
		t.Errorf("photos: %+v", plan.Photos)
	}
	if len(plan.Repairs) != 0 || len(plan.Warnings) != 0 {
		t.Errorf("a clean file needs repairs: %+v %+v", plan.Repairs, plan.Warnings)
	}
	if plan.Replaces.People != 1 || plan.Replaces.Rev != rev {
		t.Errorf("replaces: %+v", plan.Replaces)
	}
	if !plan.Expires.Equal(e.clock.Now().Add(30 * time.Minute)) {
		t.Errorf("expires %v", plan.Expires)
	}

	// Step two: commit.
	e.clock.add(time.Minute)
	rep, err := e.svc.CommitImport("admin", plan.Token)
	if err != nil {
		t.Fatal(err)
	}
	if rep.People != 41 || rep.Families != 14 || rep.State != StateReady || rep.Rev != rev+1 || rep.Snapshot == "" {
		t.Errorf("result: %+v", rep)
	}
	sameViewModel(t, e.svc.ViewModel(), "small.viewmodel.json")
	e.consistent()
	// The file on disk is the upload with our header: every record after
	// the header is byte for byte what was uploaded.
	_, up := splitRecords(upload)
	_, now := splitRecords([]byte(e.disk(TreeFile)))
	for id, text := range up {
		if id != "HEAD" && now[id] != text {
			t.Errorf("record %s was changed by the import", id)
		}
	}
	if !strings.HasPrefix(now["HEAD"], "0 HEAD\n1 SOUR FAMILYTREE\n2 NAME Családfa\n1 DATE 1 JAN 2026\n1 SUBM @SUBM1@\n1 FILE small.ged\n1 GEDC\n2 VERS 5.5.1\n") {
		t.Errorf("header after the import:\n%s", now["HEAD"])
	}
	// The upload is kept, under a harmless name.
	kept := e.importsOnDisk()
	if len(kept) != 1 || kept[0] != "20261213T120100Z-small.ged" || e.disk("imports/"+kept[0]) != string(upload) {
		t.Errorf("imports/: %v", kept)
	}
	if got := e.svc.Imports(); len(got) != 1 || got[0] != kept[0] {
		t.Errorf("Imports() = %v", got)
	}
	// The token is used up.
	if _, err := e.svc.CommitImport("admin", plan.Token); !errors.Is(err, ErrImportToken) {
		t.Errorf("second commit: %v", err)
	}
	// The administrator is no longer in the tree: the link by _UID says so.
	if _, ok := e.svc.PersonByUID(me.UID); ok {
		t.Errorf("the replaced tree still has the first person")
	}

	// "Undo import" is restoring the snapshot the import reported.
	snap, err := e.svc.ReadSnapshot(rep.Snapshot)
	if err != nil || string(snap) != before {
		t.Fatalf("the forced snapshot is not the tree before the import: %v", err)
	}
	e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	back, err := e.svc.Restore("admin", rep.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if e.disk(TreeFile) != before || back.People != 1 || back.State != StateReady {
		t.Errorf("after undoing the import: %+v", back)
	}
	if id, ok := e.svc.PersonByUID(me.UID); !ok || id != me.Person {
		t.Errorf("the first person is not back")
	}
	kinds := ""
	for _, l := range e.lines() {
		kinds += l.Kind + " "
	}
	if kinds != "start import change restore " {
		t.Errorf("journal: %s", kinds)
	}
	e.consistent()
}

func TestImportIntoAnEmptyTreeAndUndo(t *testing.T) {
	e := newEnv(t)
	rep := e.load("admin", "small.ged", readFixture(t, "small.ged"))
	if rep.State != StateReady || rep.People != 41 {
		t.Fatalf("%+v", rep)
	}
	if _, err := e.svc.Restore("admin", rep.Snapshot); err != nil {
		t.Fatal(err)
	}
	if st := e.svc.Status(); st.State != StateEmpty || st.People != 0 {
		t.Errorf("after undoing the first import: %+v", st)
	}
	// The first-run offer works again.
	if _, err := e.svc.StartWithYourself("admin", named("Ilona", "Szűcs")); err != nil {
		t.Fatal(err)
	}
}

func loopFile() string {
	return ged("0 @I1@ INDI\n1 NAME Apa /Hurok/\n1 FAMS @F1@\n1 FAMC @F2@\n" +
		"0 @I2@ INDI\n1 NAME Fia /Hurok/\n1 FAMC @F1@\n1 FAMS @F2@\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I2@\n0 @F2@ FAM\n1 HUSB @I2@\n1 CHIL @I1@\n")
}

func TestImportRefusals(t *testing.T) {
	e := small(t, func(o *ServiceOptions) {
		o.Limits = gedcom.DefaultLimits()
		o.Limits.MaxBytes = 64 << 10
		o.MaxZipBytes = 256 << 10
		o.MaxMediaBytes = 32 << 10
	})
	before, rev := e.disk(TreeFile), e.svc.Rev()
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("nem igazi kép")...)
	tree := readFixture(t, "small.ged")
	// Compresses to almost nothing: the limit is on what comes out.
	bigPhoto := append([]byte{0xFF, 0xD8, 0xFF}, bytes.Repeat([]byte{0}, 40<<10)...)
	cases := []struct {
		name   string
		data   []byte
		opt    ImportOptions
		code   string
		is     error
		detail string
	}{
		{name: "merge", data: tree, opt: ImportOptions{Merge: true}, code: ImportMerge, is: ErrMergeNotSupported},
		{name: "gedcom 7", data: readCorpus(t, "gedcom7.ged"), code: ImportGedcom7, is: gedcom.ErrGedcom7},
		{name: "not gedcom", data: []byte("Kedves Mária!\nEz nem családfa.\n"), code: ImportNotGedcom, is: gedcom.ErrNotGedcom},
		{name: "empty", data: nil, code: ImportNotGedcom, is: gedcom.ErrNotGedcom},
		{name: "too large", data: bytes.Repeat([]byte("0 HEAD\n1 NOTE xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx\n"), 2000), code: ImportTooLarge},
		{name: "unknown charset", data: []byte("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR IBMPC\n0 @I1@ INDI\n1 NAME Ren\x82 /T\xa2th/\n0 TRLR\n"), code: ImportCharset, is: gedcom.ErrCharset},
		{name: "own ancestor", data: []byte(loopFile()), code: ImportInvalidTree},
		{name: "zip without tree", data: zipOf(t, "media/"+hashOf(jpeg)+".jpg", jpeg), code: ImportZip, detail: "no tree.ged"},
		{name: "zip with state", data: zipOf(t, "tree.ged", tree, "state/accounts.json", []byte("{}")), code: ImportZip, detail: "unexpected entry"},
		{name: "zip escaping", data: zipOf(t, "tree.ged", tree, "../../etc/cron.d/x", []byte("x")), code: ImportZip, detail: "unexpected entry"},
		{name: "zip absolute", data: zipOf(t, "tree.ged", tree, "/media/"+hashOf(jpeg)+".jpg", jpeg), code: ImportZip, detail: "unexpected entry"},
		{name: "zip two trees", data: zipOf(t, "tree.ged", tree, "tree.ged", tree), code: ImportZip},
		{name: "zip broken", data: []byte("PK\x03\x04 ez nem zip"), code: ImportZip},
		{name: "zip gedcom 7", data: zipOf(t, "tree.ged", readCorpus(t, "gedcom7.ged")), code: ImportGedcom7, is: gedcom.ErrGedcom7},
		{name: "zip too large", data: zipOf(t, "tree.ged", tree, "media/"+strings.Repeat("ab", 32)+".jpg", noise(300<<10)), code: ImportTooLarge},
		{name: "zip photo too large", data: zipOf(t, "tree.ged", withPhoto(t, tree, hashOf(bigPhoto)), "media/"+hashOf(bigPhoto)+".jpg", bigPhoto), code: ImportTooLarge, detail: "is larger than"},
		{name: "zip tree too large", data: zipOf(t, "tree.ged", append(tree[:len(tree):len(tree)], bytes.Repeat([]byte("0 @N1@ NOTE x\n"), 8000)...)), code: ImportTooLarge, is: gedcom.ErrLimit},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan, err := e.svc.AnalyzeImport("admin", c.name+".ged", bytes.NewReader(c.data), c.opt)
			var ie *ImportError
			if plan != nil || !errors.As(err, &ie) || !errors.Is(err, ErrImport) {
				t.Fatalf("got plan %v, error %v; want an *ImportError", plan, err)
			}
			if ie.Code != c.code {
				t.Errorf("code %q (%v), want %q", ie.Code, err, c.code)
			}
			if c.is != nil && !errors.Is(err, c.is) {
				t.Errorf("errors.Is(%v, %v) is false", err, c.is)
			}
			if c.detail != "" && !strings.Contains(err.Error(), c.detail) {
				t.Errorf("error %q does not say %q", err, c.detail)
			}
			if c.code == ImportInvalidTree && (len(ie.Problems) == 0 || ie.Problems[0].Code != ProblemCycle) {
				t.Errorf("problems of an unusable tree: %+v", ie.Problems)
			}
			if e.disk(TreeFile) != before || e.svc.Rev() != rev {
				t.Errorf("a refused import changed the tree")
			}
			for _, f := range e.importsOnDisk() {
				if strings.HasPrefix(f, pendingPrefix) {
					t.Errorf("a refused upload was left in imports/: %s", f)
				}
			}
		})
	}
}

// noise returns n bytes that do not compress.
func noise(n int) []byte {
	out := make([]byte, n)
	rand.NewChaCha8([32]byte{1}).Read(out) //nolint:errcheck // never fails
	return out
}

// withPhoto makes the first photo reference of a GEDCOM file point to id.
func withPhoto(t testing.TB, data []byte, id string) []byte {
	t.Helper()
	re := regexp.MustCompile(`(?m)^2 FILE media/[0-9a-f]{64}\.jpg$`)
	loc := re.FindIndex(data)
	if loc == nil {
		t.Fatal("test setup: no photo in the file")
	}
	return []byte(string(data[:loc[0]]) + "2 FILE media/" + id + ".jpg" + string(data[loc[1]:]))
}

// zipOf builds a ZIP archive from name, content pairs.
func zipOf(t testing.TB, pairs ...any) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < len(pairs); i += 2 {
		// As ExportZIP writes them: the tree compressed, photos stored.
		method := zip.Deflate
		if strings.HasPrefix(pairs[i].(string), "media/") {
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: pairs[i].(string), Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(pairs[i+1].([]byte)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImportTokenRules(t *testing.T) {
	e := small(t)
	upload := readFixture(t, "small.ged")
	before := e.disk(TreeFile)
	refused := func(what string, err error) {
		t.Helper()
		var ie *ImportError
		if !errors.As(err, &ie) || ie.Code != ImportToken || !errors.Is(err, ErrImportToken) {
			t.Errorf("%s: %v, want the token refusal", what, err)
		}
		if e.disk(TreeFile) != before {
			t.Fatalf("%s: the tree changed", what)
		}
	}

	_, err := e.svc.CommitImport("admin", "")
	refused("no import waiting", err)

	plan, err := e.analyse("admin", "a.ged", upload)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.CommitImport("admin", strings.Repeat("0", len(plan.Token)))
	refused("wrong token", err)
	_, err = e.svc.CommitImport("másik-admin", plan.Token)
	refused("another account", err)

	// A second analysis replaces the first; its upload is deleted.
	plan2, err := e.analyse("admin", "b.ged", upload)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.CommitImport("admin", plan.Token)
	refused("replaced analysis", err)
	if n := len(e.importsOnDisk()); n != 2 { // the first import of the fixture, one pending
		t.Errorf("%d files in imports/, want 2: %v", n, e.importsOnDisk())
	}

	// Expired.
	e.clock.add(31 * time.Minute)
	_, err = e.svc.CommitImport("admin", plan2.Token)
	refused("expired", err)
	if n := len(e.importsOnDisk()); n != 1 {
		t.Errorf("the expired upload was not deleted: %v", e.importsOnDisk())
	}

	// The tree changed between analysis and confirmation.
	plan3, err := e.analyse("admin", "c.ged", upload)
	if err != nil {
		t.Fatal(err)
	}
	e.apply("anna", edit("I28", Facts{BirthPlace: Str("Győr")}))
	before = e.disk(TreeFile)
	if _, err := e.svc.CommitImport("admin", plan3.Token); !errors.Is(err, ErrStale) {
		t.Errorf("commit after the tree changed: %v, want ErrStale", err)
	}
	if e.disk(TreeFile) != before {
		t.Errorf("the stale import changed the tree")
	}

	// Cancelled.
	plan4, _ := e.analyse("admin", "d.ged", upload)
	// Only by the administrator it was analysed for, and only a token that
	// waits: anything else is refused like a confirmation and drops nothing.
	refused("cancel by another administrator", e.svc.CancelImport("other-admin", plan4.Token))
	refused("cancel of an unknown token", e.svc.CancelImport("admin", strings.Repeat("0", 32)))
	if err := e.svc.CancelImport("admin", plan4.Token); err != nil {
		t.Fatalf("cancel by the administrator: %v", err)
	}
	refused("cancel twice", e.svc.CancelImport("admin", plan4.Token))
	_, err = e.svc.CommitImport("admin", plan4.Token)
	refused("cancelled", err)

	// Left over by a run that ended: deleted at the next start.
	if _, err := e.analyse("admin", "e.ged", upload); err != nil {
		t.Fatal(err)
	}
	e.st.Close() // the process dies with an upload waiting
	e = openEnv(t, e.dir, e.clock, e.sopt)
	if n := len(e.importsOnDisk()); n != 1 {
		t.Errorf("uploads left after a restart: %v", e.importsOnDisk())
	}
}

func TestImportListsItsRepairs(t *testing.T) {
	e := newEnv(t)
	// CRLF, no trailer, nobody has a _UID, a link written on one side only
	// and a pointer to a family that is not there.
	damaged := strings.ReplaceAll("0 HEAD\n1 SOUR REGI\n2 VERS 3.1\n1 GEDC\n2 VERS 5.5\n1 CHAR UTF-8\n"+
		"0 @I1@ INDI\n1 NAME Rezső /Lakatos/\n1 SEX M\n1 FAMS @F1@\n1 FAMS @F9@\n"+
		"0 @I2@ INDI\n1 NAME Dezső /Lakatos/\n"+
		"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I2@\n", "\n", "\r\n")
	plan, err := e.analyse("admin", "régi.ged", []byte(damaged))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, r := range plan.Repairs {
		if r.Detail == "" || (r.Stage != "file" && r.Stage != "tree") {
			t.Errorf("repair without a sentence or stage: %+v", r)
		}
		got[r.Stage+":"+r.Code] = r.Count
	}
	want := map[string]int{
		"file:" + string(gedcom.RepairLineEndings):    0, // counted by the gedcom package
		"file:" + string(gedcom.RepairMissingTrailer): 1,
		"tree:" + RepairDanglingRemoved:               1,
		"tree:" + RepairLinkCompleted:                 1,
		"tree:" + RepairUIDAdded:                      2,
	}
	for key, n := range want {
		if c, ok := got[key]; !ok || (n > 0 && c != n) {
			t.Errorf("repair %s: count %d (listed: %v), want %d", key, c, ok, n)
		}
	}
	if plan.Source.System != "REGI" || plan.Source.Version != "3.1" || plan.Source.Gedcom != "5.5" {
		t.Errorf("source: %+v", plan.Source)
	}
	if _, err := e.svc.CommitImport("admin", plan.Token); err != nil {
		t.Fatal(err)
	}
	file := e.disk(TreeFile)
	if strings.Contains(file, "\r") || !strings.HasSuffix(file, "0 TRLR\n") || strings.Contains(file, "@F9@") {
		t.Errorf("the imported file was not repaired:\n%s", file)
	}
	if strings.Count(file, "1 _UID ") != 2 || !strings.Contains(file, "1 FAMC @F1@") || !strings.Contains(file, "2 VERS 5.5.1\n") {
		t.Errorf("the imported file lacks a _UID, the completed link or our header:\n%s", file)
	}
	if errs := strictCheck([]byte(file)); len(errs) > 0 {
		t.Errorf("not strict GEDCOM after the import: %v", errs)
	}
	if st := e.svc.Status(); st.State != StateReady || len(st.Problems) != 0 {
		t.Errorf("status: %+v", st)
	}
	// The original, damage and all, is what imports/ keeps.
	if kept := e.importsOnDisk(); len(kept) != 1 || e.disk("imports/"+kept[0]) != damaged || !strings.HasSuffix(kept[0], "-r-gi.ged") {
		t.Errorf("imports/: %v", kept)
	}
}

// The same family in every character set an import accepts gives the same tree.
func TestImportCharacterSets(t *testing.T) {
	var want string
	for _, name := range []string{"enc-utf8.ged", "enc-utf8-bom.ged", "enc-utf16le.ged", "enc-utf16be.ged", "enc-ansel.ged", "enc-cp1250.ged", "enc-cp1252.ged"} {
		e := newEnv(t)
		plan, err := e.analyse("admin", name, readCorpus(t, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := e.svc.CommitImport("admin", plan.Token); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		vm := e.svc.ViewModel()
		for i := range vm.Persons {
			vm.Persons[i].UID = "" // given at import, different every time
		}
		got := vmJSON(t, vm)
		if !strings.Contains(got, `"given":"Győző","surname":"Szűcs"`) && name != "enc-cp1252.ged" {
			t.Errorf("%s: Szűcs Győző did not survive: %s", name, got[:200])
		}
		if name == "enc-utf8.ged" {
			want = got
			continue
		}
		if name != "enc-cp1252.ged" && got != want {
			t.Errorf("%s gives another tree than enc-utf8.ged", name)
		}
		converted := name == "enc-utf8.ged"
		for _, r := range plan.Repairs {
			if r.Code == string(gedcom.RepairCharset) || r.Code == string(gedcom.RepairBOM) {
				converted = true
			}
		}
		if !converted {
			t.Errorf("%s: the conversion is not among the repairs: %+v", name, plan.Repairs)
		}
	}
}

// FILE paths from an imported file are never opened: only a bare photo id
// counts, whatever folder the file claims.
func TestImportedFilePathsAreNeverOpened(t *testing.T) {
	e := newEnv(t)
	secret := "ez-a-titok-nem-kerulhet-ki"
	if err := e.st.WriteFile("state/accounts.json", []byte(`{"secret":"`+secret+`"}`)); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("ab", 32)
	file := ged("0 @I1@ INDI\n1 NAME Elek /Teszt/\n1 OBJE\n2 FILE /etc/passwd\n3 FORM jpg\n" +
		"0 @I2@ INDI\n1 NAME Ottó /Teszt/\n1 OBJE\n2 FILE ../state/accounts.json\n3 FORM jpg\n" +
		"0 @I3@ INDI\n1 NAME Ubul /Teszt/\n1 OBJE\n2 FILE media/../state/accounts.json\n3 FORM jpg\n" +
		"0 @I4@ INDI\n1 NAME Ödön /Teszt/\n1 OBJE\n2 FILE C:\\Képek\\" + id + ".JPG\n3 FORM jpg\n" +
		"0 @I5@ INDI\n1 NAME Ábel /Teszt/\n1 OBJE\n2 FILE https://example.hu/kep.jpg\n3 FORM jpg\n")
	plan, err := e.analyse("admin", "utak.ged", []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Photos.Referenced != 1 || plan.Photos.Missing != 1 {
		t.Errorf("photos: %+v, want one reference (the bare id), missing", plan.Photos)
	}
	if _, err := e.svc.CommitImport("admin", plan.Token); err != nil {
		t.Fatal(err)
	}
	vm := e.svc.ViewModel()
	for _, p := range vm.Persons {
		switch {
		case p.ID == "I4":
			if p.Photo == nil || *p.Photo != id {
				t.Errorf("I4: photo %v, want the id from the file name", p.Photo)
			}
		case p.Photo != nil:
			t.Errorf("%s got a photo from a path: %s", p.ID, *p.Photo)
		}
	}
	// The lines themselves are kept as they came.
	for _, line := range []string{"2 FILE /etc/passwd\n", "2 FILE ../state/accounts.json\n", "2 FILE media/../state/accounts.json\n"} {
		if !strings.Contains(e.disk(TreeFile), line) {
			t.Errorf("the imported line %q was not kept", line)
		}
	}
	var buf bytes.Buffer
	info, err := e.svc.ExportZIP(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if info.Photos != 0 || len(info.Missing) != 1 || info.Missing[0] != id {
		t.Errorf("export: %+v", info)
	}
	names, contents := unzip(t, buf.Bytes())
	if len(names) != 1 || names[0] != "tree.ged" {
		t.Errorf("entries of the export: %v", names)
	}
	for name, content := range contents {
		if name != "tree.ged" && bytes.Contains(content, []byte(secret)) {
			t.Errorf("%s holds the content of state/accounts.json", name)
		}
	}
	if bytes.Contains(buf.Bytes(), []byte(secret)) {
		t.Errorf("the archive holds the content of state/accounts.json")
	}
}

func unzip(t testing.TB, data []byte) (names []string, contents map[string][]byte) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	contents = map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, f.Name)
		contents[f.Name] = b
	}
	return names, contents
}

func TestTheLastFiveImportsAreKept(t *testing.T) {
	e := newEnv(t)
	upload := readFixture(t, "small.ged")
	for i := range 7 {
		e.clock.add(time.Hour)
		e.load("admin", "family-"+strconv.Itoa(i)+".ged", upload)
	}
	got := e.svc.Imports()
	want := []string{
		"20261213T190000Z-family-6.ged", "20261213T180000Z-family-5.ged", "20261213T170000Z-family-4.ged",
		"20261213T160000Z-family-3.ged", "20261213T150000Z-family-2.ged",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("imports kept: %v\nwant %v", got, want)
	}
	if on := e.importsOnDisk(); len(on) != 5 {
		t.Errorf("imports/ holds %v", on)
	}
}

// When imports/ is full, the oldest kept files make room for an upload.
func TestImportMakesRoom(t *testing.T) {
	upload := readFixture(t, "small.ged")
	size := int64(len(upload))
	c := &clock{t: testNow()}
	sopt := store.Options{MinFree: -1, Caps: map[string]int64{store.DirImports: 4*size + 100}}
	e := openEnv(t, filepath.Join(t.TempDir(), "data"), c, sopt, func(o *ServiceOptions) {
		o.Limits = gedcom.DefaultLimits()
		o.Limits.MaxBytes = int(size) + 50
	})
	for i := range 6 {
		c.add(time.Hour)
		e.load("admin", "f"+strconv.Itoa(i)+".ged", upload)
	}
	if got := e.svc.Imports(); len(got) != 4 || !strings.HasSuffix(got[0], "-f5.ged") {
		t.Errorf("imports kept under a tight cap: %v", got)
	}
}

// renumber gives every person and family another xref and turns the order
// of the records around, as another genealogy program may on export.
func renumber(t testing.TB, data []byte) []byte {
	t.Helper()
	order, by := splitRecords(data)
	var b strings.Builder
	b.WriteString(by["HEAD"])
	for i := len(order) - 1; i >= 0; i-- {
		if order[i] != "HEAD" && order[i] != "TRLR" {
			b.WriteString(by[order[i]])
		}
	}
	b.WriteString(by["TRLR"])
	re := regexp.MustCompile(`@([IF])([0-9]+)@`)
	return []byte(re.ReplaceAllStringFunc(b.String(), func(m string) string {
		sub := re.FindStringSubmatch(m)
		n, _ := strconv.Atoi(sub[2])
		if sub[1] == "I" {
			return "@P" + strconv.Itoa(7000-n) + "@"
		}
		return "@U" + strconv.Itoa(300+2*n) + "@"
	}))
}

func dump(e *env) string {
	var out string
	e.svc.View(func(tr *Tree, _ int64) { out = string(tr.CanonicalDump()) })
	return out
}

// mediaOnDisk returns id -> SHA-256 of the content for every file in media/.
func (e *env) mediaOnDisk() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(filepath.Join(e.dir, store.DirMedia))
	if err != nil {
		e.t.Fatal(err)
	}
	for _, en := range entries {
		out[strings.TrimSuffix(en.Name(), ".jpg")] = hashOf([]byte(e.disk("media/" + en.Name())))
	}
	return out
}

// Export ZIP -> import -> identical canonical dump (records by _UID) and
// identical media hashes.
func TestExportZipImportRoundTrip(t *testing.T) {
	a := small(t)
	// Some life in the tree first: a new person with a photo of her own, an
	// edit, a deletion (its photo goes to the trash and must stay out).
	photo := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("egy tizenharmadik kép")...)
	pid := hashOf(photo)
	if err := a.st.WriteFile(mediaFile(pid), photo); err != nil {
		t.Fatal(err)
	}
	child := a.apply("anna", addChildOf("I28", Facts{Given: Str("Zsófia"), Surname: Str("Kovács"), Sex: Str(SexFemale), Note: Str("Első sor.\nMásodik sor: kukac@example.hu")}))
	a.apply("anna", func(tr *Tree) (ChangeSet, error) { return tr.AddPhoto(child.Change.Person, pid) })
	a.apply("béla", edit("I27", Facts{MarriedName: Str("Kovácsné Szentgyörgyvölgyi Ilona")}))
	gone, _ := a.svc.Person("I1")
	a.apply("béla", deletePerson("I1"))
	if err := a.st.WriteFile("state/accounts.json", []byte(`{"token":"szigoruan-titkos"}`)); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	info, err := a.svc.ExportZIP(&buf)
	if err != nil {
		t.Fatal(err)
	}
	wantPhotos := 12 - len(gone.Photos) + 1
	if info.Photos != wantPhotos || len(info.Missing) != 0 || info.Rev != a.svc.Rev() {
		t.Errorf("export info: %+v, want %d photos", info, wantPhotos)
	}
	names, contents := unzip(t, buf.Bytes())
	if names[0] != "tree.ged" || string(contents["tree.ged"]) != a.disk(TreeFile) {
		t.Errorf("the first entry is not tree.ged as stored")
	}
	entry := regexp.MustCompile(`^(tree\.ged|media/[0-9a-f]{64}\.jpg)$`)
	for _, n := range names {
		if !entry.MatchString(n) {
			t.Errorf("unexpected entry %q in the export", n)
		}
	}
	if len(names) != 1+wantPhotos || bytes.Contains(buf.Bytes(), []byte("szigoruan-titkos")) {
		t.Errorf("the export has %d entries (want %d) or holds state/", len(names), 1+wantPhotos)
	}

	// Into a new, empty data folder.
	b := newEnv(t)
	plan, err := b.analyse("admin", "csaladfa-export.zip", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Format != "zip" || plan.Photos.Referenced != wantPhotos || plan.Photos.InFile != wantPhotos || plan.Photos.Stored != 0 || plan.Photos.Missing != 0 {
		t.Errorf("plan of the ZIP: %+v", plan)
	}
	if len(plan.Repairs) != 0 {
		t.Errorf("our own export needs repairs: %+v", plan.Repairs)
	}
	if len(b.mediaOnDisk()) != 0 {
		t.Errorf("the analysis stored photos")
	}
	if _, err := b.svc.CommitImport("admin", plan.Token); err != nil {
		t.Fatal(err)
	}
	if da, db := dump(a), dump(b); da != db {
		t.Errorf("the canonical dumps differ:\n%s", firstDiff(da, db))
	}
	if b.disk(TreeFile) != a.disk(TreeFile) {
		t.Errorf("tree.ged differs after the round trip")
	}
	// Media: exactly the photos the tree refers to, each with the content
	// its name promises, the same as at the source.
	am, bm := a.mediaOnDisk(), b.mediaOnDisk()
	if len(bm) != wantPhotos {
		t.Errorf("%d photos after the import, want %d", len(bm), wantPhotos)
	}
	for id, sum := range bm {
		if sum != id || am[id] != sum {
			t.Errorf("photo %s: content hash %s here, %s at the source", id, sum, am[id])
		}
	}
	if _, ok := bm[pid]; !ok {
		t.Errorf("the new photo did not travel")
	}
	// Of a ZIP only the tree is kept in imports/.
	if kept := b.importsOnDisk(); len(kept) != 1 || b.disk("imports/"+kept[0]) != a.disk(TreeFile) {
		t.Errorf("imports/ after a ZIP import: %v", kept)
	}
	b.consistent()

	// Once more into the same folder: the photos are there already.
	plan, err = b.analyse("admin", "megint.zip", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Photos.Stored != wantPhotos || plan.Photos.Missing != 0 {
		t.Errorf("second import: %+v", plan.Photos)
	}

	// A ZIP whose photo is not what its name says is not our export.
	bad := zipOf(t, "tree.ged", contents["tree.ged"], "media/"+pid+".jpg", append([]byte{0xFF, 0xD8, 0xFF}, []byte("más")...))
	c := newEnv(t)
	if _, err := c.analyse("admin", "hamis.zip", bad); !errors.Is(err, ErrImport) || !strings.Contains(err.Error(), "does not have the content") {
		t.Errorf("a photo with the wrong content: %v", err)
	}
	notJPEG := []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")
	swapped := bytes.ReplaceAll(contents["tree.ged"], []byte(pid), []byte(hashOf(notJPEG)))
	if _, err := c.analyse("admin", "svg.zip", zipOf(t, "tree.ged", swapped, "media/"+hashOf(notJPEG)+".jpg", notJPEG)); !errors.Is(err, ErrImport) || !strings.Contains(err.Error(), "not a JPEG") {
		t.Errorf("a photo that is not a JPEG: %v", err)
	}
	// The hook for the media pipeline can refuse a photo too.
	d := newEnv(t, func(o *ServiceOptions) {
		o.CheckMedia = func(id string, content io.Reader) error {
			got, err := io.ReadAll(content)
			if err != nil || hashOf(got) != id {
				return errors.New("CheckMedia was not given the photo's content")
			}
			if id == pid {
				return errors.New("nem dekódolható")
			}
			return nil
		}
	})
	if _, err := d.analyse("admin", "x.zip", buf.Bytes()); !errors.Is(err, ErrImport) || !strings.Contains(err.Error(), "nem dekódolható") {
		t.Errorf("CheckMedia refusal: %v", err)
	}
}

// Account links are by _UID and survive an import of the same tree with
// other xrefs in another order.
func TestAccountLinksSurviveRenumberedXrefs(t *testing.T) {
	a := small(t)
	home, _ := a.svc.Person("I28")
	exported, _, err := a.svc.Export()
	if err != nil {
		t.Fatal(err)
	}
	other := renumber(t, exported)
	if bytes.Contains(other, []byte("@I28@")) || !bytes.Contains(other, []byte("@P6972@")) {
		t.Fatal("test setup: the file was not renumbered")
	}

	b := newEnv(t)
	b.load("admin", "gramps-export.ged", other)
	id, ok := b.svc.PersonByUID(home.UID)
	if !ok || id != "P6972" {
		t.Fatalf("PersonByUID after renumbering: %q, %v", id, ok)
	}
	got, _ := b.svc.Person(id)
	if got.Given != home.Given || got.Surname != home.Surname || got.Birth != home.Birth || got.Note != home.Note ||
		!reflect.DeepEqual(got.Photos, home.Photos) || len(got.Fams) != len(home.Fams) || len(got.Famc) != len(home.Famc) {
		t.Errorf("the person behind the _UID changed:\n got %+v\nwant %+v", got, home)
	}
	if da, db := dump(a), dump(b); da != db {
		t.Errorf("the canonical dumps differ after renumbering:\n%s", firstDiff(da, db))
	}
	// New people in the renumbered tree get numbers nobody had.
	res := b.apply("anna", addChildOf(id, named("Új", "Gyermek")))
	if b.disk(TreeFile) == "" || !strings.HasPrefix(res.Change.Person, "I") {
		t.Errorf("new person %q", res.Change.Person)
	}
	// And importing over a tree keeps the counters of the old one: a
	// restore of the old tree must not meet a reused number.
	a.load("admin", "gramps-export.ged", other)
	n := a.apply("anna", addChildOf("P6972", named("Még", "Egy"))).Change.Person
	if n != "I42" {
		t.Errorf("first new person after the import is %s, want I42 (I1-I41 belonged to the old tree)", n)
	}
}

func TestCanonicalDump(t *testing.T) {
	base := loadFixture(t, "small")
	want := string(base.CanonicalDump())
	if strings.Contains(want, "@I28@") || strings.Contains(want, "@F1@") || strings.Contains(want, "0 HEAD") || strings.Contains(want, "SUBM") {
		t.Errorf("the dump holds xrefs or the header")
	}
	if n := strings.Count(want, "\n0 @uid:"); n != 40 || !strings.HasPrefix(want, "0 @uid:") {
		t.Errorf("%d people after the first in the dump, want 40", n)
	}
	// Renumbered and reordered: the same dump.
	doc, err := gedcom.Parse(renumber(t, readFixture(t, "small.ged")))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(Load(doc, testOptions()).CanonicalDump()); got != want {
		t.Errorf("renumbering changed the dump:\n%s", firstDiff(want, got))
	}
	// Any real difference shows: a name, a link, the order of children, a
	// note record's text.
	changes := map[string]func(tr *Tree) (ChangeSet, error){
		"a name":          edit("I28", Facts{Given: Str("Másik")}),
		"a removed link":  func(tr *Tree) (ChangeSet, error) { return tr.RemoveFromFamily(tr.people["I28"].famc[0], "I28") },
		"a new person":    func(tr *Tree) (ChangeSet, error) { return tr.AddPerson(named("Új", "Ember")) },
		"a marriage date": func(tr *Tree) (ChangeSet, error) { return tr.SetMarriage("F1", true, Date{Y: 1901}) },
	}
	names := make([]string, 0, len(changes))
	for name := range changes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		tr := loadFixture(t, "small")
		if _, err := changes[name](tr); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(tr.CanonicalDump()) == want {
			t.Errorf("%s does not show in the dump", name)
		}
	}
	// The order of the children of a family is content.
	swapped := swapLines(t, readFixture(t, "small.ged"), "1 CHIL @I3@\n", "1 CHIL @I4@\n")
	doc, err = gedcom.Parse(swapped)
	if err != nil {
		t.Fatal(err)
	}
	if string(Load(doc, testOptions()).CanonicalDump()) == want {
		t.Errorf("swapping two children does not show in the dump")
	}
}

func swapLines(t testing.TB, data []byte, a, b string) []byte {
	t.Helper()
	s := string(data)
	if !strings.Contains(s, a+b) {
		t.Fatalf("test setup: %q is not followed by %q in the fixture", a, b)
	}
	return []byte(strings.Replace(s, a+b, b+a, 1))
}
