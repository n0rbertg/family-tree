// Package gedcom reads and writes GEDCOM 5.5.1 files without losing anything.
//
// It knows the syntax of GEDCOM (lines, levels, values, character sets,
// dates, names, the header) and nothing about what a family is. It does no
// file I/O: everything is a function over bytes and records. The tree layer
// (internal/tree) builds people, families, validation and undo on top of it.
//
// # The three ways in
//
//   - Import takes a file from another program in any shape (ANSEL, UTF-16,
//     Windows code pages and ISO 8859-2, CR line ends, indented or broken
//     lines) and returns a Document plus the list of Repairs it made. It is
//     the only tolerant entry point, and it refuses GEDCOM 7 (ErrGedcom7).
//     A character another program cut in two at a line wrap (the bytes of
//     one UTF-8 character, or an ANSEL accent and its letter, on either
//     side of a CONC) is put together again before the text is decoded;
//     whatever follows the trailer is dropped; a line of running text that
//     a broken export left between the lines of a note goes back into the
//     note instead of becoming a line of its own. Each of these is in the
//     list of Repairs.
//   - Parse takes our own tree.ged. It accepts canonical form only and is
//     exact: for every input it accepts, Serialize returns the same bytes.
//   - New makes an empty document.
//
// Canonical form is UTF-8 without byte order mark, LF line ends, one space
// between the parts of a line, no line over 255 bytes, levels that never
// skip, HEAD first, TRLR last and unique xrefs. Import normalises once;
// after that a file stays canonical for ever.
//
// # The line tree
//
// A Document is an ordered list of records; a record is a Node (one line)
// with the lines below it as children. Nothing is interpreted when a file is
// read: unknown and custom tags, a SOUR under a BIRT, odd spacing inside a
// value and the order of everything are simply kept. An edit changes the
// nodes it touches and nothing else, so untouched records are written back
// byte for byte:
//
//	doc, err := gedcom.Parse(treeGed)
//	indi := doc.Record("I1")
//	indi.Child("BIRT", "PLAC").SetText("Kecskemét", gedcom.FieldPlace)
//	out := doc.Serialize() // differs from treeGed in that one line only
//
// # Writing values: the mandatory encoder
//
// The fields of a Node are private. Text gets into a line only through
// SetText (and NewText, AddText, SetName, SetDate, which call it), and
// SetText always runs the value encoder:
//
//  1. Clean: control characters go, line breaks survive only in a multi-line
//     Field (a note) and become spaces elsewhere, the length is capped.
//  2. Every "@" is doubled, so text can never be read as a pointer.
//  3. A line break becomes a CONT line; a line that would be longer than 255
//     bytes continues on CONC lines, cut between code points and in the
//     middle of a word.
//
// Whatever bytes a user or an attacker puts into a name, place or note, the
// result is one value on lines of legal length: it cannot start a new line
// or a new record. Node.Text is the decoder and returns exactly what Clean
// returned. Links between records are written with SetPointer, which accepts
// nothing but a well-formed xref.
//
// # Names and dates
//
// SplitName, ReadName and ReadNames read "Given /Surname/" in either order
// together with GIVN, SURN, a title in front of the name (NPFX: it is kept
// apart from the given name, and stays where it is when the name is
// edited), a surname prefix (SPFX) and the married names of other programs
// (TYPE married, _MARNM); NewName, SetName and SetMarriedName write them.
// The order in which a name is shown is the user interface's business.
//
// ParseDate turns the text of a DATE line into a Date{Qual, Year, Month,
// Day}; anything that is not a plain or ABT/BEF/AFT date is kept verbatim.
// SetDate and SetName change nothing when the line already says what they
// are given, however another program spelt it.
// Month names for people are the user interface's business too.
//
// # Header and xrefs
//
// RegenerateHead rewrites HEAD before every save (SOUR, GEDC 5.5.1, CHAR
// UTF-8, SUBM) and keeps the header lines it does not own. XrefNumbers
// reports the highest number in use per xref prefix, from which the tree
// layer seeds counters that never give out an identifier twice.
//
// # Journal and undo
//
// Node.String gives the exact text of a record and ParseRecord reads it
// back; Document.Replace, Remove and InsertAt put a record back where it
// was. That is all the change journal needs.
package gedcom
