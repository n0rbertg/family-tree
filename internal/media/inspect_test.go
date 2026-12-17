package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestSniff(t *testing.T) {
	ftyp := func(major string, compat ...string) []byte {
		b := []byte("\x00\x00\x00\x00ftyp" + major + "\x00\x00\x00\x00")
		for _, c := range compat {
			b = append(b, c...)
		}
		binary.BigEndian.PutUint32(b, uint32(len(b)))
		return append(b, "\x00\x00\x00\x08meta"...)
	}
	for _, tc := range []struct {
		name string
		in   []byte
		want Kind
	}{
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10}, KindJPEG},
		{"png", append(append([]byte(nil), pngSignature...), 0, 0, 0, 13), KindPNG},
		{"webp", []byte("RIFF\x10\x00\x00\x00WEBPVP8 "), KindWebP},
		{"riff but wave", []byte("RIFF\x10\x00\x00\x00WAVEfmt "), KindUnknown},
		{"heic", ftyp("heic", "mif1", "heic"), KindHEIF},
		{"heif mif1", ftyp("mif1", "heic"), KindHEIF},
		{"heic from an iPhone", ftyp("heic", "mif1", "MiHE", "miaf", "MiHB", "heic"), KindHEIF},
		{"avif", ftyp("avif", "mif1", "avif"), KindAVIF},
		{"mp4 is not a photo", ftyp("isom", "iso2", "mp41"), KindUnknown},
		{"gif89a", []byte("GIF89a\x01\x00\x01\x00"), KindGIF},
		{"gif87a", []byte("GIF87a\x01\x00\x01\x00"), KindGIF},
		{"tiff little", []byte("II*\x00\x08\x00\x00\x00"), KindTIFF},
		{"tiff big", []byte("MM\x00*\x00\x00\x00\x08"), KindTIFF},
		{"bigtiff", []byte("II+\x00\x08\x00\x00\x00"), KindTIFF},
		{"bmp", []byte("BM\x36\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00"), KindBMP},
		{"pdf", []byte("%PDF-1.7\n%\xe2\xe3"), KindPDF},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), KindSVG},
		{"svg with xml prolog and BOM", []byte("\xEF\xBB\xBF  \n<?xml version=\"1.0\"?><svg/>"), KindSVG},
		{"svg doctype", []byte(`<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" ""><svg/>`), KindSVG},
		{"svg after comment", []byte("<!-- Kovács --><SVG></SVG>"), KindSVG},
		{"html", []byte("<!doctype html><html><body>"), KindUnknown},
		{"text", []byte("Kedves Mária!"), KindUnknown},
		{"zip", []byte("PK\x03\x04\x14\x00"), KindUnknown},
		{"empty", nil, KindUnknown},
		{"one byte", []byte{0xFF}, KindUnknown},
		{"jpeg too short", []byte{0xFF, 0xD8}, KindUnknown},
	} {
		if got := Sniff(tc.in); got != tc.want {
			t.Errorf("%s: Sniff = %s, want %s", tc.name, got, tc.want)
		}
	}
	for _, k := range []Kind{KindJPEG, KindPNG, KindWebP} {
		if !k.Accepted() {
			t.Errorf("%s not accepted", k)
		}
	}
	for _, k := range []Kind{KindHEIF, KindAVIF, KindGIF, KindTIFF, KindBMP, KindSVG, KindPDF, KindUnknown} {
		if k.Accepted() {
			t.Errorf("%s accepted", k)
		}
	}
}

func TestEXIFReader(t *testing.T) {
	for o := 1; o <= 8; o++ {
		for _, big := range []bool{false, true} {
			if got := exifOrientation(tiffExif(o, big, true)); got != o {
				t.Errorf("orientation %d (big endian %v): got %d", o, big, got)
			}
			if got := exifOrientation(append([]byte("Exif\x00\x00"), tiffExif(o, big, false)...)); got != o {
				t.Errorf("with Exif header, orientation %d: got %d", o, got)
			}
		}
	}
	good := tiffExif(6, false, false)
	for name, b := range map[string][]byte{
		"none stated":        tiffExif(0, false, true),
		"empty":              nil,
		"short":              good[:7],
		"bad byte order":     append([]byte("XX*\x00"), good[4:]...),
		"IFD past the end":   append(append([]byte(nil), good[:4]...), 0xFF, 0xFF, 0, 0),
		"IFD inside header":  append(append([]byte(nil), good[:4]...), 2, 0, 0, 0),
		"entries cut off":    good[:8+2+12],
		"value 0":            tiffExif(6, false, false)[:0],
		"huge entry count":   append(append([]byte(nil), good[:8]...), 0xFF, 0xFF),
		"orientation 9":      bytes.Replace(append([]byte(nil), good...), []byte{0x12, 0x01, 3, 0, 1, 0, 0, 0, 6, 0}, []byte{0x12, 0x01, 3, 0, 1, 0, 0, 0, 9, 0}, 1),
		"orientation long":   bytes.Replace(append([]byte(nil), good...), []byte{0x12, 0x01, 3, 0}, []byte{0x12, 0x01, 4, 0}, 1),
		"orientation count2": bytes.Replace(append([]byte(nil), good...), []byte{0x12, 0x01, 3, 0, 1, 0}, []byte{0x12, 0x01, 3, 0, 2, 0}, 1),
	} {
		if got := exifOrientation(b); got != 0 {
			t.Errorf("%s: got %d, want 0", name, got)
		}
	}
	// The first IFD entry here is the camera make; with the entry count cut
	// to one, the orientation is not seen.
	one := append([]byte(nil), good...)
	binary.LittleEndian.PutUint16(one[8:], 1)
	if got := exifOrientation(one); got != 0 {
		t.Errorf("orientation beyond the entry count was read: %d", got)
	}
}

// What decoding will cost, per format and colour model, and the refusals
// of the abuse list that need no decoding at all.
func TestBudget(t *testing.T) {
	mp := func(n int) int64 { return int64(n) }
	for _, tc := range []struct {
		name     string
		data     []byte
		wantNeed int64 // 0: not checked
		refused  bool
	}{
		// JPEG: 4:2:0 baseline is 1.5 bytes a pixel (whole 16×16 blocks).
		{"jpeg 60 MP baseline 4:2:0", jpegHeaderOnly(9504, 6336, 3, false), mp(9504*6336 + 2*4752*3168), false},
		{"jpeg 100 MP baseline grey", jpegHeaderOnly(10000, 10000, 1, false), mp(10000 * 10000), false},
		{"jpeg 130 MP baseline 4:2:0", jpegHeaderOnly(11392, 11392, 3, false), mp(11392*11392 + 2*5696*5696), false},
		// A progressive JPEG keeps 64 int32 coefficients a block: 4 bytes a
		// sample more. 60 MP progressive is refused although the same
		// baseline picture is not.
		{"jpeg 60 MP progressive 4:2:0", jpegHeaderOnly(9504, 6336, 3, true), mp(9504*6336+2*4752*3168) + mp(9504*6336*4+2*4752*3168*4), true},
		{"jpeg 40 MP progressive grey", jpegHeaderOnly(6400, 6400, 1, true), mp(6400 * 6400 * 5), false},
		{"jpeg 45 MP progressive grey", jpegHeaderOnly(6720, 6720, 1, true), 0, true},
		{"jpeg 65535 square", jpegHeaderOnly(65535, 65535, 1, false), 0, true},
		// PNG: 16-bit costs twice an 8-bit picture of the same size.
		{"png 30 MP rgba 8", pngFile(ihdr(6000, 5000, 8, 6, 0), nil, nil), mp(6000*5000*4 + 2*(6000*4+1)), false},
		{"png 30 MP rgba 16", pngFile(ihdr(6000, 5000, 16, 6, 0), nil, nil), 0, true},
		{"png 30 MP rgb 16", pngFile(ihdr(6000, 5000, 16, 2, 0), nil, nil), 0, true},
		{"png 50 MP grey 8", pngFile(ihdr(10000, 5000, 8, 0, 0), nil, nil), mp(10000*5000 + 2*10001), false},
		{"png 53 MP grey 8", pngFile(ihdr(10000, 5300, 8, 0, 0), nil, nil), mp(10000*5300 + 2*10001), false},
		{"png 53 MP grey 8 with tRNS", pngFile(ihdr(10000, 5300, 8, 0, 0), [][]byte{pngChunk("tRNS", []byte{0, 0})}, nil), 0, true},
		{"png 50 MP grey 16", pngFile(ihdr(10000, 5000, 16, 0, 0), nil, nil), mp(10000*5000*2 + 2*20001), false},
		{"png 50 MP rgba interlaced", pngFile(ihdr(10000, 5000, 8, 6, 1), nil, nil), 0, true},
		{"png 20 MP rgba interlaced", pngFile(ihdr(5000, 4000, 8, 6, 1), nil, nil), mp(2*5000*4000*4 + 2*20001), false},
		{"png 100 MP palette", pngFile(ihdr(10000, 10000, 8, 3, 0), [][]byte{pngChunk("PLTE", []byte{0, 0, 0})}, []byte{}), mp(100000000 + 2*10001), false},
		{"png wider than 65535", pngFile(ihdr(70000, 1, 8, 0, 0), nil, nil), 0, true},
		{"png 400 MP bomb header", pngFile(ihdr(20000, 20000, 1, 0, 0), nil, nil), 0, true},
		// WebP: lossy 4:2:0, lossless 4 bytes a pixel and more.
		{"webp lossy 16383 square", riffWebP(riffChunk("VP8 ", vp8Gray(16383, 16383)[:10])), 0, true},
		{"webp lossy 12 MP", riffWebP(riffChunk("VP8 ", vp8Gray(4000, 3000)[:10])), 0, false},
		{"webp lossless 16 MP", riffWebP(riffChunk("VP8L", vp8lHeader(4000, 4000))), 0, true},
		// The Huffman tables of a lossless WebP can take 130 MB whatever its
		// size, so a lossless picture is limited to about 7 MP.
		{"webp lossless 12 MP", riffWebP(riffChunk("VP8L", vp8lHeader(4000, 3000))), 0, true},
		{"webp lossless 6.9 MP", riffWebP(riffChunk("VP8L", vp8lHeader(3000, 2300))), mp(11*3000*2300 + vp8lMaxGroups*vp8lGroupBytes), false},
		{"webp lossless tiny", riffWebP(riffChunk("VP8L", vp8lHeader(8, 8))), mp(11*64 + 4*vp8lGroupBytes), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, err := inspect(tc.data, DefaultBudget)
			if tc.refused {
				if !errors.Is(err, ErrTooManyPixels) {
					t.Fatalf("got %+v, %v; want refused as too many pixels", in, err)
				}
				var e *Error
				errors.As(err, &e)
				if e.Width == 0 || e.Height == 0 {
					t.Errorf("refusal without the size: %v", e)
				}
				return
			}
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if tc.wantNeed != 0 && in.need != tc.wantNeed {
				t.Errorf("need %d, want %d", in.need, tc.wantNeed)
			}
			if in.need > DefaultBudget {
				t.Errorf("need %d over the budget but accepted", in.need)
			}
		})
	}
}

// vp8lHeader is the five-byte start of a lossless WebP.
func vp8lHeader(w, h int) []byte {
	var bw bitWriter
	bw.put(0x2f, 8)
	bw.put(uint32(w-1), 14)
	bw.put(uint32(h-1), 14)
	bw.put(0, 1)
	bw.put(0, 3)
	return bw.bytes()
}

// The format refusals of the abuse list name what the file is.
func TestRefusedKinds(t *testing.T) {
	pic := encJPEG(t, quadrants(64, 48), 90)
	gif := []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
	for _, tc := range []struct {
		name string
		data []byte
		code Code
		kind Kind
	}{
		{"zero bytes", nil, CodeEmpty, KindUnknown},
		{"heic", []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic\x00\x00\x00\x08meta"), CodeFormat, KindHEIF},
		{"avif", []byte("\x00\x00\x00\x18ftypavif\x00\x00\x00\x00mif1avif"), CodeFormat, KindAVIF},
		{"svg", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), CodeFormat, KindSVG},
		{"gif", gif, CodeFormat, KindGIF},
		{"tiff", []byte("II*\x00\x08\x00\x00\x00\x00\x00"), CodeFormat, KindTIFF},
		{"bmp", append([]byte("BM"), make([]byte, 60)...), CodeFormat, KindBMP},
		{"pdf", []byte("%PDF-1.4\n1 0 obj"), CodeFormat, KindPDF},
		{"text", []byte("Kovács János, 1952"), CodeFormat, KindUnknown},
		{"truncated jpeg header", pic[:20], CodeDamaged, KindJPEG},
		{"truncated png header", encPNG(t, quadrants(8, 8))[:20], CodeDamaged, KindPNG},
		{"truncated webp header", riffWebP(riffChunk("VP8L", vp8lHeader(8, 8)))[:18], CodeDamaged, KindWebP},
		{"12-bit jpeg", func() []byte {
			j := append([]byte(nil), pic...)
			j[bytes.Index(j, []byte{0xFF, 0xC0})+4] = 12
			return j
		}(), CodeUnsupported, KindJPEG},
		{"lossless jpeg", bytes.Replace(append([]byte(nil), pic...), []byte{0xFF, 0xC0}, []byte{0xFF, 0xC3}, 1), CodeUnsupported, KindJPEG},
		{"animated webp", riffWebP(vp8x(0x02, 8, 8), riffChunk("ANIM", make([]byte, 6)), riffChunk("ANMF", make([]byte, 16))), CodeUnsupported, KindWebP},
		{"animated webp with a frame first", riffWebP(vp8x(0x02, 8, 8), riffChunk("VP8L", vp8lHeader(8, 8))), CodeUnsupported, KindWebP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := inspect(tc.data, DefaultBudget)
			var e *Error
			if !errors.As(err, &e) || e.Code != tc.code || e.Kind != tc.kind {
				t.Fatalf("got %v, want %s (%s)", err, tc.code, tc.kind)
			}
		})
	}
}

// Truncated and damaged files of the accepted kinds pass the header check
// and fail in the decoder, as damaged.
func TestTruncatedAndBombs(t *testing.T) {
	pic := encJPEG(t, quadrants(256, 192), 90)
	pngPic := encPNG(t, quadrants(256, 192))
	webpPic := riffWebP(riffChunk("VP8L", vp8lData(t, primaries(256, 192))))
	for name, data := range map[string][]byte{
		"jpeg half":         pic[:len(pic)/2],
		"jpeg without end":  pic[:len(pic)-2],
		"png half":          pngPic[:len(pngPic)/2],
		"png without IEND":  pngPic[:len(pngPic)-12],
		"webp half":         webpPic[:len(webpPic)/2],
		"progressive half":  func() []byte { j := flatJPEG(256, 192, 3, true); return j[:len(j)*2/3] }(),
		"jpeg garbage scan": append(append([]byte(nil), pic[:bytes.Index(pic, []byte{0xFF, 0xDA})+14]...), bytes.Repeat([]byte{0xFF, 0x13}, 50)...),
	} {
		_, err := normalise(data, params{side: PhotoSide, quality: 88, budget: DefaultBudget})
		if CodeOf(err) != CodeDamaged {
			// Go's JPEG decoder fills a picture cut off inside its scan
			// with grey and gives no error; such a photo is stored as
			// what could be read. Everything else must be refused.
			if name == "jpeg without end" && err == nil {
				continue
			}
			t.Errorf("%s: %v, want %s", name, err, CodeDamaged)
		}
	}

	// A decompression bomb: a 400-megapixel picture (1-bit grey, so the
	// compressed stream is small) is refused from its header.
	raw := make([]byte, 20000*(20000/8+1))
	bomb := pngFile(ihdr(20000, 20000, 1, 0, 0), nil, zlibBytes(t, raw))
	if len(bomb) > 1<<20 {
		t.Fatalf("the bomb is not small: %d bytes", len(bomb))
	}
	if _, err := inspect(bomb, DefaultBudget); !errors.Is(err, ErrTooManyPixels) {
		t.Errorf("400 MP PNG bomb: %v", err)
	}
	// A small picture whose compressed stream unpacks to far more than the
	// picture needs: the decoder stops at what it needs and refuses.
	excess := pngFile(ihdr(100, 100, 8, 0, 0), nil, zlibBytes(t, make([]byte, 16<<20)))
	start := len(excess)
	_, err := normalise(excess, params{side: PhotoSide, quality: 88, budget: DefaultBudget})
	if CodeOf(err) != CodeDamaged {
		t.Errorf("PNG with 16 MiB behind a 100x100 picture: %v (%d bytes)", err, start)
	}
}

// Over the upload limit is refused while reading, without reading on.
func TestReadAtMost(t *testing.T) {
	r := &countingReader{}
	_, err := readAtMost(r, 1<<20)
	if CodeOf(err) != CodeTooLarge {
		t.Fatalf("got %v", err)
	}
	if r.n > 1<<20+256<<10 {
		t.Errorf("read %d bytes for a 1 MiB limit", r.n)
	}
	got, err := readAtMost(bytes.NewReader(make([]byte, 1<<20)), 1<<20)
	if err != nil || len(got) != 1<<20 || cap(got) != 1<<20 {
		t.Errorf("exactly the limit: %d bytes (cap %d), %v", len(got), cap(got), err)
	}
}

type countingReader struct{ n int64 }

func (c *countingReader) Read(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// progScans is a progressive grey JPEG of w×h pixels with a DC scan and
// then the same nearly empty AC scan n times over: cheap to send, and the
// decoder goes over every block of the picture once per scan.
func progScans(w, h, n int) []byte {
	out := []byte{0xFF, 0xD8}
	q := make([]byte, 65)
	for i := 1; i < 65; i++ {
		q[i] = 1
	}
	out = append(out, segment(0xDB, q)...)
	out = append(out, segment(0xC2, []byte{8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), 1, 1, 0x11, 0})...)
	dc := append([]byte{0x00, 1}, make([]byte, 15)...)
	out = append(out, segment(0xC4, append(dc, 0))...)
	ac := append([]byte{0x10, 1, 1}, make([]byte, 14)...)
	out = append(out, segment(0xC4, append(ac, 0x00, 0xE0))...)
	blocks := ((w + 7) / 8) * ((h + 7) / 8)
	out = append(out, segment(0xDA, []byte{1, 1, 0x00, 0, 0, 0})...)
	dcb := make([]byte, (blocks+7)/8)
	if r := blocks % 8; r != 0 {
		dcb[len(dcb)-1] = byte(0xFF >> r)
	}
	out = append(out, dcb...)
	var one []byte
	one = append(one, segment(0xDA, []byte{1, 1, 0x00, 1, 63, 0})...)
	for i := 0; i < (blocks+32765)/32766; i++ {
		one = append(one, 0xBF, 0xFE) // one end-of-band run over 32,766 blocks
	}
	for i := 0; i < n; i++ {
		out = append(out, one...)
	}
	return append(out, 0xFF, 0xD9)
}

// A JPEG with more scans than any encoder writes is refused before it is
// decoded: thousands of empty scans kept the decode child busy for its whole
// time limit with a file of a few hundred kilobytes.
func TestTooManyScans(t *testing.T) {
	for _, c := range []struct {
		w, h, scans int
		ok          bool
	}{
		{640, 480, 10, true},
		{640, 480, maxScans - 1, true}, // with the DC scan: maxScans
		{640, 480, maxScans, false},
		{6400, 6400, 3000, false},
		{6400, 6400, 98, false}, // 99 scans of 41 million pixels: within the budget
	} {
		_, err := inspect(progScans(c.w, c.h, c.scans), DefaultBudget)
		if c.ok && err != nil {
			t.Errorf("%dx%d with %d scans: %v", c.w, c.h, c.scans+1, err)
		}
		if !c.ok && !errors.Is(err, ErrUnsupported) {
			t.Errorf("%dx%d with %d scans: %v, want photo-unsupported", c.w, c.h, c.scans+1, err)
		}
	}
}

// The decode child asks the kernel to pick it, not the server, should the
// container run out of memory.
func TestChildPrefersTheOOMKiller(t *testing.T) {
	if _, err := os.Stat("/proc/self/oom_score_adj"); err != nil {
		t.Skip("no /proc/self/oom_score_adj here")
	}
	cmd := exec.Command(os.Args[0], "decode")
	cmd.Env = append(os.Environ(), "FT_MEDIA_TEST_CHILD=1", "FT_MEDIA_TEST_OOM=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "oom_score_adj 1000") {
		t.Errorf("child: %v, %q; want oom_score_adj 1000", err, out)
	}
}
