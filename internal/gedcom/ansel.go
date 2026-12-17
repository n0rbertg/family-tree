package gedcom

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// ANSEL (ANSI/NISO Z39.47), the character set of GEDCOM 5.5 and of old
// 5.5.1 files, with the additions the GEDCOM standard makes to it. Bytes
// below 0x80 are ASCII. 0xA1-0xCF are letters and signs of their own.
// 0xE0-0xFE are diacritics, and unlike in Unicode a diacritic comes BEFORE
// the letter it belongs to: "ő" is EE 6F (double acute, then o).

// anselSpacing maps the bytes that are characters of their own.
var anselSpacing = map[byte]rune{
	0xA1: 0x0141, // Ł
	0xA2: 0x00D8, // Ø
	0xA3: 0x0110, // Đ
	0xA4: 0x00DE, // Þ
	0xA5: 0x00C6, // Æ
	0xA6: 0x0152, // Œ
	0xA7: 0x02B9, // ʹ soft sign
	0xA8: 0x00B7, // · middle dot
	0xA9: 0x266D, // ♭
	0xAA: 0x00AE, // ®
	0xAB: 0x00B1, // ±
	0xAC: 0x01A0, // Ơ
	0xAD: 0x01AF, // Ư
	0xAE: 0x02BC, // ʼ alif
	0xB0: 0x02BB, // ʻ ayn
	0xB1: 0x0142, // ł
	0xB2: 0x00F8, // ø
	0xB3: 0x0111, // đ
	0xB4: 0x00FE, // þ
	0xB5: 0x00E6, // æ
	0xB6: 0x0153, // œ
	0xB7: 0x02BA, // ʺ hard sign
	0xB8: 0x0131, // ı
	0xB9: 0x00A3, // £
	0xBA: 0x00F0, // ð
	0xBC: 0x01A1, // ơ
	0xBD: 0x01B0, // ư
	0xBE: 0x25A1, // □ GEDCOM: empty box
	0xBF: 0x25A0, // ■ GEDCOM: black box
	0xC0: 0x00B0, // °
	0xC1: 0x2113, // ℓ
	0xC2: 0x2117, // ℗
	0xC3: 0x00A9, // ©
	0xC4: 0x266F, // ♯
	0xC5: 0x00BF, // ¿
	0xC6: 0x00A1, // ¡
	0xC7: 0x00DF, // ß (MARC-8 position)
	0xC8: 0x20AC, // € (MARC-8 position)
	0xCD: 0x0065, // GEDCOM: midline e
	0xCE: 0x006F, // GEDCOM: midline o
	0xCF: 0x00DF, // ß GEDCOM position
	0x8D: 0x200D, // zero width joiner
	0x8E: 0x200C, // zero width non-joiner
}

// anselCombining maps the diacritic bytes to Unicode combining characters.
var anselCombining = map[byte]rune{
	0xE0: 0x0309, // hook above
	0xE1: 0x0300, // grave
	0xE2: 0x0301, // acute
	0xE3: 0x0302, // circumflex
	0xE4: 0x0303, // tilde
	0xE5: 0x0304, // macron
	0xE6: 0x0306, // breve
	0xE7: 0x0307, // dot above
	0xE8: 0x0308, // diaeresis (umlaut)
	0xE9: 0x030C, // caron
	0xEA: 0x030A, // ring above
	0xEB: 0xFE20, // ligature, left half
	0xEC: 0xFE21, // ligature, right half
	0xED: 0x0315, // comma above right
	0xEE: 0x030B, // double acute
	0xEF: 0x0310, // candrabindu
	0xF0: 0x0327, // cedilla
	0xF1: 0x0328, // ogonek
	0xF2: 0x0323, // dot below
	0xF3: 0x0324, // diaeresis below
	0xF4: 0x0325, // ring below
	0xF5: 0x0333, // double low line
	0xF6: 0x0332, // low line
	0xF7: 0x0326, // comma below
	0xF8: 0x031C, // left half ring below
	0xF9: 0x032E, // breve below
	0xFA: 0xFE22, // double tilde, left half
	0xFB: 0xFE23, // double tilde, right half
	0xFC: 0x0338, // GEDCOM: slash through the letter
	0xFE: 0x0313, // comma above
}

// Lookup tables built from the maps: 0 = not that kind of byte.
var (
	anselSpacingTab   [256]rune
	anselCombiningTab [256]rune
)

func init() {
	for b, r := range anselSpacing {
		anselSpacingTab[b] = r
	}
	for b, r := range anselCombining {
		anselCombiningTab[b] = r
	}
}

// decodeANSEL converts ANSEL bytes to composed UTF-8. bad counts the bytes
// that have no meaning in ANSEL (written as U+FFFD) and the diacritics that
// stand at the end of a line with no letter to sit on (dropped).
func decodeANSEL(b []byte) (text string, bad int) {
	out := make([]byte, 0, len(b)+len(b)/16)
	var marks []rune // diacritics waiting for their letter
	flush := func() {
		for _, m := range marks {
			out = utf8.AppendRune(out, m)
		}
		marks = marks[:0]
	}
	for _, c := range b {
		switch {
		case c < 0x80:
			if len(marks) > 0 && c < 0x20 {
				bad += len(marks)
				marks = marks[:0]
			}
			out = append(out, c)
			flush()
		case anselCombiningTab[c] != 0:
			marks = append(marks, anselCombiningTab[c])
		case anselSpacingTab[c] != 0:
			out = utf8.AppendRune(out, anselSpacingTab[c])
			flush()
		case c == 0x88 || c == 0x89:
			// non-sorting begin / end: no meaning outside a catalogue
		default:
			bad++
			out = utf8.AppendRune(out, utf8.RuneError)
			flush()
		}
	}
	bad += len(marks)
	return norm.NFC.String(string(out)), bad
}

// anselPlausible reports whether bytes declared as ANSEL look like ANSEL.
// Files written in a Windows code page under an ANSEL header are common, and
// the two can be told apart by what stands after a byte from 0xE0 up:
//
//   - In ANSEL it is a diacritic and comes before its letter, and the two
//     make a letter that exists: acute + o, caron + s, double acute + u.
//   - In a code page it is a letter itself (á, é, ö, ő). Read as ANSEL it
//     turns into a diacritic that hangs before a space or a line end, or on
//     a letter that cannot carry it (grave + r, from "ár"), or it is one of
//     the diacritics no European language uses, or no ANSEL byte at all
//     (every capital from É to Ű).
//
// The file is taken for ANSEL when nothing speaks against it, or when what
// speaks for it outweighs the rest four to one (real ANSEL files have the
// odd damaged byte too; the accents of Hungarian in ANSEL count four times
// because they cannot be anything else). A text with so few accented letters that every one
// happens to fit, such as a single "Két" (which would be "Kť"), is believed
// to be what its header says.
func anselPlausible(b []byte) bool {
	good, bad := 0, 0
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c < 0x80 {
			continue
		}
		switch {
		case anselCombiningTab[c] != 0:
			// The letter the diacritic belongs to, past any further
			// diacritics stacked on the same letter.
			j := i + 1
			for j < len(b) && anselCombiningTab[b[j]] != 0 {
				j++
			}
			next := byte(0)
			if j < len(b) {
				next = b[j]
			}
			switch {
			case c == 0xE2 && strings.IndexByte("aeiouyAEIOUY", next) >= 0,
				c == 0xEE && strings.IndexByte("ouOU", next) >= 0:
				// Acute + vowel and double acute + o or u. As code page
				// text these would be "âa" or "îo", which no language
				// writes, so each counts four times.
				good += 4
			case anselCommon[c] && (next < 0x80 && anselComposes[c][next] || anselSpacingTab[next] != 0):
				good++
			default:
				bad++
			}
			i = j - 1
		case anselSpacingTab[c] != 0 || c == 0x88 || c == 0x89:
			// could be either
		default:
			bad++
		}
	}
	return bad == 0 || bad*4 <= good
}

// anselCommon marks the diacritics that European languages use: hook above
// to circle above (0xE0-0xEA), double acute (0xEE), cedilla, ogonek and dot
// below (0xF0-0xF2). anselComposes says which ASCII letters each ANSEL
// diacritic forms a letter with.
var (
	anselCommon   [256]bool
	anselComposes [256][128]bool
)

func init() {
	for c := 0xE0; c <= 0xF2; c++ {
		anselCommon[c] = c <= 0xEA || c == 0xEE || c >= 0xF0
	}
	for c, mark := range anselCombining {
		for l := byte('A'); l <= 'z'; l++ {
			if l > 'Z' && l < 'a' {
				continue
			}
			composed := norm.NFC.String(string(rune(l)) + string(mark))
			anselComposes[c][l] = utf8.RuneCountInString(composed) == 1
		}
	}
}
