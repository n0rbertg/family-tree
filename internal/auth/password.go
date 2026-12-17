package auth

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

// Argon2Params are the cost parameters of an argon2id hash.
type Argon2Params struct {
	Time      uint32 // passes
	MemoryKiB uint32
	Threads   uint8
}

// DefaultArgon2 is RFC 9106's second recommendation with one thread: 64 MiB
// and three passes. The container has one CPU and 768 MB that it shares
// with the photo decoder, and only one hash runs at a time (see Service),
// so a hash costs 64 MiB for a fraction of a second, and only ever for a
// signed-in administrator.
var DefaultArgon2 = Argon2Params{Time: 3, MemoryKiB: 64 * 1024, Threads: 1}

const (
	argonSaltLen = 16
	argonKeyLen  = 32
	// Bounds for parameters read back from the state file, so that a
	// damaged or planted hash cannot make the server allocate gigabytes.
	argonMaxMemoryKiB = 256 * 1024
	argonMaxTime      = 16
	argonMaxThreads   = 8
)

func (p Argon2Params) check() error {
	if p.Time < 1 || p.Time > argonMaxTime || p.Threads < 1 || p.Threads > argonMaxThreads ||
		p.MemoryKiB < 8*uint32(p.Threads) || p.MemoryKiB > argonMaxMemoryKiB {
		return fmt.Errorf("auth: argon2 parameters out of range: %+v", p)
	}
	return nil
}

// normalizePassword puts a password into the form that is hashed: Unicode
// NFC, so that "ő" typed as one character on one keyboard and as two on
// another is the same password.
func normalizePassword(pw string) string { return norm.NFC.String(pw) }

// hashPassword returns the argon2id hash of a (normalised) password in PHC
// string form: $argon2id$v=19$m=65536,t=3,p=1$<salt>$<hash>.
func hashPassword(rnd io.Reader, p Argon2Params, pw string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := io.ReadFull(rnd, salt); err != nil {
		return "", fmt.Errorf("auth: no random numbers: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, p.Time, p.MemoryKiB, p.Threads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.MemoryKiB, p.Time, p.Threads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

var errBadHash = errors.New("auth: stored password hash cannot be read")

// parseHash takes a PHC string apart and checks the parameters.
func parseHash(phc string) (p Argon2Params, salt, key []byte, err error) {
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argon2.Version) {
		return p, nil, nil, errBadHash
	}
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		n, convErr := strconv.ParseUint(v, 10, 32)
		if !ok || convErr != nil {
			return p, nil, nil, errBadHash
		}
		switch k {
		case "m":
			p.MemoryKiB = uint32(n)
		case "t":
			p.Time = uint32(n)
		case "p":
			if n > argonMaxThreads {
				return p, nil, nil, errBadHash
			}
			p.Threads = uint8(n)
		default:
			return p, nil, nil, errBadHash
		}
	}
	if p.check() != nil {
		return p, nil, nil, errBadHash
	}
	b64 := base64.RawStdEncoding
	if salt, err = b64.DecodeString(parts[4]); err != nil || len(salt) < 8 || len(salt) > 64 {
		return p, nil, nil, errBadHash
	}
	if key, err = b64.DecodeString(parts[5]); err != nil || len(key) < 16 || len(key) > 64 {
		return p, nil, nil, errBadHash
	}
	return p, salt, key, nil
}

// verifyPassword reports whether pw (normalised) is the password of the
// hash. A hash that cannot be read matches nothing.
func verifyPassword(phc, pw string) bool {
	p, salt, key, err := parseHash(phc)
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, p.Time, p.MemoryKiB, p.Threads, uint32(len(key)))
	return subtle.ConstantTimeCompare(got, key) == 1
}

// argonDo runs fn while holding the one slot for password hashing. It gives
// up when the request is cancelled while waiting for the slot.
func (s *Service) argonDo(ctx context.Context, fn func()) error {
	select {
	case s.argonSem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.argonSem }()
	fn()
	return nil
}

// --- what a new password must be ------------------------------------------------------

// commonWords are stripped from a candidate before what is left of it is
// measured: a password made of them and a few digits is the first thing
// anybody tries. Lower case; with and without accents.
var commonWords = []string{
	"adminisztrátor", "adminisztrator", "administrator", "correcthorsebatterystaple",
	"familytree", "családfa", "csaladfa", "jelszavam", "password", "passwort", "changeme",
	"iloveyou", "szeretlek", "football", "trustno1", "welcome", "letmein", "default", "titkos",
	"jelszó", "jelszo", "család", "csalad", "family", "secret", "master", "monkey", "dragon",
	"hunter", "qwerty", "qwertz", "admin", "login", "hello", "titok", "asdf",
}

// keyRows are the rows of a keyboard (Hungarian and English layout) and the
// digits; four or more keys in a row, in either direction, count for nothing.
var keyRows = []string{"qwertzuiopőú", "qwertyuiop", "asdfghjkléáű", "íyxcvbnm", "zxcvbnm", "1234567890", "0123456789öüó"}

func reverse(r []rune) []rune {
	out := make([]rune, len(r))
	for i, c := range r {
		out[len(r)-1-i] = c
	}
	return out
}

// stripRuns blanks out, in place, every stretch of at least min runes of pw
// that also occurs in row.
func stripRuns(pw []rune, row []rune, min int) {
	for i := 0; i+min <= len(pw); {
		best := 0
		for j := range row {
			n := 0
			for i+n < len(pw) && j+n < len(row) && pw[i+n] == row[j+n] && pw[i+n] != ' ' {
				n++
			}
			if n > best {
				best = n
			}
		}
		if best >= min {
			for k := 0; k < best; k++ {
				pw[i+k] = ' '
			}
			i += best
		} else {
			i++
		}
	}
}

// CheckPassword says whether pw is acceptable as an admin password: at least
// MinPasswordLen characters, and not one of the obvious ones. context are
// words the password must not lean on (the account's name). The errors are
// ErrPasswordTooShort, ErrPasswordTooLong, ErrPasswordWeak and, for text
// with control characters or invalid UTF-8, ErrInvalid.
//
// "Obvious" means: fewer than five different characters; one block repeated
// ("abcabcabc…"); or fewer than six characters left once common words (also
// "jelszó", "családfa"), the context words, runs like "12345", "aaaa" or
// "fedcba" and keyboard rows like "qwertz" are taken out, with or without
// the blanks and punctuation in between. It is a sieve for
// the worst choices, not a strength meter: length is what protects, and the
// password is only ever asked from a signed-in administrator.
func CheckPassword(pw string, context ...string) error {
	if !utf8.ValidString(pw) {
		return invalid("password")
	}
	pw = normalizePassword(pw)
	for _, r := range pw {
		if unicode.IsControl(r) {
			return invalid("password")
		}
	}
	n := utf8.RuneCountInString(pw)
	switch {
	case n < MinPasswordLen:
		return ErrPasswordTooShort
	case n > MaxPasswordLen:
		return ErrPasswordTooLong
	}
	low := []rune(strings.ToLower(pw))

	distinct := map[rune]bool{}
	for _, r := range low {
		distinct[r] = true
	}
	if len(distinct) < 5 {
		return ErrPasswordWeak
	}
	for period := 1; period <= len(low)/2; period++ {
		repeats := true
		for i := period; i < len(low); i++ {
			if low[i] != low[i-period] {
				repeats = false
				break
			}
		}
		if repeats {
			return ErrPasswordWeak
		}
	}

	words := append([]string(nil), commonWords...)
	for _, c := range context {
		for _, w := range strings.Fields(strings.ToLower(norm.NFC.String(c))) {
			if utf8.RuneCountInString(w) >= 3 {
				words = append(words, w)
			}
		}
	}
	// Once as typed and once with everything but letters and digits taken
	// out, so that "p-a-s-s-w-o-r-d" and "jelszó 1 2 3 4" fare no better.
	squeezed := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, string(low))
	if leftover(string(low), words) < 6 || leftover(squeezed, words) < 6 {
		return ErrPasswordWeak
	}
	return nil
}

// leftover counts the characters of a lower-case password that are left
// when the words, runs of neighbouring or repeated characters and keyboard
// rows are taken out. Blanks do not count.
func leftover(pw string, words []string) int {
	for _, w := range words {
		pw = strings.ReplaceAll(pw, w, " ")
	}
	left := []rune(pw)
	// Runs of neighbours in the alphabet or among the digits, up or down,
	// and repeats of one character: three or more.
	for i := 0; i+2 < len(left); {
		step := left[i+1] - left[i]
		j := i + 1
		for j < len(left) && left[j] != ' ' && left[j]-left[j-1] == step {
			j++
		}
		if j-i >= 3 && step >= -1 && step <= 1 && left[i] != ' ' {
			for k := i; k < j; k++ {
				left[k] = ' '
			}
			i = j
		} else {
			i++
		}
	}
	for _, row := range keyRows {
		stripRuns(left, []rune(row), 4)
		stripRuns(left, reverse([]rune(row)), 4)
	}
	count := 0
	for _, r := range left {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	return count
}
