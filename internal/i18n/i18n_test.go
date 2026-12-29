package i18n

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTLooksUpAndInterpolates(t *testing.T) {
	vi := map[string]string{"a.hello": "Xin chào {0}, còn {1}", "a.only": "Chỉ tiếng Việt"}
	en := map[string]string{"a.hello": "Hello {0}, {1} left"}
	c := catalogs{VI: vi, EN: en}
	if got := c.t(EN, "a.hello", "Lan", 3); got != "Hello Lan, 3 left" {
		t.Fatalf("en = %q", got)
	}
	if got := c.t(VI, "a.hello", "Lan", 3); got != "Xin chào Lan, còn 3" {
		t.Fatalf("vi = %q", got)
	}
	if got := c.t(EN, "a.only"); got != "Chỉ tiếng Việt" {
		t.Fatalf("en falls back to vi, got %q", got)
	}
	if got := c.t("fr", "a.only"); got != "Chỉ tiếng Việt" {
		t.Fatalf("unknown lang uses vi, got %q", got)
	}
	if got := c.t(EN, "a.missing"); got != "a.missing" {
		t.Fatalf("missing key = %q", got)
	}
}

func TestCatalogsHaveTheSameKeys(t *testing.T) {
	for k := range server[VI] {
		if _, ok := server[EN][k]; !ok {
			t.Errorf("key %q is in vi.json but not en.json", k)
		}
	}
	for k := range server[EN] {
		if _, ok := server[VI][k]; !ok {
			t.Errorf("key %q is in en.json but not vi.json", k)
		}
	}
}

func TestCatalogsHaveNoKeyTwice(t *testing.T) {
	files, err := filepath.Glob("*.json")
	if err != nil || len(files) < 6 {
		t.Fatalf("catalogs = %v %v", files, err)
	}
	for _, f := range files {
		dec, seen := json.NewDecoder(strings.NewReader(read(t, f))), map[string]bool{}
		if _, err := dec.Token(); err != nil {
			t.Fatal(err)
		}
		for dec.More() {
			key, err := dec.Token()
			var value string
			if err = errors.Join(err, dec.Decode(&value)); err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			if k := key.(string); seen[k] {
				t.Errorf("%s has %q twice", f, k)
			} else {
				seen[k] = true
			}
		}
	}
}

func TestCatalogValuesAreNotEmpty(t *testing.T) {
	for lang, m := range server {
		for k, v := range m {
			if v == "" {
				t.Errorf("%s %q is empty", lang, k)
			}
		}
	}
}

func TestFromAcceptLanguage(t *testing.T) {
	for h, want := range map[string]string{
		"":                        VI,
		"en-US,en;q=0.9":          EN,
		"vi-VN,vi;q=0.9,en;q=0.8": VI,
		"fr-FR,en;q=0.5":          EN,
		"fr-FR,de;q=0.5":          VI,
		"en;q=0.3,vi;q=0.8":       VI,
		"EN-gb":                   EN,
		"en;q=0, vi":              VI,
		"*":                       VI,
	} {
		if got := FromAcceptLanguage(h); got != want {
			t.Errorf("%q -> %q, want %q", h, got, want)
		}
	}
}

func TestRequestLanguagePrecedence(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Language", "en-US")
	if got := ForRequest(r, ""); got != EN {
		t.Fatalf("signed out with en browser = %q", got)
	}
	if got := ForRequest(r, VI); got != VI {
		t.Fatalf("user setting vi must win over Accept-Language, got %q", got)
	}
	r.Header.Set("Accept-Language", "vi")
	if got := ForRequest(r, EN); got != EN {
		t.Fatalf("user setting en must win, got %q", got)
	}
	r.Header.Del("Accept-Language")
	if got := ForRequest(r, ""); got != VI {
		t.Fatalf("default = %q", got)
	}
}

func TestNormalize(t *testing.T) {
	if Normalize("en") != EN || Normalize("EN") != EN || Normalize("vi") != VI || Normalize("xx") != VI || Normalize("") != VI {
		t.Fatal("normalize")
	}
}
