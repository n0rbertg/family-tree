package tree

import "sort"

// Held is what Hold shows of the tree at the moment it holds it.
type Held struct {
	// Rev is the revision of the tree, State its state (a tree that needs
	// an administrator is held all the same: a backup of it is wanted).
	Rev   int64
	State State
	// Hash is the SHA-256 of tree.ged as it is on disk, "" when there is
	// no file yet (a new site).
	Hash             string
	People, Families int
	// Problems is the number of validation problems of severity "error".
	Problems int
	// Media is every media id the tree refers to, sorted.
	Media []string
	// SnapshotMedia is every other media id that a kept snapshot mentions,
	// sorted: restoring that snapshot needs the photo (it lies in the trash,
	// which keeps it for as long as the snapshot is kept). A snapshot that
	// cannot be read is left out.
	SnapshotMedia []string
}

// Hold calls fn while no change can reach the files this service writes:
// tree.ged, the journal, the xref counters, the trash and pending-photo
// lists and the snapshots. It is how a backup takes the tree, its journal
// and its snapshots from one moment (internal/backup).
//
// fn runs under the service's read lock: readers carry on, every change
// waits until fn returns. fn must be quick (open the files it needs, do
// not stream them) and must not call any other method of the service.
func (s *Service) Hold(fn func(Held) error) error {
	s.warmSnapshotMedia() // the snapshots are read before, not while holding
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return ErrClosed
	}
	h := Held{Rev: s.rev, State: s.stateLocked(), Hash: s.hash, Media: s.t.MediaIDs()}
	h.People, h.Families = s.t.Size()
	if list, err := s.snapshotsLocked(); err == nil {
		seen := map[string]bool{}
		for _, info := range list {
			ids, err := s.snapshotMedia(info.Name)
			if err != nil {
				s.log.Warn("tree: a snapshot cannot be read; its photos are not listed for the backup", "name", info.Name, "err", err)
				continue
			}
			for _, id := range ids {
				if !seen[id] && !s.t.MediaReferenced(id) {
					seen[id] = true
					h.SnapshotMedia = append(h.SnapshotMedia, id)
				}
			}
		}
		sort.Strings(h.SnapshotMedia)
	}
	for _, p := range s.t.Problems() {
		if p.Severity == SeverityError {
			h.Problems++
		}
	}
	return fn(h)
}
