package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"familytree/internal/store"
	"familytree/internal/tree"
)

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func mediaFiles(t *testing.T, st *store.Store) []string {
	t.Helper()
	es, err := st.List(store.DirMedia)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name)
	}
	return out
}

// An upload through the child: stored under the hash of the result, with
// its small versions; the same upload again is the same photo.
func TestUploadStoresAndDeduplicates(t *testing.T) {
	lib, st := newLib(t, testChild())
	scene := quadrants(2800, 1600)
	data := withSegments(encJPEG(t, storedFor(scene, 6), 90), app1Exif(6, false, true))
	got, err := upload(t, lib, data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !ValidID(got.ID) || got.Width != 2560 || got.Height != 1463 || got.Existed {
		t.Errorf("stored %+v", got)
	}
	file, err := st.ReadFile(mediaName(got.ID))
	if err != nil {
		t.Fatal(err)
	}
	if sha(file) != got.ID || int64(len(file)) != got.Size {
		t.Errorf("the file's hash or size is not its id")
	}
	wantQuadrants(t, decodeOut(t, file), upright, "stored photo")
	if bytes.Contains(file, []byte("GPSMARK")) {
		t.Errorf("GPS data in the stored photo")
	}
	// Small versions are there right after the upload.
	for v, want := range map[Variant][2]int{Thumb: {320, 183}, Avatar: {320, 320}} {
		c, err := st.ReadFile(cacheName(got.ID, v))
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(c))
		if err != nil || cfg.Width != want[0] || cfg.Height != want[1] {
			t.Errorf("%s: %dx%d, %v; want %v", v, cfg.Width, cfg.Height, err, want)
		}
		decodeOut(t, c)
	}

	// Older file times, then the same upload again.
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(st.Dir(), mediaName(got.ID)), old, old); err != nil {
		t.Fatal(err)
	}
	again, err := upload(t, lib, data, 0)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != got.ID || !again.Existed {
		t.Errorf("second upload: %+v, want the same id, existed", again)
	}
	if files := mediaFiles(t, st); len(files) != 1 {
		t.Errorf("media/ holds %v", files)
	}
	if e, _ := st.Stat(mediaName(got.ID)); time.Since(e.ModTime) > time.Hour {
		t.Errorf("the second upload did not renew the file's time (%v)", e.ModTime)
	}
	// Turned by the user: another photo.
	turned, err := upload(t, lib, data, 90)
	if err != nil || turned.ID == got.ID || turned.Width != 1463 || turned.Height != 2560 {
		t.Errorf("turned upload: %+v, %v", turned, err)
	}
}

func TestUploadRefusals(t *testing.T) {
	lib, st := newLib(t, testChild())
	big := io.MultiReader(bytes.NewReader(encJPEG(t, quadrants(8, 8), 90)), &countingReader{})
	ctx := context.Background()
	if _, err := lib.Upload(ctx, big, 0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversized stream: %v", err)
	}
	if _, err := lib.Upload(ctx, bytes.NewReader(encJPEG(t, quadrants(8, 8), 90)), 45); !errors.Is(err, ErrRotation) {
		t.Errorf("rotation 45: %v", err)
	}
	for name, tc := range map[string]struct {
		data []byte
		code Code
		kind Kind
	}{
		"zero bytes":            {nil, CodeEmpty, KindUnknown},
		"heic":                  {[]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), CodeFormat, KindHEIF},
		"svg":                   {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), CodeFormat, KindSVG},
		"progressive 60 MP":     {jpegHeaderOnly(9504, 6336, 3, true), CodeTooManyPixels, KindJPEG},
		"16-bit PNG 30 MP":      {pngFile(ihdr(6000, 5000, 16, 6, 0), nil, nil), CodeTooManyPixels, KindPNG},
		"truncated (in child)":  {func() []byte { j := encJPEG(t, quadrants(256, 256), 90); return j[:len(j)/2] }(), CodeDamaged, KindJPEG},
		"html behind JPEG head": {append([]byte{0xFF, 0xD8, 0xFF, 0xFE, 0, 4, 'h', 'i'}, []byte("<html><script>alert(1)</script>")...), CodeDamaged, KindJPEG},
	} {
		_, err := upload(t, lib, tc.data, 0)
		var e *Error
		if !errors.As(err, &e) || e.Code != tc.code || e.Kind != tc.kind {
			t.Errorf("%s: %v, want %s (%s)", name, err, tc.code, tc.kind)
		}
	}
	if files := mediaFiles(t, st); len(files) != 0 {
		t.Errorf("refused uploads left %v", files)
	}
}

// One child at a time: two uploads at once are decoded one after the
// other; with no queue a third is turned away at once.
func TestUploadsAreSerialised(t *testing.T) {
	child := testChild()
	child.Env = append(child.Env, "FT_MEDIA_TEST_SLEEP=300ms")
	lib, _ := newLib(t, child)
	var mu sync.Mutex
	most, starts := 0, 0
	lib.run.hook = func(event string, running int) {
		mu.Lock()
		defer mu.Unlock()
		most = max(most, running)
		if event == "start" {
			starts++
		}
	}
	a := encJPEG(t, quadrants(64, 48), 90)
	b := encPNG(t, quadrants(48, 64))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	began := time.Now()
	for i, data := range [][]byte{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = upload(t, lib, data, 0)
		}()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("uploads: %v, %v", errs[0], errs[1])
	}
	if most != 1 || starts != 2 {
		t.Errorf("children at once: %d (starts %d), want 1", most, starts)
	}
	if took := time.Since(began); took < 600*time.Millisecond {
		t.Errorf("two 300 ms children took %v together: not one after the other", took)
	}

	// Queue of none: while one upload is being read, another is busy.
	child.Queue = -1
	lib2, _ := newLib(t, child)
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		_, err := lib2.Upload(context.Background(), pr, 0)
		done <- err
	}()
	time.Sleep(50 * time.Millisecond) // the first holds its ticket while it reads
	if _, err := upload(t, lib2, a, 0); !errors.Is(err, ErrBusy) {
		t.Errorf("second upload with a full queue: %v, want busy", err)
	}
	pw.Write(a)
	pw.Close()
	if err := <-done; err != nil {
		t.Errorf("first upload: %v", err)
	}
	if _, err := upload(t, lib2, a, 0); err != nil {
		t.Errorf("after the first finished: %v", err)
	}
}

// A child that runs past its time limit is killed; nothing is stored and
// the answer is a typed error.
func TestChildTimeout(t *testing.T) {
	child := testChild()
	child.Env = append(child.Env, "FT_MEDIA_TEST_SLEEP=30s")
	child.Timeout = 300 * time.Millisecond
	lib, st := newLib(t, child)
	began := time.Now()
	_, err := upload(t, lib, encJPEG(t, quadrants(64, 48), 90), 0)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v, want timeout", err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("the kill took %v", took)
	}
	if files := mediaFiles(t, st); len(files) != 0 {
		t.Errorf("a killed child left %v", files)
	}
	// The slot is free again.
	child.Env = testChild().Env
	child.Timeout = 0
	lib.run.env = append(lib.run.env[:3:3], child.Env...)
	lib.run.timeout = DefaultTimeout
	if _, err := upload(t, lib, encJPEG(t, quadrants(64, 48), 90), 0); err != nil {
		t.Errorf("upload after a timeout: %v", err)
	}
}

// A child that takes more memory than its hard limit dies; the parent
// answers out-of-memory and stores nothing.
func TestChildMemoryLimit(t *testing.T) {
	if raceOn {
		t.Skip("the test binary under -race cannot run with a data limit; TestRealChild covers this")
	}
	child := testChild()
	child.Env = append(child.Env, "FT_MEDIA_TEST_HOG=1")
	child.Hard = 128 << 20
	child.Soft = -1
	lib, st := newLib(t, child)
	_, err := upload(t, lib, encJPEG(t, quadrants(64, 48), 90), 0)
	if !errors.Is(err, ErrMemory) {
		t.Fatalf("got %v, want out of memory", err)
	}
	if files := mediaFiles(t, st); len(files) != 0 {
		t.Errorf("a failed child left %v", files)
	}
}

// The real program, built as the image builds it: the abuse list's large
// pictures, its memory, and the hard limit and time limit on it.
func TestRealChild(t *testing.T) {
	exe := realChild(t)
	lib, st := newLib(t, ChildOptions{Command: []string{exe, "decode"}})
	measure := func(name string, data []byte) {
		t.Helper()
		began := time.Now()
		got, err := upload(t, lib, data, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		rss := lib.run.lastRSS
		t.Logf("%s (%d kB in): %dx%d in %v, child peak RSS %d MiB (hard limit %d MiB)",
			name, len(data)>>10, got.Width, got.Height, time.Since(began).Round(time.Millisecond), rss>>20, DefaultChildHard>>20)
		if rss > DefaultChildHard {
			t.Errorf("%s: child peak %d MiB above its hard limit", name, rss>>20)
		}
	}
	measure("100 MP grey baseline JPEG", flatJPEG(10000, 10000, 1, false))
	measure("130 MP 4:2:0 baseline JPEG (budget edge)", flatJPEG(11392, 11392, 3, false))
	measure("40 MP progressive grey JPEG (budget edge)", flatJPEG(6400, 6400, 1, true))
	measure("12 MP photo-like JPEG with EXIF", withSegments(encJPEG(t, quadrants(4000, 3000), 92), app1Exif(6, false, true)))

	var self syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &self); err == nil {
		t.Logf("this test process (parent side; with -race: inflated by the detector) peak RSS %d MiB", self.Maxrss>>10)
	}

	// The progressive 60 MP JPEG never reaches the child.
	starts := 0
	lib.run.hook = func(event string, _ int) {
		if event == "start" {
			starts++
		}
	}
	if _, err := upload(t, lib, jpegHeaderOnly(9504, 6336, 3, true), 0); !errors.Is(err, ErrTooManyPixels) || starts != 0 {
		t.Errorf("progressive 60 MP: %v (children started: %d)", err, starts)
	}
	lib.run.hook = nil
	before := len(mediaFiles(t, st))

	// Hard limit: a 100 MP picture fits the budget but not a 64 MiB child.
	small, _ := newLib(t, ChildOptions{Command: []string{exe, "decode"}, Hard: 64 << 20, Soft: 48 << 20})
	if _, err := upload(t, small, flatJPEG(10000, 10000, 1, false), 0); !errors.Is(err, ErrMemory) {
		t.Errorf("100 MP in a 64 MiB child: %v, want out of memory", err)
	} else {
		t.Logf("100 MP in a 64 MiB child: refused as %v (the child died before it could report its peak)", CodeOf(err))
	}
	// Time limit on a real decode.
	slow, slowSt := newLib(t, ChildOptions{Command: []string{exe, "decode"}, Timeout: 20 * time.Millisecond})
	if _, err := upload(t, slow, flatJPEG(10000, 10000, 1, false), 0); !errors.Is(err, ErrTimeout) {
		t.Errorf("100 MP with a 20 ms limit: %v, want timeout", err)
	}
	if len(mediaFiles(t, slowSt)) != 0 || len(mediaFiles(t, st)) != before {
		t.Errorf("a stopped child left a file")
	}
}

func TestOpenAndSweep(t *testing.T) {
	lib, st := newLib(t, testChild())
	got, err := upload(t, lib, encJPEG(t, quadrants(900, 1200), 90), 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for v, want := range map[Variant][2]int{Full: {900, 1200}, Thumb: {240, 320}, Avatar: {320, 320}} {
		s, err := lib.Open(ctx, got.ID, v)
		if err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		b, _ := io.ReadAll(s)
		s.Close()
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width != want[0] || cfg.Height != want[1] || int64(len(b)) != s.Size || s.ModTime.IsZero() {
			t.Errorf("%s: %dx%d (%d bytes, size %d), %v", v, cfg.Width, cfg.Height, len(b), s.Size, err)
		}
	}
	// A missing small version is made on request.
	if err := st.Remove(cacheName(got.ID, Avatar)); err != nil {
		t.Fatal(err)
	}
	if s, err := lib.Open(ctx, got.ID, Avatar); err != nil {
		t.Errorf("avatar after the cache was emptied: %v", err)
	} else {
		s.Close()
	}
	if _, err := st.Stat(cacheName(got.ID, Avatar)); err != nil {
		t.Errorf("the avatar was not put back in the cache: %v", err)
	}
	// Only well-formed ids are looked up.
	for _, id := range []string{"", "../tree.ged", got.ID[:63], got.ID + "0", "A" + got.ID[1:], "../media/" + got.ID[9:], got.ID[:60] + ".jpg"} {
		if _, err := lib.Open(ctx, id, Full); !errors.Is(err, ErrNotFound) {
			t.Errorf("Open(%q): %v", id, err)
		}
	}
	if _, err := lib.Open(ctx, sha([]byte("nincs ilyen")), Thumb); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}

	// The photo leaves media/ (the tree service trashes it): its small
	// versions are no longer served and the sweep removes them.
	keep, err := upload(t, lib, encPNG(t, quadrants(100, 80)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Rename(mediaName(got.ID), store.DirTrash+"/"+got.ID+".jpg"); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Open(ctx, got.ID, Thumb); !errors.Is(err, ErrNotFound) {
		t.Errorf("thumbnail of a trashed photo: %v", err)
	}
	if err := st.WriteFile(store.DirCache+"/other-file.bin", []byte("x")); err != nil {
		t.Fatal(err)
	}
	removed, err := lib.SweepCache()
	if err != nil || len(removed) != 1 || removed[0] != got.ID {
		t.Errorf("SweepCache: %v, %v", removed, err)
	}
	es, _ := st.List(store.DirCache)
	var names []string
	for _, e := range es {
		names = append(names, e.Name)
	}
	if len(names) != 3 || !lib.Exists(keep.ID) {
		t.Errorf("cache after the sweep: %v", names)
	}
}

// The tree service's ZIP import: our own exported photos pass and keep
// their ids; a photo carrying metadata or anything after its end does not.
func TestImportedPhotos(t *testing.T) {
	lib, st := newLib(t, testChild())
	got, err := upload(t, lib, encJPEG(t, quadrants(640, 480), 90), 0)
	if err != nil {
		t.Fatal(err)
	}
	ours, _ := st.ReadFile(mediaName(got.ID))
	if err := lib.CheckImported(got.ID, bytes.NewReader(ours)); err != nil {
		t.Errorf("our own photo: %v", err)
	}
	gray, err := upload(t, lib, encPNG(t, quadrants(64, 48)), 0)
	if err != nil {
		t.Fatal(err)
	}
	g, _ := st.ReadFile(mediaName(gray.ID))
	if err := lib.CheckImported(gray.ID, bytes.NewReader(g)); err != nil {
		t.Errorf("our own small photo: %v", err)
	}
	// Go's encoder on a grey picture writes one component: also ours.
	one := encJPEG(t, quadrants(64, 48), 88)
	if err := lib.CheckImported(sha(one), bytes.NewReader(one)); err != nil {
		t.Errorf("a plain Go JPEG: %v", err)
	}
	for name, data := range map[string][]byte{
		"exif":            withSegments(ours, app1Exif(1, false, true)),
		"comment":         withSegments(ours, segment(0xFE, []byte("Kovács"))),
		"icc":             withSegments(ours, metadataSegments()[1]),
		"jfif thumbnail":  withSegments(ours, segment(0xE0, append([]byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01\x01\x01"), 0, 0, 0))),
		"trailing zip":    append(append([]byte(nil), ours...), []byte("PK\x03\x04 payload")...),
		"progressive":     flatJPEG(64, 48, 1, true),
		"too large":       flatJPEG(2600, 100, 1, false),
		"png":             encPNG(t, quadrants(8, 8)),
		"cut off":         ours[:len(ours)/2],
		"empty":           nil,
		"jfif bare (ok)?": withSegments(ours, segment(0xE0, []byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01\x00\x00"))),
	} {
		err := lib.CheckImported(sha(data), bytes.NewReader(data))
		if name == "jfif bare (ok)?" {
			if err != nil {
				t.Errorf("a bare JFIF header is refused: %v", err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := lib.CheckImported(got.ID, bytes.NewReader(g)); err == nil {
		t.Errorf("content that is not its id: accepted")
	}
}

// Export ZIP → import keeps every photo id (the interop test), with
// the pipeline's check plugged into the tree service.
func TestExportImportKeepsPhotoIDs(t *testing.T) {
	libA, stA := newLib(t, testChild())
	svcA, err := tree.Open(stA, tree.ServiceOptions{CheckMedia: libA.CheckImported})
	if err != nil {
		t.Fatal(err)
	}
	defer svcA.Close()
	given, surname := "Géza", "Kovács"
	started, err := svcA.StartWithYourself("admin", tree.Facts{Given: &given, Surname: &surname})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, data := range [][]byte{encJPEG(t, quadrants(800, 600), 90), encPNG(t, quadrants(300, 400))} {
		got, err := upload(t, libA, data, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, got.ID)
		if _, err := svcA.Apply("admin", svcA.Rev(), func(tr *tree.Tree) (tree.ChangeSet, error) { return tr.AddPhoto(started.Person, got.ID) }); err != nil {
			t.Fatal(err)
		}
	}
	var zipBuf bytes.Buffer
	if _, err := svcA.ExportZIP(&zipBuf); err != nil {
		t.Fatal(err)
	}

	libB, stB := newLib(t, testChild())
	svcB, err := tree.Open(stB, tree.ServiceOptions{CheckMedia: libB.CheckImported})
	if err != nil {
		t.Fatal(err)
	}
	defer svcB.Close()
	plan, err := svcB.AnalyzeImport("admin", "csaladfa.zip", bytes.NewReader(zipBuf.Bytes()), tree.ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcB.CommitImport("admin", plan.Token); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		a, _ := stA.ReadFile(mediaName(id))
		b, err := stB.ReadFile(mediaName(id))
		if err != nil || !bytes.Equal(a, b) || sha(b) != id {
			t.Errorf("photo %s did not come over unchanged: %v", id[:8], err)
		}
		if s, err := libB.Open(context.Background(), id, Avatar); err != nil {
			t.Errorf("avatar of an imported photo: %v", err)
		} else {
			s.Close()
		}
	}

	// A photo with metadata put into media/ by hand, referenced and
	// exported: the import refuses it.
	tainted := withSegments(encJPEG(t, quadrants(64, 48), 90), app1Exif(1, false, true))
	tid := sha(tainted)
	if err := stA.WriteFile(mediaName(tid), tainted); err != nil {
		t.Fatal(err)
	}
	if _, err := svcA.Apply("admin", svcA.Rev(), func(tr *tree.Tree) (tree.ChangeSet, error) { return tr.AddPhoto(started.Person, tid) }); err != nil {
		t.Fatal(err)
	}
	zipBuf.Reset()
	if _, err := svcA.ExportZIP(&zipBuf); err != nil {
		t.Fatal(err)
	}
	libC, stC := newLib(t, testChild())
	svcC, err := tree.Open(stC, tree.ServiceOptions{CheckMedia: libC.CheckImported})
	if err != nil {
		t.Fatal(err)
	}
	defer svcC.Close()
	if _, err := svcC.AnalyzeImport("admin", "csaladfa.zip", bytes.NewReader(zipBuf.Bytes()), tree.ImportOptions{}); err == nil {
		t.Errorf("an export with a photo carrying EXIF/GPS was accepted")
	}
}

// The child gets its own small environment, never the server's (which
// holds the proxy secret), and its answers are read back exactly.
func TestChildEnvironmentAndProtocol(t *testing.T) {
	t.Setenv("FT_PROXY_SECRET", "nagyon-titkos")
	r, err := newRunner(ChildOptions{Command: []string{"/familytree", "decode"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"GOMEMLIMIT=" + strconv.FormatInt(DefaultChildSoft, 10), "GOMAXPROCS=1", "GOTRACEBACK=single"}
	if !slices.Equal(r.env, want) {
		t.Errorf("child environment %v, want %v", r.env, want)
	}
	if e, ok := parseRefusal("decode: media: photo-format (heif)\ndecode: peak 1234\nrefused photo-format heif\n"); !ok || e.Code != CodeFormat || e.Kind != KindHEIF {
		t.Errorf("parseRefusal: %+v %v", e, ok)
	}
	if e, ok := parseRefusal("refused photo-damaged -\n"); !ok || e.Code != CodeDamaged || e.Kind != "" {
		t.Errorf("parseRefusal without kind: %+v %v", e, ok)
	}
	for _, s := range []string{"", "fatal error: out of memory", "refused no-such-code jpeg", "refusedphoto-format heif"} {
		if _, ok := parseRefusal(s); ok {
			t.Errorf("parseRefusal(%q) accepted", s)
		}
	}
	if parsePeak("x\ndecode: peak 2048\n") != 2048<<10 || parsePeak("decode: peak lots") != 0 {
		t.Errorf("parsePeak")
	}
	ht := &headTail{max: 4}
	ht.Write([]byte("abcdefghij"))
	ht.Write([]byte("klm"))
	if ht.String() != "abcd\njklm" {
		t.Errorf("headTail kept %q", ht.String())
	}
}

// repeatScans is a baseline grey JPEG of w×h pixels whose one scan is
// written n times over: legal enough for the decoder, which goes over the
// whole picture once per scan.
func repeatScans(w, h, n int) []byte {
	j := flatJPEG(w, h, 1, false)
	i := bytes.Index(j, []byte{0xFF, 0xDA})
	head, scan := j[:i], j[i:len(j)-2]
	out := append([]byte(nil), head...)
	for range n {
		out = append(out, scan...)
	}
	return append(out, 0xFF, 0xD9)
}

// Photos decoded inside the server (an imported photo, the small versions)
// may have at most one scan per component: a few megabytes repeating one
// scan of a 2560-pixel picture a hundred times took seconds of the server's
// CPU, and the 32 MiB a photo may have bought most of a minute.
func TestStoredPhotoScansAreBounded(t *testing.T) {
	lib, _ := newLib(t, testChild())
	one := repeatScans(PhotoSide, PhotoSide, 1)
	if err := lib.CheckImported(sha(one), bytes.NewReader(one)); err != nil {
		t.Fatalf("one scan: %v", err)
	}
	for _, n := range []int{2, 100} {
		many := repeatScans(PhotoSide, PhotoSide, n)
		start := time.Now()
		err := lib.CheckImported(sha(many), bytes.NewReader(many))
		if !errors.Is(err, ErrUnsupported) {
			t.Errorf("%d scans of one component: %v, want photo-unsupported", n, err)
		}
		if _, err := smallVersion(many, Thumb); !errors.Is(err, ErrUnsupported) {
			t.Errorf("thumbnail of %d scans: %v, want photo-unsupported", n, err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%d scans: refused after %v, want before any decoding", n, d)
		}
	}
}
