package gedcom

// SplitXref splits an xref made of a letter prefix and a number, the form
// this application and most programs use: "I12" gives ("I", 12, true),
// "F0007" gives ("F", 7, true), "42" gives ("", 42, true). Xrefs of any
// other shape ("I12a", a UUID) give ok == false.
func SplitXref(xref string) (prefix string, number int, ok bool) {
	i := 0
	for i < len(xref) {
		c := xref[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_') {
			break
		}
		i++
	}
	num := xref[i:]
	if num == "" || len(num) > 15 {
		return "", 0, false
	}
	for j := 0; j < len(num); j++ {
		if num[j] < '0' || num[j] > '9' {
			return "", 0, false
		}
		number = number*10 + int(num[j]-'0')
	}
	return xref[:i], number, true
}

// xrefNumbers returns, per prefix, the highest number in use: in the xref of
// a record or in a pointer to one, even a dangling pointer.
func xrefNumbers(recs []*Node) map[string]int {
	high := map[string]int{}
	note := func(x string) {
		if p, n, ok := SplitXref(x); ok {
			if cur, has := high[p]; !has || n > cur {
				high[p] = n
			}
		}
	}
	for _, r := range recs {
		r.walk(0, func(n *Node, _ int) {
			if n.xref != "" {
				note(n.xref)
			}
			if len(n.value) >= 3 {
				if t := n.Pointer(); t != "" {
					note(t)
				}
			}
		})
	}
	return high
}

// XrefNumbers returns, for every xref prefix in the document, the highest
// number in use: {"I": 2000, "F": 731, "M": 12, ...}. Both records and
// pointers count, so a pointer left behind by a deleted record still blocks
// its number.
//
// The tree layer keeps a persisted counter per prefix and never hands out a
// number twice. After loading or importing a file it raises each counter to
// at least the value given here; the next record is then prefix + (n+1).
// The whole document is walked on every call.
func (d *Document) XrefNumbers() map[string]int {
	return xrefNumbers(d.records)
}

// HighestXref returns the highest number in use for one prefix, 0 if there
// is none; see XrefNumbers.
func (d *Document) HighestXref(prefix string) int {
	return xrefNumbers(d.records)[prefix]
}
