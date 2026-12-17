package httpd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"syscall"
	"time"

	"familytree/internal/config"
)

// Check is one condition /healthz depends on. Name appears only in the
// server log, never in a response.
type Check struct {
	Name string
	Fn   func() error
}

// Bodies of /healthz. The response never says more than this.
const (
	healthOK          = "ok"
	healthUnavailable = "unavailable"
)

type health struct {
	checks []Check
	log    *slog.Logger

	mu      sync.Mutex
	failing map[string]bool // last known state per check, to log changes only
}

func newHealth(checks []Check, log *slog.Logger) *health {
	return &health{checks: checks, log: log, failing: make(map[string]bool)}
}

func (h *health) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if h.healthy() {
		_, _ = io.WriteString(w, healthOK)
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, healthUnavailable)
}

// healthy runs every check. The reason for a failure goes to the log when a
// check changes state, so "docker logs" explains a 503 that the response
// deliberately does not.
func (h *health) healthy() bool {
	ok := true
	for _, c := range h.checks {
		err := c.Fn()
		if err != nil {
			ok = false
		}
		h.mu.Lock()
		was := h.failing[c.Name]
		h.failing[c.Name] = err != nil
		h.mu.Unlock()
		switch {
		case err != nil && !was:
			h.log.Error("health check failing", "check", c.Name, "err", err)
		case err == nil && was:
			h.log.Info("health check recovered", "check", c.Name)
		}
	}
	return ok
}

// DataDirCheck passes when dir is a directory this process may create files
// in. It asks the kernel (access(2)) instead of writing a probe file, so a
// health probe every few seconds causes no disk writes.
//
// "familytree serve" registers store.Store.Health instead, which checks the
// same for the folders of the open data folder and the free-disk floor as
// well; this one is for a folder that no store has open.
func DataDirCheck(dir string) Check {
	return Check{Name: "data-dir", Fn: func() error {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		const wOK, xOK = 0x2, 0x1
		if err := syscall.Access(dir, wOK|xOK); err != nil {
			return fmt.Errorf("%s is not writable: %w", dir, err)
		}
		return nil
	}}
}

// Probe is the client side of /healthz, used by "familytree healthcheck"
// inside the container. It calls the local server the way nginx would (secret
// header, an allowed Host) and returns nil only for 200 "ok".
func Probe(ctx context.Context, cfg config.Config) error {
	if len(cfg.Hosts) == 0 {
		return errors.New("no host names configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+cfg.LoopbackAddr()+"/healthz", nil)
	if err != nil {
		return err
	}
	req.Host = cfg.Hosts[0]
	req.Header.Set(ProxySecretHeader, cfg.ProxySecret.Reveal())

	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			Proxy:             nil, // never through HTTP_PROXY
			DialContext:       (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		// A *url.Error carries the URL but no request headers, so the secret
		// cannot leak through it.
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	if resp.StatusCode != http.StatusOK || string(body) != healthOK {
		return fmt.Errorf("unhealthy: status %d", resp.StatusCode)
	}
	return nil
}
