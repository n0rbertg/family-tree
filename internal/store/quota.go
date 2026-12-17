package store

import (
	"errors"
	"fmt"
)

// Defaults: one quota of 1.5 GB covers the data folder (with per-folder
// caps), and all writes stop below 2 GB free on the disk, so the
// application can never fill a disk it shares with others.
const (
	DefaultQuota   int64 = 1500 << 20
	DefaultMinFree int64 = 2 << 30
)

// defaultShare is each folder's cap in permille of the quota. The shares add
// up to less than the whole, so every folder has room of its own: a full
// media folder cannot stop the tree, the journal or the accounts from being
// saved. With the default quota: media 900 MB, trash 150 MB, cache 120 MB,
// imports 105 MB (five files of the 20 MB import limit), journal 90 MB,
// snapshots 75 MB, tree.ged 30 MB, logs 15 MB, state 7.5 MB.
var defaultShare = map[string]int64{
	DirMedia:     600,
	DirTrash:     100,
	DirCache:     80,
	DirImports:   70,
	DirJournal:   60,
	DirSnapshots: 50,
	TopLevel:     20,
	DirLogs:      10,
	DirState:     5,
}

// Options configures Open. The zero value gives the defaults above.
type Options struct {
	// Quota is the total number of bytes the data folder may hold.
	// 0 means DefaultQuota.
	Quota int64
	// Caps overrides the cap of single folders, in bytes. Keys are the
	// folder constants; TopLevel is for files directly in the data folder.
	// Folders not named get their default share of Quota.
	Caps map[string]int64
	// MinFree is the free-disk floor in bytes: while the disk has less,
	// every write is refused. 0 means DefaultMinFree; a negative value
	// switches the floor off.
	MinFree int64
	// DiskFree returns the bytes available on the disk that holds the data
	// folder. nil means: ask the file system (statfs). Tests inject a fake.
	DiskFree func() (int64, error)
	// SyncFail, when set, is asked before every flush of a folder ("." is
	// the data folder itself); an error from it is the error of the flush.
	// It exists for tests of what callers do when a file was replaced but
	// the folder could not be flushed (ErrNotSynced). nil in production.
	SyncFail func(dir string) error
}

func (s *Store) configure(opt Options) {
	s.quota = opt.Quota
	if s.quota <= 0 {
		s.quota = DefaultQuota
	}
	s.caps = map[string]int64{}
	for folder, share := range defaultShare {
		s.caps[folder] = s.quota / 1000 * share
	}
	for folder, limit := range opt.Caps {
		if _, known := defaultShare[folder]; known && limit >= 0 {
			s.caps[folder] = limit
		}
	}
	s.minFree = opt.MinFree
	if s.minFree == 0 {
		s.minFree = DefaultMinFree
	}
	if s.minFree < 0 {
		s.minFree = 0
	}
	s.diskFree = opt.DiskFree
	if s.diskFree == nil {
		dir := s.dir
		s.diskFree = func() (int64, error) { return statfsFree(dir) }
	}
	s.syncFail = opt.SyncFail
	s.used = map[string]int64{}
	s.reserved = map[string]int64{}
}

// QuotaError says which limit a write ran into. errors.Is(err, ErrQuota).
type QuotaError struct {
	Folder string // the folder whose cap was hit; "total" for the quota of the whole data folder
	Need   int64  // bytes the write would have added
	Used   int64  // bytes in use (including writes in flight)
	Limit  int64
}

func (e *QuotaError) Error() string {
	where := e.Folder
	if where == TopLevel {
		where = "top level"
	}
	return fmt.Sprintf("store: storage quota reached (%s: %d of %d bytes used, %d more needed)", where, e.Used, e.Limit, e.Need)
}

func (e *QuotaError) Is(target error) bool { return target == ErrQuota }

// checkFloor refuses a write of grow more bytes when the disk is, or would
// then be, below the floor. A disk whose free space cannot be read counts as
// full: better to refuse a save than to fill the host.
func (s *Store) checkFloor(grow int64) error {
	if s.minFree == 0 {
		return nil
	}
	free, err := s.diskFree()
	if err != nil {
		return fmt.Errorf("%w: free space unknown: %v", ErrDiskFloor, err)
	}
	if grow < 0 {
		grow = 0
	}
	if free-grow < s.minFree {
		return fmt.Errorf("%w: %d bytes free, %d must stay free", ErrDiskFloor, free, s.minFree)
	}
	return nil
}

// checkQuotaLocked refuses grow more bytes in folder. s.mu must be held.
func (s *Store) checkQuotaLocked(folder string, grow int64) error {
	if grow <= 0 {
		return nil // shrinking or replacing with the same size is always allowed
	}
	inFolder := s.used[folder] + s.reserved[folder]
	if limit := s.caps[folder]; inFolder+grow > limit {
		return &QuotaError{Folder: folder, Need: grow, Used: inFolder, Limit: limit}
	}
	var total int64
	for f, n := range s.used {
		total += n + s.reserved[f]
	}
	if total+grow > s.quota {
		return &QuotaError{Folder: "total", Need: grow, Used: total, Limit: s.quota}
	}
	return nil
}

// reserve checks floor and quota for a write that will add at most grow
// bytes to folder and, if it fits, books the bytes so that writes running at
// the same time cannot overshoot together. The caller gives the returned
// amount back with unreserve, or settles it under s.mu when it commits.
func (s *Store) reserve(folder string, grow int64) (booked int64, err error) {
	if err := s.checkFloor(grow); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrClosed
	}
	if err := s.checkQuotaLocked(folder, grow); err != nil {
		return 0, err
	}
	if grow < 0 {
		grow = 0
	}
	s.reserved[folder] += grow
	return grow, nil
}

func (s *Store) unreserve(folder string, booked int64) {
	s.mu.Lock()
	s.reserved[folder] -= booked
	s.mu.Unlock()
}

// FolderUsage is the fill level of one folder.
type FolderUsage struct {
	Used int64 `json:"used"`
	Cap  int64 `json:"cap"`
}

// Usage is the fill level of the data folder, for the admin's storage meter.
type Usage struct {
	Used     int64                  `json:"used"`
	Quota    int64                  `json:"quota"`
	Folders  map[string]FolderUsage `json:"folders"`  // key TopLevel ("") is tree.ged and other top-level files
	DiskFree int64                  `json:"diskFree"` // -1 when it cannot be read
	MinFree  int64                  `json:"minFree"`
}

// Usage reports what is stored. It does not touch the disk except to ask for
// the free space.
func (s *Store) Usage() Usage {
	u := Usage{Quota: s.quota, MinFree: s.minFree, Folders: map[string]FolderUsage{}, DiskFree: -1}
	if free, err := s.diskFree(); err == nil {
		u.DiskFree = free
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for folder, limit := range s.caps {
		u.Folders[folder] = FolderUsage{Used: s.used[folder], Cap: limit}
		u.Used += s.used[folder]
	}
	return u
}

// Health is the store's part of /healthz: nil when the data folder can be
// written to and the disk is above the floor. It asks the kernel and writes
// nothing, so a probe every few seconds costs no disk I/O. It has the shape
// of a health check function: httpd.Check{Name: "store", Fn: s.Health}.
func (s *Store) Health() error {
	if s.isClosed() {
		return ErrClosed
	}
	if err := s.checkFloor(0); err != nil {
		return err
	}
	for _, name := range []string{".", DirState, DirJournal} {
		if err := writable(s.dir, name); err != nil {
			return fmt.Errorf("store: data folder is not writable: %w", err)
		}
	}
	return nil
}

// IsFull reports whether err means "no room": the quota, a folder cap or the
// free-disk floor. Handlers turn it into the "storage is full" message.
func IsFull(err error) bool {
	return errors.Is(err, ErrQuota) || errors.Is(err, ErrDiskFloor)
}
