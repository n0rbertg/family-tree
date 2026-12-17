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
	"sync"
	"syscall"
	"time"

	"familytree/internal/auth"
	"familytree/internal/backup"
	"familytree/internal/store"
)

const (
	// socketMode and dirMode: the server's own user and nobody else.
	socketMode fs.FileMode = 0o600
	dirMode    fs.FileMode = 0o700

	// maxBody bounds a request body. The largest real one is an account
	// id, a display name and a language.
	maxBody = 4 << 10

	// shutdownGrace is how long a command in flight gets when the server
	// stops. The handlers take milliseconds.
	shutdownGrace = 5 * time.Second
)

// ErrInUse is returned by Listen when a live server answers on the socket.
var ErrInUse = errors.New("control: another server is listening on the control socket")

// Options configures the control channel.
type Options struct {
	// Socket is the absolute path of the unix socket. Its folder is
	// created when missing and must belong to this process alone.
	Socket string
	// Auth is the accounts of the running server.
	Auth *auth.Service
	// PublicURL is the configured origin of the site (FT_PUBLIC_URL); the
	// links are built from it.
	PublicURL string
	// Backup writes the bundles of "familytree backup" and keeps the
	// record of the host's backup runs. Without it those commands answer
	// CodeUnavailable.
	Backup *backup.Service
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// Server is the listening control channel.
type Server struct {
	auth      *auth.Service
	backup    *backup.Service
	publicURL string
	log       *slog.Logger
	socket    string
	ln        *net.UnixListener
	// allowPeer decides by the user id of the process at the other end
	// whether a connection is served.
	allowPeer func(uid uint32) bool

	// mu makes "look at the accounts, then act" one step: two commands at
	// once cannot both find a site without accounts.
	mu sync.Mutex
}

// Listen prepares the socket's folder, removes a socket that a killed
// server left behind, and listens. Nothing is served until Serve.
func Listen(o Options) (*Server, error) {
	switch {
	case o.Auth == nil:
		return nil, errors.New("control: no auth service")
	case o.PublicURL == "":
		return nil, errors.New("control: no public URL")
	case !filepath.IsAbs(o.Socket) || filepath.Clean(o.Socket) != o.Socket:
		return nil, fmt.Errorf("control: the socket must be a clean absolute path, not %q", o.Socket)
	}
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	if err := privateDir(filepath.Dir(o.Socket)); err != nil {
		return nil, err
	}
	removed, err := removeStale(o.Socket)
	if err != nil {
		return nil, err
	}
	if removed {
		log.Info("control channel: removed the socket an earlier run left behind", "socket", o.Socket)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: o.Socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("control: listen: %w", err)
	}
	// The folder already keeps everybody else out; the mode of the socket
	// itself is the second lock and does not depend on the umask.
	if err := os.Chmod(o.Socket, socketMode); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("control: %w", err)
	}
	own := uint32(os.Geteuid())
	return &Server{
		auth:      o.Auth,
		backup:    o.Backup,
		publicURL: o.PublicURL,
		log:       log,
		socket:    o.Socket,
		ln:        ln,
		allowPeer: func(uid uint32) bool { return uid == own || uid == 0 },
	}, nil
}

// privateDir makes sure dir is a folder of this process's user that nobody
// else can enter. A missing folder is created (one level; its parent must
// exist). An existing one is used only as it is: this function never
// changes the permissions of a folder it did not create.
func privateDir(dir string) error {
	err := os.Mkdir(dir, dirMode)
	created := err == nil
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("control: cannot create the socket's folder: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("control: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("control: %s is not a folder (a symbolic link is not accepted)", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("control: the socket's folder %s belongs to another user; give the socket a folder of its own", dir)
	}
	if created {
		// Mkdir's mode is cut by the umask but never widened; say it again
		// for a umask that took something from the owner.
		if err := os.Chmod(dir, dirMode); err != nil {
			return fmt.Errorf("control: %w", err)
		}
		return nil
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("control: the socket's folder %s is open to other users (mode %04o, want 0700); give the socket a folder of its own", dir, perm)
	}
	return nil
}

// removeStale removes what an earlier run left at path, if that is a socket
// nobody listens on. A live socket is ErrInUse; anything that is not a
// socket is not touched.
func removeStale(path string) (removed bool, err error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("control: %w", err)
	}
	if info.Mode()&fs.ModeSocket == 0 {
		return false, fmt.Errorf("control: %s exists and is not a socket; it is left alone", path)
	}
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		_ = conn.Close()
		return false, fmt.Errorf("%w (%s)", ErrInUse, path)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		return false, fmt.Errorf("control: cannot tell whether %s is still in use: %w", path, err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("control: remove the old socket: %w", err)
	}
	return true, nil
}

// Socket returns the path the server listens on.
func (s *Server) Socket() string { return s.socket }

// Serve answers commands until ctx is done, then lets a command in flight
// finish and removes the socket.
func (s *Server) Serve(ctx context.Context) error {
	srv := &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(&peerListener{UnixListener: s.ln, allow: s.allowPeer, log: s.log}) }()
	select {
	case err := <-served:
		_ = s.ln.Close()
		return fmt.Errorf("control: serve: %w", err)
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		_ = srv.Close()
	}
	<-served
	// Closing the listener has unlinked the socket; make sure of it.
	if err := os.Remove(s.socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Warn("control channel: the socket could not be removed", "socket", s.socket, "err", err)
	}
	return nil
}

// Close stops listening without serving (for a start that failed after
// Listen). It removes the socket.
func (s *Server) Close() error { return s.ln.Close() }

// peerListener hangs up on every connection whose other end is not a
// process of an allowed user.
type peerListener struct {
	*net.UnixListener
	allow func(uid uint32) bool
	log   *slog.Logger
}

func (l *peerListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.UnixListener.AcceptUnix()
		if err != nil {
			return nil, err
		}
		uid, err := peerUID(conn)
		if err == nil && l.allow(uid) {
			return conn, nil
		}
		if err != nil {
			l.log.Warn("control channel: connection refused, the peer's user cannot be told", "err", err)
		} else {
			l.log.Warn("control channel: connection refused, the peer runs as another user", "peer_uid", uid)
		}
		_ = conn.Close()
	}
}

// peerUID asks the kernel which user the process at the other end of a
// unix socket runs as.
func peerUID(conn *net.UnixConn) (uint32, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if credErr != nil {
		return 0, credErr
	}
	return cred.Uid, nil
}

// --- the protocol ---------------------------------------------------------------

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		// Account data that could not be read is not "no accounts".
		err := s.unavailable()
		out := Listing{Accounts: s.accounts()}
		s.mu.Unlock()
		s.answer(w, "admin list", out, err)
	})
	mux.HandleFunc("POST /v1/invite", func(w http.ResponseWriter, r *http.Request) {
		var in InviteRequest
		if !readJSON(w, r, &in) {
			return
		}
		out, err := s.invite(in)
		s.answer(w, "admin invite", out, err)
	})
	mux.HandleFunc("POST /v1/family-link", func(w http.ResponseWriter, r *http.Request) {
		var in FamilyLinkRequest
		if !readJSON(w, r, &in) {
			return
		}
		out, err := s.familyLink(in)
		s.answer(w, "admin family-link", out, err)
	})
	mux.HandleFunc("POST /v1/reset-password", func(w http.ResponseWriter, r *http.Request) {
		var in ResetRequest
		if !readJSON(w, r, &in) {
			return
		}
		out, err := s.resetPassword(in)
		s.answer(w, "admin reset-password", out, err)
	})
	mux.HandleFunc("GET /v1/backup", s.serveBundle)
	mux.HandleFunc("GET /v1/backup/status", func(w http.ResponseWriter, r *http.Request) {
		if s.backup == nil {
			writeError(w, http.StatusServiceUnavailable, &Error{Code: CodeUnavailable})
			return
		}
		writeJSON(w, http.StatusOK, s.backup.Status())
	})
	mux.HandleFunc("POST /v1/backup/record", func(w http.ResponseWriter, r *http.Request) {
		var in RecordRequest
		if !readJSON(w, r, &in) {
			return
		}
		if s.backup == nil {
			writeError(w, http.StatusServiceUnavailable, &Error{Code: CodeUnavailable})
			return
		}
		out, err := s.backup.Record(in.Outcome, in.Offsite, in.Detail)
		var inv *backup.InvalidError
		if errors.As(err, &inv) {
			err = &Error{Code: CodeInvalidInput, Field: inv.Field}
		} else if errors.Is(err, backup.ErrNoBundle) {
			err = &Error{Code: CodeNoBundle}
		}
		s.answer(w, "backup --record", out, err)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, &Error{Code: CodeNotFound})
	})
	return mux
}

// bundleIdle is how long the writing of a bundle may stall (the other end
// reads nothing) before the connection is given up. The server's own
// WriteTimeout is too short for a bundle of a large tree.
const bundleIdle = 2 * time.Minute

// serveBundle is "familytree backup": one consistent bundle of the data
// folder (backup.Service.Prepare, Write) as the body of the answer.
//
// Whatever can go wrong before the first byte is answered as an error. An
// error while streaming cannot change the status any more: the connection
// is cut (http.ErrAbortHandler), so the client sees a broken answer, and
// the bundle it has is incomplete and lacks its manifest, which is the
// last entry.
func (s *Server) serveBundle(w http.ResponseWriter, r *http.Request) {
	if s.backup == nil {
		writeError(w, http.StatusServiceUnavailable, &Error{Code: CodeUnavailable})
		return
	}
	p, err := s.backup.Prepare()
	switch {
	case errors.Is(err, backup.ErrBusy):
		writeError(w, http.StatusConflict, &Error{Code: CodeBusy})
		return
	case err != nil:
		s.log.Error("control channel: the backup bundle could not be prepared", "err", err)
		writeError(w, http.StatusInternalServerError, &Error{Code: CodeInternal})
		return
	}
	defer p.Close()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := p.Write(&deadlineWriter{w: w, rc: rc}); err != nil {
		s.log.Error("control channel: writing the backup bundle failed; the client gets an incomplete bundle and an error", "err", err)
		panic(http.ErrAbortHandler)
	}
	if err := rc.Flush(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// deadlineWriter moves the connection's write deadline forward before every
// write: a bundle may take long as a whole, but must keep moving.
type deadlineWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (d *deadlineWriter) Write(p []byte) (int, error) {
	if err := d.rc.SetWriteDeadline(time.Now().Add(bundleIdle)); err != nil {
		return 0, err
	}
	return d.w.Write(p)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		status, body = http.StatusInternalServerError, []byte(`{"error":{"code":"`+CodeInternal+`"}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeError(w http.ResponseWriter, status int, e *Error) {
	writeJSON(w, status, errorBody{Error: e})
}

// readJSON reads one JSON object without unknown fields into v. It answers
// the refusal itself and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(raw) > maxBody {
		writeError(w, http.StatusBadRequest, &Error{Code: CodeInvalidJSON})
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.More() {
		writeError(w, http.StatusBadRequest, &Error{Code: CodeInvalidJSON})
		return false
	}
	return true
}

// answer writes the result of a command, or maps its error. Errors that
// are not refusals go to the log, without the request's content.
func (s *Server) answer(w http.ResponseWriter, command string, out any, err error) {
	if err == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	var ce *Error
	if !errors.As(err, &ce) {
		ce = s.mapError(command, err)
	}
	status := http.StatusConflict
	switch ce.Code {
	case CodeNotFound:
		status = http.StatusNotFound
	case CodeInvalidInput, CodeInvalidJSON:
		status = http.StatusBadRequest
	case CodeUnavailable:
		status = http.StatusServiceUnavailable
	case CodeStorageFull:
		status = http.StatusInsufficientStorage
	case CodeInternal:
		status = http.StatusInternalServerError
	}
	writeError(w, status, ce)
}

func (s *Server) mapError(command string, err error) *Error {
	var inv *auth.InvalidError
	switch {
	case errors.As(err, &inv):
		return &Error{Code: CodeInvalidInput, Field: inv.Field}
	case errors.Is(err, auth.ErrNotFound):
		return &Error{Code: CodeNotFound}
	case errors.Is(err, auth.ErrNotAdmin):
		return &Error{Code: CodeNotAdmin}
	case errors.Is(err, auth.ErrIsAdmin):
		return &Error{Code: CodeIsAdmin}
	case errors.Is(err, auth.ErrAccountDisabled):
		return &Error{Code: CodeDisabled}
	case errors.Is(err, auth.ErrUnavailable):
		return &Error{Code: CodeUnavailable}
	case store.IsFull(err):
		s.log.Error("control channel: the change could not be written", "command", command, "err", err)
		return &Error{Code: CodeStorageFull}
	}
	s.log.Error("control channel: command failed", "command", command, "err", err)
	return &Error{Code: CodeInternal}
}

// --- the commands ---------------------------------------------------------------

// unavailable is auth.ErrUnavailable while the server could not read its
// account data at start. Every command asks first: in that state the
// service lists no accounts, and "there are no accounts yet" would be
// untrue.
func (s *Server) unavailable() error {
	if err := s.auth.Health(); errors.Is(err, auth.ErrUnavailable) {
		return err
	}
	return nil
}

func accountOf(a auth.AccountStatus) Account {
	return Account{
		ID: a.ID, Name: a.Name, Role: string(a.Role), Disabled: a.Disabled,
		HasPassword: a.HasPassword, Devices: a.Devices, LastSeen: a.LastSeen,
	}
}

// accounts lists every account, oldest first.
func (s *Server) accounts() []Account {
	all := s.auth.Accounts()
	out := make([]Account, 0, len(all))
	for _, a := range all {
		out = append(out, accountOf(a))
	}
	return out
}

// account returns one account as it is now.
func (s *Server) account(id string) Account {
	a, _ := s.auth.AccountStatus(id)
	return accountOf(a)
}

func admins(all []Account) []Account {
	var out []Account
	for _, a := range all {
		if a.Admin() {
			out = append(out, a)
		}
	}
	return out
}

// invite is "familytree admin invite".
//
//   - A site without accounts gets its first administrator (bootstrap).
//   - Otherwise the named administrator, or the only one there is, gets a
//     fresh invite; earlier invites of the account stop working and its
//     signed-in devices stay signed in.
//   - A site that has accounts but no administrator who can sign in (a
//     state file that was damaged or edited by hand: the application never
//     lets the last one go) has no other way out, so the named account is
//     enabled and made an administrator first (which signs it out on all
//     its devices: auth.Service.SetRole).
func (s *Server) invite(in InviteRequest) (InviteResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.unavailable(); err != nil {
		return InviteResult{}, err
	}
	all := s.accounts()
	if len(all) == 0 {
		if in.Account != "" {
			return InviteResult{}, &Error{Code: CodeNoAccounts}
		}
		name := in.Name
		if name == "" {
			name = DefaultAdminName
		}
		acc, inv, err := s.auth.Bootstrap(auth.NewAccount{Name: name, Lang: in.Lang})
		if err != nil {
			return InviteResult{}, err
		}
		s.log.Info("control channel: the first administrator account was created", "account", acc.ID)
		return InviteResult{
			Link: auth.JoinLink(s.publicURL, inv.Token), Account: s.account(acc.ID), Created: true, Expires: inv.Expires,
		}, nil
	}

	able := admins(all)
	id, promote := in.Account, false
	switch {
	case len(able) == 0 && id == "":
		return InviteResult{}, &Error{Code: CodeNoAdmin, Accounts: all}
	case len(able) == 0:
		promote = true
	case id == "" && len(able) == 1:
		id = able[0].ID
	case id == "":
		return InviteResult{}, &Error{Code: CodeChooseAccount, Accounts: able}
	}
	if promote {
		acc, ok := s.auth.Account(id)
		if !ok {
			return InviteResult{}, &Error{Code: CodeNotFound}
		}
		if acc.Disabled {
			if _, err := s.auth.SetDisabled(auth.CLI(), id, false); err != nil {
				return InviteResult{}, err
			}
		}
		if acc.Role != auth.RoleAdmin {
			if _, err := s.auth.SetRole(auth.CLI(), id, auth.RoleAdmin); err != nil {
				return InviteResult{}, err
			}
		}
		s.log.Warn("control channel: the site had no administrator who could sign in; an account was made one", "account", id)
	}
	acc, inv, err := s.auth.RecoveryInvite(id, false)
	if err != nil {
		return InviteResult{}, err
	}
	s.log.Info("control channel: a fresh admin invite was issued", "account", acc.ID)
	return InviteResult{
		Link: auth.JoinLink(s.publicURL, inv.Token), Account: s.account(acc.ID), Promoted: promote, Expires: inv.Expires,
	}, nil
}

// familyLink is "familytree admin family-link": a fresh sign-in link for an
// enabled account that is not an administrator, for when nobody can get
// into the admin area (auth.Service.FamilyLink). The account's role makes
// it a family link: it works for 180 days on several devices. Earlier
// links of the account stop working; its signed-in devices stay signed in.
// An unknown or disabled account is answered with the accounts that can
// have such a link.
func (s *Server) familyLink(in FamilyLinkRequest) (FamilyLinkResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if in.Account == "" {
		return FamilyLinkResult{}, &Error{Code: CodeInvalidInput, Field: "account"}
	}
	if err := s.unavailable(); err != nil {
		return FamilyLinkResult{}, err
	}
	acc, inv, err := s.auth.FamilyLink(in.Account)
	if err != nil {
		ce := s.mapError("admin family-link", err)
		if ce.Code == CodeNotFound || ce.Code == CodeDisabled {
			for _, a := range s.accounts() {
				if a.Role != "admin" && !a.Disabled {
					ce.Accounts = append(ce.Accounts, a)
				}
			}
		}
		return FamilyLinkResult{}, ce
	}
	s.log.Info("control channel: a family link was issued", "account", acc.ID)
	return FamilyLinkResult{
		Link: auth.JoinLink(s.publicURL, inv.Token), Account: s.account(acc.ID), Expires: inv.Expires,
	}, nil
}

// resetPassword is "familytree admin reset-password": the way out of a
// forgotten admin password when no second administrator is at hand.
//
// An account without a password must not keep a single signed-in device, or
// that device could set the new password. auth.Service.ResetPassword does
// it all in one change: the password is removed, every device of the
// account is signed out, its earlier invites end and a fresh one is issued.
// From that moment the one way to a session, and with it to a new password,
// is the link this command prints.
func (s *Server) resetPassword(in ResetRequest) (ResetResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if in.Account == "" {
		return ResetResult{}, &Error{Code: CodeInvalidInput, Field: "account"}
	}
	if err := s.unavailable(); err != nil {
		return ResetResult{}, err
	}
	if _, ok := s.auth.Account(in.Account); !ok && !s.auth.Initialised() {
		return ResetResult{}, &Error{Code: CodeNoAccounts}
	}
	res, err := s.auth.ResetPassword(auth.CLI(), in.Account)
	if err != nil {
		return ResetResult{}, err
	}
	s.log.Info("control channel: an admin password was removed", "account", res.Account.ID, "devices_signed_out", res.SignedOut)
	return ResetResult{
		Link: auth.JoinLink(s.publicURL, res.Invite.Token), Account: s.account(res.Account.ID),
		HadPassword: res.HadPassword, SignedOut: res.SignedOut, Expires: res.Invite.Expires,
	}, nil
}
