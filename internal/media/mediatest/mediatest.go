// Package mediatest makes test pictures for the tests of the packages that
// sit on top of internal/media (the HTTP routes, the command). Everything is
// generated here: no photographs, no downloaded files. It is imported by
// tests only; nothing in the server uses it.
//
// The pictures are small and quick to make, except Flat, which writes a
// JPEG of any size in a few hundred kilobytes (for the memory budget).
package mediatest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
)

// Four quadrant colours that stay apart under JPEG compression.
var (
	Red    = color.NRGBA{220, 30, 30, 255}
	Green  = color.NRGBA{30, 200, 40, 255}
	Blue   = color.NRGBA{30, 40, 220, 255}
	Yellow = color.NRGBA{235, 225, 30, 255}
)

// Upright is the order of Quadrants' colours: top left, top right, bottom
// left, bottom right.
var Upright = [4]color.NRGBA{Red, Green, Blue, Yellow}

// Quadrants is an upright test picture: red top left, green top right, blue
// bottom left, yellow bottom right.
func Quadrants(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := Red
			switch {
			case x >= w/2 && y < h/2:
				c = Green
			case x < w/2 && y >= h/2:
				c = Blue
			case x >= w/2 && y >= h/2:
				c = Yellow
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// TurnedLeft is m turned 90° anticlockwise: how a phone held upright stores
// a picture that it marks with EXIF orientation 6 ("turn clockwise to
// show").
func TurnedLeft(m *image.NRGBA) *image.NRGBA {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < w; y++ {
		for x := 0; x < h; x++ {
			out.SetNRGBA(x, y, m.NRGBAAt(w-1-y, x))
		}
	}
	return out
}

// JPEG encodes m as a baseline JPEG (quality 90).
func JPEG(m image.Image) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 90}); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// PNG encodes m as a PNG.
func PNG(m image.Image) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// Segment is one JPEG marker segment.
func Segment(marker byte, payload []byte) []byte {
	out := []byte{0xFF, marker, 0, 0}
	binary.BigEndian.PutUint16(out[2:], uint16(len(payload)+2))
	return append(out, payload...)
}

// WithSegments puts segments right after the start of image of a JPEG.
func WithSegments(j []byte, segs ...[]byte) []byte {
	out := append([]byte(nil), j[:2]...)
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, j[2:]...)
}

// GPSMarker is the text PhoneEXIF plants in the GPS block: if it is found
// in a stored photo, the location was not removed.
const GPSMarker = "GPSMARK-47.4979N-19.0402"

// CameraMarker is the camera make PhoneEXIF writes.
const CameraMarker = "TesztKamera"

// PhoneEXIF is an APP1 EXIF segment as a phone writes it: a camera make,
// the orientation o (1 to 8) and a GPS block with a latitude reference and
// GPSMarker.
func PhoneEXIF(o int) []byte {
	bo := binary.LittleEndian
	type entry struct {
		tag, typ uint16
		count    uint32
		value    []byte // at most 4 bytes, in the entry
		data     []byte // more, after the blocks
	}
	short := func(v uint16) []byte { b := make([]byte, 4); bo.PutUint16(b, v); return b }
	ifd0 := []entry{
		{tag: 0x010F, typ: 2, count: uint32(len(CameraMarker) + 2), data: []byte(CameraMarker + "\x00\x00")},
		{tag: 0x0112, typ: 3, count: 1, value: short(uint16(o))},
		{tag: 0x8825, typ: 4, count: 1, value: make([]byte, 4)}, // the GPS block's place, below
	}
	gps := []entry{
		{tag: 0x0001, typ: 2, count: 2, value: []byte("N\x00\x00\x00")},
		{tag: 0x001B, typ: 7, count: uint32(len(GPSMarker)), data: []byte(GPSMarker)},
	}
	size := func(es []entry) int { return 2 + 12*len(es) + 4 }
	off0 := 8
	offGPS := off0 + size(ifd0)
	dataOff := offGPS + size(gps)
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
	tiff := []byte("II*\x00")
	tiff = bo.AppendUint32(tiff, uint32(off0))
	tiff = append(tiff, write(ifd0)...)
	tiff = append(tiff, write(gps)...)
	tiff = append(tiff, data...)
	return Segment(0xE1, append([]byte("Exif\x00\x00"), tiff...))
}

// PhonePhoto is what a phone held upright sends for the upright picture m:
// the pixels turned anticlockwise, EXIF orientation 6 and a GPS position.
// Shown correctly (and stored by the pipeline) it is m again.
func PhonePhoto(m *image.NRGBA) []byte {
	return WithSegments(JPEG(TurnedLeft(m)), PhoneEXIF(6))
}

// --- PNG ---------------------------------------------------------------------------

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

func pngChunk(typ string, data []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	out = append(out, typ...)
	out = append(out, data...)
	crc := crc32.ChecksumIEEE(append([]byte(typ), data...))
	return binary.BigEndian.AppendUint32(out, crc)
}

// FlatPNG is a w×h PNG of one grey level, written row by row without ever
// holding the picture: depth is 8 or 16 bits a sample, rgb picks colour
// type 2 (RGB) over 0 (grey). A 100-megapixel one is a few hundred kB.
func FlatPNG(w, h, depth int, rgb bool) []byte {
	ctype, samples := byte(0), 1
	if rgb {
		ctype, samples = 2, 3
	}
	head := binary.BigEndian.AppendUint32(nil, uint32(w))
	head = binary.BigEndian.AppendUint32(head, uint32(h))
	head = append(head, byte(depth), ctype, 0, 0, 0)
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	row := make([]byte, 1+w*samples*depth/8)
	for i := 1; i < len(row); i++ {
		row[i] = 0x80
	}
	for y := 0; y < h; y++ {
		_, _ = zw.Write(row)
	}
	_ = zw.Close()
	out := append([]byte(nil), pngSignature...)
	out = append(out, pngChunk("IHDR", head)...)
	out = append(out, pngChunk("IDAT", z.Bytes())...)
	return append(out, pngChunk("IEND", nil)...)
}

// PNGHeader is the start of a w×h PNG (as FlatPNG describes) with an empty
// picture: enough for the memory budget, which is checked on the header
// before anything is decoded, and quick to make at any size.
func PNGHeader(w, h, depth int, rgb bool) []byte {
	ctype := byte(0)
	if rgb {
		ctype = 2
	}
	head := binary.BigEndian.AppendUint32(nil, uint32(w))
	head = binary.BigEndian.AppendUint32(head, uint32(h))
	head = append(head, byte(depth), ctype, 0, 0, 0)
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	_ = zw.Close()
	out := append([]byte(nil), pngSignature...)
	out = append(out, pngChunk("IHDR", head)...)
	out = append(out, pngChunk("IDAT", z.Bytes())...)
	return append(out, pngChunk("IEND", nil)...)
}

// --- WebP --------------------------------------------------------------------------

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

// WebP encodes m as a lossless WebP with the smallest legal bit stream: no
// transforms, no colour cache, one "simple" prefix code per channel with at
// most two symbols. Each channel may therefore take at most two values
// over the whole picture; Quadrants does not qualify, TwoColours does.
func WebP(m *image.NRGBA) []byte {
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
			panic("mediatest.WebP: a channel takes more than two values")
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
	return riffWebP(riffChunk("VP8L", bw.bytes()))
}

// TwoColours is a picture for WebP: the left half black, the right half
// white, every pixel opaque.
func TwoColours(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{0, 0, 0, 255}
			if x >= w/2 {
				c = color.NRGBA{255, 255, 255, 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// --- very large JPEGs that cost nothing to make ------------------------------------

// Flat writes a w×h JPEG of uniform mid grey (comps 1) or neutral colour
// (comps 3, 4:2:0) whose blocks hold nothing but a zero DC difference and
// an end of block: two bits a block, so a 100-megapixel picture is about
// 400 kB. progressive writes a DC scan and an AC scan per component.
func Flat(w, h, comps int, progressive bool) []byte {
	out := []byte{0xFF, 0xD8}
	q := make([]byte, 65)
	for i := 1; i < 65; i++ {
		q[i] = 1
	}
	out = append(out, Segment(0xDB, q)...)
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
	out = append(out, Segment(marker, sof)...)
	dht := func(class byte) []byte {
		d := []byte{class << 4, 1}
		d = append(d, make([]byte, 15)...)
		return Segment(0xC4, append(d, 0))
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
			b[n-1] = byte(0xFF >> r)
		}
		return b
	}
	sos := []byte{byte(comps)}
	for c := 1; c <= comps; c++ {
		sos = append(sos, byte(c), 0x00)
	}
	if !progressive {
		sos = append(sos, 0, 63, 0)
		out = append(out, Segment(0xDA, sos)...)
		out = append(out, zeros(mcus*blocksPerMCU*2)...)
		return append(out, 0xFF, 0xD9)
	}
	sos = append(sos, 0, 0, 0)
	out = append(out, Segment(0xDA, sos)...)
	out = append(out, zeros(mcus*blocksPerMCU)...)
	for c := 1; c <= comps; c++ {
		bw, bh := (w+7)/8, (h+7)/8
		if comps == 3 && c > 1 {
			bw, bh = (w+15)/16, (h+15)/16
		}
		out = append(out, Segment(0xDA, []byte{1, byte(c), 0x00, 1, 63, 0})...)
		out = append(out, zeros(bw*bh)...)
	}
	return append(out, 0xFF, 0xD9)
}

// --- files that are not photos the pipeline takes -----------------------------------

// HEIC is the start of an iPhone photo: an ISO base media "ftyp" box with
// the heic brand, and some bytes behind it.
func HEIC() []byte {
	box := []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic")
	return append(box, bytes.Repeat([]byte{0x11}, 512)...)
}

// GIF is a 1×1 GIF.
func GIF() []byte {
	return []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
}

// SVG is a picture that is a program: what must never be served as one.
func SVG() []byte {
	return []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
}

// Polyglot is a PNG header with an HTML page and a script behind it.
func Polyglot() []byte {
	head := binary.BigEndian.AppendUint32(nil, 16)
	head = binary.BigEndian.AppendUint32(head, 16)
	head = append(head, 8, 2, 0, 0, 0)
	out := append([]byte(nil), pngSignature...)
	out = append(out, pngChunk("IHDR", head)...)
	return append(out, []byte("<html><script>alert(document.cookie)</script></html>")...)
}
