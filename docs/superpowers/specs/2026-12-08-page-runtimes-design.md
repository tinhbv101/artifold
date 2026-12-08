# Page runtimes (`_rt`) — design

## Intent

claude.ai artifacts come in types (Data, Docs, Slides, …). Each type ships a runtime that makes a plain HTML page behave like
that type. Artifold pages are only static files, so every migrated or Claude-written page has to carry its own copy of that
code (the 4 migrated dashboards each carry ~300 KB of d3 + a `dash` shim). This adds shared, versioned runtimes that
Artifold serves itself, so a page opts into a type with one `<script>`/`<link>` line.

Who uses it: Claude, writing pages through the MCP `publish`/`update` tools. People do not edit pages in the browser.

## Goals

- Serve three runtimes from the binary at `<base>/_rt/<file>`: **Data**, **Docs**, **Slides**.
- Pages written for a runtime stay plain HTML: open the files, see what runs.
- A runtime fix reaches every page without republishing; a breaking change gets a new version (`@2`) and old pages keep `@1`.
- The MCP tool descriptions tell Claude the runtimes exist and how to use them.

## Non-goals

- In-browser editors, comments inside the page, collaborative editing (claude.ai "Docs" editing).
- Sheets, Design, Whiteboard, Motion runtimes (later, same mechanism).
- Server-side rendering or injecting runtimes into HTML (approach C, rejected below).
- Markdown pages for Docs (Claude writes HTML directly).
- Per-viewer saved state (`claude.use('db')`): pages are sandboxed with no storage.

## Anti-goals

- A runtime change silently breaking published pages.
- `_rt` paths being shadowed by a page file, or letting a request read anything but the embedded runtime files.

## Constraints

- Content origin serves `/t/{token}/{path}` under `sandbox allow-scripts …` CSP; pages have an opaque origin, no
  localStorage, no cookies. Inline scripts work.
- `base = location.pathname.split("/").slice(0,3).join("/")`, the same convention as `_data`. Relative `_rt/...` works from
  root files; nested files use `../_rt/...` or `base`.
- Go 1.24+ (`os.OpenRoot` already used), `embed` for the files. No new Go dependencies. d3 v7 is vendored as a file.

## Approaches

- **A. Artifold serves shared runtimes at `_rt/` (chosen).** Embedded files, routed before page files like `_data`.
  Small pages, one place to fix bugs, versioned names keep old pages stable. Costs a Go route, embedded assets, MCP notes.
- **B. Copy the runtime into each page.** No server work, but every page carries and freezes its own copy. This is the
  status quo the user wants to leave.
- **C. Page declares a type; server wraps it.** Closest to claude.ai, but the server rewrites HTML on the way out, which is
  harder to debug and breaks "files are what runs". Can be layered on A later.

## Design

### Server

- In `internal/content`, route `p` with prefix `_rt/` before file serving (as `_data` is), for any valid token, public
  links included (runtimes hold no data).
- Files come from an `embed.FS` (new package `internal/runtimes`). Only exact names in that FS are served; anything else is
  404. Content-Type from the extension; `Cache-Control: public, max-age=31536000, immutable` because names are versioned.
- HEAD and GET only (existing method check covers it).

### Files (v1)

| File | Contents |
|---|---|
| `_rt/d3@7.js` | d3 v7 minified, unchanged |
| `_rt/dash@1.js` | the `dash` shim from the migration, generalized (below); does not bundle d3 — page loads `d3@7.js` first |
| `_rt/dash@1.css` | theme variables (`--cds-*`, `--color-*`, fonts), light/dark, `.dash-skeleton`, `.dash-select`, `#dash-root` layout |
| `_rt/docs@1.css` | document typography, light/dark, tables, code, callouts, print styles |
| `_rt/docs@1.js` | heading anchors; table of contents into `<nav data-toc>` if present |
| `_rt/slides@1.css` | 16:9 deck layout, slide typography, light/dark, print one slide per page |
| `_rt/slides@1.js` | navigation and scaling (below) |

### Data runtime (`dash@1`)

The migration shim, kept API-compatible with the claude.ai subset already used: `dash.data`, `onData`, `loader`, `calc`,
`draw` (function or `{mount, update, unmount}`, redraw on data and width change), `colors`, `params`, `setParams`,
`resetParams`, `setLink`, `refresh`; `window.claude.use()` resolves to `null`.

Sources come from `window.DASH_SOURCES`, set before the runtime loads; each entry is one of:

- `{rows: [...]}` — inline rows;
- `{csv: "file.csv"}` — fetched relative to the page and parsed (header row, values as strings) — new, so Claude can ship
  data as a CSV file instead of a JS blob;
- `{notion: true}` — `GET base/_data/<name>`, rows reshaped to the Notion-MCP form the claude.ai loaders expect
  (relations as page URLs, `date:<prop>:start/end` keys), then passed through a registered `dash.loader` if any;
- `{empty: true}` — status `ok`, no rows (stands in for per-viewer stores).

### Docs runtime (`docs@1`)

The page body is semantic HTML inside `<article>`: headings, paragraphs, lists, tables, `pre/code`, `figure`, and callouts
as `<aside class="note|tip|warn">`. CSS gives readable measure, light/dark, print. JS adds `id`s and hover anchors to
`h2`/`h3`, and fills `<nav data-toc></nav>` from them if the page includes one.

### Slides runtime (`slides@1`)

Markup: `<main class="deck">` with one `<section>` per slide; `<aside class="notes">` inside a slide is hidden. Each slide is
laid out on a 1920×1080 canvas scaled to fit the frame (letterboxed). Navigation: ←/→, Space, PageUp/PageDown, Home/End,
click right/left half, swipe; `F` toggles fullscreen; `#n` in the URL selects slide n (1-based) and updates as you move.
A small slide counter. Print: one slide per page, all slides.

In the app viewer: the iframes in `internal/web/templates/view.html` and `public.html` get `allow="fullscreen"` so `F` works
there. `#n` is only reliable when the page is opened in its own tab ("Open in new tab"); syncing the slide to the app's
address bar and keeping it across the viewer's token reload is out of scope (owner's decision).

### Migrated pages

The 4 dashboards migrated from claude.ai switch to `_rt` (owner's decision): drop their bundled `d3.min.js` and
`dash-shim.js`, load `_rt/d3@7.js`, `_rt/dash@1.css`, `_rt/dash@1.js` instead, publish a new version of each, and check each
in a browser. Their data and page code are unchanged. They are the compatibility test for `dash@1`.

### MCP

Extend `pageNotes` with a short paragraph listing the runtimes and the exact include lines for each, plus the Data source
forms. README gets a "Runtimes" section.

## Calls made while writing (check these)

- `_rt/` is reserved in `internal/pages/files.go` the same way `_data/` is, so a page cannot upload files there.
- d3: vendor the same v7 build the migrated pages carry.
- `dash@1.css` defines exactly the `--cds-*`/`--color-*` variables the migrated dashboards use (taken from their
  `index.html`), so existing claude.ai Data pages render unchanged.
- Runtime messages shown to viewers stay in Vietnamese, as in the current shim.

## Left to the builder

- Exact CSS values and visual style (follow Artifold's paper look: warm neutrals, serif headings).
- Shim internals beyond the behaviour above; the CSV parser handles quoted fields and newlines in quotes.
- Tests: Go tests for routing (served, 404 for unknown names, not shadowed by a page file, works on public tokens, cache
  header); JS behaviour checked in a browser against sample pages.
