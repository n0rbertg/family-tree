// Command familytree is the whole application in one static binary.
//
//	familytree serve         run the web server (the container's default)
//	familytree healthcheck   ask the local server's /healthz; exit 0 or 1
//	familytree version       print the build version
//	familytree admin ...     invite | family-link | list | reset-password: ask
//	                         the running server for a sign-in link (admin.go)
//	familytree backup ...    a consistent backup bundle from the running
//	                         server, --verify, --record, --status (backup.go)
//	familytree restore-check check a restored folder offline (backup.go)
//	familytree decode        the photo decoding child the server starts for
//	                         every upload (internal/media, child.go)
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"familytree/internal/buildinfo"
	"familytree/internal/config"
	"familytree/internal/httpd"
	"familytree/internal/media"
	"familytree/internal/webui"
)

const usage = `familytree - private family tree website

Usage:
  familytree serve         run the web server
  familytree healthcheck   check the local server; exit status 0 = healthy
  familytree version       print the build version

  familytree admin invite           print a fresh sign-in link for an administrator;
                                    on a new site, create the first administrator
  familytree admin family-link      print a fresh sign-in link for a relative
                                    who is not an administrator (180 days)
  familytree admin list             list the administrators
  familytree admin reset-password   remove a forgotten admin password
                                    ("familytree admin help" for the options)

  familytree backup > FILE          write a consistent backup bundle of the
                                    running server ("familytree backup help")
  familytree backup --verify < FILE check a bundle against its manifest
  familytree backup --record ok|failed   record the host's backup run
  familytree restore-check FOLDER   check a restored data folder offline

  familytree decode        photo decoding child process, started by the server
                           (an upload on stdin, the cleaned JPEG on stdout)

Environment: FT_PROXY_SECRET, FT_HOSTS, FT_PUBLIC_URL, FT_DATA_DIR, FT_LISTEN,
FT_QUOTA_MB, FT_MIN_FREE_MB, FT_CONTROL_SOCKET (see README.md).
`

// Exit statuses.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

func main() {
	os.Exit(runWith(os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
}

// run is runWith without standard input.
func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	return runWith(args, getenv, strings.NewReader(""), stdout, stderr)
}

func runWith(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch cmd := args[0]; cmd {
	case "serve":
		return serve(getenv, stderr)
	case "healthcheck":
		return healthcheck(getenv, stderr)
	case "admin":
		return admin(args[1:], getenv, stdout, stderr)
	case "backup":
		return backupCmd(args[1:], getenv, stdin, stdout, stderr)
	case "restore-check":
		return restoreCheck(args[1:], stdout, stderr)
	case "decode":
		return media.ChildMain(args[1:], stdin, stdout, stderr)
	case "version", "-v", "--version":
		fmt.Fprintln(stdout, buildinfo.Version)
		return exitOK
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "familytree: unknown command %q\n\n%s", cmd, usage)
		return exitUsage
	}
}

func serve(getenv func(string) string, stderr io.Writer) int {
	log := slog.New(slog.NewTextHandler(stderr, nil))
	slog.SetDefault(log)

	cfg, err := config.FromEnv(getenv)
	if err != nil {
		log.Error("invalid configuration, not starting", "err", err)
		return exitFailed
	}
	if !webui.HasBuild() {
		log.Error("this binary was built without the frontend; build the image with `make image`")
		return exitFailed
	}

	// Everything this process creates is private to its user: files 0600,
	// folders 0700 (other local users on the host are not trusted). Set
	// before the data folder is opened.
	syscall.Umask(0o077)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return runServer(ctx, cfg, webui.FS(), log, serveOptions{})
}

func healthcheck(getenv func(string) string, stderr io.Writer) int {
	cfg, err := config.FromEnv(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "healthcheck: invalid configuration:", err)
		return exitFailed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := httpd.Probe(ctx, cfg); err != nil {
		fmt.Fprintln(stderr, "healthcheck:", err)
		return exitFailed
	}
	return exitOK
}
