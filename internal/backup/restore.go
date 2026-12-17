package backup

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"familytree/internal/gedcom"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// RestoreReport is what RestoreCheck found.
type RestoreReport struct {
	Manifest Manifest
	// Canonical is the SHA-256 of the canonical dump of the folder's
	// tree.ged (of the empty tree when there is none); "" when the file
	// cannot be read strictly.
	Canonical string
	People    int
	Families  int
	// Photos is the number of referenced photos found with the right
	// content; Missing those the manifest already listed as missing.
	Photos  int
	Missing int
	// SnapshotPhotos is the number of photos found that only the bundled
	// snapshots mention (Manifest.SnapshotMedia).
	SnapshotPhotos int
	// Notes are remarks that do not fail the check.
	Notes []string
}

// RestoreCheck checks a folder that holds an unpacked bundle plus the media/
// and trash/ folders copied beside it, without a server and without changing
// anything:
//
//   - MANIFEST.json is there and well-formed;
//   - every file it lists is there, a regular file, with its size and
//     SHA-256, and no other file is in tree.ged, state/, journal/,
//     snapshots/ or logs/audit*;
//   - every photo it lists (those of the tree and those only the snapshots
//     mention) is in media/ or trash/ with its size, and its content has
//     the SHA-256 its name says;
//   - tree.ged reads strictly, validates, is GEDCOM 5.5/5.5.1 and every
//     person has a _UID of their own (what the server needs to start
//     writable), its canonical dump has the hash the manifest gives, and
//     the journal's last line ends at this tree.ged.
//
// The report is returned also when the check fails (err is then a
// *VerifyError or the error that stopped it).
func RestoreCheck(dir string) (RestoreReport, error) {
	var rep RestoreReport
	root, err := os.OpenRoot(dir)
	if err != nil {
		return rep, fmt.Errorf("backup: %w", err)
	}
	defer root.Close()

	raw, err := readRegular(root, ManifestFile, maxManifest)
	if err != nil {
		return rep, fmt.Errorf("backup: %s: %w", ManifestFile, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep.Manifest); err != nil {
		return rep, &VerifyError{Problems: []string{ManifestFile + " cannot be read: " + err.Error()}}
	}
	m := &rep.Manifest
	var p problems
	checkManifest(m, &p)
	if err := p.err(); err != nil {
		return rep, err
	}

	// The files of the bundle, and nothing else in their places.
	listed := map[string]bool{}
	for _, f := range m.Files {
		listed[f.Path] = true
		size, sum, err := hashRegular(root, f.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			p.add("%s is missing", f.Path)
		case err != nil:
			p.add("%s cannot be read: %v", f.Path, err)
		case size != f.Size:
			p.add("%s has %d bytes, the manifest says %d", f.Path, size, f.Size)
		case sum != f.SHA256:
			p.add("%s does not have the SHA-256 the manifest gives", f.Path)
		}
	}
	extra := func(name string) {
		if ValidPath(name) && !listed[name] {
			p.add("%s is not in the manifest", name)
		}
	}
	if _, err := root.Lstat(tree.TreeFile); err == nil {
		extra(tree.TreeFile)
	}
	for _, d := range []string{store.DirState, store.DirJournal, store.DirSnapshots, store.DirLogs} {
		entries, err := fs.ReadDir(root.FS(), d)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			p.add("%s/ cannot be read: %v", d, err)
		}
		for _, e := range entries {
			name := d + "/" + e.Name()
			if d == store.DirLogs && !strings.HasPrefix(e.Name(), "audit") {
				continue
			}
			if !ValidPath(name) || !e.Type().IsRegular() {
				p.add("%s is not a file a restored folder may hold", name)
				continue
			}
			extra(name)
		}
	}

	// The photos: in media/ or trash/ (a photo can move between the two
	// while the host copies them; the server puts each where it belongs
	// at its start).
	photo := func(md Media, what string) bool {
		var name string
		for _, dir := range []string{store.DirMedia, store.DirTrash} {
			name = dir + "/" + md.ID + ".jpg"
			size, sum, err := hashRegular(root, name)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				continue
			case err != nil:
				p.add("%s %s cannot be read: %v", what, name, err)
			case size != md.Size:
				p.add("%s %s has %d bytes, the manifest says %d", what, name, size, md.Size)
			case sum != md.ID:
				p.add("%s %s does not have the content its name promises", what, name)
			default:
				return true
			}
			return false
		}
		p.add("%s %s.jpg is missing (in media/ and in trash/)", what, md.ID)
		return false
	}
	for _, md := range m.Media {
		if photo(md, "photo") {
			rep.Photos++
		}
	}
	for _, md := range m.SnapshotMedia {
		if photo(md, "snapshot photo") {
			rep.SnapshotPhotos++
		}
	}
	rep.Missing = len(m.MediaMissing)
	if rep.Missing > 0 {
		rep.Notes = append(rep.Notes, fmt.Sprintf("%d photos the tree refers to were already missing when the bundle was taken", rep.Missing))
	}

	// The tree.
	var treeGed []byte
	if m.Tree.File {
		treeGed, err = readRegular(root, tree.TreeFile, 256<<20)
		if err != nil {
			p.add("tree.ged cannot be read: %v", err)
			return rep, p.err()
		}
	}
	checkTree(&rep, treeGed, &p)
	checkJournal(root, treeGed, m.Tree.File, &rep, &p)
	if m.Tree.NeedsAdmin {
		rep.Notes = append(rep.Notes, "the tree needed an administrator when the bundle was taken")
	}
	return rep, p.err()
}

// checkTree reads and validates tree.ged (nil: none) the way the server
// does at start, and compares its canonical hash with the manifest's.
func checkTree(rep *RestoreReport, raw []byte, p *problems) {
	m := &rep.Manifest
	t := tree.New(tree.Options{})
	if raw != nil {
		doc, err := gedcom.Parse(raw)
		if err != nil {
			p.add("tree.ged cannot be read strictly: %v", err)
			return
		}
		if v := strings.TrimSpace(doc.Head().ChildText("GEDC", "VERS")); v != "" && v != "5.5" && v != "5.5.1" {
			p.add("tree.ged says it is GEDCOM %q", v)
		}
		t = tree.Load(doc, tree.Options{})
	}
	rep.People, rep.Families = t.Size()
	codes := map[string]int{}
	for _, pr := range t.Problems() {
		if pr.Severity == tree.SeverityError || pr.Code == tree.ProblemMissingUID || pr.Code == tree.ProblemDuplicateUID {
			codes[pr.Code]++
		}
	}
	if len(codes) > 0 {
		p.add("tree.ged does not validate: %v", codes)
	}
	if rep.People != m.Tree.People || rep.Families != m.Tree.Families {
		p.add("tree.ged has %d people and %d families, the manifest says %d and %d", rep.People, rep.Families, m.Tree.People, m.Tree.Families)
	}
	sum := sha256.Sum256(t.CanonicalDump())
	rep.Canonical = hex.EncodeToString(sum[:])
	if m.Tree.Canonical != "" && rep.Canonical != m.Tree.Canonical {
		p.add("the tree's canonical dump does not have the hash the manifest gives")
	}
}

// checkJournal compares the journal's last line with tree.ged: the server
// held both when the bundle was taken, so the last entry (a change, or the
// marker of one that failed) must end at this file.
func checkJournal(root *os.Root, treeGed []byte, haveTree bool, rep *RestoreReport, p *problems) {
	name := store.DirJournal + "/journal.jsonl"
	f, err := openRegular(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		if haveTree {
			rep.Notes = append(rep.Notes, "there is no journal; the server will record the tree as changed outside the application")
		}
		return
	}
	if err != nil {
		p.add("%s cannot be read: %v", name, err)
		return
	}
	defer f.Close()
	var last []byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		if line := bytes.TrimSpace(sc.Bytes()); len(line) > 0 {
			last = append(last[:0], line...)
		}
	}
	if err := sc.Err(); err != nil {
		p.add("%s cannot be read: %v", name, err)
		return
	}
	if last == nil {
		rep.Notes = append(rep.Notes, "the journal is empty")
		return
	}
	var e struct {
		Seq   int64  `json:"seq"`
		Rev   int64  `json:"rev"`
		After string `json:"after"`
	}
	if err := json.Unmarshal(last, &e); err != nil {
		p.add("the last line of %s cannot be read", name)
		return
	}
	want := ""
	if haveTree {
		sum := sha256.Sum256(treeGed)
		want = hex.EncodeToString(sum[:])
	}
	if e.After != want {
		p.add("the journal's last entry (%d) does not end at this tree.ged", e.Seq)
	}
	if e.Rev != rep.Manifest.Tree.Rev {
		p.add("the journal's last entry is at revision %d, the manifest says %d", e.Rev, rep.Manifest.Tree.Rev)
	}
}

// openRegular opens a regular file of the folder; a symbolic link or
// anything else is refused.
func openRegular(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	f, err := root.Open(path.Clean(name))
	if err != nil {
		return nil, err
	}
	if info2, err := f.Stat(); err != nil || !os.SameFile(info, info2) {
		_ = f.Close()
		return nil, fmt.Errorf("%s changed while it was opened", name)
	}
	return f, nil
}

func readRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return raw, nil
}

func hashRegular(root *os.Root, name string) (int64, string, error) {
	f, err := openRegular(root, name)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}
