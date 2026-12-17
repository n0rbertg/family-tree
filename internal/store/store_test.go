package store

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
)

// --- helper process ------------------------------------------------------------------
//
// Locking and crashes need a second real process. The test binary runs
// itself with FT_STORE_HELPER set and then acts as that process.

const (
	envHelper = "FT_STORE_HELPER"
	envDir    = "FT_STORE_DIR"
	envArg    = "FT_STORE_ARG"

	exitLocked = 3
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(envHelper); mode != "" {
		os.Exit(helperMain(mode, os.Getenv(envDir), os.Getenv(envArg)))
	}
	os.Exit(m.Run())
}

var plenty = Options{DiskFree: func() (int64, error) { return 1 << 40, nil }}

func helperMain(mode, dir, arg string) int {
	s, err := Open(dir, plenty)
	if errors.Is(err, ErrLocked) {
		return exitLocked
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper:", err)
		return 1
	}
	switch mode {
	case "try":
		_ = s.Close()
		return 0
	case "hold":
		fmt.Println("locked")
		_, _ = io.Copy(io.Discard, os.Stdin) // until the parent closes the pipe or kills us
		return 0
	case "crash":
		// Die the hard way (no deferred functions, no cleanup) right after
		// the named step of the atomic write.
		s.testHook = func(step string) {
			if step == arg {
				_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
				select {}
			}
		}
		if err := s.WriteFile(crashTarget, crashNew()); err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			return 1
		}
		return 0
	}
	return 2
}

func helper(t *testing.T, mode, dir, arg string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), envHelper+"="+mode, envDir+"="+dir, envArg+"="+arg)
	cmd.Stderr = os.Stderr
	return cmd
}

func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	if err != nil {
		return -2
	}
	return 0
}

// --- helpers ---------------------------------------------------------------------------

func openStore(t *testing.T, dir string, opt Options) *Store {
	t.Helper()
	if opt.DiskFree == nil {
		opt.DiskFree = plenty.DiskFree
	}
	s, err := Open(dir, opt)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func mustWrite(t *testing.T, s *Store, name string, data []byte) {
	t.Helper()
	if err := s.WriteFile(name, data); err != nil {
		t.Fatalf("WriteFile(%q): %v", name, err)
	}
}

func mustRead(t *testing.T, s *Store, name string) []byte {
	t.Helper()
	data, err := s.ReadFile(name)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", name, err)
	}
	return data
}

// onDisk walks the real folder: every regular file with its size.
func onDisk(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			out[filepath.ToSlash(rel)] = info.Size()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func tempFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for name := range onDisk(t, dir) {
		if strings.HasPrefix(filepath.Base(name), tmpPrefix) {
			out = append(out, name)
		}
	}
	return out
}

// checkAccounting compares the store's running totals with what is on disk.
func checkAccounting(t *testing.T, s *Store) {
	t.Helper()
	want := map[string]int64{}
	var total int64
	for name, size := range onDisk(t, s.Dir()) {
		want[folderOf(name)] += size
		total += size
	}
	u := s.Usage()
	if u.Used != total {
		t.Errorf("Usage().Used = %d, on disk %d", u.Used, total)
	}
	for folder, fu := range u.Folders {
		if fu.Used != want[folder] {
			t.Errorf("Usage of %q = %d, on disk %d", folder, fu.Used, want[folder])
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for folder, n := range s.reserved {
		if n != 0 {
			t.Errorf("%d bytes still reserved in %q", n, folder)
		}
	}
}

func wantErr(t *testing.T, err, target error, what string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Errorf("%s: got %v, want %v", what, err, target)
	}
}

// --- layout and permissions ------------------------------------------------------------

func TestOpenCreatesLayoutWithPrivateModes(t *testing.T) {
	old := syscall.Umask(0) // prove the modes do not come from a friendly umask
	defer syscall.Umask(old)

	dir := filepath.Join(t.TempDir(), "data")
	s := openStore(t, dir, Options{})
	mustWrite(t, s, "tree.ged", []byte("0 HEAD\n0 TRLR\n"))
	mustWrite(t, s, "state/accounts.json", []byte("{}\n"))
	mustWrite(t, s, "cache/ab/cd/thumb.jpg", []byte("jpeg"))
	if err := s.SaveJSON("state/settings.json", map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	l, err := s.OpenLog("logs/audit.jsonl", LogOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Append(map[string]string{"event": "test"}); err != nil {
		t.Fatal(err)
	}
	_ = l.Close()

	for _, f := range Folders() {
		if info, err := os.Lstat(filepath.Join(dir, f)); err != nil || !info.IsDir() {
			t.Errorf("folder %s was not created: %v", f, err)
		}
	}
	files, dirs := 0, 0
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		want := fileMode
		if d.IsDir() {
			want = dirMode
			dirs++
		} else {
			files++
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has mode %04o, want %04o", p, info.Mode().Perm(), want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files != 6 || dirs != 1+len(Folders())+2 { // 5 written + .lock; root + layout + cache/ab/cd
		t.Errorf("found %d files and %d folders", files, dirs)
	}
}

func TestOpenTightensExistingModes(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)

	dir := filepath.Join(t.TempDir(), "data")
	for _, d := range []string{dir, filepath.Join(dir, "media"), filepath.Join(dir, "cache", "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// As restored from a backup with careless modes.
	for _, f := range []string{"tree.ged", "media/a.jpg", "cache/sub/t.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := openStore(t, dir, Options{})
	for name, want := range map[string]fs.FileMode{".": dirMode, "media": dirMode, "cache/sub": dirMode,
		"tree.ged": fileMode, "media/a.jpg": fileMode, "cache/sub/t.jpg": fileMode} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has mode %04o after Open, want %04o", name, info.Mode().Perm(), want)
		}
	}
	checkAccounting(t, s)
}

func TestOpenRefusesAFileAsDataFolder(t *testing.T) {
	p := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p, plenty); err == nil {
		t.Fatal("Open succeeded on a regular file")
	}
}

// --- atomic replace ------------------------------------------------------------------------

func TestWriteFileReplacesAtomically(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	mustWrite(t, s, "tree.ged", []byte("first"))
	mustWrite(t, s, "tree.ged", []byte("second, longer"))
	if got := string(mustRead(t, s, "tree.ged")); got != "second, longer" {
		t.Errorf("content = %q", got)
	}
	mustWrite(t, s, "tree.ged", nil)
	if got := mustRead(t, s, "tree.ged"); len(got) != 0 {
		t.Errorf("content = %q, want empty", got)
	}
	if tmp := tempFiles(t, s.Dir()); len(tmp) != 0 {
		t.Errorf("temporary files left: %v", tmp)
	}
	if _, err := s.ReadFile("state/none.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	checkAccounting(t, s)
}

func TestWriteStepsRunInOrder(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	mustWrite(t, s, "state/a.json", []byte("old"))
	var steps []string
	s.testHook = func(step string) {
		steps = append(steps, step)
		raw, err := os.ReadFile(filepath.Join(s.Dir(), "state", "a.json"))
		if err != nil {
			t.Errorf("at %s: %v", step, err)
		}
		want := "old"
		if step == stepRenamed || step == stepDone {
			want = "new content"
		}
		if string(raw) != want {
			t.Errorf("at step %s the file holds %q, want %q", step, raw, want)
		}
		if n := len(tempFiles(t, s.Dir())); (n == 1) != (want == "old") {
			t.Errorf("at step %s there are %d temporary files", step, n)
		}
	}
	mustWrite(t, s, "state/a.json", []byte("new content"))
	s.testHook = nil
	if got := strings.Join(steps, " "); got != "created written synced renamed done" {
		t.Errorf("steps: %s", got)
	}
}

const crashTarget = "state/target.json"

var crashOld = []byte(`{"version":"old"}` + "\n")

func crashNew() []byte {
	return append(bytes.Repeat([]byte(`{"version":"new","padding":"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"}`), 20000), '\n')
}

// TestCrashBetweenStepsOfAtomicSave kills a real process after each step of
// a save and checks what the next start finds: the old content or the new,
// complete, and no debris.
func TestCrashBetweenStepsOfAtomicSave(t *testing.T) {
	for _, step := range []string{stepCreated, stepWritten, stepSynced, stepRenamed, stepDone} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			s := openStore(t, dir, Options{})
			mustWrite(t, s, crashTarget, crashOld)
			mustWrite(t, s, "tree.ged", []byte("0 HEAD\n0 TRLR\n"))
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			err := helper(t, "crash", dir, step).Run()
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("the helper was not killed: %v", err)
			}

			want := crashOld
			if step == stepRenamed || step == stepDone {
				want = crashNew()
			}
			raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(crashTarget)))
			if err != nil || !bytes.Equal(raw, want) {
				t.Fatalf("after a crash at %q the file has %d bytes (err %v); want the %d bytes of the old or new version",
					step, len(raw), err, len(want))
			}
			debris := len(tempFiles(t, dir))
			if before := step != stepRenamed && step != stepDone; (debris == 1) != before {
				t.Errorf("%d temporary files right after the crash", debris)
			}

			// The kernel dropped the dead process's lock; the next start cleans up.
			s2 := openStore(t, dir, Options{})
			if tmp := tempFiles(t, dir); len(tmp) != 0 {
				t.Errorf("temporary files survive a restart: %v", tmp)
			}
			if got := mustRead(t, s2, crashTarget); !bytes.Equal(got, want) {
				t.Errorf("content changed by the restart")
			}
			if got := string(mustRead(t, s2, "tree.ged")); got != "0 HEAD\n0 TRLR\n" {
				t.Errorf("an unrelated file changed: %q", got)
			}
			checkAccounting(t, s2)
			mustWrite(t, s2, crashTarget, []byte("after"))
			checkAccounting(t, s2)
		})
	}
}

type failingReader struct {
	data []byte
	err  error
}

func (r *failingReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestFailedWriteLeavesOldFileAndNoDebris(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	mustWrite(t, s, "media/a.jpg", []byte("old photo"))

	boom := errors.New("connection lost")
	_, err := s.WriteFrom("media/a.jpg", &failingReader{data: []byte("half of the new ph"), err: boom}, 1<<20)
	wantErr(t, err, boom, "WriteFrom with a failing reader")

	_, err = s.WriteFrom("media/a.jpg", strings.NewReader("0123456789"), 9)
	wantErr(t, err, ErrTooLarge, "WriteFrom past its limit")

	if got := string(mustRead(t, s, "media/a.jpg")); got != "old photo" {
		t.Errorf("content = %q", got)
	}
	if tmp := tempFiles(t, s.Dir()); len(tmp) != 0 {
		t.Errorf("temporary files left: %v", tmp)
	}
	n, err := s.WriteFrom("media/a.jpg", strings.NewReader("0123456789"), 10)
	if err != nil || n != 10 {
		t.Errorf("WriteFrom at exactly its limit: %d, %v", n, err)
	}
	checkAccounting(t, s)
}

// --- confinement ----------------------------------------------------------------------------

func TestTraversalIsRefused(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, filepath.Join(base, "data"), Options{})
	mustWrite(t, s, "state/ok.json", []byte("{}"))

	bad := []string{
		"", ".", "..", "/", "../outside/secret.txt", "../outside/new.txt", "state/../../outside/new.txt",
		"state/../tree.ged", "state/..", "media/../../outside/secret.txt",
		filepath.Join(outside, "secret.txt"), "/etc/passwd", "//etc/passwd",
		"state//ok.json", "state/./ok.json", "./state/ok.json", "state/ok.json/", "state/",
		`state\ok.json`, `..\outside\secret.txt`, "state/ok\x00.json", "state/ok\n.json", "state/a\x7f",
		".lock", "state/.hidden", "state/.tmp-0011223344556677", ".tmp-x", "state/.../x",
		"unknown/x.json", "Media/x.jpg", "state", "media",
		strings.Repeat("a/", 300) + "x",
	}
	for _, name := range bad {
		_, err := s.ReadFile(name)
		wantErr(t, err, ErrPath, fmt.Sprintf("ReadFile(%q)", name))
		_, err = s.OpenFile(name)
		wantErr(t, err, ErrPath, fmt.Sprintf("OpenFile(%q)", name))
		wantErr(t, s.WriteFile(name, []byte("x")), ErrPath, fmt.Sprintf("WriteFile(%q)", name))
		_, err = s.WriteFrom(name, strings.NewReader("x"), 10)
		wantErr(t, err, ErrPath, fmt.Sprintf("WriteFrom(%q)", name))
		wantErr(t, s.Remove(name), ErrPath, fmt.Sprintf("Remove(%q)", name))
		wantErr(t, s.Rename(name, "state/moved.json"), ErrPath, fmt.Sprintf("Rename(%q, ok)", name))
		wantErr(t, s.Rename("state/ok.json", name), ErrPath, fmt.Sprintf("Rename(ok, %q)", name))
		wantErr(t, s.SaveJSON(name, 1), ErrPath, fmt.Sprintf("SaveJSON(%q)", name))
		var v any
		_, err = s.LoadJSON(name, &v)
		wantErr(t, err, ErrPath, fmt.Sprintf("LoadJSON(%q)", name))
		_, err = s.OpenLog(name, LogOptions{})
		wantErr(t, err, ErrPath, fmt.Sprintf("OpenLog(%q)", name))
		wantErr(t, s.ReadLog(name, func([]byte) error { return nil }), ErrPath, fmt.Sprintf("ReadLog(%q)", name))
		if name != "state" && name != "media" {
			_, err = s.Stat(name)
			wantErr(t, err, ErrPath, fmt.Sprintf("Stat(%q)", name))
			_, err = s.List(name)
			wantErr(t, err, ErrPath, fmt.Sprintf("List(%q)", name))
		}
	}

	// Nothing leaked out, nothing appeared beside the data folder.
	if got := onDisk(t, outside); len(got) != 1 || got["secret.txt"] != 6 {
		t.Errorf("the folder outside changed: %v", got)
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 2 {
		t.Errorf("the parent folder now holds %v (%v)", entries, err)
	}
	if got := string(mustRead(t, s, "state/ok.json")); got != "{}" {
		t.Errorf("state/ok.json = %q", got)
	}
	if _, err := s.Stat("state/moved.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused rename created its target: %v", err)
	}
	checkAccounting(t, s)
}

func TestPlantedSymlinksLeadNowhere(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	secret := filepath.Join(outside, "secret.txt")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secret, 0o644); err != nil { // whatever the umask is
		t.Fatal(err)
	}
	dir := filepath.Join(base, "data")
	s := openStore(t, dir, Options{})
	mustWrite(t, s, "state/accounts.json", []byte(`{"admin":true}`))
	mustWrite(t, s, "media/real.jpg", []byte("jpeg"))
	_ = s.Close()

	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	link(secret, "media/out.jpg")                     // absolute, to a file outside
	link("../../outside/secret.txt", "media/rel.jpg") // relative, to a file outside
	link(outside, "media/outdir")                     // to a folder outside
	link("../state/accounts.json", "media/in.jpg")    // to a file inside: would serve state as a photo
	link("../state", "cache/statedir")                // to a folder inside
	link("/etc/passwd", "state/passwd.json")
	link(filepath.Join(outside, "new.jsonl"), "logs/audit.jsonl") // dangling, to a file that could be created outside
	link("nowhere", "trash/dangling.jpg")

	s = openStore(t, dir, Options{}) // the scan at start must cope with them too
	for _, name := range []string{"media/out.jpg", "media/rel.jpg", "media/outdir/secret.txt", "media/outdir/new.jpg",
		"media/in.jpg", "cache/statedir/accounts.json", "cache/statedir/new.json", "state/passwd.json",
		"logs/audit.jsonl", "trash/dangling.jpg"} {
		_, err := s.ReadFile(name)
		wantErr(t, err, ErrPath, fmt.Sprintf("ReadFile(%q)", name))
		_, err = s.OpenFile(name)
		wantErr(t, err, ErrPath, fmt.Sprintf("OpenFile(%q)", name))
		wantErr(t, s.WriteFile(name, []byte("overwritten")), ErrPath, fmt.Sprintf("WriteFile(%q)", name))
		_, err = s.WriteFrom(name, strings.NewReader("overwritten"), 100)
		wantErr(t, err, ErrPath, fmt.Sprintf("WriteFrom(%q)", name))
		wantErr(t, s.SaveJSON(name, "overwritten"), ErrPath, fmt.Sprintf("SaveJSON(%q)", name))
		wantErr(t, s.Remove(name), ErrPath, fmt.Sprintf("Remove(%q)", name))
		wantErr(t, s.Rename(name, "trash/x.jpg"), ErrPath, fmt.Sprintf("Rename(%q, ok)", name))
		wantErr(t, s.Rename("media/real.jpg", name), ErrPath, fmt.Sprintf("Rename(ok, %q)", name))
		_, err = s.Stat(name)
		wantErr(t, err, ErrPath, fmt.Sprintf("Stat(%q)", name))
		_, err = s.OpenLog(name, LogOptions{})
		wantErr(t, err, ErrPath, fmt.Sprintf("OpenLog(%q)", name))
		wantErr(t, s.ReadLog(name, func([]byte) error { return nil }), ErrPath, fmt.Sprintf("ReadLog(%q)", name))
	}
	for _, d := range []string{"media/outdir", "cache/statedir"} {
		_, err := s.List(d)
		wantErr(t, err, ErrPath, fmt.Sprintf("List(%q)", d))
	}
	entries, err := s.List("media")
	if err != nil || len(entries) != 1 || entries[0].Name != "real.jpg" {
		t.Errorf("List(media) = %v, %v; want only real.jpg", entries, err)
	}

	// Second line of defence: even without the store's own link check, the
	// os.Root the store works through does not follow a link out.
	for _, name := range []string{"media/out.jpg", "media/rel.jpg", "media/outdir/secret.txt", "state/passwd.json"} {
		if f, err := s.root.Open(name); err == nil {
			_ = f.Close()
			t.Errorf("os.Root opened %s, which leads outside the data folder", name)
		}
	}
	if f, err := s.root.OpenFile("media/outdir/planted.txt", os.O_WRONLY|os.O_CREATE, 0o600); err == nil {
		_ = f.Close()
		t.Error("os.Root created a file through a link to a folder outside")
	}

	// Outside: same single file, same content, same mode (the scan does not
	// chmod through links). Inside: the real files are untouched.
	info, err := os.Stat(secret)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the file outside: %v %v", info, err)
	}
	if raw, _ := os.ReadFile(secret); string(raw) != "secret" {
		t.Errorf("the file outside now holds %q", raw)
	}
	if got := onDisk(t, outside); len(got) != 1 {
		t.Errorf("files appeared outside: %v", got)
	}
	if got := string(mustRead(t, s, "state/accounts.json")); got != `{"admin":true}` {
		t.Errorf("state/accounts.json = %q", got)
	}
	if got := string(mustRead(t, s, "media/real.jpg")); got != "jpeg" {
		t.Errorf("media/real.jpg = %q", got)
	}
	checkAccounting(t, s)
}

func TestOpenRefusesLinksInTheLayout(t *testing.T) {
	for _, tc := range []struct{ name, what string }{
		{"media", "link to a folder outside"},
		{"state", "link to a folder inside"},
		{"logs", "regular file"},
		{lockName, "link to a file outside"},
	} {
		t.Run(tc.name+" is a "+tc.what, func(t *testing.T) {
			base := t.TempDir()
			outside, dir := filepath.Join(base, "outside"), filepath.Join(base, "data")
			for _, d := range []string{outside, dir, filepath.Join(dir, "cache")} {
				if err := os.Mkdir(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			switch tc.what {
			case "link to a folder outside":
				err = os.Symlink(outside, filepath.Join(dir, tc.name))
			case "link to a folder inside":
				err = os.Symlink("cache", filepath.Join(dir, tc.name))
			case "regular file":
				err = os.WriteFile(filepath.Join(dir, tc.name), nil, 0o600)
			case "link to a file outside":
				err = os.Symlink(filepath.Join(outside, "lock"), filepath.Join(dir, tc.name))
			}
			if err != nil {
				t.Fatal(err)
			}
			s, err := Open(dir, plenty)
			if err == nil {
				_ = s.Close()
				t.Fatal("Open succeeded")
			}
			if entries, _ := os.ReadDir(outside); len(entries) != 0 {
				t.Errorf("Open wrote outside the data folder: %v", entries)
			}
		})
	}
}

// --- quota and free-disk floor ----------------------------------------------------------------

func TestQuotaAndFolderCaps(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{Quota: 1000, Caps: map[string]int64{DirMedia: 300, DirTrash: 250, DirCache: 800, DirState: 100}})
	fill := func(n int) []byte { return bytes.Repeat([]byte("x"), n) }

	mustWrite(t, s, "media/a.jpg", fill(200))
	err := s.WriteFile("media/b.jpg", fill(101))
	var qe *QuotaError
	if !errors.As(err, &qe) || !errors.Is(err, ErrQuota) || !IsFull(err) || qe.Folder != DirMedia || qe.Need != 101 || qe.Used != 200 || qe.Limit != 300 {
		t.Fatalf("over the media cap: %v (%+v)", err, qe)
	}
	if _, err := s.Stat("media/b.jpg"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused write left a file: %v", err)
	}
	mustWrite(t, s, "media/b.jpg", fill(100)) // exactly full

	// Replacing counts the difference only.
	mustWrite(t, s, "media/a.jpg", fill(200))
	mustWrite(t, s, "media/a.jpg", fill(150))
	mustWrite(t, s, "media/a.jpg", fill(200))
	wantErr(t, s.WriteFile("media/a.jpg", fill(201)), ErrQuota, "growing a file past the cap")
	if got := mustRead(t, s, "media/a.jpg"); len(got) != 200 {
		t.Errorf("a refused replace changed the file to %d bytes", len(got))
	}

	// A stream is held against the cap with its limit, and counted with its real size.
	if err := s.Remove("media/b.jpg"); err != nil {
		t.Fatal(err)
	}
	_, err = s.WriteFrom("media/c.jpg", bytes.NewReader(fill(50)), 101)
	wantErr(t, err, ErrQuota, "a stream whose limit does not fit")
	if n, err := s.WriteFrom("media/c.jpg", bytes.NewReader(fill(50)), 100); err != nil || n != 50 {
		t.Fatalf("a stream whose limit fits: %d, %v", n, err)
	}
	if got := s.Usage().Folders[DirMedia]; got.Used != 250 || got.Cap != 300 {
		t.Errorf("media usage = %+v", got)
	}

	// The quota of the whole folder: media 250 + cache 700 = 950 of 1000.
	mustWrite(t, s, "cache/t.jpg", fill(700))
	err = s.WriteFile("state/s.json", fill(51))
	if !errors.As(err, &qe) || qe.Folder != "total" || qe.Limit != 1000 || qe.Used != 950 {
		t.Fatalf("over the total quota: %v (%+v)", err, qe)
	}
	mustWrite(t, s, "state/s.json", fill(50))
	wantErr(t, s.SaveJSON("state/more.json", "x"), ErrQuota, "SaveJSON at the quota")

	// Moving to the trash is bound by the trash's cap, and moves the usage.
	wantErr(t, s.Rename("cache/t.jpg", "trash/t.jpg"), ErrQuota, "a move past the receiving cap")
	if err := s.Rename("media/a.jpg", "trash/a.jpg"); err != nil {
		t.Fatal(err)
	}
	u := s.Usage()
	if u.Folders[DirMedia].Used != 50 || u.Folders[DirTrash].Used != 200 || u.Used != 1000 || u.Quota != 1000 {
		t.Errorf("usage after the move: %+v", u)
	}

	// Deleting always works and makes room.
	if err := s.Remove("cache/t.jpg"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, "state/more.json", fill(40))
	checkAccounting(t, s)

	// What is already there counts after a restart.
	_ = s.Close()
	s2 := openStore(t, s.Dir(), Options{Quota: 1000, Caps: map[string]int64{DirMedia: 300, DirTrash: 250}})
	if got := s2.Usage().Folders[DirTrash].Used; got != 200 {
		t.Errorf("trash usage after reopening = %d", got)
	}
	wantErr(t, s2.WriteFile("trash/b.jpg", fill(51)), ErrQuota, "over the trash cap after reopening")
	checkAccounting(t, s2)
}

func TestDefaultCapsLeaveRoomForTheTree(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{})
	u := s.Usage()
	if u.Quota != DefaultQuota || u.MinFree != DefaultMinFree {
		t.Errorf("defaults: quota %d, floor %d", u.Quota, u.MinFree)
	}
	var sum int64
	for _, f := range append(Folders(), TopLevel) {
		fu, ok := u.Folders[f]
		if !ok || fu.Cap <= 0 {
			t.Errorf("no cap for %q", f)
		}
		sum += fu.Cap
	}
	if sum > u.Quota {
		t.Errorf("the caps add up to %d, more than the quota %d: one folder could starve another", sum, u.Quota)
	}
	if u.Folders[TopLevel].Cap < 20<<20 || u.Folders[DirImports].Cap < 100<<20 {
		t.Errorf("no room for a 20 MB tree and five imports: %+v", u.Folders)
	}
}

func TestConcurrentWritesCannotOvershootTheCap(t *testing.T) {
	s := openStore(t, t.TempDir(), Options{Quota: 100000, Caps: map[string]int64{DirMedia: 1000}})
	var ok, full atomic.Int32
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.WriteFile(fmt.Sprintf("media/%02d.jpg", i), bytes.Repeat([]byte("p"), 100))
			switch {
			case err == nil:
				ok.Add(1)
			case errors.Is(err, ErrQuota):
				full.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 10 || full.Load() != 30 {
		t.Errorf("%d writes fitted and %d were refused; want 10 and 30", ok.Load(), full.Load())
	}
	if got := s.Usage().Folders[DirMedia].Used; got != 1000 {
		t.Errorf("media usage = %d", got)
	}
	checkAccounting(t, s)

	// Many writers of one file: the last rename wins, the accounting holds.
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.WriteFile("state/same.json", bytes.Repeat([]byte("s"), 10+i))
		}()
	}
	wg.Wait()
	checkAccounting(t, s)
}

func TestFreeDiskFloor(t *testing.T) {
	var free atomic.Int64
	var failing atomic.Bool
	free.Store(5000)
	opt := Options{MinFree: 1000, DiskFree: func() (int64, error) {
		if failing.Load() {
			return 0, errors.New("statfs failed")
		}
		return free.Load(), nil
	}}
	s := openStore(t, t.TempDir(), opt)
	mustWrite(t, s, "tree.ged", []byte("tree"))
	mustWrite(t, s, "media/a.jpg", []byte("photo"))
	l, err := s.OpenLog("logs/audit.jsonl", LogOptions{MaxBytes: 60, Keep: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Append("before"); err != nil {
		t.Fatal(err)
	}
	if err := s.Health(); err != nil {
		t.Fatalf("Health above the floor: %v", err)
	}

	refused := func(why string) {
		t.Helper()
		err := s.WriteFile("tree.ged", []byte("new tree"))
		if !errors.Is(err, ErrDiskFloor) || !IsFull(err) {
			t.Errorf("%s: WriteFile: %v", why, err)
		}
		_, err = s.WriteFrom("media/b.jpg", strings.NewReader("x"), 10)
		wantErr(t, err, ErrDiskFloor, why+": WriteFrom")
		wantErr(t, s.SaveJSON("state/a.json", 1), ErrDiskFloor, why+": SaveJSON")
		wantErr(t, NewState[int](s, "state/n.json").Save(1), ErrDiskFloor, why+": State.Save")
		wantErr(t, l.Append("during"), ErrDiskFloor, why+": Log.Append")
		_, err = s.OpenLog("journal/new.jsonl", LogOptions{})
		wantErr(t, err, ErrDiskFloor, why+": OpenLog of a new file")
		wantErr(t, s.Health(), ErrDiskFloor, why+": Health")
	}

	free.Store(999)
	refused("below the floor")
	// Reading, listing, moving to the trash and deleting still work.
	if got := string(mustRead(t, s, "tree.ged")); got != "tree" {
		t.Errorf("tree.ged = %q", got)
	}
	if err := s.Rename("media/a.jpg", "trash/a.jpg"); err != nil {
		t.Errorf("Rename below the floor: %v", err)
	}
	if err := s.Remove("trash/a.jpg"); err != nil {
		t.Errorf("Remove below the floor: %v", err)
	}
	if tmp := tempFiles(t, s.Dir()); len(tmp) != 0 {
		t.Errorf("refused writes left temporary files: %v", tmp)
	}
	if _, err := s.Stat("journal/new.jsonl"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused OpenLog created the file: %v", err)
	}

	failing.Store(true)
	refused("free space unknown")
	failing.Store(false)

	// A write may not take the disk below the floor either.
	free.Store(1500)
	wantErr(t, s.WriteFile("media/big.jpg", make([]byte, 501)), ErrDiskFloor, "a write that would cross the floor")
	mustWrite(t, s, "media/big.jpg", make([]byte, 500))
	if err := s.Health(); err != nil {
		t.Errorf("Health just above the floor: %v", err)
	}

	free.Store(5000)
	mustWrite(t, s, "tree.ged", []byte("new tree"))
	if err := l.Append("after"); err != nil {
		t.Errorf("Append after the disk recovered: %v", err)
	}
	var lines []string
	if err := s.ReadLog("logs/audit.jsonl", func(b []byte) error { lines = append(lines, string(b)); return nil }); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(lines, " "); got != `"before" "after"` {
		t.Errorf("log lines: %s", got)
	}
	checkAccounting(t, s)

	// A negative floor switches the check off.
	_ = l.Close()
	_ = s.Close()
	free.Store(0)
	opt.MinFree = -1
	s2 := openStore(t, s.Dir(), opt)
	mustWrite(t, s2, "tree.ged", []byte("no floor"))
	if u := s2.Usage(); u.MinFree != 0 || u.DiskFree != 0 {
		t.Errorf("usage without a floor: %+v", u)
	}
}

func TestRealDiskFreeIsRead(t *testing.T) {
	s, err := Open(t.TempDir(), Options{MinFree: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if u := s.Usage(); u.DiskFree <= 0 {
		t.Errorf("statfs reports %d bytes free", u.DiskFree)
	}
}

// --- instance lock ------------------------------------------------------------------------------

func TestSecondInstanceIsRefused(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, Options{})

	// In the same process.
	if s2, err := Open(dir, plenty); !errors.Is(err, ErrLocked) {
		if err == nil {
			_ = s2.Close()
		}
		t.Fatalf("second Open in the same process: %v, want ErrLocked", err)
	}
	// In another process.
	if code := exitCode(helper(t, "try", dir, "").Run()); code != exitLocked {
		t.Fatalf("second process exited with %d, want %d (locked)", code, exitLocked)
	}
	// The refused attempts did not disturb the holder.
	mustWrite(t, s, "tree.ged", []byte("still mine"))

	// After Close the folder is free again.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	wantErr(t, s.WriteFile("tree.ged", []byte("x")), ErrClosed, "WriteFile after Close")
	_, err := s.ReadFile("tree.ged")
	wantErr(t, err, ErrClosed, "ReadFile after Close")
	wantErr(t, s.Health(), ErrClosed, "Health after Close")
	if code := exitCode(helper(t, "try", dir, "").Run()); code != 0 {
		t.Fatalf("a process could not open the folder after Close: exit %d", code)
	}
}

func TestLockDiesWithItsProcess(t *testing.T) {
	dir := t.TempDir()
	holder := helper(t, "hold", dir, "")
	stdin, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = holder.Process.Kill() }()
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("the holder did not report the lock: %q, %v", line, err)
	}

	if s, err := Open(dir, plenty); !errors.Is(err, ErrLocked) {
		if err == nil {
			_ = s.Close()
		}
		t.Fatalf("Open while another process holds the folder: %v, want ErrLocked", err)
	}

	// kill -9: no chance to clean up. There is no lock file content or pid
	// to go stale; the kernel releases the lock.
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()
	s, err := Open(dir, plenty)
	if err != nil {
		t.Fatalf("Open after the holder was killed: %v", err)
	}
	_ = s.Close()
}

// --- health -----------------------------------------------------------------------------------------

func TestHealth(t *testing.T) {
	dir := t.TempDir()
	s := openStore(t, dir, Options{})
	if err := s.Health(); err != nil {
		t.Fatalf("Health of a fresh store: %v", err)
	}
	before := onDisk(t, dir)
	for range 3 {
		_ = s.Health()
	}
	if after := onDisk(t, dir); len(after) != len(before) {
		t.Errorf("Health wrote to the disk: %v", after)
	}

	if os.Geteuid() != 0 { // root may write anywhere, whatever the mode says
		if err := os.Chmod(filepath.Join(dir, DirState), 0o500); err != nil {
			t.Fatal(err)
		}
		if err := s.Health(); err == nil {
			t.Error("Health passes with a read-only state folder")
		}
		if err := os.Chmod(filepath.Join(dir, DirState), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// The folder vanished (unmounted volume, operator mistake).
	if err := os.Rename(filepath.Join(dir, DirJournal), filepath.Join(dir, "gone")); err != nil {
		t.Fatal(err)
	}
	if err := s.Health(); err == nil {
		t.Error("Health passes without the journal folder")
	}
	if err := os.Rename(filepath.Join(dir, "gone"), filepath.Join(dir, DirJournal)); err != nil {
		t.Fatal(err)
	}
	if err := s.Health(); err != nil {
		t.Errorf("Health after the folder came back: %v", err)
	}
}

// TestHealthAsAnotherUser drops privileges in a child process, because the
// build runs tests as root and root ignores file modes.
func TestHealthAsAnotherUser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to switch user; the unprivileged case is in TestHealth")
	}
	// t.TempDir and the test binary's own folder are closed to other users,
	// so both the binary and the data folder go into a folder that is open.
	base, err := os.MkdirTemp("", "store-health-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(base)
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "store.test")
	if err := os.WriteFile(bin, self, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "data")
	s := openStore(t, dir, Options{})
	if err := s.Health(); err != nil {
		t.Fatalf("Health as the owner: %v", err)
	}
	_ = s.Close()

	// The data folder is 0700 and owned by root: user 65534 may not write.
	cmd := exec.Command(bin, "-test.run=^TestHealthProbeHelper$", "-test.v")
	cmd.Dir = base
	cmd.Env = []string{envDir + "=" + dir, envArg + "=nobody"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "not writable as expected") {
		t.Errorf("probe as another user: %v\n%s", err, out)
	}
}

// TestHealthProbeHelper is the body of TestHealthAsAnotherUser's child.
func TestHealthProbeHelper(t *testing.T) {
	if os.Getenv(envArg) != "nobody" {
		t.Skip("helper of TestHealthAsAnotherUser")
	}
	dir := os.Getenv(envDir)
	for _, name := range []string{".", DirState} {
		if err := writable(dir, name); err == nil {
			t.Fatalf("%s of a 0700 folder owned by root counts as writable for uid %d", name, os.Geteuid())
		}
	}
	t.Log("not writable as expected")
}

// FuzzNames: whatever the name, a write either is refused or lands exactly
// at that clean, relative path inside the data folder; nothing ever appears
// or changes outside it.
func FuzzNames(f *testing.F) {
	base := f.TempDir()
	outside, dir := filepath.Join(base, "outside"), filepath.Join(base, "data")
	if err := os.Mkdir(outside, 0o700); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600); err != nil {
		f.Fatal(err)
	}
	s, err := Open(dir, plenty)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = s.Close() })
	if err := os.Symlink(outside, filepath.Join(dir, "media", "out")); err != nil {
		f.Fatal(err)
	}
	for _, seed := range []string{
		"tree.ged", "state/accounts.json", "media/0a1b.jpg", "cache/ab/cd/t.jpg", "logs/audit.jsonl.1",
		"../outside/secret.txt", "media/../../outside/x", "/etc/passwd", "media/out/secret.txt", "media/out/new",
		"state//x", "state/./x", "./state/x", "state/x/", `state\x`, "state/\x00", ".lock", "media/.tmp-1",
		"media", "unknown/x", "", ".", "..", "média/x", "media/é ő ű.jpg", "media/\xff", "a/../media/x",
		"media/x/../../../outside/secret.txt", "media/....//x", "media/..x", "media/x..", "//media/x", "media/a:b",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		err := s.WriteFile(name, []byte("fuzz"))
		if err == nil {
			clean := filepath.Join(dir, filepath.FromSlash(name))
			rel, relErr := filepath.Rel(dir, clean)
			if relErr != nil || rel != filepath.FromSlash(name) || strings.HasPrefix(rel, "..") || filepath.IsAbs(name) {
				t.Fatalf("WriteFile accepted %q, which is not a clean path inside the data folder", name)
			}
			info, statErr := os.Lstat(clean)
			if statErr != nil || !info.Mode().IsRegular() || info.Size() != 4 || info.Mode().Perm() != fileMode {
				t.Fatalf("WriteFile(%q) succeeded but the file is not there as written: %v, %v", name, info, statErr)
			}
			if err := s.Remove(name); err != nil {
				t.Fatalf("Remove(%q) after a successful write: %v", name, err)
			}
		}
		if got := onDisk(t, outside); len(got) != 1 || got["secret.txt"] != 6 {
			t.Fatalf("after WriteFile(%q) the folder outside holds %v", name, got)
		}
		if entries, err := os.ReadDir(base); err != nil || len(entries) != 2 {
			t.Fatalf("after WriteFile(%q) the parent folder holds %v (%v)", name, entries, err)
		}
	})
}
