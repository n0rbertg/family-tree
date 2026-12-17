package tree

import (
	"errors"
	"fmt"
)

// The refusals of the operations. Every error an operation returns matches
// exactly one of them with errors.Is; the text after it is for logs, the
// user interface picks its own words by the sentinel.
var (
	// ErrNotFound: a person or family id that is not in the tree.
	ErrNotFound = errors.New("tree: not found")
	// ErrInvalid: input that cannot be stored (no name at all, an
	// impossible date, an unknown option, a bad media id).
	ErrInvalid = errors.New("tree: invalid input")
	// ErrCycle: the link would make somebody their own ancestor (or their
	// own parent, child, spouse or sibling).
	ErrCycle = errors.New("tree: nobody can be their own ancestor")
	// ErrFull: the family already has two partners.
	ErrFull = errors.New("tree: the family already has two parents")
	// ErrAlreadyLinked: the two are already related in the way asked for.
	ErrAlreadyLinked = errors.New("tree: already linked")
	// ErrNotLinked: the relationship to remove does not exist, or a named
	// family is not one of the person's families.
	ErrNotLinked = errors.New("tree: not linked")
	// ErrChoose: the person has several families and the caller has to
	// say which one (or which other parent) is meant.
	ErrChoose = errors.New("tree: several families, choose one")
	// ErrBothHaveParents: two existing people who each have a parent
	// family of their own cannot be made siblings in one step.
	ErrBothHaveParents = errors.New("tree: both already have parents")
	// ErrReadOnly: the tree failed validation; only Repair is accepted.
	ErrReadOnly = errors.New("tree: the tree failed validation and is read-only")
	// ErrConflict: Revert found a record changed since the ChangeSet.
	ErrConflict = errors.New("tree: changed since")
	// ErrPhotoGone: taking a change back would give a person a photo that
	// is in neither media/ nor the trash any more (it was purged). The
	// error also matches ErrConflict.
	ErrPhotoGone = fmt.Errorf("%w: a photo it brings back is gone", ErrConflict)
	// ErrTreeTooLarge: the tree file would grow past what is read back at
	// the next start (gedcom.DefaultLimits); the change is refused.
	ErrTreeTooLarge = errors.New("tree: the tree file would be larger than it may be")
	// ErrInternal: an operation produced an inconsistent tree and was
	// rolled back. This is a bug, never the user's fault.
	ErrInternal = errors.New("tree: internal error, change rolled back")
)

// FieldError is an ErrInvalid about one field of Facts: Field is its JSON
// name ("given", "surname", "marriedName", "sex", "birth", "death",
// "birthPlace", "deathPlace", "note"), or "name" for given name and surname
// together. It matches ErrInvalid with errors.Is.
type FieldError struct {
	Field string
	err   error
}

func (e *FieldError) Error() string { return e.err.Error() }

func (e *FieldError) Unwrap() error { return e.err }

// fieldErr is errf(ErrInvalid, …) naming the field of Facts at fault.
func fieldErr(field, format string, args ...any) error {
	return &FieldError{Field: field, err: errf(ErrInvalid, format, args...)}
}

// inField names the field of an ErrInvalid that does not name one yet.
func inField(field string, err error) error {
	var fe *FieldError
	if err == nil || errors.As(err, &fe) || !errors.Is(err, ErrInvalid) {
		return err
	}
	return &FieldError{Field: field, err: err}
}

func errf(kind error, format string, args ...any) error {
	return fmt.Errorf("%w: %s", kind, fmt.Sprintf(format, args...))
}
