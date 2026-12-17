// Command fixturegen writes the sample family trees used by the Go tests,
// the frontend's unit tests and the browser tests.
//
//	go run ./tools/fixturegen -out testdata/fixtures     (make fixtures)
//
// Output (all of it deterministic: fixed seed, no clock, no map order, own
// random generator, integer-only drawing):
//
//	big.ged   big.viewmodel.json   big.anchors.json      2,000 people
//	small.ged small.viewmodel.json small.anchors.json    41 people
//	media/<sha-256 of the file>.jpg                      12 portraits
//
// The program builds people and families in memory (core.go: a scripted
// family with every edge case; bulk.go: simulated families from about 1780
// to today) and has two emitters that share no code: GEDCOM 5.5.1
// (gedcom.go) and the view-model JSON (viewmodel.go).
//
// It must not import internal/gedcom or internal/tree: tests cross-check the
// engine against these files, which only means something if they come from
// an independent implementation.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

const (
	seed      = 0x4373616c61646661 // "Csaladfa"
	bigPeople = 2000
)

// traceScales (-trace) explains on standard error why buildBig rejected a
// continuation scale.
var traceScales bool

type output struct {
	name string // slash-separated path below the fixtures folder
	data []byte
}

type result struct {
	files      []output
	small, big *tree
	scale      int
}

func generate() result {
	base := newRNG(seed)

	small := &tree{file: "small.ged", uidSeed: seed}
	smallCore := buildCore(small)
	big, bigCore, scale := buildBig(base, bigPeople)

	var files []output
	pr := base.fork("portraits")
	for i, p := range smallCore.photos {
		jpg := renderPortrait(lookFor(pr, p))
		sum := sha256.Sum256(jpg)
		id := hex.EncodeToString(sum[:])
		p.photo = id
		bigCore.photos[i].photo = id
		files = append(files, output{"media/" + id + ".jpg", jpg})
	}

	for _, t := range []*tree{small, big} {
		finish(t)
		stem := t.file[:len(t.file)-len(".ged")]
		files = append(files,
			output{t.file, t.gedcom()},
			output{stem + ".viewmodel.json", t.viewModel()},
			output{stem + ".anchors.json", t.anchorsJSON()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	return result{files: files, small: small, big: big, scale: scale}
}

// buildBig tries continuation scales around 1.000 until the simulation, the
// attachment of the core and the top-up give exactly the target. Each try
// starts from the same random state, so the result is deterministic.
func buildBig(base *rng, target int) (*tree, *core, int) {
	for i := 0; i <= 400; i++ {
		step := (i + 1) / 2 * 2
		if i%2 == 1 {
			step = -step
		}
		scale := 1000 + step
		t := &tree{file: "big.ged", uidSeed: seed}
		c := buildCore(t)
		b := newBulk(t, base.fork("bulk"), scale, target)
		ok := b.run()
		short := b.target - len(t.persons)
		if traceScales {
			fmt.Fprintf(os.Stderr, "scale %d: run ok=%v, %d generations, %d people short\n", scale, ok, len(b.gens), short)
		}
		if !ok || short > 60 {
			continue // too far below: the top-up should stay a small correction
		}
		if err := b.attach(c); err != nil {
			if traceScales {
				fmt.Fprintf(os.Stderr, "scale %d: %v\n", scale, err)
			}
			continue
		}
		if !b.topUp() {
			if traceScales {
				fmt.Fprintf(os.Stderr, "scale %d: top-up failed\n", scale)
			}
			continue
		}
		return t, c, scale
	}
	panic("fixturegen: no continuation scale gives the target size; adjust followed or founderCouples in bulk.go (-trace shows why)")
}

// finish applies the rules that hold for every tree and sets the one anchor
// that is computed.
func finish(t *tree) {
	for _, p := range t.persons {
		if p.dy != 0 && !p.deceased() {
			panic("fixturegen: " + p.id() + " died but has no DEAT")
		}
		// The application treats anyone born more than 110 years ago as
		// deceased. Nobody here is left alive beyond 95, so the fixtures say
		// the same thing whatever the date is when a test runs.
		if p.by != 0 && p.by <= lastYear-95 && !p.deceased() {
			p.deathY = true
		}
	}
	depth := map[*person]int{}
	var depthOf func(p *person) int
	depthOf = func(p *person) int {
		if d, ok := depth[p]; ok {
			return d
		}
		best := 0
		for _, parent := range p.parents() {
			best = max(best, depthOf(parent)+1)
		}
		depth[p] = best
		return best
	}
	var deepest *person
	for _, p := range t.persons {
		if deepest == nil || depthOf(p) > depth[deepest] {
			deepest = p
		}
	}
	t.anchors.deepest = deepest
}

func main() {
	out := flag.String("out", "testdata/fixtures", "folder to write the fixtures into")
	stats := flag.Bool("stats", false, "print a summary of the big tree to standard error")
	flag.BoolVar(&traceScales, "trace", false, "explain the search for the continuation scale on standard error")
	flag.Parse()

	res := generate()
	for _, f := range res.files {
		path := filepath.Join(*out, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fatal(err)
		}
		if err := os.WriteFile(path, f.data, 0o644); err != nil {
			fatal(err)
		}
	}
	fmt.Printf("fixturegen: %d files in %s (small: %d people, %d families; big: %d people, %d families)\n",
		len(res.files), *out, len(res.small.persons), len(res.small.families), len(res.big.persons), len(res.big.families))
	if *stats {
		printStats(res)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "fixturegen:", err)
	os.Exit(1)
}

func printStats(res result) {
	t := res.big
	fmt.Fprintf(os.Stderr, "continuation scale: %d permille\n", res.scale)
	byDecade := map[int]int{}
	lo, hi := 9999, 0
	for _, p := range t.persons {
		if p.by == 0 {
			continue
		}
		d := p.by / 20 * 20
		byDecade[d]++
		lo, hi = min(lo, d), max(hi, d)
	}
	for d := lo; d <= hi; d += 20 {
		fmt.Fprintf(os.Stderr, "born %d-%d: %4d\n", d, d+19, byDecade[d])
	}
	sizes := map[int]int{}
	maxKids, gaps, gapN := 0, 0, 0
	for _, f := range t.families {
		sizes[len(f.children)]++
		maxKids = max(maxKids, len(f.children))
		for _, c := range f.children {
			for _, parent := range []*person{f.husb, f.wife} {
				if parent != nil && parent.by != 0 && c.by != 0 {
					gaps += c.by - parent.by
					gapN++
				}
			}
		}
	}
	for n := 0; n <= maxKids; n++ {
		fmt.Fprintf(os.Stderr, "families with %2d children: %4d\n", n, sizes[n])
	}
	living, photos, noParents := 0, 0, 0
	for _, p := range t.persons {
		if !p.deceased() {
			living++
		}
		if p.photo != "" {
			photos++
		}
		if len(p.famc) == 0 {
			noParents++
		}
	}
	fmt.Fprintf(os.Stderr, "mean parent age at a child's birth: %.1f\n", float64(gaps)/float64(gapN))
	fmt.Fprintf(os.Stderr, "living: %d, with photo: %d, without recorded parents: %d\n", living, photos, noParents)
	a := t.anchors
	fmt.Fprintf(os.Stderr, "home %s %s, deepest %s %s (born %d)\n", a.home.id(), a.home.fullName(), a.deepest.id(), a.deepest.fullName(), a.deepest.by)
}
