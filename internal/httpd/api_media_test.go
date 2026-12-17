package httpd

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"familytree/internal/auth"
	"familytree/internal/media"
	"familytree/internal/media/mediatest"
	"familytree/internal/store"
	"familytree/internal/tree"
)

// The photo routes, end to end: the pictures are generated (mediatest), the
// decoding child is this test binary (main_test.go).

// storePhoto puts a JPEG straight into media/, as an upload would have
// left it, and returns its id.
func (e *apiEnv) storePhoto(m image.Image) string {
	e.t.Helper()
	data := mediatest.JPEG(m)
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	if err := e.store.WriteFile(store.DirMedia+"/"+id+".jpg", data); err != nil && !errors.Is(err, store.ErrNotSynced) {
		e.t.Fatal(err)
	}
	return id
}

// upload sends a picture the way the page does.
func (c *client) upload(target string, data []byte, contentType string, opts ...reqOpt) *reply {
	c.e.t.Helper()
	return c.call(http.MethodPost, target, data, append([]reqOpt{header("Content-Type", contentType)}, opts...)...)
}

// uploaded sends a picture that must be stored, and returns the answer.
func (c *client) uploaded(target string, data []byte, contentType string) uploadJSON {
	c.e.t.Helper()
	var out uploadJSON
	c.upload(target, data, contentType).ok().into(&out)
	if !media.ValidID(out.Photo.ID) {
		c.e.t.Fatalf("upload answered photo id %q", out.Photo.ID)
	}
	return out
}

// fileIn says whether the data folder has the photo in a folder.
func (e *apiEnv) fileIn(dir, id string) bool {
	_, err := os.Stat(filepath.Join(e.dir, dir, id+".jpg"))
	return err == nil
}

// mediaFiles lists the photos in media/.
func (e *apiEnv) mediaFiles() []string {
	e.t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.dir, store.DirMedia))
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, en := range entries {
		out = append(out, en.Name())
	}
	return out
}

// fetchPhoto GETs a photo that must be there and checks the headers every
// photo has.
func (c *client) fetchPhoto(target string, opts ...reqOpt) *reply {
	c.e.t.Helper()
	r := c.get(target, opts...)
	if r.status != http.StatusOK {
		c.e.t.Fatalf("GET %s: %d %s", target, r.status, strings.TrimSpace(r.raw))
	}
	checkPhotoHeaders(c.e.t, r)
	return r
}

func checkPhotoHeaders(t *testing.T, r *reply) {
	t.Helper()
	for k, want := range map[string]string{
		"Content-Type":            "image/jpeg",
		"X-Content-Type-Options":  "nosniff",
		"Cache-Control":           "private, max-age=31536000, immutable",
		"Content-Disposition":     `inline; filename="photo.jpg"`,
		"Content-Security-Policy": ContentSecurityPolicy,
	} {
		if got := r.header.Get(k); got != want {
			t.Errorf("%s: %s %q, want %q", r.what, k, got, want)
		}
	}
	if etag := r.header.Get("ETag"); !strings.HasPrefix(etag, `"`) || !strings.Contains(r.what, strings.Trim(strings.SplitN(etag, "-", 2)[0], `"`)) {
		t.Errorf("%s: ETag %q is not made from the id", r.what, etag)
	}
}

func decodeJPEG(t *testing.T, data []byte) image.Image {
	t.Helper()
	m, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("not a JPEG: %v", err)
	}
	return m
}

func near(a color.Color, b color.NRGBA) bool {
	r, g, bl, _ := a.RGBA()
	d := func(x uint32, y uint8) int {
		v := int(x>>8) - int(y)
		if v < 0 {
			v = -v
		}
		return v
	}
	return d(r, b.R) <= 40 && d(g, b.G) <= 40 && d(bl, b.B) <= 40
}

// quadrantsAre checks the colour in the middle of each quadrant (top left,
// top right, bottom left, bottom right).
func quadrantsAre(t *testing.T, m image.Image, want [4]color.NRGBA, what string) {
	t.Helper()
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	at := [4]image.Point{{w / 4, h / 4}, {3 * w / 4, h / 4}, {w / 4, 3 * h / 4}, {3 * w / 4, 3 * h / 4}}
	for i, p := range at {
		if c := m.At(b.Min.X+p.X, b.Min.Y+p.Y); !near(c, want[i]) {
			r, g, bl, _ := c.RGBA()
			t.Errorf("%s: quadrant %d is (%d,%d,%d), want about %v", what, i, r>>8, g>>8, bl>>8, want[i])
		}
	}
}

// noMetadata checks that a stored photo carries nothing of the upload but
// the picture.
func noMetadata(t *testing.T, data []byte, what string) {
	t.Helper()
	for _, s := range []string{"Exif", mediatest.GPSMarker, mediatest.CameraMarker, "http://ns.adobe.com", "ICC_PROFILE"} {
		if bytes.Contains(data, []byte(s)) {
			t.Errorf("%s: the stored photo contains %q", what, s)
		}
	}
}

// personWithoutPhoto finds somebody in the small fixture who has no photo.
func (e *apiEnv) personWithoutPhoto(not ...string) string {
	e.t.Helper()
next:
	for _, p := range e.tree.ViewModel().Persons {
		if p.Photo != nil {
			continue
		}
		for _, n := range not {
			if p.ID == n {
				continue next
			}
		}
		return p.ID
	}
	e.t.Fatal("everybody has a photo")
	return ""
}

// Each accepted type comes back as a clean JPEG, under its hash, with its
// small versions.
func TestUploadEachTypeAndServe(t *testing.T) {
	s := newSite(t, envOptions{})
	pngPic := mediatest.Quadrants(200, 120)
	for name, up := range map[string]struct {
		data        []byte
		contentType string
		w, h        int
		check       func(t *testing.T, m image.Image)
	}{
		"jpeg": {mediatest.JPEG(mediatest.Quadrants(160, 120)), "image/jpeg", 160, 120,
			func(t *testing.T, m image.Image) { quadrantsAre(t, m, mediatest.Upright, "jpeg") }},
		"png": {mediatest.PNG(pngPic), "image/png", 200, 120,
			func(t *testing.T, m image.Image) { quadrantsAre(t, m, mediatest.Upright, "png") }},
		"16-bit png": {mediatest.FlatPNG(90, 60, 16, true), "image/png", 90, 60, nil},
		"webp": {mediatest.WebP(mediatest.TwoColours(64, 32)), "image/webp", 64, 32, func(t *testing.T, m image.Image) {
			if c := m.At(8, 16); !near(c, color.NRGBA{0, 0, 0, 255}) {
				t.Errorf("webp: left half is %v", c)
			}
			if c := m.At(56, 16); !near(c, color.NRGBA{255, 255, 255, 255}) {
				t.Errorf("webp: right half is %v", c)
			}
		}},
		// The type is a label for the cross-origin layer: the bytes decide.
		"png sent as jpeg": {mediatest.PNG(mediatest.Quadrants(100, 80)), "image/jpeg", 100, 80, nil},
	} {
		t.Run(name, func(t *testing.T) {
			out := s.reka.uploaded("/api/media/upload", up.data, up.contentType)
			if out.Change != nil || out.Photo.Width != up.w || out.Photo.Height != up.h || out.Photo.Existed {
				t.Errorf("answer: %+v", out)
			}
			id := out.Photo.ID
			r := s.viewer.fetchPhoto("/api/media/" + id)
			sum := sha256.Sum256([]byte(r.raw))
			if hex.EncodeToString(sum[:]) != id {
				t.Errorf("the photo's bytes are not what its id names")
			}
			if r.header.Get("ETag") != `"`+id+`"` || r.header.Get("Accept-Ranges") != "bytes" {
				t.Errorf("headers: %v", r.header)
			}
			m := decodeJPEG(t, []byte(r.raw))
			if b := m.Bounds(); b.Dx() != up.w || b.Dy() != up.h {
				t.Errorf("served %dx%d, want %dx%d", b.Dx(), b.Dy(), up.w, up.h)
			}
			if up.check != nil {
				up.check(t, m)
			}
			noMetadata(t, []byte(r.raw), name)
			for v, side := range map[string][2]int{"thumb": {320, 320}, "avatar": {320, 320}} {
				r := s.viewer.fetchPhoto("/api/media/" + id + "/" + v)
				if r.header.Get("ETag") != `"`+id+"-"+v+`"` {
					t.Errorf("%s ETag %q", v, r.header.Get("ETag"))
				}
				b := decodeJPEG(t, []byte(r.raw)).Bounds()
				if b.Dx() > side[0] || b.Dy() > side[1] || (v == "avatar" && b.Dx() != b.Dy()) {
					t.Errorf("%s is %dx%d", v, b.Dx(), b.Dy())
				}
			}
			// The same picture again is the same photo.
			again := s.reka.uploaded("/api/media/upload", up.data, up.contentType)
			if again.Photo.ID != id || !again.Photo.Existed {
				t.Errorf("second upload: %+v", again)
			}
		})
	}
}

// A phone held upright stores its picture turned and says so in EXIF, with
// the place it was taken: the stored photo is upright and has neither.
// The user's own quarter turn comes on top. Attaching to a person in the
// same request is one change that the person's answers agree with.
func TestPhonePhotoUprightWithoutGPS(t *testing.T) {
	s := newSite(t, envOptions{})
	person := s.personWithoutPhoto()
	pic := mediatest.Quadrants(240, 160)
	phone := mediatest.PhonePhoto(pic)
	if !bytes.Contains(phone, []byte(mediatest.GPSMarker)) {
		t.Fatal("the test photo has no GPS block")
	}
	rev := s.rev()
	out := s.reka.uploaded("/api/media/upload?person="+person, phone, "image/jpeg")
	if out.Photo.Width != 240 || out.Photo.Height != 160 {
		t.Errorf("stored %dx%d, want 240x160 (upright)", out.Photo.Width, out.Photo.Height)
	}
	ch := out.Change
	if ch == nil || ch.Seq == 0 || ch.Rev != rev+1 || ch.Person != person || ch.Changed == nil || len(ch.Changed.Persons) != 1 {
		t.Fatalf("change: %+v", ch)
	}
	if p := ch.Changed.Persons[0]; p.ID != person || p.Photo == nil || *p.Photo != out.Photo.ID {
		t.Errorf("the changed person: %+v", p)
	}
	got := s.viewer.fetchPhoto("/api/media/" + out.Photo.ID)
	noMetadata(t, []byte(got.raw), "phone photo")
	quadrantsAre(t, decodeJPEG(t, []byte(got.raw)), mediatest.Upright, "phone photo")

	// Everything that shows the person says the same.
	if d := s.viewer.person(person); len(d.Person.Photos) != 1 || d.Person.Photos[0] != (tree.Photo{ID: out.Photo.ID, Main: true}) {
		t.Errorf("person detail photos: %+v", d.Person.Photos)
	}
	var list personPhotosJSON
	s.viewer.get("/api/people/" + person + "/photos").ok().into(&list)
	if list.Rev != s.rev() || len(list.Photos) != 1 || !list.Photos[0].Main {
		t.Errorf("photo list: %+v", list)
	}
	for _, p := range s.viewer.viewModel().Persons {
		if p.ID == person && (p.Photo == nil || *p.Photo != out.Photo.ID) {
			t.Errorf("view-model photo: %v", p.Photo)
		}
	}

	// Turned a quarter clockwise by the user on top of the EXIF turn.
	turned := s.reka.uploaded("/api/media/upload?rotate=90", phone, "image/jpeg")
	if turned.Photo.Width != 160 || turned.Photo.Height != 240 {
		t.Errorf("turned: %dx%d", turned.Photo.Width, turned.Photo.Height)
	}
	m := decodeJPEG(t, []byte(s.viewer.fetchPhoto("/api/media/"+turned.Photo.ID).raw))
	quadrantsAre(t, m, [4]color.NRGBA{mediatest.Blue, mediatest.Red, mediatest.Yellow, mediatest.Green}, "turned")
}

// Serving: conditional requests, ranges, HEAD, and nothing for anybody who
// is not signed in or for ids that are not in media/.
func TestPhotoServing(t *testing.T) {
	s := newSite(t, envOptions{})
	person := s.personWithoutPhoto()
	id := s.reka.uploaded("/api/media/upload?person="+person, mediatest.JPEG(mediatest.Quadrants(300, 200)), "image/jpeg").Photo.ID
	full := s.viewer.fetchPhoto("/api/media/" + id)
	size := len(full.raw)

	// Conditional.
	r := s.viewer.get("/api/media/"+id, header("If-None-Match", `"`+id+`"`))
	if r.status != http.StatusNotModified || r.raw != "" || r.header.Get("ETag") != `"`+id+`"` {
		t.Errorf("If-None-Match: %d %q %v", r.status, r.raw, r.header)
	}
	if r := s.viewer.get("/api/media/"+id+"/thumb", header("If-None-Match", `"`+id+`"`)); r.status != http.StatusOK {
		t.Errorf("If-None-Match of the full photo on the thumbnail: %d", r.status)
	}
	// Ranges.
	r = s.viewer.get("/api/media/"+id, header("Range", "bytes=0-99"))
	if r.status != http.StatusPartialContent || len(r.raw) != 100 || r.raw != full.raw[:100] ||
		r.header.Get("Content-Range") != "bytes 0-99/"+itoa(size) || r.header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("range: %d %d bytes %v", r.status, len(r.raw), r.header)
	}
	r = s.viewer.get("/api/media/"+id, header("Range", "bytes=100-"), header("If-Range", `"`+id+`"`))
	if r.status != http.StatusPartialContent || r.raw != full.raw[100:] {
		t.Errorf("If-Range: %d", r.status)
	}
	r = s.viewer.get("/api/media/"+id, header("Range", "bytes="+itoa(size+10)+"-"))
	r.refused(http.StatusRequestedRangeNotSatisfiable, CodeRangeNotSatisfiable)
	if r.header.Get("Content-Disposition") != "" || r.header.Get("ETag") != "" || r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("a refused range keeps the photo's headers: %v", r.header)
	}
	// HEAD.
	r = s.viewer.call(http.MethodHead, "/api/media/"+id, nil)
	if r.status != http.StatusOK || r.raw != "" || r.header.Get("Content-Length") != itoa(size) || r.header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("HEAD: %d %v", r.status, r.header)
	}

	// Not there: never existed, not an id, or in the trash.
	for _, bad := range []string{strings.Repeat("0", 64), strings.ToUpper(id), id[:63], id + "0", "upload", "..", "%2e%2e", "x.jpg"} {
		s.viewer.get("/api/media/"+bad).refused(http.StatusNotFound, CodeNotFound)
		s.viewer.get("/api/media/"+bad+"/thumb").refused(http.StatusNotFound, CodeNotFound)
	}
	s.reka.changed("/api/people/"+person+"/photos/remove", map[string]any{"photo": id})
	if !s.fileIn(store.DirTrash, id) || s.fileIn(store.DirMedia, id) {
		t.Fatalf("the photo nobody has is not in the trash")
	}
	for _, v := range []string{"", "/thumb", "/avatar"} {
		s.viewer.get("/api/media/"+id+v).refused(http.StatusNotFound, CodeNotFound)
	}
	// And the small versions go with the next sweep.
	if gone, err := s.media.SweepCache(); err != nil || len(gone) != 1 || gone[0] != id {
		t.Errorf("SweepCache: %v %v", gone, err)
	}

	// Photos are for signed-in members only, through nginx only, and for
	// the application's own pages.
	other := s.reka.uploaded("/api/media/upload", mediatest.JPEG(mediatest.Quadrants(40, 40)), "image/jpeg").Photo.ID
	s.browser(uaWindows).get("/api/media/"+other).refused(http.StatusUnauthorized, CodeNotSignedIn)
	s.browser(uaWindows).get("/api/media/"+other+"/avatar").refused(http.StatusUnauthorized, CodeNotSignedIn)
	if r := s.viewer.get("/api/media/"+other, noSecret); r.status != http.StatusForbidden || r.raw != "forbidden\n" {
		t.Errorf("without the proxy secret: %d %q", r.status, r.raw)
	}
	s.viewer.get("/api/media/"+other, header("Sec-Fetch-Site", "same-site")).refused(http.StatusForbidden, CodeCrossOrigin)
	s.viewer.fetchPhoto("/api/media/" + other)
}

func itoa(n int) string { return strconv.Itoa(n) }

// Every kind of abusive upload (oversized, too many pixels, wrong type,
// polyglot, ...) through HTTP: a typed answer
// the page can turn into a plain message, nothing stored, and the server
// takes the next good photo.
func TestUploadRefusals(t *testing.T) {
	s := newSite(t, envOptions{})
	good := mediatest.JPEG(mediatest.Quadrants(64, 48))
	big := make([]byte, media.MaxUpload+1)
	copy(big, good)
	cutJPEG := good[:bytes.Index(good, []byte{0xFF, 0xDA})]
	before := s.mediaFiles()
	for _, c := range []struct {
		name        string
		target      string
		data        []byte
		contentType string
		opts        []reqOpt
		status      int
		code        string
		fields      map[string]any
	}{
		{"nothing", "", nil, "image/jpeg", nil, 400, "photo-empty", nil},
		{"HEIC from an iPhone", "", mediatest.HEIC(), "image/jpeg", nil, 415, "photo-format", map[string]any{"kind": "heif"}},
		{"GIF", "", mediatest.GIF(), "image/png", nil, 415, "photo-format", map[string]any{"kind": "gif"}},
		{"SVG", "", mediatest.SVG(), "image/png", nil, 415, "photo-format", map[string]any{"kind": "svg"}},
		{"PDF", "", []byte("%PDF-1.7\n1 0 obj\n"), "image/jpeg", nil, 415, "photo-format", map[string]any{"kind": "pdf"}},
		{"polyglot: a PNG header with a page behind it", "", mediatest.Polyglot(), "image/png", nil, 422, "photo-damaged", nil},
		{"cut off before the picture", "", cutJPEG, "image/jpeg", nil, 422, "photo-damaged", nil},
		{"announced as larger than 32 MiB", "", big, "image/jpeg", nil, 413, "photo-too-large", map[string]any{"max": float64(media.MaxUpload)}},
		{"larger than 32 MiB, length not announced", "", big, "image/jpeg", []reqOpt{func(r *http.Request) { r.ContentLength = -1 }}, 413, "photo-too-large", nil},
		{"400 megapixels", "", mediatest.Flat(20000, 20000, 3, false), "image/jpeg", nil, 422, "photo-too-many-pixels", map[string]any{"width": float64(20000), "height": float64(20000)}},
		{"progressive 60 megapixels", "", mediatest.Flat(7746, 7746, 3, true), "image/jpeg", nil, 422, "photo-too-many-pixels", nil},
		{"16-bit PNG of 64 megapixels", "", mediatest.PNGHeader(8000, 8000, 16, true), "image/png", nil, 422, "photo-too-many-pixels", nil},
		{"100-megapixel colour PNG", "", mediatest.PNGHeader(10000, 10000, 8, true), "image/png", nil, 422, "photo-too-many-pixels", nil},
		{"a turn that is not a quarter", "?rotate=45", good, "image/jpeg", nil, 400, CodeInvalidInput, map[string]any{"field": "rotate"}},
		{"two turns", "?rotate=90&rotate=180", good, "image/jpeg", nil, 400, CodeInvalidInput, map[string]any{"field": "rotate"}},
		{"a file name", "?name=nagymama.jpg", good, "image/jpeg", nil, 400, CodeInvalidInput, nil},
		{"nobody", "?person=I9999", good, "image/jpeg", nil, 404, CodeNotFound, nil},
		{"HEIC by its own type", "", mediatest.HEIC(), "image/heic", nil, 415, CodeUnsupportedMediaType, nil},
		{"a form", "", good, "multipart/form-data; boundary=x", nil, 415, CodeUnsupportedMediaType, nil},
		{"JSON", "", []byte(`{"photo":"x"}`), "application/json", nil, 415, CodeUnsupportedMediaType, nil},
		{"a type with a parameter", "", good, "image/jpeg; q=1", nil, 415, CodeUnsupportedMediaType, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s.clock.Add(time.Minute) // (the upload budget is not what answers)
			r := s.reka.upload("/api/media/upload"+c.target, c.data, c.contentType, c.opts...)
			code, fields := r.errCode()
			if r.status != c.status || code != c.code {
				t.Fatalf("%d %s, want %d %s", r.status, strings.TrimSpace(r.raw), c.status, c.code)
			}
			for k, v := range c.fields {
				if fields[k] != v {
					t.Errorf("field %s = %v, want %v (%s)", k, fields[k], v, strings.TrimSpace(r.raw))
				}
			}
		})
	}
	if after := s.mediaFiles(); strings.Join(after, " ") != strings.Join(before, " ") {
		t.Errorf("refused uploads left files: %v", after)
	}
	// What rides behind a good picture does not come out.
	withScript := append(append([]byte(nil), good...), []byte("<script>alert('SCRIPT-PAYLOAD')</script>")...)
	id := s.reka.uploaded("/api/media/upload", withScript, "image/jpeg").Photo.ID
	if got := s.viewer.fetchPhoto("/api/media/" + id).raw; strings.Contains(got, "script") || strings.Contains(got, "PAYLOAD") {
		t.Errorf("the stored photo carries the payload")
	}
	// Viewers do not upload; the server is up and takes the next one.
	s.viewer.upload("/api/media/upload", good, "image/jpeg").refused(http.StatusForbidden, CodeForbidden)
	s.reka.uploaded("/api/media/upload", mediatest.PNG(mediatest.Quadrants(30, 30)), "image/png")
	if logs := s.logs.String(); strings.Contains(logs, "nagymama") {
		t.Errorf("a file name reached the log")
	}
}

// One upload at a time per account, the per-account budget, and the
// pipeline's own queue.
func TestUploadLimits(t *testing.T) {
	s := newSite(t, envOptions{limits: auth.Limits{Upload: auth.Rate{Burst: 3, Every: time.Hour}}})
	good := mediatest.JPEG(mediatest.Quadrants(32, 32))
	// An upload of the account is in progress (the page sends one after
	// the other; a second one is refused at once, before it is read).
	s.srv.uploading.Store(s.reka.account, true)
	r := s.reka.upload("/api/media/upload", good, "image/jpeg").refused(http.StatusTooManyRequests, "photo-busy")
	if r.header.Get("Retry-After") != "5" {
		t.Errorf("Retry-After %q", r.header.Get("Retry-After"))
	}
	// Another account is not held up by it.
	s.bence.uploaded("/api/media/upload", good, "image/jpeg")
	s.srv.uploading.Delete(s.reka.account)
	s.reka.uploaded("/api/media/upload", good, "image/jpeg")
	s.reka.uploaded("/api/media/upload", good, "image/jpeg")
	// (The refused one counted too: the budget of three is used up.)
	r = s.reka.upload("/api/media/upload", good, "image/jpeg").refused(http.StatusTooManyRequests, CodeRateLimited)
	if r.header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	if !s.audited(auditEventRateLimit, auth.OutcomeRefused, auditDetailRoute, "POST /api/media/upload") {
		t.Error("the limit is not in the audit log")
	}
	s.clock.Add(time.Hour)
	s.reka.uploaded("/api/media/upload", good, "image/jpeg")

	// The pipeline's queue is full: photo-busy, 503, without reading.
	busy := photoError(&media.Error{Code: media.CodeBusy})
	if busy.Status != http.StatusServiceUnavailable || busy.Code != "photo-busy" || busy.RetryAfter != busyRetry {
		t.Errorf("queue full: %+v", busy)
	}
}

// Uploads from anywhere but the application's own page are refused before
// anything is read or stored, whoever is signed in.
func TestCrossOriginUploadsRefused(t *testing.T) {
	s := newSite(t, envOptions{})
	good := mediatest.JPEG(mediatest.Quadrants(32, 32))
	before := s.mediaFiles()
	for name, opts := range map[string][]reqOpt{
		"a sibling site":              {header("Origin", "https://evil.example.org"), header("Sec-Fetch-Site", "same-site")},
		"a sibling, old browser":      {header("Origin", "https://evil.example.org"), without("Sec-Fetch-Site")},
		"plain http":                  {header("Origin", "http://"+testHost), without("Sec-Fetch-Site")},
		"another site":                {header("Origin", "https://other.example.net"), header("Sec-Fetch-Site", "cross-site")},
		"without the request header":  {without(RequestHeader)},
		"a form post of the picture":  {without(RequestHeader), header("Content-Type", "multipart/form-data; boundary=x")},
		"a text/plain post (no CORS)": {without(RequestHeader), header("Content-Type", "text/plain")},
	} {
		r := s.reka.upload("/api/media/upload", good, "image/jpeg", opts...)
		if code, _ := r.errCode(); r.status != http.StatusForbidden || (code != CodeCrossOrigin && code != CodeRequestHeader) {
			t.Errorf("%s: %d %s", name, r.status, strings.TrimSpace(r.raw))
		}
	}
	if after := s.mediaFiles(); strings.Join(after, " ") != strings.Join(before, " ") {
		t.Errorf("a refused upload stored a file: %v", after)
	}
}

// Two people share one photo: removing it from one keeps the file; from
// the last, it goes to the trash. Main photo and order on the way.
func TestSharedPhotoMainAndOrder(t *testing.T) {
	s := newSite(t, envOptions{})
	a := s.personWithoutPhoto()
	b := s.personWithoutPhoto(a)
	first := s.reka.uploaded("/api/media/upload?person="+a, mediatest.JPEG(mediatest.Quadrants(80, 60)), "image/jpeg").Photo.ID
	second := s.reka.uploaded("/api/media/upload?person="+a, mediatest.PNG(mediatest.Quadrants(60, 80)), "image/png").Photo.ID

	vmPhoto := func(id string) string {
		for _, p := range s.viewer.viewModel().Persons {
			if p.ID == id && p.Photo != nil {
				return *p.Photo
			}
		}
		return ""
	}
	photos := func(id string) string {
		var parts []string
		for _, p := range s.viewer.person(id).Person.Photos {
			x := p.ID[:6]
			if p.Main {
				x += "*"
			}
			parts = append(parts, x)
		}
		return strings.Join(parts, " ")
	}
	if got := photos(a); got != first[:6]+"* "+second[:6] || vmPhoto(a) != first {
		t.Fatalf("after two uploads: %s, view-model %s", got, vmPhoto(a))
	}

	// The main photo moves to the front, in every answer.
	ch := s.reka.changed("/api/people/"+a+"/photos/main", map[string]any{"photo": second})
	if ch.Seq == 0 || len(ch.Changed.Persons) != 1 || *ch.Changed.Persons[0].Photo != second {
		t.Errorf("main: %+v", ch)
	}
	if got := photos(a); got != second[:6]+"* "+first[:6] || vmPhoto(a) != second {
		t.Errorf("after main: %s", got)
	}
	ch = s.reka.changed("/api/people/"+a+"/photos/order", map[string]any{"photos": []string{first, second}})
	if got := photos(a); got != first[:6]+"* "+second[:6] || vmPhoto(a) != first || *ch.Changed.Persons[0].Photo != first {
		t.Errorf("after order: %s", got)
	}
	if ch := s.reka.changed("/api/people/"+a+"/photos/order", map[string]any{"photos": []string{first, second}}); ch.Seq != 0 {
		t.Errorf("the same order again changed something: %+v", ch)
	}
	for _, bad := range []any{[]string{first}, []string{first, first}, []string{first, second, second}, []string{"x", second}, nil} {
		s.reka.post("/api/people/"+a+"/photos/order", map[string]any{"rev": s.rev(), "photos": bad}).refused(400, CodeInvalidInput)
	}

	// Shared with b.
	s.bence.changed("/api/people/"+b+"/photos", map[string]any{"photo": first})
	if vmPhoto(b) != first {
		t.Errorf("b's photo: %s", vmPhoto(b))
	}
	s.bence.post("/api/people/"+b+"/photos", map[string]any{"rev": s.rev(), "photo": first}).refused(409, CodeAlreadyLinked)
	s.reka.changed("/api/people/"+a+"/photos/remove", map[string]any{"photo": first})
	if !s.fileIn(store.DirMedia, first) || s.fileIn(store.DirTrash, first) {
		t.Fatal("a photo somebody still has left media/")
	}
	s.viewer.fetchPhoto("/api/media/" + first)
	if got := photos(a); got != second[:6]+"*" {
		t.Errorf("a after removing the main photo: %s", got)
	}
	s.bence.changed("/api/people/"+b+"/photos/remove", map[string]any{"photo": first})
	if s.fileIn(store.DirMedia, first) || !s.fileIn(store.DirTrash, first) {
		t.Fatal("a photo nobody has is not in the trash")
	}
	s.viewer.get("/api/media/"+first).refused(http.StatusNotFound, CodeNotFound)
	// A photo in the trash is unknown to the attach route as well.
	s.bence.post("/api/people/"+b+"/photos", map[string]any{"rev": s.rev(), "photo": first}).refused(404, CodeNotFound)

	// Refusals of the person routes.
	rev := s.rev()
	for _, c := range []struct {
		target string
		body   map[string]any
		status int
		code   string
	}{
		{"/api/people/" + a + "/photos", map[string]any{"rev": rev, "photo": strings.Repeat("0", 64)}, 404, CodeNotFound},
		{"/api/people/" + a + "/photos", map[string]any{"rev": rev, "photo": "../tree.ged"}, 400, CodeInvalidInput},
		{"/api/people/" + a + "/photos", map[string]any{"photo": second}, 400, CodeInvalidInput},
		{"/api/people/" + a + "/photos", map[string]any{"rev": rev - 1, "photo": second}, 409, CodeStaleRevision},
		{"/api/people/I9999/photos", map[string]any{"rev": rev, "photo": second}, 404, CodeNotFound},
		{"/api/people/" + b + "/photos/main", map[string]any{"rev": rev, "photo": second}, 409, CodeNotLinked},
		{"/api/people/" + b + "/photos/remove", map[string]any{"rev": rev, "photo": second}, 409, CodeNotLinked},
		{"/api/people/" + a + "/photos/remove", map[string]any{"rev": rev, "photo": strings.ToUpper(second)}, 400, CodeInvalidInput},
	} {
		s.reka.post(c.target, c.body).refused(c.status, c.code)
	}
	s.viewer.post("/api/people/"+a+"/photos/remove", map[string]any{"rev": rev, "photo": second}).refused(403, CodeForbidden)
	s.viewer.get("/api/people/I9999/photos").refused(404, CodeNotFound)
}

// The upload that attached a photo is the uploader's change: undo takes the
// photo off the person, byte for byte, and the file goes to the trash.
func TestUndoUploadAttach(t *testing.T) {
	s := newSite(t, envOptions{})
	person := s.personWithoutPhoto()
	treeFile := filepath.Join(s.dir, tree.TreeFile)
	before, err := os.ReadFile(treeFile)
	if err != nil {
		t.Fatal(err)
	}
	out := s.reka.uploaded("/api/media/upload?person="+person, mediatest.JPEG(mediatest.Quadrants(50, 40)), "image/jpeg")
	if d := s.reka.person(person); d.LastChange == nil || d.LastChange.Op != "add-photo" || !d.LastChange.CanUndo || d.LastChange.Seq != out.Change.Seq {
		t.Errorf("last change: %+v", d.LastChange)
	}
	// Somebody else cannot take it back.
	s.bence.post("/api/undo", map[string]any{"seq": out.Change.Seq}).refused(403, CodeNotYours)
	ch := s.reka.changed("/api/undo", map[string]any{"seq": out.Change.Seq})
	if ch.Undone != out.Change.Seq || len(ch.Changed.Persons) != 1 || ch.Changed.Persons[0].Photo != nil {
		t.Errorf("undo: %+v", ch)
	}
	after, _ := os.ReadFile(treeFile)
	if !bytes.Equal(before, after) {
		t.Errorf("tree.ged after the undo differs from before the upload")
	}
	if s.fileIn(store.DirMedia, out.Photo.ID) || !s.fileIn(store.DirTrash, out.Photo.ID) {
		t.Errorf("the photo of the undone upload is not in the trash")
	}
	s.viewer.get("/api/media/"+out.Photo.ID).refused(http.StatusNotFound, CodeNotFound)
	// The same upload again brings it back: a new change.
	again := s.reka.uploaded("/api/media/upload?person="+person, mediatest.JPEG(mediatest.Quadrants(50, 40)), "image/jpeg")
	if again.Photo.ID != out.Photo.ID || again.Change == nil || again.Change.Seq == 0 {
		t.Errorf("again: %+v", again)
	}
	s.viewer.fetchPhoto("/api/media/" + out.Photo.ID)
	// And once more: the person has it already, nothing changes.
	rev := s.rev()
	third := s.reka.uploaded("/api/media/upload?person="+person, mediatest.JPEG(mediatest.Quadrants(50, 40)), "image/jpeg")
	if third.Change == nil || third.Change.Seq != 0 || third.Change.Rev != rev || s.rev() != rev {
		t.Errorf("an upload of a photo the person has: %+v", third.Change)
	}
}

// When the photo is stored but cannot be attached (here: the tree is
// read-only for an administrator), the answer names the photo, so the page
// can attach it later without sending it again.
func TestUploadStoredButNotAttached(t *testing.T) {
	s := newSite(t, envOptions{treeGed: brokenTree})
	r := s.reka.upload("/api/media/upload?person=I1", mediatest.JPEG(mediatest.Quadrants(40, 40)), "image/jpeg")
	code, fields := r.errCode()
	id, _ := fields["photo"].(string)
	if r.status != http.StatusServiceUnavailable || code != CodeNeedsAdmin || !media.ValidID(id) {
		t.Fatalf("%d %s", r.status, strings.TrimSpace(r.raw))
	}
	// Stored and shown, waiting to be attached (or swept after its grace).
	s.viewer.fetchPhoto("/api/media/" + id)
	if !s.fileIn(store.DirMedia, id) {
		t.Error("the photo was not kept")
	}
}

// The interop check: export ZIP -> import on a fresh data folder ->
// identical canonical dump and identical photo hashes, with the real
// CheckMedia hook in the way.
func TestExportImportKeepsPhotos(t *testing.T) {
	s := newSite(t, envOptions{})
	a := s.personWithoutPhoto()
	b := s.personWithoutPhoto(a)
	p1 := s.reka.uploaded("/api/media/upload?person="+a, mediatest.PhonePhoto(mediatest.Quadrants(120, 90)), "image/jpeg").Photo.ID
	p2 := s.reka.uploaded("/api/media/upload?person="+a+"&rotate=270", mediatest.PNG(mediatest.Quadrants(90, 120)), "image/png").Photo.ID
	p3 := s.reka.uploaded("/api/media/upload?person="+b, mediatest.WebP(mediatest.TwoColours(40, 20)), "image/webp").Photo.ID
	s.reka.changed("/api/people/"+b+"/photos", map[string]any{"photo": p1})
	// An upload nobody has is not exported.
	orphan := s.reka.uploaded("/api/media/upload", mediatest.JPEG(mediatest.Quadrants(20, 20)), "image/jpeg").Photo.ID

	var zbuf bytes.Buffer
	info, err := s.tree.ExportZIP(&zbuf)
	if err != nil {
		t.Fatal(err)
	}
	// (The fixture names twelve photos it did not bring.)
	if info.Photos != 3 {
		t.Fatalf("export: %+v", info)
	}
	zr, err := zip.NewReader(bytes.NewReader(zbuf.Bytes()), int64(zbuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, orphan) {
			t.Errorf("the export carries an unattached upload")
		}
	}

	fresh := newAPIEnv(t, envOptions{})
	plan, err := fresh.tree.AnalyzeImport("cli", "export.zip", bytes.NewReader(zbuf.Bytes()), tree.ImportOptions{})
	if err != nil {
		t.Fatalf("analyse: %v", err)
	}
	if plan.Photos.InFile != 3 {
		t.Errorf("plan photos: %+v", plan.Photos)
	}
	if _, err := fresh.tree.CommitImport("cli", plan.Token); err != nil {
		t.Fatalf("import: %v", err)
	}
	dump := func(svc *tree.Service) []byte {
		var out []byte
		svc.View(func(t *tree.Tree, _ int64) { out = t.CanonicalDump() })
		return out
	}
	if !bytes.Equal(dump(s.tree), dump(fresh.tree)) {
		t.Errorf("the canonical dump differs after export and import")
	}
	hashes := func(e *apiEnv, ids ...string) map[string]string {
		out := map[string]string{}
		for _, id := range ids {
			raw, err := os.ReadFile(filepath.Join(e.dir, store.DirMedia, id+".jpg"))
			if err != nil {
				t.Errorf("%s: %v", id, err)
				continue
			}
			sum := sha256.Sum256(raw)
			out[id] = hex.EncodeToString(sum[:])
		}
		return out
	}
	ids := []string{p1, p2, p3}
	sort.Strings(ids)
	h1, h2 := hashes(s.apiEnv, ids...), hashes(fresh, ids...)
	for _, id := range ids {
		if h1[id] != id || h2[id] != id {
			t.Errorf("%s: hashes %s / %s", id, h1[id], h2[id])
		}
	}
	// The imported site serves them, to its own members.
	admin := fresh.firstAdmin()
	if got := admin.fetchPhoto("/api/media/" + p3).raw; got != s.viewer.fetchPhoto("/api/media/"+p3).raw {
		t.Error("the imported photo is served with other bytes")
	}
	admin.fetchPhoto("/api/media/" + p1 + "/avatar")

	// A photo in an export that is not one of ours is refused by the
	// pipeline's check: same name and hash, but with the phone's EXIF.
	raw := mediatest.PhonePhoto(mediatest.Quadrants(64, 64))
	sum := sha256.Sum256(raw)
	foreign := hex.EncodeToString(sum[:])
	var bad bytes.Buffer
	zw := zip.NewWriter(&bad)
	tw, _ := zw.Create(tree.TreeFile)
	ged, _, _ := s.tree.Export()
	_, _ = tw.Write(bytes.Replace(ged, []byte(p3), []byte(foreign), 1))
	pw, _ := zw.CreateHeader(&zip.FileHeader{Name: "media/" + foreign + ".jpg", Method: zip.Store})
	_, _ = io.Copy(pw, bytes.NewReader(raw))
	for _, id := range []string{p1, p2} {
		data, _ := os.ReadFile(filepath.Join(s.dir, store.DirMedia, id+".jpg"))
		pw, _ := zw.CreateHeader(&zip.FileHeader{Name: "media/" + id + ".jpg", Method: zip.Store})
		_, _ = pw.Write(data)
	}
	_ = zw.Close()
	other := newAPIEnv(t, envOptions{})
	if _, err := other.tree.AnalyzeImport("cli", "bad.zip", bytes.NewReader(bad.Bytes()), tree.ImportOptions{}); err == nil {
		t.Error("an export with a photo that carries EXIF and GPS was accepted")
	}
}

// firstRead runs fn when the handler first reads the request body, which is
// after every check made at the start of the request.
type firstRead struct {
	io.ReadCloser
	once sync.Once
	fn   func()
}

func (r *firstRead) Read(p []byte) (int, error) {
	r.once.Do(r.fn)
	return r.ReadCloser.Read(p)
}

func onFirstRead(fn func()) reqOpt {
	return func(req *http.Request) { req.Body = &firstRead{ReadCloser: req.Body, fn: fn} }
}

// Who uploads is asked again before the photo is attached: the body and the
// decoder can take minutes, and a device signed out, an account disabled or
// made a viewer meanwhile must not change the tree. The photo stays stored,
// unattached, and the answer names it like any other failed attach.
func TestUploadAskedAgainBeforeAttach(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(s *site)
		status int
		code   string
	}{
		{"account disabled", func(s *site) {
			if _, err := s.auth.SetDisabled(auth.CLI(), s.reka.account, true); err != nil {
				t.Fatal(err)
			}
		}, http.StatusUnauthorized, CodeNotSignedIn},
		{"made a viewer", func(s *site) {
			if _, err := s.auth.SetRole(auth.CLI(), s.reka.account, auth.RoleViewer); err != nil {
				t.Fatal(err)
			}
		}, http.StatusForbidden, CodeForbidden},
		{"device signed out", func(s *site) {
			if err := s.auth.SignOut(s.reka.cookie); err != nil {
				t.Fatal(err)
			}
		}, http.StatusUnauthorized, CodeNotSignedIn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSite(t, envOptions{})
			person := s.personWithoutPhoto()
			rev := s.rev()
			r := s.reka.upload("/api/media/upload?person="+person, mediatest.JPEG(mediatest.Quadrants(50, 40)), "image/jpeg",
				onFirstRead(func() { tc.change(s) }))
			code, fields := r.errCode()
			id, _ := fields["photo"].(string)
			if r.status != tc.status || code != tc.code || !media.ValidID(id) {
				t.Fatalf("%d %s", r.status, strings.TrimSpace(r.raw))
			}
			if s.rev() != rev {
				t.Errorf("the tree changed: revision %d -> %d", rev, s.rev())
			}
			if d := s.admin.person(person); len(d.Person.Photos) != 0 {
				t.Errorf("the photo was attached: %+v", d.Person.Photos)
			}
			if !s.fileIn(store.DirMedia, id) {
				t.Error("the stored photo was not kept")
			}
		})
	}
}
