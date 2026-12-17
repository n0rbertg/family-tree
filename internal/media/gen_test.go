package media

// Test pictures, all generated here: no photographs, no downloaded files.
// Go writes baseline JPEG and non-interlaced PNG; everything else the
// pipeline must read (EXIF and other metadata segments, interlaced PNG,
// lossless and lossy WebP, very large and progressive JPEGs) is put
// together byte by byte below.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// Four quadrant colours that stay apart under JPEG compression.
var (
	cRed    = color.NRGBA{220, 30, 30, 255}
	cGreen  = color.NRGBA{30, 200, 40, 255}
	cBlue   = color.NRGBA{30, 40, 220, 255}
	cYellow = color.NRGBA{235, 225, 30, 255}
)

// quadrants is an upright test picture: red top left, green top right,
// blue bottom left, yellow bottom right.
func quadrants(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := cRed
			switch {
			case x >= w/2 && y < h/2:
				c = cGreen
			case x < w/2 && y >= h/2:
				c = cBlue
			case x >= w/2 && y >= h/2:
				c = cYellow
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// Picture transforms written out pixel by pixel, independently of orient.
func transform(m *image.NRGBA, ow, oh int, src func(x, y int) (int, int)) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			sx, sy := src(x, y)
			out.SetNRGBA(x, y, m.NRGBAAt(sx, sy))
		}
	}
	return out
}

func rotCW(m *image.NRGBA) *image.NRGBA { // turned 90° clockwise
	w, h := m.Rect.Dx(), m.Rect.Dy()
	return transform(m, h, w, func(x, y int) (int, int) { return y, h - 1 - x })
}
func rotCCW(m *image.NRGBA) *image.NRGBA {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	return transform(m, h, w, func(x, y int) (int, int) { return w - 1 - y, x })
}
func rot180(m *image.NRGBA) *image.NRGBA { return rotCW(rotCW(m)) }
func mirrorLR(m *image.NRGBA) *image.NRGBA {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	return transform(m, w, h, func(x, y int) (int, int) { return w - 1 - x, y })
}
func mirrorTB(m *image.NRGBA) *image.NRGBA {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	return transform(m, w, h, func(x, y int) (int, int) { return x, h - 1 - y })
}

// storedFor returns how a camera stores the upright picture d when it
// writes EXIF orientation o: the pixels that, shown as o says, give d.
func storedFor(d *image.NRGBA, o int) *image.NRGBA {
	switch o {
	case 2:
		return mirrorLR(d)
	case 3:
		return rot180(d)
	case 4:
		return mirrorTB(d)
	case 5: // shown = transposed stored
		return rotCCW(mirrorLR(d))
	case 6: // shown = stored turned clockwise
		return rotCCW(d)
	case 7: // shown = transversed stored
		return rotCW(mirrorLR(d))
	case 8: // shown = stored turned anticlockwise
		return rotCW(d)
	}
	return d
}

func encJPEG(t testing.TB, m image.Image, q int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encPNG(t testing.TB, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// segment is one JPEG marker segment.
func segment(marker byte, payload []byte) []byte {
	out := []byte{0xFF, marker, 0, 0}
	binary.BigEndian.PutUint16(out[2:], uint16(len(payload)+2))
	return append(out, payload...)
}

// withSegments puts segments right after the start of image.
func withSegments(j []byte, segs ...[]byte) []byte {
	out := append([]byte(nil), j[:2]...)
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, j[2:]...)
}

// tiffExif builds a TIFF/EXIF block with IFD0 holding a camera make, the
// orientation (if o > 0) and a pointer to a GPS IFD with a latitude
// reference and a planted marker text (if gps).
func tiffExif(o int, bigEndian, gps bool) []byte {
	var bo interface {
		binary.ByteOrder
		binary.AppendByteOrder
	} = binary.LittleEndian
	hdr := []byte("II*\x00")
	if bigEndian {
		bo, hdr = binary.BigEndian, []byte("MM\x00*")
	}
	type entry struct {
		tag, typ uint16
		count    uint32
		value    []byte // ≤ 4 bytes inline
		data     []byte // > 4 bytes: stored after the IFDs
	}
	short := func(v uint16) []byte { b := make([]byte, 4); bo.PutUint16(b, v); return b }
	ifd0 := []entry{{tag: 0x010F, typ: 2, count: 13, data: []byte("TesztKamera\x00\x00")}}
	if o > 0 {
		ifd0 = append(ifd0, entry{tag: tagOrientation, typ: typeShort, count: 1, value: short(uint16(o))})
	}
	var gpsIFD []entry
	if gps {
		ifd0 = append(ifd0, entry{tag: 0x8825, typ: 4, count: 1, value: make([]byte, 4)}) // filled below
		gpsIFD = []entry{
			{tag: 0x0001, typ: 2, count: 2, value: []byte("N\x00\x00\x00")},
			{tag: 0x001B, typ: 7, count: 24, data: []byte("GPSMARK-47.4979N-19.0402")},
		}
	}
	size := func(es []entry) int { return 2 + 12*len(es) + 4 }
	off0 := 8
	offGPS := off0 + size(ifd0)
	dataOff := offGPS
	if gps {
		dataOff += size(gpsIFD)
	}
	var data []byte
	write := func(es []entry) []byte {
		b := make([]byte, 2)
		bo.PutUint16(b, uint16(len(es)))
		for _, e := range es {
			eb := make([]byte, 12)
			bo.PutUint16(eb[0:], e.tag)
			bo.PutUint16(eb[2:], e.typ)
			bo.PutUint32(eb[4:], e.count)
			switch {
			case e.tag == 0x8825:
				bo.PutUint32(eb[8:], uint32(offGPS))
			case e.data != nil:
				bo.PutUint32(eb[8:], uint32(dataOff+len(data)))
				data = append(data, e.data...)
			default:
				copy(eb[8:], e.value)
			}
			b = append(b, eb...)
		}
		return append(b, 0, 0, 0, 0)
	}
	head := append([]byte(nil), hdr...)
	head = bo.AppendUint32(head, uint32(off0))
	out := append(head, write(ifd0)...)
	if gps {
		out = append(out, write(gpsIFD)...)
	}
	return append(out, data...)
}

// app1Exif is a JPEG APP1 EXIF segment.
func app1Exif(o int, bigEndian, gps bool) []byte {
	return segment(0xE1, append([]byte("Exif\x00\x00"), tiffExif(o, bigEndian, gps)...))
}

// Metadata segments of every kind the pipeline must drop.
func metadataSegments() [][]byte {
	return [][]byte{
		segment(0xE1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta>XMP-SECRET Kovács Erzsébet</x:xmpmeta>")),
		segment(0xE2, append([]byte("ICC_PROFILE\x00\x01\x01"), bytes.Repeat([]byte("ICC-SECRET"), 20)...)),
		segment(0xED, []byte("Photoshop 3.0\x008BIM\x04\x04\x00\x00\x00\x00\x00\x10IPTC-SECRET-Pest")),
		segment(0xFE, []byte("COMMENT-SECRET Nagy Réka szobája")),
	}
}

// --- PNG put together by hand ----------------------------------------------------

func pngChunk(typ string, data []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	out = append(out, typ...)
	out = append(out, data...)
	crc := crc32.ChecksumIEEE(append([]byte(typ), data...))
	return binary.BigEndian.AppendUint32(out, crc)
}

func ihdr(w, h uint32, depth, ctype, interlace byte) []byte {
	d := binary.BigEndian.AppendUint32(nil, w)
	d = binary.BigEndian.AppendUint32(d, h)
	return pngChunk("IHDR", append(d, depth, ctype, 0, 0, interlace))
}

func zlibBytes(t testing.TB, raw []byte) []byte {
	var b bytes.Buffer
	z, _ := zlib.NewWriterLevel(&b, zlib.BestSpeed)
	if _, err := z.Write(raw); err != nil {
		t.Fatal(err)
	}
	z.Close()
	return b.Bytes()
}

// pngFile assembles signature, IHDR, extra chunks, IDAT and IEND.
func pngFile(head []byte, extra [][]byte, idat []byte) []byte {
	out := append([]byte(nil), pngSignature...)
	out = append(out, head...)
	for _, c := range extra {
		out = append(out, c...)
	}
	if idat != nil {
		out = append(out, pngChunk("IDAT", idat)...)
	}
	return append(out, pngChunk("IEND", nil)...)
}

// interlacedPNG writes m as an Adam7-interlaced 8-bit RGBA PNG.
func interlacedPNG(t testing.TB, m *image.NRGBA) []byte {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	passes := []struct{ x0, y0, dx, dy int }{{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}}
	var raw []byte
	for _, p := range passes {
		for y := p.y0; y < h; y += p.dy {
			if p.x0 >= w {
				break
			}
			raw = append(raw, 0) // filter: none
			for x := p.x0; x < w; x += p.dx {
				c := m.NRGBAAt(x, y)
				raw = append(raw, c.R, c.G, c.B, c.A)
			}
		}
	}
	return pngFile(ihdr(uint32(w), uint32(h), 8, 6, 1), nil, zlibBytes(t, raw))
}

// --- WebP put together by hand ---------------------------------------------------

func riffChunk(id string, data []byte) []byte {
	out := append([]byte(id), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(out[4:], uint32(len(data)))
	out = append(out, data...)
	if len(data)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func riffWebP(chunks ...[]byte) []byte {
	var body []byte
	for _, c := range chunks {
		body = append(body, c...)
	}
	out := []byte("RIFF\x00\x00\x00\x00WEBP")
	binary.LittleEndian.PutUint32(out[4:], uint32(4+len(body)))
	return append(out, body...)
}

// vp8x is the extended header: flags (alpha 0x10, EXIF 0x08, XMP 0x04,
// ICC 0x20, animation 0x02) and the canvas size.
func vp8x(flags byte, w, h int) []byte {
	d := make([]byte, 10)
	d[0] = flags
	d[4], d[5], d[6] = byte(w-1), byte((w-1)>>8), byte((w-1)>>16)
	d[7], d[8], d[9] = byte(h-1), byte((h-1)>>8), byte((h-1)>>16)
	return riffChunk("VP8X", d)
}

// bitWriter writes VP8L's least-significant-bit-first bit stream.
type bitWriter struct {
	out   []byte
	acc   uint64
	nbits uint
}

func (b *bitWriter) put(v uint32, n uint) {
	b.acc |= uint64(v) << b.nbits
	b.nbits += n
	for b.nbits >= 8 {
		b.out = append(b.out, byte(b.acc))
		b.acc >>= 8
		b.nbits -= 8
	}
}

func (b *bitWriter) bytes() []byte {
	if b.nbits > 0 {
		b.out = append(b.out, byte(b.acc))
	}
	return b.out
}

// vp8lData encodes m losslessly with the smallest legal bit stream: no
// transforms, no colour cache, one "simple" prefix code per channel with
// at most two symbols. Each channel may therefore take at most two values
// over the whole picture (enough for quadrants of primary colours and
// on/off transparency).
func vp8lData(t testing.TB, m *image.NRGBA) []byte {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	var vals [4][]uint8 // R, G, B, A values used
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := m.NRGBAAt(x, y)
			for i, v := range []uint8{c.R, c.G, c.B, c.A} {
				found := false
				for _, u := range vals[i] {
					found = found || u == v
				}
				if !found {
					vals[i] = append(vals[i], v)
				}
			}
		}
	}
	for i := range vals {
		if len(vals[i]) > 2 {
			t.Fatalf("vp8lData: channel %d takes %d values", i, len(vals[i]))
		}
	}
	var bw bitWriter
	bw.put(0x2f, 8)
	bw.put(uint32(w-1), 14)
	bw.put(uint32(h-1), 14)
	bw.put(1, 1) // alpha is used
	bw.put(0, 3) // version
	bw.put(0, 1) // no transform
	bw.put(0, 1) // no colour cache
	bw.put(0, 1) // no meta prefix codes
	simple := func(vs []uint8) {
		bw.put(1, 1) // simple code
		bw.put(uint32(len(vs)-1), 1)
		bw.put(1, 1) // first symbol in 8 bits
		bw.put(uint32(vs[0]), 8)
		if len(vs) == 2 {
			bw.put(uint32(vs[1]), 8)
		}
	}
	// Order of the codes: green, red, blue, alpha, distance.
	simple(vals[1])
	simple(vals[0])
	simple(vals[2])
	simple(vals[3])
	simple([]uint8{0})
	code := func(i int, v uint8) {
		if len(vals[i]) == 2 {
			if v == vals[i][0] {
				bw.put(0, 1)
			} else {
				bw.put(1, 1)
			}
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := m.NRGBAAt(x, y)
			code(1, c.G)
			code(0, c.R)
			code(2, c.B)
			code(3, c.A)
		}
	}
	return bw.bytes()
}

// boolEncoder is VP8's boolean entropy coder (RFC 6386, section 7.3).
type boolEncoder struct {
	out    []byte
	rng    uint32
	bottom uint32
	bits   int
}

func newBoolEncoder() *boolEncoder { return &boolEncoder{rng: 255, bits: 24} }

func (e *boolEncoder) addOne() {
	i := len(e.out) - 1
	for i >= 0 && e.out[i] == 255 {
		e.out[i] = 0
		i--
	}
	if i >= 0 {
		e.out[i]++
	}
}

func (e *boolEncoder) put(prob uint8, bit bool) {
	split := 1 + (((e.rng - 1) * uint32(prob)) >> 8)
	if bit {
		e.bottom += split
		e.rng -= split
	} else {
		e.rng = split
	}
	for e.rng < 128 {
		e.rng <<= 1
		if e.bottom&(1<<31) != 0 {
			e.addOne()
		}
		e.bottom <<= 1
		e.bits--
		if e.bits == 0 {
			e.out = append(e.out, byte(e.bottom>>24))
			e.bottom &= (1 << 24) - 1
			e.bits = 8
		}
	}
}

func (e *boolEncoder) putUint(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		e.put(128, v&(1<<i) != 0)
	}
}

func (e *boolEncoder) flush() []byte {
	c := e.bits
	v := e.bottom
	if v&(1<<(32-c)) != 0 {
		e.addOne()
	}
	v <<= uint(c & 7)
	c >>= 3
	for c--; c >= 0; c-- {
		v <<= 8
	}
	for c = 4; c > 0; c-- {
		e.out = append(e.out, byte(v>>24))
		v <<= 8
	}
	return append(e.out, 0, 0, 0, 0)
}

// vp8Gray is a lossy VP8 key frame of w×h in which every macroblock is
// skipped and predicted from its neighbours: a uniform mid-grey picture.
func vp8Gray(w, h int) []byte {
	e := newBoolEncoder()
	e.put(128, false) // colour space
	e.put(128, false) // clamping
	e.put(128, false) // no segmentation
	e.put(128, false) // normal filter
	e.putUint(0, 6)   // filter level 0
	e.putUint(0, 3)   // sharpness
	e.put(128, false) // no loop-filter deltas
	e.putUint(0, 2)   // one token partition
	e.putUint(10, 7)  // base quantiser
	for i := 0; i < 5; i++ {
		e.put(128, false) // no quantiser deltas
	}
	e.put(128, false) // refresh entropy probabilities (ignored)
	for i := range tokenProbUpdateProb {
		for j := range tokenProbUpdateProb[i] {
			for k := range tokenProbUpdateProb[i][j] {
				for l := range tokenProbUpdateProb[i][j][k] {
					e.put(tokenProbUpdateProb[i][j][k][l], false)
				}
			}
		}
	}
	e.put(128, true) // macroblocks may be skipped
	const skipProb = 2
	e.putUint(skipProb, 8)
	mbw, mbh := (w+15)/16, (h+15)/16
	for i := 0; i < mbw*mbh; i++ {
		e.put(skipProb, true) // skipped: no residuals
		e.put(145, true)      // 16×16 prediction
		e.put(156, false)     // DC_PRED …
		e.put(163, false)
		e.put(142, false) // chroma DC_PRED
	}
	first := e.flush()
	size := len(first)
	frame := []byte{byte(size<<5) | 0x10, byte(size >> 3), byte(size >> 11), 0x9d, 0x01, 0x2a,
		byte(w), byte(w >> 8), byte(h), byte(h >> 8)}
	return append(append(frame, first...), 0, 0) // the token partition: nothing in it
}

// --- Very large JPEGs that cost nothing to make ------------------------------------

// flatJPEG writes a w×h JPEG of uniform mid grey (or neutral colour) whose
// blocks hold nothing but a zero DC difference and an end of block: with
// one-symbol Huffman tables that is two bits a block, so a 100-megapixel
// picture is about 400 kB. comps is 1 (grey) or 3 (YCbCr 4:2:0);
// progressive writes it as a DC scan and an AC scan per component.
func flatJPEG(w, h, comps int, progressive bool) []byte {
	out := []byte{0xFF, 0xD8}
	q := make([]byte, 65)
	for i := 1; i < 65; i++ {
		q[i] = 1
	}
	out = append(out, segment(0xDB, q)...)
	sof := []byte{8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), byte(comps)}
	if comps == 1 {
		sof = append(sof, 1, 0x11, 0)
	} else {
		sof = append(sof, 1, 0x22, 0, 2, 0x11, 0, 3, 0x11, 0)
	}
	marker := byte(0xC0)
	if progressive {
		marker = 0xC2
	}
	out = append(out, segment(marker, sof)...)
	// One-symbol tables: DC symbol 0 (difference 0) and AC symbol 0 (end of
	// block), each with the one-bit code "0".
	dht := func(class byte) []byte {
		d := []byte{class << 4, 1}
		d = append(d, make([]byte, 15)...)
		return segment(0xC4, append(d, 0))
	}
	out = append(out, dht(0)...)
	out = append(out, dht(1)...)
	blocksPerMCU := 1
	mcuW, mcuH := 8, 8
	if comps == 3 {
		blocksPerMCU, mcuW, mcuH = 6, 16, 16
	}
	mcus := ((w + mcuW - 1) / mcuW) * ((h + mcuH - 1) / mcuH)
	zeros := func(bits int) []byte {
		n := (bits + 7) / 8
		b := make([]byte, n)
		if r := bits % 8; r != 0 {
			b[n-1] = byte(0xFF >> r) // pad with ones, as the standard asks
		}
		return b
	}
	if !progressive {
		sos := []byte{byte(comps)}
		for c := 1; c <= comps; c++ {
			sos = append(sos, byte(c), 0x00)
		}
		sos = append(sos, 0, 63, 0)
		out = append(out, segment(0xDA, sos)...)
		out = append(out, zeros(mcus*blocksPerMCU*2)...)
		return append(out, 0xFF, 0xD9)
	}
	// DC first, all components interleaved: one bit a block.
	sos := []byte{byte(comps)}
	for c := 1; c <= comps; c++ {
		sos = append(sos, byte(c), 0x00)
	}
	sos = append(sos, 0, 0, 0)
	out = append(out, segment(0xDA, sos)...)
	out = append(out, zeros(mcus*blocksPerMCU)...)
	// AC of each component on its own: one end of band a block.
	for c := 1; c <= comps; c++ {
		bw, bh := (w+7)/8, (h+7)/8
		if comps == 3 && c > 1 {
			bw, bh = (w+15)/16, (h+15)/16
		}
		out = append(out, segment(0xDA, []byte{1, byte(c), 0x00, 1, 63, 0})...)
		out = append(out, zeros(bw*bh)...)
	}
	return append(out, 0xFF, 0xD9)
}

// jpegHeaderOnly is the start of a JPEG up to its frame header: enough for
// the budget check, nothing to decode.
func jpegHeaderOnly(w, h, comps int, progressive bool) []byte {
	j := flatJPEG(8, 8, comps, progressive)
	i := bytes.Index(j, []byte{0xFF, 0xC0})
	if progressive {
		i = bytes.Index(j, []byte{0xFF, 0xC2})
	}
	binary.BigEndian.PutUint16(j[i+5:], uint16(h))
	binary.BigEndian.PutUint16(j[i+7:], uint16(w))
	return j
}

// segmentMarkers lists the markers of a JPEG's segments in order, up to
// the end of image.
func segmentMarkers(t testing.TB, j []byte) []byte {
	t.Helper()
	if len(j) < 2 || j[0] != 0xFF || j[1] != 0xD8 {
		t.Fatalf("not a JPEG")
	}
	var ms []byte
	p := 2
	for p+1 < len(j) {
		if j[p] != 0xFF {
			p++
			continue
		}
		m := j[p+1]
		p += 2
		if m == 0x00 || (m >= 0xD0 && m <= 0xD7) || m == 0xFF {
			if m == 0xFF {
				p--
			}
			continue
		}
		ms = append(ms, m)
		if m == 0xD9 {
			break
		}
		n := int(binary.BigEndian.Uint16(j[p:]))
		p += n
	}
	return ms
}
