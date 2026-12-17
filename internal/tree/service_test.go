package tree

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

// clock is the test clock: it stands still until a test moves it.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// env is a service on a data folder of its own.
type env struct {
	t     *testing.T
	dir   string
	st    *store.Store
	svc   *Service
	clock *clock
	sopt  store.Options
	mods  []func(*ServiceOptions)
}

// serviceUID gives every person made in a service test a _UID of their
// own, also across the restarts and copies of a data folder.
var uidCounter atomic.Int64

func serviceUID() string {
	return fmt.Sprintf("11111111-0000-4000-8000-%012d", uidCounter.Add(1))
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newEnv opens a service on an empty data folder.
func newEnv(t *testing.T, mods ...func(*ServiceOptions)) *env {
	t.Helper()
	return openEnv(t, filepath.Join(t.TempDir(), "data"), &clock{t: testNow()}, store.Options{MinFree: -1}, mods...)
}

func openEnv(t *testing.T, dir string, c *clock, sopt store.Options, mods ...func(*ServiceOptions)) *env {
	t.Helper()
	st, err := store.Open(dir, sopt)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	opt := ServiceOptions{Now: c.Now, UID: serviceUID, Logger: quiet()}
	for _, m := range mods {
		m(&opt)
	}
	svc, err := Open(st, opt)
	if err != nil {
		_ = st.Close()
		t.Fatalf("open service: %v", err)
	}
	e := &env{t: t, dir: dir, st: st, svc: svc, clock: c, sopt: sopt, mods: mods}
	t.Cleanup(e.close)
	return e
}

func (e *env) close() {
	_ = e.svc.Close()
	_ = e.st.Close()
}

// reopen closes the service and the store and opens both again, as a
// restart of the application does.
func (e *env) reopen() *env {
	e.t.Helper()
	e.close()
	return openEnv(e.t, e.dir, e.clock, e.sopt, e.mods...)
}

// disk reads a file of the data folder directly, "" when it is not there.
func (e *env) disk(name string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *env) has(name string) bool {
	_, err := os.Stat(filepath.Join(e.dir, filepath.FromSlash(name)))
	return err == nil
}

// lines returns every line of the journal as it is on disk.
func (e *env) lines() []Entry {
	e.t.Helper()
	var out []Entry
	err := e.st.ReadLog(journalFile, func(line []byte) error {
		var en Entry
		if err := json.Unmarshal(line, &en); err != nil {
			return err
		}
		out = append(out, en)
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// load imports a file in both steps and fails the test on any refusal.
func (e *env) load(actor, name string, data []byte) Replaced {
	e.t.Helper()
	plan, err := e.svc.AnalyzeImport(actor, name, bytes.NewReader(data), ImportOptions{})
	if err != nil {
		e.t.Fatalf("analyse %s: %v", name, err)
	}
	rep, err := e.svc.CommitImport(actor, plan.Token)
	if err != nil {
		e.t.Fatalf("commit %s: %v", name, err)
	}
	return rep
}

// portraits stores the fixture portraits in media/, as the upload pipeline
// would have, and returns their ids.
func (e *env) portraits() []string {
	e.t.Helper()
	files, err := filepath.Glob(fixtureDir + "media/*.jpg")
	if err != nil || len(files) == 0 {
		e.t.Fatalf("no fixture portraits: %v", err)
	}
	var ids []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			e.t.Fatal(err)
		}
		id := strings.TrimSuffix(filepath.Base(f), ".jpg")
		if err := e.st.WriteFile(mediaFile(id), data); err != nil {
			e.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

// small returns a service holding the 41-person fixture with its portraits.
func small(t *testing.T, mods ...func(*ServiceOptions)) *env {
	t.Helper()
	e := newEnv(t, mods...)
	e.portraits()
	e.load("admin", "small.ged", readFixture(t, "small.ged"))
	return e
}

// apply runs an operation that must be saved.
func (e *env) apply(actor string, op func(t *Tree) (ChangeSet, error)) Result {
	e.t.Helper()
	res, err := e.svc.Apply(actor, e.svc.Rev(), op)
	if err != nil {
		e.t.Fatalf("apply: %v", err)
	}
	if res.Seq == 0 {
		e.t.Fatalf("the operation changed nothing")
	}
	return res
}

// consistent checks what must hold whenever the service is at rest: the
// tree in memory is the file on disk, the file is canonical and valid, and
// the revision of the view-model is the service's.
func (e *env) consistent() {
	e.t.Helper()
	data, rev, err := e.svc.Export()
	if err != nil {
		e.t.Fatal(err)
	}
	if on := e.disk(TreeFile); on != "" && on != string(data) {
		e.t.Fatalf("Export is not the file on disk")
	}
	e.svc.View(func(tr *Tree, r int64) {
		if r != rev {
			e.t.Errorf("revision %d in View, %d in Export", r, rev)
		}
		if on := e.disk(TreeFile); on != "" && on != string(tr.Serialize()) {
			e.t.Errorf("the tree in memory is not the file on disk")
		}
	})
	if _, err := gedcom.Parse(data); err != nil {
		e.t.Fatalf("the file is not canonical: %v", err)
	}
	if vm := e.svc.ViewModel(); vm.Rev != rev {
		e.t.Errorf("view-model revision %d, want %d", vm.Rev, rev)
	}
}

func addChildOf(parent string, f Facts) func(t *Tree) (ChangeSet, error) {
	return func(t *Tree) (ChangeSet, error) { return t.AddChild(parent, NewPerson(f), ChildOptions{}) }
}

func edit(id string, f Facts) func(t *Tree) (ChangeSet, error) {
	return func(t *Tree) (ChangeSet, error) { return t.EditPerson(id, f) }
}

func TestEmptyStart(t *testing.T) {
	e := newEnv(t)
	st := e.svc.Status()
	if st.State != StateEmpty || !st.Writable || st.Rev != 1 || st.People != 0 {
		t.Fatalf("status of a new data folder: %+v", st)
	}
	if e.has(TreeFile) {
		t.Errorf("an empty start wrote %s", TreeFile)
	}
	data, rev, err := e.svc.Export()
	if err != nil || rev != 1 {
		t.Fatalf("export: rev %d, %v", rev, err)
	}
	want := "0 HEAD\n1 SOUR FAMILYTREE\n2 NAME Családfa\n1 SUBM @SUBM1@\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n" +
		"0 @SUBM1@ SUBM\n1 NAME Unknown\n0 TRLR\n"
	if string(data) != want {
		t.Errorf("the empty tree is\n%s\nwant\n%s", data, want)
	}
	if errs := strictCheck(data); len(errs) > 0 {
		t.Errorf("the empty tree is not strict GEDCOM: %v", errs)
	}
	if vm := e.svc.ViewModel(); len(vm.Persons) != 0 || len(vm.Families) != 0 || vm.Rev != 1 {
		t.Errorf("view-model of the empty tree: %+v", vm)
	}
	if _, err := e.svc.Undo("anna", 0); !errors.Is(err, ErrNothingToUndo) {
		t.Errorf("undo on an empty tree: %v", err)
	}
	// Still empty, and still nothing written, after a restart.
	e = e.reopen()
	if st := e.svc.Status(); st.State != StateEmpty || st.Rev != 1 {
		t.Errorf("after a restart: %+v", st)
	}
}

func TestStartWithYourself(t *testing.T) {
	e := newEnv(t)
	f := named("Szilveszter", "Bükkösdi")
	f.Sex = Str(SexMale)
	f.Birth = DatePtr(Date{Y: 1978, M: 5, D: 2})
	got, err := e.svc.StartWithYourself("admin-1", f)
	if err != nil {
		t.Fatal(err)
	}
	if got.Person != "I1" || got.UID == "" || got.Rev != 2 || got.Seq != 1 {
		t.Fatalf("started: %+v", got)
	}
	if id, ok := e.svc.PersonByUID(got.UID); !ok || id != "I1" {
		t.Errorf("PersonByUID(%q) = %q, %v", got.UID, id, ok)
	}
	if st := e.svc.Status(); st.State != StateReady || st.People != 1 || st.Rev != 2 {
		t.Errorf("status: %+v", st)
	}
	file := e.disk(TreeFile)
	if !strings.Contains(file, "0 @I1@ INDI\n1 NAME Szilveszter /Bükkösdi/\n") || !strings.Contains(file, "1 _UID "+got.UID+"\n") {
		t.Errorf("tree.ged does not hold the first person:\n%s", file)
	}
	if errs := strictCheck([]byte(file)); len(errs) > 0 {
		t.Errorf("a one-person tree is not strict GEDCOM: %v", errs)
	}
	e.consistent()

	if _, err := e.svc.StartWithYourself("admin-1", named("Második", "Ember")); !errors.Is(err, ErrNotEmpty) {
		t.Errorf("a second start: %v, want ErrNotEmpty", err)
	}
	lines := e.lines()
	if len(lines) != 1 || lines[0].Kind != KindStart || lines[0].Actor != "admin-1" || lines[0].Op != "add-person" {
		t.Fatalf("journal: %+v", lines)
	}

	// The revision, the person and the link by _UID survive a restart.
	e = e.reopen()
	if st := e.svc.Status(); st.State != StateReady || st.Rev != 2 || st.People != 1 {
		t.Errorf("after a restart: %+v", st)
	}
	if id, ok := e.svc.PersonByUID(got.UID); !ok || id != "I1" {
		t.Errorf("after a restart PersonByUID = %q, %v", id, ok)
	}
	// "Start with yourself" can be undone like any change of one's own.
	if _, err := e.svc.Undo("admin-1", 0); err != nil {
		t.Fatal(err)
	}
	if st := e.svc.Status(); st.State != StateEmpty || st.Rev != 3 {
		t.Errorf("after undoing the start: %+v", st)
	}
}

func TestJournalEntry(t *testing.T) {
	e := small(t)
	before, _, _ := e.svc.Export()
	e.clock.add(90 * time.Second)
	res := e.apply("réka", addChildOf("I28", named("Zsófia", "Kovács")))
	after, _, _ := e.svc.Export()

	lines := e.lines()
	last := lines[len(lines)-1]
	if last.Seq != res.Seq || last.Kind != KindChange || last.Actor != "réka" || last.Op != "add-child" {
		t.Fatalf("journal entry: %+v", last)
	}
	if !last.Time.Equal(e.clock.Now()) || last.Time.Location() != time.UTC {
		t.Errorf("time %v, want %v in UTC", last.Time, e.clock.Now())
	}
	if last.Rev != res.Rev || last.Before != hashOf(before) || last.After != hashOf(after) {
		t.Errorf("revision or hashes wrong: %+v", last)
	}
	// The records before and after are exactly the difference of the file.
	_, bb := splitRecords(before)
	_, ab := splitRecords(after)
	if len(last.Records) == 0 {
		t.Fatal("no records in the entry")
	}
	for _, rc := range last.Records {
		if bb[rc.Xref] != rc.Before || ab[rc.Xref] != rc.After {
			t.Errorf("record %s in the journal is not what the file had and has", rc.Xref)
		}
		delete(bb, rc.Xref)
		delete(ab, rc.Xref)
	}
	for id, text := range ab {
		if bb[id] != text {
			t.Errorf("record %s changed in the file but is not in the journal", id)
		}
	}
	if last.Person != res.Change.Person || last.Person == "" {
		t.Errorf("person %q in the journal, %q in the result", last.Person, res.Change.Person)
	}
	// An operation that is refused, and one that changes nothing, leave no
	// entry and no new revision.
	n := len(lines)
	if _, err := e.svc.Apply("réka", res.Rev, edit("I999", named("Senki", "Sem"))); !errors.Is(err, ErrNotFound) {
		t.Errorf("edit of nobody: %v", err)
	}
	p, _ := e.svc.Person("I28")
	same, err := e.svc.Apply("réka", res.Rev, edit("I28", named(p.Given, p.Surname)))
	if err != nil || same.Seq != 0 || same.Rev != res.Rev {
		t.Errorf("an edit that changes nothing: %+v, %v", same, err)
	}
	if len(e.lines()) != n || e.svc.Rev() != res.Rev {
		t.Errorf("a refused or empty operation left a trace")
	}
	e.consistent()
}

func TestStaleRevisionIsAConflict(t *testing.T) {
	e := small(t)
	rev := e.svc.Rev()
	if _, err := e.svc.Apply("anna", rev, edit("I28", Facts{BirthPlace: Str("Győr")})); err != nil {
		t.Fatal(err)
	}
	file := e.disk(TreeFile)
	// Béla still has the old revision on screen.
	_, err := e.svc.Apply("béla", rev, edit("I28", Facts{BirthPlace: Str("Pécs")}))
	var stale *StaleError
	if !errors.As(err, &stale) || !errors.Is(err, ErrStale) {
		t.Fatalf("a change against an old revision: %v, want *StaleError", err)
	}
	if stale.Base != rev || stale.Current != rev+1 {
		t.Errorf("stale error %+v, want base %d current %d", stale, rev, rev+1)
	}
	if e.disk(TreeFile) != file || e.svc.Rev() != rev+1 {
		t.Errorf("the refused change left a trace")
	}
	// With the fresh revision the same change goes through.
	if _, err := e.svc.Apply("béla", stale.Current, edit("I28", Facts{BirthPlace: Str("Pécs")})); err != nil {
		t.Fatal(err)
	}
	// AnyRev is the explicit way around the check.
	if _, err := e.svc.Apply("cli", AnyRev, edit("I28", Facts{BirthPlace: Str("Szeged")})); err != nil {
		t.Fatal(err)
	}
	e.consistent()
}

func TestConcurrentEdits(t *testing.T) {
	e := small(t)
	rev := e.svc.Rev()
	const writers = 12
	var wg sync.WaitGroup
	errs := make([]error, writers)
	start := make(chan struct{})
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = e.svc.Apply("user", rev, addChildOf("I28", named("Gyermek", "Kovács")))
		}()
	}
	// Readers at the same time: the race detector watches them.
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				vm := e.svc.ViewModel()
				if len(vm.Persons) != 41 && len(vm.Persons) != 42 {
					t.Errorf("a reader saw %d people", len(vm.Persons))
					return
				}
				e.svc.Status()
				e.svc.Person("I28")
				_, _ = e.svc.History(HistoryQuery{Limit: 5})
			}
		}()
	}
	close(start)
	wg.Wait()
	close(stop)
	readers.Wait()

	won, stale := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, ErrStale):
			stale++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if won != 1 || stale != writers-1 {
		t.Fatalf("%d writers won and %d got the conflict; want 1 and %d", won, stale, writers-1)
	}
	if e.svc.Rev() != rev+1 || e.svc.Status().People != 42 {
		t.Errorf("after the race: %+v", e.svc.Status())
	}
	e.consistent()
}

func TestClosedService(t *testing.T) {
	e := small(t)
	if err := e.svc.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply("anna", AnyRev, edit("I28", Facts{BirthPlace: Str("Győr")})); !errors.Is(err, ErrClosed) {
		t.Errorf("Apply after Close: %v", err)
	}
	if _, err := e.svc.Restore("admin", "x"); !errors.Is(err, ErrClosed) {
		t.Errorf("Restore after Close: %v", err)
	}
	if _, err := e.svc.Maintain(); !errors.Is(err, ErrClosed) {
		t.Errorf("Maintain after Close: %v", err)
	}
	if st := e.svc.Status(); st.Writable {
		t.Errorf("a closed service says it is writable")
	}
}

// A panic inside an operation (a bug) must not leave half a change in
// memory: the next request sees the tree as it is on disk.
func TestPanicInAnOperation(t *testing.T) {
	e := small(t)
	rev := e.svc.Rev()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the panic did not come through")
			}
		}()
		_, _ = e.svc.Apply("anna", rev, func(tr *Tree) (ChangeSet, error) {
			if _, err := tr.AddChild("I28", NewPerson(named("Fél", "Kész")), ChildOptions{}); err != nil {
				t.Fatal(err)
			}
			panic("bug in a handler")
		})
	}()
	if e.svc.Rev() != rev || e.svc.Status().People != 41 {
		t.Errorf("the panic left a change behind: %+v", e.svc.Status())
	}
	e.consistent()
	e.apply("anna", addChildOf("I28", named("Egész", "Kovács")))
	e.consistent()
}
