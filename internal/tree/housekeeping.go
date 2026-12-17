package tree

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"familytree/internal/store"
)

// The service moves photo files between media/ and trash/ as the tree
// starts and stops referring to them; it never reads or writes a photo's
// content (that is the media pipeline's business), and it never deletes a
// photo that the tree or a kept snapshot still mentions.

// trashFile lists when each photo went to the trash.
const trashFile = store.DirState + "/trash.json"

func mediaFile(id string) string { return store.DirMedia + "/" + id + ".jpg" }
func trashedFile(id string) string {
	return store.DirTrash + "/" + id + ".jpg"
}

func (s *Service) exists(name string) bool {
	e, err := s.st.Stat(name)
	return err == nil && !e.IsDir
}

// listFrom is the number of photos from which photoLookup lists a folder
// once instead of looking each photo up on its own.
const listFrom = 64

// photoLookup returns a function that reports whether the photo with an
// id is in dir (media or trash). For many ids (a record with thousands of
// photos is saved, a whole tree is restored) the folder is listed once:
// one look per id would cost a system call or two each, under the tree's
// write lock. A folder that cannot be listed is looked into per id.
func (s *Service) photoLookup(dir string, n int) func(id string) bool {
	one := func(id string) bool { return s.exists(dir + "/" + id + ".jpg") }
	if n < listFrom {
		return one
	}
	entries, err := s.st.List(dir)
	if err != nil {
		return one
	}
	have := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if !e.IsDir {
			have[e.Name] = struct{}{}
		}
	}
	return func(id string) bool {
		_, ok := have[id+".jpg"]
		return ok
	}
}

func (s *Service) loadTrash() error {
	list := map[string]time.Time{}
	if _, err := s.st.LoadJSON(trashFile, &list); err != nil {
		return err
	}
	for id, at := range list {
		if ValidMediaID(id) {
			s.trash[id] = at
		}
	}
	return nil
}

func (s *Service) saveTrash() {
	if err := s.st.SaveJSON(trashFile, s.trash); err != nil {
		s.log.Warn("tree: cannot save the trash list", "err", err)
	}
}

// touchedMedia returns the media ids the records of a change set refer to
// now: the photos that must be in media/ once the change is saved.
func (s *Service) touchedMedia(cs ChangeSet) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, rc := range cs.Records {
		for _, id := range s.t.recMedia[rc.Xref] {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				out = append(out, id)
			}
		}
	}
	return out
}

// refsTrustedLocked reports whether the tree in memory can say which photos
// nobody refers to: it was read strictly from tree.ged and is valid. In
// StateNeedsAdmin it cannot. What is in memory then is what a tolerant
// reader made of a damaged file, and for a file that cannot be read at all
// that is an empty tree, to which every photo looks abandoned. Until an
// administrator has repaired the tree, restored a snapshot or imported a
// file, no photo leaves media/ and nothing is deleted from the trash;
// photos the tree does refer to still come back from the trash.
func (s *Service) refsTrustedLocked() bool {
	return s.loadErr == nil && s.t.Writable()
}

// Where a photo that could not be moved belongs.
const (
	toTrash = "trash"
	toMedia = "media"
)

// pendingFile lists the photos that are in the wrong folder because the
// right one was full: {"<id>": "trash"|"media"}.
const pendingFile = store.DirState + "/media-pending.json"

func (s *Service) loadPendingMedia() {
	list := map[string]string{}
	if _, err := s.st.LoadJSON(pendingFile, &list); err != nil {
		// Nothing is lost with the list: Open brings back every photo the
		// tree refers to, and Maintain finds the unreferenced ones.
		s.log.Warn("tree: list of photos waiting to be moved unreadable, starting a new one", "err", err)
		return
	}
	for id, where := range list {
		if ValidMediaID(id) && (where == toTrash || where == toMedia) {
			s.pendingMedia[id] = where
		}
	}
}

func (s *Service) savePendingMedia() {
	if err := s.st.SaveJSON(pendingFile, s.pendingMedia); err != nil && !errors.Is(err, store.ErrNotSynced) {
		s.log.Warn("tree: cannot save the list of photos waiting to be moved", "err", err)
	}
}

// setPending records (where != "") or clears that a photo waits to be
// moved, and says whether the list changed.
func (s *Service) setPending(id, where string) bool {
	if s.pendingMedia[id] == where {
		return false
	}
	if where == "" {
		delete(s.pendingMedia, id)
	} else {
		s.pendingMedia[id] = where
	}
	return true
}

// moved says whether a rename did its work: a folder that could not be
// flushed afterwards does not undo it.
func moved(err error) bool { return err == nil || errors.Is(err, store.ErrNotSynced) }

// restoreMedia brings photos back from the trash that the tree is about to
// refer to again (an undo of a deletion, a restored snapshot). A photo that
// cannot come back because media/ is full is remembered: Maintain tries
// again, and Status.PendingMedia says so until it has worked.
func (s *Service) restoreMedia(ids []string) (restored []string) {
	changed, pending := false, false
	inMediaDir, inTrashDir := s.photoLookup(store.DirMedia, len(ids)), s.photoLookup(store.DirTrash, len(ids))
	for _, id := range ids {
		if !ValidMediaID(id) {
			continue
		}
		inMedia, inTrash := inMediaDir(id), inTrashDir(id)
		if inMedia && inTrash {
			// The same photo was uploaded again while its earlier copy lay
			// in the trash (the id is the hash of the content, so the two
			// are the same bytes). The copy in media/ serves; the one in the
			// trash would take room twice, and could never be purged while
			// the tree refers to the photo.
			if err := s.st.Remove(trashedFile(id)); err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, store.ErrNotSynced) {
				delete(s.trash, id)
				changed = true
			} else {
				s.log.Warn("tree: cannot delete the trash copy of a photo that is in media/ again", "id", id, "err", err)
			}
		}
		if inMedia || !inTrash {
			if s.pendingMedia[id] == toMedia || (s.pendingMedia[id] == toTrash && inMedia) {
				// Where it belongs by now, or gone altogether.
				pending = s.setPending(id, "") || pending
			}
			continue
		}
		err := s.st.Rename(trashedFile(id), mediaFile(id))
		if !moved(err) {
			s.log.Warn("tree: cannot bring a photo back from the trash", "id", id, "err", err)
			if store.IsFull(err) {
				pending = s.setPending(id, toMedia) || pending
			}
			continue
		}
		delete(s.trash, id)
		restored = append(restored, id)
		changed = true
		pending = s.setPending(id, "") || pending
	}
	if changed {
		s.saveTrash()
	}
	if pending {
		s.savePendingMedia()
	}
	return restored
}

// releaseMedia moves photos to the trash that the saved tree no longer
// refers to. When the trash is full, what may be deleted from it by the
// retention rules is deleted and the move tried again; a photo that still
// cannot move stays in media/ without a reference, is remembered, and
// Maintain tries again (Status.PendingMedia counts them). Nothing is ever
// deleted from the trash before its time to make the room: a photo too many
// in media/ is harmless, a snapshot that has lost its photos is not.
//
// While the tree is not trusted (refsTrustedLocked) nothing is moved and
// the list of photos that wait is left as it is.
func (s *Service) releaseMedia(ids []string) (released []string) {
	if !s.refsTrustedLocked() {
		return nil
	}
	changed, pending := false, false
	now := s.opt.Now().UTC()
	purged := false
	inMedia := s.photoLookup(store.DirMedia, len(ids))
	for _, id := range ids {
		if !ValidMediaID(id) {
			continue
		}
		if s.t.MediaReferenced(id) || !inMedia(id) {
			if s.pendingMedia[id] == toTrash {
				pending = s.setPending(id, "") || pending
			}
			continue
		}
		err := s.st.Rename(mediaFile(id), trashedFile(id))
		if errors.Is(err, store.ErrQuota) && !purged {
			purged = true
			if gone, _ := s.purgeTrashLocked(); len(gone) > 0 {
				s.log.Info("tree: the trash was full; photos past their time were deleted from it", "count", len(gone))
			}
			err = s.st.Rename(mediaFile(id), trashedFile(id))
		}
		if !moved(err) {
			s.log.Warn("tree: cannot move a photo to the trash", "id", id, "err", err)
			if store.IsFull(err) {
				pending = s.setPending(id, toTrash) || pending
			}
			continue
		}
		s.trash[id] = now
		released = append(released, id)
		changed = true
		pending = s.setPending(id, "") || pending
	}
	if changed {
		s.saveTrash()
	}
	if pending {
		s.savePendingMedia()
	}
	return released
}

// retryMediaLocked is Maintain's part in the two functions above: photos
// that wait to be moved are tried again (to the trash first: that makes
// room in media/ for the ones that wait to come back), and photos that
// have been lying in media/ for longer than OrphanGrace without the tree
// referring to them go to the trash. The latter are what an interrupted
// save, a full trash whose list was lost, or an upload that was never
// attached to anybody leave behind. They are moved, not deleted: the trash
// keeps them for as long as it keeps any removed photo.
//
// While the tree is read-only for an administrator (StateNeedsAdmin) only
// the way back into media/ is open: see refsTrustedLocked.
func (s *Service) retryMediaLocked() (trashed, restored []string, err error) {
	var out, in []string
	for id, where := range s.pendingMedia {
		if where == toTrash {
			out = append(out, id)
		} else {
			in = append(in, id)
		}
	}
	if s.refsTrustedLocked() {
		entries, lerr := s.st.List(store.DirMedia)
		if lerr != nil {
			err = fmt.Errorf("tree: list media: %w", lerr)
		}
		now := s.opt.Now()
		for _, e := range entries {
			id := strings.TrimSuffix(e.Name, ".jpg")
			if e.IsDir || id == e.Name || !ValidMediaID(id) || s.t.MediaReferenced(id) || s.pendingMedia[id] == toTrash {
				continue
			}
			if now.Sub(e.ModTime) >= s.opt.OrphanGrace {
				out = append(out, id)
			}
		}
		sort.Strings(out)
		trashed = s.releaseMedia(out)
	}
	sort.Strings(in)
	// Whatever the list says, a photo the tree refers to belongs in media/,
	// and only there (restoreMedia drops a second copy in the trash).
	queued := make(map[string]bool, len(in))
	for _, id := range in {
		queued[id] = true
	}
	referenced := s.t.MediaIDs()
	inTrash := s.photoLookup(store.DirTrash, len(referenced))
	for _, id := range referenced {
		if !queued[id] && inTrash(id) {
			in = append(in, id)
		}
	}
	restored = s.restoreMedia(in)
	return trashed, restored, err
}

// SweepReport is the outcome of SweepUnattached.
type SweepReport struct {
	// Trashed are the photos moved to the trash; Pending the number that
	// stay in media/ because the trash is full (Maintain tries again).
	Trashed []string `json:"trashed"`
	Pending int      `json:"pending"`
}

// SweepUnattached is the administrator's "remove unattached photos now":
// every photo in media/ that the tree does not refer to goes to the trash
// at once, without waiting for OrphanGrace. These are uploads nobody was
// given (one account can fill the photo storage with them; see the
// per-account cap in the API) and leftovers of interrupted saves. From the
// trash they are purged like any removed photo (PurgeTrash), as nothing
// refers to them. While the tree is read-only for an administrator it does
// nothing and the error is ErrReadOnly (see refsTrustedLocked).
//
// An upload that is being attached at this very moment loses its photo
// (the attachment answers not-found and the photo is sent again).
func (s *Service) SweepUnattached() (SweepReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rep := SweepReport{Trashed: []string{}}
	if s.closed {
		return rep, ErrClosed
	}
	if !s.refsTrustedLocked() {
		return rep, ErrReadOnly
	}
	entries, err := s.st.List(store.DirMedia)
	if err != nil {
		return rep, fmt.Errorf("tree: list media: %w", err)
	}
	var ids []string
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name, ".jpg")
		if !e.IsDir && id != e.Name && ValidMediaID(id) && !s.t.MediaReferenced(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if moved := s.releaseMedia(ids); moved != nil {
		rep.Trashed = moved
	}
	rep.Pending = len(ids) - len(rep.Trashed)
	return rep, nil
}

// reconcileMedia runs at start: a crash between saving the tree and moving
// a photo can leave a referenced photo in the trash; bring those back.
// Other photos in media/ that nobody refers to are left alone (an upload
// that has not been attached yet looks the same), except the ones the last
// journal entry set free: Open sends those to the trash, as the save would
// have, had it not been interrupted.
func (s *Service) reconcileMedia() {
	s.restoreMedia(s.t.MediaIDs())
}

// mediaNames returns the media ids a tree file mentions: every
// "<64 hex>.jpg" in it (any letter case), lower-cased, each once, in order
// of first mention. A byte scan: a snapshot of a large tree is tens of
// megabytes, and it is read for every purge of the trash.
func mediaNames(raw []byte) []string {
	var out []string
	seen := map[string]bool{}
	for i := 0; ; {
		j := bytes.IndexByte(raw[i:], '.')
		if j < 0 {
			return out
		}
		dot := i + j
		i = dot + 1
		if dot < 64 || dot+4 > len(raw) || !bytes.EqualFold(raw[dot+1:dot+4], []byte("jpg")) {
			continue
		}
		name := raw[dot-64 : dot]
		ok := true
		for _, c := range name {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		id := strings.ToLower(string(name))
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
}

// snapshotMedia returns the media ids one snapshot mentions. Snapshot
// files never change once written, so the answer is kept by name (see
// Service.snapMedia); only a snapshot not seen before is read. It needs
// no lock of the service: a snapshot deleted meanwhile is an error
// (ErrNoSnapshot), as it would be under the lock.
func (s *Service) snapshotMedia(name string) ([]string, error) {
	s.snapMu.Lock()
	ids, ok := s.snapMedia[name]
	s.snapMu.Unlock()
	if ok {
		return ids, nil
	}
	raw, err := s.readSnapshot(name)
	if err != nil {
		return nil, err
	}
	ids = mediaNames(raw)
	s.noteSnapshotMedia(name, ids)
	return ids, nil
}

func (s *Service) noteSnapshotMedia(name string, ids []string) {
	s.snapMu.Lock()
	defer s.snapMu.Unlock()
	if s.snapMedia == nil {
		s.snapMedia = map[string][]string{}
	}
	s.snapMedia[name] = ids
}

// warmSnapshotMedia reads the snapshots whose media ids are not known yet,
// without holding the service's lock (only to list them), so that what
// needs them under the lock (Maintain, PurgeTrash, Trash, Hold) finds them
// known and holds nobody up while gigabytes are unpacked. Names that are
// gone are forgotten.
func (s *Service) warmSnapshotMedia() {
	s.mu.RLock()
	list, err := s.snapshotsLocked()
	s.mu.RUnlock()
	if err != nil {
		return
	}
	names := make(map[string]bool, len(list))
	for _, info := range list {
		names[info.Name] = true
		_, _ = s.snapshotMedia(info.Name) // an error is met again under the lock
	}
	s.snapMu.Lock()
	for name := range s.snapMedia {
		if !names[name] {
			delete(s.snapMedia, name)
		}
	}
	s.snapMu.Unlock()
}

// snapshotMediaLocked returns every media id that any kept snapshot
// mentions. ok is false when a snapshot could not be read; nothing must be
// purged then.
func (s *Service) snapshotMediaLocked() (ids map[string]bool, ok bool) {
	list, err := s.snapshotsLocked()
	if err != nil {
		return nil, false
	}
	ids = map[string]bool{}
	for _, info := range list {
		found, err := s.snapshotMedia(info.Name)
		if err != nil {
			s.log.Warn("tree: cannot read a snapshot; the trash is not purged", "name", info.Name, "err", err)
			return nil, false
		}
		for _, id := range found {
			ids[id] = true
		}
	}
	return ids, true
}

// MaintainReport says what Maintain did.
type MaintainReport struct {
	// Snapshot is the daily snapshot taken, "" if none was due.
	Snapshot         string   `json:"snapshot,omitempty"`
	SnapshotsDeleted []string `json:"snapshotsDeleted,omitempty"`
	// TrashPurged are the photos deleted from the trash for good.
	TrashPurged    []string `json:"trashPurged,omitempty"`
	ImportsDeleted []string `json:"importsDeleted,omitempty"`
	// SnapshotsDropped are snapshots that had to be deleted before their
	// time since the last Maintain, because snapshots/ was full.
	SnapshotsDropped []string `json:"snapshotsDropped,omitempty"`
	// MediaTrashed are photos moved from media/ to the trash: ones that
	// waited for room there, and ones nobody has referred to for longer
	// than OrphanGrace. MediaRestored are photos the tree refers to that
	// came back from the trash at last. MediaPending is the number that
	// still wait because the folder they belong in is full.
	MediaTrashed  []string `json:"mediaTrashed,omitempty"`
	MediaRestored []string `json:"mediaRestored,omitempty"`
	MediaPending  int      `json:"mediaPending,omitempty"`
}

// Maintain is the housekeeping, to be called at start and then about once
// an hour:
//
//   - Daily snapshot: when there is none from today (UTC) and tree.ged
//     differs from the newest snapshot, the file is snapshotted.
//   - Snapshot retention: the newest KeepDaily daily and KeepForced forced
//     snapshots stay.
//   - Trash retention, tied to the snapshots: a photo in the trash is
//     deleted for good only when it has been there longer than TrashGrace,
//     the tree does not refer to it, and no kept snapshot mentions it, so
//     every snapshot that can still be restored finds its photos.
//   - Photos in the wrong folder: ones that could not be moved when the
//     tree stopped or started referring to them (the other folder was
//     full) are moved now, and photos in media/ that nothing has referred
//     to for OrphanGrace go to the trash.
//   - Imports: the newest KeepImports imported files stay; an analysed
//     import that was never confirmed is dropped when it expires.
//
// While the tree is read-only for an administrator (StateNeedsAdmin: the
// file cannot be read or fails validation) the tree in memory is no witness
// for "nobody refers to this photo": no photo is moved out of media/ and
// nothing is deleted from the trash until that is settled. Snapshots are
// still taken, of the file as it is.
//
// It returns the first error of a step that failed; the other steps still
// run.
func (s *Service) Maintain() (MaintainReport, error) {
	s.warmSnapshotMedia()
	s.mu.Lock()
	defer s.mu.Unlock()
	var rep MaintainReport
	if s.closed {
		return rep, ErrClosed
	}
	var first error
	keep := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}

	name, err := s.dailySnapshotLocked()
	keep(err)
	rep.Snapshot = name
	rep.SnapshotsDeleted = s.pruneSnapshotsLocked()
	purged, err := s.purgeTrashLocked()
	keep(err)
	rep.TrashPurged = purged
	rep.MediaTrashed, rep.MediaRestored, err = s.retryMediaLocked()
	keep(err)
	rep.MediaPending = len(s.pendingMedia)
	rep.SnapshotsDropped, s.snapshotsDropped = s.snapshotsDropped, nil
	if s.pending != nil && !s.opt.Now().Before(s.pending.expires) {
		s.dropPendingLocked()
	}
	rep.ImportsDeleted = s.pruneImportsLocked(s.opt.KeepImports)
	return rep, first
}

func (s *Service) dailySnapshotLocked() (string, error) {
	if s.hash == "" {
		return "", nil // no tree file yet
	}
	list, err := s.snapshotsLocked()
	if err != nil {
		return "", err
	}
	today := s.opt.Now().UTC().Format("20060102")
	for _, info := range list {
		if info.Kind == SnapshotDaily && info.Time.Format("20060102") == today {
			return "", nil
		}
	}
	if len(list) > 0 {
		newest, err := s.readSnapshot(list[0].Name)
		if err == nil && hashOf(newest) == s.hash {
			return "", nil // nothing has changed since the newest snapshot
		}
	}
	return s.snapshotLocked(SnapshotDaily, "")
}

func (s *Service) purgeTrashLocked() ([]string, error) {
	entries, err := s.st.List(store.DirTrash)
	if err != nil {
		return nil, fmt.Errorf("tree: list trash: %w", err)
	}
	now := s.opt.Now().UTC()
	changed := false
	var due []string
	onDisk := map[string]bool{}
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name, ".jpg")
		if e.IsDir || id == e.Name || !ValidMediaID(id) {
			continue
		}
		onDisk[id] = true
		at, known := s.trash[id]
		if !known {
			// Put there by something else (the media pipeline, an
			// administrator): the grace period starts now.
			s.trash[id], changed = now, true
			continue
		}
		if now.Sub(at) >= s.opt.TrashGrace {
			due = append(due, id)
		}
	}
	for id := range s.trash {
		if !onDisk[id] {
			delete(s.trash, id)
			changed = true
		}
	}
	var purged []string
	// (Not while the tree is in doubt: see refsTrustedLocked. The photos
	// stay due and go at the first Maintain after that.)
	if len(due) > 0 && s.refsTrustedLocked() {
		inSnapshots, ok := s.snapshotMediaLocked()
		undoable, err := s.undoableMediaLocked()
		if err != nil {
			s.log.Warn("tree: cannot read the journal; the trash is not purged", "err", err)
			ok = false
		}
		if ok {
			sort.Strings(due)
			for _, id := range due {
				if s.t.MediaReferenced(id) || inSnapshots[id] || undoable[id] {
					continue
				}
				if err := s.st.Remove(trashedFile(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					s.log.Warn("tree: cannot delete a photo from the trash", "id", id, "err", err)
					continue
				}
				delete(s.trash, id)
				purged = append(purged, id)
				changed = true
			}
		}
	}
	if changed {
		s.saveTrash()
	}
	return purged, nil
}
