//go:build !linux

package media

import "errors"

// setDataLimit: the hard memory limit of the decode child needs Linux.
func setDataLimit(int64) error {
	return errors.New("media: a hard memory limit needs Linux (RLIMIT_DATA)")
}

// preferOOMKill: there is no out-of-memory killer to steer outside Linux.
func preferOOMKill() error { return nil }
