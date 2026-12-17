package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"runtime/debug"

	"golang.org/x/image/webp"
)

// Fixed properties of what the pipeline writes.
const (
	// PhotoSide is the longest side of a stored photo.
	PhotoSide = 2560
	// PhotoQuality is the JPEG quality of a stored photo.
	PhotoQuality = 88
	// ThumbSide is the longest side of a thumbnail and the side of the
	// square avatar.
	ThumbSide = 320
	// ThumbQuality is the JPEG quality of both small versions.
	ThumbQuality = 82
	// DefaultBudget is the most memory decoding one upload may take.
	DefaultBudget int64 = 200 << 20
	// MaxUpload is the largest upload read (the nginx limit of the route).
	MaxUpload int64 = 32 << 20
)

// params describes one normalisation.
type params struct {
	rotate  int // clockwise quarter turns chosen by the user, in degrees
	side    int // longest side of the result
	quality int
	budget  int64
}

// normalise turns an uploaded file (whole, in memory) into the JPEG that is
// stored: headers checked against the budget, decoded, EXIF orientation and
// then the user's rotation applied, scaled down to side, transparency
// flattened onto white, encoded without any metadata. The caller has the
// only reference to data; it is released before the picture is scaled, so
// that the upload and the scaled copy are not held together with the
// decoded picture longer than needed.
//
// It runs in the decode child (see child.go); it must not be called on an
// upload in the server process.
func normalise(data []byte, p params) ([]byte, error) {
	in, err := inspect(data, p.budget)
	if err != nil {
		return nil, err
	}
	src, err := decodeAccepted(in.kind, data)
	data = nil
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	if b.Dx() != in.width || b.Dy() != in.height {
		return nil, &Error{Code: CodeDamaged, Kind: in.kind, Detail: "decoded size differs from the header"}
	}
	// Scale first (the turn changes nothing about the size of the longer
	// side), then turn the small picture.
	dw, dh := fitWithin(b.Dx(), b.Dy(), p.side)
	small := resample(src, dw, dh)
	src = nil
	debug.FreeOSMemory()
	small = orient(small, in.orientation)
	small = orient(small, rotationOrientation(p.rotate))
	return encodeJPEG(small, p.quality)
}

// decodeAccepted runs the decoder of an accepted kind. A panic in a decoder
// is a damaged file, not a crash.
func decodeAccepted(kind Kind, data []byte) (m image.Image, err error) {
	defer func() {
		if r := recover(); r != nil {
			m, err = nil, &Error{Code: CodeDamaged, Kind: kind, Detail: fmt.Sprintf("decoder panic: %v", r)}
		}
	}()
	r := bytes.NewReader(data)
	switch kind {
	case KindJPEG:
		m, err = jpeg.Decode(r)
	case KindPNG:
		m, err = png.Decode(r)
	case KindWebP:
		m, err = webp.Decode(r)
	default:
		return nil, refuse(CodeFormat, kind, "")
	}
	if err != nil {
		var ju jpeg.UnsupportedError
		var pu png.UnsupportedError
		if errors.As(err, &ju) || errors.As(err, &pu) {
			return nil, &Error{Code: CodeUnsupported, Kind: kind, Err: err}
		}
		return nil, damaged(kind, err)
	}
	return m, nil
}

// encodeJPEG writes a baseline JPEG. Go's encoder writes the picture and
// nothing else: no EXIF, GPS, ICC profile, XMP, comment or JFIF segment
// (checkNormalised holds every result to that).
func encodeJPEG(m image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, m, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Variant is one of the versions of a stored photo.
type Variant string

const (
	// Full is the stored photo itself (media/<id>.jpg).
	Full Variant = "full"
	// Thumb is at most ThumbSide on its longer side (cache/<id>-320.jpg).
	Thumb Variant = "thumb"
	// Avatar is a ThumbSide square for the tree cards (cache/<id>-avatar.jpg).
	Avatar Variant = "avatar"
)

// smallVersion makes a thumbnail or the avatar of one of the stored JPEGs.
// It runs in the server process: checkNormalised first proves that the
// file is a baseline JPEG of at most PhotoSide pixels a side with one or
// three components, so the decoder's whole allocation is the picture
// itself, at most 2560×2560×3 bytes (about 20 MB), and its time is bounded
// by the file's size. Files that do not pass are not decoded.
func smallVersion(data []byte, v Variant) ([]byte, error) {
	if _, _, err := checkNormalised(data); err != nil {
		return nil, err
	}
	src, err := decodeAccepted(KindJPEG, data)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	var out *image.RGBA
	switch v {
	case Thumb:
		dw, dh := fitWithin(b.Dx(), b.Dy(), ThumbSide)
		out = resample(src, dw, dh)
	case Avatar:
		c := avatarCrop(b.Dx(), b.Dy()).Add(b.Min)
		sub := src.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(c)
		side := min(c.Dx(), ThumbSide)
		out = resample(sub, side, side)
	default:
		return nil, fmt.Errorf("media: no such variant %q", v)
	}
	return encodeJPEG(out, ThumbQuality)
}

// readAtMost reads all of r, refusing more than limit bytes with
// CodeTooLarge (reading stops there). It reads in chunks and makes one
// slice of the exact size at the end, so a 32 MiB upload costs at most
// twice its size for a moment, not the up to fourfold of a doubling buffer.
func readAtMost(r io.Reader, limit int64) ([]byte, error) {
	const chunk = 256 << 10
	var parts [][]byte
	var total int64
	for {
		buf := make([]byte, chunk)
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			parts = append(parts, buf[:n])
			total += int64(n)
			if total > limit {
				return nil, &Error{Code: CodeTooLarge, Detail: fmt.Sprintf("more than %d bytes", limit)}
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	out := make([]byte, 0, total)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out, nil
}
