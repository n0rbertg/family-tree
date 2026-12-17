package media

import (
	"errors"
	"fmt"
)

// Code names why a photo was refused. The HTTP layer turns it into the
// error code of the answer; the page says what to do next.
type Code string

// The codes. Each has a sentinel below for errors.Is.
const (
	// CodeEmpty: nothing was sent.
	CodeEmpty Code = "photo-empty"
	// CodeTooLarge: more bytes than the upload limit (32 MiB).
	CodeTooLarge Code = "photo-too-large"
	// CodeFormat: not a JPEG, PNG or WebP. Error.Kind says what it is, where
	// that can be told from its first bytes (HEIC, GIF, PDF, …).
	CodeFormat Code = "photo-format"
	// CodeTooManyPixels: decoding would take more memory than the budget
	// (200 MB), or a side is longer than 65,535 pixels. Refused before
	// anything is decoded.
	CodeTooManyPixels Code = "photo-too-many-pixels"
	// CodeUnsupported: an accepted format in a variant this application
	// does not read (an animated WebP, a 12-bit, lossless or arithmetic-coded
	// JPEG, a CMYK JPEG without its Adobe marker).
	CodeUnsupported Code = "photo-unsupported"
	// CodeDamaged: the file says it is a JPEG, PNG or WebP but cannot be
	// read as one (cut off, corrupt, a picture header with something else
	// behind it).
	CodeDamaged Code = "photo-damaged"
	// CodeTimeout: the decoder ran longer than its time limit and was
	// stopped.
	CodeTimeout Code = "photo-timeout"
	// CodeMemory: the decoder ran out of memory and was stopped.
	CodeMemory Code = "photo-out-of-memory"
	// CodeBusy: too many photos wait to be processed; try again shortly.
	CodeBusy Code = "photo-busy"
	// CodeRotation: the rotation is not 0, 90, 180 or 270.
	CodeRotation Code = "photo-rotation"
	// CodeFailed: the decoder failed for another reason (a bug). Details are
	// in the server log only.
	CodeFailed Code = "photo-failed"
)

// Error is a refused photo. Test with errors.Is against the sentinels
// (ErrFormat, ErrTooManyPixels, …) or errors.As for the details.
type Error struct {
	Code Code
	// Kind is what the file is, by its first bytes. Always set for
	// CodeFormat; set for other codes when known.
	Kind Kind
	// Width and Height are the dimensions the file announces, when known
	// (CodeTooManyPixels).
	Width, Height int
	// Need and Budget are the bytes decoding would take and the budget
	// (CodeTooManyPixels).
	Need, Budget int64
	// Detail is for the server log: never a name, never file content.
	Detail string
	Err    error
}

func (e *Error) Error() string {
	s := "media: " + string(e.Code)
	if e.Kind != "" {
		s += " (" + string(e.Kind) + ")"
	}
	if e.Width > 0 || e.Height > 0 {
		s += fmt.Sprintf(" %dx%d", e.Width, e.Height)
	}
	if e.Need > 0 {
		s += fmt.Sprintf(" needs %d bytes, budget %d", e.Need, e.Budget)
	}
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// Is matches any *Error with the same Code, so errors.Is(err, ErrDamaged)
// holds whatever the details.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

// Sentinels for errors.Is.
var (
	ErrEmpty         = &Error{Code: CodeEmpty}
	ErrTooLarge      = &Error{Code: CodeTooLarge}
	ErrFormat        = &Error{Code: CodeFormat}
	ErrTooManyPixels = &Error{Code: CodeTooManyPixels}
	ErrUnsupported   = &Error{Code: CodeUnsupported}
	ErrDamaged       = &Error{Code: CodeDamaged}
	ErrTimeout       = &Error{Code: CodeTimeout}
	ErrMemory        = &Error{Code: CodeMemory}
	ErrBusy          = &Error{Code: CodeBusy}
	ErrRotation      = &Error{Code: CodeRotation}
	ErrFailed        = &Error{Code: CodeFailed}

	// ErrNotFound: no photo with that id (or not a valid id).
	ErrNotFound = errors.New("media: no such photo")
)

// CodeOf returns the Code of a refusal, or "" when err is not one.
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func refuse(code Code, kind Kind, detail string) *Error {
	return &Error{Code: code, Kind: kind, Detail: detail}
}

func damaged(kind Kind, err error) *Error {
	return &Error{Code: CodeDamaged, Kind: kind, Err: err}
}

var knownCodes = map[Code]bool{
	CodeEmpty: true, CodeTooLarge: true, CodeFormat: true, CodeTooManyPixels: true,
	CodeUnsupported: true, CodeDamaged: true, CodeTimeout: true, CodeMemory: true,
	CodeBusy: true, CodeRotation: true, CodeFailed: true,
}
