package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"
)

// SaveJSON atomically replaces the file name with v as indented JSON.
func (s *Store) SaveJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode %s: %w", name, err)
	}
	return s.WriteFile(name, append(data, '\n'))
}

// LoadJSON reads the file name into v. found is false, with a nil error and
// v untouched, when the file does not exist. Content that is not one JSON
// value of v's shape gives ErrCorrupt.
func (s *Store) LoadJSON(name string, v any) (found bool, err error) {
	data, err := s.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return true, fmt.Errorf("%w: %s: %v", ErrCorrupt, name, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return true, fmt.Errorf("%w: %s: data after the JSON value", ErrCorrupt, name)
	}
	return true, nil
}

// State is one typed JSON file, for example the accounts:
//
//	accounts := store.NewState[Accounts](s, "state/accounts.json")
//	err := accounts.Update(func(a *Accounts) error { a.List = append(a.List, acc); return nil })
//
// Load, Save and Update on one State are serialised; every save is atomic.
// Use one State value per file.
type State[T any] struct {
	s    *Store
	name string
	mu   sync.Mutex
}

// NewState binds a type to a file. Nothing is read or written yet.
func NewState[T any](s *Store, name string) *State[T] {
	return &State[T]{s: s, name: name}
}

// Name returns the file's path inside the data folder.
func (st *State[T]) Name() string { return st.name }

// Load returns the stored value. For a file that does not exist yet it
// returns the zero value and found == false.
func (st *State[T]) Load() (v T, found bool, err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.load()
}

func (st *State[T]) load() (v T, found bool, err error) {
	found, err = st.s.LoadJSON(st.name, &v)
	if err != nil {
		var zero T
		return zero, found, err
	}
	return v, found, nil
}

// Save replaces the stored value.
func (st *State[T]) Save(v T) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s.SaveJSON(st.name, v)
}

// Update loads the value (the zero value if there is none), lets fn change
// it and saves the result. If fn returns an error, or the file is corrupt,
// nothing is written.
func (st *State[T]) Update(fn func(v *T) error) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	v, _, err := st.load()
	if err != nil {
		return err
	}
	if err := fn(&v); err != nil {
		return err
	}
	return st.s.SaveJSON(st.name, v)
}
