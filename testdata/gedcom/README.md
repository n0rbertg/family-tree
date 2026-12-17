# GEDCOM test corpus

Small hand-written GEDCOM files for `internal/gedcom` (`corpus_test.go`).
Every person in them is invented.

The files are **bytes, not text**: several are not UTF-8, some have CR or
CR LF line ends, byte order marks or control characters on purpose.
`.gitattributes` switches off every conversion in git. Do not open and save
them in an editor that "fixes" encodings or line ends; change them with a
script and check the result with `xxd`.

For a file `x.ged` the test imports it and compares the result, byte for
byte, with

- `x.want.ged` when the table in `corpus_test.go` names one,
- another file named there (all `enc-*` files of the same text must give
  `enc-utf8.ged`),
- `x.ged` itself when the file is canonical already.

It also compares the list of repairs with the table, imports the result a
second time (nothing may change, nothing may be repaired) and reads it with the
strict parser (`Serialize(Parse(x))` must be `x`). A new `*.ged` file must be
added to the table; `TestCorpusIsComplete` fails otherwise.

The expected files were written by hand first and the importer had to
reproduce them. Two exceptions, where the exact places of the `CONC` cuts are
the importer's choice: `ancestry.want.ged` and `long-lines.want.ged` were
produced with `-dump-golden` and then checked line by line.

## Dialects

Written after the export habits of each program (header, custom tags, way of
writing names, notes and media), not copied from real exports.

| File | What it imitates |
| --- | --- |
| `gramps.ged` | Gramps: UTF-8, LF, already canonical; a second `NAME` with `2 TYPE married`, `CHAN` on every record, media objects with `FILE`/`FORM`/`TITL`. |
| `webtrees.ged` | webtrees: CR LF, `_MARNM` holding a whole name, `2 TYPE birth`, `_UID`, `_WT_USER`, media objects with `FORM`/`TYPE photo`. |
| `myheritage.ged` | MyHeritage: UTF-8 with byte order mark, CR LF, `_MARNM` with the married surname only, `_UPD`, `RIN`, `_UID`, photo tags (`_PRIM`, `_CUTOUT`, `_PERSONALPHOTO`), HTML fragments in notes. |
| `rootsmagic.ged` | RootsMagic: byte order mark, CR LF, `_UID`, `_EVDEF` fact definitions, `_TMPLT` source templates with `_BIBL` and `_SUBQ`, `_FSFTID`. |
| `ancestry.ged` | Ancestry: CR LF, `_APID`, `_TREE`, `_META`, `_CREA`, `_ORIG`, lines far over 255 bytes, a note with raw line breaks and an empty line inside (lines without level number). |

## Character sets

One text (`enc-utf8.ged`, the master: Hungarian with ő and ű in both cases,
plus Ł, ß, ©, ° and the Slovak letters č, ľ, š, ž) in every encoding Import
must detect. All of
them must give `enc-utf8.ged`.

| File | Bytes | Header says |
| --- | --- | --- |
| `enc-utf8.ged` | UTF-8, LF | `UTF-8` |
| `enc-utf8-bom.ged` | UTF-8 with byte order mark, CR LF | `UTF-8` |
| `enc-utf8-nfd.ged` | UTF-8, decomposed letters (o + U+030B) as macOS programs write them | `UTF-8` |
| `enc-utf16le.ged` | UTF-16 little endian with mark, CR LF | `UNICODE` |
| `enc-utf16be.ged` | UTF-16 big endian with mark | `UNICODE` |
| `enc-utf16le-nobom.ged` | UTF-16 little endian without mark | `UNICODE` |
| `enc-ansel.ged` | ANSEL (diacritic before the letter), CR LF | `ANSEL` |
| `enc-cp1250.ged` | Windows-1250, CR LF | `ANSI` |
| `enc-cp1250-declared.ged` | Windows-1250 | `WINDOWS-1250` |
| `enc-cp1250-as-ansel.ged` | Windows-1250, CR LF | `ANSEL` (wrong) |
| `enc-cp1250-as-utf8.ged` | Windows-1250 | `UTF-8` (wrong) |
| `enc-cp1252.ged` | Windows-1252, CR LF: French and Scandinavian text with û and õ, which must *not* be read as ű and ő | `ANSI` |

The variants were derived from the master with a Python script (`str.encode`
for the code pages and UTF-16, `unicodedata.normalize` for the decomposed
form). The ANSEL bytes come from a small table written for that script,
independent of the table in `ansel.go`, so the two check each other.

## Characters cut by a line wrap

Three files for what a program does that wraps long lines without looking
where: it cuts between the bytes of a character, or between a letter and its
accent. A `CONC` line continues the text of the line above it with nothing in
between, so the importer can put the halves back together without changing
the text.

| File | What is in it |
| --- | --- |
| `split-utf8.ged` | UTF-8 wrapped by counting bytes: `ü` and `ő` (two bytes) cut after the first byte, `€` (three bytes) after the first, `𝄞` and `🌳` (four bytes) after the second and the third. The first half ends a line, the second starts its `CONC` line. Also whole letters at the end of a line, which are no cuts. Without the repair every half is an invalid byte. |
| `split-ansel.ged` | ANSEL, CR LF: a diacritic at the end of a line and its letter on the `CONC` line, once with two diacritics for one letter (`ế`). One diacritic stands before a `CONT` line: a line break is between it and the next letter, it belongs to nothing and is reported as an invalid byte. |
| `nfd-conc.ged` | Decomposed UTF-8 (letter + combining accent, as macOS programs write) wrapped between the letter and its accent, so that a `CONC` line starts with the accent; once with two accents (`ế`). The accents move up to their letter. An accent after a space stays where it is: there is nothing for it to combine with. |

The files are written by `split_corpus.py`-style scripting: the expected
text is spelt out in UTF-8 and the cuts are made by moving bytes across the
line end, so the two files of a pair cannot drift apart. The ANSEL bytes are
written by hand.

## Torture files

| File | What is in it |
| --- | --- |
| `conc-cont.ged` | `CONC`/`CONT` edge cases: cuts inside a word, spaces before and after a cut, `@@` split by a cut, empty `CONT` lines, a note whose first line is empty, values that begin with spaces, a `CONC` after another sub-line, a `NAME` continued with `CONC`, a note record with text on its level-0 line. Canonical. |
| `at-signs.ged` | `@@` in values, an e-mail address with a single `@` (old programs do not double it), `@#DJULIAN@` and `@#DHEBREW@` escapes, a lone `@`, a pointer with spaces around it, text that only looks like a pointer. Canonical. |
| `custom-tags.ged` | Unknown and `_CUSTOM` tags down to level 5, a lower-case custom tag, records of unknown type with and without xref, an xref with punctuation, lines that end in the delimiter (`1 BIRT `). Canonical. |
| `long-lines.ged` | Lines of 350 to 720 bytes: on the level-0 line of a note record, on `CONC` and `CONT` lines, in front of other sub-lines, one without a single space, one full of `@@`. |
| `duplicate-xrefs.ged` | The same xref defined twice (`INDI`, `FAM`, a non-numeric one). The later record gets a new xref; pointers keep meaning the first. |
| `head-55.ged` | A GEDCOM 5.5 header from an old program: `CHAR ANSEL` over pure ASCII, CR LF. Import keeps `VERS 5.5` (the header is regenerated on save, not on import). |
| `no-trailer.ged` | The file ends without `TRLR` and without a final line end. |
| `mac-cr.ged` | CR-only line ends. |
| `damaged.ged` | Indented lines, tabs and several spaces between the parts of a line, a level with a leading zero, an empty line, levels that skip a generation, control characters (NUL, BEL, a Ctrl-Z at the end), a record after `TRLR`. |
| `gedcom7.ged` | A GEDCOM 7.0 file (byte order mark, `SCHMA`). Import must refuse it with `ErrGedcom7`. |

More damage in small pieces is in the tables of `import_test.go` and
`charset_test.go`; the fuzz targets (`fuzz_test.go`) start from this corpus.
