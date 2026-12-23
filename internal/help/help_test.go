package help

import (
	"bytes"
	"encoding/json"
	"html"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"teampages/internal/i18n"
	"teampages/internal/live/doc"
)

func TestEveryListedArticleExistsAndEveryFileIsListed(t *testing.T) {
	listed := map[string]bool{}
	for _, a := range areas {
		if !i18n.Has("help.area_" + a.key) {
			t.Errorf("area %q has no name in the catalog", a.key)
		}
		for _, slug := range a.slugs {
			if listed[slug] {
				t.Errorf("%s is listed twice", slug)
			}
			listed[slug] = true
			if a, ok := Get(i18n.VI, slug, true); !ok || a.Title == "" || len(a.Nodes) == 0 {
				t.Errorf("%s: missing or empty Vietnamese article", slug)
			}
			if a, _ := Get(i18n.EN, slug, true); a.Fallback || a.Title == "" || len(a.Nodes) == 0 {
				t.Errorf("%s: missing or empty English article", slug)
			}
		}
	}
	for _, lang := range i18n.Langs {
		files, err := fs.Glob(files, "articles/"+lang+"/*.md")
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if slug := strings.TrimSuffix(filepath.Base(f), ".md"); !listed[slug] {
				t.Errorf("%s is in no area", f)
			}
		}
	}
}

func eachSource(t *testing.T, fn func(lang, name, src string)) {
	t.Helper()
	for _, lang := range i18n.Langs {
		names, err := fs.Glob(files, "articles/"+lang+"/*.md")
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			b, err := files.ReadFile(n)
			if err != nil {
				t.Fatal(err)
			}
			fn(lang, n, string(b))
		}
	}
}

var privateData = map[string]*regexp.Regexp{
	"email":  regexp.MustCompile(`[\w.+-]+@[\w-]+\.\w+`),
	"IP":     regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`),
	"URL":    regexp.MustCompile(`https?://\S+`),
	"domain": regexp.MustCompile(`(?i)\b[\w-]+\.(com|net|org|io|dev|vn|app|co|inc|ai|me|cloud|xyz|info)\b`),
	"link":   regexp.MustCompile(`\]\(`),
}

func TestArticlesHoldNoRealAddressesOrLinks(t *testing.T) {
	eachSource(t, func(_, name, src string) {
		for _, ok := range []string{"draw.io"} {
			src = strings.ReplaceAll(src, ok, "")
		}
		for what, re := range privateData {
			if m := re.FindString(src); m != "" {
				t.Errorf("%s holds a %s: %q", name, what, m)
			}
		}
	})
}

var (
	tagText  = regexp.MustCompile(`>([^<>]+)<`)
	attrText = regexp.MustCompile(`(?:aria-label|title|placeholder)="([^"]+)"`)
	action   = regexp.MustCompile(`\{\{[^}]*\}\}`)
	mobile   = map[string]bool{"Sign in with Google": true}
)

func uiLabels(t *testing.T, lang string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	add := func(s string) { out[strings.TrimSpace(html.UnescapeString(s))] = true }
	read := func(p string) []byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	catalog := func(name string) map[string]string {
		m := map[string]string{}
		if err := json.Unmarshal(read("../i18n/"+name), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, v := range catalog(lang + ".json") {
		add(v)
	}
	for _, name := range []string{"runtime.en.json", "phrases.en.json"} {
		for vi, en := range catalog(name) {
			if lang == i18n.EN {
				add(en)
			} else {
				add(vi)
			}
		}
	}
	templates, err := filepath.Glob("../web/templates/*.html")
	if err != nil || len(templates) == 0 {
		t.Fatalf("templates: %v", err)
	}
	for _, p := range append(templates, "../../extension/options.html", "../../extension/popup.html") {
		src := action.ReplaceAllString(string(read(p)), "<>")
		for _, re := range []*regexp.Regexp{tagText, attrText} {
			for _, m := range re.FindAllStringSubmatch(src, -1) {
				add(m[1])
			}
		}
	}
	return out
}

func TestBoldTextIsAnExactUILabel(t *testing.T) {
	labels := map[string]map[string]bool{}
	for _, lang := range i18n.Langs {
		labels[lang] = uiLabels(t, lang)
	}
	eachSource(t, func(lang, name, src string) {
		for _, b := range doc.FromMarkdown(src) {
			runs := b.Runs
			for _, row := range b.Rows {
				runs = append(runs, slices.Concat(row...)...)
			}
			for _, r := range runs {
				if r.B == 1 && !labels[lang][strings.TrimSpace(r.T)] && !mobile[r.T] {
					t.Errorf("%s: %q is not a label of the %s UI", name, r.T, lang)
				}
			}
		}
	})
}

func TestSearchIgnoresAccentsAndPutsTitlesFirst(t *testing.T) {
	plain, accented := Search(i18n.VI, "bang tinh", false), Search(i18n.VI, "BẢNG TÍNH", false)
	if len(plain) == 0 || len(plain) != len(accented) || plain[0].Slug != accented[0].Slug {
		t.Fatalf("plain %v, accented %v", plain, accented)
	}
	if plain[0].Slug != "sheet" && plain[0].Slug != "sheet-advanced" {
		t.Errorf("first hit = %+v", plain[0])
	}
	if got := Search(i18n.VI, "zzqqxx", false); len(got) != 0 {
		t.Errorf("nonsense matched %v", got)
	}
	if got := Search(i18n.VI, "   ", false); len(got) != 0 {
		t.Errorf("blank matched %v", got)
	}
}

func TestAdminArticlesAreHiddenFromOthers(t *testing.T) {
	var admin []string
	for _, a := range areas {
		if a.admin {
			admin = append(admin, a.slugs...)
		}
	}
	if len(admin) == 0 {
		t.Fatal("no admin articles")
	}
	for _, slug := range admin {
		if _, ok := Get(i18n.VI, slug, false); ok {
			t.Errorf("%s opens for a member", slug)
		}
		a, ok := Get(i18n.VI, slug, true)
		if !ok {
			t.Errorf("%s does not open for an admin", slug)
		}
		if slices.ContainsFunc(Search(i18n.VI, a.Title, false), func(h Hit) bool { return h.Slug == slug }) {
			t.Errorf("%s is found by a member", slug)
		}
		if !slices.ContainsFunc(Search(i18n.VI, a.Title, true), func(h Hit) bool { return h.Slug == slug }) {
			t.Errorf("%s is not found by an admin", slug)
		}
	}
	for _, s := range Sections(i18n.VI, false) {
		for _, a := range s.Articles {
			if slices.Contains(admin, a.Slug) {
				t.Errorf("%s is listed for a member", a.Slug)
			}
		}
	}
}

func TestMissingEnglishFallsBackToVietnamese(t *testing.T) {
	arts := parseAll(map[string]map[string]string{i18n.VI: {"x": "# Xin chào\n\nNội dung"}, i18n.EN: {}})
	a := pick(arts, i18n.EN, "x")
	if a.Title != "Xin chào" || !a.Fallback {
		t.Fatalf("fallback = %+v", a)
	}
	if pick(arts, i18n.VI, "x").Fallback {
		t.Error("Vietnamese is marked as a fallback")
	}
}

func TestParseGroupsListsAndGivesHeadingsIDs(t *testing.T) {
	a := parse("# Tiêu đề\n\nMở đầu\n\n## Các bước\n\n1. Một\n2. Hai\n\n- a\n- b\n\n## Các bước\n\n| A | B |\n|---|---|\n| 1 | 2 |")
	if a.Title != "Tiêu đề" {
		t.Fatalf("title = %q", a.Title)
	}
	var kinds []string
	for _, n := range a.Nodes {
		kinds = append(kinds, n.Kind)
	}
	if want := []string{"paragraph", "heading", "number", "bullet", "heading", "table"}; !slices.Equal(kinds, want) {
		t.Fatalf("kinds = %v", kinds)
	}
	if len(a.Nodes[2].Items) != 2 || len(a.Nodes[5].Items) != 0 || len(a.Nodes[5].Rows) != 2 {
		t.Errorf("nodes = %+v", a.Nodes)
	}
	if len(a.TOC) != 2 || a.TOC[0].ID != "cac-buoc" || a.TOC[1].ID != "cac-buoc-2" || a.TOC[0].Text != "Các bước" {
		t.Errorf("toc = %+v", a.TOC)
	}
}

func TestNodesEscapeWhenRendered(t *testing.T) {
	a := parse("# T\n\n<script>alert(1)</script> **<b>x</b>** `<i>`")
	var b bytes.Buffer
	if err := template.Must(template.New("").Parse(`{{range .Nodes}}{{range .Runs}}{{.T}}{{end}}{{end}}`)).Execute(&b, a); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "<") || !strings.Contains(b.String(), "&lt;script&gt;") {
		t.Fatalf("rendered %s", b.String())
	}
}

func TestArticlesWithoutEnglishHaveAnEnglishTitle(t *testing.T) {
	for _, s := range Sections(i18n.EN, true) {
		for _, a := range s.Articles {
			if a.Fallback && a.Title == articles[i18n.VI][a.Slug].Title {
				t.Errorf("%s: no English title for %q in phrases.en.json", a.Slug, a.Title)
			}
		}
	}
}
