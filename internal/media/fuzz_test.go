package media

import (
	"bytes"
	"errors"
	"image"
	"testing"
)

// Fuzz targets for the code that reads untrusted bytes in the server
// process itself (the decoders run in the child). Each runs its seeds in
// every `go test`; a burst: make go-test PKG=./internal/media GO_TEST_FLAGS= \
// ARGS='-run ^$ -fuzz ^FuzzEXIF$ -fuzztime 30s'.

func FuzzEXIF(f *testing.F) {
	for o := 0; o <= 8; o++ {
		f.Add(tiffExif(o, false, true))
		f.Add(tiffExif(o, true, false))
	}
	f.Add([]byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00"))
	f.Add([]byte("II*\x00\xff\xff\xff\xff"))
	f.Fuzz(func(t *testing.T, b []byte) {
		o := exifOrientation(b)
		if o < 0 || o > 8 {
			t.Fatalf("orientation %d", o)
		}
		if o != exifOrientation(append([]byte("Exif\x00\x00"), b...)) && !bytes.HasPrefix(b, exifHeader) {
			t.Fatalf("the Exif prefix changes the answer")
		}
	})
}

func FuzzSniff(f *testing.F) {
	for _, s := range []string{"\xff\xd8\xff\xe0", "\x89PNG\r\n\x1a\n", "RIFF\x00\x00\x00\x00WEBPVP8L", "GIF89a",
		"\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic", "\x00\x00\x00\x14ftypavif\x00\x00\x00\x00avif", "<?xml version='1.0'?><svg/>",
		"\xef\xbb\xbf<!-- x --><svg>", "%PDF-1.7", "II*\x00", "BM" + string(make([]byte, 20)), ""} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		k := Sniff(b)
		if k == "" {
			t.Fatal("empty kind")
		}
		// Only the first 1024 bytes count.
		if len(b) > sniffLen && Sniff(b[:sniffLen]) != k {
			t.Fatalf("Sniff looked past %d bytes", sniffLen)
		}
		if k.Accepted() && k != KindJPEG && k != KindPNG && k != KindWebP {
			t.Fatalf("kind %s accepted", k)
		}
	})
}

// inspect runs in the server on every upload before any child is started:
// it must never panic, and what it accepts must be within the budget.
func FuzzInspect(f *testing.F) {
	q := quadrants(16, 12)
	f.Add(encJPEG(f, q, 80))
	f.Add(withSegments(encJPEG(f, q, 80), app1Exif(6, false, true)))
	f.Add(flatJPEG(24, 16, 3, true))
	f.Add(jpegHeaderOnly(9504, 6336, 3, true))
	f.Add(encPNG(f, q))
	f.Add(interlacedPNG(f, q))
	f.Add(pngFile(ihdr(6000, 5000, 16, 6, 0), [][]byte{pngChunk("tRNS", []byte{0, 0})}, nil))
	f.Add(riffWebP(vp8x(0x18, 16, 12), riffChunk("VP8L", vp8lData(f, primaries(16, 12))), riffChunk("EXIF", tiffExif(3, false, false))))
	f.Add(riffWebP(vp8x(0x10, 16, 12), riffChunk("ALPH", make([]byte, 1+16*12)), riffChunk("VP8 ", vp8Gray(16, 12))))
	f.Fuzz(func(t *testing.T, b []byte) {
		in, err := inspect(b, DefaultBudget)
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || e.Code == "" {
				t.Fatalf("untyped refusal %v", err)
			}
			return
		}
		if in.need > DefaultBudget || in.width < 1 || in.height < 1 || in.width > MaxSide || in.height > MaxSide || !in.kind.Accepted() {
			t.Fatalf("accepted %+v", in)
		}
		if in.orientation < 0 || in.orientation > 8 {
			t.Fatalf("orientation %d", in.orientation)
		}
	})
}

// checkNormalised runs in the server on imported photos and before every
// small version: it must never panic, and what it accepts must decode as
// a picture of the size it reported.
func FuzzCheckNormalised(f *testing.F) {
	f.Add(encJPEG(f, quadrants(16, 12), 88))
	f.Add(encJPEG(f, image.NewGray(image.Rect(0, 0, 9, 7)), 88))
	f.Add(withSegments(encJPEG(f, quadrants(16, 12), 88), segment(0xE0, []byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01\x00\x00"))))
	f.Add(withSegments(encJPEG(f, quadrants(16, 12), 88), app1Exif(1, false, false)))
	f.Add(flatJPEG(24, 16, 3, false))
	f.Fuzz(func(t *testing.T, b []byte) {
		w, h, err := checkNormalised(b)
		if err != nil {
			return
		}
		if w < 1 || h < 1 || w > PhotoSide || h > PhotoSide {
			t.Fatalf("accepted size %dx%d", w, h)
		}
		for _, m := range segmentMarkers(t, b) {
			if m >= 0xE1 && m <= 0xEF || m == 0xFE {
				t.Fatalf("accepted segment %#x", m)
			}
		}
		if len(b) > 1<<16 {
			return // keep the decode below cheap
		}
		if m, err := decodeAccepted(KindJPEG, b); err == nil {
			if mb := m.Bounds(); mb.Dx() != w || mb.Dy() != h {
				t.Fatalf("decoded %v, checked %dx%d", mb, w, h)
			}
		}
	})
}
