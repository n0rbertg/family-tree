package backup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"familytree/internal/auth"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// clock is a test clock that moves only when told.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

var t0 = time.Date(2026, 12, 13, 1, 30, 0, 0, time.UTC)

// env is a data folder with the services a server runs, without HTTP.
type env struct {
	t     *testing.T
	dir   string
	clock *clock
	st    *store.Store
	tree  *tree.Service
	auth  *auth.Service
	bk    *Service
	logs  *bytes.Buffer
}

type envOpt struct {
	treeGed    string // written to tree.ged before the services open
	backupJSON string // written to state/backup.json before the services open
	realClock  bool
}

func newEnv(t *testing.T, o envOpt) *env {
	t.Helper()
	e := &env{t: t, dir: filepath.Join(t.TempDir(), "data"), clock: &clock{t: t0}, logs: &bytes.Buffer{}}
	write := func(name, content string) {
		file := filepath.Join(e.dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o.treeGed != "" {
		write(tree.TreeFile, o.treeGed)
	}
	if o.backupJSON != "" {
		write(StatusFile, o.backupJSON)
	}
	now := e.clock.Now
	if o.realClock {
		now = nil
	}
	log := slog.New(slog.NewTextHandler(&lockedWriter{w: e.logs}, nil))
	var err error
	if e.st, err = store.Open(e.dir, store.Options{MinFree: -1}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.st.Close() })
	if e.tree, err = tree.Open(e.st, tree.ServiceOptions{Now: now, Logger: log}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.tree.Close() })
	if e.auth, err = auth.Open(e.st, auth.Options{Now: now, Logger: log, Argon2: auth.Argon2Params{Time: 1, MemoryKiB: 16, Threads: 1}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.auth.Close() })
	if e.bk, err = Open(Options{Store: e.st, Tree: e.tree, Auth: e.auth, Version: "test-1", Now: now, Logger: log}); err != nil {
		t.Fatal(err)
	}
	return e
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// bundle takes a bundle and returns its bytes.
func (e *env) bundle() ([]byte, Manifest) {
	e.t.Helper()
	p, err := e.bk.Prepare()
	if err != nil {
		e.t.Fatalf("Prepare: %v", err)
	}
	var buf bytes.Buffer
	m, err := p.Write(&buf)
	if err != nil {
		e.t.Fatalf("Write: %v", err)
	}
	return buf.Bytes(), m
}

func named(given, surname string) tree.Facts {
	return tree.Facts{Given: tree.Str(given), Surname: tree.Str(surname)}
}

func (e *env) addPerson(given, surname string) {
	e.t.Helper()
	if _, err := e.tree.Apply("a0000000001", tree.AnyRev, func(t *tree.Tree) (tree.ChangeSet, error) {
		return t.AddPerson(named(given, surname))
	}); err != nil {
		e.t.Fatal(err)
	}
}

// entry is one entry of a bundle as read back.
type entry struct {
	name string
	dir  bool
	data []byte
}

func entries(t *testing.T, raw []byte) []entry {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	var out []entry
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, entry{name: h.Name, dir: h.Typeflag == tar.TypeDir, data: data})
	}
}

// pack writes entries as a bundle, the way Write does.
func pack(t *testing.T, es []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range es {
		h := &tar.Header{Name: e.name, Mode: 0o600, Size: int64(len(e.data)), Typeflag: tar.TypeReg, ModTime: t0}
		if e.dir {
			h.Typeflag, h.Mode, h.Size = tar.TypeDir, 0o700, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// unpack writes a bundle into a new folder, as "tar -x" would.
func unpack(t *testing.T, raw []byte) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "restored")
	for _, e := range entries(t, raw) {
		p := filepath.Join(dir, filepath.FromSlash(e.name))
		if e.dir {
			if err := os.MkdirAll(p, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, e.data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestBundleOfANewSite(t *testing.T) {
	e := newEnv(t, envOpt{})
	raw, m := e.bundle()
	got, err := Verify(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if got.Tree.File || got.Tree.State != string(tree.StateEmpty) || got.Format != Format || got.App != "test-1" || !got.Created.Equal(t0) {
		t.Errorf("manifest of a new site: %+v", got.Tree)
	}
	if want, _ := CanonicalHash(nil); got.Tree.Canonical != want || m.Tree.Canonical != want {
		t.Errorf("canonical hash of the empty tree: %q, want %q", got.Tree.Canonical, want)
	}
	var names []string
	for _, en := range entries(t, raw) {
		names = append(names, en.name)
	}
	if !strings.HasPrefix(strings.Join(names, " "), "journal/ logs/ snapshots/ state/") || names[len(names)-1] != ManifestFile {
		t.Errorf("entries of a new site's bundle: %v", names)
	}
}

func TestBundleHoldsTheDataFolderAndIsDeterministic(t *testing.T) {
	e := newEnv(t, envOpt{})
	if _, err := e.tree.StartWithYourself("a0000000001", named("Ilona", "Szűcs")); err != nil {
		t.Fatal(err)
	}
	e.addPerson("Bence", "Kovács")
	if _, _, err := e.auth.CreateAccount(auth.CLI(), auth.NewAccount{Name: "Tóth Mária"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.tree.Snapshot(); err != nil {
		t.Fatal(err)
	}
	// Something in logs/ that is not the audit log stays out.
	if err := e.st.WriteFile("logs/other.jsonl", []byte("{}\n")); err != nil {
		t.Fatal(err)
	}

	first, m := e.bundle()
	if m.Tree.People != 2 || m.Tree.Rev < 2 || m.Accounts.Accounts != 1 || m.Counts.Snapshots != 1 || m.Counts.Journal != 1 || m.Counts.Audit < 1 {
		t.Errorf("manifest: tree %+v accounts %+v counts %+v", m.Tree, m.Accounts, m.Counts)
	}
	for _, en := range entries(t, first) {
		if en.dir || en.name == ManifestFile {
			continue
		}
		disk, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(en.name)))
		if err != nil || !bytes.Equal(disk, en.data) {
			t.Errorf("%s in the bundle is not the file on disk (%v)", en.name, err)
		}
		if strings.HasPrefix(en.name, "logs/") && !strings.HasPrefix(en.name, "logs/audit") {
			t.Errorf("%s is in the bundle", en.name)
		}
	}

	second, _ := e.bundle()
	third, _ := e.bundle()
	if !bytes.Equal(second, third) {
		t.Error("two bundles of the same data at the same second differ")
	}
	// The first bundle notes that backups have started before it takes the
	// files, so it is the same as the next ones.
	if !bytes.Equal(first, second) {
		t.Error("the first and the second bundle of the same data at the same second differ")
	}
	// The tar headers: owner 65532, fixed modes, the bundle's time.
	zr, _ := gzip.NewReader(bytes.NewReader(third))
	if zr.Name != "" || !zr.ModTime.IsZero() {
		t.Errorf("gzip header has name %q time %v", zr.Name, zr.ModTime)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		mode := int64(0o600)
		if h.Typeflag == tar.TypeDir {
			mode = 0o700
		}
		if h.Uid != fileOwner || h.Gid != fileOwner || h.Mode != mode || !h.ModTime.Equal(t0) || h.Uname != "" {
			t.Errorf("header of %s: uid %d gid %d mode %o time %v", h.Name, h.Uid, h.Gid, h.Mode, h.ModTime)
		}
	}
}

func TestOneBundleAtATime(t *testing.T) {
	e := newEnv(t, envOpt{})
	p, err := e.bk.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.bk.Prepare(); !errors.Is(err, ErrBusy) {
		t.Errorf("second Prepare: %v, want ErrBusy", err)
	}
	p.Close()
	p.Close()
	if _, err := p.Write(io.Discard); err == nil {
		t.Error("Write after Close succeeded")
	}
	raw, _ := e.bundle()
	if _, err := Verify(bytes.NewReader(raw)); err != nil {
		t.Error(err)
	}
}

// A bundle taken while accounts and the tree are being changed is
// consistent: the journal ends at the tree.ged of the bundle, at the
// manifest's revision, and the audit log is not behind the account data.
func TestBundleIsConsistentWhileWritersEdit(t *testing.T) {
	e := newEnv(t, envOpt{realClock: true})
	if _, err := e.tree.StartWithYourself("a0000000001", named("Ilona", "Szűcs")); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	defer func() {
		close(stop)
		wg.Wait()
	}()
	surnames := []string{"Kovács", "Nagy", "Szabó", "Horváth", "Varga"}
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				_, err := e.tree.Apply(fmt.Sprintf("a000000000%d", w), tree.AnyRev, func(t *tree.Tree) (tree.ChangeSet, error) {
					return t.AddPerson(named(fmt.Sprintf("Ödön%d", i), surnames[(w+i)%len(surnames)]))
				})
				if err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 150; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if _, _, err := e.auth.CreateAccount(auth.CLI(), auth.NewAccount{Name: fmt.Sprintf("Fekete Zsófia %d", i)}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := e.tree.Snapshot(); err != nil {
				t.Error(err)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	for round := range 12 {
		raw, m := e.bundle()
		if _, err := Verify(bytes.NewReader(raw)); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		dir := unpack(t, raw)
		// The checks of a restore: journal and tree agree, the tree is
		// what the manifest says.
		rep, err := RestoreCheck(dir)
		if err != nil {
			t.Fatalf("round %d: restore check: %v", round, err)
		}
		if rep.Canonical != m.Tree.Canonical || rep.People != m.Tree.People {
			t.Errorf("round %d: restore check %+v, manifest %+v", round, rep, m.Tree)
		}
		// The audit log has every entry the account data knows of.
		var state struct {
			AuditSeq int64 `json:"auditSeq"`
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "state", "auth.json")); err == nil {
			if err := json.Unmarshal(raw, &state); err != nil {
				t.Fatal(err)
			}
		}
		if top := topAuditSeq(t, dir); state.AuditSeq > top {
			t.Errorf("round %d: the account data knows audit entry %d, the audit log ends at %d", round, state.AuditSeq, top)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func topAuditSeq(t *testing.T, dir string) int64 {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "logs", "audit*"))
	var top int64
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(bytes.NewReader(raw))
		for sc.Scan() {
			var e struct {
				Seq int64 `json:"seq"`
			}
			if json.Unmarshal(sc.Bytes(), &e) == nil && e.Seq > top {
				top = e.Seq
			}
		}
	}
	return top
}

func TestVerifyFindsEveryDamage(t *testing.T) {
	e := newEnv(t, envOpt{})
	if _, err := e.tree.StartWithYourself("a0000000001", named("Ilona", "Szűcs")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.auth.CreateAccount(auth.CLI(), auth.NewAccount{Name: "Tóth Mária"}); err != nil {
		t.Fatal(err)
	}
	good, _ := e.bundle()
	if _, err := Verify(bytes.NewReader(good)); err != nil {
		t.Fatal(err)
	}
	es := entries(t, good)
	if _, err := Verify(bytes.NewReader(pack(t, es))); err != nil {
		t.Fatalf("a repacked good bundle: %v", err)
	}
	find := func(name string) int {
		for i, en := range es {
			if en.name == name {
				return i
			}
		}
		t.Fatalf("%s is not in the bundle", name)
		return -1
	}
	with := func(fn func(es []entry) []entry) []byte {
		cp := make([]entry, len(es))
		for i, en := range es {
			cp[i] = entry{name: en.name, dir: en.dir, data: append([]byte(nil), en.data...)}
		}
		return pack(t, fn(cp))
	}

	cases := map[string]struct {
		raw  []byte
		want string
	}{
		"a flipped byte in a file": {with(func(es []entry) []entry {
			es[find(tree.TreeFile)].data[40] ^= 0x01
			return es
		}), "tree.ged does not have the SHA-256"},
		"a missing file": {with(func(es []entry) []entry {
			i := find(auth.StateFile)
			return append(es[:i], es[i+1:]...)
		}), "state/auth.json is in the manifest but not in the bundle"},
		"an extra file": {with(func(es []entry) []entry {
			last := es[len(es)-1]
			return append(es[:len(es)-1], entry{name: "state/extra.json", data: []byte("{}")}, last)
		}), "state/extra.json is in the bundle but not in the manifest"},
		"a file outside the layout": {with(func(es []entry) []entry {
			return append([]entry{{name: "media/x.jpg", data: []byte("x")}}, es...)
		}), "not a file a bundle holds"},
		"a manifest that is not last": {with(func(es []entry) []entry {
			last := es[len(es)-1]
			return append(es[:len(es)-1], last, entry{name: "journal/late.jsonl", data: []byte("{}")})
		}), "not the last entry"},
		"no manifest": {with(func(es []entry) []entry { return es[:len(es)-1] }), "no MANIFEST.json"},
		"a changed manifest": {with(func(es []entry) []entry {
			es[len(es)-1].data = bytes.Replace(es[len(es)-1].data, []byte(`"people": 1,`), []byte(`"people": 7,`), 1)
			return es
		}), "tree.ged has 1 people and 0 families, the manifest says 7 and 0"},
		"a changed canonical hash": {with(func(es []entry) []entry {
			es[len(es)-1].data = bytes.Replace(es[len(es)-1].data, []byte(`"canonicalSha256": "`), []byte(`"canonicalSha256": "0`), 1)
			return es
		}), ""},
		"two files swapped": {with(func(es []entry) []entry {
			i, j := find(tree.TreeFile), find(auth.StateFile)
			es[i], es[j] = es[j], es[i]
			return es
		}), "is not where the manifest puts it"},
		"cut short":        {good[:len(good)/2], ""},
		"cut by 4 bytes":   {good[:len(good)-4], ""},
		"something after":  {append(append([]byte(nil), good...), "x"...), "follow the end of the bundle"},
		"two gzip members": {append(append([]byte(nil), good...), good...), "follow the end of the bundle"},
		"not gzip":         {[]byte("tree.ged"), "not a gzip stream"},
		"empty":            {nil, "not a gzip stream"},
		"a symbolic link":  {symlinkBundle(t), "not a regular file"},
		"a flipped byte in the compressed stream": {func() []byte {
			b := append([]byte(nil), good...)
			b[len(b)/2] ^= 0x10
			return b
		}(), ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Verify(bytes.NewReader(tc.raw))
			if err == nil {
				t.Fatal("Verify accepted it")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Verify: %v, want %q", err, tc.want)
			}
		})
	}
}

func symlinkBundle(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	_ = tw.WriteHeader(&tar.Header{Name: "state/auth.json", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"})
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}

// A tree that needs an administrator is backed up all the same, and the
// manifest says so.
func TestBundleOfATreeThatNeedsAnAdministrator(t *testing.T) {
	ged := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Péter /Kiss/\n0 TRLR\n"
	e := newEnv(t, envOpt{treeGed: ged})
	if st := e.tree.Status(); st.State != tree.StateNeedsAdmin {
		t.Fatalf("state %s, want needs-admin", st.State)
	}
	raw, m := e.bundle()
	if _, err := Verify(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	if !m.Tree.NeedsAdmin || m.Tree.State != string(tree.StateNeedsAdmin) || !m.Tree.File || m.Tree.SHA256 != sha([]byte(ged)) {
		t.Errorf("manifest: %+v", m.Tree)
	}
	rep, err := RestoreCheck(unpack(t, raw))
	if err == nil || !strings.Contains(err.Error(), "does not validate") {
		t.Errorf("restore check of a tree without _UIDs: %v", err)
	}
	if !strings.Contains(strings.Join(rep.Notes, " "), "needed an administrator") {
		t.Errorf("notes: %v", rep.Notes)
	}
}

// --- the record and the health rule ---------------------------------------------

func TestHealthRuleAtItsEdges(t *testing.T) {
	e := newEnv(t, envOpt{})
	st := e.bk.Status()
	if st.Expected || st.Overdue || !st.Due.IsZero() || e.bk.Health() != nil {
		t.Fatalf("a new site: %+v", st)
	}
	// Years later, still no backup attempt: a new site, not overdue.
	e.clock.set(t0.Add(3 * 365 * 24 * time.Hour))
	if e.bk.Health() != nil {
		t.Fatal("a site that never took part in a backup is overdue")
	}

	// The first bundle starts the clock.
	e.clock.set(t0)
	e.bundle()
	if st := e.bk.Status(); !st.Expected || !st.ExpectedSince.Equal(t0) || !st.Due.Equal(t0.Add(MaxAge)) || st.LastBundle == nil {
		t.Fatalf("after the first bundle: %+v", st)
	}
	e.clock.set(t0.Add(MaxAge))
	if err := e.bk.Health(); err != nil {
		t.Errorf("exactly 48 hours after the first bundle: %v", err)
	}
	e.clock.set(t0.Add(MaxAge + time.Second))
	if err := e.bk.Health(); !errors.Is(err, ErrOverdue) || !strings.Contains(err.Error(), "no successful backup") {
		t.Errorf("48 hours and a second after the first bundle without a record: %v", err)
	}

	// A successful run restarts it. "ok" counts only after a bundle within
	// the 48 hours: the one at t0 is too old.
	t1 := t0.Add(50 * time.Hour)
	e.clock.set(t1)
	if st, err := e.bk.Record(OutcomeOK, OffsiteNone, ""); !errors.Is(err, ErrNoBundle) || !st.Overdue || st.Last != nil {
		t.Fatalf("record ok without a recent bundle: %+v %v", st, err)
	}
	e.bundle()
	st, err := e.bk.Record(OutcomeOK, OffsiteNone, "14 bundles kept, 120 photos, last bundle 81920 bytes")
	if err != nil || st.Overdue || !st.LastOK.Equal(t1) || !st.FirstOK.Equal(t1) ||
		st.Last.Bundles != 14 || st.Last.Photos != 120 || st.Last.BundleBytes != 81920 || st.Last.Stage != "" {
		t.Fatalf("record ok: %+v %v", st, err)
	}
	// A failed run does not.
	e.clock.set(t1.Add(24 * time.Hour))
	if st, err := e.bk.Record(OutcomeFailed, OutcomeFailed, "aws: timeout"); err != nil || !st.LastOK.Equal(t1) || !st.OffsiteFailing ||
		st.Last.Outcome != OutcomeFailed || st.Last.Stage != StageUnknown || st.Last.Bundles != 0 {
		t.Fatalf("record failed: %+v %v", st, err)
	}
	e.clock.set(t1.Add(MaxAge))
	if err := e.bk.Health(); err != nil {
		t.Errorf("48 hours after the last good run: %v", err)
	}
	e.clock.set(t1.Add(MaxAge + time.Nanosecond))
	if err := e.bk.Health(); !errors.Is(err, ErrOverdue) || !strings.Contains(err.Error(), "the last successful backup") {
		t.Errorf("just over 48 hours after the last good run: %v", err)
	}
	t2 := t1.Add(MaxAge + time.Hour)
	e.clock.set(t2)
	e.bundle()
	if st, err := e.bk.Record(OutcomeOK, OutcomeOK, ""); err != nil || st.Overdue || !st.LastOffsiteOK.Equal(t2) || !st.FirstOK.Equal(t1) || st.OffsiteFailing {
		t.Errorf("record ok again: %+v %v", st, err)
	}

	// It is on disk: a restart keeps it, but not the last bundle (memory).
	e2, err := Open(Options{Store: e.st, Tree: e.tree, Auth: e.auth, Now: e.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	st2 := e2.Status()
	if !st2.LastOK.Equal(t2) || !st2.ExpectedSince.Equal(t0) || st2.Last == nil || st2.LastBundle != nil || st2.Unreadable {
		t.Errorf("after a restart: %+v", st2)
	}
}

func TestFirstRecordStartsTheClock(t *testing.T) {
	e := newEnv(t, envOpt{})
	if _, err := e.bk.Record(OutcomeFailed, "", "no space on the backup disk"); err != nil {
		t.Fatal(err)
	}
	st := e.bk.Status()
	if !st.ExpectedSince.Equal(t0) || !st.LastOK.IsZero() || st.Last.Offsite != OffsiteNone {
		t.Errorf("after a failed first run: %+v", st)
	}
	e.clock.set(t0.Add(MaxAge + time.Minute))
	if e.bk.Health() == nil {
		t.Error("never a successful backup in 48 hours, and healthy")
	}
}

func TestRecordRefusesAndCleans(t *testing.T) {
	e := newEnv(t, envOpt{})
	for _, tc := range []struct{ outcome, offsite, detail, field string }{
		{"", "", "", "outcome"},
		{"OK", "", "", "outcome"},
		{"ok", "s3", "", "offsite"},
		{"ok", "", "\xff\xfe", "detail"},
	} {
		_, err := e.bk.Record(tc.outcome, tc.offsite, tc.detail)
		var inv *InvalidError
		if !errors.As(err, &inv) || inv.Field != tc.field {
			t.Errorf("Record(%q, %q, %q): %v, want invalid %s", tc.outcome, tc.offsite, tc.detail, err, tc.field)
		}
	}
	if st := e.bk.Status(); st.Expected {
		t.Error("a refused record started the clock")
	}
	long := strings.Repeat("ő", 400)
	e.bundle()
	st, err := e.bk.Record(OutcomeOK, "", "line one\nline\ttwo\x00\x1b[31m \u202eevil  "+long)
	if err != nil {
		t.Fatal(err)
	}
	if got := *st.Last; got.Bundles != 0 || got.Photos != 0 || got.BundleBytes != 0 || got.Stage != "" {
		t.Errorf("a record that says nothing this server reads: %+v", got)
	}
	if strings.Contains(e.logs.String(), "line one") {
		t.Error("the detail text is in the log")
	}
}

// Nothing the host writes as free text reaches the admin page, the status
// file or the log: of --detail only the fixed fields of Run are kept (the
// step a failed run stopped at, as a code; the counts of a good run).
// Paths, bucket names, keys and the output of host commands are dropped.
func TestRecordKeepsOnlyCodesAndCounts(t *testing.T) {
	secrets := []string{
		"/srv/familytree", "/etc/familytree/backup.env", "familytree-backup-111122223333-eu-west-1",
		"AKIAABCDEFGHIJKLMNOP", "upload failed", "s3://", "exit 255", "Szűcs",
	}
	for _, tc := range []struct {
		outcome, detail string
		want            Run
	}{
		{OutcomeOK, "14 bundles kept, 1203 photos, last bundle 734003 bytes", Run{Bundles: 14, Photos: 1203, BundleBytes: 734003}},
		{OutcomeOK, "14 bundles kept, 1203 photos, last bundle 734003 bytes /srv/familytree/backups", Run{}},
		{OutcomeOK, "upload failed: s3://familytree-backup-111122223333-eu-west-1/media key AKIAABCDEFGHIJKLMNOP", Run{}},
		{OutcomeOK, "", Run{}},
		{OutcomeFailed, "failed at: start", Run{Stage: StageStart}},
		{OutcomeFailed, "failed at: free disk space", Run{Stage: StageDiskSpace}},
		{OutcomeFailed, "failed at: bundle", Run{Stage: StageBundle}},
		{OutcomeFailed, "failed at: bundle check", Run{Stage: StageBundleCheck}},
		{OutcomeFailed, "failed at: photos", Run{Stage: StagePhotos}},
		{OutcomeFailed, "failed at: pruning", Run{Stage: StagePruning}},
		{OutcomeFailed, "failed at: image", Run{Stage: StageImage}},
		{OutcomeFailed, "failed at: off-site copy", Run{Stage: StageOffsite}},
		{OutcomeFailed, "failed at: record", Run{Stage: StageRecord}},
		{OutcomeFailed, "failed at: /etc/familytree/backup.env (exit 255)", Run{Stage: StageUnknown}},
		{OutcomeFailed, "14 bundles kept, 1 photos, last bundle 2 bytes", Run{Stage: StageUnknown}},
		{OutcomeFailed, "", Run{Stage: StageUnknown}},
	} {
		e := newEnv(t, envOpt{})
		e.bundle()
		st, err := e.bk.Record(tc.outcome, OutcomeFailed, tc.detail)
		if err != nil {
			t.Fatalf("%q: %v", tc.detail, err)
		}
		got := *st.Last
		got.Time, got.Outcome, got.Offsite = time.Time{}, "", ""
		if got != tc.want {
			t.Errorf("%s %q: kept %+v, want %+v", tc.outcome, tc.detail, got, tc.want)
		}
		page, err := json.Marshal(e.bk.Status())
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(StatusFile)))
		if err != nil {
			t.Fatal(err)
		}
		for _, where := range []string{string(page), string(file), e.logs.String()} {
			if strings.Contains(where, `"detail"`) {
				t.Errorf("%q: a detail field in %s", tc.detail, where)
			}
			for _, secret := range secrets {
				if strings.Contains(where, secret) {
					t.Errorf("%q: %q reached %s", tc.detail, secret, where)
				}
			}
		}
	}
}

// A status file of an earlier version kept the host's text as it came. It
// is read into the fixed fields at start and is gone at the next write.
func TestOldRecordWithDetailIsRead(t *testing.T) {
	for _, tc := range []struct {
		last string
		want Run
	}{
		{`{"time": "2026-12-13T01:30:00Z", "outcome": "ok", "offsite": "ok", "detail": "14 bundles kept, 5 photos, last bundle 4096 bytes"}`,
			Run{Outcome: OutcomeOK, Offsite: OutcomeOK, Bundles: 14, Photos: 5, BundleBytes: 4096}},
		{`{"time": "2026-12-13T01:30:00Z", "outcome": "failed", "offsite": "none", "detail": "failed at: off-site copy"}`,
			Run{Outcome: OutcomeFailed, Offsite: OffsiteNone, Stage: StageOffsite}},
		{`{"time": "2026-12-13T01:30:00Z", "outcome": "failed", "offsite": "failed", "detail": "aws s3 sync /srv/familytree/data/media s3://familytree-backup-1/media: exit 1"}`,
			Run{Outcome: OutcomeFailed, Offsite: OutcomeFailed, Stage: StageUnknown}},
	} {
		e := newEnv(t, envOpt{backupJSON: `{"version": 1, "expectedSince": "2026-12-12T01:30:00Z", "lastOk": "2026-12-13T01:30:00Z", "last": ` + tc.last + `}`})
		st := e.bk.Status()
		if st.Unreadable || st.Last == nil {
			t.Fatalf("status: %+v", st)
		}
		got := *st.Last
		got.Time = time.Time{}
		if got != tc.want {
			t.Errorf("%s: read as %+v, want %+v", tc.last, got, tc.want)
		}
		page, _ := json.Marshal(st)
		if strings.Contains(string(page), "detail") || strings.Contains(string(page), "/srv/") {
			t.Errorf("the old text reached the page: %s", page)
		}
		// The next write leaves it out of the file.
		e.bundle()
		if _, err := e.bk.Record(OutcomeOK, "", ""); err != nil {
			t.Fatal(err)
		}
		if raw, _ := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(StatusFile))); strings.Contains(string(raw), "detail") {
			t.Errorf("the file still has the old text: %s", raw)
		}
	}
}

func TestUnreadableRecordCountsAsStarted(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":    "{",
		"newer":       `{"version": 99, "lastOk": "2026-12-01T00:00:00Z"}`,
		"wrong shape": `{"version": 1, "lastOk": 7}`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, envOpt{backupJSON: content})
			st := e.bk.Status()
			if !st.Unreadable || !st.Expected || !st.ExpectedSince.Equal(t0) {
				t.Errorf("status: %+v", st)
			}
			e.bundle()
			if _, err := e.bk.Record(OutcomeOK, "", ""); err != nil {
				t.Fatal(err)
			}
			if st := e.bk.Status(); st.Unreadable || !st.LastOK.Equal(t0) {
				t.Errorf("after a record: %+v", st)
			}
		})
	}
}

// --- restore check --------------------------------------------------------------

const fixtureDir = "../../testdata/fixtures/"

// fixtureSite is a data folder with the small fixture and its photos.
func fixtureSite(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, envOpt{})
	photos, err := filepath.Glob(fixtureDir + "media/*.jpg")
	if err != nil || len(photos) == 0 {
		t.Fatalf("fixture photos: %v %v", photos, err)
	}
	for _, p := range photos {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.WriteFile("media/"+filepath.Base(p), raw); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(fixtureDir + "small.ged")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := e.tree.AnalyzeImport("a0000000001", "small.ged", bytes.NewReader(raw), tree.ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.tree.CommitImport("a0000000001", plan.Token); err != nil {
		t.Fatal(err)
	}
	return e
}

// copyMedia copies media/ of the data folder into a restored folder, as the
// host does.
func copyMedia(t *testing.T, from, to string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(from, "media", "*.jpg"))
	if err := os.MkdirAll(filepath.Join(to, "media"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(to, "media", filepath.Base(f)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRestoreCheckOfTheSmallFixture(t *testing.T) {
	e := fixtureSite(t)
	raw, m := e.bundle()
	if m.Counts.Media == 0 || m.Counts.MediaBytes == 0 || m.Tree.People < 35 || m.Tree.Canonical == "" {
		t.Fatalf("manifest of the small fixture: tree %+v counts %+v", m.Tree, m.Counts)
	}
	var want string
	e.tree.View(func(tr *tree.Tree, _ int64) { want = sha(tr.CanonicalDump()) })
	if m.Tree.Canonical != want {
		t.Errorf("the manifest's canonical hash is not the running tree's")
	}

	dir := unpack(t, raw)
	copyMedia(t, e.dir, dir)
	rep, err := RestoreCheck(dir)
	if err != nil {
		t.Fatalf("restore check: %v", err)
	}
	if rep.Canonical != want || rep.Photos != m.Counts.Media || rep.People != m.Tree.People {
		t.Errorf("report: canonical %s photos %d people %d", rep.Canonical, rep.Photos, rep.People)
	}

	// The same family in another instance: its export imported elsewhere
	// gives the same canonical hash.
	other := newEnv(t, envOpt{})
	exported, _, err := e.tree.Export()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := other.tree.AnalyzeImport("a0000000002", "export.ged", bytes.NewReader(exported), tree.ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.tree.CommitImport("a0000000002", plan.Token); err != nil {
		t.Fatal(err)
	}
	if _, m2 := other.bundle(); m2.Tree.Canonical != want {
		t.Errorf("the same tree in another instance has canonical hash %s, want %s", m2.Tree.Canonical, want)
	}

	// What a restore can get wrong.
	photo := filepath.Join(dir, "media", m.Media[0].ID+".jpg")
	damage := []struct {
		name string
		do   func(t *testing.T)
		undo func(t *testing.T)
		want string
	}{
		{"a photo missing", func(t *testing.T) { mustRename(t, photo, photo+".x") }, func(t *testing.T) { mustRename(t, photo+".x", photo) }, "is missing"},
		{"a photo with other content", func(t *testing.T) { flip(t, photo) }, func(t *testing.T) { flip(t, photo) }, "does not have the content its name promises"},
		{"a state file changed", func(t *testing.T) { flip(t, filepath.Join(dir, "state", "xref.json")) }, func(t *testing.T) { flip(t, filepath.Join(dir, "state", "xref.json")) }, "state/xref.json does not have the SHA-256"},
		{"an extra journal file", func(t *testing.T) { mustWrite(t, filepath.Join(dir, "journal", "journal.jsonl.7"), "{}\n") }, func(t *testing.T) { _ = os.Remove(filepath.Join(dir, "journal", "journal.jsonl.7")) }, "journal/journal.jsonl.7 is not in the manifest"},
		{"tree.ged missing", func(t *testing.T) { mustRename(t, filepath.Join(dir, "tree.ged"), filepath.Join(dir, "x.ged")) }, func(t *testing.T) { mustRename(t, filepath.Join(dir, "x.ged"), filepath.Join(dir, "tree.ged")) }, "tree.ged is missing"},
		{"tree.ged a symbolic link", func(t *testing.T) {
			mustRename(t, filepath.Join(dir, "tree.ged"), filepath.Join(dir, "x.ged"))
			if err := os.Symlink("x.ged", filepath.Join(dir, "tree.ged")); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T) {
			_ = os.Remove(filepath.Join(dir, "tree.ged"))
			mustRename(t, filepath.Join(dir, "x.ged"), filepath.Join(dir, "tree.ged"))
		}, "not a regular file"},
		{"no manifest", func(t *testing.T) { mustRename(t, filepath.Join(dir, ManifestFile), filepath.Join(dir, "m")) }, func(t *testing.T) { mustRename(t, filepath.Join(dir, "m"), filepath.Join(dir, ManifestFile)) }, "MANIFEST.json"},
	}
	for _, d := range damage {
		t.Run(d.name, func(t *testing.T) {
			d.do(t)
			defer d.undo(t)
			if _, err := RestoreCheck(dir); err == nil || !strings.Contains(err.Error(), d.want) {
				t.Errorf("restore check: %v, want %q", err, d.want)
			}
		})
	}
	if _, err := RestoreCheck(dir); err != nil {
		t.Errorf("after undoing the damage: %v", err)
	}
}

// A tree.ged that agrees with the manifest but not with the journal: a
// bundle put together from two moments.
func TestRestoreCheckComparesJournalAndTree(t *testing.T) {
	e := newEnv(t, envOpt{})
	if _, err := e.tree.StartWithYourself("a0000000001", named("Ilona", "Szűcs")); err != nil {
		t.Fatal(err)
	}
	early, _ := e.bundle()
	e.addPerson("Bence", "Kovács")
	late, _ := e.bundle()
	// The journal of the late bundle with the rest of the early one.
	dir := unpack(t, early)
	var journal []byte
	for _, en := range entries(t, late) {
		if en.name == "journal/journal.jsonl" {
			journal = en.data
		}
	}
	mustWrite(t, filepath.Join(dir, "journal", "journal.jsonl"), string(journal))
	_, err := RestoreCheck(dir)
	if err == nil || !strings.Contains(err.Error(), "does not end at this tree.ged") {
		t.Errorf("restore check of a mixed folder: %v", err)
	}
}

func mustRename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func flip(t *testing.T, name string) {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 0x01
	mustWrite(t, name, string(raw))
}

// started gives the env a tree of one person and returns their id.
func (e *env) started() string {
	e.t.Helper()
	st, err := e.tree.StartWithYourself("a0000000001", named("Ilona", "Szűcs"))
	if err != nil {
		e.t.Fatal(err)
	}
	return st.Person
}

// photo stores a file in media/ the way an upload would (named by its
// SHA-256) and attaches it to the person.
func (e *env) photo(person, text string) string {
	e.t.Helper()
	sum := sha256.Sum256([]byte(text))
	id := hex.EncodeToString(sum[:])
	if err := e.st.WriteFile(store.DirMedia+"/"+id+".jpg", []byte(text)); err != nil && !errors.Is(err, store.ErrNotSynced) {
		e.t.Fatal(err)
	}
	e.apply(func(t *tree.Tree) (tree.ChangeSet, error) { return t.AddPhoto(person, id) })
	return id
}

func (e *env) apply(op func(t *tree.Tree) (tree.ChangeSet, error)) {
	e.t.Helper()
	if _, err := e.tree.Apply("a0000000001", tree.AnyRev, op); err != nil {
		e.t.Fatal(err)
	}
}

// The clock starts at the first start of the server with a tree: a site
// whose backup timer was never set up turns unhealthy 48 hours later,
// like one whose timer stopped. It is noted once and kept.
func TestClockStartsWithTheFirstTree(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.started()
	if st := e.bk.Status(); st.Expected {
		t.Fatalf("started without a tree: %+v", st)
	}
	// The next start of the server finds a tree.
	t1 := t0.Add(time.Hour)
	e.clock.set(t1)
	bk, err := Open(Options{Store: e.st, Tree: e.tree, Auth: e.auth, Now: e.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	st := bk.Status()
	if !st.Expected || !st.ExpectedSince.Equal(t1) || !st.Due.Equal(t1.Add(MaxAge)) {
		t.Fatalf("a site with a tree at its start: %+v", st)
	}
	e.clock.set(t1.Add(MaxAge + time.Second))
	if err := bk.Health(); !errors.Is(err, ErrOverdue) {
		t.Errorf("48 hours and a second later without a backup: %v", err)
	}
	again, err := Open(Options{Store: e.st, Tree: e.tree, Auth: e.auth, Now: e.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if st := again.Status(); !st.ExpectedSince.Equal(t1) {
		t.Errorf("after a restart the clock moved: %+v", st)
	}
}

// The bundle lists the photos only the kept snapshots need, found in
// trash/; restore-check finds every listed photo in media/ or trash/,
// however the host's copies caught it.
func TestSnapshotPhotosAreInTheBackupSet(t *testing.T) {
	e := newEnv(t, envOpt{})
	i1 := e.started()
	keep := e.photo(i1, "esküvői kép")
	gone := e.photo(i1, "katonakép")
	if _, err := e.tree.Snapshot(); err != nil {
		t.Fatal(err)
	}
	e.apply(func(tr *tree.Tree) (tree.ChangeSet, error) { return tr.RemovePhoto(i1, gone) })
	if _, err := os.Stat(filepath.Join(e.dir, store.DirTrash, gone+".jpg")); err != nil {
		t.Fatalf("the removed photo is not in the trash: %v", err)
	}
	raw, m := e.bundle()
	if len(m.Media) != 1 || m.Media[0].ID != keep || len(m.SnapshotMedia) != 1 || m.SnapshotMedia[0].ID != gone || m.Counts.SnapshotMedia != 1 {
		t.Fatalf("manifest photos: %+v, snapshots' %+v", m.Media, m.SnapshotMedia)
	}
	if _, err := Verify(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}

	copyDir := func(dst, src string) {
		entries, _ := os.ReadDir(src)
		for _, en := range entries {
			data, err := os.ReadFile(filepath.Join(src, en.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dst, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dst, en.Name()), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Only media/ copied: the snapshot's photo is missing.
	dir := unpack(t, raw)
	copyDir(filepath.Join(dir, store.DirMedia), filepath.Join(e.dir, store.DirMedia))
	if _, err := RestoreCheck(dir); err == nil || !strings.Contains(err.Error(), gone) {
		t.Errorf("restore-check without trash/: %v", err)
	}
	// media/ and trash/: complete.
	copyDir(filepath.Join(dir, store.DirTrash), filepath.Join(e.dir, store.DirTrash))
	rep, err := RestoreCheck(dir)
	if err != nil || rep.Photos != 1 || rep.SnapshotPhotos != 1 {
		t.Errorf("restore-check with media/ and trash/: %+v %v", rep, err)
	}
	// A tree photo that moved to trash/ between the bundle and the copy of
	// media/ is found in trash/.
	dir = unpack(t, raw)
	e.apply(func(tr *tree.Tree) (tree.ChangeSet, error) { return tr.RemovePhoto(i1, keep) })
	copyDir(filepath.Join(dir, store.DirMedia), filepath.Join(e.dir, store.DirMedia))
	copyDir(filepath.Join(dir, store.DirTrash), filepath.Join(e.dir, store.DirTrash))
	if rep, err := RestoreCheck(dir); err != nil || rep.Photos != 1 {
		t.Errorf("restore-check with a photo that moved to the trash meanwhile: %+v %v", rep, err)
	}
}
