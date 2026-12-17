package tree

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"familytree/internal/gedcom"
	"familytree/internal/store"
)

// The life of a tree: it starts empty; the first person is added with
// "Start with yourself" or a file is imported; later a file can be imported
// again (replacing the tree), exported, or a snapshot restored.

// Started is the outcome of StartWithYourself.
type Started struct {
	Result
	// Person is the id of the first person, UID their _UID value: the
	// administrator's account is linked to it.
	Person string `json:"person"`
	UID    string `json:"uid"`
}

// StartWithYourself adds the first person to an empty tree and returns
// their _UID, which the caller stores in the administrator's account. It
// refuses with ErrNotEmpty when the tree already has people.
func (s *Service) StartWithYourself(actor string, f Facts) (Started, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writableLocked(); err != nil {
		return Started{}, err
	}
	if len(s.t.people) > 0 {
		return Started{}, ErrNotEmpty
	}
	res, err := s.transactLocked(actor, AnyRev, KindStart, 0, func(t *Tree) (ChangeSet, error) {
		return t.AddPerson(f)
	})
	if err != nil {
		return Started{}, err
	}
	out := Started{Result: res, Person: res.Change.Person}
	if p := s.t.people[out.Person]; p != nil {
		out.UID = p.uid
	}
	return out, nil
}

// --- import ---------------------------------------------------------------------

// Codes of an ImportError. The user interface picks its message by code.
const (
	// ImportMerge: the caller asked to merge the file into the existing
	// tree. Only replacing the tree is supported.
	ImportMerge = "merge-not-supported"
	// ImportGedcom7: the file is GEDCOM 7; only 5.5 and 5.5.1 are read.
	ImportGedcom7 = "gedcom7"
	// ImportNotGedcom: neither a GEDCOM file nor a ZIP export of this
	// application.
	ImportNotGedcom = "not-gedcom"
	// ImportCharset: a character set that is not decoded.
	ImportCharset = "charset"
	// ImportTooLarge: over the size, line, depth or record limits.
	ImportTooLarge = "too-large"
	// ImportSyntax: a line that cannot be read without guessing.
	ImportSyntax = "syntax"
	// ImportZip: a ZIP file that is not an export of this application
	// (other files in it, a photo whose content does not match its name).
	ImportZip = "zip"
	// ImportInvalidTree: the file was read, but its family links cannot be
	// made consistent (somebody is their own ancestor). Problems lists
	// what is wrong.
	ImportInvalidTree = "invalid-tree"
	// ImportStorage: no room to keep the upload or its photos.
	ImportStorage = "storage-full"
	// ImportToken: the confirmation does not belong to a waiting import
	// (unknown, expired, or made by another account).
	ImportToken = "token"
	// ImportBusy: the file could not be read in now, because the photo
	// pipeline kept the memory for itself for too long (see
	// ServiceOptions.Exclusive). Nothing was changed; try again shortly.
	ImportBusy = "busy"
)

// Sentinels for errors.Is. Every *ImportError matches ErrImport.
var (
	ErrImport            = errors.New("tree: import refused")
	ErrMergeNotSupported = errors.New("tree: merging a file into the tree is not supported; an import replaces the tree")
	ErrImportToken       = errors.New("tree: no import is waiting for this confirmation")
)

// ImportError is a refused import. errors.Is works with ErrImport, with
// ErrMergeNotSupported and ErrImportToken for those codes, and with the
// error of the gedcom package that caused it (gedcom.ErrGedcom7, ...).
type ImportError struct {
	Code   string
	Detail string
	// Problems is set for ImportInvalidTree.
	Problems []Problem
	Err      error
}

func (e *ImportError) Error() string {
	msg := "tree: import refused (" + e.Code + ")"
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *ImportError) Unwrap() error { return e.Err }

// Is makes errors.Is work with the sentinels.
func (e *ImportError) Is(target error) bool {
	switch target {
	case ErrImport:
		return true
	case ErrMergeNotSupported:
		return e.Code == ImportMerge
	case ErrImportToken:
		return e.Code == ImportToken
	}
	return false
}

func importErr(code, detail string, err error) *ImportError {
	return &ImportError{Code: code, Detail: detail, Err: err}
}

// gedcomImportError turns an error of gedcom.Import into an ImportError.
func gedcomImportError(err error) *ImportError {
	switch {
	case errors.Is(err, gedcom.ErrGedcom7):
		return importErr(ImportGedcom7, "", err)
	case errors.Is(err, gedcom.ErrNotGedcom):
		return importErr(ImportNotGedcom, "", err)
	case errors.Is(err, gedcom.ErrCharset):
		return importErr(ImportCharset, "", err)
	case errors.Is(err, gedcom.ErrLimit):
		return importErr(ImportTooLarge, "", err)
	}
	return importErr(ImportSyntax, "", err)
}

// ImportOptions are the choices of an import.
type ImportOptions struct {
	// Merge asks to add the file to the existing tree instead of replacing
	// it. That is not supported: AnalyzeImport refuses with ImportMerge.
	Merge bool
	// Size is the length of the file when it is known in advance (an HTTP
	// Content-Length); 0 when not. The upload is then held to it, and only
	// that much room is booked while it is stored instead of the whole
	// limit, so that a small file can be imported where the full limit
	// would not fit. A file longer than it is refused as too large.
	Size int64
	// Context bounds the wait for ServiceOptions.Exclusive (the request's
	// context: a client that went away stops waiting); nil means none
	// besides importWait.
	Context context.Context
}

// How long the work that holds a whole second tree in memory waits for
// ServiceOptions.Exclusive (a photo being decoded) before it answers
// ImportBusy. The analysis of an import may wait longest: it changes
// nothing, and its route has time limits of its own (nginx gives it 180
// seconds, which must cover the wait and the analysis after it). The
// confirmation of an import, a restore and a repair run on routes bounded
// by the server's 60-second write limit (and nginx's 60-second default):
// they wait less, so that the work after the wait still fits and the
// answer, a refusal included, reaches the administrator.
const (
	importWait  = 2 * time.Minute
	replaceWait = 25 * time.Second
)

// exclusive takes ServiceOptions.Exclusive, waiting at most wait (and as
// long as ctx allows), for the memory-heavy part of an import, a restore
// or a repair. The release it returns first gives the memory of the second
// tree back to the operating system (debug.FreeOSMemory): the garbage
// collector would keep it for a while, and the decode child that may start
// next needs it. Call it once the tree no longer in use is no longer
// referenced.
func (s *Service) exclusive(ctx context.Context, wait time.Duration) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	release := func() {}
	if s.opt.Exclusive != nil {
		r, err := s.opt.Exclusive(ctx)
		if err != nil {
			return nil, importErr(ImportBusy, "the photo pipeline is busy", err)
		}
		release = r
	}
	return func() {
		debug.FreeOSMemory()
		release()
	}, nil
}

// ImportRepair is one thing that was (or, before the confirmation, will be)
// changed in the imported file.
type ImportRepair struct {
	// Stage is "file" for the conversion of the text (character set, line
	// ends, damaged lines) and "tree" for the family links and _UIDs.
	Stage  string `json:"stage"`
	Code   string `json:"code"`
	Count  int    `json:"count"`
	Detail string `json:"detail"`
	// Info marks ordinary conversion, as opposed to damage.
	Info bool `json:"info,omitempty"`
}

// ImportPlan is the result of analysing an upload: what the file holds and
// what importing it will do. Nothing has been changed yet; CommitImport
// with Token does it.
type ImportPlan struct {
	Token   string    `json:"token"`
	Expires time.Time `json:"expires"`
	// Format is "gedcom" or "zip" (a ZIP export of this application).
	Format   string `json:"format"`
	FileName string `json:"fileName"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	// Charset is the character set the text was read in: "UTF-8" (also
	// for plain ASCII), "UTF-16LE", "UTF-16BE", "ANSEL", "Windows-1250",
	// "Windows-1252" or "ISO-8859-2".
	Charset string `json:"charset"`
	// Source is what the file's header says about where it comes from.
	Source struct {
		System  string `json:"system"`
		Version string `json:"version"`
		Product string `json:"product"`
		Gedcom  string `json:"gedcom"` // 5.5 or 5.5.1
	} `json:"source"`
	People   int `json:"people"`
	Families int `json:"families"`
	// Other counts the records that are neither people nor families, by
	// tag (SOUR, NOTE, OBJE, REPO, SUBM, ...). They are kept as they are.
	Other map[string]int `json:"other"`
	// Photos: how many the tree refers to by id, how many of those come
	// with the ZIP, are already stored here, or are missing (shown as "no
	// photo"; the references are kept). File paths in an imported GEDCOM
	// are never opened.
	Photos struct {
		Referenced int `json:"referenced"`
		InFile     int `json:"inFile"`
		Stored     int `json:"stored"`
		Missing    int `json:"missing"`
	} `json:"photos"`
	Repairs []ImportRepair `json:"repairs"`
	// Warnings are remarks of the validation that do not stop the import.
	Warnings []Problem `json:"warnings"`
	// Replaces says what the import will replace.
	Replaces struct {
		People   int   `json:"people"`
		Families int   `json:"families"`
		Rev      int64 `json:"rev"`
	} `json:"replaces"`
}

type pendingImport struct {
	token   string
	file    string // in imports/
	actor   string
	name    string // sanitised original file name
	sha     string
	rev     int64
	expires time.Time
}

const pendingPrefix = "pending-"

var keptImportRE = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[A-Za-z0-9-]{1,48}\.ged$`)

func randomToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("tree: no random numbers: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// fileSlug turns the name of an uploaded file into a harmless part of a
// file name: ASCII letters, digits and dashes, at most 40 characters.
func fileSlug(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	var b strings.Builder
	dash := true
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "import"
	}
	return slug
}

// analysis is an upload read, converted, repaired and validated in memory.
type analysis struct {
	format string
	size   int64
	sha    string
	raw    []byte // the GEDCOM text as uploaded (from the ZIP: its tree.ged)
	tree   *Tree
	data   []byte // the new tree.ged
	plan   ImportPlan
	// media are the ids of the photos of a ZIP export that the tree
	// refers to and that are not stored here yet. Their content stays in
	// the archive until CommitImport copies it into media/.
	media []string
}

// AnalyzeImport is step one of an import. It stores the upload (a GEDCOM
// 5.5 or 5.5.1 file in UTF-8, UTF-16, ANSEL, Windows-1250 or Windows-1252,
// or a ZIP export of this application), reads and validates it in memory
// and reports what it found and what had to be repaired. The tree is not
// touched. The plan's token confirms the import with CommitImport; one
// import can wait at a time, and it waits for ImportTTL.
//
// Refusals are *ImportError: GEDCOM 7 (ImportGedcom7), a merge
// (ImportMerge), a file that is not GEDCOM, too large, in an unknown
// character set, or whose family links cannot be made consistent.
func (s *Service) AnalyzeImport(actor, fileName string, r io.Reader, opt ImportOptions) (*ImportPlan, error) {
	if opt.Merge {
		return nil, importErr(ImportMerge, "", ErrMergeNotSupported)
	}
	br := bufio.NewReader(r)
	magic, _ := br.Peek(4)
	isZip := bytes.HasPrefix(magic, []byte("PK\x03\x04")) || bytes.HasPrefix(magic, []byte("PK\x05\x06"))
	limit := int64(s.opt.Limits.MaxBytes)
	if isZip {
		limit = s.opt.MaxZipBytes
	}
	if opt.Size > limit {
		return nil, importErr(ImportTooLarge, fmt.Sprintf("the file is larger than %d bytes", limit), nil)
	}
	if opt.Size > 0 {
		limit = opt.Size
	}

	token := randomToken()
	file := store.DirImports + "/" + pendingPrefix + token[:16] + ".upload"

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrClosed
	}
	s.dropPendingLocked()
	s.makeRoomLocked(limit)
	s.mu.Unlock()

	// The upload is stored without the lock: it can take as long as the
	// network needs, and readers must not wait for it.
	if _, err := s.st.WriteFrom(file, br, limit); err != nil {
		switch {
		case errors.Is(err, store.ErrTooLarge):
			return nil, importErr(ImportTooLarge, fmt.Sprintf("the file is larger than %d bytes", limit), err)
		case store.IsFull(err):
			return nil, importErr(ImportStorage, "", err)
		}
		return nil, fmt.Errorf("tree: store the upload: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = s.st.Remove(file)
		}
	}()

	s.mu.RLock()
	counters := s.mergedCounters()
	rev := s.rev
	people, families := s.t.Size()
	s.mu.RUnlock()

	release, err := s.exclusive(opt.Context, importWait)
	if err != nil {
		return nil, err
	}
	plan, sha, err := s.analyzePlan(file, counters)
	release()
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	s.dropPendingLocked() // an analysis that finished while this one ran
	p := &pendingImport{
		token:   token,
		file:    file,
		actor:   actor,
		name:    fileSlug(fileName),
		sha:     sha,
		rev:     rev,
		expires: s.opt.Now().Add(s.opt.ImportTTL),
	}
	s.pending = p
	keep = true

	plan.Token = token
	plan.Expires = p.expires.UTC()
	plan.FileName = p.name
	plan.Replaces.People, plan.Replaces.Families, plan.Replaces.Rev = people, families, rev
	return plan, nil
}

// analyzePlan is analyze for the administrator's summary: only the plan
// and the upload's hash are kept, the tree is let go.
func (s *Service) analyzePlan(file string, counters Counters) (*ImportPlan, string, error) {
	a, err := s.analyze(file, counters, true)
	if err != nil {
		return nil, "", err
	}
	plan := a.plan
	return &plan, a.sha, nil
}

// analyze reads a stored upload. It changes nothing. forSummary is the
// analysis the administrator sees: the content of the photos of a ZIP is
// read and checked too, and the tree is not kept (a.tree and a.data are
// nil). The confirmation, which reads the same bytes again (the upload's
// SHA-256 is compared), keeps the tree and checks each photo while it
// copies it instead.
//
// Memory: a GEDCOM file within the limits can become a tree of several
// hundred megabytes in memory, so what is not needed any more is let go
// as early as it can be (the uploaded text, the document as imported before
// the converted file is read back), and the caller holds Exclusive.
func (s *Service) analyze(file string, counters Counters, forSummary bool) (*analysis, error) {
	checkPhotos := forSummary
	f, err := s.st.OpenFile(file)
	if err != nil {
		return nil, fmt.Errorf("tree: open the upload: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("tree: open the upload: %w", err)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, fmt.Errorf("tree: read the upload: %w", err)
	}
	a := &analysis{format: "gedcom", size: info.Size(), sha: hex.EncodeToString(h.Sum(nil))}

	var head [4]byte
	n, _ := f.ReadAt(head[:], 0)
	var zr *zip.Reader
	if bytes.HasPrefix(head[:n], []byte("PK")) {
		a.format = "zip"
		zr, err = zip.NewReader(f, info.Size())
		if err != nil {
			return nil, importErr(ImportZip, "the ZIP file cannot be read", err)
		}
		if a.raw, err = s.zipTree(zr); err != nil {
			return nil, err
		}
	} else {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, fmt.Errorf("tree: read the upload: %w", err)
		}
		a.raw, err = io.ReadAll(io.LimitReader(f, int64(s.opt.Limits.MaxBytes)+1))
		if err != nil {
			return nil, fmt.Errorf("tree: read the upload: %w", err)
		}
	}

	doc, fileRepairs, err := gedcom.ImportWithLimits(a.raw, s.opt.Limits)
	if err != nil {
		return nil, gedcomImportError(err)
	}
	if a.format != "zip" || forSummary {
		// Only a confirmed ZIP keeps its tree.ged in imports/ from here;
		// a GEDCOM file is kept by renaming the upload.
		a.raw = nil
	}
	plan := &a.plan
	plan.Format, plan.Size, plan.SHA256 = a.format, a.size, a.sha
	head0 := doc.Head()
	plan.Source.System = head0.ChildText("SOUR")
	plan.Source.Version = head0.ChildText("SOUR", "VERS")
	plan.Source.Product = head0.ChildText("SOUR", "NAME")
	plan.Source.Gedcom = head0.ChildText("GEDC", "VERS")

	nt := Load(doc, s.treeOptions(counters))
	// Every person gets a _UID line (Repair), and the converted file must be
	// one that Open reads: refuse a file that would outgrow that before the
	// work, with the right reason (it is too large, not broken).
	canon := gedcom.DefaultLimits()
	if lines, missing := docLines(doc), nt.missingUIDs(); lines+missing > canon.MaxLines {
		return nil, importErr(ImportTooLarge, fmt.Sprintf("the converted file would have more than %d lines (%d, of which %d new _UID lines)", canon.MaxLines, lines+missing, missing), nil)
	}
	_, treeRepairs, err := nt.Repair()
	if err != nil {
		return nil, importErr(ImportInvalidTree, "the family links could not be repaired", err)
	}
	if !nt.Writable() {
		e := importErr(ImportInvalidTree, "the file has family links that cannot be made consistent", nil)
		for _, p := range nt.Problems() {
			if p.Severity == SeverityError {
				e.Problems = append(e.Problems, p)
			}
		}
		return nil, e
	}
	if err := doc.RegenerateHead(header()); err != nil {
		return nil, importErr(ImportSyntax, "the header cannot be written", err)
	}
	a.data = nt.Serialize()
	if err := canonicalFits(a.data); err != nil {
		return nil, err
	}

	plan.People, plan.Families = nt.Size()
	plan.Other = map[string]int{}
	for _, rec := range doc.Records() {
		switch rec.Tag() {
		case tagINDI, tagFAM, gedcom.TagHead, gedcom.TagTrailer:
		default:
			plan.Other[rec.Tag()]++
		}
	}
	plan.Repairs = []ImportRepair{}
	plan.Charset = "UTF-8"
	for _, r := range fileRepairs {
		if r.Code == gedcom.RepairCharset && r.Detail != "" {
			plan.Charset = r.Detail
		}
		plan.Repairs = append(plan.Repairs, ImportRepair{Stage: "file", Code: string(r.Code), Count: r.Count, Detail: r.String(), Info: r.Info})
	}
	for _, r := range treeRepairs {
		plan.Repairs = append(plan.Repairs, ImportRepair{Stage: "tree", Code: r.Code, Count: r.Count, Detail: r.Detail})
	}
	plan.Warnings = nt.Problems()
	if plan.Warnings == nil {
		plan.Warnings = []Problem{}
	}
	mediaIDs := nt.MediaIDs()
	nextCounters := nt.Counters()

	// What is about to become tree.ged must be something Open accepts: it
	// is read back here the way Open reads it. The confirmation keeps the
	// tree read back (it is the tree the file gives); the tree of the
	// import is let go first, so that the two are never both in memory.
	nt, doc = nil, nil
	reread, err := gedcom.Parse(a.data)
	if err != nil {
		if errors.Is(err, gedcom.ErrLimit) {
			return nil, importErr(ImportTooLarge, "the converted file is larger than a tree may be", err)
		}
		return nil, importErr(ImportSyntax, "the converted file is not canonical", err)
	}
	if forSummary {
		reread, a.data = nil, nil
	} else {
		a.tree = Load(reread, s.treeOptions(nextCounters))
		if !a.tree.Writable() {
			return nil, importErr(ImportInvalidTree, "the converted file does not validate", nil)
		}
	}

	var inZip map[string]*zip.File
	if zr != nil {
		if inZip, err = s.zipMedia(zr); err != nil {
			return nil, err
		}
	}
	var room int64 // what the photos to be stored need in media/
	inMedia, inTrash := s.photoLookup(store.DirMedia, len(mediaIDs)), s.photoLookup(store.DirTrash, len(mediaIDs))
	for _, id := range mediaIDs {
		plan.Photos.Referenced++
		stored := inMedia(id) || inTrash(id)
		zf := inZip[id]
		switch {
		case zf != nil:
			plan.Photos.InFile++
			// Checked even when the photo is stored already: a ZIP with
			// a wrong photo in it is not one of our exports.
			if checkPhotos {
				if err := s.zipPhoto(zf, id); err != nil {
					return nil, err
				}
			}
			if !stored {
				a.media = append(a.media, id)
				room += int64(zf.UncompressedSize64)
			}
		case stored:
		default:
			plan.Photos.Missing++
		}
		if stored {
			plan.Photos.Stored++
		}
	}
	if u := s.st.Usage().Folders[store.DirMedia]; room > 0 && u.Used+room > u.Cap {
		return nil, importErr(ImportStorage, fmt.Sprintf("no room for the photos: %d bytes needed, %d free", room, max(u.Cap-u.Used, 0)), nil)
	}
	return a, nil
}

// The two kinds of entries a ZIP export has.
var zipMediaRE = regexp.MustCompile(`^media/([0-9a-f]{64})\.jpg$`)

// zipTree checks that the archive has the shape of our export (tree.ged,
// media/<id>.jpg and nothing else) and returns its tree.ged.
func (s *Service) zipTree(zr *zip.Reader) ([]byte, error) {
	var treeFile *zip.File
	media := 0
	var unpacked uint64 // what the photos take, by the archive's own account
	for _, zf := range zr.File {
		switch {
		case zf.Name == TreeFile:
			if treeFile != nil {
				return nil, importErr(ImportZip, "two tree.ged files in the ZIP", nil)
			}
			treeFile = zf
		case zf.Name == store.DirMedia+"/" && zf.FileInfo().IsDir():
		case zipMediaRE.MatchString(zf.Name) && zf.FileInfo().Mode().IsRegular():
			if media++; media > s.opt.MaxZipMedia {
				return nil, importErr(ImportTooLarge, fmt.Sprintf("more than %d photos in the ZIP", s.opt.MaxZipMedia), nil)
			}
			// An export stores its photos as they are (a JPEG does not
			// get smaller), so a photo takes as much room in the archive
			// as it will take here, and the size of the upload bounds
			// what all of them unpack to. A compressed entry is not from
			// an export, and could unpack to a thousand times its size.
			if zf.Method != zip.Store || zf.CompressedSize64 != zf.UncompressedSize64 {
				return nil, importErr(ImportZip, "the ZIP is not an export of this application: compressed photo "+printable(zf.Name), nil)
			}
			if zf.UncompressedSize64 > uint64(s.opt.MaxMediaBytes) {
				return nil, importErr(ImportTooLarge, fmt.Sprintf("photo %s is larger than %d bytes", printable(zf.Name), s.opt.MaxMediaBytes), nil)
			}
			if unpacked += zf.UncompressedSize64; unpacked > uint64(s.opt.MaxZipBytes) {
				return nil, importErr(ImportTooLarge, fmt.Sprintf("the photos in the ZIP are larger than %d bytes together", s.opt.MaxZipBytes), nil)
			}
		default:
			return nil, importErr(ImportZip, "the ZIP is not an export of this application: unexpected entry "+printable(zf.Name), nil)
		}
	}
	if treeFile == nil || !treeFile.FileInfo().Mode().IsRegular() {
		return nil, importErr(ImportZip, "the ZIP has no tree.ged", nil)
	}
	rc, err := treeFile.Open()
	if err != nil {
		return nil, importErr(ImportZip, "tree.ged in the ZIP cannot be read", err)
	}
	defer rc.Close()
	max := int64(s.opt.Limits.MaxBytes)
	raw, err := io.ReadAll(io.LimitReader(rc, max+1))
	if err != nil {
		return nil, importErr(ImportZip, "tree.ged in the ZIP cannot be read", err)
	}
	if int64(len(raw)) > max {
		return nil, gedcomImportError(&gedcom.LimitError{Kind: gedcom.LimitFileSize, Max: s.opt.Limits.MaxBytes})
	}
	return raw, nil
}

// zipMedia indexes the photos of the archive by id.
func (s *Service) zipMedia(zr *zip.Reader) (map[string]*zip.File, error) {
	out := map[string]*zip.File{}
	for _, zf := range zr.File {
		m := zipMediaRE.FindStringSubmatch(zf.Name)
		if m == nil {
			continue
		}
		if out[m[1]] != nil {
			return nil, importErr(ImportZip, "a photo is in the ZIP twice: "+m[1], nil)
		}
		out[m[1]] = zf
	}
	return out, nil
}

// zipPhoto reads one photo of the archive and checks it: not larger than
// MaxMediaBytes, a JPEG by its first bytes, and named by the SHA-256 of its
// content, as every photo this application stores is. The photo is read as
// a stream; it is never held in memory as a whole.
func (s *Service) zipPhoto(zf *zip.File, id string) error {
	rc, err := zf.Open()
	if err != nil {
		return importErr(ImportZip, "photo "+id+" cannot be read", err)
	}
	h := sha256.New()
	var sig [3]byte
	r := io.LimitReader(rc, s.opt.MaxMediaBytes+1)
	n, err := io.ReadFull(r, sig[:])
	h.Write(sig[:n])
	var size int64
	if err == nil || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		size, err = io.Copy(h, r)
		size += int64(n)
	}
	_ = rc.Close()
	switch {
	case err != nil:
		return importErr(ImportZip, "photo "+id+" cannot be read", err)
	case size > s.opt.MaxMediaBytes:
		return importErr(ImportTooLarge, fmt.Sprintf("photo %s is larger than %d bytes", id, s.opt.MaxMediaBytes), nil)
	case n < len(sig) || sig != [3]byte{0xFF, 0xD8, 0xFF}:
		return importErr(ImportZip, "photo "+id+" is not a JPEG", nil)
	case hex.EncodeToString(h.Sum(nil)) != id:
		return importErr(ImportZip, "photo "+id+" does not have the content its name promises", nil)
	}
	if s.opt.CheckMedia != nil {
		rc, err := zf.Open()
		if err != nil {
			return importErr(ImportZip, "photo "+id+" cannot be read", err)
		}
		err = s.opt.CheckMedia(id, io.LimitReader(rc, s.opt.MaxMediaBytes))
		_ = rc.Close()
		if err != nil {
			return importErr(ImportZip, "photo "+id+" was refused", err)
		}
	}
	return nil
}

// storeZipPhotos copies the photos with the given ids from the stored
// upload (a ZIP) into media/, one at a time and as a stream. Each is
// checked against its name while it is copied; one that does not match is
// not kept.
func (s *Service) storeZipPhotos(file string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	f, err := s.st.OpenFile(file)
	if err != nil {
		return fmt.Errorf("tree: open the upload: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("tree: open the upload: %w", err)
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return importErr(ImportZip, "the ZIP file cannot be read", err)
	}
	inZip, err := s.zipMedia(zr)
	if err != nil {
		return err
	}
	inMedia := s.photoLookup(store.DirMedia, len(ids))
	for _, id := range ids {
		if inMedia(id) {
			continue
		}
		zf := inZip[id]
		if zf == nil {
			return importErr(ImportZip, "photo "+id+" is no longer in the ZIP", nil)
		}
		rc, err := zf.Open()
		if err != nil {
			return importErr(ImportZip, "photo "+id+" cannot be read", err)
		}
		h := sha256.New()
		// The photo's own size is all the room it books (zipTree has held
		// it to MaxMediaBytes, and the archive's directory to its stored
		// size), as the analysis counted it: booking MaxMediaBytes would
		// refuse an import the analysis promised whenever media/ has less
		// than that free.
		_, err = s.st.WriteFrom(mediaFile(id), io.TeeReader(rc, h), int64(zf.UncompressedSize64))
		_ = rc.Close()
		switch {
		case err == nil || errors.Is(err, store.ErrNotSynced):
		case store.IsFull(err):
			return importErr(ImportStorage, "no room for the photos", err)
		case errors.Is(err, store.ErrTooLarge):
			return importErr(ImportTooLarge, fmt.Sprintf("photo %s is larger than %d bytes", id, s.opt.MaxMediaBytes), err)
		default:
			return fmt.Errorf("tree: store photo %s: %w", id, err)
		}
		if hex.EncodeToString(h.Sum(nil)) != id {
			_ = s.st.Remove(mediaFile(id))
			return importErr(ImportZip, "photo "+id+" does not have the content its name promises", nil)
		}
	}
	return nil
}

// printable makes a name from a file safe to put in a message.
func printable(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 60 {
			b.WriteString("...")
			break
		}
		if r < 0x20 || r == 0x7f || r == '�' {
			r = '?'
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%q", b.String())
}

// CommitImport is step two: the import the token stands for replaces the
// tree. The tree as it was is kept as a forced snapshot first (its name is
// in the result; Restore with it is "Undo import"), the upload is kept in
// imports/ (the newest KeepImports files), and photos of a ZIP export are
// stored.
//
// It refuses with ImportToken when no import of this actor waits for the
// token, and with a *StaleError when the tree has changed since the
// analysis: the administrator saw a summary of something that would now
// also throw away those changes, and has to look again.
//
// The file is read again and the photos are stored without the tree's lock
// (under Exclusive): readers and editors wait only for the replacement
// itself, which then checks that nothing has changed meanwhile.
func (s *Service) CommitImport(actor, token string) (Replaced, error) {
	return s.CommitImportContext(context.Background(), actor, token)
}

// CommitImportContext is CommitImport bounded by ctx (the request's
// context): the wait for Exclusive (at most replaceWait) ends with it, and
// once it is done (the client has gone, or its deadline has passed) the
// import is not carried out (ImportBusy; the token stays valid), so that an
// administrator whose request has already failed never finds the tree
// replaced after all.
func (s *Service) CommitImportContext(ctx context.Context, actor, token string) (Replaced, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	p, err := s.pendingLocked(actor, token)
	var counters Counters
	if err == nil {
		if p.rev != s.rev {
			s.dropPendingLocked()
			err = &StaleError{Base: p.rev, Current: s.rev}
		} else {
			counters = s.mergedCounters()
		}
	}
	s.mu.Unlock()
	if err != nil {
		return Replaced{}, err
	}

	release, err := s.exclusive(ctx, replaceWait)
	if err != nil {
		return Replaced{}, err
	}
	defer release()
	drop := func() {
		s.mu.Lock()
		if s.pending == p {
			s.dropPendingLocked()
		}
		s.mu.Unlock()
	}
	a, err := s.analyze(p.file, counters, false)
	if err != nil {
		drop()
		return Replaced{}, err
	}
	if a.sha != p.sha {
		drop()
		return Replaced{}, importErr(ImportToken, "the stored upload has changed", ErrImportToken)
	}
	// Photos first: a photo without a reference is harmless (Maintain
	// sends it to the trash in time), a reference without its photo is not.
	if err := stillWanted(ctx); err != nil {
		return Replaced{}, err
	}
	sort.Strings(a.media)
	if err := s.storeZipPhotos(p.file, a.media); err != nil {
		return Replaced{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Replaced{}, ErrClosed
	}
	if err := stillWanted(ctx); err != nil {
		return Replaced{}, err
	}
	if s.pending != p {
		// Cancelled, expired or replaced by another analysis meanwhile.
		return Replaced{}, importErr(ImportToken, "", ErrImportToken)
	}
	if p.rev != s.rev {
		s.dropPendingLocked()
		return Replaced{}, &StaleError{Base: p.rev, Current: s.rev}
	}
	pre, err := s.snapshotLocked(SnapshotForced, "import")
	if err != nil {
		return Replaced{}, err
	}
	e := Entry{Actor: actor, Kind: KindImport, Op: "import", Snapshot: pre, Note: p.name}
	if err := s.replaceLocked(&e, a.tree, a.data); err != nil {
		return Replaced{}, err
	}
	s.keepImportLocked(p, a)
	s.pending = nil
	s.pruneImportsLocked(s.opt.KeepImports)
	return s.replacedLocked(&e), nil
}

// stillWanted is the last look at the request before a whole tree is
// replaced: when its context is done (the client has gone, or the time its
// route allows has run out and the answer could no longer be sent), the
// work stops with ImportBusy and nothing has changed.
func stillWanted(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return importErr(ImportBusy, "the request ended before the tree was replaced", err)
	}
	return nil
}

// pendingLocked returns the import that waits for this actor's token, or
// an ImportToken error: no import waits, the token is another, it was
// analysed for another administrator, or it has expired (then it is
// dropped).
func (s *Service) pendingLocked(actor, token string) (*pendingImport, error) {
	if s.closed {
		return nil, ErrClosed
	}
	p := s.pending
	if p == nil || subtle.ConstantTimeCompare([]byte(p.token), []byte(token)) != 1 || p.actor != actor {
		return nil, importErr(ImportToken, "", ErrImportToken)
	}
	if !s.opt.Now().Before(p.expires) {
		s.dropPendingLocked()
		return nil, importErr(ImportToken, "the analysis has expired", ErrImportToken)
	}
	return p, nil
}

// CancelImport drops the import that waits for the token. Only the
// administrator it was analysed for can drop it; for any other actor, an
// unknown or an expired token the error is ImportToken, as for
// CommitImport, and nothing changes.
func (s *Service) CancelImport(actor, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.pendingLocked(actor, token); err != nil {
		return err
	}
	s.dropPendingLocked()
	return nil
}

// docLines counts the lines of a document.
func docLines(doc *gedcom.Document) int {
	n := 0
	for _, rec := range doc.Records() {
		walk(rec, func(*gedcom.Node) { n++ })
	}
	return n
}

// canonicalFits checks that a tree file is within the limits Open reads
// (gedcom.Parse: gedcom.DefaultLimits): a file beyond them would be saved
// and then not be read at the next start. The error is an ImportError
// (ImportTooLarge) that also matches ErrTreeTooLarge.
func canonicalFits(data []byte) error {
	lim := gedcom.DefaultLimits()
	switch {
	case len(data) > lim.MaxBytes:
		return &ImportError{Code: ImportTooLarge, Detail: fmt.Sprintf("the tree file would be %d bytes, more than %d", len(data), lim.MaxBytes), Err: ErrTreeTooLarge}
	case bytes.Count(data, []byte{'\n'}) > lim.MaxLines:
		return &ImportError{Code: ImportTooLarge, Detail: fmt.Sprintf("the tree file would have more than %d lines", lim.MaxLines), Err: ErrTreeTooLarge}
	case canonicalRecords(data) > lim.MaxRecords:
		return &ImportError{Code: ImportTooLarge, Detail: fmt.Sprintf("the tree file would have more than %d records", lim.MaxRecords), Err: ErrTreeTooLarge}
	}
	return nil
}

// canonicalRecords counts the records of a canonical tree file (its level-0
// lines, HEAD and TRLR included), as gedcom.Parse counts them against
// MaxRecords. No value holds a line break, so every record starts a line
// with "0 ".
func canonicalRecords(data []byte) int {
	n := bytes.Count(data, []byte("\n0 "))
	if bytes.HasPrefix(data, []byte("0 ")) {
		n++
	}
	return n
}

// keepImportLocked files the upload in imports/ under a dated name. Of a
// ZIP only the tree.ged is kept: its photos are in media/ already.
func (s *Service) keepImportLocked(p *pendingImport, a *analysis) {
	name := store.DirImports + "/" + s.opt.Now().UTC().Format("20060102T150405Z") + "-" + p.name + ".ged"
	var err error
	if a.format == "zip" {
		if err = s.st.Remove(p.file); err == nil {
			err = s.st.WriteFile(name, a.raw)
		}
	} else {
		err = s.st.Rename(p.file, name)
	}
	if err != nil {
		s.log.Warn("tree: the imported file could not be kept in imports/", "err", err)
		_ = s.st.Remove(p.file)
	}
}

func (s *Service) dropPendingLocked() {
	if s.pending == nil {
		return
	}
	if err := s.st.Remove(s.pending.file); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, store.ErrClosed) {
		s.log.Warn("tree: cannot delete an unconfirmed upload", "err", err)
	}
	s.pending = nil
}

// dropPendingFiles removes uploads left unconfirmed by an earlier run.
func (s *Service) dropPendingFiles() {
	entries, err := s.st.List(store.DirImports)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir && strings.HasPrefix(e.Name, pendingPrefix) {
			_ = s.st.Remove(store.DirImports + "/" + e.Name)
		}
	}
}

// keptImportsLocked lists the imported files kept, oldest first.
func (s *Service) keptImportsLocked() []store.Entry {
	entries, err := s.st.List(store.DirImports)
	if err != nil {
		return nil
	}
	var out []store.Entry
	for _, e := range entries {
		if !e.IsDir && keptImportRE.MatchString(e.Name) {
			out = append(out, e)
		}
	}
	return out // List sorts by name, and the name starts with the time
}

// pruneImportsLocked keeps the newest n imported files.
func (s *Service) pruneImportsLocked(n int) []string {
	kept := s.keptImportsLocked()
	var deleted []string
	for len(kept) > n {
		if err := s.st.Remove(store.DirImports + "/" + kept[0].Name); err != nil {
			s.log.Warn("tree: cannot delete an old imported file", "name", kept[0].Name, "err", err)
		} else {
			deleted = append(deleted, kept[0].Name)
		}
		kept = kept[1:]
	}
	return deleted
}

// makeRoomLocked deletes the oldest kept imports until an upload of the
// given size fits under the cap of imports/.
func (s *Service) makeRoomLocked(size int64) {
	kept := s.keptImportsLocked()
	for len(kept) > 0 {
		u := s.st.Usage().Folders[store.DirImports]
		if u.Used+size <= u.Cap {
			return
		}
		if err := s.st.Remove(store.DirImports + "/" + kept[0].Name); err != nil {
			return
		}
		kept = kept[1:]
	}
}

// ImportLimits returns the largest upload AnalyzeImport takes: a GEDCOM
// file and a ZIP export. An HTTP handler can refuse a larger body before
// reading it.
func (s *Service) ImportLimits() (gedcomBytes, zipBytes int64) {
	return int64(s.opt.Limits.MaxBytes), s.opt.MaxZipBytes
}

// Imports lists the imported files kept in imports/, newest first.
func (s *Service) Imports() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	kept := s.keptImportsLocked()
	out := make([]string, 0, len(kept))
	for i := len(kept) - 1; i >= 0; i-- {
		out = append(out, kept[i].Name)
	}
	return out
}

// --- repair ---------------------------------------------------------------------

// RepairReport is the outcome of RepairTree.
type RepairReport struct {
	Replaced
	// Repairs says what was changed; Problems what is still wrong when
	// the tree could not be made valid (nothing was written then).
	Repairs  []ImportRepair `json:"repairs"`
	Problems []Problem      `json:"problems,omitempty"`
}

// RepairTree is the administrator's way out of StateNeedsAdmin when the
// file itself is to be kept: tree.ged is read tolerantly, everything that
// can be fixed without guessing is fixed (see Tree.Repair), and if the
// result validates it replaces the file. The file as it was is kept as a
// forced snapshot first. When the result still does not validate (somebody
// is their own ancestor), nothing is written and the error is ErrReadOnly,
// with the remaining problems in the report. A file that announces another
// GEDCOM version than 5.5 or 5.5.1 is refused like an import of it would be
// (*ImportError, ImportGedcom7).
func (s *Service) RepairTree(actor string) (RepairReport, error) {
	return s.RepairTreeContext(context.Background(), actor)
}

// RepairTreeContext is RepairTree bounded by ctx, as CommitImportContext
// is: the file is read and repaired into a second tree under Exclusive
// (waiting at most replaceWait), outside the tree's lock, and nothing is
// written once ctx is done (ImportBusy).
func (s *Service) RepairTreeContext(ctx context.Context, actor string) (RepairReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rep := RepairReport{Repairs: []ImportRepair{}}
	s.mu.RLock()
	closed, rev, hash, counters := s.closed, s.rev, s.hash, s.mergedCounters()
	s.mu.RUnlock()
	if closed {
		return rep, ErrClosed
	}
	release, err := s.exclusive(ctx, replaceWait)
	if err != nil {
		return rep, err
	}
	defer release() // after the unlock below: the tree replaced is gone by then
	w, err := s.repairWork(counters)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return rep, ErrClosed
	}
	if s.rev != rev || s.hash != hash {
		// Changed meanwhile (a restore, an import): once more, on what is
		// there now.
		w, err = s.repairWork(s.mergedCounters())
	}
	if err != nil {
		return rep, err
	}
	rep.Repairs = append(rep.Repairs, w.repairs...)
	if w.missing {
		rep.Replaced = Replaced{Rev: s.rev, State: s.stateLocked()}
		return rep, nil
	}
	if !w.nt.Writable() {
		rep.Problems = w.nt.Problems()
		rep.Replaced = Replaced{Rev: s.rev, State: s.stateLocked()}
		return rep, ErrReadOnly
	}
	if hashOf(w.data) == s.hash {
		// Nothing to repair: the file is fine as it is.
		s.t, s.loadErr = w.nt, nil
		rep.Replaced = Replaced{Rev: s.rev, State: s.stateLocked()}
		rep.People, rep.Families = w.nt.Size()
		return rep, nil
	}
	if err := stillWanted(ctx); err != nil {
		return rep, err
	}
	pre, err := s.snapshotLocked(SnapshotForced, "repair")
	if err != nil {
		return rep, err
	}
	e := Entry{Actor: actor, Kind: KindRepair, Op: "repair", Snapshot: pre}
	if err := s.replaceLocked(&e, w.nt, w.data); err != nil {
		return rep, err
	}
	rep.Replaced = s.replacedLocked(&e)
	return rep, nil
}

// repairWork is what RepairTree makes of tree.ged before it decides.
type repairWork struct {
	missing bool  // there is no tree.ged: nothing to repair
	nt      *Tree // the repaired tree; not Writable when problems remain
	data    []byte
	repairs []ImportRepair
}

// repairWork reads tree.ged tolerantly and repairs it into a new tree. It
// needs no lock: it reads the file and builds a tree of its own.
func (s *Service) repairWork(counters Counters) (*repairWork, error) {
	w := &repairWork{}
	raw, err := s.st.ReadFile(TreeFile)
	if errors.Is(err, fs.ErrNotExist) {
		w.missing = true
		return w, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tree: read %s: %w", TreeFile, err)
	}
	doc, err := gedcom.Parse(raw)
	if err != nil {
		var fileRepairs []gedcom.Repair
		doc, fileRepairs, err = gedcom.ImportWithLimits(raw, s.opt.Limits)
		if err != nil {
			return nil, gedcomImportError(err)
		}
		for _, r := range fileRepairs {
			w.repairs = append(w.repairs, ImportRepair{Stage: "file", Code: string(r.Code), Count: r.Count, Detail: r.String(), Info: r.Info})
		}
	}
	if v := headVersion(doc); !acceptedVersion(v) {
		// Not a file a repair can keep: its lines may mean other things
		// than they do in GEDCOM 5.5.1. The ways out are a restored
		// snapshot or an import of a file that can be read.
		return nil, gedcomImportError(&gedcom.VersionError{Version: v})
	}
	w.nt = Load(doc, s.treeOptions(counters))
	_, treeRepairs, err := w.nt.Repair()
	if err != nil {
		return nil, err
	}
	for _, r := range treeRepairs {
		w.repairs = append(w.repairs, ImportRepair{Stage: "tree", Code: r.Code, Count: r.Count, Detail: r.Detail})
	}
	if !w.nt.Writable() {
		return w, nil
	}
	if err := doc.RegenerateHead(header()); err != nil {
		return nil, fmt.Errorf("tree: %w", err)
	}
	w.data = w.nt.Serialize()
	return w, nil
}

// --- export ---------------------------------------------------------------------

// Export returns tree.ged exactly as it is stored (before the first save:
// the empty tree, a header and nothing else) and the revision it belongs to.
func (s *Service) Export() (data []byte, rev int64, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, err = s.currentBytesLocked()
	return data, s.rev, err
}

// ExportInfo says what ExportZIP wrote.
type ExportInfo struct {
	Rev    int64 `json:"rev"`
	Photos int   `json:"photos"`
	// Missing are photos the tree refers to that are not stored here (an
	// imported GEDCOM can name photos it did not bring).
	Missing []string `json:"missing,omitempty"`
}

// ExportZIP streams the whole tree as a ZIP archive to w: tree.ged and, in
// media/, every photo the tree refers to. Nothing else of the data folder is
// ever put in it: no accounts, no sessions, no journal. The archive is what
// AnalyzeImport accepts as "our own ZIP export".
//
// The tree is read under the lock, the photos (which never change once
// stored) are streamed after it is released, so a slow download holds
// nobody up. An error while streaming leaves a truncated archive; the
// handler must not report success then.
func (s *Service) ExportZIP(w io.Writer) (ExportInfo, error) {
	s.mu.RLock()
	data, err := s.currentBytesLocked()
	info := ExportInfo{Rev: s.rev}
	ids := s.t.MediaIDs()
	s.mu.RUnlock()
	if err != nil {
		return info, err
	}
	now := s.opt.Now().UTC()
	zw := zip.NewWriter(w)
	tw, err := zw.CreateHeader(&zip.FileHeader{Name: TreeFile, Method: zip.Deflate, Modified: now})
	if err == nil {
		_, err = tw.Write(data)
	}
	if err != nil {
		return info, fmt.Errorf("tree: export: %w", err)
	}
	for _, id := range ids {
		f, err := s.st.OpenFile(mediaFile(id))
		if errors.Is(err, fs.ErrNotExist) {
			// Moved to the trash since the list was made, or never here.
			f, err = s.st.OpenFile(trashedFile(id))
		}
		if errors.Is(err, fs.ErrNotExist) {
			info.Missing = append(info.Missing, id)
			continue
		}
		if err != nil {
			return info, fmt.Errorf("tree: export photo %s: %w", id, err)
		}
		// Stored, not compressed again: a JPEG does not get smaller.
		pw, err := zw.CreateHeader(&zip.FileHeader{Name: mediaFile(id), Method: zip.Store, Modified: now})
		if err == nil {
			_, err = io.Copy(pw, f)
		}
		_ = f.Close()
		if err != nil {
			return info, fmt.Errorf("tree: export photo %s: %w", id, err)
		}
		info.Photos++
	}
	if err := zw.Close(); err != nil {
		return info, fmt.Errorf("tree: export: %w", err)
	}
	return info, nil
}
