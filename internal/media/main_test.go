package media

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"familytree/internal/store"
)

// The test binary is also the decode child of most tests: started with
// FT_MEDIA_TEST_CHILD=1 and "decode", it runs ChildMain like the server's
// binary would. Two test-only switches make a child misbehave on purpose:
// FT_MEDIA_TEST_SLEEP (a duration to wait before starting, for the time
// limit) and FT_MEDIA_TEST_HOG=1 (take memory until the limit stops it).
func TestMain(m *testing.M) {
	if os.Getenv("FT_MEDIA_TEST_CHILD") == "1" && len(os.Args) > 1 && os.Args[1] == "decode" {
		if d, err := time.ParseDuration(os.Getenv("FT_MEDIA_TEST_SLEEP")); err == nil {
			time.Sleep(d)
		}
		if os.Getenv("FT_MEDIA_TEST_HOG") == "1" {
			testHookLimitsSet = hog
		}
		if os.Getenv("FT_MEDIA_TEST_OOM") == "1" {
			// Report the child's oom_score_adj once its limits are set.
			testHookLimitsSet = func() {
				b, _ := os.ReadFile("/proc/self/oom_score_adj")
				os.Stderr.WriteString("oom_score_adj " + strings.TrimSpace(string(b)) + "\n")
				os.Exit(0)
			}
		}
		os.Exit(ChildMain(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	code := m.Run()
	if realChildDir != "" {
		os.RemoveAll(realChildDir)
	}
	os.Exit(code)
}

var hogged [][]byte

// hog takes memory 16 MiB at a time and touches it, for ever.
func hog() {
	for {
		b := make([]byte, 16<<20)
		for i := range b {
			b[i] = byte(i)
		}
		hogged = append(hogged, b)
	}
}

// testChild is the test binary as decode child.
func testChild() ChildOptions {
	o := ChildOptions{Command: []string{os.Args[0], "decode"}, Env: []string{"FT_MEDIA_TEST_CHILD=1"}}
	if raceOn {
		o.Soft, o.Hard = -1, -1
	}
	return o
}

var (
	realChildOnce sync.Once
	realChildDir  string
	realChildPath string
	realChildErr  string
)

// realChild builds the real program (cmd/familytree, without the race
// detector, as the image has it) and returns its path, for the tests that
// measure memory and need the hard memory limit. Without a Go toolchain the
// test is skipped.
func realChild(t *testing.T) string {
	t.Helper()
	realChildOnce.Do(func() {
		goBin, err := exec.LookPath("go")
		if err != nil {
			realChildErr = "no go toolchain: " + err.Error()
			return
		}
		dir, err := os.MkdirTemp("", "ft-media-child-")
		if err != nil {
			realChildErr = err.Error()
			return
		}
		realChildDir = dir
		root, _ := filepath.Abs("../..")
		out := filepath.Join(dir, "familytree")
		cmd := exec.Command(goBin, "build", "-trimpath", "-o", out, "./cmd/familytree")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if msg, err := cmd.CombinedOutput(); err != nil {
			realChildErr = "go build: " + err.Error() + "\n" + string(msg)
			return
		}
		realChildPath = out
	})
	if realChildPath == "" {
		if strings.HasPrefix(realChildErr, "no go toolchain") {
			t.Skip(realChildErr)
		}
		t.Fatal(realChildErr)
	}
	return realChildPath
}

func openStore(t testing.TB) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir(), store.Options{MinFree: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func newLib(t testing.TB, child ChildOptions) (*Library, *store.Store) {
	t.Helper()
	st := openStore(t)
	lib, err := New(st, Options{Child: child})
	if err != nil {
		t.Fatal(err)
	}
	return lib, st
}

func upload(t testing.TB, lib *Library, data []byte, rotate int) (Stored, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return lib.Upload(ctx, bytes.NewReader(data), rotate)
}

// run normalises in this process, as the child does.
func run(t testing.TB, data []byte, rotate int) []byte {
	t.Helper()
	out, err := normalise(data, params{rotate: rotate, side: PhotoSide, quality: PhotoQuality, budget: DefaultBudget})
	if err != nil {
		t.Fatalf("normalise: %v", err)
	}
	return out
}

// decodeOut checks a result the way the server does and decodes it.
func decodeOut(t testing.TB, out []byte) image.Image {
	t.Helper()
	if _, _, err := checkNormalised(out); err != nil {
		t.Fatalf("output does not pass checkNormalised: %v", err)
	}
	m, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("output does not decode: %v", err)
	}
	return m
}

func near(a color.Color, b color.NRGBA, tol int) bool {
	r, g, bl, _ := a.RGBA()
	d := func(x uint32, y uint8) int { return abs(int(x>>8) - int(y)) }
	return d(r, b.R) <= tol && d(g, b.G) <= tol && d(bl, b.B) <= tol
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// quadrantColours samples the middle of each quadrant: TL, TR, BL, BR.
func quadrantColours(m image.Image) [4]color.Color {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	at := func(x, y int) color.Color { return m.At(b.Min.X+x, b.Min.Y+y) }
	return [4]color.Color{at(w/4, h/4), at(3*w/4, h/4), at(w/4, 3*h/4), at(3*w/4, 3*h/4)}
}

func wantQuadrants(t testing.TB, m image.Image, want [4]color.NRGBA, label string) {
	t.Helper()
	got := quadrantColours(m)
	for i := range got {
		if !near(got[i], want[i], 40) {
			r, g, b, _ := got[i].RGBA()
			t.Errorf("%s: quadrant %d is (%d,%d,%d), want about %v", label, i, r>>8, g>>8, b>>8, want[i])
		}
	}
}

var upright = [4]color.NRGBA{cRed, cGreen, cBlue, cYellow}
