package tree

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"

	"familytree/internal/store"
)

// The administrator's view of the trash: which removed photos lie there,
// since when and after whose change, a way to look at one, and "purge now".
// Bringing a photo back is giving it to a person again (Tree.AddPhoto through
// Apply): a change that refers to a photo in the trash moves it back into
// media/ as part of its save.

// Released is the change after which nobody had a photo any more.
type Released struct {
	Seq   int64     `json:"seq"`
	Actor string    `json:"actor"`
	Time  time.Time `json:"time"`
	Kind  string    `json:"kind"`
	Op    string    `json:"op,omitempty"`
	// People are the people whose records had the photo before the change.
	People []string `json:"people"`
}

// TrashedPhoto is one photo in the trash.
type TrashedPhoto struct {
	ID string `json:"id"`
	// Trashed is when it went to the trash, Size its size in bytes.
	Trashed time.Time `json:"trashed"`
	Size    int64     `json:"size"`
	// PurgeFrom is when the housekeeping may delete it for good (TrashGrace
	// after Trashed), if no kept snapshot mentions it by then.
	PurgeFrom time.Time `json:"purgeFrom"`
	// Snapshots is the number of kept snapshots that mention it: restoring
	// one of them needs the photo, so it is not purged while they are kept.
	Snapshots int `json:"snapshots"`
	// Released is the change that let go of it, nil when the journal no
	// longer has it (or the photo was never attached: an upload nobody
	// took, moved here by the housekeeping).
	Released *Released `json:"released"`
}

// Trash lists the photos in the trash, the most recently trashed first.
func (s *Service) Trash() ([]TrashedPhoto, error) {
	s.warmSnapshotMedia()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, ErrClosed
	}
	entries, err := s.st.List(store.DirTrash)
	if err != nil {
		return nil, fmt.Errorf("tree: list trash: %w", err)
	}
	out := []TrashedPhoto{}
	index := map[string]int{}
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name, ".jpg")
		if e.IsDir || id == e.Name || !ValidMediaID(id) {
			continue
		}
		at, known := s.trash[id]
		if !known {
			at = e.ModTime.UTC()
		}
		index[id] = len(out)
		out = append(out, TrashedPhoto{ID: id, Trashed: at, Size: e.Size, PurgeFrom: at.Add(s.opt.TrashGrace)})
	}
	if len(out) == 0 {
		return out, nil
	}
	counts, err := s.snapshotMediaCountsLocked()
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Snapshots = counts[out[i].ID]
	}
	// The journal, oldest first: the last entry that released a photo wins.
	err = s.scanApplied(func(e *Entry) error {
		for _, id := range e.ReleasedMedia {
			i, ok := index[id]
			if !ok {
				continue
			}
			r := &Released{Seq: e.Seq, Actor: e.Actor, Time: e.Time, Kind: e.Kind, Op: e.Op, People: []string{}}
			for _, rc := range e.Records {
				if rc.Tag == tagINDI && strings.Contains(rc.Before, mediaFile(id)) {
					r.People = append(r.People, rc.Xref)
				}
			}
			out[i].Released = r
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("tree: read journal: %w", err)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Trashed.Equal(out[j].Trashed) {
			return out[i].Trashed.After(out[j].Trashed)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// InTrash reports whether a photo lies in the trash.
func (s *Service) InTrash(id string) bool {
	if !ValidMediaID(id) {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.exists(trashedFile(id))
}

// OpenTrashed opens a photo in the trash for reading (the administrator
// looks at it before bringing it back or purging it). The error is
// fs.ErrNotExist (errors.Is) when it is not there.
func (s *Service) OpenTrashed(id string) (*os.File, error) {
	if !ValidMediaID(id) {
		return nil, fs.ErrNotExist
	}
	f, err := s.st.OpenFile(trashedFile(id))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fs.ErrNotExist
		}
		return nil, err
	}
	return f, nil
}

// Reasons a photo is kept by PurgeTrash.
const (
	// KeptSnapshot: a kept snapshot mentions it. Purging it would leave that
	// snapshot, once restored, with a photo that is gone.
	KeptSnapshot = "snapshot"
	// KeptInTree: the tree refers to it (it is on its way back to media/).
	KeptInTree = "in-tree"
	// KeptUndo: the change that took it away is still its author's latest
	// and can be undone; the undo would need it.
	KeptUndo = "undo"
	// KeptNotInTrash: no such photo in the trash.
	KeptNotInTrash = "not-in-trash"
	// KeptFailed: it could not be deleted (see the server log).
	KeptFailed = "failed"
)

// KeptPhoto is a photo PurgeTrash did not delete, and why.
type KeptPhoto struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
	// Snapshots is the number of kept snapshots that mention it (Reason
	// KeptSnapshot).
	Snapshots int `json:"snapshots,omitempty"`
}

// PurgeReport is the outcome of PurgeTrash.
type PurgeReport struct {
	Purged []string    `json:"purged"`
	Kept   []KeptPhoto `json:"kept"`
}

// PurgeTrash deletes photos from the trash for good now, without waiting
// for TrashGrace: the given ones, or with ids nil every photo in the trash.
// It never deletes a photo that the tree refers to, that a kept snapshot
// mentions, or that an undo can still ask for (the change that released it
// is its author's latest and has not been undone); those are reported in
// Kept with the reason, so that restoring a snapshot or the undo always
// finds its photos. (Undo and the administrator's revert refuse with
// ErrPhotoGone rather than bring back a photo that is gone.) (They go by themselves once the
// snapshots that mention them are past their retention.) While the tree is
// read-only for an administrator (StateNeedsAdmin) nothing is deleted and
// the error is ErrReadOnly: the tree in memory is no witness then.
func (s *Service) PurgeTrash(ids []string) (PurgeReport, error) {
	s.warmSnapshotMedia()
	s.mu.Lock()
	defer s.mu.Unlock()
	rep := PurgeReport{Purged: []string{}, Kept: []KeptPhoto{}}
	if s.closed {
		return rep, ErrClosed
	}
	if !s.refsTrustedLocked() {
		return rep, ErrReadOnly
	}
	if ids == nil {
		entries, err := s.st.List(store.DirTrash)
		if err != nil {
			return rep, fmt.Errorf("tree: list trash: %w", err)
		}
		ids = []string{}
		for _, e := range entries {
			if id := strings.TrimSuffix(e.Name, ".jpg"); !e.IsDir && id != e.Name && ValidMediaID(id) {
				ids = append(ids, id)
			}
		}
	}
	counts, err := s.snapshotMediaCountsLocked()
	if err != nil {
		return rep, err
	}
	undoable, err := s.undoableMediaLocked()
	if err != nil {
		return rep, err
	}
	changed := false
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		switch {
		case !ValidMediaID(id) || !s.exists(trashedFile(id)):
			rep.Kept = append(rep.Kept, KeptPhoto{ID: id, Reason: KeptNotInTrash})
			continue
		case s.t.MediaReferenced(id):
			rep.Kept = append(rep.Kept, KeptPhoto{ID: id, Reason: KeptInTree})
			continue
		case counts[id] > 0:
			rep.Kept = append(rep.Kept, KeptPhoto{ID: id, Reason: KeptSnapshot, Snapshots: counts[id]})
			continue
		case undoable[id]:
			rep.Kept = append(rep.Kept, KeptPhoto{ID: id, Reason: KeptUndo})
			continue
		}
		if err := s.st.Remove(trashedFile(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.log.Warn("tree: cannot delete a photo from the trash", "id", id, "err", err)
			rep.Kept = append(rep.Kept, KeptPhoto{ID: id, Reason: KeptFailed})
			continue
		}
		delete(s.trash, id)
		changed = true
		rep.Purged = append(rep.Purged, id)
	}
	if changed {
		s.saveTrash()
	}
	return rep, nil
}

// snapshotMediaCountsLocked returns, for every media id any kept snapshot
// mentions, the number of snapshots that do. A snapshot that cannot be read
// is an error: nothing may be purged on a guess.
func (s *Service) snapshotMediaCountsLocked() (map[string]int, error) {
	list, err := s.snapshotsLocked()
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, info := range list {
		ids, err := s.snapshotMedia(info.Name)
		if err != nil {
			return nil, fmt.Errorf("tree: read snapshot %s: %w", info.Name, err)
		}
		for _, id := range ids { // each once per snapshot
			counts[id]++
		}
	}
	return counts, nil
}

// undoableMediaLocked returns the photos released by changes that Undo can
// still take back: each account's latest change, if it is of a kind Undo
// takes, has not been undone and is not from before the tree was last
// replaced. The journal is read at most once.
func (s *Service) undoableMediaLocked() (map[string]bool, error) {
	out := map[string]bool{}
	want := map[int64]bool{}
	for _, at := range s.latestTouch {
		if at.undoable && s.undone[at.Seq] == 0 && at.Seq > s.floor {
			want[at.Seq] = true
		}
	}
	for _, e := range s.recent {
		if want[e.Seq] {
			delete(want, e.Seq)
			for _, id := range e.ReleasedMedia {
				out[id] = true
			}
		}
	}
	if len(want) == 0 {
		return out, nil
	}
	_, err := s.scan(func(e *Entry) error {
		if want[e.Seq] {
			for _, id := range e.ReleasedMedia {
				out[id] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("tree: read journal: %w", err)
	}
	return out, nil
}
