package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

// Steps of an atomic write, as passed to Store.testHook.
const (
	stepCreated = "created" // the temporary file exists and is empty
	stepWritten = "written" // the data is in the temporary file, not yet flushed
	stepSynced  = "synced"  // the temporary file is flushed and closed
	stepRenamed = "renamed" // the temporary file has replaced the target
	stepDone    = "done"    // the folder is flushed
)

func (s *Store) hook(step string) {
	if s.testHook != nil {
		s.testHook(step)
	}
}

// WriteFile atomically replaces the file name with data: temporary file in
// the same folder, fsync, rename, fsync of the folder. Missing sub-folders
// below one of the layout's folders are created with mode 0700.
//
// On an error the old content is still there, with one exception: when the
// rename went through and only the flush of the folder failed, the error
// matches ErrNotSynced and the file holds the new content.
func (s *Store) WriteFile(name string, data []byte) error {
	_, err := s.write(name, int64(len(data)), func(f *os.File) (int64, error) {
		n, err := f.Write(data)
		return int64(n), err
	})
	return err
}

// WriteFrom is WriteFile for a stream of at most limit bytes, which is also
// the amount held against the quota while the copy runs. A longer stream is
// refused with ErrTooLarge and leaves the old file untouched.
func (s *Store) WriteFrom(name string, r io.Reader, limit int64) (int64, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("%w: WriteFrom needs a positive limit", ErrTooLarge)
	}
	return s.write(name, limit, func(f *os.File) (int64, error) {
		n, err := io.Copy(f, io.LimitReader(r, limit+1))
		if err == nil && n > limit {
			err = fmt.Errorf("%w: more than %d bytes", ErrTooLarge, limit)
		}
		return n, err
	})
}

func (s *Store) sizeOf(name string) int64 {
	if info, err := s.root.Lstat(name); err == nil && info.Mode().IsRegular() {
		return info.Size()
	}
	return 0
}

// write is the atomic replace. atMost bounds what fill will write.
func (s *Store) write(name string, atMost int64, fill func(f *os.File) (int64, error)) (written int64, err error) {
	if err := s.check(name, false); err != nil {
		return 0, err
	}
	s.ioMu.RLock()
	defer s.ioMu.RUnlock()
	folder, dir := folderOf(name), path.Dir(name)
	if info, err := s.root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%w: %q is not a regular file", ErrPath, name)
	}
	booked, err := s.reserve(folder, atMost-s.sizeOf(name))
	if err != nil {
		return 0, err
	}
	settled := false
	defer func() {
		if !settled {
			s.unreserve(folder, booked)
		}
	}()

	if err := s.mkdirAll(dir); err != nil {
		return 0, err
	}
	tmp, f, err := s.createTemp(dir)
	if err != nil {
		return 0, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = s.root.Remove(tmp)
		}
	}()
	s.hook(stepCreated)

	written, err = fill(f)
	if err != nil {
		_ = f.Close()
		return 0, fmt.Errorf("store: write %s: %w", name, err)
	}
	s.hook(stepWritten)
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return 0, fmt.Errorf("store: flush %s: %w", name, err)
	}
	if err := f.Close(); err != nil {
		return 0, fmt.Errorf("store: close %s: %w", name, err)
	}
	s.hook(stepSynced)

	// Rename and book-keeping are one step under the lock, so two writers of
	// the same file cannot both subtract the old size.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, ErrClosed
	}
	old := s.sizeOf(name)
	if err := s.root.Rename(tmp, name); err != nil {
		s.mu.Unlock()
		return 0, fmt.Errorf("store: replace %s: %w", name, err)
	}
	keep = true
	s.used[folder] += written - old
	s.reserved[folder] -= booked
	settled = true
	s.mu.Unlock()
	s.hook(stepRenamed)

	if err := s.syncDir(dir); err != nil {
		// The new content is in place; only its durability is in doubt.
		return written, fmt.Errorf("%w: %s: %v", ErrNotSynced, name, err)
	}
	s.hook(stepDone)
	return written, nil
}

func (s *Store) createTemp(dir string) (string, *os.File, error) {
	for range 10 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", nil, fmt.Errorf("store: %w", err)
		}
		tmp := path.Join(dir, tmpPrefix+hex.EncodeToString(b[:]))
		f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, fileMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, fmt.Errorf("store: create temporary file: %w", err)
		}
		return tmp, f, nil
	}
	return "", nil, errors.New("store: could not create a temporary file")
}

// ReadFile returns the content of a regular file. A missing file gives an
// error for which errors.Is(err, fs.ErrNotExist) holds.
func (s *Store) ReadFile(name string) ([]byte, error) {
	f, err := s.OpenFile(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxReadFile+1))
	if err != nil {
		return nil, fmt.Errorf("store: read %s: %w", name, err)
	}
	if len(data) > maxReadFile {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrTooLarge, name, maxReadFile)
	}
	return data, nil
}

// OpenFile opens a regular file for reading (and seeking, for
// http.ServeContent). The caller closes it.
func (s *Store) OpenFile(name string) (*os.File, error) {
	if err := s.check(name, false); err != nil {
		return nil, err
	}
	f, err := s.root.OpenFile(name, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", name, err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %q is not a regular file", ErrPath, name)
	}
	return f, nil
}

// Entry describes a file or folder.
type Entry struct {
	Name    string // last element of the path
	Size    int64
	ModTime time.Time
	IsDir   bool
}

// Stat describes a regular file or a folder.
func (s *Store) Stat(name string) (Entry, error) {
	if err := s.check(name, isFolder(name)); err != nil {
		return Entry{}, err
	}
	info, err := s.root.Lstat(name)
	if err != nil {
		return Entry{}, fmt.Errorf("store: %w", err)
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return Entry{}, fmt.Errorf("%w: %q is not a regular file", ErrPath, name)
	}
	return Entry{Name: info.Name(), Size: info.Size(), ModTime: info.ModTime(), IsDir: info.IsDir()}, nil
}

// List returns the regular files and folders in a folder, by name. Hidden
// names (temporary files) and anything that is neither file nor folder are
// left out. A folder that does not exist yet lists as empty.
func (s *Store) List(dir string) ([]Entry, error) {
	if err := s.check(dir, true); err != nil {
		return nil, err
	}
	d, err := s.root.OpenFile(dir, os.O_RDONLY|oNoFollow, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: list %s: %w", dir, err)
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return nil, fmt.Errorf("store: list %s: %w", dir, err)
	}
	var out []Entry
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			continue
		}
		out = append(out, Entry{Name: e.Name(), Size: info.Size(), ModTime: info.ModTime(), IsDir: info.IsDir()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Remove deletes a regular file and flushes the folder. It works below the
// free-disk floor and over quota: deleting is how room is made.
func (s *Store) Remove(name string) error {
	if err := s.check(name, false); err != nil {
		return err
	}
	s.ioMu.RLock()
	defer s.ioMu.RUnlock()
	return s.remove(name)
}

// remove is Remove without the path check; s.ioMu is held.
func (s *Store) remove(name string) error {
	s.mu.Lock()
	info, err := s.root.Lstat(name)
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: %q is not a regular file", ErrPath, name)
	}
	if err == nil {
		if err = s.root.Remove(name); err == nil {
			s.used[folderOf(name)] -= info.Size()
		}
	}
	s.mu.Unlock()
	if err != nil {
		if errors.Is(err, ErrPath) {
			return err
		}
		return fmt.Errorf("store: remove: %w", err)
	}
	return s.syncDir(path.Dir(name))
}

// Rename atomically moves a regular file inside the data folder, replacing
// newName if it exists (a photo from media/ to trash/ and back). The cap of
// the receiving folder applies. The free-disk floor does not: a move adds no
// data.
func (s *Store) Rename(oldName, newName string) error {
	if err := s.check(oldName, false); err != nil {
		return err
	}
	if err := s.check(newName, false); err != nil {
		return err
	}
	s.ioMu.RLock()
	defer s.ioMu.RUnlock()
	return s.rename(oldName, newName)
}

// rename is Rename without the path checks; s.ioMu is held.
func (s *Store) rename(oldName, newName string) error {
	if err := s.mkdirAll(path.Dir(newName)); err != nil {
		return err
	}
	s.mu.Lock()
	err := func() error {
		if s.closed {
			return ErrClosed
		}
		info, err := s.root.Lstat(oldName)
		if err != nil {
			return fmt.Errorf("store: rename: %w", err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %q is not a regular file", ErrPath, oldName)
		}
		if dst, err := s.root.Lstat(newName); err == nil && !dst.Mode().IsRegular() {
			return fmt.Errorf("%w: %q is not a regular file", ErrPath, newName)
		}
		if oldName == newName {
			// Nothing moves. Without this the file would be booked out as
			// the "replaced" target of itself, on every call.
			return nil
		}
		from, to := folderOf(oldName), folderOf(newName)
		replaced := s.sizeOf(newName)
		if from != to {
			// Only the receiving folder's cap can be hit; the total does
			// not grow.
			grow := info.Size() - replaced
			if limit := s.caps[to]; grow > 0 && s.used[to]+s.reserved[to]+grow > limit {
				return &QuotaError{Folder: to, Need: grow, Used: s.used[to] + s.reserved[to], Limit: limit}
			}
		}
		if err := s.root.Rename(oldName, newName); err != nil {
			return fmt.Errorf("store: rename: %w", err)
		}
		s.used[from] -= info.Size()
		s.used[to] += info.Size() - replaced
		return nil
	}()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := s.syncDir(path.Dir(newName)); err != nil {
		return err
	}
	if path.Dir(oldName) != path.Dir(newName) {
		return s.syncDir(path.Dir(oldName))
	}
	return nil
}
