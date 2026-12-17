package tree

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"sort"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

// Kinds of snapshots.
const (
	// SnapshotDaily: taken by Maintain once a day when the tree has changed.
	SnapshotDaily = "daily"
	// SnapshotForced: taken before the whole tree is replaced or many
	// changes are reverted at once, and on request.
	SnapshotForced = "forced"
)

// A snapshot is tree.ged, gzipped, under a name that says when and why:
//
//	snapshots/20261213T013000.000Z-daily.ged.gz
//	snapshots/20261213T101502.417Z-forced-import.ged.gz
const snapshotTime = "20060102T150405.000Z"

var snapshotName = regexp.MustCompile(`^([0-9]{8}T[0-9]{6}\.[0-9]{3}Z)-(daily|forced)(?:-([a-z]{1,16}))?\.ged\.gz$`)

// maxSnapshotBytes bounds what a snapshot may unpack to (a variable so that
// the tests can lower it).
var maxSnapshotBytes int64 = 64 << 20

// SnapshotInfo describes one snapshot.
type SnapshotInfo struct {
	Name string    `json:"name"`
	Time time.Time `json:"time"`
	Kind string    `json:"kind"` // daily or forced
	// Reason of a forced snapshot: import, restore, revert, repair, bulk
	// or manual.
	Reason string `json:"reason,omitempty"`
	Size   int64  `json:"size"` // bytes on disk
}

func parseSnapshotName(name string) (SnapshotInfo, bool) {
	m := snapshotName.FindStringSubmatch(name)
	if m == nil {
		return SnapshotInfo{}, false
	}
	at, err := time.Parse(snapshotTime, m[1])
	if err != nil {
		return SnapshotInfo{}, false
	}
	return SnapshotInfo{Name: name, Time: at.UTC(), Kind: m[2], Reason: m[3]}, true
}

// Snapshots lists the snapshots, newest first.
func (s *Service) Snapshots() ([]SnapshotInfo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshotsLocked()
}

func (s *Service) snapshotsLocked() ([]SnapshotInfo, error) {
	entries, err := s.st.List(store.DirSnapshots)
	if err != nil {
		return nil, fmt.Errorf("tree: list snapshots: %w", err)
	}
	out := []SnapshotInfo{}
	for _, e := range entries {
		if info, ok := parseSnapshotName(e.Name); ok && !e.IsDir {
			info.Size = e.Size
			out = append(out, info)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// currentBytesLocked returns what a snapshot or an export holds: tree.ged
// exactly as it is on disk, or, before the first save, the empty tree.
func (s *Service) currentBytesLocked() ([]byte, error) {
	raw, err := s.st.ReadFile(TreeFile)
	if errors.Is(err, fs.ErrNotExist) {
		return s.t.Serialize(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("tree: read %s: %w", TreeFile, err)
	}
	return raw, nil
}

func gzipBytes(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// snapshotLocked writes a snapshot of the tree file as it is now and
// returns its name.
func (s *Service) snapshotLocked(kind, reason string) (string, error) {
	raw, err := s.currentBytesLocked()
	if err != nil {
		return "", err
	}
	gz, err := gzipBytes(raw)
	if err != nil {
		return "", fmt.Errorf("tree: snapshot: %w", err)
	}
	suffix := "-" + kind
	if reason != "" {
		suffix += "-" + reason
	}
	suffix += ".ged.gz"
	at := s.opt.Now().UTC().Truncate(time.Millisecond)
	var name string
	for {
		name = at.Format(snapshotTime) + suffix
		if _, err := s.st.Stat(store.DirSnapshots + "/" + name); err != nil {
			break
		}
		at = at.Add(time.Millisecond) // two in the same millisecond
	}
	if _, ok := parseSnapshotName(name); !ok {
		return "", fmt.Errorf("tree: snapshot: bad name %q", name)
	}
	err = s.st.WriteFile(store.DirSnapshots+"/"+name, gz)
	if errors.Is(err, store.ErrQuota) {
		// Make room by the retention rules and try once more.
		s.pruneSnapshotsLocked()
		err = s.st.WriteFile(store.DirSnapshots+"/"+name, gz)
	}
	for errors.Is(err, store.ErrQuota) {
		// The folder is full before the retention counts are reached (a
		// large tree, a small quota). Without room nothing that needs a
		// snapshot first could ever happen again: no import, no restore,
		// no daily snapshot. The oldest snapshots give way.
		dropped := s.makeSnapshotRoomLocked()
		if dropped == "" {
			break
		}
		s.log.Warn("tree: snapshots/ is full; the oldest snapshot was deleted before its time to make room", "deleted", dropped, "for", name)
		err = s.st.WriteFile(store.DirSnapshots+"/"+name, gz)
	}
	if err != nil && !errors.Is(err, store.ErrNotSynced) {
		return "", fmt.Errorf("tree: snapshot: %w", err)
	}
	s.noteSnapshotMedia(name, mediaNames(raw))
	return name, nil
}

// Snapshots that are never deleted to make room: the newest of each kind.
// The newest forced ones are the undo points of what was just done (an
// import names its snapshot for "Undo import", a restore names the one it
// took), the newest daily ones are the way back from a recent mistake.
const (
	spareDaily  = 3
	spareForced = 2
)

// makeSnapshotRoomLocked deletes one snapshot to make room for a new one:
// the oldest daily snapshot that is not among the newest spareDaily, and
// when there is none, the oldest forced snapshot that is not among the
// newest spareForced. It returns the name, "" when nothing may go.
func (s *Service) makeSnapshotRoomLocked() string {
	list, err := s.snapshotsLocked() // newest first
	if err != nil {
		return ""
	}
	for _, c := range []struct {
		kind  string
		spare int
	}{{SnapshotDaily, spareDaily}, {SnapshotForced, spareForced}} {
		var ofKind []SnapshotInfo
		for _, info := range list {
			if info.Kind == c.kind {
				ofKind = append(ofKind, info)
			}
		}
		for i := len(ofKind) - 1; i >= c.spare; i-- {
			name := ofKind[i].Name
			if err := s.st.Remove(store.DirSnapshots + "/" + name); err != nil {
				s.log.Warn("tree: cannot delete an old snapshot", "name", name, "err", err)
				continue
			}
			s.snapshotsDropped = append(s.snapshotsDropped, name)
			s.droppedTotal++
			return name
		}
	}
	return ""
}

// Snapshot takes a forced snapshot now ("manual") and returns its name.
func (s *Service) Snapshot() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", ErrClosed
	}
	return s.snapshotLocked(SnapshotForced, "manual")
}

// readSnapshot returns the tree file a snapshot holds. It needs no lock:
// a snapshot file is written once and never changed, and one deleted
// meanwhile is not found (or, already open, still read to its end).
func (s *Service) readSnapshot(name string) ([]byte, error) {
	if _, ok := parseSnapshotName(name); !ok {
		return nil, fmt.Errorf("%w: %q", ErrNoSnapshot, name)
	}
	f, err := s.st.OpenFile(store.DirSnapshots + "/" + name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %q", ErrNoSnapshot, name)
	}
	if err != nil {
		return nil, fmt.Errorf("tree: open snapshot: %w", err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrSnapshotInvalid, name, err)
	}
	raw, err := io.ReadAll(io.LimitReader(zr, maxSnapshotBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrSnapshotInvalid, name, err)
	}
	if int64(len(raw)) > maxSnapshotBytes {
		return nil, fmt.Errorf("%w: %s: larger than %d bytes", ErrSnapshotInvalid, name, maxSnapshotBytes)
	}
	return raw, nil
}

// ReadSnapshot returns the tree file a snapshot holds (for a download).
func (s *Service) ReadSnapshot(name string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readSnapshot(name)
}

// Replaced is the outcome of an action that replaced the whole tree.
type Replaced struct {
	Rev int64 `json:"rev"`
	Seq int64 `json:"seq"`
	// Snapshot is the tree as it was just before; Restore(actor, Snapshot)
	// takes the action back.
	Snapshot string `json:"snapshot"`
	State    State  `json:"state"`
	People   int    `json:"people"`
	Families int    `json:"families"`
}

// Restore puts the whole tree back to a snapshot: tree.ged becomes, byte
// for byte, the file the snapshot holds. The tree as it is now is kept as a
// forced snapshot first, so a restore can itself be taken back; "Undo
// import" is Restore with the snapshot the import reported. Restore also
// works in StateNeedsAdmin; that is one of the ways out of it.
//
// Photos the restored tree refers to come back from the trash; photos only
// the replaced tree referred to go there.
func (s *Service) Restore(actor, name string) (Replaced, error) {
	return s.RestoreContext(context.Background(), actor, name)
}

// RestoreContext is Restore bounded by ctx, as CommitImportContext is: the
// snapshot is read into a second tree under Exclusive (waiting at most
// replaceWait), outside the tree's lock, and nothing is written once ctx is
// done (ImportBusy).
func (s *Service) RestoreContext(ctx context.Context, actor, name string) (Replaced, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.RLock()
	closed, rev, counters := s.closed, s.rev, s.mergedCounters()
	s.mu.RUnlock()
	if closed {
		return Replaced{}, ErrClosed
	}
	release, err := s.exclusive(ctx, replaceWait)
	if err != nil {
		return Replaced{}, err
	}
	defer release() // after the unlock below: the tree replaced is gone by then
	raw, nt, err := s.restoreWork(name, counters)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Replaced{}, ErrClosed
	}
	if err == nil && s.rev != rev {
		// The tree changed meanwhile, and with it perhaps the highest
		// xref numbers the new tree must not hand out again: once more.
		raw, nt, err = s.restoreWork(name, s.mergedCounters())
	}
	if err != nil {
		return Replaced{}, err
	}
	if err := stillWanted(ctx); err != nil {
		return Replaced{}, err
	}
	pre, err := s.snapshotLocked(SnapshotForced, "restore")
	if err != nil {
		return Replaced{}, err
	}
	e := Entry{Actor: actor, Kind: KindRestore, Op: "restore", Snapshot: pre, Note: name}
	if err := s.replaceLocked(&e, nt, raw); err != nil {
		return Replaced{}, err
	}
	return s.replacedLocked(&e), nil
}

// restoreWork reads a snapshot into a tree of its own. It needs no lock.
func (s *Service) restoreWork(name string, counters Counters) ([]byte, *Tree, error) {
	raw, err := s.readSnapshot(name)
	if err != nil {
		return nil, nil, err
	}
	doc, err := gedcom.Parse(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %s: %v", ErrSnapshotInvalid, name, err)
	}
	return raw, Load(doc, s.treeOptions(counters)), nil
}

func (s *Service) replacedLocked(e *Entry) Replaced {
	r := Replaced{Rev: s.rev, Seq: e.Seq, Snapshot: e.Snapshot, State: s.stateLocked()}
	r.People, r.Families = s.t.Size()
	return r
}

// mergedCounters returns the highest xref numbers known: the tree's and the
// persisted ones.
func (s *Service) mergedCounters() Counters {
	c := s.t.Counters()
	for prefix, n := range s.savedCounters {
		if n > c[prefix] {
			c[prefix] = n
		}
	}
	return c
}

// replaceLocked makes nt, serialized as data, the tree: journal entry, file,
// then memory. On failure the old tree stays, in memory and on disk.
func (s *Service) replaceLocked(e *Entry, nt *Tree, data []byte) error {
	old := s.t.MediaIDs()
	if err := s.saveLocked(e, data, nt.Counters(), nt.MediaIDs()); err != nil {
		return err
	}
	// (A restored snapshot can be of a file that was put there by hand
	// and never repaired: it is as foreign now as it was then.)
	s.t, s.loadErr = nt, foreignFile(nt.Document(), nt)
	var gone []string
	for _, id := range old {
		if !nt.MediaReferenced(id) {
			gone = append(gone, id)
		}
	}
	s.releaseMedia(gone)
	s.at(stepDone)
	return nil
}

// pruneSnapshotsLocked applies the retention rules: the newest KeepDaily
// daily and the newest KeepForced forced snapshots stay. It returns the
// names it deleted.
func (s *Service) pruneSnapshotsLocked() []string {
	list, err := s.snapshotsLocked()
	if err != nil {
		s.log.Warn("tree: cannot list snapshots", "err", err)
		return nil
	}
	var deleted []string
	seen := map[string]int{}
	keep := map[string]int{SnapshotDaily: s.opt.KeepDaily, SnapshotForced: s.opt.KeepForced}
	for _, info := range list { // newest first
		seen[info.Kind]++
		if seen[info.Kind] <= keep[info.Kind] {
			continue
		}
		if err := s.st.Remove(store.DirSnapshots + "/" + info.Name); err != nil {
			s.log.Warn("tree: cannot delete an old snapshot", "name", info.Name, "err", err)
			continue
		}
		deleted = append(deleted, info.Name)
	}
	return deleted
}
