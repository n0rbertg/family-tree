package httpd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"familytree/internal/auth"
	"familytree/internal/tree"
)

// --- GET /api/tree ---------------------------------------------------------------

// treeCache holds the JSON of the view-model for one revision, so that an
// unchanged tree is turned into JSON once and not for every request.
type treeCache struct {
	mu   sync.Mutex
	ok   bool
	rev  int64
	year int
	etag string
	body []byte
}

// treeJSON returns the view-model as JSON and its ETag. The ETag changes
// with the revision, with the calendar year (the "born more than 110 years
// ago" rule is the one thing in the view-model that depends on the date)
// and with every start of the server.
func (s *Server) treeJSON() (etag string, body []byte, err error) {
	year := s.now().UTC().Year()
	rev := s.tree.Rev()
	v := &s.view
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ok && v.rev == rev && v.year == year {
		return v.etag, v.body, nil
	}
	vm := s.tree.ViewModel()
	body, err = json.Marshal(vm)
	if err != nil {
		return "", nil, err
	}
	body = append(body, '\n')
	v.ok, v.rev, v.year, v.body = true, vm.Rev, year, body
	v.etag = fmt.Sprintf(`"%s-%d-%d"`, s.boot, vm.Rev, year)
	return v.etag, v.body, nil
}

// etagMatches reports whether an If-None-Match header names the ETag.
func etagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimPrefix(strings.TrimSpace(part), "W/")
		if part == etag || part == "*" {
			return true
		}
	}
	return false
}

// apiTree sends the whole tree as the view-model (tree.ViewModel; the same
// shape as testdata/fixtures/*.viewmodel.json). A client that sends the
// ETag of the tree it holds in If-None-Match gets an empty 304 while
// nothing has changed. Compression is nginx's business.
func (s *Server) apiTree(c *call) (any, error) {
	etag, body, err := s.treeJSON()
	if err != nil {
		return nil, err
	}
	h := c.w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("ETag", etag)
	if inm := c.r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, etag) {
		c.w.WriteHeader(http.StatusNotModified)
		return answered{}, nil
	}
	h.Set("Content-Type", jsonContentType)
	c.w.WriteHeader(http.StatusOK)
	_, _ = c.w.Write(body)
	return answered{}, nil
}

// --- GET /api/people/{id} --------------------------------------------------------

// relativeJSON is one relative in the side panel: who, and through which
// family. The family is what POST /api/families/{id}/remove takes to end
// the relationship.
type relativeJSON struct {
	ID     string `json:"id"`
	Family string `json:"family"`
	// Half marks a sibling who shares only one parent (a child of another
	// family of the father or the mother).
	Half bool `json:"half,omitempty"`
}

type relativesJSON struct {
	Parents  []relativeJSON `json:"parents"`
	Siblings []relativeJSON `json:"siblings"`
	Spouses  []relativeJSON `json:"spouses"`
	Children []relativeJSON `json:"children"`
}

// ownFamilyJSON is one of the families the person is a partner in, for the
// forms ("who is the other parent?", the date of the marriage).
type ownFamilyJSON struct {
	ID string `json:"id"`
	// Partner is the other partner, null in a single-parent family.
	Partner  *string   `json:"partner"`
	Children []string  `json:"children"`
	Married  bool      `json:"married"`
	Marriage tree.Date `json:"marriage"`
}

// lastChangeJSON is "last change: who and when".
type lastChangeJSON struct {
	// Seq is the handle POST /api/undo takes.
	Seq  int64     `json:"seq"`
	Time time.Time `json:"time"`
	// Account is the id of who made the change, Name their display name
	// ("" for an account that is gone), Mine whether it is the caller.
	Account string `json:"account"`
	Name    string `json:"name"`
	Mine    bool   `json:"mine"`
	// Kind is "change", "start", "undo" or "revert"; Op the operation
	// ("edit-person", "add-child", ...).
	Kind string `json:"kind"`
	Op   string `json:"op,omitempty"`
	// CanUndo: the caller may take this change back with POST /api/undo:
	// it is their own latest change and has not been undone. The tree can
	// still refuse (somebody changed the same people since).
	CanUndo bool `json:"canUndo"`
	// Subject: what the change was about (the person it added, linked,
	// edited, unlinked or deleted, and the family a link came out of as
	// it was), for the question the page asks before an undo. Only with
	// CanUndo, the one case the page asks.
	Subject *tree.Subject `json:"subject,omitempty"`
}

type personJSON struct {
	// Rev is the revision the answer was read at.
	Rev       int64           `json:"rev"`
	Person    tree.Person     `json:"person"`
	Relatives relativesJSON   `json:"relatives"`
	Families  []ownFamilyJSON `json:"families"`
	// LastChange is null for a person nobody has changed since the tree
	// was imported.
	LastChange *lastChangeJSON `json:"lastChange"`
	// CanDelete: the caller may delete this person (an editor: only
	// somebody they added in the last 24 hours). For an administrator it
	// is always true; the deletion then answers step-up-required if the
	// admin window is not open.
	CanDelete bool `json:"canDelete"`
}

func (s *Server) apiPerson(c *call) (any, error) {
	id := c.r.PathValue("id")
	var out personJSON
	found := false
	s.tree.View(func(t *tree.Tree, rev int64) {
		p, ok := t.Person(id)
		if !ok {
			return
		}
		found = true
		if p.Photos == nil {
			p.Photos = []tree.Photo{}
		}
		out.Rev, out.Person = rev, p
		out.Relatives, out.Families = relativesOf(t, p)
	})
	if !found {
		return nil, NewError(http.StatusNotFound, CodeNotFound)
	}
	me := c.id.Account.ID
	if last := s.tree.Trail(id).Last; last != nil {
		lc := &lastChangeJSON{Seq: last.Seq, Time: last.Time, Account: last.Actor, Mine: last.Actor == me, Kind: last.Kind, Op: last.Op}
		if acc, ok := s.auth.Account(last.Actor); ok {
			lc.Name = acc.Name
		}
		if lc.Mine && c.id.Require(auth.RoleEditor) == nil {
			latest, canUndo, ok := s.tree.LatestBy(me)
			lc.CanUndo = ok && canUndo && latest.Seq == last.Seq
		}
		if lc.CanUndo {
			lc.Subject = last.Subject
		}
		out.LastChange = lc
	}
	switch err := s.auth.MayDeletePerson(c.id, creators{s}, id); {
	case err == nil, errors.Is(err, auth.ErrStepUpRequired):
		out.CanDelete = true
	}
	return out, nil
}

// relativesOf groups a person's relatives for the side panel and lists the
// families the person is a partner in. Only people and families that exist
// are named, also in a tree that failed validation.
func relativesOf(t *tree.Tree, p tree.Person) (relativesJSON, []ownFamilyJSON) {
	rel := relativesJSON{Parents: []relativeJSON{}, Siblings: []relativeJSON{}, Spouses: []relativeJSON{}, Children: []relativeJSON{}}
	fams := []ownFamilyJSON{}
	seen := map[string]bool{p.ID: true}
	add := func(list *[]relativeJSON, r relativeJSON, once bool) {
		if r.ID == "" || !t.HasPerson(r.ID) || (once && seen[r.ID]) {
			return
		}
		if once {
			seen[r.ID] = true
		}
		*list = append(*list, r)
	}

	// Parents and full siblings: the families the person is a child of,
	// the displayed one first.
	var parents []string
	done := map[string]bool{}
	for _, fid := range p.Famc {
		f, ok := t.Family(fid)
		if !ok || done[fid] {
			continue
		}
		done[fid] = true
		for _, pid := range f.Partners {
			if pid != "" && t.HasPerson(pid) {
				rel.Parents = append(rel.Parents, relativeJSON{ID: pid, Family: fid})
				parents = append(parents, pid)
			}
		}
		for _, cid := range f.Children {
			add(&rel.Siblings, relativeJSON{ID: cid, Family: fid}, true)
		}
	}
	// Half siblings: the children of a parent's other families.
	for _, pid := range parents {
		vp, ok := t.ViewPerson(pid)
		if !ok {
			continue
		}
		for _, fid := range vp.Fams {
			f, ok := t.Family(fid)
			if !ok || done[fid] {
				continue
			}
			done[fid] = true
			for _, cid := range f.Children {
				add(&rel.Siblings, relativeJSON{ID: cid, Family: fid, Half: true}, true)
			}
		}
	}

	// Partners and children: the families the person is a partner in.
	done = map[string]bool{}
	for _, fid := range p.Fams {
		f, ok := t.Family(fid)
		if !ok || done[fid] {
			continue
		}
		done[fid] = true
		own := ownFamilyJSON{ID: fid, Children: []string{}, Married: f.Married, Marriage: f.Marriage}
		for _, pid := range f.Partners {
			if pid != "" && pid != p.ID && t.HasPerson(pid) {
				partner := pid
				own.Partner = &partner
				rel.Spouses = append(rel.Spouses, relativeJSON{ID: pid, Family: fid})
			}
		}
		for _, cid := range f.Children {
			if t.HasPerson(cid) {
				own.Children = append(own.Children, cid)
				rel.Children = append(rel.Children, relativeJSON{ID: cid, Family: fid})
			}
		}
		fams = append(fams, own)
	}
	return rel, fams
}

// --- changing the tree -----------------------------------------------------------

// deltaJSON is what a change did to the view-model: the people and families
// it touched, as GET /api/tree would now send them, and the ids of those
// that are gone.
type deltaJSON struct {
	Persons         []tree.VMPerson `json:"persons"`
	Families        []tree.VMFamily `json:"families"`
	DeletedPersons  []string        `json:"deletedPersons"`
	DeletedFamilies []string        `json:"deletedFamilies"`
}

// changeJSON is the answer to every change of the tree.
type changeJSON struct {
	// Rev is the revision of the tree after the change: the base revision
	// of the client's next change.
	Rev int64 `json:"rev"`
	// Seq is the undo handle: POST /api/undo {"seq": Seq} takes exactly
	// this change back. 0 when nothing was changed (every field already
	// had the value sent); then Rev is the revision as it was.
	Seq int64 `json:"seq"`
	// Person is the person the change created or linked, Family the
	// family it used or created; absent when there is none.
	Person string `json:"person,omitempty"`
	Family string `json:"family,omitempty"`
	// Changed brings the client's copy of the tree from the revision
	// before to Rev. It is null when somebody else changed the tree in the
	// same moment: fetch the tree again then.
	Changed *deltaJSON `json:"changed"`
	// Undone is, in the answer to an undo, the Seq of the change taken
	// back.
	Undone int64 `json:"undone,omitempty"`
	// Linked is, in the answer to "start with yourself", whether the new
	// person was linked to the caller's account.
	Linked *bool `json:"linked,omitempty"`
}

// change builds the answer to a saved change.
func (s *Server) change(res tree.Result) changeJSON {
	out := changeJSON{Rev: res.Rev, Seq: res.Seq, Person: res.Change.Person, Family: res.Change.Family}
	s.tree.View(func(t *tree.Tree, rev int64) {
		if rev != res.Rev {
			return // changed again already: the client fetches the tree
		}
		d := &deltaJSON{Persons: []tree.VMPerson{}, Families: []tree.VMFamily{}, DeletedPersons: []string{}, DeletedFamilies: []string{}}
		for _, rc := range res.Change.Records {
			switch rc.Tag {
			case "INDI":
				if p, ok := t.ViewPerson(rc.Xref); ok {
					d.Persons = append(d.Persons, p)
				} else {
					d.DeletedPersons = append(d.DeletedPersons, rc.Xref)
				}
			case "FAM":
				if f, ok := t.ViewFamily(rc.Xref); ok {
					d.Families = append(d.Families, f)
				} else {
					d.DeletedFamilies = append(d.DeletedFamilies, rc.Xref)
				}
			}
		}
		out.Changed = d
	})
	return out
}

// baseRev reads the "rev" of a body: required, and never negative (a
// negative number would switch the tree's revision check off).
func baseRev(rev *int64) (int64, error) {
	if rev == nil || *rev < 0 {
		return 0, invalidField("rev")
	}
	return *rev, nil
}

// apply runs one operation of the tree as the caller, against the revision
// the body named. request is the body's "request" ("" when absent): the
// client's own id for the request, which makes sending it again safe (a
// change already made with this id is answered again, not made twice; see
// tree.Service.ApplyRequest).
func (s *Server) apply(c *call, rev *int64, request string, op func(t *tree.Tree) (tree.ChangeSet, error)) (any, error) {
	base, err := baseRev(rev)
	if err != nil {
		return nil, err
	}
	if request != "" && !tree.ValidRequestID(request) {
		return nil, invalidField("request")
	}
	res, replayed, err := s.tree.ApplyRequest(c.id.Account.ID, request, base, op)
	if err != nil {
		return nil, err
	}
	if replayed {
		// The change was made by the first sending of this request; what it
		// touched is not known here any more: the client fetches the tree.
		return changeJSON{Rev: res.Rev, Seq: res.Seq, Person: res.Change.Person, Family: res.Change.Family}, nil
	}
	return s.change(res), nil
}

// POST /api/people/{id}: a person's own facts.
type editPersonInput struct {
	Rev *int64 `json:"rev"`
	// Request is the client's own id for the request (optional; see apply).
	Request string `json:"request"`
	// Facts: a field that is absent or null stays as it is; "" removes a
	// text, {} removes a date.
	Facts tree.Facts `json:"facts"`
}

func (s *Server) apiEditPerson(c *call, in *editPersonInput) (any, error) {
	id := c.r.PathValue("id")
	return s.apply(c, in.Rev, in.Request, func(t *tree.Tree) (tree.ChangeSet, error) {
		return t.EditPerson(id, in.Facts)
	})
}

// POST /api/people/{id}/relatives: every "add ..." of the relationship
// table, with a new person or one who is in the tree already.
type addRelativeInput struct {
	Rev     *int64 `json:"rev"`
	Request string `json:"request"`
	// Relation: "father", "mother", "spouse", "child" or "sibling" of the
	// person in the path.
	Relation string `json:"relation"`
	// Exactly one of New (the facts of a person to create) and Existing
	// (the id of somebody in the tree).
	New      *tree.Facts `json:"new"`
	Existing string      `json:"existing"`
	// Family narrows the choice the tree would otherwise make:
	//   father, mother  which of the child's parent families (default: the
	//                   one displayed)
	//   spouse          "yes, also the parent of X and Y": the family in
	//                   which the person is the only parent
	//   child           this family of the parent
	Family string `json:"family"`
	// OtherParent (child only): the child's other parent; their family
	// with the person is used or created.
	OtherParent string `json:"otherParent"`
	// OtherParentUnknown (child only): the other parent is not known.
	OtherParentUnknown bool `json:"otherParentUnknown"`
}

func (s *Server) apiAddRelative(c *call, in *addRelativeInput) (any, error) {
	id := c.r.PathValue("id")
	target := tree.Target{ID: in.Existing, New: in.New}
	if (in.Existing != "") == (in.New != nil) {
		return nil, invalidField("new")
	}
	if in.Relation != "child" && (in.OtherParent != "" || in.OtherParentUnknown) {
		return nil, invalidField("otherParent")
	}
	var op func(t *tree.Tree) (tree.ChangeSet, error)
	switch in.Relation {
	case "father", "mother":
		op = func(t *tree.Tree) (tree.ChangeSet, error) {
			return t.AddParent(id, tree.ParentRole(in.Relation), target, tree.ParentOptions{Family: in.Family})
		}
	case "spouse":
		op = func(t *tree.Tree) (tree.ChangeSet, error) {
			return t.AddSpouse(id, target, tree.SpouseOptions{Family: in.Family})
		}
	case "child":
		op = func(t *tree.Tree) (tree.ChangeSet, error) {
			return t.AddChild(id, target, tree.ChildOptions{Family: in.Family, OtherParent: in.OtherParent, Unknown: in.OtherParentUnknown})
		}
	case "sibling":
		if in.Family != "" {
			return nil, invalidField("family")
		}
		op = func(t *tree.Tree) (tree.ChangeSet, error) { return t.AddSibling(id, target) }
	default:
		return nil, invalidField("relation")
	}
	out, err := s.apply(c, in.Rev, in.Request, op)
	if errors.Is(err, tree.ErrChoose) {
		// "Who is the other parent?": the families to choose from.
		e := NewError(http.StatusConflict, CodeChooseFamily)
		if p, ok := s.tree.Person(id); ok {
			e.Fields = map[string]any{"families": p.Fams}
		}
		return nil, e
	}
	return out, err
}

// POST /api/people/{id}/delete. Who may is the route's rule (own-person).
type revInput struct {
	Rev     *int64 `json:"rev"`
	Request string `json:"request"`
}

func (s *Server) apiDeletePerson(c *call, in *revInput) (any, error) {
	id := c.r.PathValue("id")
	return s.apply(c, in.Rev, in.Request, func(t *tree.Tree) (tree.ChangeSet, error) { return t.DeletePerson(id) })
}

// POST /api/families/{id}: whether and when the partners married.
type marriageInput struct {
	Rev     *int64 `json:"rev"`
	Request string `json:"request"`
	Married *bool  `json:"married"`
	// Date of the marriage; {} or absent for "date unknown".
	Date tree.Date `json:"date"`
}

func (s *Server) apiSetMarriage(c *call, in *marriageInput) (any, error) {
	id := c.r.PathValue("id")
	if in.Married == nil {
		return nil, invalidField("married")
	}
	return s.apply(c, in.Rev, in.Request, func(t *tree.Tree) (tree.ChangeSet, error) {
		return t.SetMarriage(id, *in.Married, in.Date)
	})
}

// POST /api/families/{id}/remove: end a relationship, keep both people.
type removeRelationshipInput struct {
	Rev     *int64 `json:"rev"`
	Request string `json:"request"`
	// Person leaves the family in the path, as a partner or as a child.
	Person string `json:"person"`
}

func (s *Server) apiRemoveRelationship(c *call, in *removeRelationshipInput) (any, error) {
	id := c.r.PathValue("id")
	if in.Person == "" {
		return nil, invalidField("person")
	}
	return s.apply(c, in.Rev, in.Request, func(t *tree.Tree) (tree.ChangeSet, error) {
		return t.RemoveFromFamily(id, in.Person)
	})
}

// POST /api/undo: take back the caller's own latest change.
type undoInput struct {
	// Seq is the handle of the change (from its answer, or from
	// lastChange); 0 or absent means "my latest change". There is no
	// "rev": an undo is not made against a revision, the tree checks that
	// the records of the change are untouched since.
	Seq int64 `json:"seq"`
}

func (s *Server) apiUndo(c *call, in *undoInput) (any, error) {
	seq := in.Seq
	if seq == 0 {
		// "My latest change": name it, so that the tree takes back this
		// one or nothing, and the answer can say which it was. (With no
		// change of theirs the tree says what there is to say: nothing
		// to undo, or that it is read-only.)
		if latest, _, ok := s.tree.LatestBy(c.id.Account.ID); ok {
			seq = latest.Seq
		}
	}
	res, err := s.tree.Undo(c.id.Account.ID, seq)
	if err != nil {
		return nil, err
	}
	out := s.change(res)
	out.Undone = seq
	return out, nil
}

// POST /api/tree/start: "start with yourself", the first person of an empty
// tree, linked to the administrator who adds them.
type startInput struct {
	Facts tree.Facts `json:"facts"`
}

func (s *Server) apiStartWithYourself(c *call, in *startInput) (any, error) {
	by := c.id.Actor()
	started, err := s.tree.StartWithYourself(c.id.Account.ID, in.Facts)
	if err != nil {
		return nil, err
	}
	out := s.change(started.Result)
	// The person is in the tree. Linking the account can still fail (a
	// full disk); the answer says so and the link can be set on the
	// account's page.
	uid := started.UID
	_, lerr := s.auth.UpdateAccount(by, c.id.Account.ID, auth.AccountPatch{PersonUID: &uid})
	linked := lerr == nil
	out.Linked = &linked
	if lerr != nil {
		s.log.Warn("api: start with yourself: the new person could not be linked to the account", "err", lerr.Error())
	}
	detail := map[string]string{auditDetailPerson: started.Person, auditDetailLinked: fmt.Sprint(linked)}
	if aerr := s.auth.Audit(by, auditEventTreeStart, auth.OutcomeOK, c.id.Account.ID, detail); aerr != nil {
		s.log.Warn("api: audit entry refused", "event", auditEventTreeStart, "err", aerr)
	}
	return out, nil
}
