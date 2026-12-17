package tree

import (
	"fmt"
	"sort"
	"strings"

	"familytree/internal/gedcom"
)

// Severity of a Problem.
type Severity string

const (
	// SeverityError: the tree cannot be edited safely as it is. Load makes
	// such a tree read-only.
	SeverityError Severity = "error"
	// SeverityWarning: unusual, but nothing depends on it.
	SeverityWarning Severity = "warning"
)

// Problem codes. The user interface chooses its wording by code; Detail is
// an English sentence for logs and for the administrator.
const (
	// A FAMC, FAMS, HUSB, WIFE or CHIL line that points to no record, to a
	// record of the wrong kind, or to nothing at all.
	ProblemDanglingLink = "dangling-link"
	// A link written on one side only: FAMS without the family's HUSB or
	// WIFE line, CHIL without the child's FAMC line, and so on.
	ProblemOneSidedLink = "one-sided-link"
	// The same link twice in one record.
	ProblemDuplicateLink = "duplicate-link"
	// A family with more than two HUSB and WIFE lines.
	ProblemTooManyPartners = "too-many-partners"
	// People who are their own ancestors.
	ProblemCycle = "ancestor-cycle"
	// A person without a _UID line (warning; Repair adds one).
	ProblemMissingUID = "missing-uid"
	// Two people with the same _UID value (warning; Repair renews the
	// later one).
	ProblemDuplicateUID = "duplicate-uid"
	// The list was cut; Detail says how many problems are not shown.
	ProblemMore = "more-problems"
)

// maxProblems caps the list Validate returns, so that a file with a hundred
// thousand broken links does not produce a hundred thousand sentences.
const maxProblems = 500

// Problem is one finding of the validation.
type Problem struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	// Records are the xrefs involved; the first is the record that holds
	// the offending line.
	Records []string `json:"records"`
	Detail  string   `json:"detail"`
}

func (p Problem) String() string { return string(p.Severity) + ": " + p.Detail }

func problem(code string, sev Severity, detail string, records ...string) Problem {
	return Problem{Code: code, Severity: sev, Records: records, Detail: detail}
}

// HasErrors reports whether any problem has severity "error".
func HasErrors(problems []Problem) bool {
	for _, p := range problems {
		if p.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Validate checks the whole tree: every family link exists, points to the
// right kind of record and is written on both sides; no family has more
// than two partners; nobody is their own ancestor; every person has a _UID
// of their own. It returns the problems, errors first, and never panics,
// whatever the document holds.
func (t *Tree) Validate() []Problem {
	ids := append(t.PersonIDs(), t.FamilyIDs()...)
	out := t.linkProblems(ids)
	for _, scc := range t.cycles() {
		shown := scc
		if len(shown) > 12 {
			shown = shown[:12]
		}
		detail := fmt.Sprintf("%d people are their own ancestors: %s", len(scc), strings.Join(shown, ", "))
		if len(scc) == 1 {
			detail = "person " + scc[0] + " is their own parent"
		}
		out = append(out, problem(ProblemCycle, SeverityError, detail, shown...))
	}
	seen := map[string]string{}
	for _, id := range t.PersonIDs() {
		p := t.people[id]
		if p == nil {
			continue
		}
		switch first, dup := seen[p.uid]; {
		case p.uid == "":
			out = append(out, problem(ProblemMissingUID, SeverityWarning, "person "+id+" has no _UID", id))
		case dup:
			out = append(out, problem(ProblemDuplicateUID, SeverityWarning,
				"person "+id+" has the same _UID as "+first, id, first))
		default:
			seen[p.uid] = id
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Severity == SeverityError && out[j].Severity != SeverityError
	})
	if len(out) > maxProblems {
		rest := out[maxProblems:]
		sev := SeverityWarning
		if HasErrors(rest) {
			sev = SeverityError
		}
		out = append(out[:maxProblems:maxProblems],
			problem(ProblemMore, sev, fmt.Sprintf("and %d more problems", len(rest))))
	}
	return out
}

// linkProblems checks the family links of the given records (ids that are
// neither a person nor a family are skipped).
func (t *Tree) linkProblems(ids []string) []Problem {
	var out []Problem
	add := func(code, detail string, records ...string) {
		out = append(out, problem(code, SeverityError, detail, records...))
	}
	for _, id := range ids {
		if p := t.people[id]; p != nil {
			t.personLinkProblems(id, p, add)
		}
		if f := t.families[id]; f != nil {
			t.familyLinkProblems(id, f, add)
		}
	}
	return out
}

func (t *Tree) personLinkProblems(id string, p *person, add func(code, detail string, records ...string)) {
	seenC, seenS := map[string]bool{}, map[string]bool{}
	for _, c := range p.rec.Children() {
		tag := c.Tag()
		if tag != tagFAMC && tag != tagFAMS {
			continue
		}
		fid := c.Pointer()
		if fid == "" {
			add(ProblemDanglingLink, fmt.Sprintf("person %s has a %s line that points to nothing", id, tag), id)
			continue
		}
		f := t.families[fid]
		if f == nil {
			add(ProblemDanglingLink, fmt.Sprintf("person %s: %s points to %s, which is not a family", id, tag, fid), id, fid)
			continue
		}
		if tag == tagFAMC {
			if seenC[fid] {
				add(ProblemDuplicateLink, fmt.Sprintf("person %s is listed twice as a child of family %s", id, fid), id, fid)
				continue
			}
			seenC[fid] = true
			if !f.hasChild(id) {
				add(ProblemOneSidedLink, fmt.Sprintf("person %s names family %s as parents, but the family does not list them as a child", id, fid), id, fid)
			}
		} else {
			if seenS[fid] {
				add(ProblemDuplicateLink, fmt.Sprintf("person %s is listed twice as a partner of family %s", id, fid), id, fid)
				continue
			}
			seenS[fid] = true
			if !f.hasPartner(id) {
				add(ProblemOneSidedLink, fmt.Sprintf("person %s names family %s as their own, but the family does not list them as a partner", id, fid), id, fid)
			}
		}
	}
}

func (t *Tree) familyLinkProblems(id string, f *family, add func(code, detail string, records ...string)) {
	seenP, seenC := map[string]bool{}, map[string]bool{}
	partners := 0
	for _, c := range f.rec.Children() {
		tag := c.Tag()
		if tag != tagHUSB && tag != tagWIFE && tag != tagCHIL {
			continue
		}
		pid := c.Pointer()
		if pid == "" {
			add(ProblemDanglingLink, fmt.Sprintf("family %s has a %s line that points to nothing", id, tag), id)
			continue
		}
		p := t.people[pid]
		if p == nil {
			add(ProblemDanglingLink, fmt.Sprintf("family %s: %s points to %s, which is not a person", id, tag, pid), id, pid)
			continue
		}
		if tag == tagCHIL {
			if seenC[pid] {
				add(ProblemDuplicateLink, fmt.Sprintf("family %s lists child %s twice", id, pid), id, pid)
				continue
			}
			seenC[pid] = true
			if !p.hasFamc(id) {
				add(ProblemOneSidedLink, fmt.Sprintf("family %s lists %s as a child, but the person does not name the family", id, pid), id, pid)
			}
			continue
		}
		partners++
		if seenP[pid] {
			add(ProblemDuplicateLink, fmt.Sprintf("family %s lists partner %s twice", id, pid), id, pid)
			continue
		}
		seenP[pid] = true
		if !p.hasFams(id) {
			add(ProblemOneSidedLink, fmt.Sprintf("family %s lists %s as a partner, but the person does not name the family", id, pid), id, pid)
		}
	}
	if partners > 2 {
		add(ProblemTooManyPartners, fmt.Sprintf("family %s has %d partners; at most two can be shown", id, partners), id)
	}
}

// cycles returns the groups of people who are their own ancestors, each
// group sorted, the groups in file order of their first member. A link
// counts if either side has it, so a one-sided link cannot hide a loop.
//
// It is Tarjan's algorithm for strongly connected components over the
// graph child -> parent family -> partner, with an explicit stack.
func (t *Tree) cycles() [][]string {
	people, _, comp, size := t.components()
	// People are numbered in file order, so each group comes out sorted
	// and the groups in the order of their first member.
	at := map[int]int{}
	var out [][]string
	for i, id := range people {
		c := comp[i]
		if c < 0 || size[c] < 2 {
			continue
		}
		k, ok := at[c]
		if !ok {
			k = len(out)
			at[c] = k
			out = append(out, nil)
		}
		out[k] = append(out[k], id)
	}
	return out
}

// components finds the strongly connected components of the graph that
// cycles describes. Nodes are numbered: people 0 to len(people)-1 (in the
// order of people), families after them; num maps ids to numbers. comp
// gives each node's component (-1 for a family no person leads to) and
// size each component's number of nodes.
func (t *Tree) components() (people []string, num map[string]int, comp, size []int) {
	people = t.PersonIDs()
	fams := t.FamilyIDs()
	num = make(map[string]int, len(people)+len(fams))
	for i, id := range people {
		num[id] = i
	}
	for i, id := range fams {
		num[id] = len(people) + i
	}
	n := len(people) + len(fams)
	adj := make([][]int, n)
	edge := func(from, to string) {
		a, ok1 := num[from]
		b, ok2 := num[to]
		if ok1 && ok2 {
			adj[a] = append(adj[a], b)
		}
	}
	for _, id := range people {
		p := t.people[id]
		if p == nil {
			continue
		}
		for _, f := range p.famc {
			if t.families[f] != nil {
				edge(id, f)
			}
		}
		for _, f := range p.fams {
			if t.families[f] != nil {
				edge(f, id)
			}
		}
	}
	for _, id := range fams {
		f := t.families[id]
		if f == nil {
			continue
		}
		for _, c := range f.children {
			if t.people[c] != nil {
				edge(c, id)
			}
		}
		for _, p := range f.partners {
			if t.people[p.id] != nil {
				edge(id, p.id)
			}
		}
	}

	const unvisited = -1
	comp = make([]int, n)
	for i := range comp {
		comp[i] = -1
	}
	index := make([]int, n)
	low := make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = unvisited
	}
	type frame struct{ v, next int }
	var (
		counter int
		stack   []int
	)
	for root := 0; root < len(people); root++ {
		if index[root] != unvisited {
			continue
		}
		call := []frame{{v: root}}
		index[root], low[root] = counter, counter
		counter++
		stack = append(stack, root)
		onStack[root] = true
		for len(call) > 0 {
			fr := &call[len(call)-1]
			v := fr.v
			if fr.next < len(adj[v]) {
				w := adj[v][fr.next]
				fr.next++
				switch {
				case index[w] == unvisited:
					index[w], low[w] = counter, counter
					counter++
					stack = append(stack, w)
					onStack[w] = true
					call = append(call, frame{v: w})
				case onStack[w] && index[w] < low[v]:
					low[v] = index[w]
				}
				continue
			}
			call = call[:len(call)-1]
			if len(call) > 0 {
				if parent := call[len(call)-1].v; low[v] < low[parent] {
					low[parent] = low[v]
				}
			}
			if low[v] != index[v] {
				continue
			}
			c := len(size)
			size = append(size, 0)
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp[w] = c
				size[c]++
				if w == v {
					break
				}
			}
		}
	}
	return people, num, comp, size
}

// wouldCycle reports whether making every one of parents a parent of every
// one of children would close a loop: that is so exactly when one of the
// children is already one of the parents or an ancestor of one. It returns
// the person where the loop closes.
func (t *Tree) wouldCycle(parents, children []string) (string, bool) {
	if len(parents) == 0 || len(children) == 0 {
		return "", false
	}
	target := make(map[string]bool, len(children))
	for _, c := range children {
		target[c] = true
	}
	seen := map[string]bool{}
	queue := append([]string(nil), parents...)
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if target[id] {
			return id, true
		}
		p := t.people[id]
		if p == nil {
			continue
		}
		for _, fid := range p.famc {
			f := t.families[fid]
			if f == nil {
				continue
			}
			for _, pl := range f.partners {
				if !seen[pl.id] {
					queue = append(queue, pl.id)
				}
			}
		}
	}
	return "", false
}

// isRecord reports whether xref is a record with the tag.
func isRecord(doc *gedcom.Document, xref, tag string) bool {
	rec := doc.Record(xref)
	return rec != nil && rec.Tag() == tag
}
