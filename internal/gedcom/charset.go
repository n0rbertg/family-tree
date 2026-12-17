package gedcom

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// Character sets Import converts from. The names are what a Repair with
// code RepairCharset carries in Detail.
const (
	charsetUTF8    = "UTF-8"
	charsetUTF16LE = "UTF-16LE"
	charsetUTF16BE = "UTF-16BE"
	charsetANSEL   = "ANSEL"
	charset1250    = "Windows-1250"
	charset1252    = "Windows-1252"
	charsetLatin2  = "ISO-8859-2"
)

// declaredClass is what the HEAD.CHAR line of a file claims.
type declaredClass int

const (
	declNone    declaredClass = iota // no CHAR line, or ASCII / ANSI / unknown
	declUTF8                         // UTF-8, UNICODE
	declANSEL                        // ANSEL
	decl1250                         // Windows-1250
	decl1252                         // Windows-1252, ISO-8859-1
	declLatin2                       // ISO-8859-2
	declForeign                      // DOS and Macintosh code pages: not decoded
)

func classifyDeclared(char string) declaredClass {
	c := strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '_' || r == '\t' {
			return -1
		}
		return unicode.ToUpper(r)
	}, char)
	switch {
	case c == "":
		return declNone
	case strings.HasPrefix(c, "UTF") || c == "UNICODE":
		return declUTF8
	case c == "ANSEL":
		return declANSEL
	case strings.Contains(c, "1250"):
		return decl1250
	case strings.Contains(c, "1252") || strings.Contains(c, "88591") || c == "LATIN1" || c == "IBMWINDOWS":
		return decl1252
	case strings.Contains(c, "88592") || c == "LATIN2":
		return declLatin2
	case strings.HasPrefix(c, "IBM") || strings.Contains(c, "DOS") || strings.HasPrefix(c, "MAC") ||
		c == "OEM" || strings.Contains(c, "437") || strings.Contains(c, "850") || strings.Contains(c, "852"):
		return declForeign
	}
	return declNone // ASCII, ANSI and anything unknown: decided by the bytes
}

// sniffed is what a first look at the header of an 8-bit file finds.
type sniffed struct {
	char      string // HEAD.CHAR as written, trimmed
	hungarian bool   // HEAD.LANG says Hungarian
}

// sniffHeader reads CHAR and LANG from the first record of an 8-bit file
// without decoding it: both lines are ASCII in every supported character set.
func sniffHeader(raw []byte) sniffed {
	const window = 32 << 10
	if len(raw) > window {
		raw = raw[:window]
	}
	var out sniffed
	records := 0
	for len(raw) > 0 {
		end := bytes.IndexAny(raw, "\r\n")
		var line []byte
		if end < 0 {
			line, raw = raw, nil
		} else {
			line, raw = raw[:end], raw[end+1:]
		}
		f := bytes.Fields(line)
		if len(f) < 2 {
			continue
		}
		if string(f[0]) == "0" {
			records++
			if records > 1 {
				break
			}
			continue
		}
		if string(f[0]) != "1" || len(f) < 3 {
			continue
		}
		switch strings.ToUpper(string(f[1])) {
		case "CHAR", "CHARACTER":
			if out.char == "" {
				out.char = string(bytes.Join(f[2:], []byte(" ")))
			}
		case "LANG", "LANGUAGE":
			l := strings.ToLower(string(f[2]))
			if l == "hungarian" || l == "magyar" || l == "hu" {
				out.hungarian = true
			}
		}
	}
	return out
}

// decodeText turns the bytes of a file into UTF-8 text and records what it
// did. It never fails on bad bytes (they become U+FFFD); the only error is
// a header that names a character set this package does not know while the
// text is not UTF-8.
func decodeText(raw []byte, rep *repairLog) (string, error) {
	// Byte order marks.
	switch {
	case bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}):
		rep.add(RepairBOM, 0, "")
		body := raw[3:]
		if !utf8.Valid(body) {
			var n, line int
			body, n, line = mendSplitChars(body, utf8Tail, utf8Joins)
			rep.addN(RepairSplitChars, line, "", n)
		}
		text, bad := decodeUTF8(body)
		rep.addN(RepairInvalidBytes, 0, "", bad)
		return text, nil
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}):
		return decodeUTF16(raw[2:], false, rep), nil
	case bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		return decodeUTF16(raw[2:], true, rep), nil
	}
	// UTF-16 without a byte order mark: every other byte of the ASCII
	// structure ("0 HEAD") is zero.
	if le, be := looksUTF16(raw); le {
		return decodeUTF16(raw, false, rep), nil
	} else if be {
		return decodeUTF16(raw, true, rep), nil
	}

	if isASCII(raw) {
		return string(raw), nil
	}
	head := sniffHeader(raw)
	decl := classifyDeclared(head.char)

	// UTF-8, whatever the header says: text in a code page or in ANSEL is
	// practically never valid UTF-8 by accident. Characters that a line
	// wrap cut in two are put back together first: left as they are, each
	// half counts as damage, and in a small file they are enough to make
	// the text look like a code page.
	utf := raw
	split, splitLine := 0, 0
	sequences, invalid := utf8Stats(raw)
	if invalid > 0 {
		utf, split, splitLine = mendSplitChars(raw, utf8Tail, utf8Joins)
		if split > 0 {
			sequences, invalid = utf8Stats(utf)
		}
	}
	if invalid == 0 || sequences > 0 && (decl == declUTF8 && invalid <= sequences || invalid*8 <= sequences) {
		if decl != declUTF8 && decl != declNone {
			rep.add(RepairCharsetMismatch, 0, head.char+" -> "+charsetUTF8)
		}
		rep.addN(RepairSplitChars, splitLine, "", split)
		// With invalid > 0 this is UTF-8 with a little damage.
		text, bad := decodeUTF8(utf)
		rep.addN(RepairInvalidBytes, 0, "", bad)
		return text, nil
	}

	var used string
	var text string
	var bad int
	ansel := raw
	split, splitLine = 0, 0
	if decl == declANSEL {
		// The same cut in ANSEL: the diacritic on one line, its letter on
		// the CONC line after it.
		ansel, split, splitLine = mendSplitChars(raw, anselTail, anselJoins)
	}
	switch {
	case decl == declANSEL && anselPlausible(ansel):
		used = charsetANSEL
		rep.addN(RepairSplitChars, splitLine, "", split)
		text, bad = decodeANSEL(ansel)
	case decl == declForeign:
		return "", &CharsetError{Declared: head.char}
	case decl == declLatin2:
		used = charsetLatin2
		text, bad = decodeTable(raw, &tabLatin2)
	default:
		used = guessCodePage(raw, decl, head.hungarian)
		switch used {
		case charset1250:
			text, bad = decodeTable(raw, &tab1250)
		case charsetLatin2:
			text, bad = decodeTable(raw, &tabLatin2)
		default:
			text, bad = decodeTable(raw, &tab1252)
		}
		if decl == declUTF8 || decl == declANSEL || decl == decl1250 && used != charset1250 ||
			decl == decl1252 && used != charset1252 {
			rep.add(RepairCharsetMismatch, 0, head.char+" -> "+used)
		}
	}
	rep.add(RepairCharset, 0, used)
	rep.addN(RepairInvalidBytes, 0, "", bad)
	return text, nil
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// utf8Stats counts well-formed multi-byte sequences and bytes that are not
// part of one.
func utf8Stats(b []byte) (sequences, invalid int) {
	for i := 0; i < len(b); {
		if b[i] < 0x80 {
			i++
			continue
		}
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size <= 1 {
			invalid++
			i++
			continue
		}
		sequences++
		i += size
	}
	return sequences, invalid
}

// decodeUTF8 replaces every byte that is not part of a well-formed sequence
// by U+FFFD and counts them.
func decodeUTF8(b []byte) (text string, bad int) {
	if utf8.Valid(b) {
		return string(b), 0
	}
	out := make([]byte, 0, len(b)+16)
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size <= 1 {
			bad++
			out = utf8.AppendRune(out, utf8.RuneError)
			i++
			continue
		}
		out = append(out, b[i:i+size]...)
		i += size
	}
	return string(out), bad
}

// looksUTF16 detects UTF-16 without a byte order mark from the zero bytes
// between the ASCII characters at the start of the file.
func looksUTF16(raw []byte) (le, be bool) {
	n := len(raw)
	if n > 512 {
		n = 512
	}
	n &^= 1
	if n < 4 {
		return false, false
	}
	var zeroEven, zeroOdd int
	for i := 0; i < n; i += 2 {
		if raw[i] == 0 {
			zeroEven++
		}
		if raw[i+1] == 0 {
			zeroOdd++
		}
	}
	pairs := n / 2
	switch {
	case zeroOdd*2 >= pairs && zeroEven*8 <= pairs:
		return true, false
	case zeroEven*2 >= pairs && zeroOdd*8 <= pairs:
		return false, true
	}
	return false, false
}

func decodeUTF16(b []byte, bigEndian bool, rep *repairLog) string {
	name := charsetUTF16LE
	if bigEndian {
		name = charsetUTF16BE
	}
	rep.add(RepairCharset, 0, name)
	bad := 0
	if len(b)%2 == 1 {
		bad++
		b = b[:len(b)-1]
	}
	unit := func(i int) rune {
		if bigEndian {
			return rune(b[i])<<8 | rune(b[i+1])
		}
		return rune(b[i+1])<<8 | rune(b[i])
	}
	out := make([]byte, 0, len(b)/2+len(b)/8)
	for i := 0; i < len(b); i += 2 {
		u := unit(i)
		switch {
		case u >= 0xD800 && u < 0xDC00:
			if i+3 < len(b) {
				if lo := unit(i + 2); lo >= 0xDC00 && lo < 0xE000 {
					out = utf8.AppendRune(out, 0x10000+(u-0xD800)<<10+(lo-0xDC00))
					i += 2
					continue
				}
			}
			bad++
			out = utf8.AppendRune(out, utf8.RuneError)
		case u >= 0xDC00 && u < 0xE000:
			bad++
			out = utf8.AppendRune(out, utf8.RuneError)
		default:
			out = utf8.AppendRune(out, u)
		}
	}
	rep.addN(RepairInvalidBytes, 0, "", bad)
	return string(out)
}

// Single-byte tables: the rune for every byte, U+FFFD where the code page
// defines none.
var tab1250, tab1252, tabLatin2 [256]rune

// Bytes that tell the two Windows code pages apart.
var (
	differs [256]bool // the code pages disagree about this byte
	foreign [256]bool // a letter (read as 1250) that Hungarian does not use
	undef50 [256]bool // undefined in 1250 only
	undef52 [256]bool // undefined in 1252 only
	// The bytes of ő ű Ő Ű in 1250, which are õ û Õ Û in 1252.
	huOnly = [4]byte{0xF5, 0xFB, 0xD5, 0xDB}
	// The other Hungarian letters, the same in both: á é í ó ö ú ü and capitals.
	huShared = [14]byte{0xE1, 0xE9, 0xED, 0xF3, 0xF6, 0xFA, 0xFC, 0xC1, 0xC9, 0xCD, 0xD3, 0xD6, 0xDA, 0xDC}
)

func init() {
	fill := func(tab *[256]rune, cm *charmap.Charmap) {
		for i := range tab {
			r := cm.DecodeByte(byte(i))
			if i >= 0x80 && r >= 0x80 && r <= 0x9f {
				r = utf8.RuneError // a position the code page leaves empty
			}
			tab[i] = r
		}
	}
	fill(&tab1250, charmap.Windows1250)
	fill(&tab1252, charmap.Windows1252)
	fill(&tabLatin2, charmap.ISO8859_2)
	hungarian := map[int]bool{}
	for _, b := range huOnly {
		hungarian[int(b)] = true
	}
	for _, b := range huShared {
		hungarian[int(b)] = true
	}
	for i := 0x80; i < 0x100; i++ {
		a, b := tab1250[i], tab1252[i]
		differs[i] = a != b
		foreign[i] = a != utf8.RuneError && unicode.IsLetter(a) && !hungarian[i]
		undef50[i] = a == utf8.RuneError && b != utf8.RuneError
		undef52[i] = b == utf8.RuneError && a != utf8.RuneError
	}
}

func decodeTable(b []byte, tab *[256]rune) (text string, bad int) {
	out := make([]byte, 0, len(b)+len(b)/8)
	for _, c := range b {
		if c < 0x80 {
			out = append(out, c)
			continue
		}
		r := tab[c]
		if r == utf8.RuneError {
			bad++
		}
		out = utf8.AppendRune(out, r)
	}
	return string(out), bad
}

// hungarianWords are common Hungarian given names, surnames and place words
// as they are spelt in BOTH Windows code pages: apart from ő and ű, every
// Hungarian letter has the same byte in 1250 and 1252. Finding several of
// them in a file is strong evidence that the text is Hungarian, and then
// the bytes F5/FB/D5/DB are ő/ű/Ő/Ű (1250), not õ/û/Õ/Û (1252).
var hungarianWords = [][]byte{
	[]byte("Istv\xE1n"), []byte("J\xE1nos"), []byte("L\xE1szl\xF3"), []byte("J\xF3zsef"),
	[]byte("S\xE1ndor"), []byte("Gy\xF6rgy"), []byte("Mih\xE1ly"), []byte("Erzs\xE9bet"),
	[]byte("M\xE1ria"), []byte("Zsuzsanna"), []byte("Katalin"), []byte("Ilona"),
	[]byte("Ferenc"), []byte("Gyula"), []byte("Lajos"), []byte("B\xE9la"),
	[]byte("Zolt\xE1n"), []byte("Tam\xE1s"), []byte("P\xE9ter"), []byte("Andr\xE1s"),
	[]byte("G\xE1bor"), []byte("K\xE1roly"), []byte("Julianna"), []byte("Borb\xE1la"),
	[]byte("Ter\xE9z"), []byte("Roz\xE1lia"), []byte("Margit"), []byte("Piroska"),
	[]byte("Kov\xE1cs"), []byte("Szab\xF3"), []byte("Horv\xE1th"), []byte("T\xF3th"),
	[]byte("Nagy"), []byte("Varga"), []byte("Moln\xE1r"), []byte("N\xE9meth"),
	[]byte("Farkas"), []byte("Balogh"), []byte("Tak\xE1cs"), []byte("Juh\xE1sz"),
	[]byte("M\xE9sz\xE1ros"), []byte("Ol\xE1h"), []byte("R\xE1cz"), []byte("Fekete"),
	[]byte("Szil\xE1gyi"), []byte("T\xF6r\xF6k"), []byte("Feh\xE9r"), []byte("Bal\xE1zs"),
	[]byte("Budapest"), []byte("Magyarorsz\xE1g"), []byte("megye"), []byte("Debrecen"),
	[]byte("Szeged"), []byte("Miskolc"), []byte("P\xE9cs"), []byte("v\xE1rmegye"),
	[]byte("sz\xFClet"), []byte("hal\xE1l"), []byte("h\xE1zass\xE1g"), []byte("temet"),
}

// guessCodePage decides between Windows-1250, Windows-1252 and ISO-8859-2
// for 8-bit text that is neither UTF-8 nor ANSEL. Windows programs label
// the first two "ANSI", and older ones write the third without saying so.
//
// Most Hungarian letters (á é í ó ö ú ü) have the same byte in both Windows
// code pages; the difference that matters is ő/ű (1250) against õ/û (1252)
// on the same bytes, plus the letters of the neighbouring languages (č ř ł)
// against western ones (è ø ³). The rules, in order:
//
//  1. Nothing in the file differs between the two: it does not matter.
//  2. The header says Windows-1250.
//  3. A byte that only one of the two defines settles it.
//  4. The text is Hungarian -> Windows-1250. It is Hungarian when the
//     header says so (LANG Hungarian); or when at least five different
//     common Hungarian words occur; or when the ő/ű bytes occur, are not
//     outnumbered by letters Hungarian does not have (French à è ç,
//     Portuguese ã, Spanish ñ, Scandinavian å ø), and there is one more
//     hint: three or more of them, a Hungarian word, or the digraph sz/zs.
//  5. The text is Czech, Slovak, Polish, Croatian or Romanian ->
//     Windows-1250. See centralScore for what counts as a sign of that.
//  6. Otherwise Windows-1252.
//
// Unless the header says Windows-1250, the result is then checked against
// ISO-8859-2, which has the Hungarian letters on the same bytes as 1250 but
// š ž ť and their capitals elsewhere (see looksLatin2).
//
// Known limits: Estonian, which has õ next to ö and ü and nothing else, is
// taken for Hungarian. ISO-8859-2 text whose only letter outside the
// Hungarian ones is Š (or only Ž, or only š) is read as a Windows code
// page, because "©" in front of a word is more likely than that.
func guessCodePage(raw []byte, decl declaredClass, langHungarian bool) string {
	sample := raw
	if len(sample) > 1<<20 {
		sample = sample[:1<<20]
	}
	used, decided := guessWindows(raw, sample, decl, langHungarian)
	if decl != decl1250 && looksLatin2(sample, decided && used == charset1250) {
		return charsetLatin2
	}
	return used
}

// latin2Evidence are the bytes looksLatin2 counts.
const latin2Evidence = "\xA9\xAE\xA6\xAC\xB9\xBE\xBB\xB6\xB1"

// guessWindows is the decision between the two Windows code pages. decided
// is false when the answer is only the fallback.
func guessWindows(raw, sample []byte, decl declaredClass, langHungarian bool) (used string, decided bool) {
	var hu, other int
	var any, only50, only52 bool
	var count [256]int
	for _, c := range raw {
		count[c]++
	}
	for i := 0x80; i < 0x100; i++ {
		if count[i] == 0 {
			continue
		}
		if differs[i] {
			any = true
		}
		if undef52[i] {
			only50 = true
		}
		if undef50[i] {
			only52 = true
		}
		if foreign[i] {
			other += count[i]
		}
	}
	for _, b := range huOnly {
		hu += count[b]
	}
	fallback := charset1252
	if decl == decl1250 {
		fallback = charset1250
	}
	switch {
	case !any:
		return fallback, false
	case decl == decl1250:
		return charset1250, true
	case only50 && !only52:
		return charset1250, true
	case only52 && !only50:
		return charset1252, true
	case langHungarian:
		return charset1250, true
	}
	words := 0
	for _, w := range hungarianWords {
		if bytes.Contains(sample, w) {
			words++
			if words >= 5 {
				return charset1250, true
			}
		}
	}
	if hu > 0 && hu >= other {
		if hu >= 3 || words >= 1 {
			return charset1250, true
		}
		for _, d := range []string{"sz", "Sz", "SZ", "zs", "Zs", "ZS"} {
			if bytes.Contains(sample, []byte(d)) {
				return charset1250, true
			}
		}
	}
	if central, western := centralScore(sample); central >= 2 && central > western {
		return charset1250, true
	}
	return charset1252, false
}

// wordByte reports whether c is a letter in both Windows code pages.
func wordByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		return true
	case c >= 0xC0:
		return c != 0xD7 && c != 0xF7 // × ÷
	case c == 0x8A, c == 0x8C, c == 0x8E, c == 0x9A, c == 0x9C, c == 0x9E, c == 0x9F:
		return true
	}
	return false
}

// vowelByte: a vowel, plain or with an accent that is on the same byte in
// both code pages (á é í ó ú ý ä ö ü).
func vowelByte(c byte) bool {
	switch c | 0x20 { // lower case, for ASCII and for 0xC0-0xDF alike
	case 'a', 'e', 'i', 'o', 'u', 'y', 0xE1, 0xE9, 0xED, 0xF3, 0xFA, 0xFD, 0xE4, 0xF6, 0xFC:
		return true
	}
	return false
}

// centralScore weighs the signs that 8-bit text is in a Central European
// language (central) against the signs that it is western (western). It
// looks at the bytes on which the two Windows code pages disagree and at
// what stands next to them, because the neighbours are what tells the
// readings apart:
//
//   - ł ą ş ľ ż and Ł Ą Ş Ż Ľ are ³ ¹ º ¾ ¿ and £ ¥ ª ¯ ¼ in 1252. Inside
//     a word they are letters ("Wałęsa"); after a digit or alone they are
//     the signs ("1¼", "nº 5", "Mª", "¿Qué?").
//   - č (è): French è is followed by a consonant ("mère", "Lefèvre");
//     č by a vowel ("Čapek", "Vlček") or it ends the word after one
//     ("Kováč", "Petrovič").
//   - ř (ø): ř stands next to a vowel, ideally an accented one ("Jiří",
//     "Dvořák", "Kovář"); Scandinavian ø is a vowel between consonants
//     ("Bjørn", "født").
//   - ě ů (ì ù) inside a word: Italian and French have them at the end
//     ("lunedì", "où").
//   - ň (ò) after a vowel ("Plzeň"); Italian ò follows a consonant.
//   - ń (ñ): Spanish ñ is followed by a vowel ("Muñoz"), ń by a consonant
//     or the end of the word ("Kamiński", "Poznań").
//   - ć (æ) ending a word after i ("Petrović").
//   - ă (ã) before a consonant other than s ("Bălan"); Portuguese ã is
//     followed by o, e, s or nothing.
//   - à å Å ç are western: ŕ ĺ Ĺ are rare, and ç is not used at all.
//
// ő and ű (õ û) are left to the Hungarian rules.
func centralScore(b []byte) (central, western int) {
	at := func(i int) byte {
		if i < 0 || i >= len(b) {
			return 0
		}
		return b[i]
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for i, c := range b {
		if c < 0xA0 {
			continue
		}
		prev, next := at(i-1), at(i+1)
		switch c {
		case 0xB3, 0xB9, 0xBA, 0xBE, 0xBF: // ł ą ş ľ ż
			switch {
			case wordByte(prev) && wordByte(next):
				central += 2
			case wordByte(prev) && c == 0xB3: // "Paweł", "Michał"
				central++
			case wordByte(prev) && c != 0xBA: // could be "mają" or a footnote¹
			default:
				western++
			}
		case 0xA3, 0xA5, 0xAA, 0xAF, 0xBC: // Ł Ą Ş Ż Ľ
			if wordByte(next) && !digit(prev) {
				central += 2
			} else {
				western++
			}
		case 0xE8: // č
			switch {
			case vowelByte(next):
				central++
			case !wordByte(next) && (prev == 'i' || prev == 'a' || prev == 0xE1 || prev == 0xED):
				central++
			default:
				western++
			}
		case 0xC8: // Č
			if next >= 'a' && next <= 'z' || next >= 0xE0 {
				central++
			}
		case 0xF8: // ř
			switch {
			case next == 0xE1 || next == 0xE9 || next == 0xED:
				central += 2
			case vowelByte(prev) && (vowelByte(next) || !wordByte(next)):
				central++
			case wordByte(prev) && !vowelByte(prev) && !vowelByte(next):
				western++
			case wordByte(prev) && next != 'y' && next != 'i' && vowelByte(next):
				central++ // "Přemysl"; "øy" and "øi" are Norwegian
			}
		case 0xD8: // Ř
			switch {
			case next == 'y' || next == 'i':
			case vowelByte(next):
				central++
			case wordByte(next):
				western++
			}
		case 0xEC, 0xF9: // ě ů
			if wordByte(prev) && wordByte(next) {
				central++
			}
		case 0xF2: // ň
			switch {
			case vowelByte(prev) && prev != 'u':
				central++
			case wordByte(prev):
				western++
			}
		case 0xF1: // ń
			switch {
			case wordByte(prev) && vowelByte(next):
				western++
			case wordByte(prev):
				central++
			}
		case 0xE6: // ć
			switch {
			case prev == 'i' && !wordByte(next):
				central += 2
			case wordByte(prev) && wordByte(next):
				western++
			}
		case 0xE3: // ă
			switch {
			case next == 'o' || next == 'e' || next == 's':
				western++
			case wordByte(prev) && wordByte(next) && !vowelByte(next):
				central++
			}
		case 0xD0: // Đ
			if !wordByte(prev) && next >= 'a' && next <= 'z' {
				central++
			}
		case 0xE0, 0xE5, 0xC5, 0xE7, 0xC7: // à å Å ç Ç
			western++
		}
	}
	return central, western
}

// looksLatin2 reports whether 8-bit text is ISO-8859-2 rather than a
// Windows code page. The two share the Hungarian letters; what differs is
// where š ž ť ś ź and their capitals are. In ISO-8859-2 they are on bytes
// that the Windows pages use for signs (or, for two of them, for letters
// that stand elsewhere in a word):
//
//	byte      A9  AE  A6  AC  B9  BE  BB  B6  B1
//	8859-2    Š   Ž   Ś   Ź   š   ž   ť   ś   ą
//	1250      ©   ®   ¦   ¬   ą   ľ   »   ¶   ±
//
// and the bytes 0x80 to 0x9F, where Windows has them (and its quotation
// marks and dashes), are not used at all. So the text is ISO-8859-2 when
//
//   - it has no byte from 0x80 to 0x9F,
//   - the bytes above stand where a letter would (a capital in front of a
//     letter, š and ž starting a word, the others after a letter) more
//     often than where a sign would, and
//   - that is more than a "©" in front of a name or a footnote mark in
//     front of its text: two different ones of these bytes stand like
//     letters, or, when the text is known to be Central European
//     (central), the same one twice.
func looksLatin2(b []byte, central bool) bool {
	letter := func(c byte) bool {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
			return true
		case c >= 0xC0:
			return c != 0xD7 && c != 0xF7
		}
		switch c {
		case 0xA1, 0xA3, 0xA5, 0xA6, 0xA9, 0xAA, 0xAB, 0xAC, 0xAE, 0xAF,
			0xB1, 0xB3, 0xB5, 0xB6, 0xB9, 0xBA, 0xBB, 0xBC, 0xBE, 0xBF:
			return true
		}
		return false
	}
	var asLetter [256]int
	sign := 0
	for i, c := range b {
		if c < 0x80 {
			continue
		}
		if c < 0xA0 {
			return false
		}
		var prev, next byte
		if i > 0 {
			prev = b[i-1]
		}
		if i+1 < len(b) {
			next = b[i+1]
		}
		switch c {
		case 0xA9, 0xAE, 0xA6, 0xAC: // Š Ž Ś Ź
			if letter(next) && !(prev >= '0' && prev <= '9') {
				asLetter[c]++
			} else {
				sign++
			}
		case 0xB9, 0xBE: // š ž; ą ľ in 1250, which do not start a word
			if !letter(prev) && !(prev >= '0' && prev <= '9') && letter(next) {
				asLetter[c]++
			}
		case 0xBB: // ť; » in 1250
			if letter(prev) && letter(next) {
				asLetter[c]++
			} else {
				sign++
			}
		case 0xB6, 0xB1: // ś ą; ¶ ± in 1250
			if letter(prev) {
				asLetter[c]++
			} else {
				sign++
			}
		case 0xAB: // Ť, but far more often «
			sign++
		}
	}
	kinds, total := 0, 0
	for i := 0; i < len(latin2Evidence); i++ {
		if n := asLetter[latin2Evidence[i]]; n > 0 {
			kinds++
			total += n
		}
	}
	if total == 0 || total <= sign {
		return false
	}
	return kinds >= 2 || central && total >= 2
}
