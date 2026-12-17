package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// maxLogLine bounds one record of a JSONL log, newline included.
const maxLogLine = 4 << 20

// LogOptions configures an append-only JSONL log.
type LogOptions struct {
	// MaxBytes: before an append would make the file larger than this, the
	// file is rotated (name → name.1 → name.2 …). 0 means never rotate.
	MaxBytes int64
	// Keep is the number of rotated files kept; older ones are deleted.
	// Values below 1 mean 1. Only used when MaxBytes is set.
	Keep int
	// NoSync skips the fsync after each append. The default (false) is
	// right for the audit log and the journal: a record that Append
	// returned nil for survives a power cut.
	NoSync bool
}

// Log is an append-only file of one JSON value per line.
type Log struct {
	s    *Store
	name string
	opt  LogOptions

	mu     sync.Mutex
	f      *os.File // nil after Close, and after a rotation that could not open the new file
	size   int64
	closed bool
	// torn is the number of bytes without a final newline that were cut
	// off the end of the file when it was opened.
	torn int64
}

// TornTail returns how many bytes were cut off the end of the log when
// OpenLog opened it: a last line without its newline. Zero for a log that
// ended cleanly. A crash in the middle of an append leaves such a tail, and
// so does a last disk block that was lost or came back as zeros; the two
// cannot be told apart, so a caller for whom the difference matters (the
// tree's journal) treats a torn tail as "the newest lines may be missing".
func (l *Log) TornTail() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.torn
}

// OpenLog opens (and if needed creates) the log name, for example
// "logs/audit.jsonl". A last line cut short by a crash is removed: it was
// never acknowledged to anyone. Open one Log per file.
func (s *Store) OpenLog(name string, opt LogOptions) (*Log, error) {
	if err := s.check(name, false); err != nil {
		return nil, err
	}
	if opt.Keep < 1 {
		opt.Keep = 1
	}
	l := &Log{s: s, name: name, opt: opt}
	s.ioMu.RLock()
	defer s.ioMu.RUnlock()
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

// open opens or creates the file. s.ioMu is held.
func (l *Log) open() error {
	s := l.s
	if err := s.mkdirAll(path.Dir(l.name)); err != nil {
		return err
	}
	_, statErr := s.root.Lstat(l.name)
	created := errors.Is(statErr, fs.ErrNotExist)
	if created {
		// Creating a file is a write too.
		if err := s.checkFloor(0); err != nil {
			return err
		}
	}
	f, err := s.root.OpenFile(l.name, os.O_RDWR|os.O_APPEND|os.O_CREATE|oNoFollow, fileMode)
	if err != nil {
		return fmt.Errorf("store: open log %s: %w", l.name, err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return fmt.Errorf("%w: %q is not a regular file", ErrPath, l.name)
	}
	l.f, l.size = f, info.Size()
	if created {
		if err := s.syncDir(path.Dir(l.name)); err != nil {
			_ = f.Close()
			return err
		}
	}
	return l.dropTornTail()
}

// dropTornTail cuts off a final line without its newline.
func (l *Log) dropTornTail() error {
	if l.size == 0 {
		return nil
	}
	n := min(l.size, maxLogLine)
	buf := make([]byte, n)
	if _, err := l.f.ReadAt(buf, l.size-n); err != nil {
		return fmt.Errorf("store: read log %s: %w", l.name, err)
	}
	if buf[n-1] == '\n' {
		return nil
	}
	cut := l.size - n + int64(bytes.LastIndexByte(buf, '\n')+1)
	if err := l.f.Truncate(cut); err != nil {
		return fmt.Errorf("store: repair log %s: %w", l.name, err)
	}
	if err := l.f.Sync(); err != nil {
		return fmt.Errorf("store: repair log %s: %w", l.name, err)
	}
	l.s.mu.Lock()
	l.s.used[folderOf(l.name)] -= l.size - cut
	l.s.mu.Unlock()
	l.torn += l.size - cut
	l.size = cut
	return nil
}

// Append writes v as one line. It is refused, with nothing written, when the
// disk is below the floor, the folder's cap or the quota is reached, or the
// record is larger than 4 MiB.
func (l *Log) Append(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("store: encode record for %s: %w", l.name, err)
	}
	line = append(line, '\n')
	if len(line) > maxLogLine {
		return fmt.Errorf("%w: a record of %d bytes for %s", ErrTooLarge, len(line), l.name)
	}
	grow := int64(len(line))

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return ErrClosed
	}
	s, folder := l.s, folderOf(l.name)
	s.ioMu.RLock()
	defer s.ioMu.RUnlock()
	// Checked before anything else, so a full disk does not set off a
	// rotation.
	if err := s.checkFloor(grow); err != nil {
		return err
	}
	if l.f == nil {
		// An earlier rotation got as far as moving the old file away.
		if err := l.open(); err != nil {
			return err
		}
	}
	if l.opt.MaxBytes > 0 && l.size > 0 && l.size+grow > l.opt.MaxBytes {
		if err := l.rotate(); err != nil {
			return err
		}
	}
	booked, err := s.reserve(folder, grow)
	if err != nil {
		return err
	}
	n, err := l.f.Write(line)
	if err == nil && !l.opt.NoSync {
		err = l.f.Sync()
	}
	if err != nil {
		// Take a partial record back out, so the file stays line-clean.
		if n > 0 {
			_ = l.f.Truncate(l.size)
		}
		s.unreserve(folder, booked)
		return fmt.Errorf("store: append to %s: %w", l.name, err)
	}
	s.mu.Lock()
	s.reserved[folder] -= booked
	s.used[folder] += grow
	s.mu.Unlock()
	l.size += grow
	return nil
}

func rotated(name string, i int) string { return name + "." + strconv.Itoa(i) }

// rotatedNumbers returns the numbers N for which a rotated file name.N
// exists, in ascending order. They are found by listing the folder, so a gap
// in the row (a rotation that was interrupted between two renames) hides
// nothing.
func (s *Store) rotatedNumbers(name string) ([]int, error) {
	dir, base := path.Dir(name), path.Base(name)+"."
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
	var out []int
	for _, e := range entries {
		num, ok := strings.CutPrefix(e.Name(), base)
		if !ok || num == "" || len(num) > 6 || num[0] == '0' {
			continue
		}
		n, err := strconv.Atoi(num)
		if err != nil || n < 1 || strconv.Itoa(n) != num {
			continue
		}
		out = append(out, n)
	}
	sort.Ints(out)
	return out, nil
}

// rotate closes the current file as name.1 and starts a new one. The older
// files move up by one, name.1 to name.2 and so on, but only as far as the
// first free number: a gap left by an interrupted rotation is filled instead
// of being pushed along. When there is no free number up to Keep, the oldest
// file is dropped. Files numbered above Keep (Keep was lowered) are dropped
// too. l.mu and s.ioMu are held.
func (l *Log) rotate() error {
	s := l.s
	if err := l.f.Close(); err != nil {
		return fmt.Errorf("store: rotate %s: %w", l.name, err)
	}
	l.f = nil
	numbers, err := s.rotatedNumbers(l.name)
	if err != nil {
		return err
	}
	have := map[int]bool{}
	for _, n := range numbers {
		if n > l.opt.Keep {
			if err := s.remove(rotated(l.name, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		have[n] = true
	}
	free := 1
	for free <= l.opt.Keep && have[free] {
		free++
	}
	if free > l.opt.Keep {
		if err := s.remove(rotated(l.name, l.opt.Keep)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		free = l.opt.Keep
	}
	for i := free - 1; i >= 1; i-- {
		if err := s.rename(rotated(l.name, i), rotated(l.name, i+1)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := s.rename(l.name, rotated(l.name, 1)); err != nil {
		return err
	}
	return l.open()
}

// Size returns the size of the current (not rotated) file.
func (l *Log) Size() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.size
}

// Close closes the file. Later appends return ErrClosed.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// LogError is returned by ReadLog when one of the files of a log cannot be
// read: an I/O error, something that is not a regular file, or a line longer
// than 4 MiB. File is the path of that file inside the data folder. An error
// returned by the callback is passed on as it is, not as a LogError.
type LogError struct {
	File string
	Err  error
}

func (e *LogError) Error() string { return e.Err.Error() }
func (e *LogError) Unwrap() error { return e.Err }

// ReadLog calls fn for every complete line of the log name, oldest first:
// the rotated files from the highest number down, then the current file.
// Every rotated file that exists is read, whether or not the numbers below
// it exist. The slice is only valid during the call. A final line without
// newline (an append in progress, or cut short by a crash) is skipped. A log
// that does not exist reads as empty.
//
// A file that cannot be read gives a *LogError naming it.
func (s *Store) ReadLog(name string, fn func(line []byte) error) error {
	if err := s.check(name, false); err != nil {
		return err
	}
	numbers, err := s.rotatedNumbers(name)
	if err != nil {
		return err
	}
	files := make([]string, 0, len(numbers)+1)
	for i := len(numbers) - 1; i >= 0; i-- {
		files = append(files, rotated(name, numbers[i]))
	}
	files = append(files, name)
	for _, file := range files {
		f, err := s.OpenFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return &LogError{File: file, Err: err}
		}
		var cbErr error
		err = readLines(f, file, func(line []byte) error {
			cbErr = fn(line)
			return cbErr
		})
		_ = f.Close()
		if err != nil {
			if cbErr != nil {
				return cbErr
			}
			return &LogError{File: file, Err: err}
		}
	}
	return nil
}

func readLines(r io.Reader, name string, fn func(line []byte) error) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var long []byte
	for {
		chunk, err := br.ReadSlice('\n')
		switch {
		case err == nil:
			line := chunk
			if long != nil {
				line = append(long, chunk...)
				long = nil
			}
			if err := fn(line[:len(line)-1]); err != nil {
				return err
			}
		case errors.Is(err, bufio.ErrBufferFull):
			long = append(long, chunk...)
			if len(long) > maxLogLine {
				return fmt.Errorf("%w: a line of %s is longer than %d bytes", ErrCorrupt, name, maxLogLine)
			}
		case errors.Is(err, io.EOF):
			return nil // whatever is left has no newline: not a complete record
		default:
			return fmt.Errorf("store: read log %s: %w", name, err)
		}
	}
}
