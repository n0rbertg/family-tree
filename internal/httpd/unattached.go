package httpd

import (
	"sync"
	"time"

	"familytree/internal/tree"
)

// Photos that nobody was given. An upload without "person" (or one whose
// attachment failed) stores a photo that the tree does not refer to; the
// tree's housekeeping moves it to the trash a day later. The per-account
// upload rate limit alone would still let one editor fill the photo share
// with such photos within an hour or two, and then every upload of everybody
// would be refused until the housekeeping caught up. So each account may
// have at most maxUnattachedPhotos of them, and at most maxUnattachedBytes
// together, within unattachedWindow; beyond that an upload answers
// 409 photo-unattached until some are attached or the window has passed.
// An administrator can move them all to the trash at once
// (POST /api/admin/media/sweep) and purge them from there.
//
// The ledger is kept in memory only: a restart forgets it, which costs at
// most one more allowance per account and restart.
const (
	maxUnattachedPhotos       = 20
	maxUnattachedBytes  int64 = 50 << 20
	// unattachedWindow is the tree's default OrphanGrace: after it the
	// housekeeping has taken the photo out of media/ anyway.
	unattachedWindow = 24 * time.Hour
)

// CodePhotoUnattached: 409, the account has too many photos that are not
// attached to anybody ("max": maxUnattachedPhotos).
const CodePhotoUnattached = "photo-unattached"

type unattachedLedger struct {
	mu sync.Mutex
	by map[string][]uploadedPhoto
}

type uploadedPhoto struct {
	id   string
	size int64
	at   time.Time
}

// unattachedOf returns how many photos, and how many bytes, the account has
// uploaded within the window that are still in media/ and that the tree
// does not refer to. Those that no longer count are forgotten.
func (s *Server) unattachedOf(account string) (int, int64) {
	l := &s.unattached
	l.mu.Lock()
	list := append([]uploadedPhoto(nil), l.by[account]...)
	l.mu.Unlock()
	if len(list) == 0 {
		return 0, 0
	}
	now := s.now()
	referenced := map[string]bool{}
	s.tree.View(func(t *tree.Tree, _ int64) {
		for _, u := range list {
			referenced[u.id] = t.MediaReferenced(u.id)
		}
	})
	var keep []uploadedPhoto
	var size int64
	for _, u := range list {
		if now.Sub(u.at) >= unattachedWindow || referenced[u.id] || s.media == nil || !s.media.Exists(u.id) {
			continue
		}
		keep = append(keep, u)
		size += u.size
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// Uploads noted meanwhile (another device of the account) stay.
	cur := l.by[account]
	for _, u := range cur[min(len(list), len(cur)):] {
		keep = append(keep, u)
		size += u.size
	}
	if len(keep) == 0 {
		delete(l.by, account)
	} else {
		if l.by == nil {
			l.by = map[string][]uploadedPhoto{}
		}
		l.by[account] = keep
	}
	return len(keep), size
}

// noteUnattached records a stored photo of the account that was not
// attached to anybody.
func (s *Server) noteUnattached(account, id string, size int64) {
	l := &s.unattached
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.by == nil {
		l.by = map[string][]uploadedPhoto{}
	}
	for _, u := range l.by[account] {
		if u.id == id {
			return
		}
	}
	l.by[account] = append(l.by[account], uploadedPhoto{id: id, size: size, at: s.now()})
}
