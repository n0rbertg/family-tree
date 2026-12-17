package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// checkNormalised proves that data is a JPEG as this application stores
// them, by walking every segment of it:
//
//   - start of image, then only quantisation tables, Huffman tables, a
//     restart interval, a baseline frame (SOF0, 8 bits, one or three
//     components, 1 to PhotoSide pixels a side) and scans, then the end of
//     image with nothing after it;
//   - at most one scan per component. The decoder goes over the whole
//     picture once per scan, so a file of a few megabytes holding the same
//     scan a thousand times would keep the server's decoder busy for most
//     of a minute; Go's encoder writes one scan, and a baseline file never
//     needs more than one per component;
//   - no APPn segment (EXIF, GPS, ICC profile, XMP, Photoshop/IPTC), no
//     comment, except a bare JFIF header (APP0 without a thumbnail), which
//     says nothing about the photo and which a later Go encoder might add.
//
// It returns the size of the picture. It reads the file once and decodes
// nothing; the uploads' output and photos arriving in an imported ZIP both
// pass through it before they are stored, and thumbnails are made only
// from files that pass it.
func checkNormalised(data []byte) (width, height int, err error) {
	bad := func(format string, a ...any) error {
		return &Error{Code: CodeUnsupported, Kind: KindJPEG, Detail: "not a photo of this application: " + fmt.Sprintf(format, a...)}
	}
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, bad("no JPEG start")
	}
	p := 2
	sof, scans, comps := false, 0, 0
	for {
		if p+2 > len(data) {
			return 0, 0, bad("ends without an end marker")
		}
		if data[p] != 0xFF {
			return 0, 0, bad("stray byte at %d", p)
		}
		marker := data[p+1]
		p += 2
		if marker == 0xD9 { // EOI
			if p != len(data) {
				return 0, 0, bad("%d bytes after the end marker", len(data)-p)
			}
			if !sof || scans == 0 {
				return 0, 0, bad("no picture")
			}
			if scans > comps {
				return 0, 0, bad("%d scans of %d components", scans, comps)
			}
			return width, height, nil
		}
		if p+2 > len(data) {
			return 0, 0, bad("cut off")
		}
		n := int(binary.BigEndian.Uint16(data[p:]))
		if n < 2 || p+n > len(data) {
			return 0, 0, bad("segment runs past the end")
		}
		seg := data[p+2 : p+n]
		p += n
		switch marker {
		case 0xDB, 0xC4, 0xDD: // DQT, DHT, DRI
		case 0xE0:
			// JFIF 1.x header without a thumbnail: "JFIF\0", version,
			// units, densities, thumbnail size 0×0.
			if len(seg) != 14 || !bytes.HasPrefix(seg, []byte("JFIF\x00")) || seg[12] != 0 || seg[13] != 0 {
				return 0, 0, bad("APP0 segment other than a bare JFIF header")
			}
		case 0xC0:
			if sof {
				return 0, 0, bad("two frames")
			}
			sof = true
			if len(seg) < 6 || seg[0] != 8 {
				return 0, 0, bad("frame is not 8-bit")
			}
			height = int(binary.BigEndian.Uint16(seg[1:]))
			width = int(binary.BigEndian.Uint16(seg[3:]))
			nc := int(seg[5])
			if (nc != 1 && nc != 3) || len(seg) != 6+3*nc {
				return 0, 0, bad("%d components", nc)
			}
			comps = nc
			if width < 1 || height < 1 || width > PhotoSide || height > PhotoSide {
				return 0, 0, bad("size %dx%d", width, height)
			}
		case 0xDA:
			if !sof {
				return 0, 0, bad("scan before the frame")
			}
			scans++
			// Entropy-coded data: runs to the next marker other than a
			// stuffed zero or a restart marker.
			for {
				if p+1 >= len(data) {
					return 0, 0, bad("scan cut off")
				}
				if data[p] == 0xFF && data[p+1] != 0x00 && (data[p+1] < 0xD0 || data[p+1] > 0xD7) {
					break
				}
				p++
			}
		default:
			switch {
			case marker >= 0xE0 && marker <= 0xEF:
				return 0, 0, bad("metadata segment APP%d", marker-0xE0)
			case marker == 0xFE:
				return 0, 0, bad("comment segment")
			default:
				return 0, 0, bad("segment %#02x", marker)
			}
		}
	}
}
