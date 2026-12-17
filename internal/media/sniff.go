package media

import (
	"bytes"
)

// Kind is what a file is, judged by its first bytes only (never by a name
// or a content type the browser sent).
type Kind string

// The kinds. Only JPEG, PNG and WebP are accepted; the others are named so
// the page can say what to do with such a file.
const (
	KindJPEG    Kind = "jpeg"
	KindPNG     Kind = "png"
	KindWebP    Kind = "webp"
	KindHEIF    Kind = "heif" // HEIC/HEIF from phones (ISO base media "ftyp" with a HEIF brand)
	KindAVIF    Kind = "avif" // AVIF: the same container with an AV1 picture
	KindGIF     Kind = "gif"
	KindTIFF    Kind = "tiff" // also camera raw files built on TIFF (DNG, NEF, CR2, …)
	KindBMP     Kind = "bmp"
	KindSVG     Kind = "svg" // SVG and other XML
	KindPDF     Kind = "pdf"
	KindUnknown Kind = "unknown"
)

// Accepted reports whether the pipeline decodes this kind.
func (k Kind) Accepted() bool { return k == KindJPEG || k == KindPNG || k == KindWebP }

// sniffLen is how much of the start of a file Sniff looks at.
const sniffLen = 1024

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// Sniff tells the kind of a file from its first bytes. It needs no more
// than the first 1024 bytes and never fails: what it does not recognise is
// KindUnknown (also an empty input).
func Sniff(b []byte) Kind {
	if len(b) > sniffLen {
		b = b[:sniffLen]
	}
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return KindJPEG
	case bytes.HasPrefix(b, pngSignature):
		return KindPNG
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return KindWebP
	case bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a")):
		return KindGIF
	case bytes.HasPrefix(b, []byte("II*\x00")) || bytes.HasPrefix(b, []byte("MM\x00*")) ||
		bytes.HasPrefix(b, []byte("II+\x00")) || bytes.HasPrefix(b, []byte("MM\x00+")): // BigTIFF
		return KindTIFF
	case len(b) >= 14 && b[0] == 'B' && b[1] == 'M':
		return KindBMP
	case bytes.HasPrefix(b, []byte("%PDF-")):
		return KindPDF
	}
	if k := sniffISOBMFF(b); k != "" {
		return k
	}
	if sniffXML(b) {
		return KindSVG
	}
	return KindUnknown
}

// sniffISOBMFF recognises the HEIF family by its "ftyp" box: size, "ftyp",
// major brand, minor version, compatible brands.
func sniffISOBMFF(b []byte) Kind {
	if len(b) < 16 || string(b[4:8]) != "ftyp" {
		return ""
	}
	size := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	if size < 16 || size > len(b) {
		size = len(b)
	}
	brands := [][]byte{b[8:12]}
	for i := 16; i+4 <= size; i += 4 {
		brands = append(brands, b[i:i+4])
	}
	heif := false
	for _, br := range brands {
		switch string(br) {
		case "avif", "avis":
			return KindAVIF
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs", "mif1", "msf1", "mif2":
			heif = true
		}
	}
	if heif {
		return KindHEIF
	}
	return ""
}

// sniffXML recognises SVG and XML: after an optional byte-order mark and
// white space, "<?xml", "<svg", an SVG doctype or a comment.
func sniffXML(b []byte) bool {
	b = bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
	b = bytes.TrimLeft(b, " \t\r\n")
	if len(b) == 0 || b[0] != '<' {
		return false
	}
	head := bytes.ToLower(b)
	switch {
	case bytes.HasPrefix(head, []byte("<?xml")), bytes.HasPrefix(head, []byte("<svg")):
		return true
	case bytes.HasPrefix(head, []byte("<!doctype svg")):
		return true
	case bytes.HasPrefix(head, []byte("<!--")):
		return bytes.Contains(head, []byte("<svg"))
	}
	return false
}
