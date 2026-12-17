package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/webp"
)

// Before anything is decoded, the file's headers are read to learn its
// size, its layout and what decoding it will cost in memory. The cost is
// worked out from the decoder that will run (Go's image/jpeg and image/png,
// x/image/webp, as of Go 1.27 and x/image v0.48.0): the bytes it allocates
// for the picture in the colour model it decodes into, plus what it keeps
// besides (the coefficients of a progressive JPEG, the passes of an
// interlaced PNG, the Huffman tables of a lossless WebP). A file whose cost
// exceeds the budget is refused without being decoded.

// MaxSide is the longest side, in pixels, the pipeline reads. JPEG cannot
// say more; a PNG that does is refused as too large.
const MaxSide = 65535

// info is what inspect learns about a file.
type info struct {
	kind          Kind
	width, height int
	// need is the memory, in bytes, the decoder will allocate.
	need int64
	// orientation is the EXIF orientation (1–8), 0 when none is stated.
	orientation int
	// progressive (JPEG), interlaced (PNG), lossless (WebP): for tests and
	// the log.
	variant string
	// scans is the number of scans of a JPEG (start-of-scan markers).
	scans int64
}

// inspect reads the headers of a whole file held in memory and checks it
// against the budget. Every refusal is an *Error.
func inspect(data []byte, budget int64) (info, error) {
	if len(data) == 0 {
		return info{}, refuse(CodeEmpty, KindUnknown, "")
	}
	kind := Sniff(data)
	var in info
	var err error
	switch kind {
	case KindJPEG:
		in, err = inspectJPEG(data)
	case KindPNG:
		in, err = inspectPNG(data)
	case KindWebP:
		in, err = inspectWebP(data)
	default:
		return info{}, refuse(CodeFormat, kind, "")
	}
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			e = damaged(kind, err)
		}
		e.Kind = kind
		return info{}, e
	}
	in.kind = kind
	if in.width <= 0 || in.height <= 0 {
		return info{}, &Error{Code: CodeDamaged, Kind: kind, Detail: "no size"}
	}
	if in.width > MaxSide || in.height > MaxSide || in.need > budget {
		return info{}, &Error{Code: CodeTooManyPixels, Kind: kind, Width: in.width, Height: in.height, Need: in.need, Budget: budget}
	}
	// The JPEG decoder goes over the whole picture once per scan. A file of
	// a few hundred kilobytes with thousands of nearly empty scans keeps it
	// busy for a minute without using much memory; no camera, phone or
	// editor writes more than a few dozen scans.
	if in.scans > maxScans || in.scans*int64(in.width)*int64(in.height) > maxScanPixels {
		return info{}, &Error{Code: CodeUnsupported, Kind: kind, Detail: fmt.Sprintf("%d scans of %dx%d pixels", in.scans, in.width, in.height)}
	}
	return in, nil
}

// The most scans a JPEG may have, and the most pixels all its scans may
// cover together. Encoders write 1 (baseline), 3 (one per colour) or about
// 10 (progressive; optimising encoders a few more); at the largest pictures
// the budget lets through, 4,000 million pixels is decoded in seconds.
const (
	maxScans      = 100
	maxScanPixels = 4_000_000_000
)

// ceilDiv for non-negative numbers.
func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }

// --- JPEG ------------------------------------------------------------------------

type jpegComp struct {
	id   byte
	h, v int64
}

// inspectJPEG walks the segments of the whole file the way Go's decoder
// does (extraneous bytes between segments are skipped, entropy-coded data
// runs to the next marker that is not a restart) and collects what decides
// the decoder's allocations: the frame (SOF), progressive or not, and the
// markers that make it convert the picture once more at the end (an Adobe
// APP14 segment, R/G/B component ids, a fourth component). Whatever order
// those markers come in, the estimate assumes the most expensive outcome
// they allow.
func inspectJPEG(data []byte) (info, error) {
	if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
		var ue jpeg.UnsupportedError
		if errors.As(err, &ue) {
			return info{}, &Error{Code: CodeUnsupported, Err: err}
		}
		return info{}, err
	}
	var (
		sof         []byte
		scans       int64
		progressive bool
		adobeRGB    bool // an APP14 says "transform 0" (RGB or CMYK as is)
		orientation int
		exifSeen    bool
	)
	p := 2
	for p < len(data) {
		// Skip to the next 0xFF (Go's decoder ignores extraneous bytes).
		if data[p] != 0xFF {
			p++
			continue
		}
		// Fill bytes.
		for p < len(data) && data[p] == 0xFF {
			p++
		}
		if p >= len(data) {
			break
		}
		marker := data[p]
		p++
		switch {
		case marker == 0x00, marker >= 0xD0 && marker <= 0xD7, marker == 0x01:
			continue // stuffed byte, restart, TEM: no length
		case marker == 0xD9:
			p = len(data) // EOI
			continue
		}
		if p+2 > len(data) {
			break
		}
		n := int(binary.BigEndian.Uint16(data[p:]))
		if n < 2 || p+n > len(data) {
			break
		}
		seg := data[p+2 : p+n]
		p += n
		switch {
		case marker == 0xC0 || marker == 0xC1 || marker == 0xC2:
			if sof == nil {
				sof = seg
				progressive = marker == 0xC2
			}
		case marker >= 0xC3 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC:
			return info{}, &Error{Code: CodeUnsupported, Detail: fmt.Sprintf("JPEG process SOF%d", marker-0xC0)}
		case marker == 0xE1 && !exifSeen && bytes.HasPrefix(seg, exifHeader):
			exifSeen = true
			orientation = exifOrientation(seg)
		case marker == 0xEE && len(seg) >= 12 && bytes.HasPrefix(seg, []byte("Adobe")):
			if seg[11] == 0 {
				adobeRGB = true
			}
		case marker == 0xDA:
			scans++
			// Entropy-coded data follows: skip to the next marker that is
			// neither a stuffed byte nor a restart.
			for p+1 < len(data) {
				if data[p] == 0xFF {
					m := data[p+1]
					if m != 0x00 && !(m >= 0xD0 && m <= 0xD7) && m != 0xFF {
						break
					}
					if m == 0xFF {
						p++
						continue
					}
				}
				p++
			}
		}
	}
	if sof == nil {
		return info{}, errors.New("no frame header")
	}
	if len(sof) < 6 {
		return info{}, errors.New("short frame header")
	}
	if sof[0] != 8 {
		return info{}, &Error{Code: CodeUnsupported, Detail: fmt.Sprintf("%d-bit JPEG", sof[0])}
	}
	height := int64(binary.BigEndian.Uint16(sof[1:]))
	width := int64(binary.BigEndian.Uint16(sof[3:]))
	nc := int(sof[5])
	if (nc != 1 && nc != 3 && nc != 4) || len(sof) < 6+3*nc {
		return info{}, errors.New("bad component count")
	}
	comps := make([]jpegComp, nc)
	var maxH, maxV int64 = 1, 1
	for i := range comps {
		c := sof[6+3*i:]
		comps[i] = jpegComp{id: c[0], h: int64(c[1] >> 4), v: int64(c[1] & 0x0F)}
		if nc == 1 {
			comps[i].h, comps[i].v = 1, 1
		}
		if comps[i].h < 1 || comps[i].h > 4 || comps[i].v < 1 || comps[i].v > 4 {
			return info{}, errors.New("bad sampling factors")
		}
		maxH, maxV = max(maxH, comps[i].h), max(maxV, comps[i].v)
	}
	if width == 0 || height == 0 {
		return info{}, errors.New("no size")
	}
	mxx := ceilDiv(width, 8*maxH)
	myy := ceilDiv(height, 8*maxV)
	pw, ph := 8*maxH*mxx, 8*maxV*myy // the padded picture the decoder allocates
	var need int64
	if nc == 1 {
		need = pw * ph
	} else {
		// image.NewYCbCr of the padded size, in the ratio the decoder picks;
		// the "flex" layouts are 4:4:4.
		cw, ch := pw, ph
		if comps[1].h == comps[2].h && comps[1].v == comps[2].v && maxH == comps[0].h && maxV == comps[0].v {
			switch (maxH/comps[1].h)<<4 | maxV/comps[1].v {
			case 0x12:
				ch = (ph + 1) / 2
			case 0x21:
				cw = (pw + 1) / 2
			case 0x22:
				cw, ch = (pw+1)/2, (ph+1)/2
			case 0x41:
				cw = (pw + 3) / 4
			case 0x42:
				cw, ch = (pw+3)/4, (ph+1)/2
			}
		}
		need = pw*ph + 2*cw*ch
		px := width * height
		if nc == 4 {
			need += 8*comps[3].h*mxx*8*comps[3].v*myy + 4*px // black channel, then the CMYK picture
		} else if adobeRGB || (comps[0].id == 'R' && comps[1].id == 'G' && comps[2].id == 'B') {
			need += 4 * px // converted to RGBA at the end
		}
	}
	if progressive {
		for _, c := range comps {
			need += mxx * myy * c.h * c.v * 256 // 64 int32 coefficients per block, kept for every block
		}
	}
	variant := "baseline"
	if progressive {
		variant = "progressive"
	}
	return info{width: int(width), height: int(height), need: need, orientation: orientation, variant: variant, scans: scans}, nil
}

// --- PNG -------------------------------------------------------------------------

func inspectPNG(data []byte) (info, error) {
	if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
		var ue png.UnsupportedError
		if errors.As(err, &ue) {
			return info{}, &Error{Code: CodeUnsupported, Err: err}
		}
		return info{}, err
	}
	// DecodeConfig has checked the signature and IHDR.
	ihdr := data[16:29]
	width := int64(binary.BigEndian.Uint32(ihdr[0:]))
	height := int64(binary.BigEndian.Uint32(ihdr[4:]))
	depth, ctype, interlace := int64(ihdr[8]), ihdr[9], ihdr[12]
	if width > MaxSide || height > MaxSide {
		return info{width: int(min(width, 1<<31)), height: int(min(height, 1<<31)), need: width * height}, nil
	}
	// A tRNS chunk before the first IDAT turns grey and RGB pictures into
	// NRGBA ones.
	trns := false
	p := 8
	for p+8 <= len(data) {
		n := int64(binary.BigEndian.Uint32(data[p:]))
		typ := string(data[p+4 : p+8])
		if typ == "IDAT" {
			break
		}
		if typ == "tRNS" {
			trns = true
		}
		next := int64(p) + 12 + n
		if next > int64(len(data)) {
			return info{}, errors.New("chunk runs past the end")
		}
		p = int(next)
	}
	var bpp int64 // bytes per pixel of the picture the decoder allocates
	var rawBits int64
	switch ctype {
	case 0: // grey
		rawBits = depth
		switch {
		case depth == 16 && trns:
			bpp = 8
		case depth == 16:
			bpp = 2
		case trns:
			bpp = 4
		default:
			bpp = 1
		}
	case 2: // RGB
		rawBits = 3 * depth
		bpp = 4
		if depth == 16 {
			bpp = 8
		}
	case 3: // palette
		rawBits, bpp = depth, 1
	case 4: // grey + alpha
		rawBits = 2 * depth
		bpp = 4
		if depth == 16 {
			bpp = 8
		}
	case 6: // RGBA
		rawBits = 4 * depth
		bpp = 4
		if depth == 16 {
			bpp = 8
		}
	default:
		return info{}, errors.New("bad colour type")
	}
	px := width * height
	need := bpp * px
	variant := fmt.Sprintf("colour type %d, %d-bit", ctype, depth)
	if interlace == 1 {
		// The seven passes are decoded into pictures of their own (together
		// as large as the whole) before they are merged.
		need += bpp * px
		variant += ", interlaced"
	}
	need += 2 * (ceilDiv(rawBits*width, 8) + 1) // current and previous row
	return info{width: int(width), height: int(height), need: need, variant: variant}, nil
}

// --- WebP ------------------------------------------------------------------------

// Worst case of the Huffman tables of one lossless WebP "group" (five
// trees: green with the largest colour cache, red, blue, alpha, distance;
// 8 bytes a node, 2n-1 nodes for n symbols), and the most groups
// x/image/webp accepts.
const (
	vp8lGroupBytes = 8 * ((2*(256+24+2048) - 1) + 3*(2*256-1) + (2*40 - 1))
	vp8lMaxGroups  = 2600
)

// vp8lNeed is what decoding a lossless (VP8L) picture of w×h may allocate:
// the ARGB pixels, a second copy for a colour-indexing transform, the
// transform and meta-Huffman sub-images (each at most a quarter of the
// pixels), and the Huffman groups.
func vp8lNeed(w, h int64) int64 {
	px := w * h
	groups := min(int64(vp8lMaxGroups), ceilDiv(w, 4)*ceilDiv(h, 4))
	return 11*px + groups*vp8lGroupBytes
}

func inspectWebP(data []byte) (info, error) {
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return info{}, err
	}
	w, h := int64(cfg.Width), int64(cfg.Height)
	var (
		lossy, lossless, alpha, alphaLossless, animated bool
		orientation                                     int
		exifSeen                                        bool
		lossyData                                       int64
	)
	// RIFF chunks: FourCC, little-endian size, data padded to even length.
	end := int64(len(data))
	if riff := int64(binary.LittleEndian.Uint32(data[4:8])) + 8; riff < end {
		end = riff
	}
	for p := int64(12); p+8 <= end; {
		id := string(data[p : p+4])
		n := int64(binary.LittleEndian.Uint32(data[p+4:]))
		body := p + 8
		if body+n > end {
			n = end - body // a cut-off chunk: the decoder will say so
		}
		chunk := data[body : body+n]
		switch id {
		case "VP8 ":
			lossy = true
			lossyData = max(lossyData, n) // the decoder reads the partitions into memory
		case "VP8L":
			lossless = true
		case "ALPH":
			alpha = true
			if len(chunk) > 0 && chunk[0]&0x03 == 1 {
				alphaLossless = true
			}
		case "ANIM", "ANMF":
			animated = true
		case "VP8X":
			if len(chunk) > 0 && chunk[0]&0x02 != 0 {
				animated = true
			}
		case "EXIF":
			if !exifSeen {
				exifSeen = true
				orientation = exifOrientation(chunk)
			}
		}
		p = body + n + n&1
	}
	if animated {
		return info{}, &Error{Code: CodeUnsupported, Detail: "animated WebP"}
	}
	if !lossy && !lossless {
		return info{}, errors.New("no picture")
	}
	// Which picture chunk the decoder uses depends on their order; the
	// estimate takes the dearer one.
	var need int64
	variant := "lossless"
	if lossless {
		need = vp8lNeed(w, h)
	}
	if lossy {
		mbw, mbh := ceilDiv(w, 16), ceilDiv(h, 16)
		// YCbCr 4:2:0 of whole macroblocks, filter parameters, a row of
		// macroblock state, the compressed partitions.
		n := 256*mbw*mbh + 2*64*mbw*mbh + 4*mbw*mbh + 64*mbw + lossyData
		v := "lossy"
		if alpha {
			n += w * h // the alpha plane
			v += "+alpha"
			if alphaLossless {
				n += vp8lNeed(w, h) // decoded as a lossless picture first
			}
		}
		if n > need {
			need, variant = n, v
		}
	}
	return info{width: int(w), height: int(h), need: need, orientation: orientation, variant: variant}, nil
}
