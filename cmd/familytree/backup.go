package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"familytree/internal/backup"
	"familytree/internal/config"
	"familytree/internal/control"
)

const backupUsage = `familytree backup - the application's part of the nightly backup

Usage:
  familytree backup > bundle.tar.gz
      Ask the RUNNING server for one consistent backup bundle and write it
      to standard output (tree.ged, state/, journal/, snapshots/,
      logs/audit*, MANIFEST.json; not media/). Run on the host as
        docker compose exec -T familytree /familytree backup > bundle.tar.gz
      The bundle is checked against its manifest as it passes through. Exit
      status 0 only for a complete bundle that passed; on any failure the
      output is incomplete and must be thrown away.

  familytree backup --verify < bundle.tar.gz
      Check a bundle against its manifest. Needs no server.

  familytree backup --record ok|failed [--offsite ok|failed|none] [--detail TEXT]
      Tell the running server how the host's backup run went (the host
      script calls it at the end). The admin page shows it; /healthz turns
      503 when the last successful run is older than 48 hours. Of TEXT
      only what the host script writes is read ("N bundles kept, N photos,
      last bundle N bytes", "failed at: STEP"); the text itself is not kept.

  familytree backup --status
      Print the server's record of the backups as JSON.

  familytree restore-check FOLDER
      Check a folder with an unpacked bundle plus media/ (see
      docs/OPERATIONS.md). Needs no server.

Exit status: 0 done; 1 failed (the message says why); 2 the command line
was not understood.
`

// backupTimeout bounds the whole bundle; the controlled commands get
// adminTimeout.
const backupTimeout = 2 * time.Hour

// backupCmd is "familytree backup ...".
func backupCmd(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("familytree backup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	verify := fs.Bool("verify", false, "")
	status := fs.Bool("status", false, "")
	record := fs.String("record", "", "")
	offsite := fs.String("offsite", "", "")
	detail := fs.String("detail", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, backupUsage)
			return exitOK
		}
		fmt.Fprintf(stderr, "familytree backup: %v\n\n%s", err, backupUsage)
		return exitUsage
	}
	if fs.NArg() > 0 {
		if fs.Arg(0) == "help" && len(args) == 1 {
			fmt.Fprint(stdout, backupUsage)
			return exitOK
		}
		fmt.Fprintf(stderr, "familytree backup: unexpected argument %q\n\n%s", fs.Arg(0), backupUsage)
		return exitUsage
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	modes := 0
	for _, m := range []string{"verify", "status", "record"} {
		if set[m] {
			modes++
		}
	}
	switch {
	case modes > 1:
		fmt.Fprintf(stderr, "familytree backup: --verify, --status and --record go one at a time\n")
		return exitUsage
	case (set["offsite"] || set["detail"]) && !set["record"]:
		fmt.Fprintf(stderr, "familytree backup: --offsite and --detail belong to --record\n")
		return exitUsage
	case set["record"] && *record != backup.OutcomeOK && *record != backup.OutcomeFailed:
		fmt.Fprintf(stderr, "familytree backup: --record is ok or failed, not %q\n", *record)
		return exitUsage
	case set["offsite"] && *offsite != backup.OutcomeOK && *offsite != backup.OutcomeFailed && *offsite != backup.OffsiteNone:
		fmt.Fprintf(stderr, "familytree backup: --offsite is ok, failed or none, not %q\n", *offsite)
		return exitUsage
	}

	if *verify {
		return verifyBundle(stdin, stdout, stderr)
	}

	socket, err := config.ControlSocket(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "familytree backup: invalid configuration:", err)
		return exitFailed
	}
	client := control.Client{Socket: socket}
	switch {
	case *status:
		ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
		defer cancel()
		st, err := client.BackupStatus(ctx)
		if err != nil {
			return backupFailed(stderr, "--status", err)
		}
		out, _ := json.MarshalIndent(st, "", "  ")
		fmt.Fprintf(stdout, "%s\n", out)
		return exitOK
	case set["record"]:
		ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
		defer cancel()
		st, err := client.RecordBackup(ctx, control.RecordRequest{Outcome: *record, Offsite: *offsite, Detail: *detail})
		if err != nil {
			return backupFailed(stderr, "--record", err)
		}
		fmt.Fprintf(stderr, "familytree backup: recorded %q (off-site %q).\n", st.Last.Outcome, st.Last.Offsite)
		if st.Overdue {
			fmt.Fprintf(stderr, "familytree backup: the last successful backup is more than %s ago; /healthz answers 503.\n", backup.MaxAge)
		}
		return exitOK
	}
	return takeBundle(client, stdout, stderr)
}

// takeBundle streams a bundle from the server to stdout and checks it on
// the way through.
func takeBundle(client control.Client, stdout, stderr io.Writer) int {
	if isTerminal(stdout) {
		fmt.Fprintf(stderr, "familytree backup: standard output is a terminal; send it to a file:\n"+
			"  docker compose exec -T familytree /familytree backup > bundle.tar.gz\n")
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), backupTimeout)
	defer cancel()
	body, err := client.Backup(ctx)
	if err != nil {
		return backupFailed(stderr, "", err)
	}
	defer body.Close()
	out := &writeErr{w: stdout}
	m, err := backup.Verify(io.TeeReader(body, out))
	if out.err != nil {
		fmt.Fprintf(stderr, "familytree backup: FAILED: the bundle could not be written to standard output: %v\n", out.err)
		return exitFailed
	}
	if err != nil {
		fmt.Fprintf(stderr, "familytree backup: FAILED: the bundle is incomplete or damaged and must not be kept: %v\n"+
			"The server log says more (docker compose logs familytree).\n", err)
		return exitFailed
	}
	fmt.Fprintf(stderr, "familytree backup: %s\n", summary(m))
	return exitOK
}

// writeErr remembers the first error of the writer it wraps.
type writeErr struct {
	w   io.Writer
	err error
}

func (w *writeErr) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.w.Write(p)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}

// isTerminal reports whether a standard stream is a terminal.
func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// summary is one line about a bundle: counts and the time, nothing else.
func summary(m backup.Manifest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "bundle of %s: tree revision %d (%s, %d people, %d families), %d files, %d bytes, %d photos referenced",
		m.Created.UTC().Format(time.RFC3339), m.Tree.Rev, m.Tree.State, m.Tree.People, m.Tree.Families,
		m.Counts.Files, m.Counts.Bytes, m.Counts.Media)
	if m.Counts.MediaMissing > 0 {
		fmt.Fprintf(&b, " (%d of them were missing already)", m.Counts.MediaMissing)
	}
	if m.Tree.NeedsAdmin {
		b.WriteString("; the tree NEEDS AN ADMINISTRATOR (read-only) in this bundle")
	}
	if m.Accounts.Unavailable {
		b.WriteString("; the server could not read its account data")
	}
	if m.Accounts.Unsaved {
		b.WriteString("; changes were waiting in the server's memory for disk space")
	}
	return b.String()
}

// verifyBundle is "familytree backup --verify".
func verifyBundle(stdin io.Reader, stdout, stderr io.Writer) int {
	if isTerminal(stdin) {
		fmt.Fprintf(stderr, "familytree backup --verify: give the bundle on standard input: familytree backup --verify < bundle.tar.gz\n")
		return exitUsage
	}
	m, err := backup.Verify(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "familytree backup --verify: FAILED: %v\n", err)
		return exitFailed
	}
	fmt.Fprintf(stdout, "ok: %s\n", summary(m))
	return exitOK
}

func backupFailed(stderr io.Writer, what string, err error) int {
	prefix := "familytree backup"
	if what != "" {
		prefix += " " + what
	}
	var ce *control.Error
	switch {
	case errors.Is(err, control.ErrNotRunning):
		fmt.Fprintf(stderr, "%s: the server is not running here: nothing answers on its control socket.\n", prefix)
	case errors.Is(err, control.ErrNotAllowed):
		fmt.Fprintf(stderr, "%s: this user may not use the server's control socket; run the command as the server's user (without -u).\n", prefix)
	case errors.As(err, &ce) && ce.Code == control.CodeBusy:
		fmt.Fprintf(stderr, "%s: another backup is being taken right now; try again when it has finished.\n", prefix)
	case errors.As(err, &ce) && ce.Code == control.CodeStorageFull:
		fmt.Fprintf(stderr, "%s: the server could not write the record (the disk or the quota is full); it holds it in memory until the next restart.\n", prefix)
	case errors.As(err, &ce) && ce.Code == control.CodeInvalidInput:
		fmt.Fprintf(stderr, "%s: the server refused the %s.\n", prefix, ce.Field)
	case errors.As(err, &ce) && ce.Code == control.CodeNoBundle:
		fmt.Fprintf(stderr, "%s: FAILED: not recorded: this server has written no bundle in the last 48 hours, so the run cannot have succeeded; check that the script takes the bundle first.\n", prefix)
	case errors.As(err, &ce) && ce.Code == control.CodeUnavailable:
		fmt.Fprintf(stderr, "%s: this server has no backup service.\n", prefix)
	case errors.As(err, &ce):
		fmt.Fprintf(stderr, "%s: the server could not do it (%s); its log says why.\n", prefix, ce.Code)
	default:
		fmt.Fprintf(stderr, "%s: %v\n", prefix, err)
	}
	return exitFailed
}

// restoreCheck is "familytree restore-check FOLDER". The canonical hash of
// the tree is the only line on standard output, so that two instances can
// be compared with a plain string comparison.
func restoreCheck(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(stdout, backupUsage)
		return exitOK
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(stderr, "familytree restore-check: give one folder: familytree restore-check FOLDER\n")
		return exitUsage
	}
	rep, err := backup.RestoreCheck(args[0])
	for _, n := range rep.Notes {
		fmt.Fprintf(stderr, "familytree restore-check: note: %s\n", n)
	}
	var ve *backup.VerifyError
	switch {
	case errors.As(err, &ve):
		fmt.Fprintf(stderr, "familytree restore-check: FAILED, %d problems:\n", len(ve.Problems))
		for _, p := range ve.Problems {
			fmt.Fprintf(stderr, "  - %s\n", p)
		}
		return exitFailed
	case err != nil:
		fmt.Fprintf(stderr, "familytree restore-check: FAILED: %v\n", err)
		return exitFailed
	}
	fmt.Fprintf(stderr, "familytree restore-check: ok: %s; %d photos present with the right content", summary(rep.Manifest), rep.Photos)
	if rep.SnapshotPhotos > 0 {
		fmt.Fprintf(stderr, ", and %d more that only the snapshots need", rep.SnapshotPhotos)
	}
	fmt.Fprintln(stderr)
	fmt.Fprintln(stdout, rep.Canonical)
	return exitOK
}
