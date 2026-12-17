package main

import (
	"bytes"
	"strings"
	"testing"

	"familytree/internal/buildinfo"
)

func noEnv(string) string { return "" }

func TestRunCommands(t *testing.T) {
	cases := []struct {
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{nil, exitUsage, "", "Usage:"},
		{[]string{"version"}, exitOK, buildinfo.Version + "\n", ""},
		{[]string{"help"}, exitOK, "Usage:", ""},
		{[]string{"frobnicate"}, exitUsage, "", `unknown command "frobnicate"`},
		// The decode child: an empty upload is refused with its code
		// (exit 3), an unknown flag is a usage error.
		{[]string{"decode"}, 3, "", "refused photo-empty"},
		{[]string{"decode", "-rotate", "45"}, exitUsage, "", "invalid arguments"},
		{[]string{"backup", "--frobnicate"}, exitUsage, "", "flag provided but not defined"},
		{[]string{"backup", "--record", "maybe"}, exitUsage, "", "--record is ok or failed"},
		{[]string{"backup", "--verify", "--status"}, exitUsage, "", "one at a time"},
		{[]string{"backup", "--detail", "x"}, exitUsage, "", "belong to --record"},
		{[]string{"backup", "--record", "ok", "--offsite", "s3"}, exitUsage, "", "--offsite is ok, failed or none"},
		{[]string{"backup", "help"}, exitOK, "familytree backup --verify", ""},
		{[]string{"restore-check"}, exitUsage, "", "give one folder"},
		// Without a server the commands that need one fail cleanly.
		{[]string{"backup", "--status"}, exitFailed, "", "nothing answers on its control socket"},
		{[]string{"backup", "--record", "ok"}, exitFailed, "", "nothing answers on its control socket"},
		{[]string{"backup"}, exitFailed, "", "nothing answers on its control socket"},
		// --verify of something that is not a bundle.
		{[]string{"backup", "--verify"}, exitFailed, "", "not a gzip stream"},
		// Without configuration both real commands fail cleanly.
		{[]string{"serve"}, exitFailed, "", "FT_PROXY_SECRET is not set"},
		{[]string{"healthcheck"}, exitFailed, "", "FT_PROXY_SECRET is not set"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tc.args, noEnv, &stdout, &stderr)
			if code != tc.wantCode {
				t.Errorf("exit status = %d, want %d", code, tc.wantCode)
			}
			if !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Errorf("stdout %q does not contain %q", stdout.String(), tc.wantStdout)
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr %q does not contain %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

func TestHealthcheckFailsWhenNothingListens(t *testing.T) {
	env := map[string]string{
		"FT_PROXY_SECRET": strings.Repeat("ab", 32),
		"FT_HOSTS":        "csaladfa.example.org",
		"FT_LISTEN":       "127.0.0.1:1", // nothing listens on port 1
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"healthcheck"}, func(k string) string { return env[k] }, &stdout, &stderr)
	if code != exitFailed {
		t.Errorf("exit status = %d, want %d", code, exitFailed)
	}
	if strings.Contains(stderr.String(), env["FT_PROXY_SECRET"]) {
		t.Errorf("stderr leaks the secret: %q", stderr.String())
	}
}
