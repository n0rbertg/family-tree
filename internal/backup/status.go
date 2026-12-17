package backup

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"familytree/internal/store"
	"familytree/internal/tree"
)

// StatusFile is where the outcome of the host's backup runs is kept.
const StatusFile = store.DirState + "/backup.json"

// MaxAge is how old the last successful backup may be before /healthz turns
// 503 and the administrators see a warning. Two days leave room for one
// missed nightly run before anybody is alarmed.
const MaxAge = 48 * time.Hour

// maxDetail bounds the free text of a record, in bytes, before it is read.
const maxDetail = 300

// Outcomes of a backup run, and of its off-site copy.
const (
	OutcomeOK     = "ok"
	OutcomeFailed = "failed"
	// OffsiteNone: the run made no off-site copy (none is set up yet).
	OffsiteNone = "none"
)

// ErrOverdue is the health error while the last successful backup is older
// than MaxAge.
var ErrOverdue = errors.New("backup: overdue")

// ErrNoBundle refuses a record of a successful run when this server has not
// written a bundle within MaxAge: a successful run takes one, so the host
// script reports success for a run that did not happen (a bundle that
// failed, a script that records ok whatever happened). Nothing is recorded.
var ErrNoBundle = errors.New("backup: no bundle was taken from this server in the last 48 hours")

// InvalidError refuses a record; Field is "outcome", "offsite" or "detail".
type InvalidError struct{ Field string }

func (e *InvalidError) Error() string { return "backup: invalid " + e.Field }

// Run is one backup run as the host reported it (familytree backup --record).
//
// The host's free text (--detail) is never kept or shown as it is: it
// could carry a path, a bucket name, a key or the output of a command of
// the host to the admin page. What the host script writes is read into the
// fixed fields below, and everything else is dropped.
type Run struct {
	Time    time.Time `json:"time"`
	Outcome string    `json:"outcome"`
	Offsite string    `json:"offsite"`
	// Stage is where a failed run stopped: one of the Stage* codes; "" for
	// a run that did not fail.
	Stage string `json:"stage,omitempty"`
	// Bundles (kept on the host), Photos (copied) and BundleBytes (the
	// size of the newest bundle) are what a successful run reported; 0
	// when it did not say.
	Bundles     int   `json:"bundles,omitempty"`
	Photos      int   `json:"photos,omitempty"`
	BundleBytes int64 `json:"bundleBytes,omitempty"`
}

// Where a failed run stopped (Run.Stage). The host script reports
// "failed at: <step>"; its steps map to these codes.
const (
	StageStart       = "start"
	StageDiskSpace   = "disk-space"
	StageBundle      = "bundle"
	StageBundleCheck = "bundle-check"
	StagePhotos      = "photos"
	StagePruning     = "pruning"
	StageImage       = "image"
	StageOffsite     = "offsite"
	StageRecord      = "record"
	// StageUnknown: the run failed and did not say where in words this
	// server knows.
	StageUnknown = "unknown"
)

// hostStages are the step names of deploy/backup/familytree-backup.sh.
var hostStages = map[string]string{
	"start":           StageStart,
	"free disk space": StageDiskSpace,
	"bundle":          StageBundle,
	"bundle check":    StageBundleCheck,
	"photos":          StagePhotos,
	"pruning":         StagePruning,
	"image":           StageImage,
	"off-site copy":   StageOffsite,
	"record":          StageRecord,
}

// okDetail is what the host script says after a good run.
var okDetail = regexp.MustCompile(`^([0-9]{1,6}) bundles kept, ([0-9]{1,9}) photos, last bundle ([0-9]{1,15}) bytes$`)

// readDetail fills the fixed fields of run from the host's text (already
// cleaned): the counts of a good run, the step a failed run stopped at.
// Anything else in the text is dropped.
func readDetail(run *Run, detail string) {
	switch run.Outcome {
	case OutcomeFailed:
		run.Stage = StageUnknown
		if step, ok := strings.CutPrefix(detail, "failed at: "); ok {
			if code, known := hostStages[step]; known {
				run.Stage = code
			}
		}
	case OutcomeOK:
		if m := okDetail.FindStringSubmatch(detail); m != nil {
			run.Bundles, _ = strconv.Atoi(m[1])
			run.Photos, _ = strconv.Atoi(m[2])
			run.BundleBytes, _ = strconv.ParseInt(m[3], 10, 64)
		}
	}
}

// runRecord is Run as StatusFile keeps it. Detail is only read: files
// written by earlier versions kept the host's text, which is turned into
// the fixed fields when the file is read and is gone at the next write.
type runRecord struct {
	Run
	Detail string `json:"detail,omitempty"`
}

// Bundle is the last bundle this server wrote (since its start).
type Bundle struct {
	Time  time.Time `json:"time"`
	Rev   int64     `json:"rev"`
	Files int       `json:"files"`
	Bytes int64     `json:"bytes"`
	State string    `json:"state"`
}

// statusFile is StatusFile.
type statusFile struct {
	Version int `json:"version"`
	// ExpectedSince is when backups became due on this data folder: the
	// first start of the server with a tree in it, or the first time it
	// took part in a backup (a bundle was asked for, or an outcome
	// recorded), whichever came first. From then on a site without backups
	// is not "new" any more.
	ExpectedSince time.Time  `json:"expectedSince,omitzero"`
	FirstOK       time.Time  `json:"firstOk,omitzero"`
	LastOK        time.Time  `json:"lastOk,omitzero"`
	LastOffsiteOK time.Time  `json:"lastOffsiteOk,omitzero"`
	Last          *runRecord `json:"last,omitempty"`
}

const statusVersion = 1

// Status is the state of the backups, for the admin page and /healthz.
type Status struct {
	// Expected: backups have started on this data folder (see the rule in
	// Overdue). False on a new site.
	Expected      bool      `json:"expected"`
	ExpectedSince time.Time `json:"expectedSince,omitzero"`
	// FirstOK and LastOK are the first and the latest successful run,
	// LastOffsiteOK the latest run whose off-site copy worked.
	FirstOK       time.Time `json:"firstOk,omitzero"`
	LastOK        time.Time `json:"lastOk,omitzero"`
	LastOffsiteOK time.Time `json:"lastOffsiteOk,omitzero"`
	// Last is the latest run, whatever its outcome.
	Last *Run `json:"last,omitempty"`
	// LastBundle is the latest bundle this server wrote since it started.
	LastBundle *Bundle `json:"lastBundle,omitempty"`
	// Overdue: the latest successful run is more than MaxAge ago, or there
	// has been none in the MaxAge since backups started. /healthz is 503
	// while it is true. Due is when it turns true (zero while backups have
	// not started).
	Overdue bool      `json:"overdue"`
	Due     time.Time `json:"due,omitzero"`
	// OffsiteFailing: the latest run's off-site copy failed.
	OffsiteFailing bool `json:"offsiteFailing,omitempty"`
	// Unreadable: StatusFile could not be read at start. Backups count as
	// started from then on, so that a lost record cannot hide a broken
	// timer; the next record replaces the file.
	Unreadable bool `json:"unreadable,omitempty"`
}

// status computes Status from the record at time now. This is the whole
// health rule:
//
//   - The clock starts at the latest successful run (LastOK).
//   - Before the first successful run it starts when backups became due on
//     this data folder (ExpectedSince: the first start of the server with a
//     tree in it, the first bundle asked for or outcome recorded, whichever
//     came first).
//   - Before any of those, there is no clock: a site without a tree that
//     was never backed up is new, not overdue.
//
// Overdue when the clock is more than MaxAge old. Exactly MaxAge is not
// overdue yet.
func (f *statusFile) status(now time.Time, unreadable bool) Status {
	st := Status{
		Expected:      !f.ExpectedSince.IsZero() || !f.LastOK.IsZero(),
		ExpectedSince: f.ExpectedSince,
		FirstOK:       f.FirstOK,
		LastOK:        f.LastOK,
		LastOffsiteOK: f.LastOffsiteOK,
		Unreadable:    unreadable,
	}
	if f.Last != nil {
		run := f.Last.Run
		st.Last = &run
		st.OffsiteFailing = run.Offsite == OutcomeFailed
	}
	from := f.LastOK
	if from.IsZero() {
		from = f.ExpectedSince
	}
	if !from.IsZero() {
		st.Due = from.Add(MaxAge)
		st.Overdue = now.After(st.Due)
	}
	return st
}

// cleanDetail makes the host's free text safe to read: valid UTF-8, no
// control characters (line breaks and tabs become spaces), trimmed, at
// most maxDetail bytes cut at a character boundary.
func cleanDetail(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", &InvalidError{Field: "detail"}
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r) || r == ' ' || r == ' ' || unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxDetail {
		cut := maxDetail
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	return s, nil
}

// Record stores the outcome of a backup run of the host: outcome "ok" or
// "failed"; offsite "ok", "failed" or "none" ("" means "none"); detail is
// the host script's text, of which only the fixed fields of Run are kept
// (see readDetail; the text itself is neither kept nor logged).
// "ok" is refused with ErrNoBundle unless this server has written a bundle
// within MaxAge (since its start: the server keeps that in memory).
//
// The record takes effect in memory even when it cannot be written (a full
// disk); the error then says so, and the record is lost at the next restart.
func (s *Service) Record(outcome, offsite, detail string) (Status, error) {
	if outcome != OutcomeOK && outcome != OutcomeFailed {
		return Status{}, &InvalidError{Field: "outcome"}
	}
	if offsite == "" {
		offsite = OffsiteNone
	}
	if offsite != OutcomeOK && offsite != OutcomeFailed && offsite != OffsiteNone {
		return Status{}, &InvalidError{Field: "offsite"}
	}
	detail, err := cleanDetail(detail)
	if err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	if outcome == OutcomeOK && (s.bundle == nil || now.Sub(s.bundle.Time) > MaxAge) {
		s.log.Warn("backup: the host reported a successful run, but this server wrote no bundle in the last 48 hours; not recorded")
		return s.statusLocked(now), ErrNoBundle
	}
	f := &s.file
	if f.ExpectedSince.IsZero() {
		f.ExpectedSince = now
	}
	if outcome == OutcomeOK {
		f.LastOK = now
		if f.FirstOK.IsZero() {
			f.FirstOK = now
		}
	}
	if offsite == OutcomeOK {
		f.LastOffsiteOK = now
	}
	run := Run{Time: now, Outcome: outcome, Offsite: offsite}
	readDetail(&run, detail)
	f.Last = &runRecord{Run: run}
	err = s.saveLocked()
	s.log.Info("backup: the host recorded a backup run", "outcome", outcome, "offsite", offsite)
	if err != nil {
		s.log.Error("backup: the record of the backup run could not be written", "err", err)
	}
	return s.statusLocked(now), err
}

// expectLocked notes that backups have started on this data folder.
func (s *Service) expectLocked(now time.Time) {
	if !s.file.ExpectedSince.IsZero() {
		return
	}
	s.file.ExpectedSince = now
	if err := s.saveLocked(); err != nil {
		// Kept in memory; the next record writes it.
		s.log.Warn("backup: could not note that backups have started", "err", err)
	}
}

func (s *Service) saveLocked() error {
	s.file.Version = statusVersion
	err := s.st.SaveJSON(StatusFile, &s.file)
	if errors.Is(err, store.ErrNotSynced) {
		err = nil
	}
	if err == nil {
		s.unreadable = false
	}
	return err
}

func (s *Service) statusLocked(now time.Time) Status {
	st := s.file.status(now, s.unreadable)
	if s.bundle != nil {
		b := *s.bundle
		st.LastBundle = &b
	}
	return st
}

// Status returns the state of the backups. It reads nothing from disk.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked(s.clock())
}

// Health is the backups' part of /healthz: ErrOverdue while Status says
// Overdue. It reads nothing from disk.
func (s *Service) Health() error {
	st := s.Status()
	if !st.Overdue {
		return nil
	}
	from := st.LastOK
	what := "the last successful backup"
	if from.IsZero() {
		from, what = st.ExpectedSince, "no successful backup since backups started"
	}
	return fmt.Errorf("%w: %s, %s ago (more than %s)", ErrOverdue, what, s.clock().Sub(from).Round(time.Minute), MaxAge)
}

// loadStatus reads StatusFile at start. A file that cannot be read counts
// as "backups started now" (see Status.Unreadable).
func (s *Service) loadStatus() {
	var f statusFile
	found, err := s.st.LoadJSON(StatusFile, &f)
	switch {
	case err != nil:
		s.log.Error("backup: the record of earlier backups cannot be read; backups count as started now", "err", err)
		s.file = statusFile{ExpectedSince: s.clock()}
		s.unreadable = true
	case found && f.Version > statusVersion:
		s.log.Error("backup: the record of earlier backups was written by a newer version; backups count as started now",
			"version", f.Version)
		s.file = statusFile{ExpectedSince: s.clock()}
		s.unreadable = true
	default:
		if f.Last != nil && f.Last.Detail != "" {
			// Written by an earlier version, which kept the host's text.
			if d, err := cleanDetail(f.Last.Detail); err == nil {
				readDetail(&f.Last.Run, d)
			}
			f.Last.Detail = ""
		}
		s.file = f
	}
}

// startClock starts the clock of the health rule at the first start of the
// server with a tree in its data folder: from then on there is something to
// lose, and a backup timer that was never set up, or a script that dies
// before it reaches the server, must show within MaxAge like one that
// stopped. A data folder without a tree (a new site) waits for its first
// tree or backup.
func (s *Service) startClock() {
	if !s.file.ExpectedSince.IsZero() || s.tree.Status().State == tree.StateEmpty {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expectLocked(s.clock())
}
