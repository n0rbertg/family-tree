package auth

// HeldAuth is what Hold shows of the account data at the moment it holds it.
type HeldAuth struct {
	// Accounts is the number of accounts.
	Accounts int
	// Unavailable: the account data could not be read at start; what is on
	// disk is not what the server has in memory (it has nothing).
	Unavailable bool
	// Unsaved: a change, a notice or an audit entry is in effect in memory
	// that is not on disk yet (a full disk). A backup holds what is on disk.
	Unsaved bool
}

// Hold calls fn while no change can reach the files of the account data:
// state/auth.json, state/notices.json, state/settings.json and the audit
// logs. Audit entries that wait to be written are written first, if the
// disk allows, so that the log is not behind the state it describes. It is
// how a backup takes the accounts, sessions and audit log from one moment
// (internal/backup).
//
// fn must be quick (open the files it needs, do not stream them) and must
// not call any method of the service. Every sign-in and every change waits
// until it returns.
//
// The locks are taken in the order the service itself nests them: settings
// before the audit log (SetContact), the state before the audit log (run);
// the notices are never held together with another lock.
func (s *Service) Hold(fn func(HeldAuth) error) error {
	s.settings.mu.Lock()
	defer s.settings.mu.Unlock()
	s.notices.mu.Lock()
	defer s.notices.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &s.audit
	a.mu.Lock()
	defer a.mu.Unlock()
	pending := a.drainLocked(s)
	return fn(HeldAuth{
		Accounts:    len(s.st.accounts),
		Unavailable: s.unavailable != nil,
		Unsaved:     s.unsaved || s.notices.dirty || pending > 0,
	})
}
