package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"familytree/internal/backup"
	"familytree/internal/config"
	"familytree/internal/httpd"
)

// backupCLI runs "familytree <args>" in the server's container with stdin.
func backupCLI(socket string, stdin []byte, args ...string) (code int, stdout []byte, stderr string) {
	env := map[string]string{config.EnvControlSocket: socket}
	var out, errOut bytes.Buffer
	code = runWith(args, func(k string) string { return env[k] }, bytes.NewReader(stdin), &out, &errOut)
	return code, out.Bytes(), errOut.String()
}

type movingClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *movingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *movingClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// unpackBundle writes a bundle into a new folder, as "tar -xzf" does.
func unpackBundle(t *testing.T, raw []byte) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "restored")
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return dir
		}
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, filepath.FromSlash(h.Name))
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(p, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackupCommands(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if _, err := inst.svc.StartWithYourself("a0000000001", named("Ilona", "Szűcs")); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := inst.cli("admin", "invite", "--name", "Kovács Géza"); code != exitOK {
		t.Fatalf("admin invite: %d %s", code, stderr)
	}
	socket := inst.cfg.ControlSocket

	// familytree backup > bundle.tar.gz
	code, bundle, stderr := backupCLI(socket, nil, "backup")
	if code != exitOK || !strings.Contains(stderr, "bundle of ") || !strings.Contains(stderr, "1 people") {
		t.Fatalf("backup: exit %d, %d bytes, %s", code, len(bundle), stderr)
	}
	m, err := backup.Verify(bytes.NewReader(bundle))
	if err != nil {
		t.Fatalf("the bundle of familytree backup: %v", err)
	}
	if m.Accounts.Accounts != 1 || m.Tree.People != 1 || m.Tree.State != "ready" {
		t.Errorf("manifest: %+v %+v", m.Tree, m.Accounts)
	}
	if strings.Contains(stderr, "Szűcs") || strings.Contains(inst.logs.String(), "Szűcs") || strings.Contains(inst.logs.String(), "Kovács Géza") {
		t.Error("a name reached the command's output or the server log")
	}

	// --verify
	if code, out, stderr := backupCLI(socket, bundle, "backup", "--verify"); code != exitOK || !strings.HasPrefix(string(out), "ok: bundle of ") {
		t.Errorf("--verify of a good bundle: exit %d %q %s", code, out, stderr)
	}
	flipped := append([]byte(nil), bundle...)
	flipped[len(flipped)/3] ^= 0x04
	for name, raw := range map[string][]byte{"flipped": flipped, "cut": bundle[:len(bundle)-100], "empty": nil} {
		if code, out, stderr := backupCLI(socket, raw, "backup", "--verify"); code != exitFailed || len(out) != 0 || !strings.Contains(stderr, "FAILED") {
			t.Errorf("--verify of a %s bundle: exit %d %q %s", name, code, out, stderr)
		}
	}

	// --record and --status
	if code, out, stderr := backupCLI(socket, nil, "backup", "--record", "ok", "--offsite", "none", "--detail", "14 bundles kept, 3 photos, last bundle 9000 bytes"); code != exitOK || len(out) != 0 || !strings.Contains(stderr, `recorded "ok"`) {
		t.Errorf("--record ok: exit %d %q %s", code, out, stderr)
	}
	code, out, stderr := backupCLI(socket, nil, "backup", "--status")
	var st backup.Status
	if code != exitOK || json.Unmarshal(out, &st) != nil || st.LastOK.IsZero() || st.Last.Bundles != 14 || st.Last.Photos != 3 ||
		st.Last.BundleBytes != 9000 || st.Overdue || st.LastBundle == nil || strings.Contains(string(out), "detail") {
		t.Errorf("--status: exit %d %s %s", code, out, stderr)
	}
	if strings.Contains(inst.logs.String(), "14 bundles kept") {
		t.Error("the detail text is in the server log")
	}

	// restore-check on the unpacked bundle (this tree has no photos).
	restored := unpackBundle(t, bundle)
	code, out, stderr = backupCLI(socket, nil, "restore-check", restored)
	if code != exitOK || string(out) != m.Tree.Canonical+"\n" || !strings.Contains(stderr, "ok: bundle of") {
		t.Errorf("restore-check: exit %d %q %s", code, out, stderr)
	}
	if err := os.WriteFile(filepath.Join(restored, "state", "planted.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, stderr := backupCLI(socket, nil, "restore-check", restored); code != exitFailed || len(out) != 0 || !strings.Contains(stderr, "state/planted.json is not in the manifest") {
		t.Errorf("restore-check of a folder with an extra file: exit %d %q %s", code, out, stderr)
	}
	if code, _, stderr := backupCLI(socket, nil, "restore-check", filepath.Join(t.TempDir(), "nothing")); code != exitFailed || !strings.Contains(stderr, "FAILED") {
		t.Errorf("restore-check of a missing folder: exit %d %s", code, stderr)
	}
	if code, _, _ := backupCLI(socket, nil, "restore-check", "a", "b"); code != exitUsage {
		t.Errorf("restore-check with two folders: exit %d", code)
	}

	// The server is gone: everything that needs it fails, nothing is written.
	inst.exit()
	if code, out, stderr := backupCLI(socket, nil, "backup"); code != exitFailed || len(out) != 0 || !strings.Contains(stderr, "not running") {
		t.Errorf("backup without a server: exit %d, %d bytes, %s", code, len(out), stderr)
	}
	// --verify needs none.
	if code, _, _ := backupCLI(socket, bundle, "backup", "--verify"); code != exitOK {
		t.Errorf("--verify without a server: exit %d", code)
	}
}

// A bundle of a tree that needs an administrator is still written, and the
// command says so.
func TestBackupOfATreeThatNeedsAnAdministrator(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ged := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Péter /Kiss/\n0 TRLR\n"
	if err := os.WriteFile(filepath.Join(dir, "tree.ged"), []byte(ged), 0o600); err != nil {
		t.Fatal(err)
	}
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	code, bundle, stderr := backupCLI(inst.cfg.ControlSocket, nil, "backup")
	if code != exitOK || !strings.Contains(stderr, "NEEDS AN ADMINISTRATOR") {
		t.Fatalf("backup: exit %d %s", code, stderr)
	}
	if m, err := backup.Verify(bytes.NewReader(bundle)); err != nil || !m.Tree.NeedsAdmin {
		t.Errorf("bundle: %v %+v", err, m.Tree)
	}
	if code, _, stderr := backupCLI(inst.cfg.ControlSocket, nil, "restore-check", unpackBundle(t, bundle)); code != exitFailed || !strings.Contains(stderr, "needed an administrator") {
		t.Errorf("restore-check: exit %d %s", code, stderr)
	}
}

func TestHealthTurns503WhenBackupsAreOverdue(t *testing.T) {
	clock := &movingClock{t: time.Date(2026, 12, 13, 1, 30, 0, 0, time.UTC)}
	inst := start(t, filepath.Join(t.TempDir(), "data"), func(o *serveOptions) { o.backupClock = clock.Now })
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	socket := inst.cfg.ControlSocket
	clock.add(30 * 24 * time.Hour)
	if err := inst.healthy(); err != nil {
		t.Fatalf("a site that was never backed up: %v", err)
	}
	// The first run fails: the 48 hours start.
	if code, _, stderr := backupCLI(socket, nil, "backup", "--record", "failed", "--detail", "disk full"); code != exitOK {
		t.Fatalf("--record failed: %d %s", code, stderr)
	}
	clock.add(48 * time.Hour)
	if err := inst.healthy(); err != nil {
		t.Errorf("48 hours after the first run: %v", err)
	}
	clock.add(time.Minute)
	if err := inst.healthy(); err == nil {
		t.Error("48 hours and a minute after the first run, never a good one: healthy")
	}
	if !strings.Contains(inst.logs.String(), "check=backup") {
		t.Errorf("the log does not say which check fails:\n%s", inst.logs)
	}
	if code, _, stderr := backupCLI(socket, nil, "backup", "--record", "failed", "--offsite", "failed"); code != exitOK || !strings.Contains(stderr, "/healthz answers 503") {
		t.Errorf("--record failed while overdue: %d %s", code, stderr)
	}
	// "ok" without a bundle cannot be a good run: refused, nothing recorded.
	if code, _, stderr := backupCLI(socket, nil, "backup", "--record", "ok"); code != exitFailed || !strings.Contains(stderr, "no bundle") {
		t.Errorf("--record ok without a bundle: %d %s", code, stderr)
	}
	if err := inst.healthy(); err == nil {
		t.Error("a refused record made the site healthy")
	}
	// A good run (a bundle, then the record) makes it healthy again, for 48 hours.
	if code, _, stderr := backupCLI(socket, nil, "backup"); code != exitOK {
		t.Fatalf("backup: %d %s", code, stderr)
	}
	if code, _, stderr := backupCLI(socket, nil, "backup", "--record", "ok"); code != exitOK || strings.Contains(stderr, "503") {
		t.Fatalf("--record ok: %d %s", code, stderr)
	}
	if err := inst.healthy(); err != nil {
		t.Errorf("after a good run: %v", err)
	}
	clock.add(48*time.Hour + time.Second)
	if err := inst.healthy(); err == nil {
		t.Error("48 hours and a second after the last good run: healthy")
	}
}

// A bundle that breaks off in the middle (the server failed while writing
// it) ends the command with an error, never with success.
func TestBackupThatBreaksOffFails(t *testing.T) {
	// A whole bundle to cut.
	dir := filepath.Join(t.TempDir(), "data")
	inst := start(t, dir, nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	if _, err := inst.svc.StartWithYourself("a0000000001", named("Ilona", "Szűcs")); err != nil {
		t.Fatal(err)
	}
	_, whole, _ := backupCLI(inst.cfg.ControlSocket, nil, "backup")
	if len(whole) < 200 {
		t.Fatalf("bundle of %d bytes", len(whole))
	}

	for name, h := range map[string]http.HandlerFunc{
		"cut off": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(whole[:len(whole)/2])
			http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		},
		"ends early": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(whole[:len(whole)-30])
		},
		"refused": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":{"code":"busy"}}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			socket := controlSocket(t)
			if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			srv := &http.Server{Handler: h, ErrorLog: nil}
			go func() { _ = srv.Serve(ln) }()
			defer srv.Close()
			code, out, stderr := backupCLI(socket, nil, "backup")
			if code != exitFailed {
				t.Errorf("exit %d, want %d; %s", code, exitFailed, stderr)
			}
			if name == "refused" && (len(out) != 0 || !strings.Contains(stderr, "another backup is being taken")) {
				t.Errorf("busy: %d bytes, %s", len(out), stderr)
			}
			if name != "refused" && !strings.Contains(stderr, "must not be kept") {
				t.Errorf("stderr: %s", stderr)
			}
		})
	}
}

// Nothing of the backup part of the control channel answers over TCP.
func TestBackupIsNotReachableOverTCP(t *testing.T) {
	inst := start(t, filepath.Join(t.TempDir(), "data"), nil)
	if inst.svc == nil {
		t.Fatalf("the server did not start:\n%s", inst.logs)
	}
	paths := []string{
		"/v1/backup", "/v1/backup/status", "/v1/backup/record",
		"/api/v1/backup", "/api/backup", "/api/admin/backup", "/api/admin/backup/record", "/backup",
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true}}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		for _, path := range paths {
			req, err := http.NewRequest(method, "http://"+inst.cfg.LoopbackAddr()+path, strings.NewReader(`{"outcome":"ok"}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Host = inst.cfg.Hosts[0]
			req.Header.Set(httpd.ProxySecretHeader, inst.cfg.ProxySecret.Reveal())
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(httpd.RequestHeader, "1")
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("%s %s: %v", method, path, err)
			}
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if resp.Header.Get("Content-Type") == "application/gzip" || bytes.HasPrefix(raw, []byte{0x1f, 0x8b}) ||
				strings.Contains(string(raw), "expectedSince") || strings.Contains(string(raw), `"overdue"`) {
				t.Errorf("%s %s answers like the control channel: %d %.200s", method, path, resp.StatusCode, raw)
			}
		}
	}
	// No record came through.
	if st := mustStatus(t, inst.cfg.ControlSocket); st.Expected || st.Last != nil {
		t.Errorf("after the attempts over TCP: %+v", st)
	}
}

func mustStatus(t *testing.T, socket string) backup.Status {
	t.Helper()
	code, out, stderr := backupCLI(socket, nil, "backup", "--status")
	var st backup.Status
	if code != exitOK || json.Unmarshal(out, &st) != nil {
		t.Fatalf("--status: %d %s %s", code, out, stderr)
	}
	return st
}
