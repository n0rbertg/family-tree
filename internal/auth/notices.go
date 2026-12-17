package auth

import (
	"errors"
	"slices"
	"sync"
	"time"

	"familytree/internal/store"
)

// Kinds of notices.
const (
	// NoticeNewDevice: a device signed in with an invite. Device is its
	// label, Session its device id (to offer "sign this device out"),
	// Replaced the label of the device that was signed out to make room
	// at the device cap, if one was ("?" when that device had no label),
	// Invite the invite's id. A family link can sign in any number of
	// devices one after another (a browser that keeps no cookie is a new
	// device at every opening): from the newDeviceKept-th unread notice
	// about the same account and invite on, a further sign-in updates the
	// newest of them (Count) instead of adding one, so that a link cannot
	// push the administrators' other notices out of the list.
	NoticeNewDevice = "new-device"
	// NoticeDeviceLimit: a sign-in was refused because all the account's
	// devices are in use. One unread notice per account at a time.
	NoticeDeviceLimit = "device-limit"
	// NoticePasswordSet: an admin password was set or changed, on the
	// device named.
	NoticePasswordSet = "password-set"
	// NoticeWrongPassword: the admin password was entered wrongly
	// StepUpNoticeAt times in a row on the device named (Device, Session).
	// One unread notice per device at a time.
	NoticeWrongPassword = "wrong-password"
	// NoticeUnrecorded: at start the server found that accounts had been
	// changed without the audit log saying how (see EventAuditGap). It
	// names no account: the administrators should look over the accounts
	// and their devices. One unread notice at a time.
	NoticeUnrecorded = "unrecorded-change"
)

// maxNotices bounds the list. When it is full the oldest notices that have
// been read go first, then the oldest unread notice about a new device,
// and only then the oldest.
const maxNotices = 300

// newDeviceKept is the number of unread new-device notices kept apart for
// one account and invite; further sign-ins with the invite are counted in
// the newest of them (see NoticeNewDevice).
const newDeviceKept = 3

// Notice tells the administrators about something they should know of: in
// the first place every new device. It holds ids and a device label, no
// names; the page looks the account up.
type Notice struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	Kind     string    `json:"kind"`
	Account  string    `json:"account"`
	Device   string    `json:"device,omitempty"`
	Session  string    `json:"session,omitempty"`
	Replaced string    `json:"replaced,omitempty"`
	// Invite is the id of the invite a new device signed in with.
	Invite string `json:"invite,omitempty"`
	// Count is the number of sign-ins a new-device notice stands for when
	// it is more than one (see NoticeNewDevice); Time, Device, Session and
	// Replaced are then those of the last of them.
	Count int `json:"count,omitempty"`
	// Read is when an administrator marked the notice as read (zero:
	// unread) and ReadBy who did. The state is shared: what one
	// administrator has dealt with is not shown as new to the other.
	Read   time.Time `json:"read,omitzero"`
	ReadBy string    `json:"readBy,omitempty"`
}

// Unread reports whether nobody has marked the notice as read.
func (n Notice) Unread() bool { return n.Read.IsZero() }

type noticeFile struct {
	Version int      `json:"version"`
	NextID  int64    `json:"nextId"`
	Notices []Notice `json:"notices"`
}

type noticeBook struct {
	mu     sync.Mutex
	list   []Notice // oldest first
	nextID int64
	dirty  bool // memory is ahead of the disk
	frozen bool // the file is there but could not be read: do not replace it
}

func (b *noticeBook) unsaved() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dirty
}

func (s *Service) loadNotices() {
	b := &s.notices
	b.nextID = 1
	var f noticeFile
	ok, unavailable := s.loadFile(NoticesFile, &f)
	if unavailable != nil || f.Version > stateVersion {
		// Notices are not worth stopping for: carry on in memory and leave
		// the file alone.
		b.frozen = true
		return
	}
	if !ok {
		return
	}
	for _, n := range f.Notices {
		if n.ID <= 0 || n.Kind == "" || n.Time.IsZero() {
			continue
		}
		b.list = append(b.list, n)
		if n.ID >= b.nextID {
			b.nextID = n.ID + 1
		}
	}
	if f.NextID > b.nextID {
		b.nextID = f.NextID
	}
}

// notice queues a notice; it is added when the change has been saved.
func (tx *tx) notice(n Notice) { tx.notices = append(tx.notices, n) }

// saveNoticesLocked writes the notices. b.mu is held.
func (s *Service) saveNoticesLocked() error {
	b := &s.notices
	if b.frozen {
		return nil
	}
	err := s.store.SaveJSON(NoticesFile, noticeFile{Version: stateVersion, NextID: b.nextID, Notices: b.list})
	if err != nil && !errors.Is(err, store.ErrNotSynced) {
		b.dirty = true
		s.log.Error("auth: notices could not be saved", "err", err)
		return err
	}
	b.dirty = false
	return nil
}

// saveNotices writes notices that an earlier save could not.
func (s *Service) saveNotices() error {
	b := &s.notices
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.dirty {
		return nil
	}
	return s.saveNoticesLocked()
}

// addNotices appends notices raised by a change. A notice is never the
// reason for a sign-in to fail: when it cannot be saved it stays in memory
// and is written later.
func (s *Service) addNotices(ns []Notice) {
	if len(ns) == 0 {
		return
	}
	b := &s.notices
	b.mu.Lock()
	defer b.mu.Unlock()
	now := s.clock()
	added := false
	for _, n := range ns {
		switch n.Kind {
		case NoticeDeviceLimit, NoticeUnrecorded:
			if b.hasUnread(n.Kind, n.Account, "") {
				continue
			}
		case NoticeWrongPassword:
			if b.hasUnread(n.Kind, n.Account, n.Session) {
				continue
			}
		case NoticeNewDevice:
			if b.mergeNewDevice(n, now) {
				added = true
				continue
			}
		}
		n.ID, n.Time = b.nextID, now
		n.Read, n.ReadBy = time.Time{}, ""
		b.nextID++
		b.list = append(b.list, n)
		added = true
	}
	if !added {
		return
	}
	for len(b.list) > maxNotices {
		drop := b.dropIndex()
		b.list = append(b.list[:drop:drop], b.list[drop+1:]...)
	}
	_ = s.saveNoticesLocked()
}

// dropIndex picks the notice that goes when the list is too long: the
// oldest that has been read, else the oldest unread one about a new device
// (so that sign-ins cannot push out a notice of another kind, a wrong admin
// password say), else the oldest.
func (b *noticeBook) dropIndex() int {
	for i, n := range b.list {
		if !n.Unread() {
			return i
		}
	}
	for i, n := range b.list {
		if n.Kind == NoticeNewDevice {
			return i
		}
	}
	return 0
}

// mergeNewDevice counts the new-device notice n in the newest unread one
// about the same account and invite, if there are newDeviceKept of those
// already, and moves that one to the end of the list (it is the newest now).
// It reports whether it did.
func (b *noticeBook) mergeNewDevice(n Notice, now time.Time) bool {
	if n.Invite == "" {
		return false
	}
	same, last := 0, -1
	for i, x := range b.list {
		if x.Kind == NoticeNewDevice && x.Account == n.Account && x.Invite == n.Invite && x.Unread() {
			same, last = same+1, i
		}
	}
	if same < newDeviceKept {
		return false
	}
	m := b.list[last]
	m.Count = max(m.Count, 1) + 1
	m.Time, m.Device, m.Session, m.Replaced = now, n.Device, n.Session, n.Replaced
	b.list = append(slices.Delete(b.list, last, last+1), m)
	return true
}

// hasUnread reports whether there is an unread notice of the kind about the
// account and, when session is not empty, that device.
func (b *noticeBook) hasUnread(kind, account, session string) bool {
	for _, n := range b.list {
		if n.Kind == kind && n.Account == account && (session == "" || n.Session == session) && n.Unread() {
			return true
		}
	}
	return false
}

// Notices returns the newest notices, newest first; limit <= 0 means all
// (at most 300 are kept).
func (s *Service) Notices(limit int) []Notice {
	b := &s.notices
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.list)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]Notice, 0, n)
	for i := len(b.list) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, b.list[i])
	}
	return out
}

// UnreadNotices returns the number of notices nobody has marked as read:
// the number on the administrators' banner.
func (s *Service) UnreadNotices() int {
	b := &s.notices
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, x := range b.list {
		if x.Unread() {
			n++
		}
	}
	return n
}

// MarkNoticesRead marks the notices with the given ids as read, or all of
// them when ids is empty, and returns how many changed. Administrator with
// the admin window open, or the command line: a notice about a new device
// is a warning, and whoever holds a stolen session must not be able to
// make it disappear.
func (s *Service) MarkNoticesRead(by Actor, ids ...int64) (int, error) {
	if err := s.run(hard, func(tx *tx) error { return tx.requireAdmin(by, EventNoticesRead, "") }); err != nil {
		return 0, err
	}
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	b := &s.notices
	b.mu.Lock()
	defer b.mu.Unlock()
	now, changed := s.clock(), 0
	for i := range b.list {
		n := &b.list[i]
		if n.Unread() && (len(ids) == 0 || want[n.ID]) {
			n.Read, n.ReadBy = now, by.who()
			changed++
		}
	}
	if changed == 0 {
		return 0, nil
	}
	if err := s.saveNoticesLocked(); err != nil {
		return changed, &UnsavedError{Err: err}
	}
	return changed, nil
}
