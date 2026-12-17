package backup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// Format names the layout of a bundle. A reader refuses any other.
const Format = "familytree-backup/1"

// ManifestFile is the last entry of every bundle.
const ManifestFile = "MANIFEST.json"

// maxManifest bounds what Verify reads of MANIFEST.json (a media entry is
// about a hundred bytes; the quota holds far fewer than 300,000 photos).
const maxManifest = 32 << 20

// fileOwner is the user and group the entries of a bundle belong to: the
// server's user in the container, so that root unpacking a bundle with
// "tar --same-owner" gives files the server can read.
const fileOwner = 65532

// bundleDirs are the folder entries at the start of every bundle, in this
// order, whether or not they hold anything.
var bundleDirs = []string{store.DirJournal, store.DirLogs, store.DirSnapshots, store.DirState}

// Manifest describes a bundle. It is the bundle's last entry.
type Manifest struct {
	Format string `json:"format"`
	// App is the version of the application that wrote the bundle.
	App string `json:"app"`
	// Created is when the bundle was taken, in UTC, to the second.
	Created  time.Time    `json:"created"`
	Tree     TreeInfo     `json:"tree"`
	Accounts AccountsInfo `json:"accounts"`
	Counts   Counts       `json:"counts"`
	// Files are the entries of the bundle in their order, MANIFEST.json and
	// the folder entries left out.
	Files []File `json:"files"`
	// Media are the photos the tree refers to that were in media/ when the
	// bundle was taken, by id (the SHA-256 of the file), sorted. They are
	// not in the bundle: media/ is copied beside it.
	Media []Media `json:"media"`
	// MediaMissing are photos the tree refers to that were not in media/
	// (an imported GEDCOM file can name photos it did not bring). A restore
	// cannot have them either.
	MediaMissing []string `json:"mediaMissing,omitempty"`
	// SnapshotMedia are the photos the bundled snapshots mention that the
	// tree does not refer to any more (removed since), sorted by id. They
	// were in trash/ (or still in media/) when the bundle was taken; the
	// host copies trash/ too, and a restore of such a snapshot needs them.
	SnapshotMedia []Media `json:"snapshotMedia,omitempty"`
}

// TreeInfo is the tree at the moment of the bundle.
type TreeInfo struct {
	Rev int64 `json:"rev"`
	// State is "empty", "ready" or "needs-admin"; NeedsAdmin says the last
	// in plain words: the tree was read-only, waiting for an administrator,
	// and a restore of this bundle is read-only too until it is repaired.
	State      string `json:"state"`
	NeedsAdmin bool   `json:"needsAdmin,omitempty"`
	// File: tree.ged exists (a new site has none). SHA256 is its hash.
	File   bool   `json:"file"`
	SHA256 string `json:"sha256,omitempty"`
	// Canonical is the SHA-256 of the tree's canonical dump
	// (tree.Tree.CanonicalDump), which does not depend on xref numbers or
	// record order: two instances with the same family have the same one.
	// Empty when tree.ged cannot be read strictly.
	Canonical string `json:"canonicalSha256,omitempty"`
	People    int    `json:"people"`
	Families  int    `json:"families"`
	// Problems is the number of validation errors.
	Problems int `json:"problems,omitempty"`
}

// AccountsInfo is the account data at the moment of the bundle.
type AccountsInfo struct {
	Accounts int `json:"accounts"`
	// Unavailable: the server could not read its account data at start;
	// the bundle holds the files as they are on disk.
	Unavailable bool `json:"unavailable,omitempty"`
	// Unsaved: something was in effect in the server's memory that was not
	// on disk yet (a full disk); the bundle holds what is on disk.
	Unsaved bool `json:"unsaved,omitempty"`
}

// Counts sums up the bundle.
type Counts struct {
	Files        int   `json:"files"`
	Bytes        int64 `json:"bytes"`
	State        int   `json:"state"`
	Journal      int   `json:"journal"`
	Snapshots    int   `json:"snapshots"`
	Audit        int   `json:"audit"`
	Media        int   `json:"media"`
	MediaBytes   int64 `json:"mediaBytes"`
	MediaMissing int   `json:"mediaMissing,omitempty"`
	// SnapshotMedia is len(Manifest.SnapshotMedia).
	SnapshotMedia int `json:"snapshotMedia,omitempty"`
}

// File is one file of the bundle.
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Media is one photo the tree refers to.
type Media struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
}

// count recomputes Counts from the lists.
func (m *Manifest) count() Counts {
	c := Counts{Files: len(m.Files), Media: len(m.Media), MediaMissing: len(m.MediaMissing), SnapshotMedia: len(m.SnapshotMedia)}
	for _, f := range m.Files {
		c.Bytes += f.Size
		switch area(f.Path) {
		case store.DirState:
			c.State++
		case store.DirJournal:
			c.Journal++
		case store.DirSnapshots:
			c.Snapshots++
		case store.DirLogs:
			c.Audit++
		}
	}
	for _, md := range m.Media {
		c.MediaBytes += md.Size
	}
	return c
}

// area returns the folder a bundle path is in, "" for tree.ged.
func area(p string) string {
	if i := strings.IndexByte(p, '/'); i > 0 {
		return p[:i]
	}
	return ""
}

// validName reports whether a file name inside a folder of the bundle is
// one the store could have written: letters, digits, '.', '_', '-', not
// hidden.
func validName(name string) bool {
	if name == "" || len(name) > 200 || name[0] == '.' {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return name != ".." && !strings.Contains(name, "..")
}

// ValidPath reports whether p may be a file of a bundle: tree.ged, a file
// directly in state/, journal/ or snapshots/, or an audit log in logs/.
func ValidPath(p string) bool {
	if p == tree.TreeFile {
		return true
	}
	dir, name, ok := strings.Cut(p, "/")
	if !ok || !validName(name) {
		return false
	}
	switch dir {
	case store.DirState, store.DirJournal, store.DirSnapshots:
		return true
	case store.DirLogs:
		return strings.HasPrefix(name, "audit")
	}
	return false
}

// order is the position of a path's area in a bundle.
func order(p string) int {
	switch area(p) {
	case "":
		return 0
	case store.DirState:
		return 1
	case store.DirJournal:
		return 2
	case store.DirSnapshots:
		return 3
	}
	return 4
}

// sortFiles puts bundle paths in bundle order: tree.ged, state/, journal/,
// snapshots/, logs/, each folder by name.
func sortFiles(paths []string) {
	sort.Slice(paths, func(i, j int) bool {
		oi, oj := order(paths[i]), order(paths[j])
		if oi != oj {
			return oi < oj
		}
		return paths[i] < paths[j]
	})
}

// CanonicalHash returns the SHA-256 of the canonical dump of a tree.ged
// (tree.Tree.CanonicalDump), hex-encoded; nil raw is the empty tree of a
// new site. It is "" with an error when the file cannot be read strictly.
func CanonicalHash(raw []byte) (string, error) {
	c, _, _, err := treeFacts(raw)
	return c, err
}

// treeFacts reads a tree.ged strictly (nil: the empty tree) and returns its
// canonical hash and size.
func treeFacts(raw []byte) (canonical string, people, families int, err error) {
	t := tree.New(tree.Options{})
	if raw != nil {
		doc, err := gedcom.Parse(raw)
		if err != nil {
			return "", 0, 0, err
		}
		t = tree.Load(doc, tree.Options{})
	}
	sum := sha256.Sum256(t.CanonicalDump())
	people, families = t.Size()
	return hex.EncodeToString(sum[:]), people, families, nil
}

// VerifyError lists everything in which a bundle or a restored folder
// differs from its manifest.
type VerifyError struct {
	Problems []string
}

func (e *VerifyError) Error() string {
	if len(e.Problems) == 1 {
		return "backup: " + e.Problems[0]
	}
	return fmt.Sprintf("backup: %d problems: %s", len(e.Problems), strings.Join(e.Problems, "; "))
}

// problems collects what is wrong; it stops listing after a few dozen.
type problems struct {
	list []string
	more int
}

func (p *problems) add(format string, args ...any) {
	if len(p.list) >= 40 {
		p.more++
		return
	}
	p.list = append(p.list, fmt.Sprintf(format, args...))
}

func (p *problems) err() error {
	if len(p.list) == 0 {
		return nil
	}
	list := p.list
	if p.more > 0 {
		list = append(list, fmt.Sprintf("and %d more", p.more))
	}
	return &VerifyError{Problems: list}
}

// checkManifest checks the manifest on its own: format, paths, ids and
// counts. It does not look at any file.
func checkManifest(m *Manifest, p *problems) {
	if m.Format != Format {
		p.add("the manifest is of format %q, not %q", m.Format, Format)
		return
	}
	seen := map[string]bool{}
	var paths []string
	for _, f := range m.Files {
		switch {
		case !ValidPath(f.Path):
			p.add("the manifest lists a file that a bundle cannot hold: %q", f.Path)
		case seen[f.Path]:
			p.add("the manifest lists %s twice", f.Path)
		case f.Size < 0 || len(f.SHA256) != 64:
			p.add("the manifest's entry for %s is incomplete", f.Path)
		}
		seen[f.Path] = true
		paths = append(paths, f.Path)
	}
	sorted := append([]string(nil), paths...)
	sortFiles(sorted)
	for i := range sorted {
		if sorted[i] != paths[i] {
			p.add("the manifest's files are not in bundle order")
			break
		}
	}
	if m.Tree.File != seen[tree.TreeFile] {
		p.add("the manifest says tree.ged is %v but lists it %v", m.Tree.File, seen[tree.TreeFile])
	}
	last := ""
	for _, md := range m.Media {
		if !tree.ValidMediaID(md.ID) || md.Size < 0 || md.ID <= last {
			p.add("the manifest's photo list is not a sorted list of media ids with sizes")
			break
		}
		last = md.ID
	}
	last = ""
	for _, md := range m.SnapshotMedia {
		if !tree.ValidMediaID(md.ID) || md.Size < 0 || md.ID <= last {
			p.add("the manifest's list of the snapshots' photos is not a sorted list of media ids with sizes")
			break
		}
		last = md.ID
	}
	for _, id := range m.MediaMissing {
		if !tree.ValidMediaID(id) {
			p.add("the manifest's list of missing photos holds something that is not a media id")
			break
		}
	}
	if m.Counts != m.count() {
		p.add("the manifest's counts do not match its lists")
	}
}

// Verify reads a whole bundle from r and checks it against its manifest:
// every file listed is there, in order, with its size and SHA-256; nothing
// else is there; MANIFEST.json is the last entry; the gzip stream is
// complete and nothing follows it. It reads r to its end, so a caller that
// copies the stream elsewhere (io.TeeReader) has copied all of it when
// Verify returns. A bundle that does not pass returns a *VerifyError (or the
// read error); a truncated one never passes, because its manifest is last.
func Verify(r io.Reader) (Manifest, error) {
	var m Manifest
	br := bufio.NewReader(r)
	zr, err := gzip.NewReader(br)
	if err != nil {
		return m, fmt.Errorf("backup: not a gzip stream: %w", err)
	}
	zr.Multistream(false)
	tr := tar.NewReader(zr)

	type seenFile struct {
		path string
		size int64
		sum  string
	}
	var files []seenFile
	var dirs []string
	names := map[string]bool{}
	var manifest, treeGed []byte
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return m, fmt.Errorf("backup: reading the bundle: %w", err)
		}
		if manifest != nil {
			return m, &VerifyError{Problems: []string{fmt.Sprintf("%s is not the last entry (%q follows it)", ManifestFile, hdr.Name)}}
		}
		if names[hdr.Name] {
			return m, &VerifyError{Problems: []string{fmt.Sprintf("%q is in the bundle twice", hdr.Name)}}
		}
		names[hdr.Name] = true
		switch {
		case hdr.Typeflag == tar.TypeDir:
			dirs = append(dirs, hdr.Name)
		case hdr.Typeflag != tar.TypeReg:
			return m, &VerifyError{Problems: []string{fmt.Sprintf("%q is not a regular file", hdr.Name)}}
		case hdr.Name == ManifestFile:
			if hdr.Size > maxManifest {
				return m, &VerifyError{Problems: []string{ManifestFile + " is too large"}}
			}
			if manifest, err = io.ReadAll(tr); err != nil {
				return m, fmt.Errorf("backup: reading the bundle: %w", err)
			}
			if manifest == nil {
				manifest = []byte{}
			}
		case !ValidPath(hdr.Name):
			return m, &VerifyError{Problems: []string{fmt.Sprintf("%q is not a file a bundle holds", hdr.Name)}}
		default:
			h := sha256.New()
			var w io.Writer = h
			var keep bytes.Buffer
			if hdr.Name == tree.TreeFile {
				// Kept to compare the tree with the manifest's facts.
				w = io.MultiWriter(h, &keep)
			}
			n, err := io.Copy(w, tr)
			if err != nil {
				return m, fmt.Errorf("backup: reading %s from the bundle: %w", hdr.Name, err)
			}
			if hdr.Name == tree.TreeFile {
				treeGed = keep.Bytes()
			}
			files = append(files, seenFile{hdr.Name, n, hex.EncodeToString(h.Sum(nil))})
		}
	}
	// The rest of the gzip member (its checksum), and nothing after it.
	if _, err := io.Copy(io.Discard, zr); err != nil {
		return m, fmt.Errorf("backup: reading the bundle: %w", err)
	}
	if err := zr.Close(); err != nil {
		return m, fmt.Errorf("backup: reading the bundle: %w", err)
	}
	if n, err := io.Copy(io.Discard, br); err != nil {
		return m, fmt.Errorf("backup: reading the bundle: %w", err)
	} else if n > 0 {
		return m, &VerifyError{Problems: []string{fmt.Sprintf("%d bytes follow the end of the bundle", n)}}
	}
	if manifest == nil {
		return m, &VerifyError{Problems: []string{"the bundle has no " + ManifestFile + " (it is cut short, or not a bundle)"}}
	}
	dec := json.NewDecoder(bytes.NewReader(manifest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, &VerifyError{Problems: []string{ManifestFile + " cannot be read: " + err.Error()}}
	}

	var p problems
	checkManifest(&m, &p)
	if strings.Join(dirs, ",") != strings.Join(dirEntries(), ",") {
		p.add("the bundle's folder entries are %v, not %v", dirs, dirEntries())
	}
	listed := map[string]File{}
	for _, f := range m.Files {
		listed[f.Path] = f
	}
	for i, f := range files {
		want, ok := listed[f.path]
		switch {
		case !ok:
			p.add("%s is in the bundle but not in the manifest", f.path)
			continue
		case f.size != want.Size:
			p.add("%s has %d bytes, the manifest says %d", f.path, f.size, want.Size)
		case f.sum != want.SHA256:
			p.add("%s does not have the SHA-256 the manifest gives", f.path)
		case i >= len(m.Files) || m.Files[i].Path != f.path:
			p.add("%s is not where the manifest puts it", f.path)
		}
		delete(listed, f.path)
		if f.path == tree.TreeFile && f.sum != m.Tree.SHA256 {
			p.add("tree.ged does not have the SHA-256 the manifest gives for the tree")
		}
	}
	for _, f := range m.Files {
		if _, ok := listed[f.Path]; ok {
			p.add("%s is in the manifest but not in the bundle", f.Path)
		}
	}
	// The tree is what the manifest says it is. (A tree.ged that cannot be
	// read strictly, of a tree that needs an administrator, has no
	// canonical hash in the manifest.)
	if m.Tree.Canonical != "" && (treeGed != nil) == m.Tree.File {
		c, people, families, err := treeFacts(treeGed)
		switch {
		case err != nil:
			p.add("tree.ged cannot be read: %v", err)
		case c != m.Tree.Canonical:
			p.add("the tree's canonical dump does not have the hash the manifest gives")
		case people != m.Tree.People || families != m.Tree.Families:
			p.add("tree.ged has %d people and %d families, the manifest says %d and %d", people, families, m.Tree.People, m.Tree.Families)
		}
	}
	return m, p.err()
}

// dirEntries are the names of the folder entries of a bundle.
func dirEntries() []string {
	out := make([]string, len(bundleDirs))
	for i, d := range bundleDirs {
		out[i] = d + "/"
	}
	return out
}
