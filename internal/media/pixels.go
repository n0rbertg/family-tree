package media

import (
	"image"
	"image/color"
)

// rowFunc writes row y (absolute coordinate) of a picture as opaque RGB,
// three bytes a pixel, into out: transparency is flattened onto white on
// the way. Rows are produced one at a time so that no second full-size copy
// of a large picture is ever made.
type rowFunc func(y int, out []byte)

// flat8 puts a straight (non-premultiplied) colour with alpha a onto white.
func flat8(c, a uint32) byte { return byte((c*a + 255*(255-a) + 127) / 255) }

// flat16 does the same for 16-bit straight colour and alpha.
func flat16(c, a uint32) byte {
	return byte(((uint64(c)*uint64(a) + 65535*uint64(65535-a) + 32767) / 65535) >> 8)
}

// rowsOf returns the row converter for a decoded picture. The decoders in
// use produce the concrete types below; anything else goes through At.
func rowsOf(src image.Image) rowFunc {
	b := src.Bounds()
	w := b.Dx()
	switch m := src.(type) {
	case *image.YCbCr:
		return func(y int, out []byte) {
			yi := m.YOffset(b.Min.X, y)
			for x := 0; x < w; x++ {
				ci := m.COffset(b.Min.X+x, y)
				r, g, bb := color.YCbCrToRGB(m.Y[yi+x], m.Cb[ci], m.Cr[ci])
				out[3*x], out[3*x+1], out[3*x+2] = r, g, bb
			}
		}
	case *image.NYCbCrA:
		return func(y int, out []byte) {
			yi := m.YOffset(b.Min.X, y)
			ai := m.AOffset(b.Min.X, y)
			for x := 0; x < w; x++ {
				ci := m.COffset(b.Min.X+x, y)
				r, g, bb := color.YCbCrToRGB(m.Y[yi+x], m.Cb[ci], m.Cr[ci])
				a := uint32(m.A[ai+x])
				out[3*x], out[3*x+1], out[3*x+2] = flat8(uint32(r), a), flat8(uint32(g), a), flat8(uint32(bb), a)
			}
		}
	case *image.Gray:
		return func(y int, out []byte) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < w; x++ {
				v := row[x]
				out[3*x], out[3*x+1], out[3*x+2] = v, v, v
			}
		}
	case *image.Gray16:
		return func(y int, out []byte) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < w; x++ {
				v := row[2*x] // high byte
				out[3*x], out[3*x+1], out[3*x+2] = v, v, v
			}
		}
	case *image.RGBA: // premultiplied
		return func(y int, out []byte) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < w; x++ {
				p := row[4*x : 4*x+4]
				white := 255 - p[3]
				out[3*x], out[3*x+1], out[3*x+2] = sat8(int(p[0])+int(white)), sat8(int(p[1])+int(white)), sat8(int(p[2])+int(white))
			}
		}
	case *image.NRGBA:
		return func(y int, out []byte) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < w; x++ {
				p := row[4*x : 4*x+4]
				a := uint32(p[3])
				if a == 255 {
					out[3*x], out[3*x+1], out[3*x+2] = p[0], p[1], p[2]
					continue
				}
				out[3*x], out[3*x+1], out[3*x+2] = flat8(uint32(p[0]), a), flat8(uint32(p[1]), a), flat8(uint32(p[2]), a)
			}
		}
	case *image.NRGBA64:
		return func(y int, out []byte) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < w; x++ {
				p := row[8*x : 8*x+8]
				a := uint32(p[6])<<8 | uint32(p[7])
				for c := 0; c < 3; c++ {
					out[3*x+c] = flat16(uint32(p[2*c])<<8|uint32(p[2*c+1]), a)
				}
			}
		}
	case *image.RGBA64: // premultiplied
		return func(y int, out []byte) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < w; x++ {
				p := row[8*x : 8*x+8]
				white := 65535 - (int(p[6])<<8 | int(p[7]))
				for c := 0; c < 3; c++ {
					v := int(p[2*c])<<8 | int(p[2*c+1]) + white
					out[3*x+c] = byte(min(v, 65535) >> 8)
				}
			}
		}
	case *image.CMYK:
		return func(y int, out []byte) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < w; x++ {
				p := row[4*x : 4*x+4]
				r, g, bb := color.CMYKToRGB(p[0], p[1], p[2], p[3])
				out[3*x], out[3*x+1], out[3*x+2] = r, g, bb
			}
		}
	case *image.Paletted:
		// The palette flattened once.
		var lut [256][3]byte
		for i, c := range m.Palette {
			if i >= 256 {
				break
			}
			r, g, bb, a := c.RGBA()
			white := 65535 - a
			lut[i] = [3]byte{byte((r + white) >> 8), byte((g + white) >> 8), byte((bb + white) >> 8)}
		}
		return func(y int, out []byte) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < w; x++ {
				v := lut[row[x]] // an index past the palette reads as black, like At does
				out[3*x], out[3*x+1], out[3*x+2] = v[0], v[1], v[2]
			}
		}
	default:
		return func(y int, out []byte) {
			for x := 0; x < w; x++ {
				r, g, bb, a := src.At(b.Min.X+x, y).RGBA() // premultiplied, 16-bit
				white := 65535 - a
				out[3*x], out[3*x+1], out[3*x+2] = byte((r+white)>>8), byte((g+white)>>8), byte((bb+white)>>8)
			}
		}
	}
}

func sat8(v int) byte {
	if v > 255 {
		return 255
	}
	return byte(v)
}

// fitWithin returns the size of a w×h picture scaled down (never up) so
// that its longer side is at most side, keeping the aspect ratio; a side
// never becomes 0.
func fitWithin(w, h, side int) (int, int) {
	if w <= side && h <= side {
		return w, h
	}
	if w >= h {
		nh := int((int64(h)*int64(side) + int64(w)/2) / int64(w))
		return side, max(nh, 1)
	}
	nw := int((int64(w)*int64(side) + int64(h)/2) / int64(h))
	return max(nw, 1), side
}

// resample makes an opaque RGBA picture of dw×dh from src (dw ≤ width,
// dh ≤ height: this only scales down) by area averaging: every output
// pixel is the mean of the source area it covers, partly covered source
// pixels counting by the part they cover. That is the box filter with
// exact coverage, free of the aliasing of point sampling; it reads the
// source row by row and keeps two rows of sums, so its memory does not
// grow with the source.
func resample(src image.Image, dw, dh int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	rows := rowsOf(src)
	line := make([]byte, 3*sw)
	if sw == dw && sh == dh {
		for y := 0; y < sh; y++ {
			rows(b.Min.Y+y, line)
			o := dst.Pix[y*dst.Stride:]
			for x := 0; x < sw; x++ {
				o[4*x], o[4*x+1], o[4*x+2], o[4*x+3] = line[3*x], line[3*x+1], line[3*x+2], 255
			}
		}
		return dst
	}
	// Units: a source pixel is dw wide (dh high), an output pixel sw wide
	// (sh high), so both rows span sw*dw units and every boundary is an
	// integer. A source pixel overlaps at most two output pixels.
	hsum := make([]float32, 3*dw)
	acc := make([]float32, 3*dw)
	next := make([]float32, 3*dw)
	invW := 1 / float32(sw)
	invH := 1 / float32(sh)
	cur := 0 // output row being summed
	for y := 0; y < sh; y++ {
		rows(b.Min.Y+y, line)
		clear(hsum)
		for x := 0; x < sw; x++ {
			start := int64(x) * int64(dw)
			d0 := int(start / int64(sw))
			edge := int64(d0+1) * int64(sw)
			r, g, bl := float32(line[3*x]), float32(line[3*x+1]), float32(line[3*x+2])
			if start+int64(dw) <= edge {
				wt := float32(dw) * invW
				hsum[3*d0] += r * wt
				hsum[3*d0+1] += g * wt
				hsum[3*d0+2] += bl * wt
				continue
			}
			w0 := float32(edge-start) * invW
			w1 := float32(start+int64(dw)-edge) * invW
			hsum[3*d0] += r * w0
			hsum[3*d0+1] += g * w0
			hsum[3*d0+2] += bl * w0
			if d1 := d0 + 1; d1 < dw {
				hsum[3*d1] += r * w1
				hsum[3*d1+1] += g * w1
				hsum[3*d1+2] += bl * w1
			}
		}
		start := int64(y) * int64(dh)
		edge := int64(cur+1) * int64(sh)
		if start+int64(dh) < edge {
			wt := float32(dh) * invH
			for i, v := range hsum {
				acc[i] += v * wt
			}
			continue
		}
		w0 := float32(edge-start) * invH
		w1 := float32(start+int64(dh)-edge) * invH
		for i, v := range hsum {
			acc[i] += v * w0
			next[i] = v * w1
		}
		if cur < dh {
			o := dst.Pix[cur*dst.Stride:]
			for x := 0; x < dw; x++ {
				o[4*x] = unit8(acc[3*x])
				o[4*x+1] = unit8(acc[3*x+1])
				o[4*x+2] = unit8(acc[3*x+2])
				o[4*x+3] = 255
			}
		}
		cur++
		acc, next = next, acc
	}
	return dst
}

func unit8(v float32) byte {
	switch {
	case v <= 0:
		return 0
	case v >= 255:
		return 255
	}
	return byte(v + 0.5)
}

// orient returns m turned and mirrored as the EXIF orientation o (1–8)
// says the stored pixels must be shown; 0 and 1 return m itself.
//
//	1 as stored         2 mirrored left-right   3 turned 180°        4 mirrored top-bottom
//	5 transposed        6 turned 90° clockwise  7 transversed        8 turned 90° anticlockwise
func orient(m *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			si := sy*m.Stride + 4*sx
			di := y*out.Stride + 4*x
			copy(out.Pix[di:di+4], m.Pix[si:si+4])
		}
	}
	return out
}

// rotationOrientation is the EXIF orientation that turns a picture
// clockwise by deg (0, 90, 180, 270).
func rotationOrientation(deg int) int {
	switch deg {
	case 90:
		return 6
	case 180:
		return 3
	case 270:
		return 8
	}
	return 1
}

// avatarCrop is the square cut from a w×h picture for the round portrait
// on the tree cards: as wide as the picture is narrow, centred left to
// right, and on a picture taller than wide placed so that its centre lies
// at 40 % of the height, which keeps the head of a standing or seated
// person in it rather than the middle of the body.
func avatarCrop(w, h int) image.Rectangle {
	if w >= h {
		x := (w - h) / 2
		return image.Rect(x, 0, x+h, h)
	}
	side := w
	top := int(int64(h)*2/5) - side/2
	top = max(0, min(top, h-side))
	return image.Rect(0, top, side, top+side)
}
