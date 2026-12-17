package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"sync"
	"time"

	"familytree/internal/store"
)

// Options configures a Library.
type Options struct {
	Child ChildOptions
	// Budget is the most memory decoding one upload may take
	// (0: DefaultBudget, 200 MiB).
	Budget int64
	// Logger: nil means slog.Default().
	Logger *slog.Logger
}

// Library is the photo store on top of the data folder: uploads in,
// stored photos and their small versions out. Safe for concurrent use.
type Library struct {
	st     *store.Store
	run    *runner
	budget int64
	log    *slog.Logger

	// small is the one in-process decode of a stored photo (thumbnails,
	// checks of imported photos) allowed at a time.
	small chan struct{}

	mu     sync.Mutex
	flight map[string]*flight // small versions being made, by cache name
}

type flight struct {
	done chan struct{}
	data []byte
	err  error
}

// New returns a Library on an open store.
func New(st *store.Store, opt Options) (*Library, error) {
	log := opt.Logger
	if log == nil {
		log = slog.Default()
	}
	run, err := newRunner(opt.Child, log)
	if err != nil {
		return nil, err
	}
	budget := opt.Budget
	if budget <= 0 {
		budget = DefaultBudget
	}
	return &Library{st: st, run: run, budget: budget, log: log, small: make(chan struct{}, 1), flight: map[string]*flight{}}, nil
}

// ValidID reports whether id has the form of a photo id: the SHA-256 of
// the stored JPEG as 64 lower-case hexadecimal digits.
func ValidID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if c := id[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Where the files are. Names are made from a checked id only.
func mediaName(id string) string { return store.DirMedia + "/" + id + ".jpg" }

var cacheSuffix = map[Variant]string{Thumb: "-320.jpg", Avatar: "-avatar.jpg"}

func cacheName(id string, v Variant) string { return store.DirCache + "/" + id + cacheSuffix[v] }

// Stored is the answer to an upload.
type Stored struct {
	ID            string
	Width, Height int
	Size          int64
	// Existed: the same photo was in media/ already (the same JPEG came
	// out); nothing new was stored.
	Existed bool
}

// Upload runs one upload through the pipeline and stores the result as
// media/<id>.jpg. body is read to its end, at most MaxUpload bytes; rotate
// is the user's clockwise turn (0, 90, 180, 270). Refusals are *Error
// (errors.Is with ErrFormat, ErrTooManyPixels, …); a full disk or quota is
// the store's error (store.IsFull). The photo is not attached to anybody:
// the tree service sweeps it to the trash after its OrphanGrace unless a
// person refers to it by then.
//
// At most one upload is decoded at a time; ChildOptions.Queue more may wait
// (and be read meanwhile). Beyond that Upload answers ErrBusy at once,
// without reading the body.
func (l *Library) Upload(ctx context.Context, body io.Reader, rotate int) (Stored, error) {
	if !ValidRotation(rotate) {
		return Stored{}, refuse(CodeRotation, "", "")
	}
	release, ok := l.run.ticket()
	if !ok {
		return Stored{}, refuse(CodeBusy, "", "")
	}
	defer release()
	data, err := readAtMost(body, MaxUpload)
	if err != nil {
		return Stored{}, err
	}
	// The headers are read here too, so that a refusal needs no child: they
	// are only headers, and the decoders' DecodeConfig reads no further.
	if _, err := inspect(data, l.budget); err != nil {
		return Stored{}, err
	}
	out, err := l.run.run(ctx, data, params{rotate: rotate, side: PhotoSide, quality: PhotoQuality, budget: l.budget})
	data = nil
	if err != nil {
		return Stored{}, err
	}
	w, h, err := checkNormalised(out)
	if err != nil {
		return Stored{}, &Error{Code: CodeFailed, Detail: "the decoder's output did not pass the check", Err: err}
	}
	sum := sha256.Sum256(out)
	id := hex.EncodeToString(sum[:])
	existed := l.Exists(id)
	// Written again also when it exists: the new modification time gives
	// the upload its full grace period before an unattached photo is swept.
	if err := l.st.WriteFile(mediaName(id), out); err != nil && !errors.Is(err, store.ErrNotSynced) {
		return Stored{}, err
	}
	release()
	for _, v := range []Variant{Avatar, Thumb} {
		if _, err := l.smallFile(ctx, id, v); err != nil && ctx.Err() == nil {
			l.log.Warn("media: small version not made after upload", "id", id, "variant", v, "err", err)
		}
	}
	return Stored{ID: id, Width: w, Height: h, Size: int64(len(out)), Existed: existed}, nil
}

// Exclusive waits, as long as ctx allows, until no decode child runs, and
// keeps any from starting until the function it returns is called (once is
// enough; more calls do nothing). The tree service holds it while an import
// turns a file into a tree in memory (tree.ServiceOptions.Exclusive): an
// import near its limits and a decode child near its own each take a large
// part of the container's memory, and together they would not fit. Uploads
// meanwhile wait in the queue as they wait for each other.
func (l *Library) Exclusive(ctx context.Context) (func(), error) {
	select {
	case l.run.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var once sync.Once
	return func() { once.Do(func() { <-l.run.slot }) }, nil
}

// Exists reports whether media/<id>.jpg is there.
func (l *Library) Exists(id string) bool {
	if !ValidID(id) {
		return false
	}
	e, err := l.st.Stat(mediaName(id))
	return err == nil && !e.IsDir
}

// Served is a photo or one of its small versions, opened for an answer
// (http.ServeContent: it seeks; Size and ModTime are for ranges and
// conditional requests). The caller closes it.
type Served struct {
	io.ReadSeeker
	Size    int64
	ModTime time.Time
	closer  io.Closer
}

// Close releases the file, if any.
func (s *Served) Close() error {
	if s.closer != nil {
		return s.closer.Close()
	}
	return nil
}

// Open opens a stored photo (Full) or one of its small versions by id. Only
// ids of the form ValidID are looked up, only in media/ and cache/. A
// small version that is not in the cache is made now (and kept there);
// when the cache cannot take it (full) it is served from memory. A photo
// that is no longer in media/ is ErrNotFound, also when a small version of
// it is still in the cache.
func (l *Library) Open(ctx context.Context, id string, v Variant) (*Served, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	if _, ok := cacheSuffix[v]; !ok && v != Full {
		return nil, fmt.Errorf("media: no such variant %q", v)
	}
	media, err := l.st.Stat(mediaName(id))
	if err != nil || media.IsDir {
		return nil, ErrNotFound
	}
	if v == Full {
		return l.openFile(mediaName(id))
	}
	if s, err := l.openFile(cacheName(id, v)); err == nil {
		return s, nil
	}
	data, err := l.smallFile(ctx, id, v)
	if err != nil {
		return nil, err
	}
	if s, err := l.openFile(cacheName(id, v)); err == nil {
		return s, nil
	}
	return &Served{ReadSeeker: bytes.NewReader(data), Size: int64(len(data)), ModTime: media.ModTime}, nil
}

func (l *Library) openFile(name string) (*Served, error) {
	f, err := l.st.OpenFile(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Served{ReadSeeker: f, Size: info.Size(), ModTime: info.ModTime(), closer: f}, nil
}

// smallFile makes a small version of a stored photo and puts it in the
// cache, unless it is there already. Concurrent requests for the same one
// share the work; one is made at a time.
func (l *Library) smallFile(ctx context.Context, id string, v Variant) ([]byte, error) {
	name := cacheName(id, v)
	if e, err := l.st.Stat(name); err == nil && !e.IsDir {
		return l.st.ReadFile(name)
	}
	l.mu.Lock()
	if f := l.flight[name]; f != nil {
		l.mu.Unlock()
		select {
		case <-f.done:
			return f.data, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f := &flight{done: make(chan struct{})}
	l.flight[name] = f
	l.mu.Unlock()
	f.data, f.err = l.makeSmall(ctx, id, name, v)
	l.mu.Lock()
	delete(l.flight, name)
	l.mu.Unlock()
	close(f.done)
	return f.data, f.err
}

func (l *Library) makeSmall(ctx context.Context, id, name string, v Variant) ([]byte, error) {
	select {
	case l.small <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-l.small }()
	src, err := l.st.ReadFile(mediaName(id))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	out, err := smallVersion(src, v)
	if err != nil {
		return nil, err
	}
	if err := l.st.WriteFile(name, out); err != nil && !errors.Is(err, store.ErrNotSynced) {
		l.log.Warn("media: cannot keep a small version in the cache", "id", id, "variant", v, "err", err)
	}
	return out, nil
}

// CheckImported is the tree service's CheckMedia hook (ServiceOptions):
// it is called for every photo of a ZIP import, after the service has
// checked the name against the SHA-256 of the content.
//
// A photo in an import must be one of this application's own stored JPEGs,
// as an export carries them: checkNormalised proves it has no metadata, is
// baseline and at most PhotoSide a side, and it is then decoded in full
// (inside the server, which that check makes safe: see smallVersion) to
// prove it can be shown. It is verified, never re-encoded: a new encoding
// would change the bytes and with them the id that tree.ged names, and an
// export imported again must keep every photo's id.
func (l *Library) CheckImported(id string, content io.Reader) error {
	if !ValidID(id) {
		return fmt.Errorf("media: %w", ErrNotFound)
	}
	data, err := readAtMost(content, MaxUpload)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != id {
		return &Error{Code: CodeDamaged, Kind: KindJPEG, Detail: "content does not match its id"}
	}
	w, h, err := checkNormalised(data)
	if err != nil {
		return err
	}
	l.small <- struct{}{}
	defer func() { <-l.small }()
	m, err := decodeAccepted(KindJPEG, data)
	if err != nil {
		return err
	}
	if b := m.Bounds(); b.Dx() != w || b.Dy() != h {
		return &Error{Code: CodeDamaged, Kind: KindJPEG, Detail: "decoded size differs from the header"}
	}
	return nil
}

// SweepCache removes the small versions of photos that are no longer in
// media/ (moved to the trash by the tree service, or never attached and
// swept). Call it after tree.Service.Maintain. It returns the ids whose
// cache files were removed. Files in cache/ that are not small versions
// are left alone.
func (l *Library) SweepCache() ([]string, error) {
	entries, err := l.st.List(store.DirCache)
	if err != nil {
		return nil, err
	}
	var removed []string
	var first error
	for _, e := range entries {
		if e.IsDir || len(e.Name) < 64 {
			continue
		}
		id, suffix := e.Name[:64], e.Name[64:]
		known := false
		for _, s := range cacheSuffix {
			known = known || s == suffix
		}
		if !known || !ValidID(id) || l.Exists(id) {
			continue
		}
		if err := l.st.Remove(store.DirCache + "/" + e.Name); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, store.ErrNotSynced) {
			if first == nil {
				first = err
			}
			continue
		}
		if len(removed) == 0 || removed[len(removed)-1] != id {
			removed = append(removed, id)
		}
	}
	return removed, first
}
