package main

// rng is a small, self-contained pseudo-random generator (splitmix64).
//
// The fixtures are committed to git and a test fails when they differ from
// what this program produces, so the sequence must never depend on the Go
// version. Nothing here uses math/rand.
type rng struct{ s uint64 }

func newRNG(seed uint64) *rng { return &rng{s: seed} }

func (r *rng) next() uint64 {
	r.s += 0x9e3779b97f4a7c15
	z := r.s
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// fork returns an independent stream named by label, so that a change in one
// part of the generator (say, the portraits) does not shift the numbers
// another part (say, the names) draws.
func (r *rng) fork(label string) *rng {
	h := uint64(14695981039346656037)
	for i := 0; i < len(label); i++ {
		h ^= uint64(label[i])
		h *= 1099511628211
	}
	return &rng{s: r.s ^ h}
}

// intn returns a number in [0, n). The modulo bias is irrelevant here.
func (r *rng) intn(n int) int {
	if n <= 0 {
		panic("rng.intn: n must be positive")
	}
	return int(r.next() % uint64(n))
}

// between returns a number in [lo, hi].
func (r *rng) between(lo, hi int) int {
	if hi < lo {
		lo, hi = hi, lo
	}
	return lo + r.intn(hi-lo+1)
}

// chance is true permille times out of 1000.
func (r *rng) chance(permille int) bool { return r.intn(1000) < permille }

func (r *rng) pick(list []string) string { return list[r.intn(len(list))] }

// weighted returns an index into weights, chosen in proportion to its weight.
func (r *rng) weighted(weights []int) int {
	total := 0
	for _, w := range weights {
		total += w
	}
	n := r.intn(total)
	for i, w := range weights {
		if n < w {
			return i
		}
		n -= w
	}
	return len(weights) - 1
}

func shuffle[T any](r *rng, list []T) {
	for i := len(list) - 1; i > 0; i-- {
		j := r.intn(i + 1)
		list[i], list[j] = list[j], list[i]
	}
}
