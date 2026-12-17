package tree

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"familytree/internal/gedcom"
)

// largeFamily is a GEDCOM file with one family of n children. With
// oneSided, the children name the family (FAMC) but the family does not
// list them (no CHIL lines): Repair has to add n lines to one record.
func largeFamily(n int, oneSided bool) []byte {
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n")
	b.WriteString("0 @P1@ INDI\n1 NAME Ferenc /Kerekes/\n1 SEX M\n1 FAMS @F1@\n")
	b.WriteString("0 @P2@ INDI\n1 NAME Ilona /Szűcs/\n1 SEX F\n1 FAMS @F1@\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "0 @C%d@ INDI\n1 NAME Gyermek%d /Kerekes/\n1 FAMC @F1@\n", i, i)
	}
	b.WriteString("0 @F1@ FAM\n1 HUSB @P1@\n1 WIFE @P2@\n")
	if !oneSided {
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "1 CHIL @C%d@\n", i)
		}
	}
	b.WriteString("0 TRLR\n")
	return []byte(b.String())
}

// manyPartners is a GEDCOM file with one family that lists n people as
// its partners (HUSB), each of whom names it (FAMS), and every child twice.
func manyPartners(n int) []byte {
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "0 @P%d@ INDI\n1 NAME Ferenc%d /Kerekes/\n1 SEX M\n1 FAMS @F1@\n", i, i)
	}
	b.WriteString("0 @C1@ INDI\n1 NAME Ilona /Kerekes/\n1 FAMC @F1@\n")
	b.WriteString("0 @F1@ FAM\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "1 HUSB @P%d@\n1 CHIL @C1@\n", i)
	}
	b.WriteString("0 TRLR\n")
	return []byte(b.String())
}

// importLoadRepair is what an import's analysis does with the tree.
func importLoadRepair(t *testing.T, raw []byte) (time.Duration, *Tree) {
	t.Helper()
	start := time.Now()
	doc, _, err := gedcom.Import(raw)
	if err != nil {
		t.Fatal(err)
	}
	tr := Load(doc, Options{UID: seqUID(), Now: testNow})
	if _, _, err := tr.Repair(); err != nil {
		t.Fatal(err)
	}
	if !tr.Writable() {
		t.Fatalf("not writable: %v", tr.Problems()[:1])
	}
	return time.Since(start), tr
}

// TestLargeFamilyIsNotQuadratic: one family with tens of thousands of
// children, a file well within every import limit, used to keep the
// server's CPU busy for minutes (every child was looked up in a list of all
// children). Eight times the children must take about eight times as long,
// not sixty-four.
func TestLargeFamilyIsNotQuadratic(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	for _, oneSided := range []bool{false, true} {
		t.Run(fmt.Sprintf("oneSided=%v", oneSided), func(t *testing.T) {
			small, _ := importLoadRepair(t, largeFamily(5_000, oneSided))
			big, tr := importLoadRepair(t, largeFamily(40_000, oneSided))
			if f := tr.families["F1"]; f == nil || len(f.children) != 40_000 {
				t.Fatalf("family F1 not as expected")
			}
			t.Logf("5,000 children: %v; 40,000 children: %v (ratio %.1f)", small, big, float64(big)/float64(small))
			// Linear is 8; quadratic was 64. Small runs are noisy, hence
			// the room, and an absolute bound besides.
			if big > 24*small+2*time.Second || big > 90*time.Second {
				t.Fatalf("40,000 children took %v, 5,000 took %v: not linear", big, small)
			}
		})
	}
	t.Run("manyPartners", func(t *testing.T) {
		small, _ := importLoadRepair(t, manyPartners(5_000))
		big, tr := importLoadRepair(t, manyPartners(40_000))
		if f := tr.families["F1"]; f == nil || len(f.partners) != 2 || len(f.children) != 1 {
			t.Fatalf("family F1 not repaired as expected")
		}
		t.Logf("5,000 partners: %v; 40,000 partners: %v (ratio %.1f)", small, big, float64(big)/float64(small))
		if big > 24*small+2*time.Second || big > 90*time.Second {
			t.Fatalf("40,000 partners took %v, 5,000 took %v: not linear", big, small)
		}
	})
}

// oneSidedHub is a GEDCOM file in which one person, P1, has n family links
// that Repair must complete or remove, all in P1's record:
//
//   - "chil": n families list P1 as a child; P1 names none of them.
//   - "husb": n families list P1 as a partner; P1 names none of them.
//   - "full": P1 names n families (FAMS) that have two partners already.
//   - "famc": P1 names n families (FAMC) whose partner A0 has n ancestors.
//   - "others": n people each name (FAMC) the family of A0, who has n
//     ancestors; the family lists none of them.
func oneSidedHub(kind string, n int) []byte {
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n")
	b.WriteString("0 @P1@ INDI\n1 NAME Ferenc /Kerekes/\n1 SEX M\n")
	for i := 0; i < n; i++ {
		switch kind {
		case "full":
			fmt.Fprintf(&b, "1 FAMS @F%d@\n", i)
		case "famc":
			fmt.Fprintf(&b, "1 FAMC @F%d@\n", i)
		}
	}
	if kind == "famc" || kind == "others" {
		// A0 <- A1 <- ... : Ak is the child of Gk, whose partner is Ak+1.
		for k := 0; k < n; k++ {
			fmt.Fprintf(&b, "0 @A%d@ INDI\n1 NAME Ős%d /Lánc/\n1 SEX M\n", k, k)
			if k+1 < n {
				fmt.Fprintf(&b, "1 FAMC @G%d@\n", k)
			}
			if k > 0 {
				fmt.Fprintf(&b, "1 FAMS @G%d@\n", k-1)
			}
		}
		for k := 0; k+1 < n; k++ {
			fmt.Fprintf(&b, "0 @G%d@ FAM\n1 HUSB @A%d@\n1 CHIL @A%d@\n", k, k+1, k)
		}
	}
	if kind == "full" {
		b.WriteString("0 @H1@ INDI\n1 NAME Béla /Nagy/\n1 SEX M\n0 @W1@ INDI\n1 NAME Ilona /Kis/\n1 SEX F\n")
	}
	if kind == "others" {
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "0 @C%d@ INDI\n1 NAME Gyermek%d /Kerekes/\n1 FAMC @H0@\n", i, i)
		}
		b.WriteString("0 @H0@ FAM\n1 HUSB @A0@\n")
	}
	for i := 0; i < n; i++ {
		switch kind {
		case "chil":
			fmt.Fprintf(&b, "0 @F%d@ FAM\n1 CHIL @P1@\n", i)
		case "husb":
			fmt.Fprintf(&b, "0 @F%d@ FAM\n1 HUSB @P1@\n", i)
		case "full":
			fmt.Fprintf(&b, "0 @F%d@ FAM\n1 HUSB @H1@\n1 WIFE @W1@\n", i)
		case "famc":
			fmt.Fprintf(&b, "0 @F%d@ FAM\n1 HUSB @A0@\n", i)
		}
	}
	b.WriteString("0 TRLR\n")
	return []byte(b.String())
}

// TestOneSidedLinksAreNotQuadratic: Repair (an import's analysis and its
// confirmation) wrote or removed the lines of one person one at a time,
// each costing a pass over the record, and searched the same ancestors
// again for every one-sided FAMC line. 40,000 links to one person took 16
// seconds ("chil", "husb") and over three minutes ("full"), 20,000 FAMC
// lines to the family of a man with 20,000 ancestors (whether one person's
// or one each of 20,000 people) minutes too.
func TestOneSidedLinksAreNotQuadratic(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	cases := []struct {
		kind       string
		small, big int
	}{
		{"chil", 5_000, 40_000},
		{"husb", 5_000, 40_000},
		{"full", 5_000, 40_000},
		{"famc", 2_500, 20_000},
		{"others", 1_000, 8_000},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			small, _ := importLoadRepair(t, oneSidedHub(c.kind, c.small))
			big, tr := importLoadRepair(t, oneSidedHub(c.kind, c.big))
			p := tr.people["P1"]
			switch c.kind {
			case "chil", "famc":
				if len(p.famc) != c.big {
					t.Fatalf("P1 has %d FAMC links, want %d", len(p.famc), c.big)
				}
			case "husb":
				if len(p.fams) != c.big {
					t.Fatalf("P1 has %d FAMS links, want %d", len(p.fams), c.big)
				}
			case "full":
				if len(p.fams) != 0 {
					t.Fatalf("P1 kept %d FAMS links to full families", len(p.fams))
				}
			case "others":
				if f := tr.families["H0"]; f == nil || len(f.children) != c.big {
					t.Fatalf("family H0 not completed")
				}
			}
			t.Logf("%d: %v; %d: %v (ratio %.1f)", c.small, small, c.big, big, float64(big)/float64(small))
			// Linear is 8; quadratic 64. As above, room for noise.
			if big > 24*small+2*time.Second || big > 90*time.Second {
				t.Fatalf("%d links took %v, %d took %v: not linear", c.big, big, c.small, small)
			}
		})
	}
}

// TestDeletePersonWithManyFamiliesIsNotQuadratic: deleting a person who is
// the only parent in thousands of families deletes each family, and each
// deletion looked through the whole file for lines that point to it.
func TestDeletePersonWithManyFamiliesIsNotQuadratic(t *testing.T) {
	if testing.Short() {
		t.Skip("large inputs")
	}
	gen := func(n int) string {
		var b strings.Builder
		b.WriteString("0 @I1@ INDI\n1 NAME Ferenc /Kerekes/\n1 SEX M\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "1 FAMS @F%d@\n", i)
		}
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "0 @C%d@ INDI\n1 NAME Gyermek%d /Kerekes/\n1 FAMC @F%d@\n", i, i, i)
		}
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "0 @F%d@ FAM\n1 HUSB @I1@\n1 CHIL @C%d@\n", i, i)
		}
		return ged(b.String())
	}
	run := func(n int) (time.Duration, time.Duration) {
		tr := parseTree(t, gen(n))
		start := time.Now()
		tr.ViewModel()
		view := time.Since(start)
		start = time.Now()
		cs, err := tr.DeletePerson("I1")
		del := time.Since(start)
		if err != nil || len(cs.Deleted(tagFAM)) != n {
			t.Fatalf("n=%d: %v, %d families deleted", n, err, len(cs.Deleted(tagFAM)))
		}
		return view, del
	}
	smallView, smallDel := run(5_000)
	bigView, bigDel := run(40_000)
	t.Logf("5,000 families: view %v, delete %v; 40,000: view %v, delete %v", smallView, smallDel, bigView, bigDel)
	if bigDel > 24*smallDel+2*time.Second || bigDel > 60*time.Second {
		t.Errorf("delete: 40,000 families took %v, 5,000 took %v: not linear", bigDel, smallDel)
	}
	if bigView > 24*smallView+2*time.Second || bigView > 60*time.Second {
		t.Errorf("view model: 40,000 families took %v, 5,000 took %v: not linear", bigView, smallView)
	}
}
