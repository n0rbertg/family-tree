package tree

import (
	"sort"
	"strconv"
	"strings"

	"familytree/internal/gedcom"
)

// CanonicalDump returns the content of the tree in a form that does not
// depend on xref numbers or on the order of the records: two files that
// describe the same people, families and other records, however another
// program renumbered or reordered them, give the same dump. It is how an
// export is compared with its re-import, and a restored backup with the
// original.
//
// People are identified by their _UID. Every other record (family, note,
// source, ...) is identified by its content, in which pointers to people
// are replaced by the person's _UID and pointers to other records by that
// record's content hash. The dump lists the people sorted by _UID, then the
// other records sorted by tag and content. The lines inside a record keep
// their order: it carries meaning (the first NAME, the order of children).
// HEAD, TRLR and the submitter record HEAD points to are left out; they
// describe the file, not the tree.
func (t *Tree) CanonicalDump() []byte {
	c := &canon{t: t, keys: map[string]string{}, busy: map[string]bool{}}
	skip := map[string]bool{}
	if p := t.doc.Head().Child("SUBM"); p != nil {
		skip[p.Pointer()] = true
	}
	var people, others []string
	for _, rec := range t.doc.Records() {
		id := rec.Xref()
		switch {
		case id == "" || skip[id]:
		case rec.Tag() == tagINDI:
			people = append(people, c.text(rec, c.key(id)))
		default:
			others = append(others, c.text(rec, rec.Tag()))
		}
	}
	sort.Strings(people)
	sort.Strings(others)
	var b strings.Builder
	for _, s := range people {
		b.WriteString(s)
	}
	for _, s := range others {
		b.WriteString(s)
	}
	return []byte(b.String())
}

type canon struct {
	t    *Tree
	keys map[string]string
	busy map[string]bool
}

// key returns the name a record goes by in the dump.
func (c *canon) key(xref string) string {
	if k, ok := c.keys[xref]; ok {
		return k
	}
	rec := c.t.doc.Record(xref)
	var k string
	switch {
	case rec == nil:
		k = "missing"
	case rec.Tag() == tagINDI && c.t.people[xref] != nil && c.t.people[xref].uid != "" && c.t.uids[c.t.people[xref].uid] == xref:
		k = "uid:" + c.t.people[xref].uid
	case c.busy[xref]:
		// Records that point at each other in a ring (not people or
		// families: those are linked through _UIDs).
		return "ring"
	default:
		c.busy[xref] = true
		k = strings.ToLower(rec.Tag()) + ":" + hashOf([]byte(c.text(rec, rec.Tag())))
		delete(c.busy, xref)
	}
	c.keys[xref] = k
	return k
}

// text writes a record with its xref replaced by name and every pointer by
// the key of its target.
func (c *canon) text(rec *gedcom.Node, name string) string {
	var b strings.Builder
	b.WriteString("0 @")
	b.WriteString(name)
	b.WriteString("@ ")
	b.WriteString(rec.Tag())
	if v := rec.Value(); v != "" {
		b.WriteByte(' ')
		b.WriteString(v)
	}
	b.WriteByte('\n')
	type item struct {
		n     *gedcom.Node
		level int
	}
	var stack []item
	push := func(n *gedcom.Node, level int) {
		kids := n.Children()
		for i := len(kids) - 1; i >= 0; i-- {
			stack = append(stack, item{kids[i], level})
		}
	}
	push(rec, 1)
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		b.WriteString(strconv.Itoa(it.level))
		b.WriteByte(' ')
		b.WriteString(it.n.Tag())
		switch target := it.n.Pointer(); {
		case target != "" && it.n.Tag() != tagUID:
			b.WriteString(" @")
			b.WriteString(c.key(target))
			b.WriteByte('@')
		case it.n.Value() != "":
			b.WriteByte(' ')
			b.WriteString(it.n.Value())
		}
		b.WriteByte('\n')
		push(it.n, it.level+1)
	}
	return b.String()
}
