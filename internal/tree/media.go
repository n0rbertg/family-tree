package tree

import (
	"sort"
	"strings"

	"familytree/internal/gedcom"
)

// Photos are referenced the GEDCOM 5.5.1 way, inline under the person:
//
//	1 OBJE
//	2 FILE media/<64 hex>.jpg
//	3 FORM jpg
//	2 _PRIM Y            on the main photo, which is also the first OBJE
//
// The media id is the name of the file in the media folder without ".jpg".
// A link to an OBJE record ("1 OBJE @M1@"), as other programs write it, is
// read the same way. The file itself is never opened here.

// mediaDir is the folder name written in front of a media id.
const mediaDir = "media/"

// ValidMediaID reports whether id has the form of a media id: 64 lower-case
// hexadecimal digits.
func ValidMediaID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// mediaID returns the media id a FILE value names, or "". Only the file
// name counts, so a path that another program rewrote
// ("C:\export\media\<id>.jpg") still finds its photo.
func mediaID(file string) string {
	s := strings.TrimSpace(file)
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	if len(s) != 64+4 || !strings.EqualFold(s[64:], ".jpg") {
		return ""
	}
	if id := strings.ToLower(s[:64]); ValidMediaID(id) {
		return id
	}
	return ""
}

// mediaIn returns the media ids mentioned anywhere in a record, each once,
// in file order. A record may hold any number of FILE lines (an imported
// one held 100,000), so the ids seen are kept in a set, not looked up in
// the list.
func mediaIn(rec *gedcom.Node) []string {
	var out []string
	var seen map[string]struct{}
	walk(rec, func(c *gedcom.Node) {
		if c.Tag() != tagFILE {
			return
		}
		id := mediaID(c.Text())
		if id == "" {
			return
		}
		if seen == nil {
			seen = map[string]struct{}{}
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	})
	return out
}

// MediaReferenced reports whether any record of the tree still mentions the
// media id. A photo file may leave the media folder only when this is false.
func (t *Tree) MediaReferenced(id string) bool { return t.media[id] > 0 }

// MediaIDs returns every media id the tree mentions, sorted.
func (t *Tree) MediaIDs() []string {
	out := make([]string, 0, len(t.media))
	for id := range t.media {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Photo is one photo of a person.
type Photo struct {
	ID   string `json:"id"`
	Main bool   `json:"main"`
}

// photoRef is a level-1 OBJE line of a person that leads to a media id.
type photoRef struct {
	id     string
	line   *gedcom.Node
	record string // the OBJE record the line points to, "" for an inline photo
	prim   bool
}

func isYes(n *gedcom.Node) bool {
	return n != nil && strings.EqualFold(strings.TrimSpace(n.Text()), "Y")
}

func firstMedia(n *gedcom.Node) string {
	for _, f := range n.ChildrenWithTag(tagFILE) {
		if id := mediaID(f.Text()); id != "" {
			return id
		}
	}
	return ""
}

// photoRefs returns the person's photos in file order, each id once.
func (t *Tree) photoRefs(rec *gedcom.Node) []photoRef {
	var out []photoRef
	seen := map[string]bool{}
	for _, line := range rec.ChildrenWithTag(tagOBJE) {
		ref := photoRef{line: line, prim: isYes(line.Child(tagPRIM))}
		if target := line.Pointer(); target != "" {
			obje := t.doc.Record(target)
			if obje == nil || obje.Tag() != tagOBJE {
				continue
			}
			ref.record = target
			ref.id = firstMedia(obje)
			ref.prim = ref.prim || isYes(obje.Child(tagPRIM))
		} else {
			ref.id = firstMedia(line)
		}
		if ref.id == "" || seen[ref.id] {
			continue
		}
		seen[ref.id] = true
		out = append(out, ref)
	}
	return out
}

// mainPhoto returns the index of the main photo among refs: the first one
// marked _PRIM Y, else the first; -1 without photos.
func mainPhoto(refs []photoRef) int {
	for i, r := range refs {
		if r.prim {
			return i
		}
	}
	if len(refs) > 0 {
		return 0
	}
	return -1
}

func (t *Tree) photosOf(rec *gedcom.Node) []Photo {
	refs := t.photoRefs(rec)
	out := make([]Photo, 0, len(refs))
	main := mainPhoto(refs)
	for i, r := range refs {
		out = append(out, Photo{ID: r.id, Main: i == main})
	}
	return out
}

// AddPhoto references a photo from a person. The first photo of a person
// becomes the main photo. The file must already be in the media folder;
// that is the media layer's business.
func (t *Tree) AddPhoto(personID, id string) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(personID)
	if err != nil {
		return ChangeSet{}, err
	}
	if !ValidMediaID(id) {
		return ChangeSet{}, errf(ErrInvalid, "not a media id")
	}
	refs := t.photoRefs(p.rec)
	for _, r := range refs {
		if r.id == id {
			return ChangeSet{}, errf(ErrAlreadyLinked, "%s already has this photo", personID)
		}
	}
	x := t.begin("add-photo")
	x.person = personID
	rec := x.edit(personID)
	obje := gedcom.NewNode(tagOBJE)
	obje.AddText(tagFILE, mediaDir+id+".jpg", gedcom.FieldLine).AddText(tagFORM, "jpg", gedcom.FieldLine)
	if len(refs) == 0 {
		obje.AddText(tagPRIM, "Y", gedcom.FieldLine)
	}
	insertRanked(rec, obje, indiRank)
	return x.finish()
}

// setPrim makes sure an OBJE line carries (or does not carry) "_PRIM Y".
func setPrim(line *gedcom.Node, on bool) {
	cur := line.Child(tagPRIM)
	switch {
	case on && cur == nil:
		line.AddText(tagPRIM, "Y", gedcom.FieldLine)
	case on && !isYes(cur):
		cur.SetText("Y", gedcom.FieldLine)
	case !on && cur != nil:
		line.RemoveAll(tagPRIM)
	}
}

// SetMainPhoto makes one of the person's photos the main one: its OBJE line
// moves in front of the person's other OBJE lines and is the only one
// marked "_PRIM Y".
func (t *Tree) SetMainPhoto(personID, id string) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(personID)
	if err != nil {
		return ChangeSet{}, err
	}
	found := false
	for _, r := range t.photoRefs(p.rec) {
		found = found || r.id == id
	}
	if !found {
		return ChangeSet{}, errf(ErrNotLinked, "%s has no such photo", personID)
	}
	x := t.begin("set-main-photo")
	x.person = personID
	rec := x.edit(personID)
	var target *gedcom.Node
	for _, r := range t.photoRefs(rec) {
		if r.id == id {
			target = r.line
		}
	}
	for _, line := range rec.ChildrenWithTag(tagOBJE) {
		setPrim(line, line == target)
	}
	if first := rec.Child(tagOBJE); first != target {
		pos := rec.Index(first)
		rec.Remove(target)
		rec.Insert(pos, target)
	}
	return x.finish()
}

// OrderPhotos puts a person's photos in the order of ids, which must name
// every photo of the person exactly once (ErrInvalid otherwise). The first
// becomes the main photo: the only one marked "_PRIM Y". The photos' OBJE
// lines change places among themselves only; every other line of the
// record (an OBJE line that leads to no photo of this application, a
// second line for the same photo) stays where it is. Sending the order the
// photos already have changes nothing.
func (t *Tree) OrderPhotos(personID string, ids []string) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(personID)
	if err != nil {
		return ChangeSet{}, err
	}
	refs := t.photoRefs(p.rec)
	if len(ids) != len(refs) {
		return ChangeSet{}, errf(ErrInvalid, "%d photos named, %s has %d", len(ids), personID, len(refs))
	}
	have := map[string]bool{}
	for _, r := range refs {
		have[r.id] = true
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !have[id] || seen[id] {
			return ChangeSet{}, errf(ErrInvalid, "the order does not name each photo of %s once", personID)
		}
		seen[id] = true
	}
	x := t.begin("order-photos")
	x.person = personID
	rec := x.edit(personID)
	refs = t.photoRefs(rec)
	lines := map[string]*gedcom.Node{}
	slot := map[*gedcom.Node]bool{}
	for _, r := range refs {
		lines[r.id] = r.line
		slot[r.line] = true
	}
	// The photo lines' places, in file order, get the lines in the new
	// order: the record is taken apart and put together again in one pass
	// (moving the lines one by one costs a pass over the record each).
	all := rec.Children()
	rec.RemoveFunc(func(*gedcom.Node) bool { return true })
	next := 0
	for _, c := range all {
		if slot[c] {
			c = lines[ids[next]]
			next++
		}
		rec.Add(c)
	}
	for i, id := range ids {
		setPrim(lines[id], i == 0)
	}
	return x.finish()
}

// RemovePhoto removes a photo from a person. If it was the main photo, the
// next one takes its place. ChangeSet.ReleasedMedia names the id when nobody
// else references the photo, so the file can go to the trash.
func (t *Tree) RemovePhoto(personID, id string) (ChangeSet, error) {
	if t.readOnly {
		return ChangeSet{}, ErrReadOnly
	}
	p, err := t.mustPerson(personID)
	if err != nil {
		return ChangeSet{}, err
	}
	found := false
	for _, r := range t.photoRefs(p.rec) {
		found = found || r.id == id
	}
	if !found {
		return ChangeSet{}, errf(ErrNotLinked, "%s has no such photo", personID)
	}
	x := t.begin("remove-photo")
	x.person = personID
	rec := x.edit(personID)
	// Every line that leads to the id goes, also a second one that
	// photoRefs leaves out as a duplicate; the lines go in one pass, and
	// each OBJE record they led to is looked at once, however many there
	// are.
	var records []string
	seen := map[string]bool{}
	drop := map[*gedcom.Node]bool{}
	for _, line := range rec.ChildrenWithTag(tagOBJE) {
		target := line.Pointer()
		switch {
		case target == "" && firstMedia(line) == id:
			drop[line] = true
		case target != "":
			if obje := t.doc.Record(target); obje != nil && obje.Tag() == tagOBJE && firstMedia(obje) == id {
				drop[line] = true
				if !seen[target] {
					seen[target] = true
					records = append(records, target)
				}
			}
		}
	}
	rec.RemoveFunc(func(c *gedcom.Node) bool { return drop[c] })
	if len(records) > 0 {
		// The records nobody else points to go too.
		d := x.deleter(records...)
		d.drop(records)
		d.flush()
	}
	if rest := t.photoRefs(rec); len(rest) > 0 {
		marked := false
		for _, r := range rest {
			marked = marked || r.prim
		}
		if !marked {
			setPrim(rest[0].line, true)
		}
	}
	return x.finish()
}
