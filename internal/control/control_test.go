package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"familytree/internal/auth"
	"familytree/internal/store"
)

const (
	publicURL    = "https://csaladfa.example.org"
	testPassword = "lila tehén repül az égen"
	userAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"
)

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

// site is a data folder with the accounts open on it and, after serve, a
// control channel in a short folder of its own (a unix socket path holds
// about a hundred bytes; t.TempDir can be longer).
type site struct {
	t      *testing.T
	data   string
	st     *store.Store
	auth   *auth.Service
	logs   *syncBuffer
	log    *slog.Logger
	socket string
	srv    *Server
	stop   context.CancelFunc
	done   chan error
}

func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ftc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func newSite(t *testing.T) *site {
	t.Helper()
	s := &site{t: t, data: t.TempDir(), logs: &syncBuffer{}}
	s.log = slog.New(slog.NewTextHandler(s.logs, nil))
	s.socket = filepath.Join(socketDir(t), "run", "control.sock")
	if err := os.Mkdir(filepath.Dir(filepath.Dir(s.socket)), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		t.Fatal(err)
	}
	s.open()
	t.Cleanup(s.close)
	return s
}

func (s *site) open() {
	s.t.Helper()
	st, err := store.Open(s.data, store.Options{MinFree: -1})
	if err != nil {
		s.t.Fatal(err)
	}
	svc, err := auth.Open(st, auth.Options{
		Argon2: auth.Argon2Params{Time: 1, MemoryKiB: 16, Threads: 1},
		Logger: s.log,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.st, s.auth = st, svc
}

func (s *site) close() {
	s.stopServing()
	if s.auth != nil {
		_ = s.auth.Close()
		_ = s.st.Close()
		s.auth, s.st = nil, nil
	}
}

func (s *site) options() Options {
	return Options{Socket: s.socket, Auth: s.auth, PublicURL: publicURL, Logger: s.log}
}

// serve starts the control channel.
func (s *site) serve() {
	s.t.Helper()
	srv, err := Listen(s.options())
	if err != nil {
		s.t.Fatalf("Listen: %v", err)
	}
	s.serveOn(srv)
}

func (s *site) serveOn(srv *Server) {
	ctx, cancel := context.WithCancel(context.Background())
	s.srv, s.stop, s.done = srv, cancel, make(chan error, 1)
	go func(done chan error) { done <- srv.Serve(ctx) }(s.done)
}

func (s *site) stopServing() {
	if s.stop == nil {
		return
	}
	s.stop()
	select {
	case err := <-s.done:
		if err != nil {
			s.t.Errorf("Serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		s.t.Error("the control channel did not stop")
	}
	s.stop = nil
}

func (s *site) client() Client { return Client{Socket: s.socket} }

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return c
}

// token returns the token of a link after checking the link's shape.
func token(t *testing.T, link string) string {
	t.Helper()
	tok, ok := strings.CutPrefix(link, publicURL+"/join#")
	if !ok || len(tok) != 43 || strings.ContainsAny(tok, "/?#&= ") {
		t.Fatalf("the link is not %s/join#<43 characters>: %q", publicURL, link)
	}
	return tok
}

// join redeems a link the way POST /api/join does and returns the outcome
// and the session.
func (s *site) join(link string) (auth.RedeemOutcome, string, *auth.Identity) {
	s.t.Helper()
	res, err := s.auth.Redeem(auth.RedeemInput{Token: token(s.t, link), UserAgent: userAgent})
	if err != nil {
		s.t.Fatalf("Redeem: %v", err)
	}
	return res.Outcome, res.Token, res.Identity
}

// auditHas reports whether the audit log has an entry of the command line
// with this event and target.
func (s *site) auditHas(event, target string) bool {
	s.t.Helper()
	entries, err := s.auth.AuditLog(auth.AuditQuery{Limit: 1000, Event: event})
	if err != nil {
		s.t.Fatal(err)
	}
	for _, e := range entries {
		if e.Actor == "cli" && e.Target == target && e.Outcome == auth.OutcomeOK {
			return true
		}
	}
	return false
}

// nothingWrittenDown fails the test if one of the secrets or names is in
// the server log, the audit log or any file of the data folder.
func (s *site) nothingWrittenDown(what map[string]string) {
	s.t.Helper()
	check := func(where, content string) {
		for label, value := range what {
			if value != "" && strings.Contains(content, value) {
				s.t.Errorf("%s is in %s", label, where)
			}
		}
	}
	check("the server log", s.logs.String())
	err := filepath.WalkDir(s.data, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(s.data, path)
		for label, value := range what {
			// The display name of an account belongs in the state file.
			if label == "name" && rel == filepath.FromSlash(auth.StateFile) {
				continue
			}
			if value != "" && bytes.Contains(raw, []byte(value)) {
				s.t.Errorf("%s is in %s", label, rel)
			}
		}
		return nil
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

// editAccounts changes every account in the state file, between two runs:
// what a damaged or hand-edited file looks like to the next start.
func (s *site) editAccounts(fn func(acc map[string]any)) {
	s.t.Helper()
	file := filepath.Join(s.data, filepath.FromSlash(auth.StateFile))
	raw, err := os.ReadFile(file)
	if err != nil {
		s.t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		s.t.Fatal(err)
	}
	accounts, _ := doc["accounts"].([]any)
	if len(accounts) == 0 {
		s.t.Fatalf("the state file has no accounts:\n%s", raw)
	}
	for _, a := range accounts {
		fn(a.(map[string]any))
	}
	if raw, err = json.Marshal(doc); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// --- the socket -------------------------------------------------------------------

func TestSocketIsPrivate(t *testing.T) {
	s := newSite(t)
	// The widest umask there is: the modes must not depend on it.
	old := syscall.Umask(0)
	s.serve()
	syscall.Umask(old)

	info, err := os.Lstat(s.socket)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&fs.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
		t.Errorf("the socket: mode %v, want a socket with 0600", info.Mode())
	}
	dir, err := os.Lstat(filepath.Dir(s.socket))
	if err != nil {
		t.Fatal(err)
	}
	if !dir.IsDir() || dir.Mode().Perm() != 0o700 {
		t.Errorf("the socket's folder: mode %v, want a folder with 0700", dir.Mode())
	}
	if st := dir.Sys().(*syscall.Stat_t); st.Uid != uint32(os.Geteuid()) {
		t.Errorf("the socket's folder belongs to uid %d", st.Uid)
	}
	if s.srv.ln.Addr().Network() != "unix" {
		t.Errorf("the control channel listens on %q", s.srv.ln.Addr().Network())
	}
	if _, err := s.client().Accounts(ctx(t)); err != nil {
		t.Errorf("a command over the socket: %v", err)
	}

	// Stopping removes the socket; a command then says that nothing runs.
	s.stopServing()
	if _, err := os.Lstat(s.socket); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the socket after the stop: %v, want it gone", err)
	}
	if _, err := s.client().Accounts(ctx(t)); !errors.Is(err, ErrNotRunning) {
		t.Errorf("a command after the stop: %v, want ErrNotRunning", err)
	}
}

func TestListenRefusesAFolderThatIsNotPrivate(t *testing.T) {
	s := newSite(t)
	base := filepath.Dir(filepath.Dir(s.socket))

	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []fs.FileMode{0o750, 0o705, 0o701, 0o777, 0o777 | fs.ModeSticky} {
		if err := os.Chmod(open, mode); err != nil {
			t.Fatal(err)
		}
		o := s.options()
		o.Socket = filepath.Join(open, "control.sock")
		if srv, err := Listen(o); err == nil {
			_ = srv.Close()
			t.Errorf("Listen in a folder with mode %v succeeded", mode)
		} else if !strings.Contains(err.Error(), "open to other users") {
			t.Errorf("Listen in a folder with mode %v: %v", mode, err)
		}
		// The folder is not ours to tighten.
		if info, _ := os.Stat(open); info.Mode().Perm() == 0o700 {
			t.Errorf("Listen changed the mode of a folder it did not create")
		}
	}

	// A symbolic link to a private folder is still not the folder.
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	o := s.options()
	o.Socket = filepath.Join(link, "control.sock")
	if srv, err := Listen(o); err == nil {
		_ = srv.Close()
		t.Error("Listen through a symbolic link succeeded")
	} else if !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("Listen through a symbolic link: %v", err)
	}

	// A folder whose parent is missing is not created level by level.
	o.Socket = filepath.Join(base, "a", "b", "control.sock")
	if srv, err := Listen(o); err == nil {
		_ = srv.Close()
		t.Error("Listen created more than one level of folders")
	}

	// Paths that are not a clean absolute path.
	for _, bad := range []string{"", "control.sock", "127.0.0.1:9000", real + "/../real/control.sock"} {
		o.Socket = bad
		if srv, err := Listen(o); err == nil {
			_ = srv.Close()
			t.Errorf("Listen(%q) succeeded", bad)
		}
	}

	if os.Geteuid() != 0 {
		t.Log("not root: the folder of another user cannot be made, that case is skipped")
		return
	}
	other := filepath.Join(base, "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(other, 12345, 12345); err != nil {
		t.Fatal(err)
	}
	o.Socket = filepath.Join(other, "control.sock")
	if srv, err := Listen(o); err == nil {
		_ = srv.Close()
		t.Error("Listen in another user's folder succeeded")
	} else if !strings.Contains(err.Error(), "another user") {
		t.Errorf("Listen in another user's folder: %v", err)
	}
}

// staleSocket leaves a socket file behind the way a killed server does.
func staleSocket(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&fs.ModeSocket == 0 {
		t.Fatalf("no stale socket was left: %v", err)
	}
}

func TestListenRemovesAStaleSocket(t *testing.T) {
	s := newSite(t)
	staleSocket(t, s.socket)
	if _, err := s.client().Accounts(ctx(t)); !errors.Is(err, ErrNotRunning) {
		t.Errorf("a command on a stale socket: %v, want ErrNotRunning", err)
	}
	s.serve()
	if _, err := s.client().Accounts(ctx(t)); err != nil {
		t.Errorf("a command after a start over a stale socket: %v", err)
	}
	if info, err := os.Lstat(s.socket); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the new socket: %v %v", info, err)
	}
	if !strings.Contains(s.logs.String(), "removed the socket an earlier run left behind") {
		t.Errorf("the log does not mention the stale socket:\n%s", s.logs)
	}
}

func TestListenLeavesALiveSocketAndOtherFilesAlone(t *testing.T) {
	s := newSite(t)
	s.serve()
	if _, err := s.client().Invite(ctx(t), InviteRequest{}); err != nil {
		t.Fatal(err)
	}

	// A second server on the same socket does not take it away.
	if srv, err := Listen(s.options()); !errors.Is(err, ErrInUse) {
		if err == nil {
			_ = srv.Close()
		}
		t.Fatalf("a second Listen on a live socket: %v, want ErrInUse", err)
	}
	if list, err := s.client().Accounts(ctx(t)); err != nil || len(list.Accounts) != 1 {
		t.Errorf("the first server after the second one's attempt: %+v %v", list, err)
	}

	// Something that is not a socket is not removed.
	file := filepath.Join(filepath.Dir(s.socket), "notes.txt")
	if err := os.WriteFile(file, []byte("fontos"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := s.options()
	o.Socket = file
	if srv, err := Listen(o); err == nil {
		_ = srv.Close()
		t.Fatal("Listen on the path of a file succeeded")
	} else if !strings.Contains(err.Error(), "not a socket") {
		t.Errorf("Listen on the path of a file: %v", err)
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "fontos" {
		t.Errorf("the file was touched: %q %v", raw, err)
	}
}

func TestConnectionsOfOtherUsersAreHungUpOn(t *testing.T) {
	s := newSite(t)
	srv, err := Listen(s.options())
	if err != nil {
		t.Fatal(err)
	}
	// The default lets this process's own user and root in, nobody else.
	own := uint32(os.Geteuid())
	for uid, want := range map[uint32]bool{own: true, 0: true, own + 1: own+1 == 0, 33: own == 33, 65533: own == 65533} {
		if got := srv.allowPeer(uid); got != want {
			t.Errorf("allowPeer(%d) = %v, want %v (own uid %d)", uid, got, want, own)
		}
	}
	// What happens to a peer that is not let in: pretend this process is one.
	var asked []uint32
	var mu sync.Mutex
	srv.allowPeer = func(uid uint32) bool {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, uid)
		return false
	}
	s.serveOn(srv)
	if _, err := s.client().Invite(ctx(t), InviteRequest{}); err == nil {
		t.Fatal("a command from a user who is not let in was answered")
	}
	mu.Lock()
	if len(asked) == 0 || asked[0] != own {
		t.Errorf("the peer's user id as the server saw it: %v, want %d", asked, own)
	}
	mu.Unlock()
	if s.auth.Initialised() {
		t.Error("the refused command created an account")
	}
	if !strings.Contains(s.logs.String(), "the peer runs as another user") {
		t.Errorf("the refusal is not in the log:\n%s", s.logs)
	}
}

// --- the commands -----------------------------------------------------------------

func TestInviteBootstrapsOnceAndThenRenews(t *testing.T) {
	s := newSite(t)
	s.serve()
	c := s.client()

	if list, err := c.Accounts(ctx(t)); err != nil || len(list.Accounts) != 0 {
		t.Fatalf("a new site: %+v %v", list, err)
	}
	// An account cannot be named before there is one.
	var ce *Error
	if _, err := c.Invite(ctx(t), InviteRequest{Account: "a0123456789"}); !errors.As(err, &ce) || ce.Code != CodeNoAccounts {
		t.Errorf("invite for an account on a new site: %v, want %s", err, CodeNoAccounts)
	}

	first, err := c.Invite(ctx(t), InviteRequest{Name: "  Szabó   Etelka ", Lang: "en"})
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if !first.Created || first.Promoted || first.Account.Name != "Szabó Etelka" || first.Account.Role != "admin" ||
		first.Account.HasPassword || first.Account.Devices != 0 {
		t.Errorf("bootstrap: %+v", first)
	}
	if want := time.Now().Add(auth.InviteTTL); first.Expires.Before(want.Add(-time.Minute)) || first.Expires.After(want.Add(time.Minute)) {
		t.Errorf("the link waits until %v, want about %v", first.Expires, want)
	}
	if acc, ok := s.auth.Account(first.Account.ID); !ok || acc.Lang != "en" || acc.CreatedBy != "cli" || acc.Role != auth.RoleAdmin {
		t.Errorf("the account as stored: %+v", acc)
	}
	if !s.auditHas(auth.EventBootstrap, first.Account.ID) {
		t.Error("the bootstrap is not in the audit log")
	}

	// A second attempt does not make a second first administrator: it
	// renews the link of the one there is, and the name it brings is
	// ignored.
	second, err := c.Invite(ctx(t), InviteRequest{Name: "Bodnár Ottó"})
	if err != nil {
		t.Fatalf("second invite: %v", err)
	}
	if second.Created || second.Account.ID != first.Account.ID || second.Account.Name != "Szabó Etelka" || second.Link == first.Link {
		t.Errorf("second invite: %+v (first %+v)", second, first)
	}
	if n := len(s.auth.Accounts()); n != 1 {
		t.Fatalf("%d accounts after two invites, want 1", n)
	}
	if !s.auditHas(auth.EventRecovery, first.Account.ID) {
		t.Error("the renewed invite is not in the audit log")
	}
	// The earlier link is dead, the new one signs the administrator in.
	if outcome, _, _ := s.join(first.Link); outcome != auth.RedeemExpired {
		t.Errorf("the replaced link: outcome %q, want %q", outcome, auth.RedeemExpired)
	}
	outcome, _, id := s.join(second.Link)
	if outcome != auth.RedeemOK || id.Account.ID != first.Account.ID || id.Account.Role != auth.RoleAdmin {
		t.Fatalf("the new link: outcome %q, identity %+v", outcome, id)
	}
	list, err := c.Accounts(ctx(t))
	if err != nil || len(list.Accounts) != 1 || list.Accounts[0].Devices != 1 || list.Accounts[0].LastSeen.IsZero() {
		t.Errorf("the list after signing in: %+v %v", list, err)
	}

	s.nothingWrittenDown(map[string]string{
		"the first token":  token(t, first.Link),
		"the second token": token(t, second.Link),
		"name":             "Szabó Etelka",
		"the ignored name": "Bodnár Ottó",
	})
	// The control channel says what it did, by account id.
	if !strings.Contains(s.logs.String(), "the first administrator account was created") || !strings.Contains(s.logs.String(), first.Account.ID) {
		t.Errorf("the log does not record the bootstrap:\n%s", s.logs)
	}
}

func TestConcurrentBootstrapMakesOneAccount(t *testing.T) {
	s := newSite(t)
	s.serve()
	const n = 12
	results := make([]InviteResult, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = s.client().Invite(ctx(t), InviteRequest{Name: fmt.Sprintf("Admin %d", i)})
		}()
	}
	wg.Wait()
	created := 0
	ids := map[string]bool{}
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("invite %d: %v", i, errs[i])
		}
		ids[results[i].Account.ID] = true
		if results[i].Created {
			created++
		}
	}
	if created != 1 || len(ids) != 1 || len(s.auth.Accounts()) != 1 {
		t.Errorf("%d concurrent invites on a new site: %d created, %d different accounts, %d stored; want 1, 1, 1",
			n, created, len(ids), len(s.auth.Accounts()))
	}
	// Exactly one link works: the one issued last.
	working := 0
	for i := range n {
		if outcome, _, _ := s.join(results[i].Link); outcome == auth.RedeemOK {
			working++
		}
	}
	if working != 1 {
		t.Errorf("%d of the %d links work, want 1", working, n)
	}
}

// adminSession bootstraps a site and signs its administrator in with the
// admin window open (a password set).
func adminSession(t *testing.T, s *site) (InviteResult, *auth.Identity, string) {
	t.Helper()
	res, err := s.client().Invite(ctx(t), InviteRequest{Name: "Szabó Etelka"})
	if err != nil {
		t.Fatal(err)
	}
	outcome, cookie, _ := s.join(res.Link)
	if outcome != auth.RedeemOK {
		t.Fatalf("join: %q", outcome)
	}
	id, err := s.auth.SetPassword(ctx(t), cookie, "", testPassword)
	if err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	return res, id, cookie
}

func TestInviteWithSeveralAdministrators(t *testing.T) {
	s := newSite(t)
	s.serve()
	c := s.client()
	first, id, _ := adminSession(t, s)

	other, _, err := s.auth.CreateAccount(id.Actor(), auth.NewAccount{Name: "Bodnár Ottó", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	editor, _, err := s.auth.CreateAccount(id.Actor(), auth.NewAccount{Name: "Vadász Ilka"})
	if err != nil {
		t.Fatal(err)
	}
	gone, _, err := s.auth.CreateAccount(id.Actor(), auth.NewAccount{Name: "Rigó Benedek", Role: auth.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.auth.SetDisabled(id.Actor(), gone.ID, true); err != nil {
		t.Fatal(err)
	}

	// Without an account the command must not guess: it lists the
	// administrators who can sign in, and nobody else.
	var ce *Error
	_, err = c.Invite(ctx(t), InviteRequest{})
	if !errors.As(err, &ce) || ce.Code != CodeChooseAccount {
		t.Fatalf("invite with two administrators: %v, want %s", err, CodeChooseAccount)
	}
	if len(ce.Accounts) != 2 || ce.Accounts[0].ID != first.Account.ID || ce.Accounts[1].ID != other.ID ||
		ce.Accounts[0].Name != "Szabó Etelka" || ce.Accounts[1].Name != "Bodnár Ottó" || !ce.Accounts[0].HasPassword {
		t.Errorf("the administrators offered: %+v", ce.Accounts)
	}

	res, err := c.Invite(ctx(t), InviteRequest{Account: other.ID})
	if err != nil || res.Account.ID != other.ID || res.Created || res.Promoted {
		t.Fatalf("invite for the second administrator: %+v %v", res, err)
	}
	if outcome, _, who := s.join(res.Link); outcome != auth.RedeemOK || who.Account.ID != other.ID {
		t.Errorf("the second administrator's link: %q %+v", outcome, who)
	}

	// The first administrator's device stays signed in through all this.
	if list, err := c.Accounts(ctx(t)); err != nil || len(list.Accounts) != 4 || list.Accounts[0].Devices != 1 {
		t.Errorf("the list: %+v %v", list, err)
	}

	for _, tc := range []struct {
		name, account, code string
	}{
		{"an editor", editor.ID, CodeNotAdmin},
		{"a disabled administrator", gone.ID, CodeDisabled},
		{"nobody", "a0000000000", CodeNotFound},
		{"something that is no id", "../../etc/passwd", CodeNotFound},
	} {
		if _, err := c.Invite(ctx(t), InviteRequest{Account: tc.account}); !errors.As(err, &ce) || ce.Code != tc.code {
			t.Errorf("invite for %s: %v, want %s", tc.name, err, tc.code)
		}
		if _, err := c.ResetPassword(ctx(t), ResetRequest{Account: tc.account}); !errors.As(err, &ce) || ce.Code != tc.code {
			t.Errorf("reset-password for %s: %v, want %s", tc.name, err, tc.code)
		}
	}
	// None of the refusals changed anything: the editor is an editor, the
	// disabled account is disabled and has no invite that works.
	if acc, _ := s.auth.Account(editor.ID); acc.Role != auth.RoleEditor {
		t.Errorf("the editor after the refusals: %+v", acc)
	}
	if acc, _ := s.auth.AccountStatus(gone.ID); !acc.Disabled || (acc.Invite != nil && acc.Invite.State != auth.InviteEnded) {
		t.Errorf("the disabled administrator after the refusals: %+v %+v", acc, acc.Invite)
	}
}

func TestResetPassword(t *testing.T) {
	s := newSite(t)
	s.serve()
	c := s.client()
	first, _, cookie := adminSession(t, s)
	id := first.Account.ID

	// A second device, and an invite that is still waiting.
	renewed, err := c.Invite(ctx(t), InviteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if outcome, _, _ := s.join(renewed.Link); outcome != auth.RedeemOK {
		t.Fatalf("second device: %q", outcome)
	}
	waiting, err := c.Invite(ctx(t), InviteRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := s.auth.AccountStatus(id); !st.HasPassword || st.Devices != 2 {
		t.Fatalf("before the reset: %+v", st)
	}

	var ce *Error
	if _, err := c.ResetPassword(ctx(t), ResetRequest{}); !errors.As(err, &ce) || ce.Code != CodeInvalidInput || ce.Field != "account" {
		t.Errorf("reset-password without an account: %v", err)
	}

	res, err := c.ResetPassword(ctx(t), ResetRequest{Account: id})
	if err != nil {
		t.Fatalf("reset-password: %v", err)
	}
	if !res.HadPassword || res.SignedOut != 2 || res.Account.ID != id || res.Account.HasPassword || res.Account.Devices != 0 {
		t.Errorf("reset-password: %+v", res)
	}
	// The password is gone, every device is signed out, and no earlier
	// link works: the only way to a session, and so to a new password, is
	// the link of this answer.
	if st, _ := s.auth.AccountStatus(id); st.HasPassword || st.Devices != 0 {
		t.Errorf("after the reset: %+v", st)
	}
	if _, err := s.auth.Authenticate(cookie); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("the old session after the reset: %v, want ErrNoSession", err)
	}
	if _, err := s.auth.SetPassword(ctx(t), cookie, "", "valami egészen más jelszó ide"); err == nil {
		t.Error("the signed-out device could set the new password")
	}
	for name, link := range map[string]string{"the first": first.Link, "the renewed": renewed.Link, "the waiting": waiting.Link} {
		if outcome, _, _ := s.join(link); outcome != auth.RedeemExpired {
			t.Errorf("%s link after the reset: outcome %q, want %q", name, outcome, auth.RedeemExpired)
		}
	}
	outcome, fresh, who := s.join(res.Link)
	if outcome != auth.RedeemOK || who.Account.ID != id || who.HasPassword || who.StepUp() || !who.CanSetPassword {
		t.Fatalf("the link of the reset: %q %+v", outcome, who)
	}
	// The old password opens nothing; a new one can be set with nothing
	// but the new session.
	if _, err := s.auth.StepUp(ctx(t), fresh, testPassword); !errors.Is(err, auth.ErrNoPassword) {
		t.Errorf("the old password after the reset: %v, want ErrNoPassword", err)
	}
	if who, err := s.auth.SetPassword(ctx(t), fresh, "", "zöld macska úszik a tóban"); err != nil || !who.StepUp() {
		t.Errorf("setting the new password: %+v %v", who, err)
	}

	// One change, one entry: the password, the devices and the invite.
	if !s.auditHas(auth.EventPasswordClear, id) {
		t.Errorf("the audit log has no %q by the command line for the account", auth.EventPasswordClear)
	}

	// Once more, now with the new password set and one device: it works
	// again, and on an account without a password as well.
	again, err := c.ResetPassword(ctx(t), ResetRequest{Account: id})
	if err != nil || !again.HadPassword || again.SignedOut != 1 {
		t.Errorf("a second reset: %+v %v", again, err)
	}
	third, err := c.ResetPassword(ctx(t), ResetRequest{Account: id})
	if err != nil || third.HadPassword || third.SignedOut != 0 {
		t.Errorf("a reset without a password: %+v %v", third, err)
	}
	if outcome, _, _ := s.join(again.Link); outcome != auth.RedeemExpired {
		t.Errorf("the link of the second reset after the third: %q", outcome)
	}

	s.nothingWrittenDown(map[string]string{
		"a token":      token(t, res.Link),
		"the password": testPassword,
	})
}

// A state file that lost its administrators (damaged, or edited by hand:
// the application itself never lets the last one go) has no way out through
// the website. The command line makes a named account the administrator.
func TestInviteWhenNoAdministratorCanSignIn(t *testing.T) {
	s := newSite(t)
	s.serve()
	c := s.client()
	first, id, _ := adminSession(t, s)
	editor, _, err := s.auth.CreateAccount(id.Actor(), auth.NewAccount{Name: "Vadász Ilka"})
	if err != nil {
		t.Fatal(err)
	}

	// Restart on a state file in which the administrator is a viewer.
	s.close()
	s.editAccounts(func(acc map[string]any) {
		if acc["role"] == "admin" {
			acc["role"] = "viewer"
		}
	})
	s.open()
	s.serve()
	if st := s.auth.Status(); st.Accounts != 2 || st.Admins != 0 {
		t.Fatalf("status after the edit: %+v", st)
	}

	// Nobody is chosen for the operator: the answer lists every account.
	var ce *Error
	if _, err := c.Invite(ctx(t), InviteRequest{}); !errors.As(err, &ce) || ce.Code != CodeNoAdmin || len(ce.Accounts) != 2 {
		t.Fatalf("invite without an administrator: %v %+v", err, ce)
	}
	if _, err := c.Invite(ctx(t), InviteRequest{Account: "a0000000000"}); !errors.As(err, &ce) || ce.Code != CodeNotFound {
		t.Errorf("invite for nobody: %v", err)
	}
	// A password cannot be reset on an account that is no administrator,
	// in this state either.
	if _, err := c.ResetPassword(ctx(t), ResetRequest{Account: editor.ID}); !errors.As(err, &ce) || ce.Code != CodeNotAdmin {
		t.Errorf("reset-password for an editor: %v", err)
	}

	res, err := c.Invite(ctx(t), InviteRequest{Account: editor.ID})
	if err != nil || !res.Promoted || res.Created || res.Account.Role != "admin" || res.Account.ID != editor.ID {
		t.Fatalf("invite for the account that is to be the administrator: %+v %v", res, err)
	}
	if outcome, _, who := s.join(res.Link); outcome != auth.RedeemOK || who.Account.Role != auth.RoleAdmin {
		t.Errorf("the promoted account's link: %q %+v", outcome, who)
	}
	if !s.auditHas(auth.EventRoleChange, editor.ID) || !s.auditHas(auth.EventRecovery, editor.ID) {
		t.Error("the promotion is not in the audit log")
	}
	// With an administrator there again, the command promotes nobody.
	if _, err := c.Invite(ctx(t), InviteRequest{Account: first.Account.ID}); !errors.As(err, &ce) || ce.Code != CodeNotAdmin {
		t.Errorf("invite for a viewer once there is an administrator: %v, want %s", err, CodeNotAdmin)
	}
	if acc, _ := s.auth.Account(first.Account.ID); acc.Role != auth.RoleViewer {
		t.Errorf("the viewer was promoted: %+v", acc)
	}
}

// A disabled account that is the only candidate is enabled as well.
func TestInviteEnablesWhenEveryAdministratorIsDisabled(t *testing.T) {
	s := newSite(t)
	s.serve()
	first, _, _ := adminSession(t, s)
	s.close()
	s.editAccounts(func(acc map[string]any) { acc["disabled"] = true })
	s.open()
	s.serve()
	if st := s.auth.Status(); st.Accounts != 1 || st.Admins != 0 {
		t.Fatalf("status after the edit: %+v", st)
	}
	res, err := s.client().Invite(ctx(t), InviteRequest{Account: first.Account.ID})
	if err != nil || !res.Promoted || res.Account.Disabled || res.Account.Role != "admin" {
		t.Fatalf("invite for the disabled administrator: %+v %v", res, err)
	}
	if outcome, _, _ := s.join(res.Link); outcome != auth.RedeemOK {
		t.Errorf("the link: %q", outcome)
	}
	if !s.auditHas(auth.EventAccountEnable, first.Account.ID) {
		t.Error("enabling the account is not in the audit log")
	}
}

// "admin family-link": a family link for an editor or a viewer; an
// administrator is sent to "admin invite", an unknown or disabled account is
// answered with the accounts that can have one.
func TestFamilyLink(t *testing.T) {
	s := newSite(t)
	s.serve()
	c := s.client()
	var ce *Error
	if _, err := c.FamilyLink(ctx(t), FamilyLinkRequest{}); !errors.As(err, &ce) || ce.Code != CodeInvalidInput || ce.Field != "account" {
		t.Errorf("family link without an account: %v", err)
	}
	admin, err := c.Invite(ctx(t), InviteRequest{Name: "Szabó Etelka"})
	if err != nil {
		t.Fatal(err)
	}
	editor, _, err := s.auth.CreateAccount(auth.CLI(), auth.NewAccount{Name: "Vadász Ilka"})
	if err != nil {
		t.Fatal(err)
	}
	viewer, _, err := s.auth.CreateAccount(auth.CLI(), auth.NewAccount{Name: "Kardos Kata", Role: auth.RoleViewer})
	if err != nil {
		t.Fatal(err)
	}
	gone, _, err := s.auth.CreateAccount(auth.CLI(), auth.NewAccount{Name: "Elment Elemér", Role: auth.RoleViewer})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.auth.SetDisabled(auth.CLI(), gone.ID, true); err != nil {
		t.Fatal(err)
	}

	for _, acc := range []auth.Account{editor, viewer} {
		res, err := c.FamilyLink(ctx(t), FamilyLinkRequest{Account: acc.ID})
		if err != nil {
			t.Fatalf("family link for a %s: %v", acc.Role, err)
		}
		if res.Account.ID != acc.ID || res.Account.Role != string(acc.Role) || res.Account.Name != acc.Name {
			t.Errorf("family link: %+v", res)
		}
		if want := time.Now().Add(auth.FamilyInviteTTL); res.Expires.Before(want.Add(-time.Minute)) || res.Expires.After(want.Add(time.Minute)) {
			t.Errorf("the family link works until %v, want about %v", res.Expires, want)
		}
		for i := range 4 {
			if outcome, _, id := s.join(res.Link); outcome != auth.RedeemOK || id.Account.ID != acc.ID {
				t.Fatalf("device %d with the family link: %s", i+1, outcome)
			}
		}
		if !s.auditHas(auth.EventInviteCreate, acc.ID) {
			t.Errorf("the family link for %s is not in the audit log", acc.ID)
		}
		s.nothingWrittenDown(map[string]string{"the token": token(t, res.Link)})
	}

	for _, tc := range []struct {
		account string
		code    string
		listed  bool
	}{
		{admin.Account.ID, CodeIsAdmin, false},
		{"a0000000000", CodeNotFound, true},
		{gone.ID, CodeDisabled, true},
	} {
		_, err := c.FamilyLink(ctx(t), FamilyLinkRequest{Account: tc.account})
		if !errors.As(err, &ce) || ce.Code != tc.code {
			t.Errorf("family link for %s: %v, want %s", tc.account, err, tc.code)
			continue
		}
		var ids []string
		for _, a := range ce.Accounts {
			ids = append(ids, a.ID)
		}
		if want := []string{editor.ID, viewer.ID}; tc.listed != (len(ids) > 0) || tc.listed && !slices.Equal(ids, want) {
			t.Errorf("family link for %s lists %v, want %v", tc.account, ids, want)
		}
	}
	// The administrator's link is untouched by the refusal.
	if outcome, _, _ := s.join(admin.Link); outcome != auth.RedeemOK {
		t.Errorf("the administrator's link after a refused family link: %s", outcome)
	}
}

func TestInviteRefusesBadInput(t *testing.T) {
	s := newSite(t)
	s.serve()
	c := s.client()
	var ce *Error
	for _, tc := range []struct {
		in    InviteRequest
		field string
	}{
		{InviteRequest{Name: strings.Repeat("ő", auth.MaxNameLen+1)}, "name"},
		{InviteRequest{Name: "Kiss‮Anna"}, "name"},
		{InviteRequest{Name: "Kiss Anna", Lang: "de"}, "lang"},
	} {
		if _, err := c.Invite(ctx(t), tc.in); !errors.As(err, &ce) || ce.Code != CodeInvalidInput || ce.Field != tc.field {
			t.Errorf("invite %+v: %v, want %s (%s)", tc.in, err, CodeInvalidInput, tc.field)
		}
	}
	if s.auth.Initialised() {
		t.Fatal("a refused bootstrap created an account")
	}
	// Without a name the first administrator gets the default one.
	res, err := c.Invite(ctx(t), InviteRequest{})
	if err != nil || res.Account.Name != DefaultAdminName {
		t.Errorf("bootstrap without a name: %+v %v", res, err)
	}
	if acc, _ := s.auth.Account(res.Account.ID); acc.Lang != auth.LangHU {
		t.Errorf("the default language: %q", acc.Lang)
	}
}

// raw sends a request over the socket as it is.
func (s *site) raw(method, path, contentType, body string) (int, string) {
	s.t.Helper()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", s.socket)
		},
		DisableKeepAlives: true,
	}}
	req, err := http.NewRequest(method, "http://x"+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if got := resp.Header.Get("Content-Type"); got != "application/json" {
		s.t.Errorf("%s %s: content type %q", method, path, got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		s.t.Errorf("%s %s: cache-control %q", method, path, got)
	}
	return resp.StatusCode, string(out)
}

func TestProtocolIsStrict(t *testing.T) {
	s := newSite(t)
	s.serve()
	for _, tc := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"GET", "/", "", 404, CodeNotFound},
		{"GET", "/v1/invite", "", 404, CodeNotFound},
		{"POST", "/v1/accounts", "{}", 404, CodeNotFound},
		{"GET", "/v2/accounts", "", 404, CodeNotFound},
		{"GET", "/api/me", "", 404, CodeNotFound},
		{"GET", "/healthz", "", 404, CodeNotFound},
		{"POST", "/v1/invite", "", 400, CodeInvalidJSON},
		{"POST", "/v1/invite", "[]", 400, CodeInvalidJSON},
		{"POST", "/v1/invite", `{"role":"admin"}`, 400, CodeInvalidJSON},
		{"POST", "/v1/invite", `{} {}`, 400, CodeInvalidJSON},
		{"POST", "/v1/invite", `{"name":"` + strings.Repeat("a", maxBody) + `"}`, 400, CodeInvalidJSON},
		{"POST", "/v1/reset-password", `{"account":7}`, 400, CodeInvalidJSON},
		{"POST", "/v1/family-link", `{"account":"a0123456789","days":180}`, 400, CodeInvalidJSON},
		{"GET", "/v1/family-link", "", 404, CodeNotFound},
		{"POST", "/v1/reset-password", `{"account":"a0123456789","resetAll":true}`, 400, CodeInvalidJSON},
	} {
		status, body := s.raw(tc.method, tc.path, "application/json", tc.body)
		if status != tc.status || !strings.Contains(body, `"code":"`+tc.code+`"`) {
			t.Errorf("%s %s %.40q: %d %s, want %d %s", tc.method, tc.path, tc.body, status, body, tc.status, tc.code)
		}
	}
	if s.auth.Initialised() {
		t.Error("a refused request created an account")
	}
}

func TestListenNeedsItsOptions(t *testing.T) {
	s := newSite(t)
	for name, mod := range map[string]func(*Options){
		"no auth service": func(o *Options) { o.Auth = nil },
		"no public URL":   func(o *Options) { o.PublicURL = "" },
	} {
		o := s.options()
		mod(&o)
		if srv, err := Listen(o); err == nil {
			_ = srv.Close()
			t.Errorf("Listen with %s succeeded", name)
		}
	}
	if _, err := os.Lstat(s.socket); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused Listen left a socket: %v", err)
	}
}

// The account data could not be read at start: the commands say so instead
// of creating a second set of accounts beside the unreadable one.
func TestCommandsWhenTheAccountDataIsUnavailable(t *testing.T) {
	s := newSite(t)
	s.close()
	file := filepath.Join(s.data, filepath.FromSlash(auth.StateFile))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`{"version":999,"accounts":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.open()
	s.serve()
	if st := s.auth.Status(); st.Unavailable == "" {
		t.Fatalf("the test expects a state file of a newer format to make the accounts unavailable: %+v", st)
	}
	var ce *Error
	if _, err := s.client().Invite(ctx(t), InviteRequest{}); !errors.As(err, &ce) || ce.Code != CodeUnavailable {
		t.Errorf("invite: %v, want %s", err, CodeUnavailable)
	}
	// Neither does the list pass the unreadable accounts off as "there are
	// none yet", nor does a reset look for an account in the void.
	if list, err := s.client().Accounts(ctx(t)); !errors.As(err, &ce) || ce.Code != CodeUnavailable {
		t.Errorf("list: %+v, %v, want %s", list, err, CodeUnavailable)
	}
	if _, err := s.client().ResetPassword(ctx(t), ResetRequest{Account: "a0123456789"}); !errors.As(err, &ce) || ce.Code != CodeUnavailable {
		t.Errorf("reset-password: %v, want %s", err, CodeUnavailable)
	}
	if raw, _ := os.ReadFile(file); string(raw) != `{"version":999,"accounts":[]}` {
		t.Errorf("the unreadable state file was replaced: %s", raw)
	}
}
