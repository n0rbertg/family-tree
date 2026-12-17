package i18n

import (
	"strings"
	"testing"
)

func TestCataloguesLoadAndHaveTheSameKeys(t *testing.T) {
	cats, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cats) != len(Langs()) {
		t.Fatalf("got %d catalogues, want %d", len(cats), len(Langs()))
	}
	base := cats[Default]
	if len(base) == 0 {
		t.Fatal("default catalogue is empty")
	}
	for _, lang := range Langs() {
		msgs := cats[lang]
		for key := range base {
			if _, ok := msgs[key]; !ok {
				t.Errorf("%s.json: missing key %q", lang, key)
			}
		}
		for key, val := range msgs {
			if _, ok := base[key]; !ok {
				t.Errorf("%s.json: key %q is not in %s.json", lang, key, Default)
			}
			if strings.TrimSpace(val) == "" {
				t.Errorf("%s.json: key %q has an empty text", lang, key)
			}
			if val != strings.TrimSpace(val) {
				t.Errorf("%s.json: key %q has leading or trailing space", lang, key)
			}
		}
	}
}

func TestT(t *testing.T) {
	if got := T(HU, "site.name"); got != "Családfa" {
		t.Errorf("T(hu, site.name) = %q", got)
	}
	if got := T(EN, "site.name"); got != "Family Tree" {
		t.Errorf("T(en, site.name) = %q", got)
	}
	if got := T("de", "site.name"); got != "Családfa" {
		t.Errorf("unknown language should fall back to Hungarian, got %q", got)
	}
	if got := T(EN, "no.such.key"); got != "no.such.key" {
		t.Errorf("missing key should come back as the key, got %q", got)
	}
}

func TestKeysSorted(t *testing.T) {
	keys := Keys()
	if len(keys) == 0 {
		t.Fatal("no keys")
	}
	for i := 1; i < len(keys); i++ {
		if keys[i-1] >= keys[i] {
			t.Fatalf("keys not sorted/unique at %d: %q, %q", i, keys[i-1], keys[i])
		}
	}
}

func TestParseRejectsBadCatalogues(t *testing.T) {
	bad := map[string]string{
		"duplicate key": `{"a": "x", "a": "y"}`,
		"nested object": `{"a": {"b": "x"}}`,
		"number value":  `{"a": 1}`,
		"null value":    `{"a": null}`,
		"array":         `["a"]`,
		"empty key":     `{"": "x"}`,
		"trailing data": `{"a": "x"} {"b": "y"}`,
		"truncated":     `{"a": "x"`,
		"empty":         ``,
	}
	for name, src := range bad {
		if _, err := parse([]byte(src)); err == nil {
			t.Errorf("%s: parse(%s) succeeded, want an error", name, src)
		}
	}
	got, err := parse([]byte(`{"a": "x", "b.c": "ő ű"}`))
	if err != nil || len(got) != 2 || got["b.c"] != "ő ű" {
		t.Errorf("good catalogue: got %v, %v", got, err)
	}
}
