package auth

import (
	"errors"
	"regexp"
	"sync"

	"familytree/internal/store"
)

// Contact is whom to call about an invite that no longer works: the name
// and phone number on the expired-invite page. The handlers show it only to
// somebody whose invite was recognised (RedeemExpired, RedeemDeviceLimit),
// never on the public page.
type Contact struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

// IsZero reports whether no contact is set.
func (c Contact) IsZero() bool { return c == Contact{} }

type settingsFile struct {
	Version int     `json:"version"`
	Contact Contact `json:"contact"`
}

type settingsBook struct {
	mu      sync.Mutex
	contact Contact
	frozen  error // the file is there but could not be read: do not replace it
}

// phoneRE: digits with the usual separators, optionally a leading + or an
// opening bracket. The page turns it into a tel: link, so nothing else gets
// in.
var phoneRE = regexp.MustCompile(`^\+?\(?[0-9][0-9 ()/.-]{4,30}$`)

func cleanContact(c Contact) (Contact, error) {
	if c.IsZero() {
		return c, nil
	}
	name, err := cleanName(c.Name, "name")
	if err != nil {
		return c, err
	}
	digits := 0
	for _, r := range c.Phone {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	if !phoneRE.MatchString(c.Phone) || digits < 6 || digits > 15 {
		return c, invalid("phone")
	}
	return Contact{Name: name, Phone: c.Phone}, nil
}

func (s *Service) loadSettings() {
	var f settingsFile
	ok, unavailable := s.loadFile(SettingsFile, &f)
	switch {
	case unavailable != nil:
		s.settings.frozen = unavailable
	case ok && f.Version > stateVersion:
		s.settings.frozen = errors.New("auth: " + SettingsFile + " was written by a newer version of the application")
	case ok:
		if c, err := cleanContact(f.Contact); err == nil {
			s.settings.contact = c
		}
	}
}

// Contact returns the contact for the expired-invite page; the zero value
// when none is set.
func (s *Service) Contact() Contact {
	s.settings.mu.Lock()
	defer s.settings.mu.Unlock()
	return s.settings.contact
}

// SetContact sets the contact for the expired-invite page; the zero value
// removes it. The name follows the rules of an account's display name, the
// phone number is digits with the usual separators and an optional leading
// plus sign (6 to 15 digits). Administrator with the admin window open, or
// the command line.
func (s *Service) SetContact(by Actor, c Contact) error {
	c, err := cleanContact(c)
	if err != nil {
		return err
	}
	if err := s.run(hard, func(tx *tx) error { return tx.requireAdmin(by, EventContactSet, "") }); err != nil {
		return err
	}
	b := &s.settings
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.frozen != nil {
		return errors.Join(ErrUnavailable, b.frozen)
	}
	err = s.store.SaveJSON(SettingsFile, settingsFile{Version: stateVersion, Contact: c})
	if err != nil && !errors.Is(err, store.ErrNotSynced) {
		return err
	}
	b.contact = c
	// That it changed, not what to: a name and a phone number are not for
	// the log.
	s.audit.write(s, []AuditEntry{entry(by, EventContactSet, OutcomeOK, "")})
	return nil
}
