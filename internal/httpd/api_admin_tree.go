package httpd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"familytree/internal/auth"
	"familytree/internal/backup"
	"familytree/internal/buildinfo"
	"familytree/internal/media"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// The administrators' tree functions (the contract is docs/API.md
// "Administration"): import and export, history and revert, snapshots and
// restore, the repair of a tree that needs an administrator, the trash, the
// storage meter and the status of the site. The tree service does the work
// (tree.Service.AnalyzeImport, CommitImport, ExportZIP, RevertByAt,
// Restore, RepairTree, PurgeTrash, ...); these handlers check what comes in,
// say what happened in codes and numbers, and write the audit entries.
//
// Nothing a person typed reaches a URL or the log here either: an import is
// a raw body with no file name, an export's file name is a date, history and
// trash answer with ids.

// Upload of an import: the exact Content-Type values. They are labels for
// the cross-origin layer; what the file is, the tree decides from its first
// bytes (a GEDCOM file or a ZIP export of this application).
var importTypes = []string{"application/x-gedcom", "application/zip"}

// Time limits of the routes that move whole files. An import of up to
// 32 MiB arrives through nginx (which buffers it) and is analysed in
// memory; an export or a download is streamed for as long as it takes, as
// long as it keeps moving (nginx passes them through unbuffered).
var (
	importTime   = Limits{Idle: 30 * time.Second, Total: 5 * time.Minute}
	downloadTime = Limits{Idle: 60 * time.Second}
)

// replaceBudget bounds the routes that build a second whole tree in memory
// and then replace the tree with it (import confirmation, restore, repair)
// or compare against it (the revert's dry run). They run under the
// server's 60-second write limit, and nginx gives them its default 60
// seconds too. Within this budget the tree service waits for the photo
// pipeline and does its work; once it has run out the tree is left as it
// is and the answer is 429 import-busy, which still reaches the
// administrator. It is never replaced behind an answer that failed. (A
// variable for the tests.)
var replaceBudget = 45 * time.Second

// replaceContext is the request's context bounded by replaceBudget.
func replaceContext(c *call) (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.r.Context(), replaceBudget)
}

// Error codes of these routes.
const (
	// 429: another import is being analysed right now.
	CodeImportBusy = "import-busy"
	// The refusals of an import, by the tree's ImportError code (prefix
	// "import-"): gedcom7, not-gedcom, charset, too-large, syntax, zip,
	// invalid-tree, token.
	CodeImportPrefix = "import-"
	// 422: a snapshot that cannot be read back as a tree.
	CodeSnapshotInvalid = "snapshot-invalid"
	// 409: the repair could not make the tree valid; "problems" says what
	// is still wrong. Nothing was written.
	CodeRepairFailed = "repair-failed"
)

// Audit events of the admin's tree functions. Details are ids, numbers,
// snapshot names and codes.
const (
	auditEventImport   = "tree-import"
	auditEventExport   = "tree-export"
	auditEventRestore  = "tree-restore"
	auditEventRevert   = "tree-revert"
	auditEventRepair   = "tree-repair"
	auditEventSnapshot = "snapshot-create"
	auditEventTrashRes = "trash-restore"
	auditEventPurge    = "trash-purge"
	auditEventSweep    = "media-sweep"
)

func (s *Server) auditTree(c *call, event, outcome string, detail map[string]string) {
	if err := s.auth.Audit(c.id.Actor(), event, outcome, "", detail); err != nil {
		s.log.Warn("api: audit entry refused", "event", event, "err", err)
	}
}

// problemJSON is a problem of the tree's validation, without the prose: the
// page says it from the code, and points at the records.
type problemJSON struct {
	Code     string   `json:"code"`
	Severity string   `json:"severity"`
	Records  []string `json:"records"`
}

func problemsJSON(list []tree.Problem) []problemJSON {
	out := []problemJSON{}
	for _, p := range list {
		recs := p.Records
		if recs == nil {
			recs = []string{}
		}
		out = append(out, problemJSON{Code: p.Code, Severity: string(p.Severity), Records: recs})
	}
	return out
}

// repairJSON is one repair of an import or of RepairTree: by code, with how
// often it was done.
type repairJSON struct {
	// Stage: "file" (the text: character set, line ends, damaged lines) or
	// "tree" (family links, _UIDs).
	Stage string `json:"stage"`
	Code  string `json:"code"`
	Count int    `json:"count"`
	// Info: ordinary conversion rather than damage.
	Info bool `json:"info,omitempty"`
}

func repairsJSON(list []tree.ImportRepair) []repairJSON {
	out := []repairJSON{}
	for _, r := range list {
		out = append(out, repairJSON{Stage: r.Stage, Code: r.Code, Count: r.Count, Info: r.Info})
	}
	return out
}

// importError is the answer to an import the tree refused, nil when err is
// not one.
func (s *Server) importError(err error) *Error {
	var ie *tree.ImportError
	if !errors.As(err, &ie) {
		return nil
	}
	code := CodeImportPrefix + ie.Code
	switch ie.Code {
	case tree.ImportStorage:
		return NewError(http.StatusInsufficientStorage, CodeStorageFull)
	case tree.ImportTooLarge:
		gb, zb := s.tree.ImportLimits()
		return NewError(http.StatusRequestEntityTooLarge, code, "maxGedcom", gb, "maxZip", zb)
	case tree.ImportToken:
		return NewError(http.StatusConflict, code)
	case tree.ImportBusy:
		// The photo pipeline held the memory for longer than the import
		// may wait (tree.ServiceOptions.Exclusive), or the route's time
		// (replaceBudget) ran out before the tree was replaced.
		return &Error{Status: http.StatusTooManyRequests, Code: CodeImportBusy, RetryAfter: busyRetry}
	case tree.ImportInvalidTree:
		return NewError(http.StatusUnprocessableEntity, code, "problems", problemsJSON(ie.Problems))
	}
	return NewError(http.StatusUnprocessableEntity, code)
}

// --- import -----------------------------------------------------------------------

// importPlanJSON is what an analysed import holds and will do (tree.ImportPlan
// without its prose).
type importPlanJSON struct {
	// Token confirms the import (POST /api/admin/import/confirm) until
	// Expires; only the administrator who sent the file can use it.
	Token   string    `json:"token"`
	Expires time.Time `json:"expires"`
	// Format: "gedcom" or "zip" (an export of this application).
	Format  string `json:"format"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Charset string `json:"charset"`
	// Source is what the file's header says about the program that wrote
	// it, and its GEDCOM version.
	Source struct {
		System  string `json:"system"`
		Version string `json:"version"`
		Product string `json:"product"`
		Gedcom  string `json:"gedcom"`
	} `json:"source"`
	People   int            `json:"people"`
	Families int            `json:"families"`
	Other    map[string]int `json:"other"`
	Photos   struct {
		Referenced int `json:"referenced"`
		InFile     int `json:"inFile"`
		Stored     int `json:"stored"`
		Missing    int `json:"missing"`
	} `json:"photos"`
	Repairs  []repairJSON  `json:"repairs"`
	Warnings []problemJSON `json:"warnings"`
	Replaces struct {
		People   int   `json:"people"`
		Families int   `json:"families"`
		Rev      int64 `json:"rev"`
	} `json:"replaces"`
}

// POST /api/admin/import: the file itself as the body. Analysed in memory,
// nothing changes; the answer is the summary and the confirmation token.
func (s *Server) apiImport(c *call) (any, error) {
	if c.r.URL.RawQuery != "" {
		// Not echoed: a file name would be the client's text.
		return nil, NewError(http.StatusBadRequest, CodeInvalidInput)
	}
	gb, zb := s.tree.ImportLimits()
	if c.r.ContentLength > max(gb, zb) {
		return nil, NewError(http.StatusRequestEntityTooLarge, CodeImportPrefix+tree.ImportTooLarge, "maxGedcom", gb, "maxZip", zb)
	}
	// One analysis at a time: it holds the whole file in memory.
	if !s.importing.TryLock() {
		return nil, &Error{Status: http.StatusTooManyRequests, Code: CodeImportBusy, RetryAfter: busyRetry}
	}
	defer s.importing.Unlock()
	body := &bodyReader{r: c.r.Body}
	// The announced length (nginx buffers the body and always sends it)
	// is all the room the upload books while it is stored.
	plan, err := s.tree.AnalyzeImport(c.id.Account.ID, "", body, tree.ImportOptions{Size: max(c.r.ContentLength, 0), Context: c.r.Context()})
	if err != nil {
		if e := s.importError(err); e != nil {
			return nil, e
		}
		if body.err != nil {
			return nil, NewError(http.StatusBadRequest, CodeBodyIncomplete)
		}
		return nil, err
	}
	out := importPlanJSON{
		Token: plan.Token, Expires: plan.Expires, Format: plan.Format, Size: plan.Size, SHA256: plan.SHA256,
		Charset: plan.Charset, People: plan.People, Families: plan.Families, Other: plan.Other,
		Repairs: repairsJSON(plan.Repairs), Warnings: problemsJSON(plan.Warnings),
	}
	out.Source.System, out.Source.Version, out.Source.Product, out.Source.Gedcom =
		plan.Source.System, plan.Source.Version, plan.Source.Product, plan.Source.Gedcom
	out.Photos.Referenced, out.Photos.InFile, out.Photos.Stored, out.Photos.Missing =
		plan.Photos.Referenced, plan.Photos.InFile, plan.Photos.Stored, plan.Photos.Missing
	out.Replaces.People, out.Replaces.Families, out.Replaces.Rev = plan.Replaces.People, plan.Replaces.Families, plan.Replaces.Rev
	if out.Other == nil {
		out.Other = map[string]int{}
	}
	return out, nil
}

var importTokenRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

type confirmImportInput struct {
	Token string `json:"token"`
	// Cancel drops the analysed import instead of carrying it out.
	Cancel bool `json:"cancel"`
}

// replacedJSON answers an action that replaced the whole tree.
type replacedJSON struct {
	Rev int64 `json:"rev"`
	Seq int64 `json:"seq"`
	// Snapshot is the tree as it was just before: restoring it
	// (POST /api/admin/snapshots/restore) takes the action back.
	Snapshot string `json:"snapshot"`
	State    string `json:"state"`
	People   int    `json:"people"`
	Families int    `json:"families"`
}

func replaced(r tree.Replaced) replacedJSON {
	return replacedJSON{Rev: r.Rev, Seq: r.Seq, Snapshot: r.Snapshot, State: string(r.State), People: r.People, Families: r.Families}
}

type cancelledJSON struct {
	Cancelled bool `json:"cancelled"`
}

// POST /api/admin/import/confirm: carry out the analysed import (a forced
// snapshot of the tree as it is, then the file replaces it), or drop it.
func (s *Server) apiConfirmImport(c *call, in *confirmImportInput) (any, error) {
	if !importTokenRE.MatchString(in.Token) {
		return nil, invalidField("token")
	}
	if in.Cancel {
		// Like the confirmation: only the administrator who sent the file,
		// only a token that waits (409 import-token otherwise).
		if err := s.tree.CancelImport(c.id.Account.ID, in.Token); err != nil {
			if e := s.importError(err); e != nil {
				return nil, e
			}
			return nil, err
		}
		return cancelledJSON{Cancelled: true}, nil
	}
	ctx, cancel := replaceContext(c)
	defer cancel()
	rep, err := s.tree.CommitImportContext(ctx, c.id.Account.ID, in.Token)
	if err != nil {
		if e := s.importError(err); e != nil {
			return nil, e
		}
		return nil, err
	}
	s.auditTree(c, auditEventImport, auth.OutcomeOK, map[string]string{
		"rev": fmt.Sprint(rep.Rev), "snapshot": rep.Snapshot, "people": fmt.Sprint(rep.People), "families": fmt.Sprint(rep.Families),
	})
	return replaced(rep), nil
}

// --- export -----------------------------------------------------------------------

// GET /api/admin/export?format=ged|zip: tree.ged as it is, or a ZIP of
// tree.ged and the photos it refers to (never the accounts, the journal or
// anything else of the data folder), as a download.
func (s *Server) apiExport(c *call) (any, error) {
	q, err := url.ParseQuery(c.r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["format"]) != 1 {
		return nil, invalidField("format")
	}
	format := q.Get("format")
	if format != "ged" && format != "zip" {
		return nil, invalidField("format")
	}
	name := "csaladfa-" + s.now().UTC().Format("2006-01-02") + "." + format
	h := c.w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	if format == "ged" {
		data, rev, err := s.tree.Export()
		if err != nil {
			return nil, err
		}
		h.Set("Content-Type", "application/x-gedcom")
		h.Set("Content-Length", strconv.Itoa(len(data)))
		h.Set("X-FT-Rev", strconv.FormatInt(rev, 10))
		c.w.WriteHeader(http.StatusOK)
		if _, err := copyChunked(s.rechecked(c), data); err != nil {
			s.auditTree(c, auditEventExport, auth.OutcomeFailed, map[string]string{"format": format, "rev": fmt.Sprint(rev)})
			panic(http.ErrAbortHandler)
		}
		s.auditTree(c, auditEventExport, auth.OutcomeOK, map[string]string{"format": format, "rev": fmt.Sprint(rev)})
		return answered{}, nil
	}
	h.Set("Content-Type", "application/zip")
	c.w.WriteHeader(http.StatusOK)
	info, err := s.tree.ExportZIP(s.rechecked(c))
	detail := map[string]string{"format": format, "rev": fmt.Sprint(info.Rev), "photos": fmt.Sprint(info.Photos)}
	if len(info.Missing) > 0 {
		detail["missing"] = fmt.Sprint(len(info.Missing))
	}
	if err != nil {
		// The archive is cut off: the download must fail, not end as if
		// it were whole. Aborting the handler makes net/http break the
		// connection without the final chunk.
		s.log.Warn("api: export broke off", "err", err.Error())
		s.auditTree(c, auditEventExport, auth.OutcomeFailed, detail)
		panic(http.ErrAbortHandler)
	}
	s.auditTree(c, auditEventExport, auth.OutcomeOK, detail)
	return answered{}, nil
}

// downloadRecheck is how often a download asks again who is fetching it
// (Server.recheck). A download has no total time limit, so without this a
// device signed out or an account disabled would keep receiving it for as
// long as the transfer keeps moving.
const downloadRecheck = 5 * time.Second

// rechecked is the response body of a download: before a write, at most
// every downloadRecheck, it asks recheck, and a refusal fails the write, so
// the download breaks off (the handlers abort, the client sees a failed
// transfer, never a whole one).
func (s *Server) rechecked(c *call) io.Writer {
	return &recheckWriter{s: s, c: c}
}

type recheckWriter struct {
	s    *Server
	c    *call
	next time.Time
}

func (w *recheckWriter) Write(p []byte) (int, error) {
	if now := w.s.now(); !now.Before(w.next) {
		if err := w.s.recheck(w.c); err != nil {
			return 0, err
		}
		w.next = now.Add(downloadRecheck)
	}
	return w.c.w.Write(p)
}

// copyChunked writes data in pieces, so that each write of a slow download
// gets its own deadline (see Limits.Idle).
func copyChunked(w io.Writer, data []byte) (int64, error) {
	return io.Copy(w, struct{ io.Reader }{bytes.NewReader(data)})
}

// --- history and revert ------------------------------------------------------------

var (
	historyActorRE = regexp.MustCompile(`^(a[0-9a-f]{10}|cli)$`)
	xrefRE         = regexp.MustCompile(`^[A-Za-z0-9_]{1,22}$`)
)

// historyEntryJSON is one entry of the tree's history.
type historyEntryJSON struct {
	Seq  int64     `json:"seq"`
	Time time.Time `json:"time"`
	// Account made it: an account id, "cli" for the command line, "" for
	// the application itself (a file changed while it was down). Name is
	// the account's name now, "" if it is gone.
	Account string `json:"account"`
	Name    string `json:"name"`
	// Kind: change, start, undo, revert, import, restore, repair,
	// external. Op: the operation (add-child, edit-person, import, ...).
	Kind string `json:"kind"`
	Op   string `json:"op,omitempty"`
	// Rev is the revision of the tree after it.
	Rev      int64    `json:"rev"`
	People   []string `json:"people"`
	Families []string `json:"families"`
	// UndoneBy: the seq of the undo or revert that took it back; Undoes:
	// for an undo or revert, the seq it took back.
	UndoneBy int64 `json:"undoneBy,omitempty"`
	Undoes   int64 `json:"undoes,omitempty"`
	// Person and Family: what the operation created or linked (the new
	// relative of an add-*, the person edited or deleted), so that the page
	// can say "added: <name>" rather than list every record touched.
	Person string `json:"person,omitempty"`
	Family string `json:"family,omitempty"`
	// Snapshot: the tree as it was before an import, restore, repair or a
	// change too large for the journal (Bulk), which is undone by restoring
	// it.
	Snapshot string `json:"snapshot,omitempty"`
	Bulk     bool   `json:"bulk,omitempty"`
	// Note: the snapshot a restore went back to.
	Note string `json:"note,omitempty"`
}

type historyJSON struct {
	// Entries, newest first; for the next page send "before" = the seq of
	// the last one.
	Entries []historyEntryJSON `json:"entries"`
}

// names resolves account ids to display names, once each.
type names struct {
	s    *Server
	seen map[string]string
}

func (n *names) of(id string) string {
	if n.seen == nil {
		n.seen = map[string]string{}
	}
	name, ok := n.seen[id]
	if !ok {
		if acc, found := n.s.auth.Account(id); found {
			name = acc.Name
		}
		n.seen[id] = name
	}
	return name
}

// GET /api/admin/history?limit=&before=&account=&record=
func (s *Server) apiHistory(c *call) (any, error) {
	limit, err := queryInt(c.r, "limit", 50, 1, 500)
	if err != nil {
		return nil, err
	}
	before, err := queryInt(c.r, "before", 0, 1, 1<<62)
	if err != nil {
		return nil, err
	}
	q := c.r.URL.Query()
	account, record := q.Get("account"), q.Get("record")
	if account != "" && !historyActorRE.MatchString(account) {
		return nil, invalidField("account")
	}
	if record != "" && !xrefRE.MatchString(record) {
		return nil, invalidField("record")
	}
	list, err := s.tree.History(tree.HistoryQuery{Actor: account, Record: record, Before: before, Limit: int(limit)})
	if err != nil {
		return nil, err
	}
	out := historyJSON{Entries: []historyEntryJSON{}}
	nm := names{s: s}
	for _, h := range list {
		e := historyEntryJSON{
			Seq: h.Seq, Time: h.Time, Account: h.Actor, Name: nm.of(h.Actor), Kind: h.Kind, Op: h.Op, Rev: h.Rev,
			People: h.People, Families: h.Families, UndoneBy: h.UndoneBy, Undoes: h.Undoes,
			Person: h.Person, Family: h.Family, Snapshot: h.Snapshot, Bulk: h.Bulk,
		}
		if h.Kind == tree.KindRestore {
			e.Note = h.Note
		}
		if e.People == nil {
			e.People = []string{}
		}
		if e.Families == nil {
			e.Families = []string{}
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

type revertInput struct {
	Account string `json:"account"`
	// Since: RFC 3339; every change of the account at or after it.
	Since string `json:"since"`
	// DryRun: say what would happen, change nothing. Without it, Rev must
	// be the rev of the dry run's answer.
	DryRun bool   `json:"dryRun"`
	Rev    *int64 `json:"rev"`
}

type revertJSON struct {
	DryRun bool `json:"dryRun"`
	// Rev: for a dry run, the revision it holds for (send it back to carry
	// it out); after the real run, the revision now.
	Rev int64 `json:"rev"`
	// Reverted are the seqs of the changes taken back (that would be, in a
	// dry run), newest first; Skipped those that are not, with the reason:
	// conflict (somebody changed the same records since), cycle, invalid,
	// replaced (made before an import, restore or repair).
	Reverted []int64        `json:"reverted"`
	Skipped  []tree.Skipped `json:"skipped"`
	// Snapshot: the tree before the real run; restoring it takes the whole
	// action back. "" in a dry run and when nothing was reverted.
	Snapshot string `json:"snapshot"`
}

// POST /api/admin/history/revert: "revert everything by account X since T",
// first as a dry run, then for real against the dry run's revision.
func (s *Server) apiRevert(c *call, in *revertInput) (any, error) {
	if !historyActorRE.MatchString(in.Account) {
		return nil, invalidField("account")
	}
	since, err := time.Parse(time.RFC3339, in.Since)
	if err != nil {
		return nil, invalidField("since")
	}
	if in.DryRun == (in.Rev != nil) {
		return nil, invalidField("dryRun")
	}
	var rep tree.RevertReport
	if in.DryRun {
		ctx, cancel := replaceContext(c)
		defer cancel()
		rep, err = s.tree.PlanRevertByContext(ctx, in.Account, since)
	} else {
		var base int64
		if base, err = baseRev(in.Rev); err != nil {
			return nil, err
		}
		rep, err = s.tree.RevertByAt(c.id.Account.ID, in.Account, since, base)
	}
	if err != nil {
		if e := s.importError(err); e != nil {
			return nil, e
		}
		return nil, err
	}
	if !in.DryRun {
		s.auditTree(c, auditEventRevert, auth.OutcomeOK, map[string]string{
			"account": in.Account, "since": since.UTC().Format(time.RFC3339),
			"reverted": fmt.Sprint(len(rep.Reverted)), "skipped": fmt.Sprint(len(rep.Skipped)),
			"snapshot": rep.Snapshot, "rev": fmt.Sprint(rep.Rev),
		})
	}
	out := revertJSON{DryRun: in.DryRun, Rev: rep.Rev, Reverted: rep.Reverted, Skipped: rep.Skipped, Snapshot: rep.Snapshot}
	if out.Reverted == nil {
		out.Reverted = []int64{}
	}
	if out.Skipped == nil {
		out.Skipped = []tree.Skipped{}
	}
	return out, nil
}

// --- snapshots ------------------------------------------------------------------------

// snapshotNameRE is the form of a snapshot's name (tree/snapshot.go): a
// time, daily or forced, and the reason of a forced one.
var snapshotNameRE = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}\.[0-9]{3}Z-(daily|forced)(-[a-z]{1,16})?\.ged\.gz$`)

type snapshotsJSON struct {
	// Snapshots, newest first.
	Snapshots []tree.SnapshotInfo `json:"snapshots"`
}

func (s *Server) apiSnapshots(c *call) (any, error) {
	list, err := s.tree.Snapshots()
	if err != nil {
		return nil, err
	}
	return snapshotsJSON{Snapshots: list}, nil
}

type snapshotJSON struct {
	Snapshot tree.SnapshotInfo `json:"snapshot"`
}

// POST /api/admin/snapshots: take a snapshot now.
func (s *Server) apiTakeSnapshot(c *call, _ *noInput) (any, error) {
	name, err := s.tree.Snapshot()
	if err != nil {
		return nil, err
	}
	s.auditTree(c, auditEventSnapshot, auth.OutcomeOK, map[string]string{"snapshot": name})
	list, err := s.tree.Snapshots()
	if err != nil {
		return nil, err
	}
	for _, info := range list {
		if info.Name == name {
			return snapshotJSON{Snapshot: info}, nil
		}
	}
	return snapshotJSON{Snapshot: tree.SnapshotInfo{Name: name}}, nil
}

func snapshotError(err error) error {
	switch {
	case errors.Is(err, tree.ErrNoSnapshot):
		return NewError(http.StatusNotFound, CodeNotFound, "field", "snapshot")
	case errors.Is(err, tree.ErrSnapshotInvalid):
		return NewError(http.StatusUnprocessableEntity, CodeSnapshotInvalid)
	}
	return err
}

type restoreInput struct {
	Snapshot string `json:"snapshot"`
}

// POST /api/admin/snapshots/restore: the whole tree back to a snapshot,
// after a forced snapshot of the tree as it is. "Undo import" is this with
// the snapshot the import named.
func (s *Server) apiRestore(c *call, in *restoreInput) (any, error) {
	if !snapshotNameRE.MatchString(in.Snapshot) {
		return nil, invalidField("snapshot")
	}
	ctx, cancel := replaceContext(c)
	defer cancel()
	rep, err := s.tree.RestoreContext(ctx, c.id.Account.ID, in.Snapshot)
	if err != nil {
		if e := s.importError(err); e != nil {
			return nil, e
		}
		return nil, snapshotError(err)
	}
	s.auditTree(c, auditEventRestore, auth.OutcomeOK, map[string]string{
		"snapshot": in.Snapshot, "before": rep.Snapshot, "rev": fmt.Sprint(rep.Rev),
	})
	return replaced(rep), nil
}

// GET /api/admin/snapshots/{name}: the tree file a snapshot holds, as a
// download.
func (s *Server) apiSnapshotFile(c *call) (any, error) {
	name := c.r.PathValue("name")
	if !snapshotNameRE.MatchString(name) {
		return nil, NewError(http.StatusNotFound, CodeNotFound)
	}
	data, err := s.tree.ReadSnapshot(name)
	if err != nil {
		return nil, snapshotError(err)
	}
	h := c.w.Header()
	h.Set("Content-Type", "application/x-gedcom")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Content-Disposition", `attachment; filename="csaladfa-`+name[:len(name)-len(".gz")]+`"`)
	c.w.WriteHeader(http.StatusOK)
	if _, err := copyChunked(s.rechecked(c), data); err != nil {
		panic(http.ErrAbortHandler)
	}
	return answered{}, nil
}

// --- the tree that needs an administrator, and the site's status ---------------------

type repairedJSON struct {
	replacedJSON
	Repairs []repairJSON `json:"repairs"`
}

// POST /api/admin/repair: the way out of "needs-admin" that keeps the file:
// what can be fixed without guessing is fixed, after a forced snapshot.
func (s *Server) apiRepair(c *call, _ *noInput) (any, error) {
	ctx, cancel := replaceContext(c)
	defer cancel()
	rep, err := s.tree.RepairTreeContext(ctx, c.id.Account.ID)
	switch {
	case errors.Is(err, tree.ErrReadOnly):
		return nil, NewError(http.StatusConflict, CodeRepairFailed, "problems", problemsJSON(rep.Problems))
	case err != nil:
		if e := s.importError(err); e != nil {
			return nil, e
		}
		return nil, err
	}
	if rep.Seq != 0 {
		s.auditTree(c, auditEventRepair, auth.OutcomeOK, map[string]string{
			"snapshot": rep.Snapshot, "rev": fmt.Sprint(rep.Rev), "repairs": fmt.Sprint(len(rep.Repairs)),
		})
	}
	return repairedJSON{replacedJSON: replaced(rep.Replaced), Repairs: repairsJSON(rep.Repairs)}, nil
}

// Codes of statusJSON.Alerts: what the administrators' banner warns about.
const (
	alertNeedsAdmin     = "needs-admin"
	alertBackupOverdue  = "backup-overdue"
	alertBackupFailed   = "backup-failed"
	alertOffsiteFailing = "backup-offsite-failing"
	alertJournal        = "journal-damaged"
	alertAccounts       = "accounts-damaged"
	alertUnsaved        = "not-saved"
	alertStorage        = "storage-full"
	alertPendingMedia   = "photos-waiting" // photos that could not move to or from the trash yet
	alertSnapshots      = "snapshots-dropped"
)

type treeStatusJSON struct {
	State    string `json:"state"`
	Rev      int64  `json:"rev"`
	Writable bool   `json:"writable"`
	People   int    `json:"people"`
	Families int    `json:"families"`
	// LoadProblem: why tree.ged is not accepted as it is ("not-canonical",
	// "gedcom-version", "uids", "unreadable"); "" when it is.
	LoadProblem string        `json:"loadProblem"`
	Problems    []problemJSON `json:"problems"`
	// JournalBadLines and JournalSetAside: journal lines skipped and
	// journal files set aside at the last start (the history has a gap).
	JournalBadLines  int `json:"journalBadLines"`
	JournalSetAside  int `json:"journalSetAside"`
	PendingMedia     int `json:"pendingMedia"`
	SnapshotsDropped int `json:"snapshotsDropped"`
}

type accountsStatusJSON struct {
	// Unavailable: the account data could not be read at start.
	Unavailable bool `json:"unavailable"`
	// Damaged: state files set aside at start; Dropped: entries ignored.
	Damaged []string `json:"damaged"`
	Dropped int      `json:"dropped"`
	// Unsaved: something is in effect that is in memory only (a sign-out,
	// a notice); AuditPending: audit entries waiting to be written.
	Unsaved      bool `json:"unsaved"`
	SaveErrors   int  `json:"saveErrors"`
	AuditErrors  int  `json:"auditErrors"`
	AuditPending int  `json:"auditPending"`
}

type statusJSON struct {
	// Alerts are the codes of what needs an administrator's attention, for
	// the banner; [] when all is well.
	Alerts   []string           `json:"alerts"`
	Tree     treeStatusJSON     `json:"tree"`
	Accounts accountsStatusJSON `json:"accounts"`
	// Backup is the record of the host's backup runs (null when this server
	// keeps none, as in tests of other parts).
	Backup *backup.Status `json:"backup"`
	// Storage: below the disk floor or the quota is used up.
	StorageFull bool   `json:"storageFull"`
	Version     string `json:"version"`
	// Started: when this server process started (the uptime is now minus
	// this); "now" is the server's clock, so that the page does not depend
	// on the clock of the device it runs on.
	Started time.Time `json:"started"`
	Now     time.Time `json:"now"`
}

// GET /api/admin/status: what the admin page and its banner show. Admin
// role, no window: it holds no names, and the warnings must reach every
// device of an administrator, like the notices.
func (s *Server) apiStatus(c *call) (any, error) {
	ts := s.tree.Status()
	as := s.auth.Status()
	out := statusJSON{
		Alerts: []string{},
		Tree: treeStatusJSON{
			State: string(ts.State), Rev: ts.Rev, Writable: ts.Writable, People: ts.People, Families: ts.Families,
			LoadProblem: ts.LoadProblem, Problems: problemsJSON(ts.Problems),
			JournalBadLines: ts.JournalBadLines, JournalSetAside: ts.JournalSetAside,
			PendingMedia: ts.PendingMedia, SnapshotsDropped: ts.SnapshotsDropped,
		},
		Accounts: accountsStatusJSON{
			Unavailable: as.Unavailable != "", Damaged: as.Damaged, Dropped: as.Dropped, Unsaved: as.Unsaved,
			SaveErrors: as.SaveErrors, AuditErrors: as.AuditErrors, AuditPending: as.AuditPending,
		},
		Version: buildinfo.Version,
		Started: s.started,
		Now:     s.now().UTC(),
	}
	if out.Accounts.Damaged == nil {
		out.Accounts.Damaged = []string{}
	}
	alert := func(on bool, code string) {
		if on {
			out.Alerts = append(out.Alerts, code)
		}
	}
	alert(ts.State == tree.StateNeedsAdmin, alertNeedsAdmin)
	if s.backup != nil {
		bs := s.backup.Status()
		out.Backup = &bs
		alert(bs.Overdue, alertBackupOverdue)
		alert(bs.Last != nil && bs.Last.Outcome == backup.OutcomeFailed, alertBackupFailed)
		alert(bs.OffsiteFailing, alertOffsiteFailing)
	}
	alert(ts.JournalBadLines > 0 || ts.JournalSetAside > 0, alertJournal)
	alert(len(as.Damaged) > 0 || as.Dropped > 0 || as.Unavailable != "", alertAccounts)
	alert(as.Unsaved || as.AuditPending > 0, alertUnsaved)
	if s.store != nil {
		out.StorageFull = store.IsFull(s.store.Health())
		alert(out.StorageFull, alertStorage)
	}
	alert(ts.PendingMedia > 0, alertPendingMedia)
	alert(ts.SnapshotsDropped > 0, alertSnapshots)
	return out, nil
}

// --- trash ------------------------------------------------------------------------------

type releasedJSON struct {
	Seq     int64     `json:"seq"`
	Time    time.Time `json:"time"`
	Account string    `json:"account"`
	Name    string    `json:"name"`
	Kind    string    `json:"kind"`
	Op      string    `json:"op,omitempty"`
	People  []string  `json:"people"`
}

type trashedJSON struct {
	ID        string        `json:"id"`
	Trashed   time.Time     `json:"trashed"`
	Size      int64         `json:"size"`
	PurgeFrom time.Time     `json:"purgeFrom"`
	Snapshots int           `json:"snapshots"`
	Released  *releasedJSON `json:"released"`
}

type trashJSON struct {
	// Photos, the most recently trashed first.
	Photos []trashedJSON `json:"photos"`
}

// GET /api/admin/trash: the removed photos, with the change that let go of
// each (who, when, from whom) as far as the journal still knows.
func (s *Server) apiTrash(c *call) (any, error) {
	list, err := s.tree.Trash()
	if err != nil {
		return nil, err
	}
	out := trashJSON{Photos: []trashedJSON{}}
	nm := names{s: s}
	for _, p := range list {
		t := trashedJSON{ID: p.ID, Trashed: p.Trashed, Size: p.Size, PurgeFrom: p.PurgeFrom, Snapshots: p.Snapshots}
		if r := p.Released; r != nil {
			t.Released = &releasedJSON{Seq: r.Seq, Time: r.Time, Account: r.Actor, Name: nm.of(r.Actor), Kind: r.Kind, Op: r.Op, People: r.People}
			if t.Released.People == nil {
				t.Released.People = []string{}
			}
		}
		out.Photos = append(out.Photos, t)
	}
	return out, nil
}

// GET /api/admin/trash/{id}: a photo in the trash, to look at.
func (s *Server) apiTrashedPhoto(c *call) (any, error) {
	id := c.r.PathValue("id")
	if !media.ValidID(id) {
		return nil, NewError(http.StatusNotFound, CodeNotFound)
	}
	f, err := s.tree.OpenTrashed(id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, NewError(http.StatusNotFound, CodeNotFound)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := c.w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", photoDisposition)
	http.ServeContent(&photoWriter{ResponseWriter: c.w}, c.r, "", time.Time{}, f)
	return answered{}, nil
}

type trashRestoreInput struct {
	Rev    *int64 `json:"rev"`
	Photo  string `json:"photo"`
	Person string `json:"person"`
}

// POST /api/admin/trash/restore: give a photo in the trash back to a person
// (it goes to the end of their photos, or becomes the main one if it is
// their first). It is a change of the tree like any other.
func (s *Server) apiTrashRestore(c *call, in *trashRestoreInput) (any, error) {
	if err := photoID(in.Photo); err != nil {
		return nil, err
	}
	if !xrefRE.MatchString(in.Person) {
		return nil, invalidField("person")
	}
	if _, err := baseRev(in.Rev); err != nil {
		return nil, err
	}
	if !s.tree.InTrash(in.Photo) {
		return nil, NewError(http.StatusNotFound, CodeNotFound, "field", "photo")
	}
	out, err := s.apply(c, in.Rev, "", func(t *tree.Tree) (tree.ChangeSet, error) { return t.AddPhoto(in.Person, in.Photo) })
	if err != nil {
		return nil, err
	}
	s.auditTree(c, auditEventTrashRes, auth.OutcomeOK, map[string]string{"photo": in.Photo, "person": in.Person})
	return out, nil
}

type purgeInput struct {
	// Either the ids of the photos to delete for good, or all of them.
	Photos []string `json:"photos"`
	All    bool     `json:"all"`
}

// POST /api/admin/trash/purge: delete photos from the trash now. A photo a
// kept snapshot still mentions is not deleted (restoring that snapshot
// would miss it): it is in "kept" with the reason.
func (s *Server) apiPurge(c *call, in *purgeInput) (any, error) {
	if in.All == (len(in.Photos) > 0) || len(in.Photos) > 1000 {
		return nil, invalidField("photos")
	}
	for _, id := range in.Photos {
		if !media.ValidID(id) {
			return nil, invalidField("photos")
		}
	}
	var ids []string
	if !in.All {
		ids = in.Photos
	}
	rep, err := s.tree.PurgeTrash(ids)
	if err != nil {
		return nil, err
	}
	if rep.Purged == nil {
		rep.Purged = []string{}
	}
	if rep.Kept == nil {
		rep.Kept = []tree.KeptPhoto{}
	}
	s.auditTree(c, auditEventPurge, auth.OutcomeOK, map[string]string{
		"purged": fmt.Sprint(len(rep.Purged)), "kept": fmt.Sprint(len(rep.Kept)),
	})
	return rep, nil
}

// POST /api/admin/media/sweep: every photo in media/ that nobody in the
// tree has goes to the trash now, instead of a day after its upload
// (tree.Service.SweepUnattached). From there "purge" deletes them.
func (s *Server) apiSweepMedia(c *call, _ *noInput) (any, error) {
	rep, err := s.tree.SweepUnattached()
	if err != nil {
		return nil, err
	}
	s.unattached.mu.Lock()
	s.unattached.by = nil // nothing of anybody's is unattached in media/ now
	s.unattached.mu.Unlock()
	s.auditTree(c, auditEventSweep, auth.OutcomeOK, map[string]string{
		"trashed": fmt.Sprint(len(rep.Trashed)), "pending": fmt.Sprint(rep.Pending),
	})
	return rep, nil
}

// --- storage and about --------------------------------------------------------------------

type countsJSON struct {
	People   int `json:"people"`
	Families int `json:"families"`
	// Photos: files in media/; PhotosReferenced: photos the tree refers to
	// (some may be missing from an imported file); Trash: files in the
	// trash.
	Photos           int `json:"photos"`
	PhotosReferenced int `json:"photosReferenced"`
	Trash            int `json:"trash"`
	Accounts         int `json:"accounts"`
	Snapshots        int `json:"snapshots"`
}

type storageJSON struct {
	// Quota and Used: the data folder's quota and what it holds, in bytes.
	Quota int64 `json:"quota"`
	Used  int64 `json:"used"`
	// DiskFree: free bytes on the disk (-1 when unknown); MinFree: the
	// floor below which nothing is written.
	DiskFree int64 `json:"diskFree"`
	MinFree  int64 `json:"minFree"`
	// Folders: used bytes against each folder's share. "tree" is tree.ged
	// and the other files at the top of the data folder.
	Folders map[string]store.FolderUsage `json:"folders"`
	Counts  countsJSON                   `json:"counts"`
}

// countFiles counts the regular files of a folder of the data folder.
func (s *Server) countFiles(dir string) int {
	entries, err := s.store.List(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir {
			n++
		}
	}
	return n
}

// GET /api/admin/storage: the storage meter.
func (s *Server) apiStorage(c *call) (any, error) {
	if s.store == nil {
		return nil, NewError(http.StatusServiceUnavailable, CodeUnavailable)
	}
	u := s.store.Usage()
	out := storageJSON{Quota: u.Quota, Used: u.Used, DiskFree: u.DiskFree, MinFree: u.MinFree, Folders: map[string]store.FolderUsage{}}
	for name, f := range u.Folders {
		if name == store.TopLevel {
			name = "tree"
		}
		out.Folders[name] = f
	}
	st := s.tree.Status()
	out.Counts.People, out.Counts.Families = st.People, st.Families
	s.tree.View(func(t *tree.Tree, _ int64) { out.Counts.PhotosReferenced = len(t.MediaIDs()) })
	out.Counts.Photos = s.countFiles(store.DirMedia)
	out.Counts.Trash = s.countFiles(store.DirTrash)
	out.Counts.Accounts = len(s.auth.Accounts())
	if list, err := s.tree.Snapshots(); err == nil {
		out.Counts.Snapshots = len(list)
	}
	return out, nil
}

type aboutJSON struct {
	Version string `json:"version"`
	People  int    `json:"people"`
	Photos  int    `json:"photos"`
}

// GET /api/about: for the About page of every member: the version and two
// numbers the tree shows anyway.
func (s *Server) apiAbout(c *call) (any, error) {
	out := aboutJSON{Version: buildinfo.Version}
	s.tree.View(func(t *tree.Tree, _ int64) {
		out.People, _ = t.Size()
		out.Photos = len(t.MediaIDs())
	})
	return out, nil
}
