package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"familytree/internal/auth"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// ErrBusy: another bundle is being written.
var ErrBusy = errors.New("backup: a bundle is being written already")

// Options configures the service.
type Options struct {
	Store *store.Store
	// Tree and Auth are the running server's services. The bundle takes
	// their files while both are held (tree.Service.Hold, auth.Service.Hold).
	Tree *tree.Service
	Auth *auth.Service
	// Version is the application's version, written into the manifest.
	Version string
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// Service writes backup bundles of a running server and keeps the record
// of the host's backup runs. Its methods are safe for concurrent use.
type Service struct {
	st      *store.Store
	tree    *tree.Service
	auth    *auth.Service
	version string
	now     func() time.Time
	log     *slog.Logger

	// busy lets one bundle be written at a time.
	busy chan struct{}

	mu         sync.Mutex
	file       statusFile
	unreadable bool
	bundle     *Bundle
}

// Open reads the record of earlier backup runs. It does not fail because of
// what it finds (see Status.Unreadable).
func Open(o Options) (*Service, error) {
	if o.Store == nil || o.Tree == nil || o.Auth == nil {
		return nil, errors.New("backup: the store, the tree and the accounts are all needed")
	}
	s := &Service{st: o.Store, tree: o.Tree, auth: o.Auth, version: o.Version, now: o.Now, log: o.Logger, busy: make(chan struct{}, 1)}
	if s.now == nil {
		s.now = time.Now
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.version == "" {
		s.version = "dev"
	}
	s.loadStatus()
	s.startClock()
	return s, nil
}

func (s *Service) clock() time.Time { return s.now().UTC() }

// pinned is one file of the bundle, opened while the services were held.
// The file is read only up to size: the logs grow by appending, and
// everything else is replaced by renaming, so the open file keeps the
// content of that moment whatever happens to the name afterwards.
type pinned struct {
	path string
	f    *os.File
	size int64
}

// Prepared is a bundle whose content is fixed: the files are open and the
// manifest's facts are taken. Write writes it; Close lets it go unwritten.
type Prepared struct {
	s         *Service
	created   time.Time
	files     []pinned
	treeInfo  TreeInfo
	accounts  AccountsInfo
	media     []Media
	missing   []string
	snapMedia []Media
	done      bool
}

// Prepare fixes the content of a bundle: under the locks of the tree and of
// the accounts (in that order) it opens every file that goes into it and
// looks up the photos the tree and its kept snapshots refer to. Nothing is read yet, and the locks
// are held only for that long. A tree that needs an administrator is backed
// up all the same; the manifest says so.
//
// Only one bundle at a time: a second Prepare before the first is written
// or closed is ErrBusy.
func (s *Service) Prepare() (*Prepared, error) {
	select {
	case s.busy <- struct{}{}:
	default:
		return nil, ErrBusy
	}
	p := &Prepared{s: s}
	err := s.tree.Hold(func(h tree.Held) error {
		return s.auth.Hold(func(a auth.HeldAuth) error {
			p.created = s.clock().Truncate(time.Second)
			p.treeInfo = TreeInfo{
				Rev: h.Rev, State: string(h.State), NeedsAdmin: h.State == tree.StateNeedsAdmin,
				File: h.Hash != "", SHA256: h.Hash, People: h.People, Families: h.Families, Problems: h.Problems,
			}
			p.accounts = AccountsInfo{Accounts: a.Accounts, Unavailable: a.Unavailable, Unsaved: a.Unsaved}
			// Noted before the files are opened, so that the bundle holds
			// the record as it stays: the next bundle of the same data is
			// the same.
			s.mu.Lock()
			s.expectLocked(p.created)
			s.mu.Unlock()
			if err := p.pinFiles(); err != nil {
				return err
			}
			if err := p.lookUpMedia(h.Media); err != nil {
				return err
			}
			return p.lookUpSnapshotMedia(h.SnapshotMedia)
		})
	})
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

// pinFiles opens the files of the bundle. The services are held.
func (p *Prepared) pinFiles() error {
	st := p.s.st
	var paths []string
	if _, err := st.Stat(tree.TreeFile); err == nil {
		paths = append(paths, tree.TreeFile)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("backup: %w", err)
	}
	for _, dir := range []string{store.DirState, store.DirJournal, store.DirSnapshots, store.DirLogs} {
		entries, err := st.List(dir)
		if err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		for _, e := range entries {
			path := dir + "/" + e.Name
			if e.IsDir || !ValidPath(path) {
				// logs/ holds more than the audit logs; folders and odd
				// names are nothing this application writes there.
				continue
			}
			paths = append(paths, path)
		}
	}
	sortFiles(paths)
	for _, path := range paths {
		f, err := st.OpenFile(path)
		if err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return fmt.Errorf("backup: %s: %w", path, err)
		}
		p.files = append(p.files, pinned{path: path, f: f, size: info.Size()})
	}
	if p.treeInfo.File != (len(p.files) > 0 && p.files[0].path == tree.TreeFile) {
		return errors.New("backup: tree.ged and the tree service disagree about whether there is a tree")
	}
	return nil
}

// lookUpMedia finds the size of every photo the tree refers to, in media/
// or (on its way back from there) trash/. The services are held, so no
// photo moves meanwhile.
func (p *Prepared) lookUpMedia(ids []string) error {
	for _, id := range ids {
		size, found, err := p.photoSize(id)
		switch {
		case err != nil:
			return err
		case !found:
			p.missing = append(p.missing, id)
		default:
			p.media = append(p.media, Media{ID: id, Size: size})
		}
	}
	return nil
}

// lookUpSnapshotMedia finds the photos the bundled snapshots mention that
// the tree does not refer to (removed since): they are in trash/ (or still
// in media/), and a restore of such a snapshot needs them. Those found in
// neither were gone already; a restore of that snapshot cannot have them.
func (p *Prepared) lookUpSnapshotMedia(ids []string) error {
	for _, id := range ids {
		size, found, err := p.photoSize(id)
		switch {
		case err != nil:
			return err
		case found:
			p.snapMedia = append(p.snapMedia, Media{ID: id, Size: size})
		}
	}
	return nil
}

// photoSize looks a photo up in media/, then in trash/.
func (p *Prepared) photoSize(id string) (int64, bool, error) {
	for _, dir := range []string{store.DirMedia, store.DirTrash} {
		e, err := p.s.st.Stat(dir + "/" + id + ".jpg")
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return 0, false, fmt.Errorf("backup: %w", err)
		}
		return e.Size, true, nil
	}
	return 0, false, nil
}

// Close releases the files of a bundle that was not written (Write does
// it itself). It may be called more than once.
func (p *Prepared) Close() {
	if p.done {
		return
	}
	p.done = true
	for _, f := range p.files {
		_ = f.f.Close()
	}
	<-p.s.busy
}

// TreeRev is the revision of the tree in the bundle.
func (p *Prepared) TreeRev() int64 { return p.treeInfo.Rev }

// Write writes the bundle to w: a gzip-compressed tar archive with the
// folder entries journal/, logs/, snapshots/ and state/, then tree.ged,
// state/, journal/, snapshots/ and logs/audit* (each folder by name), then
// MANIFEST.json. Every entry has mode 0600 (folders 0700), owner 65532 and
// the bundle's time, so the same data at the same moment gives the same
// bytes. An error leaves w with an incomplete bundle that Verify refuses
// (the manifest is the last entry); the caller must not report success.
func (p *Prepared) Write(w io.Writer) (Manifest, error) {
	defer p.Close()
	if p.done {
		return Manifest{}, errors.New("backup: the bundle was closed")
	}
	m := Manifest{
		Format: Format, App: p.s.version, Created: p.created,
		Tree: p.treeInfo, Accounts: p.accounts,
		Media: p.media, MediaMissing: p.missing, SnapshotMedia: p.snapMedia,
	}
	if m.Media == nil {
		m.Media = []Media{}
	}
	m.Files = []File{}

	zw, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
	if err != nil {
		return m, err
	}
	tw := tar.NewWriter(zw)
	header := func(name string, size int64, dir bool) *tar.Header {
		h := &tar.Header{
			Name: name, Size: size, Mode: 0o600, ModTime: p.created,
			Uid: fileOwner, Gid: fileOwner, Typeflag: tar.TypeReg,
		}
		if dir {
			h.Mode, h.Typeflag, h.Size = 0o700, tar.TypeDir, 0
		}
		return h
	}
	for _, d := range dirEntries() {
		if err := tw.WriteHeader(header(d, 0, true)); err != nil {
			return m, fmt.Errorf("backup: %w", err)
		}
	}
	var treeGed []byte
	for _, pf := range p.files {
		if err := tw.WriteHeader(header(pf.path, pf.size, false)); err != nil {
			return m, fmt.Errorf("backup: %w", err)
		}
		h := sha256.New()
		var r io.Reader = io.NewSectionReader(pf.f, 0, pf.size)
		var keep bytes.Buffer
		if pf.path == tree.TreeFile {
			// Kept for the canonical hash; tree.ged is at most a few MB.
			r = io.TeeReader(r, &keep)
		}
		n, err := io.Copy(tw, io.TeeReader(r, h))
		if err == nil && n != pf.size {
			err = fmt.Errorf("%s became shorter while it was read (%d of %d bytes)", pf.path, n, pf.size)
		}
		if err != nil {
			return m, fmt.Errorf("backup: %w", err)
		}
		sum := hex.EncodeToString(h.Sum(nil))
		if pf.path == tree.TreeFile {
			treeGed = keep.Bytes()
			if sum != p.treeInfo.SHA256 {
				return m, errors.New("backup: tree.ged is not the file the tree service holds")
			}
		}
		m.Files = append(m.Files, File{Path: pf.path, Size: pf.size, SHA256: sum})
	}
	if c, err := CanonicalHash(treeGed); err == nil {
		m.Tree.Canonical = c
	}
	m.Counts = m.count()
	raw, err := json.MarshalIndent(&m, "", "  ")
	if err != nil {
		return m, fmt.Errorf("backup: %w", err)
	}
	raw = append(raw, '\n')
	if err := tw.WriteHeader(header(ManifestFile, int64(len(raw)), false)); err != nil {
		return m, fmt.Errorf("backup: %w", err)
	}
	if _, err := tw.Write(raw); err != nil {
		return m, fmt.Errorf("backup: %w", err)
	}
	if err := tw.Close(); err != nil {
		return m, fmt.Errorf("backup: %w", err)
	}
	if err := zw.Close(); err != nil {
		return m, fmt.Errorf("backup: %w", err)
	}
	p.s.mu.Lock()
	p.s.bundle = &Bundle{Time: p.created, Rev: m.Tree.Rev, Files: m.Counts.Files, Bytes: m.Counts.Bytes, State: m.Tree.State}
	p.s.mu.Unlock()
	p.s.log.Info("backup: bundle written", "rev", m.Tree.Rev, "state", m.Tree.State, "files", m.Counts.Files,
		"bytes", m.Counts.Bytes, "media", m.Counts.Media, "media_missing", m.Counts.MediaMissing)
	return m, nil
}
