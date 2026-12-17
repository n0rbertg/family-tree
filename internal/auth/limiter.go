package auth

import (
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Rate is a budget: Burst actions at once, and one more every Every.
type Rate struct {
	Burst int
	Every time.Duration
}

// Limits are the budgets of the service's three limiters. Zero values mean
// the defaults:
//
//	Edit    60 changes of the tree at once, then one every 2 s, per account
//	Upload  30 photos at once, then one every 30 s, per account
//	Join    10 presses of the join button at once, then one every 10 s, per
//	        address (nginx limits the same route before the application)
//	MaxKeys 4096 accounts or addresses remembered per limiter
//
// They are generous on purpose: they exist to stop a script, not a relative
// typing in a hundred cousins.
type Limits struct {
	Edit, Upload, Join Rate
	MaxKeys            int
}

func (l Limits) withDefaults() Limits {
	def := func(r *Rate, burst int, every time.Duration) {
		if r.Burst <= 0 || r.Every <= 0 {
			*r = Rate{Burst: burst, Every: every}
		}
	}
	def(&l.Edit, 60, 2*time.Second)
	def(&l.Upload, 30, 30*time.Second)
	def(&l.Join, 10, 10*time.Second)
	if l.MaxKeys <= 0 {
		l.MaxKeys = 4096
	}
	return l
}

// Limiter is a token bucket per key, in memory, with a bounded number of
// keys. It is safe for concurrent use. A restart empties it, which is fine
// for what it guards.
type Limiter struct {
	mu      sync.Mutex
	rate    Rate
	maxKeys int
	now     func() time.Time
	buckets map[string]*bucket
}

// bucket holds a key's budget as time: every action costs rate.Every, and
// the credit grows with the clock up to Burst actions' worth. Whole
// nanoseconds, so the answers are exact.
type bucket struct {
	credit time.Duration
	last   time.Time // when credit was brought up to date
	used   time.Time // when the key last asked
}

// NewLimiter returns a limiter that remembers at most maxKeys keys. now is
// the clock; nil means time.Now.
func NewLimiter(rate Rate, maxKeys int, now func() time.Time) *Limiter {
	if rate.Burst < 1 {
		rate.Burst = 1
	}
	if rate.Every <= 0 {
		rate.Every = time.Second
	}
	if rate.Burst > 1<<20 {
		rate.Burst = 1 << 20
	}
	if rate.Every > 24*time.Hour {
		rate.Every = 24 * time.Hour
	}
	if maxKeys < 1 {
		maxKeys = 1
	}
	if now == nil {
		now = time.Now
	}
	return &Limiter{rate: rate, maxKeys: maxKeys, now: now, buckets: map[string]*bucket{}}
}

// full is the credit of an untouched key.
func (l *Limiter) full() time.Duration { return time.Duration(l.rate.Burst) * l.rate.Every }

func (l *Limiter) refill(b *bucket, now time.Time) {
	if d := now.Sub(b.last); d > 0 {
		b.credit = min(l.full(), b.credit+min(d, l.full()))
		b.last = now
	}
}

// Allow takes one action from the key's budget. When the budget is used up
// it returns false and how long until the next action is allowed (for the
// Retry-After header; round it up to whole seconds).
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= l.maxKeys {
			l.makeRoom(now)
		}
		b = &bucket{credit: l.full(), last: now}
		l.buckets[key] = b
	}
	l.refill(b, now)
	b.used = now
	if b.credit >= l.rate.Every {
		b.credit -= l.rate.Every
		return true, 0
	}
	return false, l.rate.Every - b.credit
}

// makeRoom forgets the keys whose budget is full again (forgetting them
// changes nothing) and, if that frees nothing, the key that has been quiet
// the longest. Under a flood of new keys that key gets a fresh budget
// earlier than it should; the alternative, refusing new keys, would let the
// flood lock everybody else out.
func (l *Limiter) makeRoom(now time.Time) {
	var oldest string
	var oldestAt time.Time
	for k, b := range l.buckets {
		l.refill(b, now)
		if b.credit >= l.full() {
			delete(l.buckets, k)
			continue
		}
		if oldest == "" || b.used.Before(oldestAt) {
			oldest, oldestAt = k, b.used
		}
	}
	if len(l.buckets) >= l.maxKeys && oldest != "" {
		delete(l.buckets, oldest)
	}
}

// Len returns the number of keys remembered.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// IPKey turns a client address into a limiter key: an IPv4 address as it
// is, an IPv6 address as its /64 (one household, or one attacker, has the
// whole /64). Anything that is not an address shares the key "invalid".
func IPKey(ip string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return "invalid"
	}
	addr = addr.WithZone("").Unmap()
	if addr.Is4() {
		return addr.String()
	}
	prefix, err := addr.Prefix(64)
	if err != nil {
		return "invalid"
	}
	return prefix.String()
}

// AllowEdit takes one change of the tree from the account's budget.
func (s *Service) AllowEdit(accountID string) (bool, time.Duration) { return s.edits.Allow(accountID) }

// AllowUpload takes one photo upload from the account's budget.
func (s *Service) AllowUpload(accountID string) (bool, time.Duration) {
	return s.uploads.Allow(accountID)
}

// AllowJoin takes one redemption attempt from the budget of the client's
// address (the X-Real-IP that nginx sets; IPKey is applied here). Call it
// before Redeem.
func (s *Service) AllowJoin(ip string) (bool, time.Duration) { return s.joins.Allow(IPKey(ip)) }
