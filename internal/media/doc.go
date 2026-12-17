// Package media is the photo pipeline.
//
// One cleaned JPEG is stored per photo, named by the SHA-256 of its bytes
// (media/<64 hex>.jpg); originals are not kept. An upload goes through:
//
//  1. size cap while reading (MaxUpload, 32 MiB; more is CodeTooLarge);
//  2. magic bytes (Sniff): JPEG, PNG and WebP are accepted; HEIC/HEIF,
//     AVIF, GIF, TIFF, BMP, SVG/XML, PDF and unknown files are refused
//     with CodeFormat and their Kind, so the page can say what to do;
//  3. headers against a decoded-memory budget (inspect, 200 MB): the bytes
//     the decoder will allocate, worked out per format and colour model
//     (a progressive JPEG keeps its coefficients, 4 bytes a sample on top
//     of the picture; a 16-bit PNG takes 8 bytes a pixel; an interlaced
//     PNG twice its picture; a lossless WebP its Huffman tables). Over the
//     budget is CodeTooManyPixels, before anything is decoded;
//  4. decode in a short-lived child process, `familytree decode`
//     (child.go), at most one at a time with a short queue (runner.go),
//     killed at a wall-clock limit, with a soft and a hard memory limit
//     of its own; it applies the EXIF orientation (own reader, exif.go:
//     JPEG APP1 and the WebP EXIF chunk), then the user's quarter turn,
//     scales down to PhotoSide (2560) by area averaging, flattens
//     transparency onto white and encodes a baseline JPEG (quality 88)
//     that carries no metadata at all;
//  5. the parent checks the child's output (checkNormalised: only the
//     picture's own segments, nothing after the end), names it by its
//     hash and writes it atomically through the store. A child that is
//     killed or fails leaves nothing behind. An identical photo is the
//     same file (deduplicated); storing it again renews its time.
//
// Small versions (Thumb, 320 px on the longer side, and Avatar, a 320 px
// square cut centred left to right and placed high on portraits) are made
// in cache/ right after an upload or on first request. They are made in
// the server process, not in the child: only from files that pass
// checkNormalised, which bounds the decoder's allocation to the picture
// itself (at most 2560×2560, about 20 MB), one at a time.
//
// Photos arriving in an imported ZIP (tree.ServiceOptions.CheckMedia =
// Library.CheckImported) must be such stored JPEGs: checked and decoded,
// never re-encoded, so an export imported again keeps every photo id.
//
// The tree service moves unattached and removed photos to the trash
// (Maintain); SweepCache, called after it, removes their small versions.
// Open serves a photo or a small version by id (ValidID only, from media/
// or cache/ only).
package media
