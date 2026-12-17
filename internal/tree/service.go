package tree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

// TreeFile is the name of the canonical tree in the data folder.
const TreeFile = "tree.ged"

// DefaultMaxZipBytes is the largest ZIP export an import takes by default:
// nginx's body limit of the import route (client_max_body_size 32m, which
// is 32 MiB), so that nothing nginx lets through is refused here for its
// size and nothing larger is ever stored.
const DefaultMaxZipBytes int64 = 32 << 20

// AnyRev as the base revision of Apply switches the revision check off. It
// is for command-line tools and tests; a request from a browser always
// carries the revision the user was looking at.
const AnyRev int64 = -1

// State says what the service can do right now.
type State string

const (
	// StateEmpty: there is nobody in the tree yet. The application offers
	// "Start with yourself" and "Load a family tree file".
	StateEmpty State = "empty"
	// StateReady: the tree can be read and edited.
	StateReady State = "ready"
	// StateNeedsAdmin: tree.ged could not be read or failed validation.
	// The tree (as far as it can be read) is shown read-only until an
	// administrator repairs it, restores a snapshot or imports a file.
	StateNeedsAdmin State = "needs-admin"
)

// Errors of the service, besides the refusals of the operations. Test with
// errors.Is.
var (
	// ErrStale: the change was made against an older revision of the tree
	// than the current one. The error is a *StaleError. The API answers
	// 409 and the client fetches the tree again, keeping what was typed.
	ErrStale = errors.New("tree: the tree has changed since it was loaded")
	// ErrNothingToUndo: the account has no latest change of its own that
	// can be undone (none at all, already undone, or its latest entry is
	// an undo, an import or a restore).
	ErrNothingToUndo = errors.New("tree: nothing to undo")
	// ErrNotEmpty: "Start with yourself" on a tree that has people.
	ErrNotEmpty = errors.New("tree: the tree is not empty")
	// ErrNoSnapshot: no snapshot with that name.
	ErrNoSnapshot = errors.New("tree: no such snapshot")
	// ErrSnapshotInvalid: the snapshot cannot be read back as a tree.
	ErrSnapshotInvalid = errors.New("tree: the snapshot cannot be read")
	// ErrClosed: the service was closed.
	ErrClosed = errors.New("tree: service closed")
)

// StaleError is the conflict of a concurrent edit: Base is the revision the
// change was made against, Current the revision of the tree now.
type StaleError struct {
	Base, Current int64
}

func (e *StaleError) Error() string {
	return fmt.Sprintf("tree: the tree has changed since it was loaded (revision %d, now %d)", e.Base, e.Current)
}

// Is makes errors.Is(err, ErrStale) true.
func (e *StaleError) Is(target error) bool { return target == ErrStale }

// ServiceOptions configure Open. The zero value gives the production defaults.
type ServiceOptions struct {
	// Now is the clock (journal times, snapshot names, the 110-year rule);
	// nil means time.Now.
	Now func() time.Time
	// UID returns a new _UID value; nil means a random UUID.
	UID func() string
	// Logger receives what happens outside a request (a crash that was
	// resolved at start, a photo that could not be moved); nil means
	// slog.Default().
	Logger *slog.Logger

	// Limits bound an imported GEDCOM file; the zero value means
	// gedcom.DefaultLimits (20 MB, line, depth and record caps).
	Limits gedcom.Limits
	// MaxZipBytes bounds an uploaded ZIP export, MaxMediaBytes one photo in
	// it and MaxZipMedia the number of photos. Zero means DefaultMaxZipBytes
	// (32 MiB: what nginx lets through on POST /api/admin/import), 32 MiB
	// and 20,000.
	MaxZipBytes   int64
	MaxMediaBytes int64
	MaxZipMedia   int
	// ImportTTL is how long an analysed import waits for its confirmation;
	// zero means 30 minutes.
	ImportTTL time.Duration
	// CheckMedia, when set, is called for every photo of a ZIP import
	// before it is accepted, with its id and its content as a stream (at
	// most MaxMediaBytes; a photo is never held in memory as a whole); an
	// error refuses the import. The media pipeline plugs in its decoder
	// here. The built-in checks (name is the SHA-256 of the content, JPEG
	// signature, size, stored uncompressed in the archive) always run, and
	// run first.
	CheckMedia func(id string, content io.Reader) error
	// Exclusive, when set, is held while an import turns a file into a
	// tree in memory (the analysis, and the confirmation that reads the
	// file again): it waits until it may, as long as ctx allows, and
	// returns the function that lets go. The media pipeline's decode slot
	// plugs in here (media.Library.Exclusive), so that the two largest
	// users of memory, an import near its limits and a decode child, never
	// run at the same time inside the container's memory limit.
	Exclusive func(ctx context.Context) (release func(), err error)

	// KeepDaily and KeepForced are the numbers of daily and forced
	// snapshots kept (zero: 60 and 20), KeepImports the number of imported
	// files kept in imports/ (zero: 5).
	KeepDaily   int
	KeepForced  int
	KeepImports int
	// OrphanGrace is how long a photo may lie in media/ without the tree
	// referring to it before Maintain moves it to the trash: long enough
	// for an upload to be attached to a person. Default 24 hours.
	OrphanGrace time.Duration
	// TrashGrace is the least time a removed photo stays in the trash, so
	// that an undo finds it; after that it stays for as long as a kept
	// snapshot mentions it. Zero means 30 days.
	TrashGrace time.Duration

	// JournalMaxBytes and JournalKeep rotate the journal: a file is closed
	// before it would grow past JournalMaxBytes and JournalKeep closed
	// files are kept. Zero means 8 MiB and 9 (80 MB at most).
	JournalMaxBytes int64
	JournalKeep     int
}

func (o *ServiceOptions) defaults() {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Limits == (gedcom.Limits{}) {
		o.Limits = gedcom.DefaultLimits()
	}
	if o.MaxZipBytes <= 0 {
		o.MaxZipBytes = DefaultMaxZipBytes
	}
	if o.MaxMediaBytes <= 0 {
		o.MaxMediaBytes = 32 << 20
	}
	if o.MaxZipMedia <= 0 {
		o.MaxZipMedia = 20000
	}
	if o.ImportTTL <= 0 {
		o.ImportTTL = 30 * time.Minute
	}
	if o.KeepDaily <= 0 {
		o.KeepDaily = 60
	}
	if o.KeepForced <= 0 {
		o.KeepForced = 20
	}
	if o.KeepImports <= 0 {
		o.KeepImports = 5
	}
	if o.OrphanGrace <= 0 {
		o.OrphanGrace = 24 * time.Hour
	}
	if o.TrashGrace <= 0 {
		o.TrashGrace = 30 * 24 * time.Hour
	}
	if o.JournalMaxBytes <= 0 {
		o.JournalMaxBytes = 8 << 20
	}
	if o.JournalKeep <= 0 {
		o.JournalKeep = 9
	}
}

// Service owns tree.ged: it is the single writer of the file and the only
// holder of the Tree in memory. All methods are safe for concurrent use;
// reads share a lock, every change takes it exclusively and holds it until
// the change is in the journal and in the file.
//
// A change is saved in this order, each step flushed to disk before the
// next: the xref counters, the journal entry (with the SHA-256 of tree.ged
// before and after), tree.ged itself (temporary file, fsync, rename). Only
// then does the caller hear that the change was saved. If the process dies
// between the journal and the file, Open sees that the file still has the
// "before" hash of the last entry and marks the entry as never applied.
type Service struct {
	st  *store.Store
	opt ServiceOptions
	log *slog.Logger

	// journalReads counts the reads of the whole journal (the tests hold
	// RevertBy to a few, however many changes it takes back).
	journalReads atomic.Int64

	mu     sync.RWMutex
	closed bool
	t      *Tree
	// rev is the revision clients see. It grows by one with every change
	// that reached the file, and by nothing else.
	rev int64
	// hash is the SHA-256 of tree.ged as it is on disk, "" without a file.
	hash string
	// loadErr is why tree.ged is not accepted as the tree (nil when it
	// is): it is not in canonical form, announces another GEDCOM version,
	// or has people without a _UID of their own. See loadLocked.
	loadErr error
	// savedCounters are the xref counters as they are in state/xref.json.
	savedCounters Counters

	journal *store.Log
	seq     int64            // sequence number of the last journal entry
	latest  map[string]int64 // account -> its latest applied entry
	undone  map[int64]int64  // entry -> the entry that took it back
	recent  []Entry          // the last few entries in full, newest last
	// floor is the number of the latest entry that replaced the whole tree
	// (see Entry.replacesTree). Entries up to it cannot be undone.
	floor int64
	// created and touched are the journal by record, for the tree as it is
	// now: the change that added a record, and the latest change that
	// touched it. latestTouch is each account's latest entry. All three are
	// kept by index and forgotten where the whole tree was replaced; see
	// Trail and LatestBy.
	created     map[string]Touch
	touched     map[string]Touch
	latestTouch map[string]actorTouch
	// requests are the changes made by a request with an id of the
	// client's (ApplyRequest), by account and id, the oldest first in
	// requestOrder; at most maxRequests are kept. Forgotten, like the
	// trails, where the whole tree was replaced.
	requests     map[string]doneRequest
	requestOrder []string
	// request is the id of the request ApplyRequest is applying (with
	// the lock held), for its journal entry.
	request string
	// journalBadLines and journalSetAside are what Open found wrong with
	// the journal: lines it could not read and skipped, and whole files it
	// could not read and moved aside.
	journalBadLines int
	journalSetAside int

	// lastReleased are the photos the last applied entry of the journal set
	// free; Open moves them to the trash if a crash kept the save from it.
	lastReleased []string
	// inFlight is the entry that is in the journal but not yet in the file.
	inFlight *Entry

	pending *pendingImport
	trash   map[string]time.Time // media id -> when it went to the trash
	// pendingMedia are the photos that should have moved between media/
	// and trash/ and could not, because the receiving folder is full:
	// media id -> where it belongs (toTrash, toMedia). Kept in
	// state/media-pending.json; Maintain tries again.
	pendingMedia map[string]string
	// snapshotsDropped are snapshots deleted before their time because
	// snapshots/ was full (see makeSnapshotRoomLocked); droppedTotal counts
	// them since the start, for Status.
	snapshotsDropped []string
	droppedTotal     int

	// snapMedia are the media ids each snapshot mentions, by name (a
	// snapshot never changes once written); see snapshotMedia. Guarded by
	// snapMu, not mu: it is filled without the service's lock.
	snapMu    sync.Mutex
	snapMedia map[string][]string

	// hook, when set by a test, is called between the steps of a save.
	hook func(step string)
}

// The steps a test can stop a save at.
const (
	stepBeforeJournal = "before-journal"
	stepJournalled    = "journalled"
	stepTreeWritten   = "tree-written"
	stepDone          = "done"
)

func (s *Service) at(step string) {
	if s.hook != nil {
		s.hook(step)
	}
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// header is what the HEAD record says about this application. It is the
// same on every save (no date, no build version), so that a save changes
// nothing but the records it is about.
func header() gedcom.Header {
	return gedcom.Header{System: "FAMILYTREE", Product: "Családfa"}
}

func (s *Service) treeOptions(c Counters) Options {
	return Options{Counters: c, UID: s.opt.UID, Now: s.opt.Now}
}

// fitJournal returns the rotation that fits a journal folder of the given
// cap: the file being written, keep closed files, and one file's worth of
// room to spare (for what a damaged journal leaves beside them). When the
// configured rotation does not fit, the files get smaller; when they would
// get smaller than a few large entries, fewer of them are kept instead, and
// the oldest history goes first.
func fitJournal(limit, maxBytes int64, keep int) (int64, int) {
	const least = 256 << 10
	if limit <= 0 || maxBytes*int64(keep+2) <= limit {
		return maxBytes, keep
	}
	per := limit / int64(keep+2)
	for per < least && keep > 1 {
		keep--
		per = limit / int64(keep+2)
	}
	return min(per, maxBytes), keep
}

// Open loads the tree from the data folder and brings the journal and the
// file into agreement. It fails only when the data folder itself cannot be
// used (state files unreadable for the operating system, a journal file
// that can neither be read nor moved aside). A tree.ged that is missing
// gives an empty tree; one that cannot be read, is not what this
// application writes or fails validation gives a read-only service in
// StateNeedsAdmin. A damaged journal never keeps the tree from being
// served: see Status.JournalBadLines and JournalSetAside.
//
// The store must stay open for as long as the service is used; Close closes
// the journal, not the store.
func Open(st *store.Store, opt ServiceOptions) (*Service, error) {
	opt.defaults()
	s := &Service{
		st:     st,
		opt:    opt,
		log:    opt.Logger,
		latest: map[string]int64{},
		undone: map[int64]int64{},
		trash:  map[string]time.Time{},

		created:     map[string]Touch{},
		touched:     map[string]Touch{},
		latestTouch: map[string]actorTouch{},
		requests:    map[string]doneRequest{},

		pendingMedia: map[string]string{},
	}

	counters, err := LoadCounters(st)
	if errors.Is(err, store.ErrCorrupt) {
		// The counters can be had again from what the file and the journal
		// say: Load raises them from the document, reconcileJournal from
		// every xref the journal mentions.
		s.log.Warn("tree: xref counters unreadable, rebuilding them from the tree and the journal", "err", err)
		counters, err = Counters{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tree: load xref counters: %w", err)
	}
	s.savedCounters = counters.Clone()

	if err := s.loadLocked(counters); err != nil {
		return nil, err
	}

	// A journal that cannot be read must not keep the tree from the
	// family: what is damaged is moved aside (see makeJournalReadable), and
	// single lines that cannot be read are skipped (see scan).
	if err := s.makeJournalReadable(); err != nil {
		return nil, err
	}
	// The rotation must fit the room the journal has, or a smaller quota
	// than the default would refuse every change once the files are full.
	maxBytes, keep := fitJournal(st.Usage().Folders[store.DirJournal].Cap, opt.JournalMaxBytes, opt.JournalKeep)
	if maxBytes != opt.JournalMaxBytes || keep != opt.JournalKeep {
		s.log.Warn("tree: the journal's rotation does not fit its share of the storage; using smaller files",
			"configuredBytes", opt.JournalMaxBytes, "configuredFiles", opt.JournalKeep, "bytes", maxBytes, "files", keep)
		opt.JournalMaxBytes, opt.JournalKeep = maxBytes, keep
		s.opt = opt
	}
	logOpt := store.LogOptions{MaxBytes: opt.JournalMaxBytes, Keep: opt.JournalKeep}
	s.journal, err = st.OpenLog(journalFile, logOpt)
	if err != nil && !store.IsFull(err) && !errors.Is(err, store.ErrClosed) {
		// The current file can be read but not opened for appending or
		// not tidied at its end: start a fresh one beside it.
		if aerr := s.setAsideLocked(journalFile, 0, err); aerr != nil {
			return nil, aerr
		}
		s.journal, err = st.OpenLog(journalFile, logOpt)
	}
	if err != nil {
		return nil, fmt.Errorf("tree: open journal: %w", err)
	}
	if err := s.reconcileJournal(); err != nil {
		_ = s.journal.Close()
		return nil, err
	}

	if err := s.loadTrash(); err != nil {
		s.log.Warn("tree: trash list unreadable, starting a new one", "err", err)
	}
	s.loadPendingMedia()
	s.reconcileMedia()
	s.releaseMedia(s.lastReleased)
	s.lastReleased = nil
	s.dropPendingFiles()

	// A tree copied in by hand may use higher numbers than the counters
	// know, and so may the journal when the counter file was lost. Persist
	// them now, so that a number freed by a deletion is not given out
	// again after a restart.
	if !s.t.Counters().equal(s.savedCounters) {
		if err := s.saveCounters(s.t.Counters()); err != nil {
			s.log.Warn("tree: could not save the xref counters", "err", err)
		}
	}
	return s, nil
}

// loadLocked reads tree.ged into s.t, s.hash and s.loadErr. It returns an
// error only for a failure of the file system.
func (s *Service) loadLocked(counters Counters) error {
	raw, err := s.st.ReadFile(TreeFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		t := New(s.treeOptions(counters))
		if err := t.Document().RegenerateHead(header()); err != nil {
			return fmt.Errorf("tree: %w", err)
		}
		s.t, s.hash, s.loadErr = t, "", nil
		return nil
	case err != nil:
		return fmt.Errorf("tree: read %s: %w", TreeFile, err)
	}
	s.hash = hashOf(raw)
	doc, perr := gedcom.Parse(raw)
	if perr == nil {
		s.t = Load(doc, s.treeOptions(counters))
		// Canonical lines are not all it takes to be the file this
		// application wrote. A file put in place by hand may announce
		// another GEDCOM version (the same lines mean other things in
		// GEDCOM 7), or lack the _UID lines accounts are linked by. An
		// import would refuse the first and mend the second; here the tree
		// is shown and an administrator decides.
		s.loadErr = foreignFile(doc, s.t)
		return nil
	}
	// Not the canonical form this application writes: somebody edited or
	// replaced the file. Show what a tolerant reader makes of it, change
	// nothing, and leave the decision to an administrator.
	s.loadErr = fmt.Errorf("tree: %s is not in canonical form: %w", TreeFile, loadError{errNotCanonical, perr})
	if doc, _, ierr := gedcom.ImportWithLimits(raw, s.opt.Limits); ierr == nil {
		s.t = Load(doc, s.treeOptions(counters))
	} else {
		s.t = New(s.treeOptions(counters))
	}
	return nil
}

// acceptedVersion reports whether a HEAD.GEDC.VERS value is one this
// application reads: GEDCOM 5.5 or 5.5.1, or no value at all.
func acceptedVersion(v string) bool {
	return v == "" || v == "5.5" || v == "5.5.1"
}

func headVersion(doc *gedcom.Document) string {
	return strings.TrimSpace(doc.Head().ChildText("GEDC", "VERS"))
}

// foreignFile returns why a tree.ged in canonical form is still not a file
// of this application, or nil.
func foreignFile(doc *gedcom.Document, t *Tree) error {
	if v := headVersion(doc); !acceptedVersion(v) {
		return fmt.Errorf("tree: %s: %w", TreeFile, &gedcom.VersionError{Version: v})
	}
	missing, shared := 0, 0
	for _, p := range t.Problems() {
		switch p.Code {
		case ProblemMissingUID:
			missing++
		case ProblemDuplicateUID:
			shared++
		}
	}
	if missing+shared > 0 {
		return loadError{errForeignUIDs, fmt.Errorf("tree: %s was not written by this application: %d people have no _UID and %d share one with somebody else; repairing the tree gives them their own",
			TreeFile, missing, shared)}
	}
	return nil
}

// reloadLocked puts the tree in memory back in line with the file after a
// failed or interrupted change.
func (s *Service) reloadLocked() {
	if err := s.loadLocked(s.t.Counters()); err != nil {
		// The file cannot even be read: keep serving what is in memory,
		// read-only.
		s.loadErr = err
		s.log.Error("tree: cannot reload the tree after a failed change", "err", err)
	}
}

// Close closes the journal. The service refuses everything afterwards.
func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.dropPendingLocked()
	return s.journal.Close()
}

func (s *Service) stateLocked() State {
	switch {
	case s.loadErr != nil || !s.t.Writable():
		return StateNeedsAdmin
	case len(s.t.people) == 0:
		return StateEmpty
	}
	return StateReady
}

// writableLocked returns nil when changes are accepted.
func (s *Service) writableLocked() error {
	switch {
	case s.closed:
		return ErrClosed
	case s.loadErr != nil:
		return fmt.Errorf("%w: %v", ErrReadOnly, s.loadErr)
	case !s.t.Writable():
		return ErrReadOnly
	}
	return nil
}

// Why tree.ged is not accepted as the tree as it is (Status.LoadProblem).
var (
	errNotCanonical = errors.New("not in canonical form")
	errForeignUIDs  = errors.New("people without a _UID of their own")
)

// Codes of Status.LoadProblem.
const (
	// LoadNotCanonical: tree.ged is not in the form this application
	// writes (edited or replaced by hand, or damaged).
	LoadNotCanonical = "not-canonical"
	// LoadGedcomVersion: the file announces a GEDCOM version other than
	// 5.5 or 5.5.1.
	LoadGedcomVersion = "gedcom-version"
	// LoadUIDs: people without a _UID, or sharing one.
	LoadUIDs = "uids"
	// LoadUnreadable: the file could not be read at all.
	LoadUnreadable = "unreadable"
)

// loadError is err, marked with the kind of problem for errors.Is; its
// text is err's.
type loadError struct{ kind, err error }

func (e loadError) Error() string   { return e.err.Error() }
func (e loadError) Unwrap() []error { return []error{e.kind, e.err} }

func loadProblem(err error) string {
	var v *gedcom.VersionError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &v):
		return LoadGedcomVersion
	case errors.Is(err, errNotCanonical):
		return LoadNotCanonical
	case errors.Is(err, errForeignUIDs):
		return LoadUIDs
	}
	return LoadUnreadable
}

// Status is what the application needs to know before it shows anything.
type Status struct {
	State    State `json:"state"`
	Rev      int64 `json:"rev"`
	Writable bool  `json:"writable"`
	People   int   `json:"people"`
	Families int   `json:"families"`
	// Problems is what validation found (errors first), LoadError why the
	// file is not accepted as it is (not canonical, another GEDCOM
	// version, people without a _UID of their own); both are for the
	// administrator.
	Problems  []Problem `json:"problems,omitempty"`
	LoadError string    `json:"loadError,omitempty"`
	// LoadProblem is LoadError as a code (LoadNotCanonical, ...), "" when
	// the file is accepted.
	LoadProblem string `json:"loadProblem,omitempty"`
	// JournalBadLines is the number of journal lines that could not be
	// read at the last start and were skipped, JournalSetAside the number
	// of journal files that could not be read at all and were moved aside
	// (journal/damaged-...). Either means the history has a gap and some
	// changes can no longer be undone; the tree itself is not affected.
	JournalBadLines int `json:"journalBadLines,omitempty"`
	JournalSetAside int `json:"journalSetAside,omitempty"`
	// PendingMedia is the number of photos that should have moved between
	// media/ and trash/ but could not (the receiving folder is full); the
	// next Maintain tries again.
	PendingMedia int `json:"pendingMedia,omitempty"`
	// Snapshots is the fill level of snapshots/, SnapshotsDropped the
	// number of snapshots that had to be deleted before their time since
	// the start because the folder was full. A folder that is nearly full
	// with few snapshots in it means the quota is too small for this tree.
	Snapshots        store.FolderUsage `json:"snapshots"`
	SnapshotsDropped int               `json:"snapshotsDropped,omitempty"`
}

// Status reports the state of the tree.
func (s *Service) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Status{State: s.stateLocked(), Rev: s.rev, Problems: s.t.Problems()}
	st.Writable = st.State != StateNeedsAdmin && !s.closed
	st.People, st.Families = s.t.Size()
	if s.loadErr != nil {
		st.LoadError = s.loadErr.Error()
		st.LoadProblem = loadProblem(s.loadErr)
	}
	st.JournalBadLines, st.JournalSetAside = s.journalBadLines, s.journalSetAside
	st.PendingMedia = len(s.pendingMedia)
	st.Snapshots = s.st.Usage().Folders[store.DirSnapshots]
	st.SnapshotsDropped = s.droppedTotal
	return st
}

// Rev returns the current revision.
func (s *Service) Rev() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rev
}

// ViewModel returns the whole tree as GET /api/tree sends it, with the
// service's revision.
func (s *Service) ViewModel() ViewModel {
	s.mu.RLock()
	defer s.mu.RUnlock()
	vm := s.t.ViewModel()
	vm.Rev = s.rev
	return vm
}

// View calls fn with the tree under the read lock, for reads that need more
// than one answer from the same revision. fn must not change the tree and
// must not keep it.
func (s *Service) View(fn func(t *Tree, rev int64)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.t, s.rev)
}

// Person returns one person in full.
func (s *Service) Person(id string) (Person, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.t.Person(id)
}

// Family returns one family in full.
func (s *Service) Family(id string) (Family, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.t.Family(id)
}

// PersonByUID returns the id of the person with the _UID value. Accounts
// are linked to people this way, so the link survives an import of the same
// tree with other xrefs.
func (s *Service) PersonByUID(uid string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.t.PersonByUID(uid)
}

// Result is the outcome of a saved change.
type Result struct {
	// Rev is the revision of the tree after the change.
	Rev int64 `json:"rev"`
	// Seq is the number of the journal entry; 0 when nothing changed and
	// nothing was written.
	Seq int64 `json:"seq,omitempty"`
	// Change is what the operation did.
	Change ChangeSet `json:"change"`
}

// Apply runs one operation as one saved, journalled transaction:
//
//	res, err := svc.Apply(account, rev, func(t *tree.Tree) (tree.ChangeSet, error) {
//		return t.AddChild(parent, tree.NewPerson(facts), tree.ChildOptions{})
//	})
//
// actor is the account that makes the change; baseRev the revision of the
// tree the user was looking at. When that is no longer the current revision
// the operation is not run and the error is a *StaleError (errors.Is
// ErrStale). op must call exactly one operation of the Tree and return its
// result; it must not keep the tree.
//
// A refusal of the operation (ErrNotFound, ErrCycle, ...) is returned as it
// is and nothing is written. A failure to save (store.IsFull, an I/O error)
// leaves the tree, in memory and on disk, as it was before.
func (s *Service) Apply(actor string, baseRev int64, op func(t *Tree) (ChangeSet, error)) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transactLocked(actor, baseRev, KindChange, 0, op)
}

// MaxRequestID is the longest request id ApplyRequest takes.
const MaxRequestID = 64

// maxRequests is how many request ids the service remembers.
const maxRequests = 4096

// doneRequest is what a change made by a request with an id did.
type doneRequest struct {
	seq, rev       int64
	person, family string
}

func requestKey(actor, request string) string { return actor + "\x00" + request }

// ValidRequestID reports whether id can name a request: 1 to MaxRequestID
// letters, digits, '-' and '_'.
func ValidRequestID(id string) bool {
	if id == "" || len(id) > MaxRequestID {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// noteRequest remembers the change of a journal entry that carries a
// request id.
func (s *Service) noteRequest(e *Entry) {
	key := requestKey(e.Actor, e.Request)
	if _, ok := s.requests[key]; !ok {
		s.requestOrder = append(s.requestOrder, key)
	}
	s.requests[key] = doneRequest{seq: e.Seq, rev: e.Rev, person: e.Person, family: e.Family}
	for len(s.requestOrder) > maxRequests {
		delete(s.requests, s.requestOrder[0])
		s.requestOrder = s.requestOrder[1:]
	}
}

// ApplyRequest is Apply for a request that carries an id of the client's
// own (request; "" for none), so that sending the same request again is
// safe: when the answer to a change was lost on its way back (a dropped
// connection, a proxy timing out) and the client sends it again, the change
// is not made a second time. If this account has already made a change
// with this id, op is not run and the result of that change comes back
// with replayed set: its Seq, Person, Family and the revision it made
// (Change.Records empty), whatever the base revision says now. Otherwise
// it is Apply, and the id is kept with the change in the journal.
func (s *Service) ApplyRequest(actor, request string, baseRev int64, op func(t *Tree) (ChangeSet, error)) (res Result, replayed bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if request != "" {
		if done, ok := s.requests[requestKey(actor, request)]; ok {
			cs := ChangeSet{Rev: done.rev, Person: done.person, Family: done.family}
			return Result{Rev: done.rev, Seq: done.seq, Change: cs}, true, nil
		}
	}
	s.request = request
	defer func() { s.request = "" }()
	res, err = s.transactLocked(actor, baseRev, KindChange, 0, op)
	return res, false, err
}

// transactLocked is Apply with the lock held and the kind of journal entry
// given (a change, an undo, a revert).
func (s *Service) transactLocked(actor string, baseRev int64, kind string, undoes int64, op func(t *Tree) (ChangeSet, error)) (res Result, err error) {
	if err := s.writableLocked(); err != nil {
		return Result{}, err
	}
	if baseRev != AnyRev && baseRev != s.rev {
		return Result{}, &StaleError{Base: baseRev, Current: s.rev}
	}
	// Whatever goes wrong from here on, including a panic in an operation,
	// the tree in memory must not keep a change that is not in the file.
	clean := false
	defer func() {
		if !clean {
			if s.inFlight != nil {
				s.abortLocked(s.inFlight)
			}
			s.reloadLocked()
		}
	}()

	cs, err := op(s.t)
	if err != nil {
		clean = true // an operation that refuses has rolled itself back
		return Result{}, err
	}
	if cs.Empty() {
		clean = true
		return Result{Rev: s.rev, Change: cs}, nil
	}
	e := changeEntry(actor, kind, undoes, cs)
	if kind == KindChange {
		e.Request = s.request
	}
	if err := s.t.Document().RegenerateHead(header()); err != nil {
		return Result{}, fmt.Errorf("tree: %w", err)
	}
	if err := s.saveLocked(&e, s.t.Serialize(), s.t.Counters(), s.touchedMedia(cs)); err != nil {
		return Result{}, err
	}
	clean = true
	s.releaseMedia(cs.ReleasedMedia)
	s.at(stepDone)
	cs.Rev = s.rev
	return Result{Rev: s.rev, Seq: e.Seq, Change: cs}, nil
}

// saveLocked makes one change durable: counters, journal entry, tree.ged.
// data is the new content of tree.ged, counters the xref counters that go
// with it and wanted the media ids it newly refers to. On success the entry is filled in (Seq, Time, Rev, hashes) and
// s.rev, s.hash and the indexes are advanced; on failure nothing has changed
// on disk that the next start would not undo, and the caller puts the tree
// in memory back.
func (s *Service) saveLocked(e *Entry, data []byte, counters Counters, wanted []string) error {
	if err := canonicalFits(data); err != nil {
		var ie *ImportError
		if errors.As(err, &ie) {
			return fmt.Errorf("%w: %s", ErrTreeTooLarge, ie.Detail)
		}
		return err
	}
	if !counters.equal(s.savedCounters) {
		if err := s.saveCounters(counters); err != nil {
			return err
		}
	}
	s.at(stepBeforeJournal)

	e.Seq = s.seq + 1
	e.Time = s.opt.Now().UTC()
	e.Rev = s.rev + 1
	e.Before = s.hash
	e.After = hashOf(data)
	if bulkSize(e) > maxEntryBytes {
		// Too much for one journal line: keep the old file as a snapshot
		// instead of the records. Such a change is taken back by
		// restoring the snapshot, not by Undo.
		name, err := s.snapshotLocked(SnapshotForced, "bulk")
		if err != nil {
			return err
		}
		e.Records, e.Bulk, e.Snapshot = nil, true, name
		if entrySize(e) > maxEntryBytes {
			// Still too much: the list of photos the change set free (a
			// person with tens of thousands of photos deleted). Nothing
			// needs it from the journal: the save itself sends them to
			// the trash (the ChangeSet has the list), a bulk change is
			// never undone record by record, and should the process stop
			// before they are moved, the hourly upkeep moves photos that
			// nothing refers to (OrphanGrace).
			e.ReleasedMedia = nil
		}
	}
	if err := s.journal.Append(e); err != nil {
		return fmt.Errorf("tree: journal: %w", err)
	}
	s.seq = e.Seq
	s.inFlight = e
	s.at(stepJournalled)

	// Photos the new tree refers to again come back from the trash before
	// the tree says so; photos it no longer refers to leave after.
	s.restoreMedia(wanted)

	if err := s.st.WriteFile(TreeFile, data); err != nil && !s.treeFileHasLocked(e, err) {
		s.abortLocked(e)
		return fmt.Errorf("tree: save %s: %w", TreeFile, err)
	}
	s.inFlight = nil
	s.at(stepTreeWritten)

	s.hash = e.After
	s.rev = e.Rev
	s.noteApplied(e)
	return nil
}

// treeFileHasLocked is asked when writing tree.ged for entry e failed with
// err: is the new content in the file all the same? It is when the store
// replaced the file and only the flush of the folder failed afterwards
// (store.ErrNotSynced). The change must then count as saved: the file every
// reader sees has it. Calling it failed would leave the journal saying
// "never applied" about a change that is in the file, the revision would
// stand still, and the user who tries again would make the change twice.
//
// What is in doubt is only whether the replacement survives a power cut, so
// the write is tried once more, which flushes the folder again; if the
// doubt remains it is logged. Should the power fail before the folder
// reaches the disk, the next start finds the old file and the journal entry
// without its file, and drops the entry, as for any change that was cut
// off.
func (s *Service) treeFileHasLocked(e *Entry, err error) bool {
	if !errors.Is(err, store.ErrNotSynced) {
		// Any other failure leaves the old file in place. Look anyway:
		// the file is the witness, not the error.
		raw, rerr := s.st.ReadFile(TreeFile)
		if rerr != nil || hashOf(raw) != e.After {
			return false
		}
	} else if raw, rerr := s.st.ReadFile(TreeFile); rerr != nil || hashOf(raw) != e.After {
		return false
	} else if again := s.st.WriteFile(TreeFile, raw); again == nil {
		return true
	}
	s.log.Error("tree: the change is in the tree file, but the folder could not be flushed; it counts as saved",
		"seq", e.Seq, "err", err)
	return true
}

// saveCounters persists xref counters; a counter never goes down.
func (s *Service) saveCounters(c Counters) error {
	c = c.Clone()
	for prefix, n := range s.savedCounters {
		if n > c[prefix] {
			c[prefix] = n
		}
	}
	if err := SaveCounters(s.st, c); err != nil {
		return fmt.Errorf("tree: save xref counters: %w", err)
	}
	s.savedCounters = c
	return nil
}
