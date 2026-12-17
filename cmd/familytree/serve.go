package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"runtime"
	"sync/atomic"
	"time"

	"familytree/internal/auth"
	"familytree/internal/backup"
	"familytree/internal/buildinfo"
	"familytree/internal/config"
	"familytree/internal/control"
	"familytree/internal/httpd"
	"familytree/internal/media"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// maintainEvery is how often the housekeeping of the tree runs after the
// run at start (daily snapshot, retention of snapshots, trash and imports;
// see tree.Service.Maintain). The daily snapshot is taken by the first run
// of a UTC day.
const maintainEvery = time.Hour

// flushEvery is how often the accounts are asked to write what an earlier
// change could not (a sign-out or a disabling on a full disk, an audit
// entry). It costs nothing while nothing is waiting; when something is, the
// hourly housekeeping would leave too long a time in which a restart undoes
// a revocation.
const flushEvery = 20 * time.Second

// serveOptions are the seams the tests use; the zero value is production.
type serveOptions struct {
	// listener, when set, is served on instead of listening on cfg.Listen.
	listener net.Listener
	// maintainEvery overrides the housekeeping interval, flushEvery that
	// of the accounts' retry.
	maintainEvery time.Duration
	flushEvery    time.Duration
	// storeOptions may change how the data folder is opened (a fake disk).
	storeOptions func(*store.Options)
	// ready is called once the server is listening and the data is open.
	ready func(svc *tree.Service)
	// maintained is called after every housekeeping run.
	maintained func(tree.MaintainReport, error)
	// backupClock is the clock of the backup record (nil: time.Now).
	backupClock func() time.Time
}

// runServer is "familytree serve" after the configuration has been read:
//
//  1. Open the data folder. It is locked for this process; when another
//     instance has it, this one says so and exits.
//  2. Open the tree. A tree.ged that cannot be read or fails validation is
//     not a reason to stop: the service comes up read-only ("needs admin")
//     and the site shows what there is. Then open the accounts and
//     sessions, which likewise come up whatever the state files look like
//     (auth.Open).
//  3. Listen, open the control channel of "familytree admin ..." (a unix
//     socket of this process's own; see startControl), start the
//     housekeeping (now, then hourly) and serve.
//  4. On SIGTERM: stop accepting connections and let requests in flight
//     finish (httpd.ShutdownTimeout, inside compose's stop_grace_period),
//     stop the control channel and the housekeeping, close the tree
//     (which waits for a save in flight: a change is in the journal and in
//     tree.ged, or in neither), then release the data folder.
//
// A data folder that cannot be opened at all (missing, not writable, a
// state file the operating system will not read) ends the process with a
// message. Docker starts it again, and until somebody has fixed the folder
// nginx shows its "the site is restarting" page: the application has nothing
// to show or to sign anybody in with.
func runServer(ctx context.Context, cfg config.Config, web fs.FS, log *slog.Logger, opt serveOptions) int {
	sopt := store.Options{Quota: cfg.QuotaBytes, MinFree: cfg.MinFreeBytes}
	if cfg.MinFreeBytes == 0 {
		sopt.MinFree = -1 // for the store, 0 means "the default" and a negative value "no floor"
	}
	if opt.storeOptions != nil {
		opt.storeOptions(&sopt)
	}
	st, err := store.Open(cfg.DataDir, sopt)
	switch {
	case errors.Is(err, store.ErrLocked):
		log.Error("another familytree process is already using the data folder; not starting a second one",
			"data_dir", cfg.DataDir)
		return exitFailed
	case err != nil:
		log.Error("cannot open the data folder, not starting", "data_dir", cfg.DataDir, "err", err)
		return exitFailed
	}
	closeStore := func() {
		if err := st.Close(); err != nil {
			log.Warn("closing the data folder", "err", err)
		}
	}

	// The photo pipeline (internal/media): uploads are decoded by
	// "familytree decode" children of this very program, and photos in an
	// imported ZIP are checked by it before the tree takes them. An import
	// reads its file into memory only while no decode child runs (the
	// decode slot is the tree's Exclusive): each of the two can take a
	// large part of the container's memory limit, both together would not
	// fit.
	photos, err := media.New(st, media.Options{Logger: log})
	if err != nil {
		log.Error("cannot start the photo pipeline, not starting", "err", err)
		closeStore()
		return exitFailed
	}

	svc, err := tree.Open(st, tree.ServiceOptions{Logger: log, CheckMedia: photos.CheckImported, Exclusive: photos.Exclusive})
	if err != nil {
		log.Error("cannot open the tree, not starting", "data_dir", cfg.DataDir, "err", err)
		closeStore()
		return exitFailed
	}
	// treeOpen is the tree's part of /healthz: false from the moment the
	// shutdown closes the service.
	var treeOpen atomic.Bool
	treeOpen.Store(true)
	closeTree := func() {
		treeOpen.Store(false)
		if err := svc.Close(); err != nil {
			log.Warn("closing the tree", "err", err)
		}
	}
	logTreeStatus(log, svc.Status())

	// Accounts, invites and sessions: who the API's requests come from.
	accounts, err := auth.Open(st, auth.Options{Logger: log})
	if err != nil {
		log.Error("cannot open the accounts, not starting", "data_dir", cfg.DataDir, "err", err)
		closeTree()
		closeStore()
		return exitFailed
	}
	closeData := func() {
		closeTree()
		if err := accounts.Close(); err != nil {
			log.Warn("closing the audit log", "err", err)
		}
		closeStore()
	}

	// Backup bundles for "familytree backup" and the record of the host's
	// backup runs (/healthz, the admin page).
	backups, err := backup.Open(backup.Options{
		Store: st, Tree: svc, Auth: accounts, Version: buildinfo.Version, Now: opt.backupClock, Logger: log,
	})
	if err != nil {
		log.Error("cannot start", "err", err)
		closeData()
		return exitFailed
	}

	srv, err := httpd.New(httpd.Options{
		Config: cfg,
		Web:    web,
		Checks: []httpd.Check{
			// Disk under the floor, data folder not writable.
			{Name: "store", Fn: st.Health},
			{Name: "tree", Fn: func() error {
				if !treeOpen.Load() {
					return tree.ErrClosed
				}
				return nil
			}},
			// The account data could not be read at start (nobody can
			// sign in), or a revocation or an audit entry is in memory
			// only: a server in that state must not pass for healthy to
			// whoever checks before a restart or after a rollback.
			{Name: "auth", Fn: accounts.Health},
			// The last successful backup is more than 48 hours old
			// (backup.Status.Overdue has the rule; a new site is not).
			{Name: "backup", Fn: backups.Health},
		},
		Logger: log,
		Auth:   accounts,
		Tree:   svc,
		Media:  photos,
		Store:  st,
		Backup: backups,
	})
	if err != nil {
		log.Error("cannot start", "err", err)
		closeData()
		return exitFailed
	}
	ln := opt.listener
	if ln == nil {
		if ln, err = net.Listen("tcp", cfg.Listen); err != nil {
			log.Error("cannot listen", "listen", cfg.Listen, "err", err)
			closeData()
			return exitFailed
		}
	}

	// The control channel stops with ctx (SIGTERM) or when this function is
	// done, and before the accounts are closed.
	cctx, stopControl := context.WithCancel(ctx)
	controlDone := startControl(cctx, cfg, accounts, backups, log)

	every := opt.maintainEvery
	if every <= 0 {
		every = maintainEvery
	}
	// The housekeeping stops with ctx (SIGTERM), at the same moment the
	// HTTP server starts to drain, or when this function is done.
	hctx, stopHousekeeping := context.WithCancel(ctx)
	housekeeping := make(chan struct{})
	go func() {
		defer close(housekeeping)
		maintainLoop(hctx, svc, accounts, photos, every, log, opt.maintained)
	}()
	flushing := make(chan struct{})
	go func() {
		defer close(flushing)
		flushLoop(hctx, accounts, opt.flushEvery, log)
	}()

	log.Info("familytree starting",
		"version", buildinfo.Version,
		"go", runtime.Version(),
		"listen", ln.Addr().String(),
		"hosts", cfg.Hosts,
		"public_url", cfg.PublicURL,
		"data_dir", cfg.DataDir,
	)
	if opt.ready != nil {
		opt.ready(svc)
	}
	code := exitOK
	if err := srv.Serve(ctx, ln); err != nil {
		log.Error("server stopped with an error", "err", err)
		code = exitFailed
	}
	// Serve returns when ctx is done and the requests have finished (or had
	// their time), or at once when the listener failed. Wait for a
	// housekeeping run in flight, then close in order: the tree (its Close
	// waits for a save that a request which outlived the grace period may
	// still be in), then the data folder.
	stopControl()
	<-controlDone
	stopHousekeeping()
	<-housekeeping
	<-flushing
	closeData()
	log.Info("familytree stopped")
	return code
}

// startControl opens the control channel of "familytree admin ..."
// (internal/control) and serves it until ctx is done; the channel it returns
// is closed when that has stopped and the socket is gone.
//
// The channel is a unix socket in a folder of this process's own, never a
// TCP port and never a route of the HTTP server: nothing that comes through
// nginx or the published port can reach it. It is opened only after the data
// folder is locked, so a second "familytree serve" that is about to give up
// cannot take the socket of the one that runs.
//
// A control channel that cannot be opened does not keep the site from the
// family: the server runs without it and says so loudly, because until the
// next start nobody can be given a first or a new admin link.
func startControl(ctx context.Context, cfg config.Config, accounts *auth.Service, backups *backup.Service, log *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	if cfg.ControlSocket == "" {
		log.Warn("no control socket configured: \"familytree admin\" commands cannot reach this server")
		close(done)
		return done
	}
	ctl, err := control.Listen(control.Options{
		Socket:    cfg.ControlSocket,
		Auth:      accounts,
		PublicURL: cfg.PublicURL,
		Backup:    backups,
		Logger:    log,
	})
	if err != nil {
		log.Error("the control channel could not be opened: \"familytree admin\" commands will not work until the "+
			"server is started again with this fixed", "socket", cfg.ControlSocket, "err", err)
		close(done)
		return done
	}
	log.Info("control channel open", "socket", cfg.ControlSocket)
	go func() {
		defer close(done)
		if err := ctl.Serve(ctx); err != nil {
			log.Error("the control channel stopped: \"familytree admin\" commands will not work until the next start", "err", err)
		}
	}()
	return done
}

// logTreeStatus says at start what state the tree is in. Counts and codes
// only: names of people never go to the log.
func logTreeStatus(log *slog.Logger, st tree.Status) {
	attrs := []any{"state", string(st.State), "rev", st.Rev, "people", st.People, "families", st.Families}
	if st.JournalBadLines > 0 || st.JournalSetAside > 0 {
		attrs = append(attrs, "journal_bad_lines", st.JournalBadLines, "journal_files_set_aside", st.JournalSetAside)
	}
	if st.State != tree.StateNeedsAdmin {
		log.Info("tree opened", attrs...)
		return
	}
	codes := map[string]int{}
	for _, p := range st.Problems {
		codes[p.Code]++
	}
	attrs = append(attrs, "reason", st.LoadError, "problems", len(st.Problems), "problem_codes", codes)
	log.Error("the tree is READ-ONLY and needs an administrator: tree.ged cannot be read as this application "+
		"wrote it or fails validation. The site shows what can be read; repair, restore a snapshot or import a file",
		attrs...)
}

// maintainLoop runs the housekeeping now and then every interval until ctx
// is done: the tree's (snapshots, retention, photos nobody refers to), the
// photo cache's (small versions of photos no longer in media/) and the
// accounts' (sessions and invites that have run out, and whatever a full
// disk kept from being written). A run that fails is logged and tried again at the next turn; a
// run in flight when ctx ends is finished, not cut off.
func maintainLoop(ctx context.Context, svc *tree.Service, accounts *auth.Service, photos *media.Library, every time.Duration, log *slog.Logger, done func(tree.MaintainReport, error)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		rep, err := svc.Maintain()
		if errors.Is(err, tree.ErrClosed) {
			return
		}
		logMaintain(log, rep, err)
		// The small versions follow their photos: a photo the tree has
		// moved to the trash keeps no thumbnail in cache/.
		if gone, serr := photos.SweepCache(); serr != nil {
			log.Warn("housekeeping of the photo cache: not everything could be removed; it is tried again at the next run", "err", serr)
		} else if len(gone) > 0 {
			log.Info("housekeeping of the photo cache", "small_versions_removed_for", len(gone))
		}
		if aerr := accounts.Maintain(); aerr != nil {
			log.Warn("housekeeping of the accounts: not everything could be written; it is tried again at the next run", "err", aerr)
		}
		if done != nil {
			done(rep, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// flushLoop asks the accounts every interval to write what could not be
// written when it happened, until ctx is done. The outcome is logged when it
// changes, not at every turn: while a disk is full that would be a line every
// few seconds (the auth service logs each failed write itself).
func flushLoop(ctx context.Context, accounts *auth.Service, every time.Duration, log *slog.Logger) {
	if every <= 0 {
		every = flushEvery
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	waiting := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		err := accounts.Flush()
		switch {
		case err != nil && !waiting:
			log.Warn("accounts: changes are in effect that are not on disk yet; trying again every "+every.String(), "err", err)
		case err == nil && waiting:
			log.Info("accounts: everything is on disk again")
		}
		waiting = err != nil
	}
}

func logMaintain(log *slog.Logger, rep tree.MaintainReport, err error) {
	attrs := []any{}
	add := func(key string, n int) {
		if n > 0 {
			attrs = append(attrs, key, n)
		}
	}
	if rep.Snapshot != "" {
		attrs = append(attrs, "snapshot", rep.Snapshot)
	}
	add("snapshots_deleted", len(rep.SnapshotsDeleted))
	add("snapshots_dropped_early", len(rep.SnapshotsDropped))
	add("trash_purged", len(rep.TrashPurged))
	add("media_trashed", len(rep.MediaTrashed))
	add("media_restored", len(rep.MediaRestored))
	add("media_pending", rep.MediaPending)
	add("imports_deleted", len(rep.ImportsDeleted))
	switch {
	case err != nil:
		log.Warn("housekeeping: a step failed; it is tried again at the next run", append(attrs, "err", err)...)
	case len(attrs) > 0:
		log.Info("housekeeping", attrs...)
	}
}
