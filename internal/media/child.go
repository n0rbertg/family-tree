package media

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

// The decode child: `familytree decode [flags] < upload > photo.jpg`.
//
// The server starts it for every upload (Runner) and gives it the file on
// standard input; it writes the finished JPEG to standard output and exits.
// It is a separate, short-lived process so that a decoder that misbehaves
// on a hostile file (too much memory, too much time, a crash) takes only
// the child down: the server kills it on a wall-clock limit, and the child
// sets its own memory limits before it reads anything (and asks the kernel
// to pick it, not the server, should the container run out of memory:
// preferOOMKill):
//
//   - a soft limit (the GOMEMLIMIT mechanism) that makes the garbage
//     collector work harder as the heap approaches it, and
//   - a hard one, RLIMIT_DATA, which the kernel enforces on every private
//     writable mapping the Go runtime makes: past it the runtime's next
//     request for memory fails and the process dies ("out of memory")
//     instead of growing into the server's share of the container.
//
// Exit status: 0 the JPEG is on standard output; 3 the photo is refused,
// with one line "refused <code> <kind>" on standard error; anything else is
// a failure (2 is how the Go runtime exits on a fatal error).

// Child exit statuses.
const (
	childOK      = 0
	childFailed  = 1
	childUsage   = 2
	childRefused = 3
)

// testHookLimitsSet, when a test sets it in its own child process, runs
// right after the memory limits are in place. Always nil in the server.
var testHookLimitsSet func()

// childPrefix starts the line by which the child names a refusal.
const childPrefix = "refused "

// ChildMain runs the decode child with the arguments after "decode".
func ChildMain(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("decode", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rotate := fs.Int("rotate", 0, "clockwise turn chosen by the user: 0, 90, 180 or 270")
	side := fs.Int("side", PhotoSide, "longest side of the result in pixels")
	quality := fs.Int("quality", PhotoQuality, "JPEG quality, 1-100")
	budget := fs.Int64("budget", DefaultBudget, "most bytes decoding may allocate")
	maxInput := fs.Int64("max-input", MaxUpload, "most bytes read from standard input")
	memSoft := fs.Int64("mem-soft", 0, "soft memory limit in bytes (0: none)")
	memHard := fs.Int64("mem-hard", 0, "hard memory limit (RLIMIT_DATA) in bytes (0: none)")
	if err := fs.Parse(args); err != nil {
		return childUsage
	}
	if fs.NArg() != 0 || !ValidRotation(*rotate) || *side < 1 || *quality < 1 || *quality > 100 || *budget < 1 || *maxInput < 1 {
		fmt.Fprintln(stderr, "decode: invalid arguments")
		return childUsage
	}
	if err := preferOOMKill(); err != nil {
		// Not a reason to refuse the photo: the memory limits below still
		// hold the child to its share.
		fmt.Fprintln(stderr, "decode: cannot raise oom_score_adj:", err)
	}
	if *memHard > 0 {
		if err := setDataLimit(*memHard); err != nil {
			fmt.Fprintln(stderr, "decode: cannot set the memory limit:", err)
			return childFailed
		}
	}
	if *memSoft > 0 {
		debug.SetMemoryLimit(*memSoft)
	}
	if testHookLimitsSet != nil {
		testHookLimitsSet()
	}
	data, err := readAtMost(stdin, *maxInput)
	if err == nil {
		var out []byte
		out, err = normalise(data, params{rotate: *rotate, side: *side, quality: *quality, budget: *budget})
		if err == nil {
			if _, err := stdout.Write(out); err != nil {
				fmt.Fprintln(stderr, "decode: write:", err)
				return childFailed
			}
			reportPeak(stderr)
			return childOK
		}
	}
	reportPeak(stderr)
	var e *Error
	if errors.As(err, &e) {
		kind := e.Kind
		if kind == "" {
			kind = "-"
		}
		// The detail is for the server log; it never holds file content.
		fmt.Fprintf(stderr, "decode: %v\n%s%s %s\n", e, childPrefix, e.Code, kind)
		return childRefused
	}
	fmt.Fprintln(stderr, "decode:", err)
	return childFailed
}

// peakPrefix starts the line by which the child reports its peak memory.
const peakPrefix = "decode: peak "

// reportPeak writes the peak resident memory of this process (VmHWM) for
// the server's log. It is read from /proc rather than getrusage because
// the child's ru_maxrss also counts the parent's memory from the moment
// the child was started (the parent's pages are the child's until exec).
func reportPeak(w io.Writer) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(status), "\n") {
		if v, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			fields := strings.Fields(v)
			if len(fields) == 2 && fields[1] == "kB" {
				fmt.Fprintf(w, "%s%s\n", peakPrefix, fields[0])
			}
			return
		}
	}
}

// parsePeak finds the peak the child reported, in bytes; 0 if none.
func parsePeak(stderr string) int64 {
	for _, line := range strings.Split(stderr, "\n") {
		if v, ok := strings.CutPrefix(line, peakPrefix); ok {
			if kb, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return kb << 10
			}
		}
	}
	return 0
}

// parseRefusal finds the child's refusal line in what it wrote to standard
// error.
func parseRefusal(stderr string) (*Error, bool) {
	var rest string
	found := false
	for _, line := range strings.Split(stderr, "\n") {
		if r, ok := strings.CutPrefix(line, childPrefix); ok {
			rest, found = r, true
		}
	}
	if !found {
		return nil, false
	}
	code, kind, _ := strings.Cut(rest, " ")
	if !knownCodes[Code(code)] {
		return nil, false
	}
	if kind == "-" {
		kind = ""
	}
	return &Error{Code: Code(code), Kind: Kind(kind)}, true
}

// ValidRotation reports whether deg is a rotation the user can choose.
func ValidRotation(deg int) bool { return deg == 0 || deg == 90 || deg == 180 || deg == 270 }
