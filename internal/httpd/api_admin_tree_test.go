package httpd

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"familytree/internal/auth"
	"familytree/internal/backup"
	"familytree/internal/media/mediatest"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// The administrators' tree functions through HTTP: import (every corpus
// dialect and our own ZIP export), its refusals and its undo, export (also
// while the tree changes), history and revert, snapshots, the repair of a
// tree that needs an administrator, the trash, the storage meter, the
// status. People are invented.

const corpusDir = "../../testdata/gedcom/"

// importFile sends a file to the import route as the page does.
func (c *client) importFile(data []byte, contentType string, opts ...reqOpt) *reply {
	c.e.t.Helper()
	return c.call(http.MethodPost, "/api/admin/import", data, append([]reqOpt{header("Content-Type", contentType)}, opts...)...)
}

// importAndConfirm analyses and carries out an import and returns both
// answers.
func (c *client) importAndConfirm(data []byte, contentType string) (importPlanJSON, replacedJSON) {
	c.e.t.Helper()
	var plan importPlanJSON
	c.importFile(data, contentType).ok().into(&plan)
	var rep replacedJSON
	c.post("/api/admin/import/confirm", map[string]any{"token": plan.Token}).ok().into(&rep)
	return plan, rep
}

// treeFile is tree.ged as the tree service exports it.
func (e *apiEnv) treeFile() string {
	e.t.Helper()
	data, _, err := e.tree.Export()
	if err != nil {
		e.t.Fatal(err)
	}
	return string(data)
}

func (e *apiEnv) canonical() string {
	var out string
	e.tree.View(func(t *tree.Tree, _ int64) { out = string(t.CanonicalDump()) })
	return out
}

// Every file of the corpus goes in through the import route, each is taken
// back by restoring the snapshot the import named ("undo import"), and the
// tree is then the empty tree it was, byte for byte.
func TestImportEveryCorpusFileAndUndoIt(t *testing.T) {
	e := newAPIEnv(t, envOptions{})
	admin := e.firstAdmin()
	empty := e.treeFile()
	files, err := filepath.Glob(corpusDir + "*.ged")
	if err != nil || len(files) < 30 {
		t.Fatalf("corpus: %d files, %v", len(files), err)
	}
	charsets := map[string]string{
		"enc-cp1250.ged": "Windows-1250", "enc-ansel.ged": "ANSEL", "enc-utf16be.ged": "UTF-16BE",
		"enc-utf8.ged": "UTF-8", "gramps.ged": "UTF-8", "enc-cp1252.ged": "Windows-1252",
	}
	imported := 0
	for _, f := range files {
		name := filepath.Base(f)
		if strings.HasSuffix(name, ".want.ged") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// (The confirmation and the restore count against the edit budget.)
		e.clock.Add(5 * time.Second)
		r := admin.importFile(raw, "application/x-gedcom")
		if name == "gedcom7.ged" {
			r.refused(http.StatusUnprocessableEntity, "import-gedcom7")
			continue
		}
		var plan importPlanJSON
		r.ok().into(&plan)
		if strings.Contains(r.raw, `"detail"`) || strings.Contains(r.raw, `"fileName"`) {
			t.Errorf("%s: the summary carries prose or a file name: %.300s", name, r.raw)
		}
		if want, ok := charsets[name]; ok && plan.Charset != want {
			t.Errorf("%s: charset %q, want %q", name, plan.Charset, want)
		}
		if plan.Format != "gedcom" || plan.Replaces.People != 0 || len(plan.Token) != 32 {
			t.Errorf("%s: plan %+v", name, plan)
		}
		var rep replacedJSON
		admin.post("/api/admin/import/confirm", map[string]any{"token": plan.Token}).ok().into(&rep)
		if rep.People != plan.People || rep.Families != plan.Families || rep.Snapshot == "" || rep.Rev != e.rev() {
			t.Errorf("%s: import answer %+v, plan %d people %d families", name, rep, plan.People, plan.Families)
		}
		var vm struct {
			Persons []json.RawMessage `json:"persons"`
		}
		admin.get("/api/tree").ok().into(&vm)
		if len(vm.Persons) != plan.People {
			t.Errorf("%s: the tree has %d people, the plan said %d", name, len(vm.Persons), plan.People)
		}
		var me meJSON
		admin.get("/api/me").ok().into(&me)
		if plan.People > 0 && me.Tree.State != "ready" {
			t.Errorf("%s: tree state %q after the import", name, me.Tree.State)
		}
		// Undo import.
		var back replacedJSON
		admin.post("/api/admin/snapshots/restore", map[string]any{"snapshot": rep.Snapshot}).ok().into(&back)
		if got := e.treeFile(); got != empty || back.State != "empty" || back.People != 0 {
			t.Errorf("%s: after undo import: state %s, %d people, file differs: %v", name, back.State, back.People, got != empty)
		}
		imported++
	}
	if imported < 29 {
		t.Errorf("only %d files imported", imported)
	}
	if !e.audited(auditEventImport, auth.OutcomeOK) || !e.audited(auditEventRestore, auth.OutcomeOK) {
		t.Errorf("import and restore are not in the audit log")
	}
	// Nothing of the files' content reaches the log.
	if logs := e.logs.String(); strings.Contains(logs, "Kovács") || strings.Contains(logs, "Nagy") {
		t.Errorf("a name from an imported file is in the log")
	}
}

// Over a tree with people: the summary says what is replaced, an account
// stays linked to its person through _UID, and a tree that changed between
// the analysis and the confirmation is not replaced.
func TestImportReplacesTheTree(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	admin.post("/api/admin/accounts/"+admin.account, map[string]any{"person": homePerson}).ok()
	before := e.treeFile()
	people, families := e.tree.Status().People, e.tree.Status().Families

	// The same tree again, as a GEDCOM file with other xrefs.
	renumbered := strings.NewReplacer("@I", "@P", "@F", "@U").Replace(before)
	var plan importPlanJSON
	admin.importFile([]byte(renumbered), "application/x-gedcom").ok().into(&plan)
	if plan.Replaces.People != people || plan.Replaces.Families != families || plan.Replaces.Rev != e.rev() {
		t.Errorf("replaces: %+v", plan.Replaces)
	}
	// Somebody edits in between: the confirmation is refused.
	admin.post("/api/people/"+homePerson, map[string]any{"rev": e.rev(), "facts": map[string]any{"note": "Közben."}}).ok()
	admin.post("/api/admin/import/confirm", map[string]any{"token": plan.Token}).refused(http.StatusConflict, CodeStaleRevision)
	// Again, now without interference.
	admin.importFile([]byte(renumbered), "application/x-gedcom").ok().into(&plan)
	var rep replacedJSON
	admin.post("/api/admin/import/confirm", map[string]any{"token": plan.Token}).ok().into(&rep)
	var me meJSON
	admin.get("/api/me").ok().into(&me)
	if me.Person == nil || !strings.HasPrefix(*me.Person, "P") {
		t.Errorf("the account's person after an import with other xrefs: %v", me.Person)
	}
	// The token is used up.
	admin.post("/api/admin/import/confirm", map[string]any{"token": plan.Token}).refused(http.StatusConflict, "import-token")
	// Undo import brings the tree with the edit back.
	admin.post("/api/admin/snapshots/restore", map[string]any{"snapshot": rep.Snapshot}).ok()
	if p, _ := e.tree.Person(homePerson); p.Note != "Közben." {
		t.Errorf("after undo import the edit is gone: %+v", p.Note)
	}
	// Cancel drops a waiting import.
	admin.importFile([]byte(renumbered), "application/x-gedcom").ok().into(&plan)
	admin.post("/api/admin/import/confirm", map[string]any{"token": plan.Token, "cancel": true}).ok()
	admin.post("/api/admin/import/confirm", map[string]any{"token": plan.Token}).refused(http.StatusConflict, "import-token")
}

// zipOf builds a ZIP archive with the given entries (name -> content),
// photos stored uncompressed like an export.
func zipOf(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		method := zip.Deflate
		if strings.HasPrefix(n, "media/") {
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(entries[n]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImportRefusals(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	before := e.treeFile()
	kept, _ := e.store.List(store.DirImports)
	gedcom7, err := os.ReadFile(corpusDir + "gedcom7.ged")
	if err != nil {
		t.Fatal(err)
	}
	cycle := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Béla /Kovács/\n1 FAMS @F1@\n1 FAMC @F1@\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I1@\n0 TRLR\n"
	for _, c := range []struct {
		name   string
		body   []byte
		ctype  string
		status int
		code   string
	}{
		{"GEDCOM 7", gedcom7, "application/x-gedcom", 422, "import-gedcom7"},
		{"not GEDCOM", []byte("Ez csak egy levél, nem családfa.\n"), "application/x-gedcom", 422, "import-not-gedcom"},
		{"a DOS code page", []byte("0 HEAD\n1 CHAR IBMPC\n1 GEDC\n2 VERS 5.5.1\n0 @I1@ INDI\n1 NAME Kov\x86cs /B\x82la/\n0 TRLR\n"), "application/x-gedcom", 422, "import-charset"},
		{"an ancestor loop", []byte(cycle), "application/x-gedcom", 422, "import-invalid-tree"},
		{"a ZIP with a foreign entry", zipOf(t, map[string][]byte{"tree.ged": []byte(smallGedcom), "jegyzet.txt": []byte("x")}), "application/zip", 422, "import-zip"},
		{"a ZIP without tree.ged", zipOf(t, map[string][]byte{"media/" + strings.Repeat("a", 64) + ".jpg": {0xFF, 0xD8, 0xFF}}), "application/zip", 422, "import-zip"},
		{"a ZIP with a photo that is not its name", zipOf(t, map[string][]byte{
			"tree.ged": []byte(strings.Replace(smallGedcom, "1 SEX F\n", "1 SEX F\n1 OBJE\n2 FILE media/"+strings.Repeat("b", 64)+".jpg\n3 FORM jpg\n", 1)),
			"media/" + strings.Repeat("b", 64) + ".jpg": mediatest.JPEG(mediatest.Quadrants(8, 8)),
		}), "application/zip", 422, "import-zip"},
		{"empty", []byte{}, "application/x-gedcom", 422, "import-not-gedcom"},
	} {
		e.clock.Add(time.Second)
		r := admin.importFile(c.body, c.ctype).refused(c.status, c.code)
		if c.code == "import-invalid-tree" {
			_, fields := r.errCode()
			if probs, _ := fields["problems"].([]any); len(probs) == 0 || !strings.Contains(r.raw, `"I1"`) || strings.Contains(r.raw, "Kovács") {
				t.Errorf("%s: %s", c.name, r.raw)
			}
		}
	}
	// Too large, announced: refused before it is read.
	r := admin.importFile([]byte(smallGedcom), "application/zip", func(r *http.Request) { r.ContentLength = 40 << 20 })
	r.refused(http.StatusRequestEntityTooLarge, "import-too-large")
	if _, f := r.errCode(); f["maxZip"] != float64(32<<20) || f["maxGedcom"] != float64(20<<20) {
		t.Errorf("too large: %s", r.raw)
	}
	// Not announced: the tree stops reading at its limit.
	big := append([]byte(smallGedcom), bytes.Repeat([]byte("1 NOTE "+strings.Repeat("x", 200)+"\n"), (21<<20)/208)...)
	admin.importFile(big, "application/x-gedcom", func(r *http.Request) { r.ContentLength = -1 }).refused(http.StatusRequestEntityTooLarge, "import-too-large")
	// Labels other than the two types, a query, a token of nothing.
	admin.importFile([]byte(smallGedcom), "text/plain").refused(http.StatusUnsupportedMediaType, CodeUnsupportedMediaType)
	admin.importFile([]byte(smallGedcom), "application/octet-stream").refused(http.StatusUnsupportedMediaType, CodeUnsupportedMediaType)
	admin.call(http.MethodPost, "/api/admin/import?name=csalad.ged", []byte(smallGedcom), header("Content-Type", "application/x-gedcom")).
		refused(http.StatusBadRequest, CodeInvalidInput)
	admin.post("/api/admin/import/confirm", map[string]any{"token": strings.Repeat("0", 32)}).refused(http.StatusConflict, "import-token")
	admin.post("/api/admin/import/confirm", map[string]any{"token": "../tree.ged"}).refused(http.StatusBadRequest, CodeInvalidInput)
	// One analysis at a time.
	e.srv.importing.Lock()
	admin.importFile([]byte(smallGedcom), "application/x-gedcom").refused(http.StatusTooManyRequests, CodeImportBusy)
	e.srv.importing.Unlock()
	// Another administrator cannot confirm somebody else's import.
	other := e.member(admin, "Kiss Ágnes", auth.RoleAdmin, uaPixel)
	other.post("/api/admin/stepup/password", map[string]string{"new": otherPassword}).ok()
	var plan importPlanJSON
	admin.importFile([]byte(smallGedcom), "application/x-gedcom").ok().into(&plan)
	other.post("/api/admin/import/confirm", map[string]any{"token": plan.Token}).refused(http.StatusConflict, "import-token")

	if e.treeFile() != before {
		t.Errorf("a refused import changed the tree")
	}
	// imports/ holds what it held, and the one upload that waits for its
	// confirmation.
	entries, _ := e.store.List(store.DirImports)
	pending := 0
	var names []string
	for _, en := range entries {
		if strings.HasPrefix(en.Name, "pending-") {
			pending++
			continue
		}
		names = append(names, en.Name)
	}
	var keptNames []string
	for _, en := range kept {
		keptNames = append(keptNames, en.Name)
	}
	if pending != 1 || !reflect.DeepEqual(names, keptNames) {
		t.Errorf("imports/ after refusals: %d pending, %v (before %v)", pending, names, keptNames)
	}
}

// readZip opens an exported archive: tree.ged and the photos by id.
func readZip(t *testing.T, data []byte) (ged string, photos map[string][]byte) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("the export is not a ZIP: %v", err)
	}
	photos = map[string][]byte{}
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
		switch {
		case f.Name == tree.TreeFile:
			ged = string(b)
		case strings.HasPrefix(f.Name, "media/") && strings.HasSuffix(f.Name, ".jpg"):
			photos[strings.TrimSuffix(strings.TrimPrefix(f.Name, "media/"), ".jpg")] = b
		default:
			t.Errorf("the export has %s", f.Name)
		}
	}
	return ged, photos
}

// Export ZIP through HTTP, import it on another site through HTTP: the same
// tree (by _UID) and the same photos, byte for byte.
func TestExportZipImportElsewhere(t *testing.T) {
	a := newAPIEnv(t, envOptions{fixture: "small"})
	admin := a.firstAdmin()
	var up uploadJSON
	admin.upload("/api/media/upload?person="+homePerson, mediatest.PNG(mediatest.Quadrants(120, 80)), "image/png").ok().into(&up)
	admin.upload("/api/media/upload?person=I27", mediatest.PNG(mediatest.Quadrants(60, 90)), "image/png").ok()

	r := admin.get("/api/admin/export?format=zip").ok()
	if ct := r.header.Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type %q", ct)
	}
	if cd := r.header.Get("Content-Disposition"); cd != `attachment; filename="csaladfa-2026-12-13.zip"` {
		t.Errorf("Content-Disposition %q", cd)
	}
	if r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control %q", r.header.Get("Cache-Control"))
	}
	ged, photos := readZip(t, []byte(r.raw))
	if ged != a.treeFile() || len(photos) != 2 || photos[up.Photo.ID] == nil {
		t.Fatalf("the export: %d photos, tree.ged equal: %v", len(photos), ged == a.treeFile())
	}
	if !a.audited(auditEventExport, auth.OutcomeOK, "format", "zip", "photos", "2") {
		t.Errorf("the export is not in the audit log")
	}
	// tree.ged alone.
	g := admin.get("/api/admin/export?format=ged").ok()
	if g.raw != a.treeFile() || g.header.Get("Content-Type") != "application/x-gedcom" || g.header.Get("X-FT-Rev") != fmt.Sprint(a.rev()) ||
		g.header.Get("Content-Disposition") != `attachment; filename="csaladfa-2026-12-13.ged"` {
		t.Errorf("ged export: %d bytes, headers %v", len(g.raw), g.header)
	}
	for _, q := range []string{"", "?format=tar", "?format=ged&format=zip", "?format=ged&x=1"} {
		admin.get("/api/admin/export"+q).refused(http.StatusBadRequest, CodeInvalidInput)
	}

	b := newAPIEnv(t, envOptions{})
	other := b.firstAdmin()
	plan, rep := other.importAndConfirm([]byte(r.raw), "application/zip")
	// (The fixture's own portraits are referenced but not stored here: an
	// export says so and leaves them out.)
	if plan.Format != "zip" || plan.Photos.InFile != 2 || plan.Photos.Referenced != plan.Photos.InFile+plan.Photos.Missing || rep.People != a.tree.Status().People {
		t.Errorf("plan %+v, answer %+v", plan, rep)
	}
	if b.canonical() != a.canonical() {
		t.Errorf("the canonical dumps differ after export and import")
	}
	for id, data := range photos {
		got, err := os.ReadFile(filepath.Join(b.dir, "media", id+".jpg"))
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("photo %s on the other site: %v", id, err)
		}
		sum := sha256.Sum256(got)
		if hex.EncodeToString(sum[:]) != id {
			t.Errorf("photo %s has other content", id)
		}
	}
	// And the photo is served there.
	other.get("/api/media/" + up.Photo.ID).ok()
}

// blockingWriter is a ResponseWriter that holds the first write until it is
// let go, so that the tree can change while an export is on its way.
type blockingWriter struct {
	h       http.Header
	status  int
	buf     bytes.Buffer
	once    sync.Once
	started chan struct{}
	resume  chan struct{}
}

func (w *blockingWriter) Header() http.Header { return w.h }
func (w *blockingWriter) WriteHeader(s int)   { w.status = s }
func (w *blockingWriter) Write(p []byte) (int, error) {
	w.once.Do(func() {
		close(w.started)
		<-w.resume
	})
	return w.buf.Write(p)
}

// An export ZIP that is being streamed while the tree changes is the tree
// as it was when the export began, with every photo of that tree, even one
// that went to the trash in the meantime.
func TestExportZipWhileTheTreeChanges(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	var up uploadJSON
	admin.upload("/api/media/upload?person="+homePerson, mediatest.PNG(mediatest.Quadrants(100, 70)), "image/png").ok().into(&up)
	before := e.treeFile()

	req := httptest.NewRequest(http.MethodGet, "/api/admin/export?format=zip", nil)
	req.Host = testHost
	req.Header.Set(ProxySecretHeader, testSecret)
	req.Header.Set(RealIPHeader, admin.ip)
	req.Header.Set("User-Agent", admin.ua)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: admin.cookie})
	w := &blockingWriter{h: http.Header{}, started: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.srv.Handler().ServeHTTP(w, req)
	}()
	<-w.started
	// While the archive is on its way: the photo leaves the person (and
	// goes to the trash), and somebody is edited.
	admin.post("/api/people/"+homePerson+"/photos/remove", map[string]any{"rev": e.rev(), "photo": up.Photo.ID}).ok()
	admin.post("/api/people/I27", map[string]any{"rev": e.rev(), "facts": map[string]any{"note": "Közben írtam."}}).ok()
	if !e.tree.InTrash(up.Photo.ID) {
		t.Fatalf("the photo did not go to the trash")
	}
	close(w.resume)
	<-done
	if w.status != http.StatusOK {
		t.Fatalf("status %d", w.status)
	}
	ged, photos := readZip(t, w.buf.Bytes())
	if ged != before {
		t.Errorf("the archive's tree.ged is not the tree as it was when the export began")
	}
	sum := sha256.Sum256(photos[up.Photo.ID])
	if hex.EncodeToString(sum[:]) != up.Photo.ID {
		t.Errorf("the photo that went to the trash meanwhile is not in the archive whole")
	}
	// And it imports elsewhere as that tree.
	b := newAPIEnv(t, envOptions{})
	b.firstAdmin().importAndConfirm(w.buf.Bytes(), "application/zip")
	if strings.Contains(b.treeFile(), "Közben írtam.") || !strings.Contains(b.treeFile(), up.Photo.ID) {
		t.Errorf("the imported archive is not the tree from before the edits")
	}
}

// A download is asked again who is fetching it while it runs: a device
// signed out in the middle of an export gets no more of it, and the archive
// it has is cut off, never whole.
func TestExportStopsWhenTheDeviceIsSignedOut(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	// A photo that does not compress, so that the archive takes many writes.
	m := mediatest.Quadrants(600, 400)
	x := uint32(2463534242)
	for i := range m.Pix {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		m.Pix[i] = byte(x)
	}
	admin.upload("/api/media/upload?person="+homePerson, mediatest.JPEG(m), "image/jpeg").ok()

	req := httptest.NewRequest(http.MethodGet, "/api/admin/export?format=zip", nil)
	req.Host = testHost
	req.Header.Set(ProxySecretHeader, testSecret)
	req.Header.Set(RealIPHeader, admin.ip)
	req.Header.Set("User-Agent", admin.ua)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: admin.cookie})
	w := &blockingWriter{h: http.Header{}, started: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan any)
	go func() {
		defer func() { done <- recover() }()
		e.srv.Handler().ServeHTTP(w, req)
	}()
	<-w.started
	if err := e.auth.SignOut(admin.cookie); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(time.Minute)
	close(w.resume)
	if v := <-done; v != http.ErrAbortHandler {
		t.Fatalf("the export was not broken off (panic %v), %d bytes sent", v, w.buf.Len())
	}
	if _, err := zip.NewReader(bytes.NewReader(w.buf.Bytes()), int64(w.buf.Len())); err == nil {
		t.Errorf("a whole archive reached a device that was signed out")
	}
	if !e.audited(auditEventExport, auth.OutcomeFailed) {
		t.Errorf("the broken export is not in the audit log")
	}
}

func TestHistoryAndRevertByAccount(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	editor := e.member(admin, "Nagy Réka", auth.RoleEditor, uaPixel)
	e.clock.Add(time.Hour)
	admin.post("/api/admin/stepup", map[string]string{"password": adminPassword}).ok()
	since := e.clock.Now()
	var ch changeJSON
	editor.post("/api/people/"+homePerson+"/relatives", map[string]any{"rev": e.rev(), "relation": "child",
		"new": map[string]any{"given": "Hamis", "surname": "Gyerek"}}).ok().into(&ch)
	editor.post("/api/people/I27", map[string]any{"rev": e.rev(), "facts": map[string]any{"birthPlace": "Tévedés"}}).ok()
	contested := e.rev()
	editor.post("/api/people/I5", map[string]any{"rev": e.rev(), "facts": map[string]any{"birthPlace": "Rossz"}}).ok()
	admin.post("/api/people/I5", map[string]any{"rev": e.rev(), "facts": map[string]any{"birthPlace": "Eger"}}).ok()
	_ = contested

	// The history: who, when, what, which people.
	var h historyJSON
	admin.get("/api/admin/history?limit=4").ok().into(&h)
	if len(h.Entries) != 4 || h.Entries[0].Account != admin.account || h.Entries[0].Name != "Kovács Géza" ||
		!reflect.DeepEqual(h.Entries[0].People, []string{"I5"}) || h.Entries[3].Op != "add-child" ||
		!contains(h.Entries[3].People, ch.Person) || len(h.Entries[3].Families) != 1 {
		t.Fatalf("history: %+v", h.Entries)
	}
	var page historyJSON
	admin.get(fmt.Sprintf("/api/admin/history?before=%d&limit=1", h.Entries[3].Seq)).ok().into(&page)
	if len(page.Entries) != 1 || page.Entries[0].Seq >= h.Entries[3].Seq {
		t.Errorf("next page: %+v", page.Entries)
	}
	var mine historyJSON
	admin.get("/api/admin/history?account=" + editor.account + "&record=I27").ok().into(&mine)
	if len(mine.Entries) != 1 || mine.Entries[0].Name != "Nagy Réka" {
		t.Errorf("filtered: %+v", mine.Entries)
	}
	for _, q := range []string{"?account=Nagy", "?record=I27%20OR", "?limit=0", "?limit=501", "?before=x"} {
		admin.get("/api/admin/history"+q).refused(http.StatusBadRequest, CodeInvalidInput)
	}

	// Dry run, then the real thing at the dry run's revision.
	body := map[string]any{"account": editor.account, "since": since.Format(time.RFC3339), "dryRun": true}
	before := e.treeFile()
	var plan revertJSON
	admin.post("/api/admin/history/revert", body).ok().into(&plan)
	if e.treeFile() != before {
		t.Fatalf("the dry run changed the tree")
	}
	if !plan.DryRun || len(plan.Reverted) != 2 || len(plan.Skipped) != 1 || plan.Skipped[0].Reason != "conflict" || plan.Snapshot != "" || plan.Rev != e.rev() {
		t.Fatalf("dry run: %+v", plan)
	}
	admin.post("/api/admin/history/revert", map[string]any{"account": editor.account, "since": body["since"], "rev": plan.Rev - 1}).
		refused(http.StatusConflict, CodeStaleRevision)
	for _, bad := range []map[string]any{
		{"account": editor.account, "since": body["since"]},
		{"account": editor.account, "since": body["since"], "dryRun": true, "rev": plan.Rev},
		{"account": "Nagy Réka", "since": body["since"], "dryRun": true},
		{"account": editor.account, "since": "tegnap", "dryRun": true},
	} {
		admin.post("/api/admin/history/revert", bad).refused(http.StatusBadRequest, CodeInvalidInput)
	}
	var real revertJSON
	admin.post("/api/admin/history/revert", map[string]any{"account": editor.account, "since": body["since"], "rev": plan.Rev}).ok().into(&real)
	if real.DryRun || !reflect.DeepEqual(real.Reverted, plan.Reverted) || !reflect.DeepEqual(real.Skipped, plan.Skipped) ||
		real.Snapshot == "" || real.Rev != e.rev() {
		t.Errorf("the real run is not the dry run:\nplan %+v\nreal %+v", plan, real)
	}
	if _, ok := e.tree.Person(ch.Person); ok {
		t.Errorf("the editor's new person is still there")
	}
	if p, _ := e.tree.Person("I5"); p.BirthPlace != "Eger" {
		t.Errorf("the contested change was forced: %q", p.BirthPlace)
	}
	// The history says what was taken back, by whom.
	admin.get("/api/admin/history?limit=20").ok().into(&h)
	undone := 0
	for _, en := range h.Entries {
		if en.UndoneBy != 0 {
			undone++
		}
	}
	if undone != 2 || !e.audited(auditEventRevert, auth.OutcomeOK, "account", editor.account, "reverted", "2", "skipped", "1") {
		t.Errorf("after the revert: %d entries undone, audited %v", undone, e.audited(auditEventRevert, auth.OutcomeOK))
	}
	// The whole action is taken back by its snapshot.
	admin.post("/api/admin/snapshots/restore", map[string]any{"snapshot": real.Snapshot}).ok()
	if e.treeFile() != before {
		t.Errorf("restoring the revert's snapshot did not bring the tree back")
	}
}

func TestSnapshotsThroughHTTP(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	before := e.treeFile()
	e.clock.Add(time.Second)
	var taken snapshotJSON
	admin.post("/api/admin/snapshots", nil).ok().into(&taken)
	if taken.Snapshot.Kind != "forced" || taken.Snapshot.Reason != "manual" || taken.Snapshot.Size == 0 {
		t.Errorf("snapshot taken: %+v", taken)
	}
	var list snapshotsJSON
	admin.get("/api/admin/snapshots").ok().into(&list)
	if len(list.Snapshots) < 2 || list.Snapshots[0].Name != taken.Snapshot.Name {
		t.Fatalf("list: %+v", list)
	}
	// Download: the tree as it was.
	d := admin.get("/api/admin/snapshots/" + taken.Snapshot.Name).ok()
	if d.raw != before || d.header.Get("Content-Type") != "application/x-gedcom" ||
		d.header.Get("Content-Disposition") != `attachment; filename="csaladfa-`+strings.TrimSuffix(taken.Snapshot.Name, ".gz")+`"` {
		t.Errorf("download: %d bytes, %v", len(d.raw), d.header)
	}
	admin.get("/api/admin/snapshots/20261213T090000.000Z-daily.ged.gz").refused(http.StatusNotFound, CodeNotFound)
	admin.get("/api/admin/snapshots/tree.ged").refused(http.StatusNotFound, CodeNotFound)

	// Change, restore, and the restore itself can be taken back.
	admin.post("/api/people/"+homePerson, map[string]any{"rev": e.rev(), "facts": map[string]any{"note": "Utána."}}).ok()
	after := e.treeFile()
	var rep replacedJSON
	admin.post("/api/admin/snapshots/restore", map[string]any{"snapshot": taken.Snapshot.Name}).ok().into(&rep)
	if e.treeFile() != before || rep.State != "ready" || rep.Snapshot == "" || rep.Seq == 0 {
		t.Errorf("restore: %+v", rep)
	}
	admin.post("/api/admin/snapshots/restore", map[string]any{"snapshot": rep.Snapshot}).ok()
	if e.treeFile() != after {
		t.Errorf("restoring the restore's own snapshot did not go back")
	}
	admin.post("/api/admin/snapshots/restore", map[string]any{"snapshot": "20261213T090000.000Z-daily.ged.gz"}).refused(http.StatusNotFound, CodeNotFound)
	admin.post("/api/admin/snapshots/restore", map[string]any{"snapshot": "../tree.ged"}).refused(http.StatusBadRequest, CodeInvalidInput)
	// A snapshot that cannot be read back.
	bad := "20261213T100000.000Z-forced-manual.ged.gz"
	if err := e.store.WriteFile(store.DirSnapshots+"/"+bad, []byte("nem gzip")); err != nil {
		t.Fatal(err)
	}
	admin.post("/api/admin/snapshots/restore", map[string]any{"snapshot": bad}).refused(http.StatusUnprocessableEntity, CodeSnapshotInvalid)
}

// A tree that needs an administrator is repaired from the admin page, and
// editing works again.
func TestRepairFromNeedsAdmin(t *testing.T) {
	ged := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ilona /Kovács/\n1 SEX F\n0 @I2@ INDI\n1 NAME Ferenc /Kovács/\n1 SEX M\n0 TRLR\n"
	e := newAPIEnv(t, envOptions{treeGed: ged})
	admin := e.firstAdmin()
	var me meJSON
	admin.get("/api/me").ok().into(&me)
	if me.Tree.State != "needs-admin" {
		t.Fatalf("state %q", me.Tree.State)
	}
	admin.post("/api/people/I1", map[string]any{"rev": e.rev(), "facts": map[string]any{"note": "x"}}).refused(http.StatusServiceUnavailable, CodeNeedsAdmin)
	var st statusJSON
	admin.get("/api/admin/status").ok().into(&st)
	if !contains(st.Alerts, alertNeedsAdmin) || st.Tree.LoadProblem != tree.LoadUIDs || st.Tree.Writable || len(st.Tree.Problems) == 0 {
		t.Errorf("status: %+v", st)
	}
	if strings.Contains(admin.get("/api/admin/status").raw, "Kovács") {
		t.Errorf("the status names a person")
	}
	var rep repairedJSON
	admin.post("/api/admin/repair", nil).ok().into(&rep)
	if rep.State != "ready" || rep.Seq == 0 || rep.Snapshot == "" || len(rep.Repairs) == 0 || rep.Repairs[0].Code != "uid-added" || rep.People != 2 {
		t.Errorf("repair: %+v", rep)
	}
	admin.post("/api/people/I1", map[string]any{"rev": e.rev(), "facts": map[string]any{"note": "Javítva."}}).ok()
	admin.get("/api/admin/status").ok().into(&st)
	if contains(st.Alerts, alertNeedsAdmin) || st.Tree.LoadProblem != "" {
		t.Errorf("status after the repair: %+v", st)
	}
	// A second repair finds nothing to do.
	admin.post("/api/admin/repair", nil).ok().into(&rep)
	if rep.Seq != 0 {
		t.Errorf("repair of a good tree: %+v", rep)
	}
	if !e.audited(auditEventRepair, auth.OutcomeOK) {
		t.Errorf("the repair is not in the audit log")
	}
}

func TestRepairThatCannotMakeTheTreeValid(t *testing.T) {
	ged := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Béla /Kovács/\n1 _UID 11111111-0000-4000-8000-000000000001\n" +
		"1 FAMS @F1@\n1 FAMC @F1@\n0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I1@\n0 TRLR\n"
	e := newAPIEnv(t, envOptions{treeGed: ged})
	admin := e.firstAdmin()
	before := e.treeFile()
	r := admin.post("/api/admin/repair", nil).refused(http.StatusConflict, CodeRepairFailed)
	if !strings.Contains(r.raw, `"ancestor-cycle"`) || !strings.Contains(r.raw, `"I1"`) {
		t.Errorf("repair-failed: %s", r.raw)
	}
	if e.treeFile() != before {
		t.Errorf("a failed repair wrote the tree")
	}
	// The way out: an import (here of a good file) or a snapshot.
	admin.importAndConfirm([]byte(smallGedcom), "application/x-gedcom")
	var me meJSON
	admin.get("/api/me").ok().into(&me)
	if me.Tree.State != "ready" {
		t.Errorf("after an import: %q", me.Tree.State)
	}
}

func TestTrashThroughHTTP(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	editor := e.member(admin, "Nagy Réka", auth.RoleEditor, uaPixel)
	var a, b uploadJSON
	editor.upload("/api/media/upload?person="+homePerson, mediatest.PNG(mediatest.Quadrants(90, 60)), "image/png").ok().into(&a)
	// A snapshot while "a" is in the tree: it must outlive a purge.
	admin.post("/api/admin/snapshots", nil).ok()
	editor.upload("/api/media/upload?person=I27", mediatest.PNG(mediatest.Quadrants(60, 90)), "image/png").ok().into(&b)
	e.clock.Add(time.Hour)
	editor.post("/api/people/"+homePerson+"/photos/remove", map[string]any{"rev": e.rev(), "photo": a.Photo.ID}).ok()
	editor.post("/api/people/I27/photos/remove", map[string]any{"rev": e.rev(), "photo": b.Photo.ID}).ok()
	editor.get("/api/media/"+a.Photo.ID).refused(http.StatusNotFound, CodeNotFound)
	admin.post("/api/admin/stepup", map[string]string{"password": adminPassword}).ok()

	var trash trashJSON
	admin.get("/api/admin/trash").ok().into(&trash)
	if len(trash.Photos) != 2 {
		t.Fatalf("trash: %+v", trash)
	}
	by := map[string]trashedJSON{}
	for _, p := range trash.Photos {
		by[p.ID] = p
	}
	ta := by[a.Photo.ID]
	if ta.Released == nil || ta.Released.Account != editor.account || ta.Released.Name != "Nagy Réka" ||
		!reflect.DeepEqual(ta.Released.People, []string{homePerson}) || ta.Snapshots == 0 || ta.Size == 0 ||
		!ta.Trashed.Equal(e.clock.Now()) || ta.PurgeFrom.Sub(ta.Trashed) != 30*day {
		t.Errorf("trashed a: %+v %+v", ta, ta.Released)
	}
	if by[b.Photo.ID].Snapshots != 0 {
		t.Errorf("trashed b: %+v", by[b.Photo.ID])
	}
	// The administrator can look at it.
	p := admin.get("/api/admin/trash/" + a.Photo.ID).ok()
	if sum := sha256.Sum256([]byte(p.raw)); hex.EncodeToString(sum[:]) != a.Photo.ID || p.header.Get("Content-Type") != "image/jpeg" ||
		p.header.Get("Cache-Control") != "no-store" {
		t.Errorf("trashed photo: %v", p.header)
	}
	admin.get("/api/admin/trash/"+strings.Repeat("c", 64)).refused(http.StatusNotFound, CodeNotFound)
	admin.get("/api/admin/trash/x").refused(http.StatusNotFound, CodeNotFound)

	// Purge: "b" is kept while the editor can still undo its removal...
	var rep tree.PurgeReport
	admin.post("/api/admin/trash/purge", map[string]any{"photos": []string{b.Photo.ID}}).ok().into(&rep)
	if len(rep.Purged) != 0 || len(rep.Kept) != 1 || rep.Kept[0].Reason != tree.KeptUndo {
		t.Errorf("purge of a photo whose removal can be undone: %+v", rep)
	}
	editor.post("/api/people/I27", map[string]any{"rev": e.rev(), "facts": map[string]any{"note": "Tanítónő."}}).ok()
	// ... then "a" is kept (a snapshot needs it), "b" goes.
	admin.post("/api/admin/trash/purge", map[string]any{"photos": []string{a.Photo.ID, b.Photo.ID}}).ok().into(&rep)
	if !reflect.DeepEqual(rep.Purged, []string{b.Photo.ID}) || len(rep.Kept) != 1 || rep.Kept[0].Reason != tree.KeptSnapshot {
		t.Errorf("purge: %+v", rep)
	}
	admin.get("/api/admin/trash/"+b.Photo.ID).refused(http.StatusNotFound, CodeNotFound)
	for _, bad := range []map[string]any{{}, {"all": true, "photos": []string{a.Photo.ID}}, {"photos": []string{"x"}}} {
		admin.post("/api/admin/trash/purge", bad).refused(http.StatusBadRequest, CodeInvalidInput)
	}

	// Restore "a" to another person: it is served again.
	var ch changeJSON
	admin.post("/api/admin/trash/restore", map[string]any{"rev": e.rev(), "photo": a.Photo.ID, "person": "I5"}).ok().into(&ch)
	editor.get("/api/media/" + a.Photo.ID).ok()
	if pp, _ := e.tree.Person("I5"); len(pp.Photos) == 0 || pp.Photos[len(pp.Photos)-1].ID != a.Photo.ID {
		t.Errorf("I5's photos: %+v", pp.Photos)
	}
	admin.post("/api/admin/trash/restore", map[string]any{"rev": e.rev(), "photo": a.Photo.ID, "person": "I5"}).refused(http.StatusNotFound, CodeNotFound)
	admin.post("/api/admin/trash/restore", map[string]any{"rev": e.rev(), "photo": b.Photo.ID, "person": "I5"}).refused(http.StatusNotFound, CodeNotFound)
	admin.post("/api/admin/trash/restore", map[string]any{"rev": e.rev(), "photo": "x", "person": "I5"}).refused(http.StatusBadRequest, CodeInvalidInput)
	if !e.audited(auditEventPurge, auth.OutcomeOK, "purged", "1", "kept", "1") || !e.audited(auditEventTrashRes, auth.OutcomeOK, "person", "I5") {
		t.Errorf("trash actions are not in the audit log")
	}
	// The restore was a change of the tree: the administrator can undo it,
	// and the photo goes back to the trash.
	admin.post("/api/undo", map[string]any{"seq": ch.Seq}).ok()
	if !e.tree.InTrash(a.Photo.ID) {
		t.Errorf("undo of the restore did not put the photo back in the trash")
	}
}

// The storage meter's numbers are the store's, and add up.
func TestStorageAddsUp(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	admin.upload("/api/media/upload?person="+homePerson, mediatest.PNG(mediatest.Quadrants(80, 80)), "image/png").ok()
	var s storageJSON
	admin.get("/api/admin/storage").ok().into(&s)
	u := e.store.Usage()
	var sum int64
	for name, f := range s.Folders {
		sum += f.Used
		if f.Cap <= 0 || f.Used < 0 || f.Used > f.Cap {
			t.Errorf("folder %s: %+v", name, f)
		}
	}
	if sum != s.Used || s.Used != u.Used || s.Quota != u.Quota || s.MinFree != u.MinFree || len(s.Folders) != len(u.Folders) {
		t.Errorf("storage: used %d, folders add up to %d, store says %d", s.Used, sum, u.Used)
	}
	for _, name := range []string{"media", "trash", "cache", "imports", "journal", "snapshots", "state", "logs", "tree"} {
		if _, ok := s.Folders[name]; !ok {
			t.Errorf("no folder %q in %v", name, s.Folders)
		}
	}
	if s.Folders["media"] != u.Folders[store.DirMedia] || s.Folders["tree"] != u.Folders[store.TopLevel] {
		t.Errorf("media %+v / %+v, tree %+v / %+v", s.Folders["media"], u.Folders[store.DirMedia], s.Folders["tree"], u.Folders[store.TopLevel])
	}
	// The media folder's bytes are its files.
	var media int64
	files, _ := os.ReadDir(filepath.Join(e.dir, "media"))
	for _, f := range files {
		info, _ := f.Info()
		media += info.Size()
	}
	st := e.tree.Status()
	snaps, _ := e.tree.Snapshots()
	if s.Folders["media"].Used != media || s.Counts.Photos != len(files) || s.Counts.People != st.People ||
		s.Counts.Families != st.Families || s.Counts.Accounts != len(e.auth.Accounts()) || s.Counts.Snapshots != len(snaps) ||
		s.Counts.PhotosReferenced < 1 {
		t.Errorf("counts %+v; media %d bytes in %d files, status %+v", s.Counts, media, len(files), st)
	}
}

// The status block and banner: backups, damaged data, needs-admin.
func TestStatusAlerts(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	// Another administrator, without the admin window, reads it.
	plain := e.member(admin, "Kiss Ágnes", auth.RoleAdmin, uaPixel)
	var st statusJSON
	plain.get("/api/admin/status").ok().into(&st)
	// The site started with a tree: backups are due from then on, not
	// overdue yet.
	if len(st.Alerts) != 0 || st.Backup == nil || !st.Backup.Expected || st.Backup.Overdue || st.Tree.State != "ready" || st.Version == "" {
		t.Errorf("a new site: %+v", st)
	}
	// What the host says in words never reaches the page: a step code.
	hostText := "failed at: aws s3 sync /srv/familytree/data/media s3://familytree-backup-1/media AKIAABCDEFGHIJKLMNOP"
	if _, err := e.backup.Record(backup.OutcomeFailed, backup.OutcomeFailed, hostText); err != nil {
		t.Fatal(err)
	}
	r := admin.get("/api/admin/status").ok()
	r.into(&st)
	if !contains(st.Alerts, alertBackupFailed) || !contains(st.Alerts, alertOffsiteFailing) || contains(st.Alerts, alertBackupOverdue) {
		t.Errorf("after a failed backup: %+v", st.Alerts)
	}
	if st.Backup.Last == nil || st.Backup.Last.Stage != backup.StageUnknown {
		t.Errorf("the failed run: %+v", st.Backup.Last)
	}
	for _, part := range []string{"detail", "/srv/", "s3:", "AKIA", "aws", "familytree-backup"} {
		if strings.Contains(r.raw, part) {
			t.Errorf("%q of the host's text reached the page: %s", part, r.raw)
		}
	}
	e.clock.Add(49 * time.Hour)
	admin.get("/api/admin/status").ok().into(&st)
	if !contains(st.Alerts, alertBackupOverdue) || !st.Backup.Overdue {
		t.Errorf("49 hours later: %+v", st.Alerts)
	}
	if _, err := e.backup.Record(backup.OutcomeOK, backup.OffsiteNone, ""); !errors.Is(err, backup.ErrNoBundle) {
		t.Errorf("a good run without a bundle: %v", err)
	}
	p, err := e.backup.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write(io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := e.backup.Record(backup.OutcomeOK, backup.OffsiteNone, ""); err != nil {
		t.Fatal(err)
	}
	admin.get("/api/admin/status").ok().into(&st)
	if len(st.Alerts) != 0 {
		t.Errorf("after a good backup: %+v", st.Alerts)
	}
}

func TestStatusReportsDamagedData(t *testing.T) {
	// A journal with a line that cannot be read: the site comes up, and the
	// administrators are told.
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	if err := e.tree.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(e.dir, "journal", "journal.jsonl")
	if err := os.WriteFile(file, append([]byte("{nem json\n"), must(os.ReadFile(file))...), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if e.tree, err = tree.Open(e.store, tree.ServiceOptions{Now: e.clock.Now, CheckMedia: e.media.CheckImported}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.tree.Close() })
	if e.srv, err = New(Options{Config: testConfig(), Web: testWeb(), Logger: e.srv.log, Auth: e.auth, Tree: e.tree, Media: e.media, Store: e.store, Now: e.clock.Now}); err != nil {
		t.Fatal(err)
	}
	var st statusJSON
	admin.get("/api/admin/status").ok().into(&st)
	if !contains(st.Alerts, alertJournal) || st.Tree.JournalBadLines != 1 || st.Backup != nil {
		t.Errorf("status with a damaged journal: %+v", st)
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

// The About page: every member sees the version and two counts.
func TestAbout(t *testing.T) {
	e := newAPIEnv(t, envOptions{fixture: "small"})
	admin := e.firstAdmin()
	viewer := e.member(admin, "Tóth Bence", auth.RoleViewer, uaIPhone)
	admin.upload("/api/media/upload?person="+homePerson, mediatest.PNG(mediatest.Quadrants(40, 40)), "image/png").ok()
	var a aboutJSON
	r := viewer.get("/api/about").ok().into(&a)
	var photos int
	e.tree.View(func(t *tree.Tree, _ int64) { photos = len(t.MediaIDs()) })
	if a.Version == "" || a.People != e.tree.Status().People || a.Photos != photos || a.Photos == 0 {
		t.Errorf("about: %s", r.raw)
	}
	var m map[string]any
	r.into(&m)
	if len(m) != 3 {
		t.Errorf("about says more than the version and two counts: %s", r.raw)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
