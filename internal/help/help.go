// Package help holds the help center: short Markdown articles built into the binary, grouped by area.
package help

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"teampages/internal/i18n"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
)

//go:embed articles
var files embed.FS

type area struct {
	key   string
	admin bool
	slugs []string
}

var areas = []area{
	{key: "start", slugs: []string{"getting-started", "create-page", "templates", "settings", "passkeys", "devices"}},
	{key: "organize", slugs: []string{"organize", "bulk", "tree", "search", "search-files", "versions", "trash", "review-day", "lock", "copy", "broken-links"}},
	{key: "share", slugs: []string{"share", "access-requests", "change-owner", "public-link", "guests", "workspaces"}},
	{key: "kinds", slugs: []string{"board", "board-diagrams", "board-workshop", "sheet", "sheet-advanced", "design", "doc", "doc-blocks", "doc-present", "doc-suggestions", "doc-drafts", "doc-shared", "find-replace", "tasks", "timeline", "workload", "time-log", "form", "form-pages-files", "form-approvals", "form-quiz", "db", "dashboard"}},
	{key: "together", slugs: []string{"my-work", "team-calendar", "events", "meeting-time", "daily-report", "time-off", "goals", "reading-paths", "decisions", "glossary", "comments", "notifications", "reminders", "history", "reviews", "read-confirm", "attachments"}},
	{key: "connect", slugs: []string{"import-export", "sites", "automations", "webhooks", "calendar", "forges", "notion"}},
	{key: "ai", slugs: []string{"ai", "ask", "mcp"}},
	{key: "apps", slugs: []string{"extension", "mobile", "offline"}},
	{key: "admin", admin: true, slugs: []string{"admin-members", "admin-groups", "admin-channels", "admin-storage", "admin-status", "admin-backup-check"}},
}

// Article is one help page in one language.
type Article struct {
	Slug, Area, Title string
	Nodes             []Node
	TOC               []Heading
	// Fallback is set when the reader asked for another language and gets the Vietnamese text.
	Fallback bool
	text     string
}

// Node is a block ready to render; consecutive list items of one kind share a node.
type Node struct {
	Kind, ID string
	Runs     []doc.Run
	Items    [][]doc.Run
	Rows     [][][]doc.Run
}

// Heading is an entry of the "on this page" list.
type Heading struct{ ID, Text string }

// Section is an area with its articles in reading order.
type Section struct {
	Key      string
	Articles []Article
}

// Hit is a search result.
type Hit struct{ Slug, Title, Snippet string }

var articles = parseAll(sources())

func sources() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, lang := range i18n.Langs {
		out[lang] = map[string]string{}
		names, err := fs.Glob(files, "articles/"+lang+"/*.md")
		if err != nil {
			panic(err)
		}
		for _, n := range names {
			b, err := files.ReadFile(n)
			if err != nil {
				panic(err)
			}
			out[lang][strings.TrimSuffix(path.Base(n), ".md")] = string(b)
		}
	}
	return out
}

func parseAll(src map[string]map[string]string) map[string]map[string]Article {
	out := map[string]map[string]Article{}
	for lang, bySlug := range src {
		out[lang] = map[string]Article{}
		for slug, md := range bySlug {
			a := parse(md)
			a.Slug = slug
			out[lang][slug] = a
		}
	}
	return out
}

func pick(all map[string]map[string]Article, lang, slug string) Article {
	if a, ok := all[lang][slug]; ok {
		return a
	}
	a := all[i18n.VI][slug]
	a.Fallback = lang != i18n.VI
	a.Title = i18n.Phrase(lang, a.Title)
	return a
}

func parse(md string) Article {
	blocks := doc.FromMarkdown(md)
	var a Article
	if len(blocks) > 0 && blocks[0].Type == "heading" && blocks[0].Level == 1 {
		a.Title, blocks = doc.PlainText(blocks[0].Runs), blocks[1:]
	}
	var text []string
	used := map[string]int{}
	for _, b := range blocks {
		text = append(text, plain(b))
		if n := len(a.Nodes); (b.Type == "bullet" || b.Type == "number") && n > 0 && a.Nodes[n-1].Kind == b.Type {
			a.Nodes[n-1].Items = append(a.Nodes[n-1].Items, b.Runs)
			continue
		}
		node := Node{Kind: b.Type, Runs: b.Runs, Rows: b.Rows}
		switch b.Type {
		case "bullet", "number":
			node.Runs, node.Items = nil, [][]doc.Run{b.Runs}
		case "heading":
			node.ID = anchor(doc.PlainText(b.Runs), used)
			a.TOC = append(a.TOC, Heading{node.ID, doc.PlainText(b.Runs)})
		}
		a.Nodes = append(a.Nodes, node)
	}
	a.text = strings.Join(text, " ")
	return a
}

func plain(b doc.Block) string {
	parts := []string{doc.PlainText(b.Runs)}
	for _, row := range b.Rows {
		for _, cell := range row {
			parts = append(parts, doc.PlainText(cell))
		}
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

var notAnchor = regexp.MustCompile(`[^a-z0-9]+`)

func anchor(text string, used map[string]int) string {
	id := strings.Trim(notAnchor.ReplaceAllString(pages.FoldVietnamese(text), "-"), "-")
	used[id]++
	if n := used[id]; n > 1 {
		return fmt.Sprintf("%s-%d", id, n)
	}
	return id
}

// Sections lists the areas the reader may see; admin adds the administration area.
func Sections(lang string, admin bool) []Section {
	lang = i18n.Normalize(lang)
	var out []Section
	for _, ar := range areas {
		if ar.admin && !admin {
			continue
		}
		s := Section{Key: ar.key}
		for _, slug := range ar.slugs {
			a := pick(articles, lang, slug)
			a.Slug, a.Area = slug, ar.key
			s.Articles = append(s.Articles, a)
		}
		out = append(out, s)
	}
	return out
}

// Get returns an article; an admin article exists only for admins.
func Get(lang, slug string, admin bool) (Article, bool) {
	for _, s := range Sections(lang, admin) {
		for _, a := range s.Articles {
			if a.Slug == slug {
				return a, a.Title != ""
			}
		}
	}
	return Article{}, false
}

const maxQueryRunes = 100

// Search finds the articles holding every word of q, ignoring case and accents, title matches first.
func Search(lang, q string, admin bool) []Hit {
	if utf8.RuneCountInString(q) > maxQueryRunes {
		q = string([]rune(q)[:maxQueryRunes])
	}
	var titled, other []Hit
	for _, s := range Sections(lang, admin) {
		for _, a := range s.Articles {
			snippet, inTitle, ok := pages.MatchText(a.Title, a.text, q)
			switch h := (Hit{a.Slug, a.Title, snippet}); {
			case !ok:
			case inTitle:
				titled = append(titled, h)
			default:
				other = append(other, h)
			}
		}
	}
	return append(titled, other...)
}
