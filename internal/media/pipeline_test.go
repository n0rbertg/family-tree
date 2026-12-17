package media

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
)

// Every accepted format and colour model comes out as an upright, opaque
// baseline JPEG of the right size with the right colours.
func TestEveryFormatAndColourModel(t *testing.T) {
	q := quadrants(64, 48)
	gray := image.NewGray(image.Rect(0, 0, 40, 30))
	for i := range gray.Pix {
		gray.Pix[i] = 90
	}
	gray16 := image.NewGray16(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			gray16.SetGray16(x, y, color.Gray16{Y: 0xB4B4})
		}
	}
	rgba64 := image.NewRGBA64(image.Rect(0, 0, 64, 48))
	nrgba64 := image.NewNRGBA64(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			c := q.NRGBAAt(x, y)
			c64 := color.NRGBA64{uint16(c.R) * 257, uint16(c.G) * 257, uint16(c.B) * 257, 0xFFFF}
			nrgba64.SetNRGBA64(x, y, c64)
			rgba64.Set(x, y, c64)
		}
	}
	pal := image.NewPaletted(image.Rect(0, 0, 64, 48), color.Palette{cRed, cGreen, cBlue, cYellow})
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			pal.Set(x, y, q.NRGBAAt(x, y))
		}
	}
	rgb := image.NewRGBA(image.Rect(0, 0, 64, 48)) // opaque: PNG colour type 2
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			rgb.Set(x, y, q.NRGBAAt(x, y))
		}
	}
	ycc := image.NewYCbCr(image.Rect(0, 0, 64, 48), image.YCbCrSubsampleRatio444)
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			c := q.NRGBAAt(x, y)
			yy, cb, cr := color.RGBToYCbCr(c.R, c.G, c.B)
			ycc.Y[ycc.YOffset(x, y)], ycc.Cb[ycc.COffset(x, y)], ycc.Cr[ycc.COffset(x, y)] = yy, cb, cr
		}
	}
	grayAlpha := image.NewNRGBA(image.Rect(0, 0, 40, 30)) // a grey picture with alpha: colour type 4 when grey
	for i := 0; i < len(grayAlpha.Pix); i += 4 {
		grayAlpha.Pix[i], grayAlpha.Pix[i+1], grayAlpha.Pix[i+2], grayAlpha.Pix[i+3] = 60, 60, 60, 255
	}
	mid := color.NRGBA{90, 90, 90, 255}
	light := color.NRGBA{180, 180, 180, 255}
	mid128 := color.NRGBA{128, 128, 128, 255}
	all := func(c color.NRGBA) [4]color.NRGBA { return [4]color.NRGBA{c, c, c, c} }

	cases := []struct {
		name      string
		data      []byte
		w, h      int
		want      [4]color.NRGBA
		kind      Kind
		variantIn string
	}{
		{"jpeg ycbcr 4:2:0", encJPEG(t, q, 95), 64, 48, upright, KindJPEG, "baseline"},
		{"jpeg ycbcr from 4:4:4 source", encJPEG(t, ycc, 95), 64, 48, upright, KindJPEG, "baseline"},
		{"jpeg grey", encJPEG(t, gray, 95), 40, 30, all(mid), KindJPEG, "baseline"},
		{"jpeg progressive grey", flatJPEG(40, 30, 1, true), 40, 30, all(mid128), KindJPEG, "progressive"},
		{"jpeg progressive 4:2:0", flatJPEG(48, 32, 3, true), 48, 32, all(mid128), KindJPEG, "progressive"},
		{"png rgb 8 from nrgba", encPNG(t, q), 64, 48, upright, KindPNG, "colour type 2, 8-bit"},
		{"png rgb 8", encPNG(t, rgb), 64, 48, upright, KindPNG, "colour type 2, 8-bit"},
		{"png rgb 16", encPNG(t, rgba64), 64, 48, upright, KindPNG, "colour type 2, 16-bit"},
		{"png rgba 16", encPNG(t, nrgba64), 64, 48, upright, KindPNG, "colour type 2, 16-bit"},
		{"png grey 8", encPNG(t, gray), 40, 30, all(mid), KindPNG, "colour type 0, 8-bit"},
		{"png grey 16", encPNG(t, gray16), 40, 30, all(light), KindPNG, "colour type 0, 16-bit"},
		{"png palette", encPNG(t, pal), 64, 48, upright, KindPNG, "colour type 3, 2-bit"},
		{"png interlaced rgba", interlacedPNG(t, q), 64, 48, upright, KindPNG, "colour type 6, 8-bit, interlaced"},
		{"png grey+alpha opaque", encPNG(t, grayAlpha), 40, 30, all(color.NRGBA{60, 60, 60, 255}), KindPNG, ""},
		{"webp lossless", riffWebP(riffChunk("VP8L", vp8lData(t, primaries(64, 48)))), 64, 48, primaryQuadrants, KindWebP, "lossless"},
		{"webp lossy", riffWebP(riffChunk("VP8 ", vp8Gray(40, 30))), 40, 30, all(mid128), KindWebP, "lossy"},
		{"webp extended lossy", riffWebP(vp8x(0, 40, 30), riffChunk("VP8 ", vp8Gray(40, 30))), 40, 30, all(mid128), KindWebP, "lossy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, err := inspect(tc.data, DefaultBudget)
			if err != nil {
				t.Fatalf("inspect: %v", err)
			}
			if in.kind != tc.kind || in.width != tc.w || in.height != tc.h {
				t.Errorf("inspect: %s %dx%d, want %s %dx%d", in.kind, in.width, in.height, tc.kind, tc.w, tc.h)
			}
			if tc.variantIn != "" && !strings.HasPrefix(in.variant, tc.variantIn) {
				t.Errorf("variant %q, want %q", in.variant, tc.variantIn)
			}
			m := decodeOut(t, run(t, tc.data, 0))
			if b := m.Bounds(); b.Dx() != tc.w || b.Dy() != tc.h {
				t.Errorf("output %dx%d, want %dx%d", b.Dx(), b.Dy(), tc.w, tc.h)
			}
			wantQuadrants(t, m, tc.want, tc.name)
		})
	}
}

// primaries is quadrants in colours a two-value-per-channel lossless
// WebP can hold.
func primaries(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := primaryQuadrants[0]
			switch {
			case x >= w/2 && y < h/2:
				c = primaryQuadrants[1]
			case x < w/2 && y >= h/2:
				c = primaryQuadrants[2]
			case x >= w/2 && y >= h/2:
				c = primaryQuadrants[3]
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

var primaryQuadrants = [4]color.NRGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 0, 255}}

// EXIF orientation 1–8: a camera stores the same scene eight ways; every
// one comes out upright, with the scene's width and height.
func TestEXIFOrientationAllEight(t *testing.T) {
	scene := quadrants(80, 48)
	for o := 1; o <= 8; o++ {
		for _, big := range []bool{false, true} {
			t.Run(fmt.Sprintf("jpeg/%d/bigendian=%v", o, big), func(t *testing.T) {
				data := withSegments(encJPEG(t, storedFor(scene, o), 95), app1Exif(o, big, true))
				in, err := inspect(data, DefaultBudget)
				if err != nil || in.orientation != o {
					t.Fatalf("inspect: orientation %d, %v", in.orientation, err)
				}
				m := decodeOut(t, run(t, data, 0))
				if b := m.Bounds(); b.Dx() != 80 || b.Dy() != 48 {
					t.Errorf("size %dx%d, want 80x48", b.Dx(), b.Dy())
				}
				wantQuadrants(t, m, upright, "upright")
			})
		}
		t.Run(fmt.Sprintf("webp/%d", o), func(t *testing.T) {
			stored := storedFor(primaries(80, 48), o)
			b := stored.Rect
			data := riffWebP(vp8x(0x08, b.Dx(), b.Dy()), riffChunk("VP8L", vp8lData(t, stored)), riffChunk("EXIF", tiffExif(o, o%2 == 0, false)))
			m := decodeOut(t, run(t, data, 0))
			if mb := m.Bounds(); mb.Dx() != 80 || mb.Dy() != 48 {
				t.Errorf("size %dx%d, want 80x48", mb.Dx(), mb.Dy())
			}
			wantQuadrants(t, m, primaryQuadrants, "upright")
		})
	}
}

// The user's quarter turn comes after the EXIF orientation.
func TestRotation(t *testing.T) {
	scene := quadrants(80, 48)
	for _, tc := range []struct {
		deg  int
		want *image.NRGBA
	}{{0, scene}, {90, rotCW(scene)}, {180, rot180(scene)}, {270, rotCCW(scene)}} {
		want := [4]color.NRGBA{}
		for i, c := range quadrantColours(tc.want) {
			want[i] = color.NRGBAModel.Convert(c).(color.NRGBA)
		}
		m := decodeOut(t, run(t, encJPEG(t, scene, 95), tc.deg))
		if b := m.Bounds(); b != tc.want.Rect {
			t.Errorf("%d°: size %v, want %v", tc.deg, b, tc.want.Rect)
		}
		wantQuadrants(t, m, want, fmt.Sprintf("%d°", tc.deg))

		// A phone photo stored sideways (orientation 6) and then turned by
		// the user: the turn applies to the upright picture.
		phone := withSegments(encJPEG(t, storedFor(scene, 6), 95), app1Exif(6, false, false))
		m = decodeOut(t, run(t, phone, tc.deg))
		wantQuadrants(t, m, want, fmt.Sprintf("orientation 6 + %d°", tc.deg))
	}
}

// Transparent and half-transparent pixels are put on white.
func TestTransparencyFlattenedOntoWhite(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			switch {
			case x < 32 && y < 24:
				m.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 0}) // clear: white
			case x >= 32 && y < 24:
				m.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 128}) // half black: mid grey
			case x < 32:
				m.SetNRGBA(x, y, color.NRGBA{200, 20, 20, 255})
			default:
				m.SetNRGBA(x, y, color.NRGBA{20, 20, 200, 64}) // a quarter blue
			}
		}
	}
	white := color.NRGBA{255, 255, 255, 255}
	want := [4]color.NRGBA{white, {127, 127, 127, 255}, {200, 20, 20, 255}, {196, 196, 241, 255}}
	wantQuadrants(t, decodeOut(t, run(t, encPNG(t, m), 0)), want, "png rgba")

	// 16-bit with alpha.
	m64 := image.NewNRGBA64(m.Rect)
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			c := m.NRGBAAt(x, y)
			m64.SetNRGBA64(x, y, color.NRGBA64{uint16(c.R) * 257, uint16(c.G) * 257, uint16(c.B) * 257, uint16(c.A) * 257})
		}
	}
	wantQuadrants(t, decodeOut(t, run(t, encPNG(t, m64), 0)), want, "png rgba 16")

	// A palette with transparent entries (tRNS).
	pal := image.NewPaletted(m.Rect, color.Palette{color.NRGBA{0, 0, 0, 0}, color.NRGBA{0, 0, 0, 128}, color.NRGBA{200, 20, 20, 255}, color.NRGBA{20, 20, 200, 64}})
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			pal.Set(x, y, m.NRGBAAt(x, y))
		}
	}
	wantQuadrants(t, decodeOut(t, run(t, encPNG(t, pal), 0)), want, "png palette with tRNS")

	// Grey with a transparent grey value (tRNS on colour type 0).
	gray := image.NewGray(image.Rect(0, 0, 40, 30))
	for i := range gray.Pix {
		gray.Pix[i] = 10
		if i%40 >= 20 {
			gray.Pix[i] = 77
		}
	}
	plain := encPNG(t, gray)
	iend := bytes.LastIndex(plain, []byte("IDAT")) - 4
	withTRNS := append(append(append([]byte(nil), plain[:iend]...), pngChunk("tRNS", []byte{0, 10})...), plain[iend:]...)
	got := decodeOut(t, run(t, withTRNS, 0))
	if c := got.At(5, 15); !near(c, white, 8) {
		t.Errorf("grey tRNS: transparent grey came out %v, want white", c)
	}
	if c := got.At(35, 15); !near(c, color.NRGBA{77, 77, 77, 255}, 8) {
		t.Errorf("grey tRNS: opaque grey came out %v", c)
	}

	// WebP: lossless alpha, and a lossy picture with a raw alpha plane.
	clear := image.NewNRGBA(image.Rect(0, 0, 48, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 48; x++ {
			a := uint8(255)
			if x < 24 {
				a = 0
			}
			clear.SetNRGBA(x, y, color.NRGBA{0, 0, 255, a})
		}
	}
	wb := decodeOut(t, run(t, riffWebP(vp8x(0x10, 48, 32), riffChunk("VP8L", vp8lData(t, clear))), 0))
	if !near(wb.At(10, 16), white, 8) || !near(wb.At(40, 16), color.NRGBA{0, 0, 255, 255}, 40) {
		t.Errorf("webp lossless alpha: %v %v", wb.At(10, 16), wb.At(40, 16))
	}
	alpha := make([]byte, 1+48*32)
	for i := 1; i < len(alpha); i++ {
		if (i-1)%48 >= 24 {
			alpha[i] = 255
		}
	}
	lossyAlpha := riffWebP(vp8x(0x10, 48, 32), riffChunk("ALPH", alpha), riffChunk("VP8 ", vp8Gray(48, 32)))
	if in, err := inspect(lossyAlpha, DefaultBudget); err != nil || in.variant != "lossy+alpha" {
		t.Fatalf("inspect lossy+alpha: %+v %v", in, err)
	}
	wl := decodeOut(t, run(t, lossyAlpha, 0))
	if !near(wl.At(10, 16), white, 8) || !near(wl.At(40, 16), color.NRGBA{128, 128, 128, 255}, 8) {
		t.Errorf("webp lossy alpha: %v %v", wl.At(10, 16), wl.At(40, 16))
	}
}

// Nothing of the input's metadata survives: no EXIF (with its GPS IFD),
// XMP, ICC profile, Photoshop/IPTC block or comment; the output has no
// APPn or COM segment at all.
func TestMetadataDropped(t *testing.T) {
	base := encJPEG(t, quadrants(64, 48), 92)
	segs := append([][]byte{app1Exif(1, false, true)}, metadataSegments()...)
	in := withSegments(base, segs...)
	for _, marker := range []byte{0xE1, 0xE2, 0xED, 0xFE} {
		if !bytes.Contains(segmentMarkers(t, in), []byte{marker}) {
			t.Fatalf("the test input lacks segment %#x", marker)
		}
	}
	pngIn := encPNG(t, quadrants(64, 48))
	at := bytes.Index(pngIn, []byte("IDAT")) - 4
	pngIn = append(append(append([]byte(nil), pngIn[:at]...),
		bytes.Join([][]byte{
			pngChunk("tEXt", []byte("Author\x00TEXT-SECRET Kovács Béla")),
			pngChunk("eXIf", tiffExif(1, false, true)),
			pngChunk("iTXt", []byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00XMP-SECRET")),
		}, nil)...), pngIn[at:]...)
	webpIn := riffWebP(vp8x(0x08|0x04|0x20, 64, 48), riffChunk("ICCP", []byte("ICC-SECRET")),
		riffChunk("VP8L", vp8lData(t, primaries(64, 48))), riffChunk("EXIF", tiffExif(1, false, true)), riffChunk("XMP ", []byte("XMP-SECRET")))
	for name, data := range map[string][]byte{"jpeg": in, "png": pngIn, "webp": webpIn} {
		out := run(t, data, 0)
		decodeOut(t, out)
		for _, m := range segmentMarkers(t, out) {
			if m >= 0xE0 && m <= 0xEF || m == 0xFE {
				t.Errorf("%s: output has segment %#x", name, m)
			}
		}
		for _, secret := range []string{"GPSMARK", "TesztKamera", "SECRET", "Exif", "ICC_PROFILE", "8BIM", "xmpmeta"} {
			if bytes.Contains(out, []byte(secret)) {
				t.Errorf("%s: output contains %q", name, secret)
			}
		}
	}
}

// Large pictures are scaled down to 2560 on the longer side; small ones
// keep their size. The filter averages areas: a one-pixel checkerboard
// halved becomes even grey, not black or white.
func TestScaling(t *testing.T) {
	for _, tc := range []struct{ w, h, ow, oh int }{
		{3000, 2000, 2560, 1707}, {2000, 3000, 1707, 2560}, {2560, 100, 2560, 100}, {2561, 1, 2560, 1}, {5000, 2, 2560, 1}, {300, 200, 300, 200},
	} {
		if w, h := fitWithin(tc.w, tc.h, PhotoSide); w != tc.ow || h != tc.oh {
			t.Errorf("fitWithin(%d, %d) = %dx%d, want %dx%d", tc.w, tc.h, w, h, tc.ow, tc.oh)
		}
	}
	m := image.NewGray(image.Rect(0, 0, 5120, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 5120; x++ {
			if (x+y)%2 == 0 {
				m.Pix[y*m.Stride+x] = 255
			}
		}
	}
	out := decodeOut(t, run(t, encPNG(t, m), 0))
	if b := out.Bounds(); b.Dx() != 2560 || b.Dy() != 50 {
		t.Fatalf("size %v", b)
	}
	for _, p := range []image.Point{{10, 10}, {1280, 25}, {2500, 45}} {
		if !near(out.At(p.X, p.Y), color.NRGBA{128, 128, 128, 255}, 6) {
			t.Errorf("checkerboard at %v came out %v, want even grey", p, out.At(p.X, p.Y))
		}
	}

	// Exact averages of the resampler itself: 4×2 → 2×1.
	src := image.NewGray(image.Rect(0, 0, 4, 2))
	copy(src.Pix, []byte{0, 100, 200, 40, 20, 80, 60, 20})
	got := resample(src, 2, 1)
	if got.Pix[0] != 50 || got.Pix[4] != 80 {
		t.Errorf("resample 4x2→2x1 = %d, %d, want 50, 80", got.Pix[0], got.Pix[4])
	}
	// 3 → 2: the middle pixel is shared half and half.
	src3 := image.NewGray(image.Rect(0, 0, 3, 1))
	copy(src3.Pix, []byte{0, 90, 240})
	got = resample(src3, 2, 1)
	// left: (0*1 + 90*0.5)/1.5 = 30, right: (90*0.5 + 240*1)/1.5 = 190
	if got.Pix[0] != 30 || got.Pix[4] != 190 {
		t.Errorf("resample 3→2 = %d, %d, want 30, 190", got.Pix[0], got.Pix[4])
	}
	// A sub-image keeps its own coordinates.
	sub := quadrants(64, 48).SubImage(image.Rect(32, 24, 64, 48))
	if r := resample(sub, 16, 12); !near(r.At(8, 6), cYellow, 2) {
		t.Errorf("resample of a sub-image: %v", r.At(8, 6))
	}
}

func TestOrientMatchesDefinitions(t *testing.T) {
	toRGBA := func(m *image.NRGBA) *image.RGBA {
		r := image.NewRGBA(m.Rect)
		for y := 0; y < m.Rect.Dy(); y++ {
			for x := 0; x < m.Rect.Dx(); x++ {
				r.Set(x, y, m.NRGBAAt(x, y))
			}
		}
		return r
	}
	scene := quadrants(6, 4)
	want := toRGBA(scene)
	for o := 1; o <= 8; o++ {
		// Showing the stored picture as o says gives the scene back.
		got := orient(toRGBA(storedFor(scene, o)), o)
		if got.Rect != want.Rect || !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("orientation %d: showing the stored picture does not give the scene", o)
		}
	}
	if orient(want, 1) != want || orient(want, 0) != want {
		t.Errorf("orientation 0 and 1 must not copy")
	}
	for deg, o := range map[int]int{0: 1, 90: 6, 180: 3, 270: 8} {
		if rotationOrientation(deg) != o {
			t.Errorf("rotationOrientation(%d) = %d, want %d", deg, rotationOrientation(deg), o)
		}
	}
}

func TestAvatarCrop(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		want image.Rectangle
	}{
		{600, 300, image.Rect(150, 0, 450, 300)}, // landscape: centred
		{300, 300, image.Rect(0, 0, 300, 300)},
		{300, 600, image.Rect(0, 90, 300, 390)},   // portrait: centre at 40 % of the height
		{300, 350, image.Rect(0, 0, 300, 300)},    // barely taller: clamped at the top
		{100, 1000, image.Rect(0, 350, 100, 450)}, // very tall
	} {
		if got := avatarCrop(tc.w, tc.h); got != tc.want {
			t.Errorf("avatarCrop(%d, %d) = %v, want %v", tc.w, tc.h, got, tc.want)
		}
	}
}

// The polyglot cases of the abuse list: what rides behind a valid picture
// is gone; a JPEG start with something else behind it is refused.
func TestPolyglots(t *testing.T) {
	pic := encJPEG(t, quadrants(64, 48), 90)
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	f, _ := zw.Create("payload.html")
	f.Write([]byte("<script>alert('ZIP-PAYLOAD')</script>"))
	zw.Close()
	for name, data := range map[string][]byte{
		"script appended": append(append([]byte(nil), pic...), []byte("<script>alert('SCRIPT-PAYLOAD')</script>")...),
		"zip appended":    append(append([]byte(nil), pic...), zbuf.Bytes()...),
		"html in comment": withSegments(pic, segment(0xFE, []byte("<html><script>alert('COM-PAYLOAD')</script></html>"))),
	} {
		out := run(t, data, 0)
		decodeOut(t, out) // checkNormalised: nothing after the end marker
		for _, s := range []string{"script", "PAYLOAD", "PK\x03\x04", "html"} {
			if bytes.Contains(bytes.ToLower(out), bytes.ToLower([]byte(s))) {
				t.Errorf("%s: output contains %q", name, s)
			}
		}
	}
	html := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0},
		[]byte("<html><body><script>alert(1)</script></body></html>")...)
	if _, err := normalise(html, params{side: PhotoSide, quality: 88, budget: DefaultBudget}); CodeOf(err) != CodeDamaged {
		t.Errorf("JPEG start with an HTML body: %v, want %s", err, CodeDamaged)
	}
}
