// Package i18n holds the UI message catalogs. Vietnamese is the default and the source of truth;
// English falls back to Vietnamese for a missing key.
package i18n

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const (
	VI = "vi"
	EN = "en"
)

// Langs lists the supported languages, default first.
var Langs = []string{VI, EN}

//go:embed vi.json en.json runtime.en.json phrases.en.json messages.en.json messages.vi.json
var files embed.FS

type catalogs map[string]map[string]string

var server = catalogs{VI: load("vi.json"), EN: load("en.json")}

var runtimeEN = load("runtime.en.json")

var phrasesEN = load("phrases.en.json")

// Phrase translates Vietnamese text written in Go source (labels, notification titles, errors) and fills {0}, {1}...
// The Vietnamese text is its own key; a phrase missing from phrases.en.json stays Vietnamese.
func Phrase(lang, vi string, args ...any) string {
	if Normalize(lang) == EN {
		if en, ok := phrasesEN[vi]; ok {
			return Format(en, args...)
		}
	}
	return Format(vi, args...)
}

func load(name string) map[string]string {
	b, err := files.ReadFile(name)
	if err != nil {
		panic(err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		panic(fmt.Sprintf("i18n %s: %v", name, err))
	}
	return m
}

// Normalize maps any value to a supported language, Vietnamese when unknown.
func Normalize(lang string) string {
	if strings.EqualFold(strings.TrimSpace(lang), EN) {
		return EN
	}
	return VI
}

// T returns the message for key in lang with {0}, {1}... replaced by args.
func T(lang, key string, args ...any) string { return server.t(lang, key, args...) }

// Func returns T bound to lang, for use as a template function.
func Func(lang string) func(key string, args ...any) string {
	lang = Normalize(lang)
	return func(key string, args ...any) string { return T(lang, key, args...) }
}

func (c catalogs) t(lang, key string, args ...any) string {
	msg, ok := c[Normalize(lang)][key]
	if !ok {
		msg, ok = c[VI][key]
	}
	if !ok {
		return key
	}
	return Format(msg, args...)
}

// Format replaces {0}, {1}... in msg with args.
func Format(msg string, args ...any) string {
	if len(args) == 0 || !strings.Contains(msg, "{") {
		return msg
	}
	pairs := make([]string, 0, 2*len(args))
	for i, a := range args {
		pairs = append(pairs, "{"+strconv.Itoa(i)+"}", fmt.Sprint(a))
	}
	return strings.NewReplacer(pairs...).Replace(msg)
}

// Has reports whether key exists in the Vietnamese catalog.
func Has(key string) bool { _, ok := server[VI][key]; return ok }

// Keys returns every key of the Vietnamese catalog, sorted.
func Keys() []string {
	out := make([]string, 0, len(server[VI]))
	for k := range server[VI] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Runtime returns the runtime catalog for lang: Vietnamese source strings mapped to their translation, nil for Vietnamese.
func Runtime(lang string) map[string]string {
	if Normalize(lang) == EN {
		return runtimeEN
	}
	return nil
}

// RuntimeScriptName is the runtime file that installs the English runtime catalog as globalThis.TP_I18N.
const RuntimeScriptName = "i18n.en@1.js"

// Script returns JavaScript that sets globalThis.TP_I18N to the runtime catalog of lang.
func Script(lang string) []byte {
	b, err := json.Marshal(Runtime(lang))
	if err != nil {
		panic(err)
	}
	return append(append([]byte("globalThis.TP_I18N="), b...), ';', '\n')
}

// FromAcceptLanguage picks vi or en by the header's q-values, Vietnamese when neither is listed.
func FromAcceptLanguage(header string) string {
	best, bestQ := VI, 0.0
	for _, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
		if base != VI && base != EN {
			continue
		}
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				q = f
			}
		}
		if q > bestQ {
			best, bestQ = base, q
		}
	}
	return best
}

// ForRequest is the user's saved language when signed in, else the browser's Accept-Language, else Vietnamese.
func ForRequest(r *http.Request, userLang string) string {
	if userLang != "" {
		return Normalize(userLang)
	}
	return FromAcceptLanguage(r.Header.Get("Accept-Language"))
}

// PhraseList translates each phrase and joins them with ", ".
func PhraseList(lang string, vi []string) string {
	out := make([]string, len(vi))
	for i, s := range vi {
		out[i] = Phrase(lang, s)
	}
	return strings.Join(out, ", ")
}

// Message is an error whose text is a phrase, so the boundary can show it in the reader's language.
type Message struct {
	base error
	text string
	args []any
}

// Wrap returns base annotated with a Vietnamese phrase; errors.Is still finds base.
func Wrap(base error, text string, args ...any) error { return &Message{base, text, args} }

func (m *Message) Error() string { return m.In(VI) }

func (m *Message) Unwrap() error { return m.base }

// In renders the error in lang.
func (m *Message) In(lang string) string {
	msg := Phrase(lang, m.text, m.args...)
	if m.base == nil {
		return msg
	}
	return m.base.Error() + ": " + msg
}

// Localize renders err's catalog message in lang, or err.Error() when it carries none.
func Localize(err error, lang string) string {
	var m *Message
	if errors.As(err, &m) {
		return m.In(lang)
	}
	return LocalizeText(err.Error(), lang)
}
