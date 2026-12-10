# Content search

## Why

Search only matches page titles (a case-insensitive substring filter in Go, `pages.Service.List`). People remember what a page says, not what it is called. Web and both apps already send the query to the server (`q`), so a server-side change reaches every client without new app builds.

## Goals, non-goals

- Goal: the search box matches page titles and page content, Vietnamese without diacritics included ("kham buong" finds "khám buồng"), prefix matches ("thumb" finds "thumbnail").
- Goal: results stay scoped to the current tab and to pages the user can open, exactly as today; title matches rank before content-only matches; each content hit carries a short snippet with the match marked.
- Non-goal: searching inside binary files, images or PDFs; search across tabs; query syntax (AND/OR/quotes).
- Anti-goal: a search must never reveal a page, or a snippet of one, that the user cannot open.

## Approaches (user picked A; user also chose to keep SQLite over moving to Postgres)

- **A. SQLite FTS5 table (chosen).** `tokenize = "unicode61 remove_diacritics 2"`, verified with the bundled modernc driver. One row per page: title, body.
- B. Scan files per query: slow as pages grow, no snippets.
- C. External engine (Meilisearch): another service to run, unneeded at this size.

## Design

- Table `page_search(page_id UNINDEXED, title, body)` (FTS5, migration 6). Body capped at 200 KB of text per page.
- Body text:
  - Plain pages: the current version's `.html`/`.htm` files with tags, `<script>`, `<style>` and comments removed and entities decoded; `.md` and `.txt` as is. Other files skipped.
  - Live pages: board item text, sheet cell values (raw input as shown), design artboard text (tags stripped) and design comment text.
- Updated:
  - after every committed version (create, new version, restore) — same place the thumbnail hook fires;
  - after live edits, debounced per page (at most once every 5 s, last edit wins);
  - on rename (title);
  - backfill at startup for pages without a row;
  - row deleted when the page is purged. Trashed pages keep their row (Trash tab is searchable).
- Indexing runs off the request path (a small worker); a request never waits for it.
- Query: the user's text is split into terms; each term becomes a quoted prefix query (`"term"*`), all terms ANDed; FTS syntax in user input is never passed through. Empty query = no search, as today.
- List: the tab's SQL stays the access filter; matched page IDs are joined against it. Order: pinned first as today is replaced, when searching, by title-match first, then bm25 rank; without a query nothing changes.
- API: pages in a search result gain optional `snippet` (plain text, match wrapped in a marker the client renders; ≤ ~160 chars). Web list shows it under the title, escaped, match in `<mark>`.

## Constraints

- No new dependencies (HTML text via `golang.org/x/net/html` only if already in go.mod; otherwise a tokenizer from the standard library).
- Comments English, short. No real domains/IPs/emails.

## Left to the builder

- Exact snippet marker format in the API, worker shape, how live kinds expose their text (a `Text(records)` func per kind is fine).
