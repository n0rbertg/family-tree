package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"familytree/internal/config"
	"familytree/internal/httpd"
	"familytree/internal/store"
	"familytree/internal/tree"
)

const testSecret = "5ec2e7c0ffee5ec2e7c0ffee5ec2e7c0ffee5ec2e7c0ffee5ec2e7c0ffee0002"

func testWeb() fstest.MapFS {
	return fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html lang="hu"><head><meta charset="utf-8">` +
			`<script type="module" crossorigin src="/assets/index-B7dQp_2k.js"></script></head><body></body></html>`)},
		"assets/index-B7dQp_2k.js": {Data: []byte(`console.log("x")`)},
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// instance is one "familytree serve" running inside the test.
type instance struct {
	t    *testing.T
	cfg  config.Config
	logs *syncBuffer
	svc  *tree.Service
	stop context.CancelFunc
	done chan int // receives the exit status
}

// start runs the server on a loopback port of its own over dir. It returns
// once the server listens; when it does not come up, the exit status is on
// inst.done and inst.svc is nil.
func start(t *testing.T, dir string, mod func(*serveOptions)) *instance {
	t.Helper()
	// Every instance has a control socket of its own (admin_test.go).
	return startOn(t, dir, controlSocket(t), mod)
}

// startOn is start with a given path for the control socket.
func startOn(t *testing.T, dir, socket string, mod func(*serveOptions)) *instance {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inst := &instance{t: t, logs: &syncBuffer{}, done: make(chan int, 1)}
	inst.cfg = config.Config{
		Listen:      ln.Addr().String(),
		DataDir:     dir,
		ProxySecret: config.Secret(testSecret),
		Hosts:       []string{"csaladfa.example.org"},
		PublicURL:   "https://csaladfa.example.org",
		QuotaBytes:  64 << 20,
		// No floor: the machine that runs the tests may have a full disk.
		MinFreeBytes:  0,
		ControlSocket: socket,
	}
	ready := make(chan *tree.Service, 1)
	opt := serveOptions{listener: ln, ready: func(svc *tree.Service) { ready <- svc }}
	if mod != nil {
		mod(&opt)
	}
	ctx, cancel := context.WithCancel(context.Background())
	inst.stop = cancel
	log := slog.New(slog.NewTextHandler(inst.logs, nil))
	go func() { inst.done <- runServer(ctx, inst.cfg, testWeb(), log, opt) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-inst.done:
		case <-time.After(10 * time.Second):
			t.Error("the server did not stop")
		}
	})
	select {
	case inst.svc = <-ready:
	case code := <-inst.done:
		inst.done <- code
		_ = ln.Close()
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not come up")
	}
	return inst
}

// healthy asks /healthz the way the container's health check does.
func (i *instance) healthy() error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	return httpd.Probe(ctx, i.cfg)
}

// exit stops the server and returns its exit status.
func (i *instance) exit() int {
	i.t.Helper()
	i.stop()
	select {
	case code := <-i.done:
		i.done <- code
		return code
	case <-time.After(10 * time.Second):
		i.t.Fatal("the server did not stop")
		return -1
	}
}

func named(given, surname string) tree.Facts {
	return tree.Facts{Given: tree.Str(given), Surname: tree.Str(surname)}
}

// seed makes a data folder that holds a tree with one person.
func seed(t *testing.T, dir string) {
	t.Helper()
	st, err := store.Open(dir, store.Options{MinFree: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc, err := tree.Open(st, tree.ServiceOptions{Logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if _, err := svc.StartWithYourself("admin", named("Ilona", "Szűcs")); err != nil {
		t.Fatal(err)
	}
}

func TestServeOpensTheDataFolderAndStopsCleanly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if err := inst.healthy(); err != nil {
		t.Errorf("healthz on a fresh data folder: %v\n%s", err, inst.logs)
	}
	if st := inst.svc.Status(); st.State != tree.StateEmpty || !st.Writable {
		t.Errorf("status of a fresh tree: %+v", st)
	}
	for _, name := range []string{"journal", "state", "snapshots", "media"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("data folder: %s missing or not private (%v)", name, err)
		}
	}
	if !strings.Contains(inst.logs.String(), "tree opened") || !strings.Contains(inst.logs.String(), "state=empty") {
		t.Errorf("the state of the tree is not logged at start:\n%s", inst.logs)
	}

	if code := inst.exit(); code != exitOK {
		t.Errorf("exit status %d after a clean stop\n%s", code, inst.logs)
	}
	if err := inst.healthy(); err == nil {
		t.Error("the stopped server still answers")
	}
	// Everything is closed: the tree refuses, and the folder is free for
	// the next start.
	if _, err := inst.svc.Maintain(); !errors.Is(err, tree.ErrClosed) {
		t.Errorf("the tree service after the stop: %v, want ErrClosed", err)
	}
	st, err := store.Open(dir, store.Options{MinFree: -1})
	if err != nil {
		t.Fatalf("the data folder is still locked after the stop: %v", err)
	}
	_ = st.Close()
	if strings.Contains(inst.logs.String(), testSecret) {
		t.Error("the proxy secret is in the log")
	}
}

func TestSecondInstanceExitsWithAClearMessage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	first := start(t, dir, nil)
	if first.svc == nil {
		t.Fatalf("the first server did not start:\n%s", first.logs)
	}
	second := start(t, dir, nil)
	if second.svc != nil {
		t.Fatal("a second instance started on the same data folder")
	}
	if code := <-second.done; code != exitFailed {
		t.Errorf("exit status of the second instance: %d, want %d", code, exitFailed)
	}
	second.done <- exitFailed
	logs := second.logs.String()
	if !strings.Contains(logs, "another familytree process is already using the data folder") || !strings.Contains(logs, dir) {
		t.Errorf("the second instance does not say why it stopped:\n%s", logs)
	}
	// The first one is not disturbed.
	if err := first.healthy(); err != nil {
		t.Errorf("the first instance after the second one's attempt: %v", err)
	}
	if _, err := first.svc.StartWithYourself("admin", named("Ilona", "Szűcs")); err != nil {
		t.Errorf("a change on the first instance: %v", err)
	}
}

func TestServeDoesNotStartWithoutAUsableDataFolder(t *testing.T) {
	// The data folder's place is taken by a file: nothing can be opened.
	base := t.TempDir()
	file := filepath.Join(base, "data")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	inst := start(t, file, nil)
	if inst.svc != nil {
		t.Fatal("the server started on a file")
	}
	if code := <-inst.done; code != exitFailed {
		t.Errorf("exit status %d, want %d", code, exitFailed)
	}
	inst.done <- exitFailed
	if !strings.Contains(inst.logs.String(), "cannot open the data folder") {
		t.Errorf("no clear message:\n%s", inst.logs)
	}
}

// A tree.ged that cannot be read is no reason not to start: the site comes
// up read-only and says so in the log.
func TestServeComesUpReadOnlyWhenTheTreeNeedsAdmin(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	seed(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "tree.ged"), []byte("ez nem családfa\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if st := inst.svc.Status(); st.State != tree.StateNeedsAdmin || st.Writable {
		t.Errorf("status: %+v, want needs-admin", st)
	}
	// /healthz is about the disk and the data folder (plan, Monitoring);
	// a tree that waits for its administrator is shown inside the site.
	if err := inst.healthy(); err != nil {
		t.Errorf("healthz while the tree needs an administrator: %v", err)
	}
	logs := inst.logs.String()
	if !strings.Contains(logs, "READ-ONLY") || !strings.Contains(logs, "state=needs-admin") {
		t.Errorf("the log does not say that the tree is read-only:\n%s", logs)
	}
	if strings.Contains(logs, "Ilona") || strings.Contains(logs, "Szűcs") {
		t.Errorf("a name is in the log:\n%s", logs)
	}
	if code := inst.exit(); code != exitOK {
		t.Errorf("exit status %d", code)
	}
}

// /healthz answers 503 while the disk is under the floor and while the data
// folder is not writable, and 200 again afterwards.
func TestHealthzFollowsDiskFloorAndDataFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	var free atomic.Int64
	free.Store(10 << 30)
	inst := start(t, dir, func(o *serveOptions) {
		o.storeOptions = func(so *store.Options) {
			so.MinFree = 2 << 30
			so.DiskFree = func() (int64, error) { return free.Load(), nil }
		}
	})
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if err := inst.healthy(); err != nil {
		t.Fatalf("healthz with 10 GB free: %v", err)
	}
	free.Store(2<<30 - 1)
	if err := inst.healthy(); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("healthz with the disk one byte under the floor: %v, want status 503", err)
	}
	if !strings.Contains(inst.logs.String(), "health check failing") || !strings.Contains(inst.logs.String(), "check=store") {
		t.Errorf("the reason for the 503 is not in the log:\n%s", inst.logs)
	}
	// Nothing is written under the floor, and the server stays up.
	if _, err := inst.svc.StartWithYourself("admin", named("Ilona", "Szűcs")); !store.IsFull(err) {
		t.Errorf("a save under the floor: %v, want a storage-full error", err)
	}
	free.Store(10 << 30)
	if err := inst.healthy(); err != nil {
		t.Errorf("healthz with room again: %v", err)
	}
	if _, err := inst.svc.StartWithYourself("admin", named("Ilona", "Szűcs")); err != nil {
		t.Errorf("a save with room again: %v", err)
	}

	if os.Geteuid() == 0 {
		t.Log("running as root: a folder cannot be made unwritable, that half is skipped")
		return
	}
	if err := os.Chmod(filepath.Join(dir, "state"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := inst.healthy(); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("healthz with a data folder that cannot be written: %v, want status 503", err)
	}
	if err := os.Chmod(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := inst.healthy(); err != nil {
		t.Errorf("healthz with the folder writable again: %v", err)
	}
}

// The housekeeping runs when the server starts and then at its interval,
// and stops with the server.
func TestHousekeepingRunsAtStartAndRegularly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	seed(t, dir)
	var runs atomic.Int64
	first := make(chan tree.MaintainReport, 1)
	inst := start(t, dir, func(o *serveOptions) {
		o.maintainEvery = 20 * time.Millisecond
		o.maintained = func(rep tree.MaintainReport, err error) {
			if err != nil {
				t.Errorf("Maintain: %v", err)
			}
			if runs.Add(1) == 1 {
				first <- rep
			}
		}
	})
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	select {
	case rep := <-first:
		// The run at start takes the day's snapshot of the tree.
		if rep.Snapshot == "" {
			t.Errorf("the first run took no snapshot: %+v", rep)
		}
		if _, err := os.Stat(filepath.Join(dir, "snapshots", rep.Snapshot)); err != nil {
			t.Errorf("the snapshot is not on disk: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no housekeeping run at start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for runs.Load() < 4 {
		if time.Now().After(deadline) {
			t.Fatalf("%d housekeeping runs in 5 s at an interval of 20 ms", runs.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(inst.logs.String(), "msg=housekeeping snapshot=") {
		t.Errorf("the snapshot is not in the log:\n%s", inst.logs)
	}
	if code := inst.exit(); code != exitOK {
		t.Errorf("exit status %d", code)
	}
	after := runs.Load()
	time.Sleep(100 * time.Millisecond)
	if n := runs.Load(); n != after {
		t.Errorf("the housekeeping went on after the stop: %d more runs", n-after)
	}
}

// A save that is under way when the stop signal comes is finished before
// the tree and the data folder are closed: the change is in the journal and
// in the file, and the caller is told so.
func TestStopFinishesASaveInFlight(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	seed(t, dir)
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	var home string
	for _, p := range inst.svc.ViewModel().Persons {
		home = p.ID
	}
	entered, release := make(chan struct{}), make(chan struct{})
	saved := make(chan error, 1)
	go func() {
		// What a request handler does. The operation holds the tree for as
		// long as the test wants.
		_, err := inst.svc.Apply("anna", inst.svc.Rev(), func(tr *tree.Tree) (tree.ChangeSet, error) {
			close(entered)
			<-release
			return tr.EditPerson(home, tree.Facts{BirthPlace: tree.Str("Győr")})
		})
		saved <- err
	}()
	<-entered
	inst.stop() // SIGTERM
	select {
	case code := <-inst.done:
		t.Fatalf("the server exited (%d) while a save was in flight", code)
	case <-time.After(300 * time.Millisecond):
	}
	// (The lock on the data folder is still held: nothing was closed under
	// the save.)
	if _, err := store.Open(dir, store.Options{MinFree: -1}); !errors.Is(err, store.ErrLocked) {
		t.Errorf("the data folder during the save: %v, want it locked", err)
	}
	close(release)
	if err := <-saved; err != nil {
		t.Errorf("the save in flight: %v, want it saved", err)
	}
	select {
	case code := <-inst.done:
		inst.done <- code
		if code != exitOK {
			t.Errorf("exit status %d\n%s", code, inst.logs)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not exit after the save")
	}

	// The next start finds the change, and nothing to repair.
	st, err := store.Open(dir, store.Options{MinFree: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	logs := &syncBuffer{}
	svc, err := tree.Open(st, tree.ServiceOptions{Logger: slog.New(slog.NewTextHandler(logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if p, ok := svc.Person(home); !ok || p.BirthPlace != "Győr" {
		t.Errorf("after the restart: %+v, want the change that was in flight", p)
	}
	if status := svc.Status(); status.State != tree.StateReady || status.JournalBadLines != 0 {
		t.Errorf("status after the restart: %+v", status)
	}
	if strings.Contains(logs.String(), "never reached the tree file") || strings.Contains(logs.String(), "changed outside") {
		t.Errorf("the restart had something to repair:\n%s", logs)
	}
}

func TestServeFailsWhenThePortIsTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	dir := filepath.Join(t.TempDir(), "data")
	logs := &syncBuffer{}
	cfg := config.Config{
		Listen:      taken.Addr().String(),
		DataDir:     dir,
		ProxySecret: config.Secret(testSecret),
		Hosts:       []string{"csaladfa.example.org"},
		PublicURL:   "https://csaladfa.example.org",
		QuotaBytes:  64 << 20,
	}
	code := runServer(context.Background(), cfg, testWeb(), slog.New(slog.NewTextHandler(logs, nil)), serveOptions{})
	if code != exitFailed || !strings.Contains(logs.String(), "cannot listen") {
		t.Errorf("exit status %d\n%s", code, logs)
	}
	// Nothing is left locked behind.
	st, err := store.Open(dir, store.Options{MinFree: -1})
	if err != nil {
		t.Fatalf("the data folder is still locked: %v", err)
	}
	_ = st.Close()
}

// api asks the running server the way nginx would and returns the status
// and the body.
func (i *instance) api(method, path, body string) (int, string) {
	i.t.Helper()
	req, err := http.NewRequest(method, "http://"+i.cfg.LoopbackAddr()+path, strings.NewReader(body))
	if err != nil {
		i.t.Fatal(err)
	}
	req.Host = i.cfg.Hosts[0]
	req.Header.Set(httpd.ProxySecretHeader, i.cfg.ProxySecret.Reveal())
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(httpd.RequestHeader, "1")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		i.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, string(raw)
}

// The server that "familytree serve" starts has the API, on the accounts
// and the tree of its data folder.
func TestServeAnswersTheAPI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if status, body := inst.api(http.MethodGet, "/api/public", ""); status != http.StatusOK || !strings.Contains(body, `"initialised":false`) {
		t.Errorf("GET /api/public on a new site: %d %s", status, body)
	}
	if status, body := inst.api(http.MethodGet, "/api/me", ""); status != http.StatusUnauthorized || !strings.Contains(body, `"not-signed-in"`) {
		t.Errorf("GET /api/me without a session: %d %s", status, body)
	}
	if status, body := inst.api(http.MethodGet, "/api/tree", ""); status != http.StatusUnauthorized || !strings.Contains(body, `"not-signed-in"`) {
		t.Errorf("GET /api/tree without a session: %d %s", status, body)
	}
	token := strings.Repeat("A", 43)
	if status, body := inst.api(http.MethodPost, "/api/join", `{"token":"`+token+`"}`); status != http.StatusOK || !strings.Contains(body, `"outcome":"unknown"`) {
		t.Errorf("POST /api/join with a token nobody issued: %d %s", status, body)
	}
	if status, body := inst.api(http.MethodGet, "/api/nothing", ""); status != http.StatusNotFound || !strings.Contains(body, `"not-found"`) {
		t.Errorf("GET /api/nothing: %d %s", status, body)
	}
	if code := inst.exit(); code != exitOK {
		t.Errorf("exit status %d after a clean stop\n%s", code, inst.logs)
	}
	// The accounts' files were opened in this data folder (the log of
	// refusals has the refused join), and nothing of the token is in any
	// log.
	audit, err := os.ReadFile(filepath.Join(dir, "logs", "refused.jsonl"))
	if err != nil || !strings.Contains(string(audit), `"join"`) {
		t.Errorf("the audit log after a refused join: %v\n%s", err, audit)
	}
	if strings.Contains(string(audit), token) || strings.Contains(inst.logs.String(), token) {
		t.Error("the token of the refused join is in a log")
	}
}

// Account data the server could not read is not a healthy site without
// accounts: the health check fails (so a rollout or a rollback notices),
// the page is not told "not set up yet", and the command line does not
// offer to create the first administrator.
func TestAccountDataThatCannotBeReadIsNotAHealthyNewSite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Written by a newer version: left alone and reported as unavailable.
	state := filepath.Join(dir, "state", "auth.json")
	if err := os.WriteFile(state, []byte(`{"version":999,"accounts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if err := inst.healthy(); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("healthz without account data: %v, want status 503", err)
	}
	if !strings.Contains(inst.logs.String(), "health check failing") || !strings.Contains(inst.logs.String(), "check=auth") {
		t.Errorf("the reason for the 503 is not in the log:\n%s", inst.logs)
	}
	if status, body := inst.api(http.MethodGet, "/api/public", ""); status != http.StatusServiceUnavailable ||
		!strings.Contains(body, `"unavailable"`) || strings.Contains(body, "initialised") {
		t.Errorf("GET /api/public without account data: %d %s", status, body)
	}
	for _, args := range [][]string{{"admin", "list"}, {"admin", "invite"}, {"admin", "reset-password", "--account", "a0123456789"}} {
		code, stdout, stderr := inst.cli(args...)
		if code == exitOK || stdout != "" || !strings.Contains(stderr, "could not read its account data") || strings.Contains(stderr, "no accounts yet") {
			t.Errorf("familytree %s: exit %d, stdout %q, stderr %q", strings.Join(args, " "), code, stdout, stderr)
		}
	}
	if raw, _ := os.ReadFile(state); string(raw) != `{"version":999,"accounts":[]}` {
		t.Errorf("the unreadable state file was replaced: %s", raw)
	}
}

// A site with readable account data is healthy, with and without accounts.
func TestHealthzCoversTheAccounts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, func(o *serveOptions) { o.flushEvery = 20 * time.Millisecond })
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if err := inst.healthy(); err != nil {
		t.Fatalf("healthz on a new site: %v", err)
	}
	if code, _, stderr := inst.cli("admin", "invite"); code != exitOK {
		t.Fatalf("admin invite: %d %s", code, stderr)
	}
	// The flush loop has run a few times by now; nothing was waiting.
	time.Sleep(100 * time.Millisecond)
	if err := inst.healthy(); err != nil {
		t.Errorf("healthz with an account: %v", err)
	}
	if strings.Contains(inst.logs.String(), "not on disk yet") {
		t.Errorf("the flush loop reported unsaved changes:\n%s", inst.logs)
	}
}
