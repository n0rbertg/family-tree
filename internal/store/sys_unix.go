//go:build unix

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// oNoFollow makes an open fail when the last path element is a symbolic link.
const oNoFollow = syscall.O_NOFOLLOW

// flock takes an exclusive, non-blocking kernel lock on f. The lock belongs
// to the open file and disappears when the process exits, however it exits.
func flock(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return ErrLocked
		default:
			return fmt.Errorf("store: lock data folder: %w", err)
		}
	}
}

// statfsFree returns the bytes an unprivileged process may still write to
// the file system that holds dir.
func statfsFree(dir string) (int64, error) {
	var st syscall.Statfs_t
	for {
		err := syscall.Statfs(dir, &st)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EINTR) {
			return 0, err
		}
	}
	return int64(st.Bavail) * int64(st.Bsize), nil //nolint:unconvert // the field types differ between systems
}

// writable asks the kernel whether this process may create files in the
// folder name below dir (access(2): write and search permission; fails on a
// read-only file system).
func writable(dir, name string) error {
	const wOK, xOK = 0x2, 0x1
	p := filepath.Join(dir, name)
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", name)
	}
	return syscall.Access(p, wOK|xOK)
}
