// Package config reads the server's settings from the environment.
//
//	FT_PROXY_SECRET  hex string shared with nginx (required, never logged)
//	FT_HOSTS         comma-separated host names the site answers to (required)
//	FT_PUBLIC_URL    canonical origin used to build links (default: https://<first host>)
//	FT_DATA_DIR      data folder (default /data)
//	FT_LISTEN        listen address (default :8080)
//	FT_QUOTA_MB      most the data folder may hold, in MiB (default 1500)
//	FT_MIN_FREE_MB   free space that must stay on the data folder's disk, in
//	                 MiB (default 2048); below it nothing is written and
//	                 /healthz answers 503. 0 switches the floor off, which is
//	                 for tests and rehearsals on a small scratch volume only.
//	FT_CONTROL_SOCKET  path of the unix socket "familytree admin ..." uses to
//	                 talk to the running server (default
//	                 /tmp/familytree/control.sock, inside the container's
//	                 private tmpfs). Never a TCP address.
//
// TZ and GOMEMLIMIT are read by the Go runtime itself.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Environment variable names.
const (
	EnvProxySecret = "FT_PROXY_SECRET"
	EnvHosts       = "FT_HOSTS"
	EnvPublicURL   = "FT_PUBLIC_URL"
	EnvDataDir     = "FT_DATA_DIR"
	EnvListen      = "FT_LISTEN"
	EnvQuotaMB     = "FT_QUOTA_MB"
	EnvMinFreeMB   = "FT_MIN_FREE_MB"
	// The unix socket of the local control channel (internal/control).
	EnvControlSocket = "FT_CONTROL_SOCKET"
)

const (
	defaultListen  = ":8080"
	defaultDataDir = "/data"
	// The control socket lives in a folder of its own inside the
	// container's tmpfs: the server creates the folder for itself alone
	// (0700) and never has to trust the permissions of /tmp.
	defaultControlSocket = "/tmp/familytree/control.sock"
	// A unix socket address holds 108 bytes including the final NUL.
	maxSocketPathLen = 100

	// minSecretHexLen is 128 bits of hex. deploy/ generates 256 bits.
	minSecretHexLen = 32

	// Default storage limits: one quota of 1.5 GB covers the data folder,
	// and all writes stop below 2 GB free on its disk, so the application
	// can never fill a disk it shares with others. They
	// are the store's own defaults too (store.DefaultQuota, DefaultMinFree).
	defaultQuotaMB   = 1500
	defaultMinFreeMB = 2048
	// A quota below this leaves no folder room for a single photo or
	// snapshot; above the upper bound the number is a typing mistake.
	minQuotaMB = 4
	maxSizeMB  = 1 << 20 // 1 TiB
)

const redacted = "[redacted]"

// Secret is a string that does not show up in logs, %v/%+v/%#v output or
// JSON. Use Reveal at the one place that needs the value.
type Secret string

func (Secret) String() string                { return redacted }
func (Secret) GoString() string              { return redacted }
func (Secret) LogValue() slog.Value          { return slog.StringValue(redacted) }
func (Secret) MarshalText() ([]byte, error)  { return []byte(redacted), nil }
func (s Secret) Reveal() string              { return string(s) }
func (s Secret) IsZero() bool                { return s == "" }
func (Secret) Format(f fmt.State, verb rune) { _, _ = f.Write([]byte(redacted)) }

// Config is the validated server configuration.
type Config struct {
	Listen      string   // address for net.Listen, e.g. ":8080"
	DataDir     string   // absolute path of the data folder
	ProxySecret Secret   // value nginx sends in X-FT-Proxy-Secret
	Hosts       []string // lower-case host names without port, canonical first
	PublicURL   string   // canonical origin, e.g. "https://csaladfa.example.org" (no trailing slash)
	// QuotaBytes is the most the data folder may hold. MinFreeBytes is the
	// free space that must stay on its disk; 0 means no floor.
	QuotaBytes   int64
	MinFreeBytes int64
	// ControlSocket is the path of the unix socket of the local control
	// channel (internal/control). FromEnv always sets it; in a Config made
	// by hand an empty value means "no control channel".
	ControlSocket string
}

var (
	hexRE  = regexp.MustCompile(`^[0-9a-fA-F]+$`)
	hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

// FromEnv builds a Config from getenv (normally os.Getenv). It reports every
// problem at once and never includes the secret's value in an error.
func FromEnv(getenv func(string) string) (Config, error) {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	cfg := Config{
		Listen:  strings.TrimSpace(getenv(EnvListen)),
		DataDir: strings.TrimSpace(getenv(EnvDataDir)),
	}
	if cfg.Listen == "" {
		cfg.Listen = defaultListen
	}
	if _, err := listenPort(cfg.Listen); err != nil {
		fail("%s: %v", EnvListen, err)
	}
	if cfg.DataDir == "" {
		cfg.DataDir = defaultDataDir
	}
	if !strings.HasPrefix(cfg.DataDir, "/") {
		fail("%s must be an absolute path", EnvDataDir)
	}

	secret := getenv(EnvProxySecret)
	switch {
	case secret == "":
		fail("%s is not set", EnvProxySecret)
	case !hexRE.MatchString(secret):
		fail("%s must contain only hex digits (no quotes or spaces)", EnvProxySecret)
	case len(secret) < minSecretHexLen:
		fail("%s must be at least %d hex digits", EnvProxySecret, minSecretHexLen)
	default:
		cfg.ProxySecret = Secret(secret)
	}

	seen := make(map[string]bool)
	badHost := false
	for _, h := range strings.Split(getenv(EnvHosts), ",") {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || seen[h] {
			continue
		}
		if len(h) > 253 || !hostRE.MatchString(h) {
			fail("%s: %q is not a plain host name (no scheme, port or path)", EnvHosts, h)
			badHost = true
			continue
		}
		seen[h] = true
		cfg.Hosts = append(cfg.Hosts, h)
	}
	if len(cfg.Hosts) == 0 && !badHost {
		fail("%s is not set (comma-separated host names)", EnvHosts)
	}

	pub := strings.TrimSpace(getenv(EnvPublicURL))
	if pub == "" && len(cfg.Hosts) > 0 {
		pub = "https://" + cfg.Hosts[0]
	}
	if pub != "" {
		u, err := url.Parse(pub)
		switch {
		case err != nil:
			fail("%s is not a valid URL", EnvPublicURL)
		case u.Scheme != "https":
			fail("%s must start with https://", EnvPublicURL)
		case u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
			fail("%s must be a bare origin such as https://example.org", EnvPublicURL)
		case !seen[strings.ToLower(u.Host)]:
			fail("%s: host %q is not listed in %s", EnvPublicURL, u.Host, EnvHosts)
		default:
			cfg.PublicURL = "https://" + strings.ToLower(u.Host)
		}
	}

	if mb, err := sizeMB(getenv(EnvQuotaMB), defaultQuotaMB, minQuotaMB); err != nil {
		fail("%s: %v", EnvQuotaMB, err)
	} else {
		cfg.QuotaBytes = mb << 20
	}
	if mb, err := sizeMB(getenv(EnvMinFreeMB), defaultMinFreeMB, 0); err != nil {
		fail("%s: %v", EnvMinFreeMB, err)
	} else {
		cfg.MinFreeBytes = mb << 20
	}

	if sock, err := ControlSocket(getenv); err != nil {
		fail("%v", err)
	} else {
		cfg.ControlSocket = sock
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

// ControlSocket returns the path of the control channel's unix socket from
// getenv alone. "familytree admin ..." needs nothing else of the
// configuration, and must find the socket also when it was started without
// the proxy secret in its environment.
func ControlSocket(getenv func(string) string) (string, error) {
	sock := strings.TrimSpace(getenv(EnvControlSocket))
	if sock == "" {
		return defaultControlSocket, nil
	}
	switch {
	case !strings.HasPrefix(sock, "/"):
		return "", fmt.Errorf("%s must be an absolute path of a unix socket (never a TCP address)", EnvControlSocket)
	case strings.ContainsRune(sock, 0) || path.Clean(sock) != sock || sock == "/":
		return "", fmt.Errorf("%s must be a plain path without \"..\" or doubled slashes", EnvControlSocket)
	case len(sock) > maxSocketPathLen:
		return "", fmt.Errorf("%s is longer than a unix socket path may be (%d bytes)", EnvControlSocket, maxSocketPathLen)
	}
	return sock, nil
}

// sizeMB reads a whole number of MiB; an empty value gives def.
func sizeMB(value string, def, least int64) (int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < least || n > maxSizeMB {
		return 0, fmt.Errorf("must be a whole number of MiB between %d and %d (no unit)", least, maxSizeMB)
	}
	return n, nil
}

// HostAllowed reports whether host (a request's Host header) is exactly one of
// the configured names. A port, a trailing dot or any other variation fails.
func (c Config) HostAllowed(host string) bool {
	host = strings.ToLower(host)
	for _, h := range c.Hosts {
		if h == host {
			return true
		}
	}
	return false
}

// LoopbackAddr is where a process inside the same container reaches the
// server ("127.0.0.1:<listen port>").
func (c Config) LoopbackAddr() string {
	port, err := listenPort(c.Listen)
	if err != nil {
		port = 8080
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

func listenPort(addr string) (int, error) {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, errors.New(`must look like ":8080" or "host:port"`)
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("port must be a number between 1 and 65535")
	}
	return port, nil
}
