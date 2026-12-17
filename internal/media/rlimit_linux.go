//go:build linux

package media

import (
	"os"
	"syscall"
)

// setDataLimit sets RLIMIT_DATA (soft and hard) of this process. Since
// Linux 4.7 the limit covers every private writable mapping, which is how
// the Go runtime gets its heap; lowering a limit needs no privilege.
func setDataLimit(n int64) error {
	return syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: uint64(n), Max: uint64(n)})
}

// preferOOMKill makes this process the first the kernel's out-of-memory
// killer picks (oom_score_adj 1000, the highest; raising it needs no
// privilege). The decode child and the server share the container's memory
// limit; should they reach it together, the child is the one to go, its
// upload refused (photo-out-of-memory), and the server with every request
// in flight stays.
func preferOOMKill() error {
	return os.WriteFile("/proc/self/oom_score_adj", []byte("1000\n"), 0)
}
