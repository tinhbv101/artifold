package i18n

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var vietnamese = regexp.MustCompile(`[ăâđêôơưáàảãạấầẩẫậắằẳẵặéèẻẽẹếềểễệíìỉĩịóòỏõọốồổỗộớờởỡợúùủũụứừửữựýỳỷỹỵĂÂĐÊÔƠƯÁÀẢÃẠẤẦẨẪẬẮẰẲẴẶÉÈẺẼẸẾỀỂỄỆÍÌỈĨỊÓÒỎÕỌỐỒỔỖỘỚỜỞỠỢÚÙỦŨỤỨỪỬỮỰÝỲỶỸỴ]`)

var locCall = regexp.MustCompile("\\bloc\\((?:'((?:[^'\\\\]|\\\\.)*)'|\"((?:[^\"\\\\]|\\\\.)*)\"|`((?:[^`\\\\]|\\\\.)*)`)")

var jsUnescape = strings.NewReplacer(`\\`, `\`, `\'`, `'`, `\"`, `"`, "\\`", "`", `\n`, "\n", `\t`, "\t")

func scriptFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, pat := range []string{"../runtimes/files/*.js", "../web/static/*.js"} {
		m, err := filepath.Glob(pat)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range m {
			if !strings.Contains(f, "d3@7") && !strings.HasSuffix(f, ".min.js") {
				out = append(out, f)
			}
		}
	}
	if len(out) < 50 {
		t.Fatalf("found only %d scripts", len(out))
	}
	return out
}

func read(t *testing.T, f string) string {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRuntimeCatalogMatchesTheScripts(t *testing.T) {
	used := map[string]bool{}
	for _, f := range scriptFiles(t) {
		for _, m := range locCall.FindAllStringSubmatch(read(t, f), -1) {
			used[jsUnescape.Replace(m[1]+m[2]+m[3])] = true
		}
	}
	for k := range used {
		if _, ok := runtimeEN[k]; !ok {
			t.Errorf("runtime.en.json lacks %q", k)
		}
	}
	for k := range runtimeEN {
		if !used[k] {
			t.Errorf("runtime.en.json has unused %q", k)
		}
	}
}

var placeholder = regexp.MustCompile(`\{\d+\}`)

func TestTranslationsKeepPlaceholders(t *testing.T) {
	check := func(name, vi, en string) {
		a, b := placeholder.FindAllString(vi, -1), placeholder.FindAllString(en, -1)
		if strings.Join(sorted(a), ",") != strings.Join(sorted(b), ",") {
			t.Errorf("%s: %q vs %q", name, vi, en)
		}
	}
	for k, vi := range server[VI] {
		check(k, vi, server[EN][k])
	}
	for vi, en := range runtimeEN {
		check("runtime", vi, en)
	}
	for vi, en := range phrasesEN {
		check("phrase", vi, en)
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

var scriptAllowed = []*regexp.Regexp{
	regexp.MustCompile(`VI_ALPHABET|VI_TONED|^\s*[ăâêôơưu]: '`),
	regexp.MustCompile(`/\[đĐ\]/|\[̀-ͯ\]`),
	regexp.MustCompile(`!/thay đổi/\.test`),
}

func TestNoHardCodedVietnameseInScripts(t *testing.T) {
	for _, f := range scriptFiles(t) {
		for i, line := range strings.Split(read(t, f), "\n") {
			rest := locCall.ReplaceAllString(line, "")
			if c := strings.Index(rest, "//"); c >= 0 && (c == 0 || strings.ContainsAny(rest[c-1:c], " \t;,{(")) {
				rest = rest[:c]
			}
			if t := strings.TrimSpace(rest); strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") {
				continue
			}
			if !vietnamese.MatchString(rest) || allowed(line) {
				continue
			}
			t.Errorf("%s:%d: Vietnamese outside loc(): %.120s", f, i+1, strings.TrimSpace(line))
		}
	}
}

func allowed(line string) bool {
	for _, re := range scriptAllowed {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

var templateAllowed = []string{">Tiếng Việt</option>"}

func TestNoHardCodedVietnameseInTemplates(t *testing.T) {
	files, err := filepath.Glob("../web/templates/*.html")
	if err != nil || len(files) < 30 {
		t.Fatalf("templates: %d, %v", len(files), err)
	}
	for _, f := range files {
		for i, line := range strings.Split(read(t, f), "\n") {
			for _, a := range templateAllowed {
				line = strings.ReplaceAll(line, a, "")
			}
			if vietnamese.MatchString(line) {
				t.Errorf("%s:%d: hard-coded Vietnamese: %.120s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
