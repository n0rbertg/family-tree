package auth

import "time"

// Require reports whether the identity may do what the role allows:
// RoleViewer for reading, RoleEditor for changing the tree, RoleAdmin for
// what administrators may see without the password. nil is nobody
// (ErrNoSession); a lesser role is ErrForbidden.
func (id *Identity) Require(role Role) error {
	switch {
	case id == nil:
		return ErrNoSession
	case id.Account.Disabled:
		return ErrNoSession
	case !id.Account.Role.AtLeast(role):
		return ErrForbidden
	}
	return nil
}

// RequireStepUp is the check in front of every admin action: an
// administrator (else ErrForbidden) who has entered the admin password on
// this device within the last 30 minutes (else ErrStepUpRequired). The
// methods of Service that change accounts check the same once more inside
// the change itself.
func (id *Identity) RequireStepUp() error {
	if err := id.Require(RoleAdmin); err != nil {
		return err
	}
	if !id.StepUp() {
		return ErrStepUpRequired
	}
	return nil
}

// Creators is the part of the tree service the delete rule needs: who added
// a record and when, from the journal. *tree.Service has this method. ok is
// false for a record that came with an import or whose journal entry is
// gone; such a record has no author.
type Creators interface {
	CreatedBy(xref string) (actor string, when time.Time, ok bool, err error)
}

// Changes is the part of the tree service the undo rule needs: the journal
// number of an account's latest change. ok is false when the account has
// made none. The handlers adapt (*tree.Service).LastChange to it with
// ChangesFunc; the tree package is not imported here.
type Changes interface {
	LatestChange(actor string) (seq int64, ok bool, err error)
}

// ChangesFunc makes a function a Changes.
type ChangesFunc func(actor string) (seq int64, ok bool, err error)

// LatestChange calls f.
func (f ChangesFunc) LatestChange(actor string) (int64, bool, error) { return f(actor) }

// MayDeletePerson decides whether the identity may delete the person (or
// family) with the xref:
//
//   - a viewer never (ErrForbidden);
//   - an editor only what they added themselves less than DeleteWindow
//     (24 hours) ago, else ErrNotYours (which is ErrForbidden);
//   - an administrator the same without the password, and anything with the
//     admin window open (else ErrStepUpRequired).
//
// The tree's journal knows accounts by their id, which is what the handlers
// pass to the tree as the actor of every change. An error of the journal is
// returned as it is.
func (s *Service) MayDeletePerson(id *Identity, tree Creators, xref string) error {
	if err := id.Require(RoleEditor); err != nil {
		return err
	}
	actor, when, ok, err := tree.CreatedBy(xref)
	if err != nil {
		return err
	}
	if ok && actor == id.Account.ID && s.clock().Sub(when) < DeleteWindow {
		return nil
	}
	if id.Account.Role != RoleAdmin {
		return ErrNotYours
	}
	if !id.StepUp() {
		return ErrStepUpRequired
	}
	return nil
}

// MayUndo decides whether the identity may undo the change with the journal
// number seq: only their own latest change, whatever their role (ErrNotYours
// otherwise; a viewer gets ErrForbidden). seq 0 means "my latest change",
// which is always theirs to try. Whether the change can in fact be taken
// back (nothing changed since, not undone already) is the tree's answer,
// not a question of permission; reverting other people's changes is an
// admin action behind RequireStepUp.
func (s *Service) MayUndo(id *Identity, tree Changes, seq int64) error {
	if err := id.Require(RoleEditor); err != nil {
		return err
	}
	if seq == 0 {
		return nil
	}
	latest, ok, err := tree.LatestChange(id.Account.ID)
	if err != nil {
		return err
	}
	if !ok || latest != seq {
		return ErrNotYours
	}
	return nil
}
