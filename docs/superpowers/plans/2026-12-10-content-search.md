# Content Search Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development. Steps use checkbox (`- [ ]`) syntax.

**Goal:** The page search matches titles and content (diacritic-insensitive, prefix), scoped to the tab and the user's access, with snippets.

**Architecture:** New package `internal/search` owns text extraction, the FTS5 table access and a debounced indexing worker. `internal/pages` calls it on new versions, renames and purge; live kinds expose their text; `pages.Service.List` uses it when a query is given; API and web show snippets.

**Spec:** docs/superpowers/specs/2026-12-10-content-search-design.md

## Global Constraints

- SQLite FTS5, `tokenize = "unicode61 remove_diacritics 2"`, migration 6; body ≤ 200 KB text per page.
- User text never reaches FTS syntax raw: each term → `"term"*` (inner quotes doubled), ANDed.
- A search never returns or snippets a page the user cannot open in that tab.
- No new Go modules. Comments English, one line, why only. No real domains/IPs/emails. Do not commit, stage or push.

## Review Focus

1. FTS injection: queries like `a OR b`, `"`, `*`, `NEAR(`, `title:x`, `-x`, `^x` must not error or change semantics.
2. A page shared with user A must not appear (or leak a snippet) for user B searching the same words.
3. Trash tab search works; purge removes the row.
4. Huge or binary-ish HTML (10 MB, no closing tags, `<script>` with `</` inside strings) does not hang or blow memory.
5. Rapid live edits (100/s) index at most once per 5 s per page and never block the edit request.

---

### Task 1: `internal/search` — extraction, index, query

**Files:** Create `internal/db/migrate_6.sql` (+ register in db.go), `internal/search/text.go`, `internal/search/index.go`, tests.

**Produces:**
- `func HTMLText(r io.Reader, max int) string` — visible text, tags/script/style/comments dropped, entities decoded, whitespace collapsed, stops at `max` bytes.
- `type Index struct{...}`; `func New(db *sql.DB) *Index`
- `func (ix *Index) Put(ctx, pageID, title, body string) error` (upsert), `SetTitle(ctx, pageID, title)`, `Delete(ctx, pageID)`, `Has(ctx, pageID) (bool, error)`
- `type Hit struct{ PageID string; TitleMatch bool; Snippet string; Rank float64 }`
- `func (ix *Index) Search(ctx, query string, limit int) ([]Hit, error)` — empty/whitespace query → nil, nil.
- `func MatchQuery(user string) string` — the safe FTS expression (exported for tests).
- Snippet: plain text, match wrapped in `\x02…\x03` (control chars that never occur in indexed text — strip them from input), ≤ ~160 chars, from the body; empty when only the title matched.

- [ ] Tests first: `TestHTMLText` (script/style/comments removed, entities, nested, unclosed, max cap, a 10 MB input finishes fast), `TestMatchQuery` (every Review Focus #1 input), `TestSearchVietnamese` ("kham buong" → "khám buồng"), `TestSearchPrefix`, `TestTitleMatchFlag`, `TestSnippetMarked`, `TestPutReplaces`, `TestDelete`.
- [ ] Implement; `go vet ./... && go test ./internal/search ./internal/db`.

### Task 2: Wiring — indexing hooks, live text, list, API, web

**Files:** `internal/pages/service.go` (+test), live kinds (`internal/live` board, `internal/live/sheet`, `internal/live/design`) text funcs (+tests), `cmd/teampages/main.go`, `internal/api/pages.go` (+test), `internal/web/pages.go`, `internal/web/templates/_page_rows.html`, `internal/web/tailwind.css` (+ `make css`).

**Consumes:** Task 1.

- Indexer worker in `internal/search` or main: `Enqueue(pageID)` dedupes; renders the page's text from its current version files (plain) or live records (live kinds), with a per-page debounce of 5 s for live edits; runs off the request path; stops on shutdown.
- Hooks: after a committed version (reuse `OnNewVersion`-style hook — add a second subscriber or a fan-out, do not break thumbnails), after rename, after purge (delete row), after a successful live `Apply` (debounced). Backfill at startup for pages with no row, after the server listens.
- `List` with a non-empty query: run `Search`, keep only IDs that pass the tab's SQL filter for this user (do the join in SQL: `p.id IN (...)` with placeholders, or a temp table), order title matches first then rank; return snippets alongside (e.g. `Page.Snippet string`).
- API: `snippet` field (string, omitted when empty), marker chars converted to `<<`/`>>`? No — keep `\x02`/`\x03` out of JSON: send `snippet` plain and `snippet_match: [start,end]` byte offsets of the first match. Web: render escaped snippet with the match in `<mark>` via the template (no raw HTML from data).

- [ ] Tests first: page shared with A not returned for B (Review Focus #2); trash search + purge (#3); live apply burst indexes once per 5 s and Apply latency unaffected (#5, fake clock); rename reindexes title; API snippet fields; web list shows `<mark>` and escapes `<script>` in snippet text.
- [ ] Implement; `go vet ./... && go test ./... && node --test internal/runtimes/*.mjs && make css`.
