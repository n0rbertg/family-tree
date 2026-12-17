package tree

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"

	"familytree/internal/store"
)

// Xref prefixes of the records this application creates.
const (
	prefixPerson = "I"
	prefixFamily = "F"
)

// Counters hold, per xref prefix ("I", "F"), the highest number that was
// ever given out or seen in the file. A new record gets the next number, so
// an identifier is never used twice: not after the record was deleted, and,
// because the counters are stored outside the tree file, not after a
// restart either. Existing records are never renumbered.
type Counters map[string]int

// Clone returns a copy.
func (c Counters) Clone() Counters {
	out := make(Counters, len(c))
	for k, v := range c {
		out[k] = v
	}
	return out
}

func (c Counters) equal(o Counters) bool {
	if len(c) != len(o) {
		return false
	}
	for k, v := range c {
		if ov, ok := o[k]; !ok || ov != v {
			return false
		}
	}
	return true
}

// Counters returns a copy of the tree's counters, to be persisted.
func (t *Tree) Counters() Counters { return t.counters.Clone() }

// nextXref gives out the next identifier for a prefix. The loop is a second
// line of defence: Load raises the counters above everything in the
// document, so the first candidate is normally free.
func (t *Tree) nextXref(prefix string) string {
	for {
		t.counters[prefix]++
		xref := prefix + strconv.Itoa(t.counters[prefix])
		if t.doc.Record(xref) == nil {
			return xref
		}
	}
}

// CountersFile is where SaveCounters keeps the counters in the data folder.
const CountersFile = store.DirState + "/xref.json"

// LoadCounters reads the persisted counters; a data folder without the file
// gives empty counters (Load then seeds them from the document).
func LoadCounters(s *store.Store) (Counters, error) {
	c := Counters{}
	if _, err := s.LoadJSON(CountersFile, &c); err != nil {
		return nil, err
	}
	for prefix, n := range c {
		if n < 0 {
			c[prefix] = 0
		}
	}
	return c, nil
}

// SaveCounters persists the counters. Save them before the tree file: if
// the process dies in between, the worst case is a skipped number, never a
// reused one.
func SaveCounters(s *store.Store, c Counters) error {
	if c == nil {
		c = Counters{}
	}
	return s.SaveJSON(CountersFile, c)
}

// randomUID returns a random (version 4) UUID in the usual spelling, the
// value of a new person's _UID line.
func randomUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on the platforms we run on; a tree
		// without unique ids would be worse than a crash.
		panic("tree: no random numbers: " + err.Error())
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}
