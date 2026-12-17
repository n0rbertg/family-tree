package media

import "bytes"

// A minimal EXIF reader: it finds the Orientation tag (0x0112) in IFD0 of a
// TIFF structure and nothing else. Every offset is checked against the
// buffer; a damaged or hostile structure gives 0 ("not stated"), never a
// panic or a loop (IFD0 is read once, its entries in one bounded pass).

const (
	tagOrientation = 0x0112
	typeShort      = 3
)

var exifHeader = []byte("Exif\x00\x00")

// exifOrientation returns the orientation (1–8) a TIFF/EXIF block states,
// or 0. b starts at the TIFF header ("II*\0" or "MM\0*"); a leading
// "Exif\0\0", as JPEG APP1 and some WebP writers put it, is skipped.
func exifOrientation(b []byte) int {
	b = bytes.TrimPrefix(b, exifHeader)
	if len(b) < 8 {
		return 0
	}
	var u16 func([]byte) uint32
	var u32 func([]byte) uint32
	switch string(b[:4]) {
	case "II*\x00":
		u16 = func(p []byte) uint32 { return uint32(p[0]) | uint32(p[1])<<8 }
		u32 = func(p []byte) uint32 { return u16(p) | u16(p[2:])<<16 }
	case "MM\x00*":
		u16 = func(p []byte) uint32 { return uint32(p[0])<<8 | uint32(p[1]) }
		u32 = func(p []byte) uint32 { return u16(p)<<16 | u16(p[2:]) }
	default:
		return 0
	}
	ifd := u32(b[4:8])
	if ifd < 8 || uint64(ifd)+2 > uint64(len(b)) {
		return 0
	}
	n := u16(b[ifd:])
	pos := uint64(ifd) + 2
	for i := uint32(0); i < n; i++ {
		if pos+12 > uint64(len(b)) {
			return 0
		}
		e := b[pos : pos+12]
		pos += 12
		if u16(e) != tagOrientation {
			continue
		}
		// SHORT, count 1: the value sits in the first two bytes of the
		// value field. Anything else is not a valid orientation.
		if u16(e[2:]) != typeShort || u32(e[4:]) != 1 {
			return 0
		}
		if v := u16(e[8:]); v >= 1 && v <= 8 {
			return int(v)
		}
		return 0
	}
	return 0
}
