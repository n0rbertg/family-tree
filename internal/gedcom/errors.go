package gedcom

import (
	"errors"
	"fmt"
)

// Sentinel errors. Every error returned by Import, Parse and ParseRecord
// matches exactly one of them with errors.Is, so a caller can pick a message
// for the user without looking at the text.
var (
	// ErrNotGedcom: the input does not start like a GEDCOM file at all
	// (a photo, a ZIP archive, a text document, an empty file).
	ErrNotGedcom = errors.New("gedcom: not a GEDCOM file")
	// ErrGedcom7: the header announces GEDCOM 7 or later. See VersionError.
	ErrGedcom7 = errors.New("gedcom: GEDCOM 7 files are not supported")
	// ErrCharset: the header names a character set this package does not
	// decode (DOS and Macintosh code pages). See CharsetError.
	ErrCharset = errors.New("gedcom: unsupported character set")
	// ErrLimit: the input is larger than a Limits field allows. See LimitError.
	ErrLimit = errors.New("gedcom: limit exceeded")
	// ErrSyntax: a line cannot be read. See SyntaxError.
	ErrSyntax = errors.New("gedcom: malformed GEDCOM")
)

// Limits bound what Import and Parse accept. They protect the server's
// memory: a tree of a few thousand people is around a megabyte.
type Limits struct {
	MaxBytes int // size of the input in bytes
	// MaxLineBytes is the length of one line in bytes, without its
	// terminator, that Import accepts (and then wraps). Parse reads
	// canonical text, where no line is longer than MaxLineLen: the
	// smaller of the two applies there.
	MaxLineBytes int
	MaxDepth     int // highest level number a line may have
	MaxRecords   int // number of level-0 records, HEAD and TRLR included
	MaxLines     int // number of lines in total
}

// DefaultLimits returns the import limits: 20 MB, 64 KiB per line,
// 32 levels, 200,000 records, one million lines.
func DefaultLimits() Limits {
	return Limits{
		MaxBytes:     20 << 20,
		MaxLineBytes: 64 << 10,
		MaxDepth:     32,
		MaxRecords:   200_000,
		MaxLines:     1_000_000,
	}
}

// LimitKind names the limit a LimitError is about.
type LimitKind string

// The limits, one per field of Limits.
const (
	LimitFileSize   LimitKind = "file-size"
	LimitLineLength LimitKind = "line-length"
	LimitDepth      LimitKind = "depth"
	LimitRecords    LimitKind = "records"
	LimitLines      LimitKind = "lines"
)

// LimitError reports which limit the input exceeds. errors.Is(err, ErrLimit)
// is true for it.
type LimitError struct {
	Kind LimitKind
	Max  int // the limit that applies
	Line int // source line, 1-based; 0 when the limit is not about one line
}

func (e *LimitError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("gedcom: limit exceeded: %s (max %d) at line %d", e.Kind, e.Max, e.Line)
	}
	return fmt.Sprintf("gedcom: limit exceeded: %s (max %d)", e.Kind, e.Max)
}

// Is makes errors.Is(err, ErrLimit) true.
func (e *LimitError) Is(target error) bool { return target == ErrLimit }

// SyntaxError reports a line that cannot be read. Import returns it only for
// damage it cannot repair without guessing which record a line belongs to;
// Parse returns it for anything that is not in canonical form.
// errors.Is(err, ErrSyntax) is true for it.
type SyntaxError struct {
	Line   int    // 1-based line number, 0 when the problem is not one line
	Reason string // short English description
}

func (e *SyntaxError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("gedcom: line %d: %s", e.Line, e.Reason)
	}
	return "gedcom: " + e.Reason
}

// Is makes errors.Is(err, ErrSyntax) true.
func (e *SyntaxError) Is(target error) bool { return target == ErrSyntax }

// VersionError is returned by Import for a file whose header announces
// GEDCOM 7 or later. errors.Is(err, ErrGedcom7) is true for it.
type VersionError struct {
	Version string // HEAD.GEDC.VERS as written in the file, e.g. "7.0.14"
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("gedcom: GEDCOM version %s is not supported (only 5.5 and 5.5.1)", e.Version)
}

// Is makes errors.Is(err, ErrGedcom7) true.
func (e *VersionError) Is(target error) bool { return target == ErrGedcom7 }

// CharsetError is returned by Import when the header names a character set
// that is not decoded here and the text is not UTF-8 either.
// errors.Is(err, ErrCharset) is true for it.
type CharsetError struct {
	Declared string // HEAD.CHAR as written in the file, e.g. "IBMPC"
}

func (e *CharsetError) Error() string {
	return fmt.Sprintf("gedcom: unsupported character set %q", e.Declared)
}

// Is makes errors.Is(err, ErrCharset) true.
func (e *CharsetError) Is(target error) bool { return target == ErrCharset }
