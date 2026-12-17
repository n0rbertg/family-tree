package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"syscall"
	"time"

	"familytree/internal/backup"
)

// ErrNotRunning: nothing listens on the control socket. The server is not
// running here, or it is another container's.
var ErrNotRunning = errors.New("control: no running server answers on the control socket")

// ErrNotAllowed: the socket is there, but this process may not use it: it
// does not run as the server's user.
var ErrNotAllowed = errors.New("control: this user may not use the control socket")

// maxAnswer bounds what the client reads of an answer (500 accounts fit
// many times).
const maxAnswer = 1 << 20

// Client is the command line's end of the control channel.
type Client struct {
	// Socket is the path of the server's unix socket.
	Socket string
}

// Accounts lists every account, oldest first.
func (c Client) Accounts(ctx context.Context) (Listing, error) {
	var out Listing
	return out, c.do(ctx, http.MethodGet, "/v1/accounts", nil, &out)
}

// Invite asks for an admin link.
func (c Client) Invite(ctx context.Context, in InviteRequest) (InviteResult, error) {
	var out InviteResult
	return out, c.do(ctx, http.MethodPost, "/v1/invite", in, &out)
}

// FamilyLink asks for a sign-in link for a member of the family who is not
// an administrator.
func (c Client) FamilyLink(ctx context.Context, in FamilyLinkRequest) (FamilyLinkResult, error) {
	var out FamilyLinkResult
	return out, c.do(ctx, http.MethodPost, "/v1/family-link", in, &out)
}

// ResetPassword removes an administrator's admin password.
func (c Client) ResetPassword(ctx context.Context, in ResetRequest) (ResetResult, error) {
	var out ResetResult
	return out, c.do(ctx, http.MethodPost, "/v1/reset-password", in, &out)
}

// RecordBackup tells the server how the host's backup run went.
func (c Client) RecordBackup(ctx context.Context, in RecordRequest) (backup.Status, error) {
	var out backup.Status
	return out, c.do(ctx, http.MethodPost, "/v1/backup/record", in, &out)
}

// BackupStatus returns the state of the backups.
func (c Client) BackupStatus(ctx context.Context) (backup.Status, error) {
	var out backup.Status
	return out, c.do(ctx, http.MethodGet, "/v1/backup/status", nil, &out)
}

// Backup asks for a backup bundle and returns the stream of it. The caller
// reads it to its end (backup.Verify does) and closes it; only ctx bounds
// how long that may take. A refusal before the stream begins is an *Error.
// A stream that breaks off returns a read error: the server cut the
// connection because writing the bundle failed.
func (c Client) Backup(ctx context.Context) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://familytree-control/v1/backup", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client(0).Do(req)
	if err != nil {
		return nil, c.dialError(err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, readError(resp)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/gzip" {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("control: unexpected answer (%s)", ct)
	}
	return resp.Body, nil
}

// client is an HTTP client that dials the socket and nothing else. timeout
// 0 means none (the caller's context decides).
func (c Client) client(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil, // never through HTTP_PROXY
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", c.Socket)
			},
			DisableKeepAlives:  true,
			DisableCompression: true, // the bundle is gzip and must arrive as it is
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// dialError tells "nobody listens" and "not allowed" from other failures.
func (c Client) dialError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOTDIR):
		return fmt.Errorf("%w (%s)", ErrNotRunning, c.Socket)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("%w (%s)", ErrNotAllowed, c.Socket)
	}
	return fmt.Errorf("control: %w", err)
}

// readError turns an answer other than 200 into an *Error.
func readError(resp *http.Response) error {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	var eb errorBody
	if err != nil || json.Unmarshal(raw, &eb) != nil || eb.Error == nil || eb.Error.Code == "" {
		return fmt.Errorf("control: unexpected answer (status %d)", resp.StatusCode)
	}
	return eb.Error
}

// do sends one request. A refusal of the server is an *Error.
func (c Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	// The host name is a placeholder: the transport dials the socket and
	// nothing else, whatever the URL says.
	req, err := http.NewRequestWithContext(ctx, method, "http://familytree-control"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client(30 * time.Second).Do(req)
	if err != nil {
		return c.dialError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return readError(resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("control: reading the answer: %w", err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("control: unexpected answer: %w", err)
	}
	return nil
}
