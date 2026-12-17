// Package i18n holds the one message catalogue shared by the server and the
// frontend: hu.json and en.json, flat objects of "dotted.key": "text".
//
// Both files must have exactly the same keys (enforced by the tests here and,
// on the frontend side, by the TypeScript types in web/src/lib/i18n.ts).
// Hungarian is the default language.
package i18n

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// Lang is a supported interface language.
type Lang string

const (
	HU Lang = "hu"
	EN Lang = "en"

	// Default is used when nothing else decides the language.
	Default = HU
)

// Langs lists the supported languages, default first.
func Langs() []Lang { return []Lang{HU, EN} }

//go:embed hu.json en.json
var files embed.FS

// Catalogs maps each language to its messages.
type Catalogs map[Lang]map[string]string

var load = sync.OnceValues(func() (Catalogs, error) {
	out := make(Catalogs, len(Langs()))
	for _, lang := range Langs() {
		name := string(lang) + ".json"
		raw, err := files.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("i18n: %w", err)
		}
		msgs, err := parse(raw)
		if err != nil {
			return nil, fmt.Errorf("i18n: %s: %w", name, err)
		}
		out[lang] = msgs
	}
	return out, nil
})

// Load parses the embedded catalogues (once) and returns them.
func Load() (Catalogs, error) { return load() }

// T returns the message for key in lang. It falls back to the default
// language and finally to the key itself, so a missing text is visible but
// never breaks a page.
func T(lang Lang, key string) string {
	cats, err := Load()
	if err != nil {
		return key
	}
	if s, ok := cats[lang][key]; ok {
		return s
	}
	if s, ok := cats[Default][key]; ok {
		return s
	}
	return key
}

// Keys returns the sorted keys of the default catalogue.
func Keys() []string {
	cats, err := Load()
	if err != nil {
		return nil
	}
	keys := make([]string, 0, len(cats[Default]))
	for k := range cats[Default] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// parse reads one flat catalogue. Unlike json.Unmarshal into a map it rejects
// duplicate keys, nested values and non-string values, which are the usual
// results of a bad merge when several people add messages at once.
func parse(raw []byte) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("catalogue must be a JSON object")
	}
	msgs := make(map[string]string)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok || key == "" {
			return nil, fmt.Errorf("invalid key %v", tok)
		}
		if _, dup := msgs[key]; dup {
			return nil, fmt.Errorf("duplicate key %q", key)
		}
		tok, err = dec.Token()
		if err != nil {
			return nil, err
		}
		val, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("value of %q must be a string", key)
		}
		msgs[key] = val
	}
	if _, err := dec.Token(); err != nil { // closing brace
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the catalogue object")
	}
	return msgs, nil
}
