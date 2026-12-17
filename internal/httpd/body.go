package httpd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"unicode/utf8"
)

// MaxJSONBody is the most a JSON request body may hold: 256 KiB, far more
// than any form needs, little enough that a flood of bodies stays cheap.
const MaxJSONBody = 256 << 10

// CodeBodyIncomplete (400): the body ended early or could not be read (the
// connection broke, or the client was too slow).
const CodeBodyIncomplete = "body-incomplete"

// ReadJSON reads the request body into v, which must point to a struct (or
// a map). It is strict, because what it lets through ends up in the family's
// tree:
//
//   - at most MaxJSONBody bytes (413 body-too-large);
//   - valid UTF-8 and no half of a surrogate pair written as an escape
//     (400 invalid-utf8): both would be turned into U+FFFD further down
//     without anybody being told;
//   - exactly one JSON value, and that an object: nothing but white space
//     before and after it (400 invalid-json);
//   - no field that v does not have (400 invalid-json), so a misspelt field
//     is an error and not silently ignored. A field's name must be spelt
//     exactly as the route documents it ("rev", not "REV": encoding/json by
//     itself would take either);
//   - no name twice in one object (400 invalid-json): of two "rev" fields
//     encoding/json would silently use the last, and anything in front of
//     the server that reads the first would have seen another request.
//
// The error is an *Error to hand to WriteError. The Content-Type has been
// checked before a handler runs (see guardAPI).
func ReadJSON(w http.ResponseWriter, r *http.Request, v any) error {
	if r.ContentLength > MaxJSONBody {
		return &Error{Status: http.StatusRequestEntityTooLarge, Code: CodeBodyTooLarge}
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxJSONBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return &Error{Status: http.StatusRequestEntityTooLarge, Code: CodeBodyTooLarge}
		}
		return &Error{Status: http.StatusBadRequest, Code: CodeBodyIncomplete}
	}
	return DecodeJSON(data, v)
}

// DecodeJSON is ReadJSON for a body that is already in memory.
func DecodeJSON(data []byte, v any) error {
	if !utf8.Valid(data) || !surrogatesPaired(data) {
		return &Error{Status: http.StatusBadRequest, Code: CodeInvalidUTF8}
	}
	invalid := &Error{Status: http.StatusBadRequest, Code: CodeInvalidJSON}
	if trimmed := bytes.TrimLeft(data, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '{' {
		return invalid
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return invalid
	}
	// One value and nothing after it.
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return invalid
	}
	// The decoder has accepted the body, so it is well-formed and not
	// nested deeper than encoding/json allows. Now the names.
	names := json.NewDecoder(bytes.NewReader(data))
	if !exactNames(names, reflect.TypeOf(v)) {
		return invalid
	}
	return nil
}

// exactNames reads one JSON value from dec and reports whether every object
// in it names each of its members once, and, where the value is decoded into
// a struct, by exactly the name the struct gives the field. t is the type
// the value is decoded into; nil where that is not known (a member of a map
// with values of any type, a type that decodes itself), and then only the
// repetition is checked.
func exactNames(dec *json.Decoder, t reflect.Type) bool {
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return true // a string, a number, true, false or null
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && (t.Implements(jsonUnmarshaler) || reflect.PointerTo(t).Implements(jsonUnmarshaler)) {
		t = nil
	}
	switch delim {
	case '[':
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for dec.More() {
			if !exactNames(dec, elem) {
				return false
			}
		}
	case '{':
		var fields map[string]reflect.Type
		var elem reflect.Type
		switch {
		case t == nil:
		case t.Kind() == reflect.Struct:
			fields = map[string]reflect.Type{}
			structNames(t, fields)
		case t.Kind() == reflect.Map:
			elem = t.Elem()
		}
		seen := map[string]bool{}
		for dec.More() {
			tok, err := dec.Token()
			name, isName := tok.(string)
			if err != nil || !isName || seen[name] {
				return false
			}
			seen[name] = true
			member := elem
			if fields != nil {
				ft, known := fields[name]
				if !known {
					return false
				}
				member = ft
			}
			if !exactNames(dec, member) {
				return false
			}
		}
	}
	// The closing bracket.
	_, err = dec.Token()
	return err == nil
}

var jsonUnmarshaler = reflect.TypeFor[json.Unmarshaler]()

// structNames collects the JSON names of a struct's fields with their
// types, the way encoding/json names them: the name in the tag, the field's
// own name without one, the fields of an embedded struct as its own.
func structNames(t reflect.Type, into map[string]reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		tag, tagged := f.Tag.Lookup("json")
		name, _, _ := strings.Cut(tag, ",")
		if tag == "-" {
			continue
		}
		if f.Anonymous && (!tagged || name == "") {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				structNames(ft, into)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		into[name] = f.Type
	}
}

// surrogatesPaired reports whether every \uD800-\uDFFF escape inside a JSON
// string is half of a proper pair (high, then low). encoding/json accepts a
// lone half and decodes it as U+FFFD. The input need not be valid JSON: the
// decoder judges that; here only string contents are looked at.
func surrogatesPaired(data []byte) bool {
	inString := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if !inString {
			inString = c == '"'
			continue
		}
		switch c {
		case '"':
			inString = false
		case '\\':
			if i+1 >= len(data) {
				return true // cut off: not valid JSON anyway
			}
			i++
			if data[i] != 'u' {
				continue
			}
			u, ok := hex4(data, i+1)
			if !ok {
				continue // not valid JSON; the decoder says so
			}
			i += 4
			switch {
			case u >= 0xDC00 && u <= 0xDFFF:
				return false // a low half without its high half
			case u >= 0xD800 && u <= 0xDBFF:
				if i+2 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
					return false
				}
				low, ok := hex4(data, i+3)
				if !ok || low < 0xDC00 || low > 0xDFFF {
					return false
				}
				i += 6
			}
		}
	}
	return true
}

// hex4 reads four hexadecimal digits at data[at:].
func hex4(data []byte, at int) (rune, bool) {
	if at+4 > len(data) {
		return 0, false
	}
	var u rune
	for _, c := range data[at : at+4] {
		switch {
		case c >= '0' && c <= '9':
			u = u<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			u = u<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			u = u<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return u, true
}
