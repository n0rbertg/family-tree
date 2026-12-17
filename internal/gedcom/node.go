package gedcom

import (
	"fmt"
	"strings"
)

// Node is one GEDCOM line together with the lines below it. A level-0 node
// is a record. The level is not stored: it is the depth of the node in its
// tree, so a subtree can be moved or copied without rewriting it.
//
// The fields are private on purpose. A Node can only come from Parse,
// ParseRecord or Import, which check every line, or from the constructors and
// setters below, which run every value through the value encoder (see Clean
// and SetText). There is no way to put unchecked bytes into a line, which is
// what keeps a name such as "X\n0 @I9@ INDI" from becoming a record.
type Node struct {
	xref, tag, value string
	// delim: the line had its delimiter but no value ("1 BIRT "). Kept so
	// that such a line is written back byte for byte.
	delim    bool
	parent   *Node
	children []*Node
}

// NewNode returns a line with a tag and no value, such as "1 BIRT".
// It panics if tag is not a valid tag: tags are constants in the calling
// code, never user input.
func NewNode(tag string) *Node {
	if !ValidTag(tag) {
		panic(fmt.Sprintf("gedcom: invalid tag %q", tag))
	}
	return &Node{tag: tag}
}

// NewText returns a line holding text, encoded as SetText does.
// It panics on an invalid tag.
func NewText(tag, text string, f Field) *Node {
	n := NewNode(tag)
	n.SetText(text, f)
	return n
}

// NewPointer returns a line pointing to a record, e.g. NewPointer("FAMS",
// "F3") for "1 FAMS @F3@". It panics on an invalid tag and returns an error
// for an invalid xref.
func NewPointer(tag, xref string) (*Node, error) {
	n := NewNode(tag)
	if err := n.SetPointer(xref); err != nil {
		return nil, err
	}
	return n, nil
}

// NewRecord returns a level-0 line "0 @xref@ TAG". It panics on an invalid
// tag and returns an error for an invalid xref.
func NewRecord(xref, tag string) (*Node, error) {
	n := NewNode(tag)
	if !ValidXref(xref) {
		return nil, fmt.Errorf("gedcom: invalid xref %q", xref)
	}
	n.xref = xref
	return n, nil
}

// Tag returns the tag of the line, e.g. "NAME".
func (n *Node) Tag() string { return n.tag }

// Xref returns the identifier of a record without its @ signs, e.g. "I12",
// or "" for a line that defines none.
func (n *Node) Xref() string { return n.xref }

// Value returns the value exactly as it stands on the line: still escaped
// (@@), without the CONC and CONT lines below it. Use Text for the text a
// person typed and Pointer for a link.
func (n *Node) Value() string { return n.value }

// Pointer returns the xref the line points to ("F3" for "1 FAMS @F3@"), or
// "" when the value is not a pointer. Spaces around the pointer, which some
// programs write, are ignored.
func (n *Node) Pointer() string {
	v := n.value
	if len(v) > 0 && (isWS(v[0]) || isWS(v[len(v)-1])) {
		v = strings.Trim(v, " \t")
	}
	return pointerTarget(v)
}

// Text returns the decoded text of the line: its value followed by its CONC
// and CONT lines (a CONT starts a new line of text), with "@@" turned back
// into "@". It is the inverse of SetText.
func (n *Node) Text() string {
	plain := !strings.Contains(n.value, "@@")
	joined := true
	for _, c := range n.children {
		if c.tag == tagCONC || c.tag == tagCONT {
			joined = false
			break
		}
	}
	if joined {
		if plain {
			return n.value
		}
		return unescape(n.value)
	}
	var b strings.Builder
	b.WriteString(n.value)
	for _, c := range n.children {
		switch c.tag {
		case tagCONC:
			b.WriteString(c.value)
		case tagCONT:
			b.WriteByte('\n')
			b.WriteString(c.value)
		}
	}
	return unescape(b.String())
}

// Parent returns the line above this one, or nil for a record and for a node
// that is not attached to anything.
func (n *Node) Parent() *Node { return n.parent }

// Len returns the number of lines directly below this one.
func (n *Node) Len() int { return len(n.children) }

// Children returns the lines directly below this one, in file order. The
// slice is a copy: changing it does not change the node.
func (n *Node) Children() []*Node {
	if len(n.children) == 0 {
		return nil
	}
	out := make([]*Node, len(n.children))
	copy(out, n.children)
	return out
}

// Child returns the first line directly below this one that has the tag, or
// nil. With more tags it walks down: Child("BIRT", "DATE") is the DATE of the
// first BIRT.
func (n *Node) Child(tags ...string) *Node {
	cur := n
	for _, tag := range tags {
		var next *Node
		for _, c := range cur.children {
			if c.tag == tag {
				next = c
				break
			}
		}
		if next == nil {
			return nil
		}
		cur = next
	}
	if cur == n {
		return nil
	}
	return cur
}

// ChildText returns Child(tags...).Text(), or "" when there is no such line.
func (n *Node) ChildText(tags ...string) string {
	if c := n.Child(tags...); c != nil {
		return c.Text()
	}
	return ""
}

// ChildrenWithTag returns every line directly below this one that has the
// tag, in file order.
func (n *Node) ChildrenWithTag(tag string) []*Node {
	var out []*Node
	for _, c := range n.children {
		if c.tag == tag {
			out = append(out, c)
		}
	}
	return out
}

// Index returns the position of child among the lines directly below this
// one, or -1.
func (n *Node) Index(child *Node) int {
	for i, c := range n.children {
		if c == child {
			return i
		}
	}
	return -1
}

// SetText stores text as the value of the line, replacing its CONC and CONT
// lines and leaving every other line below it alone. The text first goes
// through Clean(text, f); the result is escaped and wrapped so that no line
// is longer than MaxLineLen. Afterwards Text() returns Clean(text, f).
//
// When the line already holds exactly that text nothing is rewritten (the
// existing wrapping stays byte for byte) and SetText returns false.
func (n *Node) SetText(text string, f Field) (changed bool) {
	clean := Clean(text, f)
	if n.Pointer() == "" && n.Text() == clean {
		return false
	}
	prefix := 2 + 1 + len(n.tag) + 1
	if n.xref != "" {
		prefix += len(n.xref) + 3
	}
	first, rest := encodeText(clean, wrapLen-prefix, wrapLen-(2+1+len(tagCONT)+1))
	kept := make([]*Node, 0, len(rest)+len(n.children))
	for _, piece := range rest {
		kept = append(kept, &Node{tag: piece.tag, value: piece.value, parent: n})
	}
	for _, c := range n.children {
		if c.tag == tagCONC || c.tag == tagCONT {
			c.parent = nil
			continue
		}
		kept = append(kept, c)
	}
	n.value, n.delim, n.children = first, false, kept
	return true
}

// SetPointer makes the line point to a record: its value becomes "@xref@".
// CONC and CONT lines below it are removed.
func (n *Node) SetPointer(xref string) error {
	if !ValidXref(xref) {
		return fmt.Errorf("gedcom: invalid xref %q", xref)
	}
	n.value, n.delim = "@"+xref+"@", false
	n.removeWhere(func(c *Node) bool { return c.tag == tagCONC || c.tag == tagCONT })
	return nil
}

// Add appends child below this line and returns child. It panics if child
// already has a parent or if it is this node or one of its ancestors: a node
// lives in one place (use Clone for a copy).
func (n *Node) Add(child *Node) *Node {
	return n.Insert(len(n.children), child)
}

// AddText appends a new line holding text and returns it; see NewText.
func (n *Node) AddText(tag, text string, f Field) *Node {
	return n.Add(NewText(tag, text, f))
}

// AddPointer appends a new line pointing to a record and returns it.
func (n *Node) AddPointer(tag, xref string) (*Node, error) {
	c, err := NewPointer(tag, xref)
	if err != nil {
		return nil, err
	}
	return n.Add(c), nil
}

// Insert puts child below this line at position i (0 = first; Len() = last;
// out-of-range positions are clamped) and returns child. It panics like Add.
func (n *Node) Insert(i int, child *Node) *Node {
	if child == nil {
		panic("gedcom: nil node")
	}
	if child.parent != nil {
		panic("gedcom: node already has a parent")
	}
	for a := n; a != nil; a = a.parent {
		if a == child {
			panic("gedcom: node cannot be placed below itself")
		}
	}
	if i < 0 {
		i = 0
	}
	if i > len(n.children) {
		i = len(n.children)
	}
	n.children = append(n.children, nil)
	copy(n.children[i+1:], n.children[i:])
	n.children[i] = child
	child.parent = n
	return child
}

// InsertAll puts the children below this line at position i, in their
// order, in one go (inserting thousands one by one moves the lines behind
// them each time). Positions are clamped and it panics like Insert, before
// changing anything.
func (n *Node) InsertAll(i int, children []*Node) {
	seen := make(map[*Node]bool, len(children))
	for _, child := range children {
		if child == nil {
			panic("gedcom: nil node")
		}
		if child.parent != nil || seen[child] {
			panic("gedcom: node already has a parent")
		}
		seen[child] = true
		for a := n; a != nil; a = a.parent {
			if a == child {
				panic("gedcom: node cannot be placed below itself")
			}
		}
	}
	if i < 0 {
		i = 0
	}
	if i > len(n.children) {
		i = len(n.children)
	}
	out := make([]*Node, 0, len(n.children)+len(children))
	out = append(out, n.children[:i]...)
	out = append(out, children...)
	out = append(out, n.children[i:]...)
	for _, child := range children {
		child.parent = n
	}
	n.children = out
}

// Remove detaches child from this line and reports whether it was there.
// The removed node keeps its own subtree and can be added elsewhere.
func (n *Node) Remove(child *Node) bool {
	i := n.Index(child)
	if i < 0 {
		return false
	}
	copy(n.children[i:], n.children[i+1:])
	n.children[len(n.children)-1] = nil
	n.children = n.children[:len(n.children)-1]
	child.parent = nil
	return true
}

// RemoveAll detaches every line with the tag directly below this one and
// returns how many there were.
func (n *Node) RemoveAll(tag string) int {
	return n.removeWhere(func(c *Node) bool { return c.tag == tag })
}

// RemoveFunc detaches every line directly below this one for which drop
// returns true, in one pass, and returns how many there were.
func (n *Node) RemoveFunc(drop func(*Node) bool) int {
	return n.removeWhere(drop)
}

func (n *Node) removeWhere(drop func(*Node) bool) int {
	kept := n.children[:0]
	removed := 0
	for _, c := range n.children {
		if drop(c) {
			c.parent = nil
			removed++
			continue
		}
		kept = append(kept, c)
	}
	for i := len(kept); i < len(n.children); i++ {
		n.children[i] = nil
	}
	n.children = kept
	return removed
}

// Clone returns a deep copy of the node and everything below it. The copy
// has no parent.
func (n *Node) Clone() *Node {
	c := &Node{xref: n.xref, tag: n.tag, value: n.value, delim: n.delim}
	if len(n.children) > 0 {
		c.children = make([]*Node, len(n.children))
		for i, ch := range n.children {
			cc := ch.Clone()
			cc.parent = c
			c.children[i] = cc
		}
	}
	return c
}

// String returns the node and everything below it as GEDCOM text, numbered
// as if the node were a record (level 0), each line ending in a newline. For
// a record this is exactly its bytes in Document.Serialize; ParseRecord is
// the inverse. The change journal stores records in this form.
func (n *Node) String() string {
	return string(n.appendTo(nil, 0))
}

// Equal reports whether two nodes serialize to the same text.
func (n *Node) Equal(o *Node) bool {
	if n == nil || o == nil {
		return n == o
	}
	if n.xref != o.xref || n.tag != o.tag || n.value != o.value ||
		(n.value == "" && n.delim != o.delim) || len(n.children) != len(o.children) {
		return false
	}
	for i := range n.children {
		if !n.children[i].Equal(o.children[i]) {
			return false
		}
	}
	return true
}

func (n *Node) appendTo(buf []byte, level int) []byte {
	buf = appendLine(buf, level, n)
	for _, c := range n.children {
		buf = c.appendTo(buf, level+1)
	}
	return buf
}

// walk calls fn for n and every node below it, parents first.
func (n *Node) walk(level int, fn func(n *Node, level int)) {
	fn(n, level)
	for _, c := range n.children {
		c.walk(level+1, fn)
	}
}
