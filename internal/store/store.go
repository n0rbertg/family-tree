// Package store is the only code that touches the data folder.
//
// Layout; every folder 0700, every file 0600:
//
//	tree.ged     canonical tree              media/      one JPEG per photo
//	journal/     edit transactions           snapshots/  daily gzip of tree.ged
//	state/       accounts, sessions, ...     cache/      thumbnails (regenerable)
//	trash/       removed photos              imports/    last imported files
//	logs/        audit.jsonl
//
// What the package guarantees:
//
//   - Confinement. Every path is relative to the data folder, is checked
//     (no "..", no absolute path, no backslash, no hidden names, only the
//     folders above) and is opened through an os.Root, so nothing can reach
//     outside the folder. Symbolic links are refused altogether, also links
//     that point at another file inside the folder.
//   - Atomic replacement. A file is written to a temporary file in the same
//     folder, flushed to disk, renamed over the old one, and the folder is
//     flushed. A crash at any point leaves either the old or the new content,
//     never a mix. Left-over temporary files are removed at the next start.
//   - One instance. Open takes an exclusive kernel lock (flock) on a file in
//     the folder; a second process gets ErrLocked. The kernel drops the lock
//     when the process dies, so there is no stale lock to clean up.
//   - A bounded size. One quota covers the folder and each sub-folder has its
//     own cap, so photos can never starve the tree or the accounts. Every
//     write is refused while the disk has less than the floor free, so this
//     application cannot fill the host's disk.
//
// The package knows nothing about GEDCOM, accounts or photos.
package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// The folders of the data folder.
const (
	DirJournal   = "journal"
	DirSnapshots = "snapshots"
	DirState     = "state"
	DirCache     = "cache"
	DirTrash     = "trash"
	DirImports   = "imports"
	DirLogs      = "logs"
	DirMedia     = "media"

	// TopLevel is the key in Options.Caps and Usage.Folders for files that
	// lie directly in the data folder (tree.ged).
	TopLevel = ""
)

// Folders lists the sub-folders Open creates.
func Folders() []string {
	return []string{DirJournal, DirSnapshots, DirState, DirCache, DirTrash, DirImports, DirLogs, DirMedia}
}

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600

	lockName  = ".lock"
	tmpPrefix = ".tmp-"

	// maxReadFile bounds ReadFile. The largest file read whole is tree.ged
	// (imports are capped at 20 MB); photos are streamed with OpenFile.
	maxReadFile = 64 << 20
)

// Errors. Test with errors.Is.
var (
	// ErrLocked: another process has the data folder open.
	ErrLocked = errors.New("store: the data folder is in use by another instance")
	// ErrPath: the name is not an acceptable path inside the data folder, or
	// it leads through a symbolic link.
	ErrPath = errors.New("store: invalid path")
	// ErrDiskFloor: the disk has less free space than the floor allows.
	ErrDiskFloor = errors.New("store: not enough free disk space")
	// ErrQuota: the write would exceed the quota or the folder's cap.
	// The error is a *QuotaError.
	ErrQuota = errors.New("store: storage quota reached")
	// ErrTooLarge: more data than the caller's limit, or than a single
	// record may hold.
	ErrTooLarge = errors.New("store: too large")
	// ErrCorrupt: a state file does not hold valid JSON of the expected shape.
	ErrCorrupt = errors.New("store: corrupt file")
	// ErrClosed: the store was closed.
	ErrClosed = errors.New("store: closed")
	// ErrNotSynced: a file was replaced, but the folder that holds it could
	// not be flushed afterwards. The new content is in place and readable;
	// what is not certain is that the replacement survives a power cut.
	ErrNotSynced = errors.New("store: file replaced, but the folder could not be flushed")
)

// Store is an open data folder. Its methods are safe for concurrent use.
type Store struct {
	dir  string
	root *os.Root
	lock *os.File

	quota    int64
	caps     map[string]int64
	minFree  int64
	diskFree func() (int64, error)
	syncFail func(dir string) error

	// ioMu is held shared by every operation that changes files and
	// exclusively by Rescan, which must not see (or delete the temporary
	// file of) a write in flight. Lock order: Log.mu, ioMu, mu.
	ioMu sync.RWMutex

	mu       sync.Mutex // guards the fields below and makes "check, rename, account" one step
	closed   bool
	used     map[string]int64 // bytes per folder (TopLevel for files in the root)
	reserved map[string]int64 // bytes promised to writes that are in flight

	// testHook, when set by a test, is called between the steps of an
	// atomic write with the name of the step just completed.
	testHook func(step string)
}

// Open opens (and if needed creates) the data folder, takes the instance
// lock, creates the layout, removes temporary files left by a crash and
// measures what is there. A missing folder is created with mode 0700.
func Open(dir string, opt Options) (*Store, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, fmt.Errorf("store: create data folder: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("store: %s is not a folder", dir)
	}
	if info.Mode().Perm() != dirMode {
		if err := os.Chmod(dir, dirMode); err != nil {
			return nil, fmt.Errorf("store: data folder must have mode 0700: %w", err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("store: open data folder: %w", err)
	}
	s := &Store{dir: dir, root: root}
	s.configure(opt)

	lock, err := root.OpenFile(lockName, os.O_RDWR|os.O_CREATE|oNoFollow, fileMode)
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("store: open lock file: %w", err)
	}
	if err := flock(lock); err != nil {
		_ = lock.Close()
		_ = root.Close()
		return nil, err
	}
	s.lock = lock

	if err := s.prepare(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// prepare creates the layout, removes left-over temporary files, tightens
// permissions and counts what is stored. It runs with the lock held.
func (s *Store) prepare() error {
	for _, name := range Folders() {
		info, err := s.root.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := s.root.Mkdir(name, dirMode); err != nil {
				return fmt.Errorf("store: create %s: %w", name, err)
			}
			info, err = s.root.Lstat(name)
			if err != nil {
				return fmt.Errorf("store: %w", err)
			}
		case err != nil:
			return fmt.Errorf("store: %w", err)
		}
		if !info.IsDir() {
			// Also a symbolic link to a folder: nothing in the layout may be
			// a link, wherever it points.
			return fmt.Errorf("store: %s in the data folder is not a folder (%s): %w", name, info.Mode().Type(), ErrPath)
		}
		if info.Mode().Perm() != dirMode {
			if err := s.root.Chmod(name, dirMode); err != nil {
				return fmt.Errorf("store: %s must have mode 0700: %w", name, err)
			}
		}
	}
	if err := s.syncDir("."); err != nil {
		return err
	}
	return s.Rescan()
}

// Rescan removes left-over temporary files, sets mode 0600/0700 on anything
// wider and recounts the stored bytes. Open calls it; calling it again is
// only needed after files were changed behind the store's back. It waits for
// running writes to finish and holds new ones back while it works.
func (s *Store) Rescan() error {
	if s.isClosed() {
		return ErrClosed
	}
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	used := map[string]int64{}
	err := s.walk(".", func(name string, info fs.FileInfo) error {
		base := path.Base(name)
		switch {
		case info.IsDir():
			if info.Mode().Perm() != dirMode {
				return s.root.Chmod(name, dirMode)
			}
		case info.Mode().IsRegular():
			if strings.HasPrefix(base, tmpPrefix) {
				return s.root.Remove(name)
			}
			if info.Mode().Perm() != fileMode {
				if err := s.root.Chmod(name, fileMode); err != nil {
					return err
				}
			}
			used[folderOf(name)] += info.Size()
		}
		// Symbolic links and other special files are left alone and never
		// opened; they hold no data of ours.
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: scan: %w", err)
	}
	s.mu.Lock()
	s.used = used
	s.mu.Unlock()
	return nil
}

// walk calls fn for every entry below dir, parents before children, in name
// order. It does not follow symbolic links.
func (s *Store) walk(dir string, fn func(name string, info fs.FileInfo) error) error {
	d, err := s.root.OpenFile(dir, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return err
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		name := path.Join(dir, e.Name())
		info, err := s.root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := fn(name, info); err != nil {
			return err
		}
		if info.IsDir() {
			if err := s.walk(name, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

// Dir returns the absolute path of the data folder, for messages. Do not
// open files with it; use the store's methods.
func (s *Store) Dir() string { return s.dir }

// Close releases the instance lock. Logs opened from the store should be
// closed first; every later call returns ErrClosed.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	var err error
	if s.lock != nil {
		err = s.lock.Close() // closing the descriptor drops the flock
	}
	return errors.Join(err, s.root.Close())
}

func (s *Store) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// --- paths ---------------------------------------------------------------------------

// folderOf returns the folder a clean path is accounted to.
func folderOf(name string) string {
	if i := strings.IndexByte(name, '/'); i >= 0 {
		return name[:i]
	}
	return TopLevel
}

func isFolder(name string) bool {
	for _, f := range Folders() {
		if f == name {
			return true
		}
	}
	return false
}

// checkName validates a slash-separated path relative to the data folder.
// wantDir is true when the path names a folder (List).
func checkName(name string, wantDir bool) error {
	bad := func(why string) error { return fmt.Errorf("%w: %q: %s", ErrPath, name, why) }
	if name == "" {
		return bad("empty")
	}
	if len(name) > 512 {
		return bad("too long")
	}
	// fs.ValidPath refuses absolute paths, "..", ".", empty elements and
	// trailing slashes.
	if !fs.ValidPath(name) || name == "." {
		return bad("not a clean relative path")
	}
	for _, r := range name {
		if r == '\\' || r < 0x20 || r == 0x7f {
			return bad("backslash or control character")
		}
	}
	elems := strings.Split(name, "/")
	for _, e := range elems {
		if strings.HasPrefix(e, ".") {
			return bad("hidden name")
		}
	}
	switch {
	case isFolder(elems[0]):
		if len(elems) == 1 && !wantDir {
			return bad("is a folder")
		}
	case len(elems) > 1:
		return bad("unknown folder")
	case wantDir:
		return bad("unknown folder")
	}
	return nil
}

// noLinks refuses a path any existing element of which is a symbolic link,
// and a path that runs through something that is not a folder. os.Root
// already makes escaping the data folder impossible; this adds the rule that
// links are not used at all, so one name always means one file.
func (s *Store) noLinks(name string) error {
	elems := strings.Split(name, "/")
	for i := range elems {
		prefix := strings.Join(elems[:i+1], "/")
		info, err := s.root.Lstat(prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("store: %w", err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q: %s is a symbolic link", ErrPath, name, prefix)
		}
		if i < len(elems)-1 && !info.IsDir() {
			return fmt.Errorf("%w: %q: %s is not a folder", ErrPath, name, prefix)
		}
	}
	return nil
}

// check is checkName + noLinks + "not closed".
func (s *Store) check(name string, wantDir bool) error {
	if err := checkName(name, wantDir); err != nil {
		return err
	}
	if s.isClosed() {
		return ErrClosed
	}
	return s.noLinks(name)
}

// mkdirAll creates dir and its missing parents with mode 0700 and flushes
// each parent, so a file reported as saved cannot disappear together with a
// freshly made folder after a power cut.
func (s *Store) mkdirAll(dir string) error {
	if dir == "." {
		return nil
	}
	elems := strings.Split(dir, "/")
	for i := range elems {
		prefix := strings.Join(elems[:i+1], "/")
		if _, err := s.root.Lstat(prefix); err == nil {
			continue
		}
		if err := s.root.Mkdir(prefix, dirMode); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue // made by a concurrent write
			}
			return fmt.Errorf("store: create folder %s: %w", prefix, err)
		}
		if err := s.syncDir(path.Dir(prefix)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) syncDir(dir string) error {
	if s.syncFail != nil {
		if err := s.syncFail(dir); err != nil {
			return fmt.Errorf("store: sync folder: %w", err)
		}
	}
	d, err := s.root.OpenFile(dir, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return fmt.Errorf("store: sync folder: %w", err)
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("store: sync folder: %w", err)
	}
	return nil
}
