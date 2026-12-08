# Page Runtimes (`_rt`) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Artifold serves shared, versioned page runtimes (Data, Docs, Slides) at `/t/<token>/_rt/<file>` so a page opts
into a type with one include line.

**Architecture:** A new `internal/runtimes` package embeds the runtime files (`embed.FS`). The content handler routes the
reserved `_rt/` prefix to it before page files, for member and public tokens. Uploads may not use `_rt/`. MCP notes and
README document the include lines. The 4 migrated dashboards are republished on `_rt`.

**Tech Stack:** Go 1.27 stdlib (`embed`, `io/fs`, `net/http`), plain browser JS (no build step), d3 v7 (vendored file),
`node --test` for the pure JS helpers.

**Spec:** `docs/superpowers/specs/2026-12-08-page-runtimes-design.md`

## Global Constraints

- Served names, exact: `d3@7.js`, `dash@1.js`, `dash@1.css`, `docs@1.js`, `docs@1.css`, `slides@1.js`, `slides@1.css`.
- Route: `/t/{token}/_rt/{name}`; checked before page files; any valid token (member or public); unknown name → plain 404;
  invalid token → 403 like page files.
- Headers on success: Content-Type from extension (`text/javascript; charset=utf-8`, `text/css; charset=utf-8`),
  `Cache-Control: public, max-age=31536000, immutable`. GET/HEAD only (existing check).
- Uploads: a path starting with `_rt/` after top-folder stripping is rejected with `ErrInvalid` and message containing
  `_rt` (same rule and wording style as `_data`).
- Viewer iframes in `view.html` and `public.html` get `allow="fullscreen"`; `_page_rows.html` thumbnails unchanged.
- Viewer-facing runtime messages in Vietnamese. Code comments in English, short.
- No git commits by any agent: leave the working tree; the user commits. No deploy without the user's go-ahead.
- No new Go dependencies; no JS bundler.

## Review Focus

- `_rt/../index.html`, `_rt/`, `_rt/sub/x.js`, `_rt/D3@7.js` → 404, never a page file or directory listing.
- A page that uploaded `_rt/dash@1.js` before this change must still get the embedded runtime (route checked first).
- CSV with quoted commas, `""` escapes, newlines inside quotes, CRLF line ends and a UTF-8 BOM parses to the right rows.
- Notion row with a date range (`{start,end}`), a dashed relation id, and a null prop reshapes as the loaders expect.
- Slides with a `#n` beyond the slide count or `#0` clamps to a valid slide; a deck with no `<section>` does not throw.

---

### Task 1: Serve `_rt/` from embedded files

**Files:**
- Create: `internal/runtimes/runtimes.go`, `internal/runtimes/files/` (placeholder `d3@7.js` copied in Task 2; for now one
  test fixture is enough — create `files/docs@1.css` with a one-line comment so the embed is non-empty)
- Create: `internal/content/runtime_test.go`
- Modify: `internal/content/handler.go` (route), `internal/pages/files.go:67` (reserve), `internal/pages/files_test.go`

**Interfaces:**
- Produces: `runtimes.Serve(w http.ResponseWriter, r *http.Request, name string)` — writes the file or `http.NotFound`.
- Produces: `runtimes.Names() []string` — sorted served names (used by tests and MCP notes check).

- [ ] **Step 1: Write failing tests** in `internal/content/runtime_test.go`, reusing `dataEnv`-style setup with a page dir
  that contains a file `_rt/docs@1.css` with body `page` (shadow attempt):
  - `TestRuntimeServedForMemberAndPublic`: GET `/t/<tok(false)>/_rt/docs@1.css` and `<tok(true)>` → 200, body ≠ `page`,
    `Content-Type` starts with `text/css`, `Cache-Control` == `public, max-age=31536000, immutable`.
  - `TestRuntimeUnknownNames`: for `_rt/`, `_rt/nope.js`, `_rt/../index.html`, `_rt/sub/x.js`, `_rt/DOCS@1.css` → 404.
  - `TestRuntimeBadToken`: `/t/garbage/_rt/docs@1.css` → 403.
  - In `internal/pages/files_test.go`, extend the reserved-folder table: `_rt/x.js` and `site/_rt/x.js` (top folder
    stripped) → `ErrInvalid` mentioning `_rt`; `sub/_rt/x.js` → allowed.
- [ ] **Step 2: Run** `go test ./internal/content/ ./internal/pages/` — expect FAIL (404/200 mismatches, no `_rt` error).
- [ ] **Step 3: Implement.** `runtimes.go`: `//go:embed files` into an `embed.FS`; `Serve` looks the name up with
  `fs.Sub(..., "files")` only if `fs.ValidPath(name)` and the name has no `/`; sets Content-Type via `mime.TypeByExtension`
  and the cache header; serves with `http.ServeContent`. In `handler.go`, after token verification and before `isData`
  file serving, cut prefix `_rt/` and call `runtimes.Serve`. In `files.go`, extend the reserved check to `_rt/`.
- [ ] **Step 4: Run** `go test ./...` — expect PASS.

### Task 2: Data runtime (`d3@7.js`, `dash@1.js`, `dash@1.css`)

**Files:**
- Create: `internal/runtimes/files/d3@7.js` (copy of `/private/tmp/claude-501/s/786965024329/scratchpad/dl-d3/package/dist/d3.min.js`)
- Create: `internal/runtimes/files/dash@1.js` from `/private/tmp/claude-501/s/786965024329/scratchpad/migrate/dash/shim.js`
- Create: `internal/runtimes/files/dash@1.css` from the `THEME` string in `/private/tmp/claude-501/s/786965024329/scratchpad/migrate/dash/build.py`
- Create: `internal/runtimes/dash_test.mjs`

**Interfaces:**
- Consumes: Task 1 route.
- Produces: `window.dash` API per spec; test hooks `dash._parseCSV(text) -> object[]` and `dash._toMcp(row) -> object`.
- Page include order: `<link rel="stylesheet" href="_rt/dash@1.css">`, `window.DASH_SOURCES = {...}`, `_rt/d3@7.js`,
  `_rt/dash@1.js`; markup inside `<div id="dash-root">`.

- [ ] **Step 1: Write failing tests** in `dash_test.mjs` (`node:test`, load the file with `node:vm` into a context with
  stub `window`, `document` (`readyState: 'complete'`, `querySelectorAll` → `[]`, `getElementById` → `null`, `body: {}`, `baseURI: 'https://c.test/t/tok/index.html'`), `location`
  (`pathname: '/t/tok/index.html'`), `ResizeObserver` stub, `fetch` stub):
  - `parseCSV('﻿a,b\r\n1,"x, ""y"""\r\n2,"l1\nl2"\n')` deep-equals `[{a:'1',b:'x, "y"'},{a:'2',b:'l1\nl2'}]`.
  - `_toMcp({id:'p', url:'https://www.notion.so/T-abc', props:{D:{start:'2026-12-01',end:'2026-12-03'}, R:['12345678-1234-1234-1234-123456789abc'], N:null, S:'2026-12-05T08:00'}})`
    has `date:D:start` `2026-12-01`, `date:D:end` `2026-12-03`, `R` = `['https://www.notion.so/12345678123412341234123456789abc']`,
    no `N` key, `date:S:start` `2026-12-05T08:00`.
  - A `{csv:'t.csv'}` source with `fetch` returning that CSV ends with `dash.data('t').status === 'ok'` and 2 rows.
- [ ] **Step 2: Run** `node --test internal/runtimes/` — expect FAIL (file missing).
- [ ] **Step 3: Implement** `dash@1.js` from the shim: drop nothing from its API; add the `{csv}` source (fetch relative to
  `document.baseURI`, parse, status `error` with Vietnamese message on failure); expose `_parseCSV`, `_toMcp`.
  `dash@1.css` = the build.py `THEME` block unchanged.
- [ ] **Step 4: Run** `node --test internal/runtimes/` and `go test ./...` — expect PASS.

### Task 3: Docs runtime (`docs@1.css`, `docs@1.js`)

**Files:** replace placeholder `internal/runtimes/files/docs@1.css`; create `docs@1.js`; create sample
`docs/examples/runtime-docs/index.html` (used for the browser check, not served by the app).

**Interfaces:** markup per spec (`<article>`, optional `<nav data-toc></nav>`, `<aside class="note|tip|warn">`).

- [ ] **Step 1:** Write the sample page exercising: h1–h3, a long table, `pre/code`, three callout kinds, `figure`, and
  `<nav data-toc>`.
- [ ] **Step 2: Implement** CSS (Artifold paper look: warm neutrals, serif headings, ~70ch measure, light/dark, print hides
  `nav[data-toc]` anchors) and JS: slug `id`s for `h2`/`h3` (unique, keep existing ids), `#` hover anchor, fill the TOC as a
  nested list of links.
- [ ] **Step 3: Verify** by publishing the sample through local dev (`team-pages-dev` preview) and screenshotting light and
  dark; TOC links jump to headings; `go test ./...` PASS.

### Task 4: Slides runtime and fullscreen in the viewer

**Files:** create `internal/runtimes/files/slides@1.css`, `slides@1.js`; create sample
`docs/examples/runtime-slides/index.html`; modify `internal/web/templates/view.html:126`, `public.html:16`;
test in `internal/web/pages_test.go` (`TestView`) and the public-page test.

- [ ] **Step 1: Write failing Go test:** the rendered view page and public page contain `allow="fullscreen"` on the frame
  iframe. Run `go test ./internal/web/` — FAIL.
- [ ] **Step 2:** Add `allow="fullscreen"` to both iframes. Run — PASS.
- [ ] **Step 3: Implement** slides per spec: 1920×1080 canvas scaled with CSS `transform` to fit, letterboxed; keys
  ←/→/Space/PageUp/PageDown/Home/End, click halves, swipe (≥ 50 px horizontal); `F` toggles `requestFullscreen` on the
  deck; `#n` read on load and on `hashchange`, clamped to 1..count, written with `history.replaceState`; counter
  `n / count`; `aside.notes` hidden; print one slide per page; no sections → nothing happens, no error.
- [ ] **Step 4: Verify** with the sample deck (≥ 5 slides, one with notes) in local dev: navigation keys, `#3` deep link,
  `#99` clamps, fullscreen inside the app viewer, print preview.

### Task 5: Document runtimes for Claude and readers

**Files:** modify `internal/mcpserver/server.go` (`pageNotes`), `internal/mcpserver/server_test.go`, `README.md`.

- [ ] **Step 1: Failing test:** the `publish` tool description contains every name from `runtimes.Names()` that ends in
  `.js` and the string `_rt/`. Run `go test ./internal/mcpserver/` — FAIL.
- [ ] **Step 2:** Append to `pageNotes` one short paragraph: runtimes at `_rt/` (relative from root files), the include
  lines per type, Data source forms `{rows}`, `{csv}`, `{notion:true}` (needs `set_data_sources`), `{empty:true}`.
  README: a "Runtimes" section under "Publish from Claude Code (MCP)" with the same include lines and a 10-line slides
  example. Run `go test ./...` — PASS.

### Task 6: Move the 4 migrated dashboards onto `_rt`

Needs the new server deployed first; ask the user before deploying.

**Files (scratch, not in repo):** `/private/tmp/claude-501/s/786965024329/scratchpad/migrate/dash/build.py`, `pub/`.
Pages: `f1f8288d-4bed-46d0-b1d7-e6c6a057882b`, `7c492500-9957-47aa-8478-7992731bd508`,
`d1f41a75-4ccb-44fc-8ab6-2d0e29973f66`, `f0a1dfd3-d338-432c-a22f-538b024a1992`.

- [ ] **Step 1:** Change `build.py` to stop copying `d3.min.js`/`dash-shim.js` and the inline `THEME`; the head becomes
  `<link rel="stylesheet" href="_rt/dash@1.css">`, `dash-data.js`, `_rt/d3@7.js`, `_rt/dash@1.js`. Snapshot CSVs may switch
  to `{csv}` sources with the CSV shipped as a file.
- [ ] **Step 2:** Rebuild and publish each folder as a new version with MCP `update` (complete file set).
- [ ] **Step 3: Verify** each page in the browser pane: the 3 snapshot pages show the same numbers and charts as before;
  Hồi sức ngoại renders its frame (data still needs Notion sources attached by the owner).
