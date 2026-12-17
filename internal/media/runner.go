package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Memory of the decode child. The container has 768 MB for the server and
// the child together (compose.yaml). The child holds at most one upload
// (32 MiB), its decoded picture (the 200 MB budget) and the scaled result
// (2560×2560 RGBA, 26 MB, briefly twice while it is turned), so about
// 260 MB live at its peak. The soft limit sits above that; the hard limit
// leaves room for the runtime and for heap that the garbage collector has
// not handed back, and together with the server (idle about 30 MB, at most
// three uploads of 32 MiB held while they queue) stays well inside 768 MB.
const (
	DefaultChildSoft int64 = 320 << 20
	DefaultChildHard int64 = 448 << 20
	// DefaultTimeout bounds one decode on the container's one CPU. A
	// 100-megapixel JPEG takes a few seconds.
	DefaultTimeout = 60 * time.Second
	// DefaultQueue is how many uploads may wait while one is decoded.
	DefaultQueue = 2
)

// ChildOptions configures the decode child.
type ChildOptions struct {
	// Command is the program and the arguments that start the child, the
	// decode flags are appended. Empty means this executable with
	// "decode" (in the container "/familytree decode").
	Command []string
	// Env is the child's whole environment besides GOMEMLIMIT, GOMAXPROCS
	// and GOTRACEBACK, which are always set. The server's own environment
	// (with the proxy secret) is never passed on.
	Env []string
	// Timeout is the wall-clock limit of one run (0: DefaultTimeout).
	Timeout time.Duration
	// Soft and Hard are the child's memory limits in bytes; 0 means the
	// defaults, a negative value switches that limit off (tests under the
	// race detector, whose shadow memory a data limit would refuse).
	Soft, Hard int64
	// Queue is how many uploads may wait for the child while one is being
	// decoded (0: DefaultQueue; negative: none may wait).
	Queue int
}

// runner starts decode children, one at a time.
type runner struct {
	cmd     []string
	env     []string
	timeout time.Duration
	soft    int64
	hard    int64

	tickets chan struct{} // one per upload being read, waiting or decoded
	slot    chan struct{} // the one running child
	log     *slog.Logger

	mu      sync.Mutex
	running int
	lastRSS int64 // peak resident memory of the last child, for tests and the log
	// hook, when set by a test, is called with "start" and "end" around
	// every child.
	hook func(event string, running int)
}

func newRunner(o ChildOptions, log *slog.Logger) (*runner, error) {
	if log == nil {
		log = slog.Default()
	}
	r := &runner{cmd: o.Command, timeout: o.Timeout, soft: o.Soft, hard: o.Hard, log: log}
	if len(r.cmd) == 0 {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("media: cannot find the program for the decode child: %w", err)
		}
		r.cmd = []string{exe, "decode"}
	}
	if r.timeout <= 0 {
		r.timeout = DefaultTimeout
	}
	switch {
	case r.soft == 0:
		r.soft = DefaultChildSoft
	case r.soft < 0:
		r.soft = 0
	}
	switch {
	case r.hard == 0:
		r.hard = DefaultChildHard
	case r.hard < 0:
		r.hard = 0
	}
	q := o.Queue
	switch {
	case q == 0:
		q = DefaultQueue
	case q < 0:
		q = 0
	}
	r.tickets = make(chan struct{}, 1+q)
	r.slot = make(chan struct{}, 1)
	gomem := "off"
	if r.soft > 0 {
		gomem = strconv.FormatInt(r.soft, 10)
	}
	r.env = append([]string{"GOMEMLIMIT=" + gomem, "GOMAXPROCS=1", "GOTRACEBACK=single"}, o.Env...)
	return r, nil
}

// ticket reserves a place among the uploads in progress, without waiting:
// false when as many are being read, waiting or decoded as the queue
// allows. The caller reads the upload only after it got a ticket, so the
// uploads held in memory are bounded too.
func (r *runner) ticket() (release func(), ok bool) {
	select {
	case r.tickets <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-r.tickets }) }, true
	default:
		return nil, false
	}
}

// headTail keeps the first and the last bytes written to it: the runtime's
// "fatal error" line comes first, a refusal line last, and a stack trace
// may lie between.
type headTail struct {
	head, tail []byte
	max        int
}

func (t *headTail) Write(p []byte) (int, error) {
	n := len(p)
	if room := t.max - len(t.head); room > 0 {
		k := min(room, len(p))
		t.head = append(t.head, p[:k]...)
		p = p[k:]
	}
	t.tail = append(t.tail, p...)
	if len(t.tail) > t.max {
		t.tail = append(t.tail[:0], t.tail[len(t.tail)-t.max:]...)
	}
	return n, nil
}

func (t *headTail) String() string { return string(t.head) + "\n" + string(t.tail) }

// capped keeps at most max bytes and notes whether more came. It never
// fails, so the child is never blocked on a full pipe.
type capped struct {
	bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); len(p) > room {
		c.over = true
		if room > 0 {
			c.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// run decodes one upload in a child and returns the finished JPEG. It
// waits (as long as ctx allows) until no other child runs. The child is
// killed when it runs past the time limit; its output counts only when it
// exits normally, so a killed child leaves nothing behind.
func (r *runner) run(ctx context.Context, data []byte, p params) ([]byte, error) {
	select {
	case r.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-r.slot }()
	r.mu.Lock()
	r.running++
	if r.hook != nil {
		r.hook("start", r.running)
	}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.running--
		if r.hook != nil {
			r.hook("end", r.running)
		}
		r.mu.Unlock()
	}()

	runCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	args := append(append([]string(nil), r.cmd[1:]...),
		"-rotate", strconv.Itoa(p.rotate),
		"-side", strconv.Itoa(p.side),
		"-quality", strconv.Itoa(p.quality),
		"-budget", strconv.FormatInt(p.budget, 10),
		"-max-input", strconv.FormatInt(MaxUpload, 10),
		"-mem-soft", strconv.FormatInt(r.soft, 10),
		"-mem-hard", strconv.FormatInt(r.hard, 10),
	)
	cmd := exec.CommandContext(runCtx, r.cmd[0], args...)
	cmd.Env = r.env
	cmd.Dir = "/"
	cmd.Stdin = bytes.NewReader(data)
	out := &capped{max: int(MaxUpload)}
	errs := &headTail{max: 2048}
	cmd.Stdout = out
	cmd.Stderr = errs
	cmd.WaitDelay = 2 * time.Second
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	var rss int64
	if ps := cmd.ProcessState; ps != nil {
		if ru, ok := ps.SysUsage().(*syscall.Rusage); ok {
			rss = ru.Maxrss << 10 // kilobytes on Linux
		}
	}
	stderr := errs.String()
	if peak := parsePeak(stderr); peak > 0 {
		rss = peak // the child's own figure; rusage also counts the parent's pages at the start
	}
	r.mu.Lock()
	r.lastRSS = rss
	r.mu.Unlock()
	switch {
	case err == nil && !out.over:
		r.log.Debug("media: decoded", "ms", elapsed.Milliseconds(), "peakRSS", rss)
		return out.Bytes(), nil
	case err == nil:
		return nil, &Error{Code: CodeFailed, Detail: "the decoder wrote more than the limit"}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err() // the request went away
	}
	if runCtx.Err() != nil {
		r.log.Warn("media: decoder stopped at its time limit", "limit", r.timeout, "peakRSS", rss)
		return nil, &Error{Code: CodeTimeout, Detail: fmt.Sprintf("killed after %v", r.timeout)}
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return nil, &Error{Code: CodeFailed, Err: err}
	}
	if exit.ExitCode() == childRefused {
		if e, ok := parseRefusal(stderr); ok {
			return nil, e
		}
	}
	firstLine, _, _ := strings.Cut(strings.TrimSpace(stderr), "\n")
	if strings.Contains(stderr, "out of memory") || killedBySignal(exit) {
		// The runtime's "fatal error: out of memory" at the data limit, or
		// the kernel's out-of-memory killer (the container's limit).
		r.log.Warn("media: decoder ran out of memory", "status", exit.ExitCode(), "peakRSS", rss, "first", firstLine)
		return nil, &Error{Code: CodeMemory, Detail: firstLine}
	}
	r.log.Error("media: decoder failed", "status", exit.ExitCode(), "first", firstLine)
	return nil, &Error{Code: CodeFailed, Detail: fmt.Sprintf("status %d: %s", exit.ExitCode(), firstLine)}
}

func killedBySignal(e *exec.ExitError) bool {
	ws, ok := e.Sys().(syscall.WaitStatus)
	return ok && ws.Signaled()
}
