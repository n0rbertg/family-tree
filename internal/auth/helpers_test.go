package auth

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"familytree/internal/store"
)

// t0 is when the tests start.
var t0 = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

const (
	day = 24 * time.Hour

	// testPassword passes CheckPassword; wrongPassword is another one.
	testPassword  = "lila tehén repül az égen"
	wrongPassword = "zöld macska úszik a tóban"

	uaWindows = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"
	uaPixel   = "Mozilla/5.0 (Linux; Android 16; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Mobile Safari/537.36"
	uaIPhone  = "Mozilla/5.0 (iPhone; CPU iPhone OS 26_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.1 Mobile/15E148 Safari/604.1"
)

// cheapArgon keeps the tests fast; one test uses the real parameters.
var cheapArgon = Argon2Params{Time: 1, MemoryKiB: 16, Threads: 1}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// env is a data folder with a service on it, a clock to set and a disk that
// can be declared full.
type env struct {
	t     *testing.T
	dir   string
	st    *store.Store
	svc   *Service
	clock *fakeClock
	free  atomic.Int64
	opt   Options
}

const diskFloor = 1 << 20

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, dir: t.TempDir(), clock: &fakeClock{t: t0}}
	e.free.Store(1 << 30)
	e.opt = Options{Now: e.clock.Now, Argon2: cheapArgon, Logger: slog.New(slog.DiscardHandler)}
	e.open()
	t.Cleanup(e.close)
	return e
}

func (e *env) open() {
	e.t.Helper()
	st, err := store.Open(e.dir, store.Options{
		MinFree:  diskFloor,
		DiskFree: func() (int64, error) { return e.free.Load(), nil },
	})
	if err != nil {
		e.t.Fatal(err)
	}
	svc, err := Open(st, e.opt)
	if err != nil {
		e.t.Fatal(err)
	}
	e.st, e.svc = st, svc
}

func (e *env) close() {
	if e.svc != nil {
		_ = e.svc.Close()
		_ = e.st.Close()
		e.svc, e.st = nil, nil
	}
}

// reopen is a restart of the server.
func (e *env) reopen() {
	e.t.Helper()
	e.close()
	e.open()
}

// diskFull makes the store refuse every write, or accept them again.
func (e *env) diskFull(full bool) {
	if full {
		e.free.Store(0)
	} else {
		e.free.Store(1 << 30)
	}
}

// member is an account with one signed-in device.
type member struct {
	acc    Account
	cookie string
	id     *Identity
}

func (m member) actor() Actor { return m.id.Actor() }

func (e *env) redeem(token, ua, current string) RedeemResult {
	e.t.Helper()
	res, err := e.svc.Redeem(RedeemInput{Token: token, UserAgent: ua, Current: current})
	if err != nil {
		e.t.Fatalf("Redeem: %v", err)
	}
	return res
}

// signIn redeems an invite on a new device and returns the cookie value.
func (e *env) signIn(token, ua string) string {
	e.t.Helper()
	res := e.redeem(token, ua, "")
	if res.Outcome != RedeemOK || res.Token == "" || res.Identity == nil {
		e.t.Fatalf("sign-in: outcome %q, token set %v", res.Outcome, res.Token != "")
	}
	return res.Token
}

func (e *env) auth(cookie string) *Identity {
	e.t.Helper()
	id, err := e.svc.Authenticate(cookie)
	if err != nil {
		e.t.Fatalf("Authenticate: %v", err)
	}
	return id
}

func (e *env) noSession(cookie string) {
	e.t.Helper()
	if id, err := e.svc.Authenticate(cookie); !errors.Is(err, ErrNoSession) || id != nil {
		e.t.Fatalf("Authenticate = %v, %v; want ErrNoSession", id, err)
	}
}

// admin creates the first administrator from the command line, signs them
// in on a desktop, sets the admin password and so opens the admin window.
func (e *env) admin() member {
	e.t.Helper()
	acc, inv, err := e.svc.Bootstrap(NewAccount{Name: "Teszt Elek"})
	if err != nil {
		e.t.Fatal(err)
	}
	cookie := e.signIn(inv.Token, uaWindows)
	id, err := e.svc.SetPassword(context.Background(), cookie, "", testPassword)
	if err != nil {
		e.t.Fatal(err)
	}
	return member{acc: acc, cookie: cookie, id: id}
}

// stepUp opens the admin window again (the clock has moved on).
func (e *env) stepUp(m *member) {
	e.t.Helper()
	id, err := e.svc.StepUp(context.Background(), m.cookie, testPassword)
	if err != nil {
		e.t.Fatalf("StepUp: %v", err)
	}
	m.id = id
}

// invite creates an account from the command line without signing it in.
func (e *env) invite(name string, role Role) (Account, Invite) {
	e.t.Helper()
	acc, inv, err := e.svc.CreateAccount(CLI(), NewAccount{Name: name, Role: role})
	if err != nil {
		e.t.Fatal(err)
	}
	return acc, inv
}

// join creates an account and signs it in on one device.
func (e *env) join(name string, role Role, ua string) (member, Invite) {
	e.t.Helper()
	acc, inv := e.invite(name, role)
	cookie := e.signIn(inv.Token, ua)
	return member{acc: acc, cookie: cookie, id: e.auth(cookie)}, inv
}

func (e *env) status(id string) AccountStatus {
	e.t.Helper()
	st, ok := e.svc.AccountStatus(id)
	if !ok {
		e.t.Fatalf("no account %s", id)
	}
	return st
}

// stateBytes returns state/auth.json as it is on disk.
func (e *env) stateBytes() []byte {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.dir, "state", "auth.json"))
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

// allFiles returns the content of every file in the data folder by path.
func (e *env) allFiles() map[string][]byte {
	e.t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(e.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(e.dir, path)
		out[rel] = b
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) audit(q AuditQuery) []AuditEntry {
	e.t.Helper()
	out, err := e.svc.AuditLog(q)
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// lastAudit returns the newest audit entry of an event.
func (e *env) lastAudit(event string) AuditEntry {
	e.t.Helper()
	out := e.audit(AuditQuery{Event: event, Limit: 1})
	if len(out) == 0 {
		e.t.Fatalf("no audit entry %q", event)
	}
	return out[0]
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v; want %v", err, want)
	}
}

func wantOutcome(t *testing.T, res RedeemResult, want RedeemOutcome) {
	t.Helper()
	if res.Outcome != want {
		t.Fatalf("outcome = %q; want %q", res.Outcome, want)
	}
}
