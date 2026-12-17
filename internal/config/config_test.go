package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const testSecret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestFromEnvFull(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{
		EnvProxySecret: testSecret,
		EnvHosts:       "csaladfa.example.org,family.example.org",
		EnvPublicURL:   "https://csaladfa.example.org",
		EnvDataDir:     "/data",
	}))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if cfg.Listen != ":8080" || cfg.DataDir != "/data" || cfg.PublicURL != "https://csaladfa.example.org" {
		t.Errorf("unexpected config: %+v", cfg)
	}
	if len(cfg.Hosts) != 2 || cfg.Hosts[0] != "csaladfa.example.org" || cfg.Hosts[1] != "family.example.org" {
		t.Errorf("hosts = %v", cfg.Hosts)
	}
	if cfg.ProxySecret.Reveal() != testSecret {
		t.Error("secret not kept")
	}
	if got := cfg.LoopbackAddr(); got != "127.0.0.1:8080" {
		t.Errorf("LoopbackAddr = %q", got)
	}
	// The default storage limits when nothing is set.
	if cfg.QuotaBytes != 1500<<20 || cfg.MinFreeBytes != 2<<30 {
		t.Errorf("default quota %d and floor %d, want 1500 MiB and 2 GiB", cfg.QuotaBytes, cfg.MinFreeBytes)
	}
}

func TestFromEnvStorageLimits(t *testing.T) {
	base := map[string]string{EnvProxySecret: testSecret, EnvHosts: "csaladfa.example.org"}
	with := func(k, v string) func(string) string {
		m := map[string]string{k: v}
		for bk, bv := range base {
			m[bk] = bv
		}
		return env(m)
	}
	cfg, err := FromEnv(with(EnvQuotaMB, " 64 "))
	if err != nil || cfg.QuotaBytes != 64<<20 || cfg.MinFreeBytes != 2<<30 {
		t.Errorf("FT_QUOTA_MB=64: %+v %v", cfg, err)
	}
	cfg, err = FromEnv(with(EnvMinFreeMB, "0"))
	if err != nil || cfg.MinFreeBytes != 0 || cfg.QuotaBytes != 1500<<20 {
		t.Errorf("FT_MIN_FREE_MB=0: %+v %v", cfg, err)
	}
	cfg, err = FromEnv(with(EnvMinFreeMB, "512"))
	if err != nil || cfg.MinFreeBytes != 512<<20 {
		t.Errorf("FT_MIN_FREE_MB=512: %+v %v", cfg, err)
	}
	for _, bad := range []struct{ key, value string }{
		{EnvQuotaMB, "0"}, {EnvQuotaMB, "3"}, {EnvQuotaMB, "-5"}, {EnvQuotaMB, "1.5"}, {EnvQuotaMB, "1500MB"},
		{EnvQuotaMB, "99999999999"}, {EnvMinFreeMB, "-1"}, {EnvMinFreeMB, "2g"}, {EnvMinFreeMB, "0x10"},
	} {
		if _, err := FromEnv(with(bad.key, bad.value)); err == nil || !strings.Contains(err.Error(), bad.key) {
			t.Errorf("%s=%q: error %v, want one that names the variable", bad.key, bad.value, err)
		}
	}
}

func TestFromEnvDefaultsAndNormalisation(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{
		EnvProxySecret: testSecret,
		EnvHosts:       " Family.Example.ORG , csaladfa.example.org,,family.example.org ",
		EnvListen:      "127.0.0.1:9090",
		EnvPublicURL:   "https://CSALADFA.example.org/",
	}))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if strings.Join(cfg.Hosts, ",") != "family.example.org,csaladfa.example.org" {
		t.Errorf("hosts = %v", cfg.Hosts)
	}
	if cfg.PublicURL != "https://csaladfa.example.org" {
		t.Errorf("PublicURL = %q", cfg.PublicURL)
	}
	if cfg.DataDir != "/data" {
		t.Errorf("DataDir = %q", cfg.DataDir)
	}
	if got := cfg.LoopbackAddr(); got != "127.0.0.1:9090" {
		t.Errorf("LoopbackAddr = %q", got)
	}

	cfg, err = FromEnv(env(map[string]string{EnvProxySecret: testSecret, EnvHosts: "family.example.org"}))
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if cfg.PublicURL != "https://family.example.org" {
		t.Errorf("default PublicURL = %q", cfg.PublicURL)
	}
}

func TestFromEnvErrors(t *testing.T) {
	good := map[string]string{EnvProxySecret: testSecret, EnvHosts: "csaladfa.example.org"}
	cases := []struct {
		name string
		set  map[string]string
		want string
	}{
		{"no secret", map[string]string{EnvProxySecret: ""}, "FT_PROXY_SECRET is not set"},
		{"short secret", map[string]string{EnvProxySecret: "abcdef0123"}, "at least 32 hex digits"},
		{"quoted secret", map[string]string{EnvProxySecret: `"` + testSecret + `"`}, "only hex digits"},
		{"non-hex secret", map[string]string{EnvProxySecret: strings.Repeat("z", 64)}, "only hex digits"},
		{"no hosts", map[string]string{EnvHosts: ""}, "FT_HOSTS is not set"},
		{"only commas", map[string]string{EnvHosts: " , "}, "FT_HOSTS is not set"},
		{"host with port", map[string]string{EnvHosts: "csaladfa.example.org:443"}, "not a plain host name"},
		{"host with scheme", map[string]string{EnvHosts: "https://csaladfa.example.org"}, "not a plain host name"},
		{"host with wildcard", map[string]string{EnvHosts: "*.example.org"}, "not a plain host name"},
		{"http public url", map[string]string{EnvPublicURL: "http://csaladfa.example.org"}, "must start with https://"},
		{"foreign public url", map[string]string{EnvPublicURL: "https://evil.example"}, "is not listed in FT_HOSTS"},
		{"public url with path", map[string]string{EnvPublicURL: "https://csaladfa.example.org/x"}, "bare origin"},
		{"public url with port", map[string]string{EnvPublicURL: "https://csaladfa.example.org:8443"}, "is not listed in FT_HOSTS"},
		{"relative data dir", map[string]string{EnvDataDir: "data"}, "absolute path"},
		{"bad listen", map[string]string{EnvListen: "8080"}, "FT_LISTEN"},
		{"bad port", map[string]string{EnvListen: ":http"}, "FT_LISTEN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]string{}
			for k, v := range good {
				m[k] = v
			}
			for k, v := range tc.set {
				m[k] = v
			}
			_, err := FromEnv(env(m))
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
			if s := m[EnvProxySecret]; len(s) >= 8 && strings.Contains(err.Error(), strings.Trim(s, `"`)) {
				t.Errorf("error leaks the secret: %q", err)
			}
		})
	}
}

func TestFromEnvReportsAllProblems(t *testing.T) {
	_, err := FromEnv(env(nil))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"FT_PROXY_SECRET is not set", "FT_HOSTS is not set"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestHostAllowed(t *testing.T) {
	cfg := Config{Hosts: []string{"csaladfa.example.org", "family.example.org"}}
	for host, want := range map[string]bool{
		"csaladfa.example.org":      true,
		"CSALADFA.example.org":      true,
		"family.example.org":        true,
		"csaladfa.example.org:443":  false,
		"csaladfa.example.org.":     false,
		"x.csaladfa.example.org":    false,
		"example.org":               false,
		"127.0.0.1:8787":            false,
		"localhost":                 false,
		"":                          false,
		"csaladfa.example.org evil": false,
	} {
		if got := cfg.HostAllowed(host); got != want {
			t.Errorf("HostAllowed(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestSecretNeverPrints(t *testing.T) {
	cfg := Config{ProxySecret: Secret(testSecret)}
	var logged strings.Builder
	logger := slog.New(slog.NewTextHandler(&logged, nil))
	logger.Info("config", "secret", cfg.ProxySecret, "cfg", cfg)
	jsonBytes, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	outputs := []string{
		fmt.Sprint(cfg.ProxySecret),
		fmt.Sprintf("%s|%v|%+v|%#v|%q|%x|%d", cfg.ProxySecret, cfg.ProxySecret, cfg.ProxySecret, cfg.ProxySecret, cfg.ProxySecret, cfg.ProxySecret, cfg.ProxySecret),
		fmt.Sprintf("%v|%+v|%#v", cfg, cfg, cfg),
		fmt.Sprintf("%v", &cfg),
		logged.String(),
		string(jsonBytes),
	}
	for i, out := range outputs {
		if strings.Contains(out, testSecret) || strings.Contains(out, testSecret[:16]) {
			t.Errorf("output %d leaks the secret: %s", i, out)
		}
	}
	if !strings.Contains(outputs[0], "redacted") {
		t.Errorf("expected a redaction marker, got %q", outputs[0])
	}
}

func TestControlSocket(t *testing.T) {
	base := map[string]string{EnvProxySecret: testSecret, EnvHosts: "csaladfa.example.org"}
	cfg, err := FromEnv(env(base))
	if err != nil || cfg.ControlSocket != "/tmp/familytree/control.sock" {
		t.Errorf("default control socket: %q %v", cfg.ControlSocket, err)
	}
	// The admin subcommands read it without the rest of the configuration.
	if sock, err := ControlSocket(env(nil)); err != nil || sock != "/tmp/familytree/control.sock" {
		t.Errorf("ControlSocket without any setting: %q %v", sock, err)
	}
	if sock, err := ControlSocket(env(map[string]string{EnvControlSocket: " /run/ft/c.sock "})); err != nil || sock != "/run/ft/c.sock" {
		t.Errorf("ControlSocket with a path: %q %v", sock, err)
	}
	for _, bad := range []string{
		"control.sock", "127.0.0.1:9000", "tcp://127.0.0.1:9000", ":9000", "/", "/tmp/../data/x.sock", "/tmp//x.sock",
		"/tmp/x.sock/", "/" + strings.Repeat("a", 120),
	} {
		if sock, err := ControlSocket(env(map[string]string{EnvControlSocket: bad})); err == nil || !strings.Contains(err.Error(), EnvControlSocket) {
			t.Errorf("%s=%q: %q, %v; want an error that names the variable", EnvControlSocket, bad, sock, err)
		}
		with := map[string]string{EnvControlSocket: bad}
		for k, v := range base {
			with[k] = v
		}
		if _, err := FromEnv(env(with)); err == nil || !strings.Contains(err.Error(), EnvControlSocket) {
			t.Errorf("FromEnv with %s=%q: %v, want an error that names the variable", EnvControlSocket, bad, err)
		}
	}
}
