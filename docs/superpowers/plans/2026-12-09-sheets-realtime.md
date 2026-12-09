# Realtime Sheets Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pages that load `_rt/sheet@1.js` become live spreadsheets: rows stored as live records, formulas computed in
the browser and in Go, edited by several people at once (mouse, keyboard, touch), read and written by Claude over MCP
by A1 address, and downloadable as `.xlsx`.

**Architecture:** Reuses `internal/live` (store, hub, SSE/POST, live tokens) after making it per-kind. A sheet is
`meta/sheet`, `tabs/*`, `cols/*`, `rows/*` records; each row record holds its cells as top-level fields keyed by column
id, so field-level LWW is cell-level. Rows/columns are ordered by fractional `at` keys; formulas are stored with
row/column ids and shown as A1. One formula engine in Go (`internal/live/sheet`) and one in JS, held to a shared case
table. The browser sync core is extracted from `whiteboard@1.js` into `live@1.js`.

**Tech Stack:** Go 1.24 `net/http`, `archive/zip`, `encoding/xml`, SQLite (modernc), embedded runtimes, vanilla JS,
node:test.

**Spec:** `docs/superpowers/specs/2026-12-09-sheets-realtime-design.md` (builds on
`docs/superpowers/specs/2026-12-08-whiteboard-realtime-design.md`).

## Global Constraints

- No new Go dependencies; no new process.
- Agents never `git commit`, `git add` or `git push`; the user commits. "Stop and report" ends each task.
- Code comments in English, one short line, only the why. User-facing strings in Vietnamese.
- Content origin CSP unchanged; runtimes never touch storage/cookies and fetch nothing from third parties; DOM text
  from data only via `textContent`.
- Whiteboard is in production: every existing board test (Go and node) passes unchanged after each task.
- Limits per kind: board 2,000 records / 4 MB per page; sheet 10,000 records / 8 MB per page. Shared: 200 KB per
  record, 100 ops per browser batch, 1 MB per request body, 20 batches/s per user per page, presence 10/s.
- Sheet limits: 20 tabs, 200 non-gone columns per tab, 10,000 chars per cell input, formula nesting 64, one
  `sheet_write` ≤ 2,000 record ops.
- New sheet: 1 tab "Trang tính 1", 26 columns, 50 rows. `meta.tz` default `Asia/Ho_Chi_Minh`.
- Record shapes, formula grammar, function list and error values exactly as the spec's "Records" and "Formula engine".
- No private data (real domains, emails, tokens) in code, tests, samples or docs: this repo is public.

## Review Focus

1. Two editors change different cells of one row at once → both survive (Task 2 store test with two patches on one
   row; Task 8 two-tab browser check).
2. One editor inserts or deletes rows above a cell while another edits that cell and a formula refers to it → the
   edit lands on the right cell, the formula still points at it; a range whose end row is deleted shrinks (Task 3
   shared cases `insert_above_ref`, `delete_range_end`; Task 8 browser check).
3. JS and Go engines disagree on an edge case (ROUND of negative halves, `0.1+0.2`, empty vs zero, text in SUM,
   date serials, cross-tab refs, cycles) → both run every case in `sheet_cases.json` (Tasks 3 and 6).
4. Paste of 500 rows from Google Sheets/Excel → arrives in ≤100-op batches within the rate limit, nothing lost, a
   refused chunk rolls back only itself (Task 8 Outbox test + browser check).
5. Boards keep working exactly as before through the per-kind refactor (Task 1: all board tests unchanged).

---

### Task 1: Per-kind live layer

**Files:** modify `internal/live/board.go`, `http.go`, `store.go`, `ops.go`, `internal/pages/service.go`,
`internal/web/pages.go`, `public.go`, templates `view.html`, `public.html`, `_page_rows.html`, `internal/api/pages.go`,
`internal/mcpserver/server.go`, `cmd/teampages/main.go`; tests alongside.

**Interfaces — Produces:**
- `live.Kind{Name, Marker, SeedFile, Label string; Validate Validator; MaxRecords, MaxBytes int}` and a registry on
  `live.Server` (`Register(Kind)`, `Kind(name) (Kind, bool)`); board registers `{board, "_rt/whiteboard@1.js",
  "board.json", "Bảng trắng", BoardValidator, 2000, 4<<20}`.
- `Store.Apply` takes the kind's limits (e.g. `Apply(ctx, page, by, ops, v, lim Limits)`), store tests updated
  mechanically only.
- `pages.LiveKind(files, markers map[string]string)` (or the registry's marker list) instead of the hard-coded string.
- Seeding, `boardPage` (→ `livePage`), web view flags (`.Board` → `.Live` + `.LiveLabel`), `data-live`, phone layout,
  API thumbnail rule and MCP "not a … page" errors go through the registry.
- `live.Kind` may add `Check func(read func(coll string) []Record, ops []Op) error` run inside Apply for page-level
  rules; nil for board.

- [ ] **Step 1:** Failing tests: `TestRegistryLiveKind` (board and a fake second kind detected by marker),
  `TestPerKindLimits` (fake kind with 3 records refuses the 4th; board still allows 2,000), web/API tests that the
  badge label, `data-live`, missing thumbnail and phone layout follow the kind's registry entry.
- [ ] **Step 2:** Implement. `go test ./... -race` and `node --test internal/runtimes/*_test.mjs` — PASS with every
  pre-existing board test unchanged. Stop and report.

### Task 2: Sheet model (Go)

**Files:** create `internal/live/sheet/model.go`, `fractional.go`, `validate.go`, tests; register the kind in
`cmd/teampages/main.go` (`{sheet, "_rt/sheet@1.js", "sheet.json", "Bảng tính", sheet.Validate, 10000, 8<<20}`).

**Interfaces — Produces:**
- `sheet.KeyBetween(a, b string) string` (fractional index, base-62; `""` = open end), `sheet.NKeysBetween(a, b, n)`.
- `sheet.Validate` (Validator): shapes of `meta/sheet`, `tabs`, `cols`, `rows` and cells per spec; ids per store rule.
- `sheet.Check` (Kind.Check): ≤20 non-gone tabs, unique tab names, ≤200 non-gone cols per tab.
- `sheet.Grid` built from records: `Load(records []live.Record) *Grid`; `Tabs()`, `TabByName`, `RowID(tab, n)`,
  `ColID(tab, n)`, `A1(tab, rowID, colID) string`, `Parse(tab, a1) (rowID, colID, error)`, `Extent(tab)`;
  gone rows/cols/tabs excluded from ranks.

- [ ] **Step 1:** Failing tests: `TestKeyBetweenOrdered` (10,000 random inserts stay strictly ordered, keys ≤ 40
  chars after 50 inserts at one spot), `TestValidateSheet` (table), `TestCheckTabNamesUnique`, `TestGridA1RoundTrip`
  (ranks skip gone, `AA`, `$B$2`), `TestTwoPatchesOneRow` (store: two patches to different cell fields of one row
  both survive).
- [ ] **Step 2:** Implement; `go test ./...` — PASS. Stop and report.

### Task 3: Formula engine (Go) and shared cases

**Files:** create `internal/live/sheet/formula.go` (tokenize, parse, id-form ↔ A1-form), `eval.go`, `funcs.go`,
`internal/runtimes/testdata/sheet_cases.json`, `formula_test.go`.

**Interfaces — Produces:**
- `sheet.ToIDForm(g *Grid, tab, a1Formula string) (string, error)`, `sheet.ToA1Form(g, tab, idFormula) string`.
- `sheet.Eval(g *Grid, now time.Time) map[CellKey]Value` and `Value{Kind: num|str|bool|err|empty, Num, Str, Err}`;
  incremental API is the JS engine's concern.
- `sheet_cases.json`: `[{name, tz?, now?, grid:{tab:[[input…]…]}, ops?:[structural edits], expect:{"Tab!A1":value}}]`
  and A1↔id round-trip cases. At least 80 cases covering every function, every error, `;` separators,
  `insert_above_ref`, `delete_range_end`, `delete_single_ref` (→ `#REF!`), cross-tab, cycle, ROUND half away from
  zero incl. negatives, `0.1+0.2`, empty vs 0, text in SUM, date serials and TODAY in `Asia/Ho_Chi_Minh`, `'=x`
  text.

- [ ] **Step 1:** Write the cases and `TestSharedCases` — FAIL. **Step 2:** Implement — PASS. Stop and report.

### Task 4: MCP tools, seeding, compaction

**Files:** create `internal/live/sheet/ops.go` (A1 ops → record ops), `compact.go`, tests; modify
`internal/mcpserver/server.go` (+ test), `internal/live/board.go` → generic seeding by kind, `cmd/teampages/main.go`
(`maintain` calls compaction).

**Interfaces — Produces:**
- `sheet.Expand(g *Grid, ops []A1Op, idGen func() string) ([]live.Op, error)` per spec "Claude / MCP" op list,
  extending the extent as needed, ≤ 2,000 ops else error "Quá nhiều thay đổi trong một lần — hãy chia nhỏ".
- MCP `sheet_read`, `sheet_write` per spec; `pageNotes` Sheets paragraph (shell lines, A1 ops, function list);
  test asserts `sheet_write` and `sheet@1.js` appear in the publish description.
- Seeding from `sheet.json` (A1 op list or `{tabs:{name:[[…]]}}`); an empty store on first open gets the default
  sheet (1 tab, 26×50) seeded the same way.
- `sheet.Compact(ctx, store, pageID, now)` per spec "Compaction"; `maintain` runs it for sheet pages.

- [ ] **Step 1:** Failing tests: `TestSheetWriteA1` (set, block, clear, format, insert/delete rows/cols, tabs;
  viewer refused; write visible in a subscribed stream), `TestSheetReadValues` (formulas computed by Go),
  `TestSheetWriteTooBig`, `TestSeedSheetJSON`, `TestSeedDefaultSheet`, `TestCompactKeepsReferenced`.
- [ ] **Step 2:** Implement; `go test ./... -race` — PASS. Stop and report.

### Task 5: Export and app surface

**Files:** create `internal/live/sheet/xlsx.go` + test; modify `internal/web/pages.go` (route
`GET /a/{id}/export.xlsx`), `view.html`, `internal/api/pages.go` (`export_url`), README "Runtimes".

- [ ] **Step 1:** Failing tests: `TestExportXLSX` (unzip, parse sheet XML: values, A1 formulas with cached values,
  `fullCalcOnLoad`, number formats, widths, styles, one sheet per tab, `'=x` as string, `#CYCLE!` without cached
  value), `TestExportNeedsView` (no access → 404, viewer → 200), badge "Bảng tính", API `export_url`.
- [ ] **Step 2:** Implement; "Tải .xlsx" on the view page for sheet pages; README Sheets section (placeholder domains
  only). `go test ./...` — PASS. Stop and report.

### Task 6: `live@1.js` and the JS formula engine

**Files:** create `internal/runtimes/files/live@1.js`, `internal/runtimes/live_test.mjs`,
`internal/runtimes/files/sheet-engine@1.js` (the engine; `sheet@1.js` keeps the UI), `internal/runtimes/sheet_test.mjs`; `TestRuntimeNames`
gains the new files.

**Interfaces — Produces:**
- `window.Live.connect({base, onHello, onBatch, onPresence, onGone, onStatus})` → `{me, send(ops) → Promise,
  presence(body), outbox, revoke}` plus `Live.applyOps`, `Live.Outbox` (with chunking to ≤ 100 ops per batch and
  rate pacing), copied from `whiteboard@1.js` with its fixes; `whiteboard@1.js` untouched.
- `window.SheetEngine`: `keyBetween`, `toIdForm`, `toA1Form`, `evalAll(records, now, tz)`, `Recalc` (incremental),
  `format(value, fmt)` (vi-VN), `parsePaste(tsv)`, `shiftFormula(formula, dRows, dCols)`.

- [ ] **Step 1:** Port the whiteboard sync tests to `live_test.mjs`; `sheet_test.mjs` runs every case of
  `testdata/sheet_cases.json` plus fractional-key and format tests — FAIL. **Step 2:** Implement — PASS; recalculation
  of the 2,000×30 / 5,000-formula fixture under 100 ms in node. Stop and report.

### Task 7: Sheet runtime — view and sync

**Files:** `internal/runtimes/files/sheet@1.js`, `sheet@1.css`, sample `docs/examples/runtime-sheet/index.html` +
`sheet.json`.

- [ ] **Step 1:** Implement per spec "Viewing": virtualised grid, tabs, formula bar (A1 form), formats in vi-VN,
  presence outlines with names, connection state, light/dark, read-only for viewers/public (no toolbar).
- [ ] **Step 2:** Verify locally (one server, one headless Chrome): sample seeds; MCP `sheet_write` appears in two
  tabs; 2,000-row sheet scrolls smoothly; screenshots light/dark. Stop and report.

### Task 8: Desktop editing

**Files:** `sheet@1.js`, `sheet@1.css`, `sheet_test.mjs`.

- [ ] **Step 1:** Failing node tests for pure parts: range selection math, paste → ops (extent growth, chunking),
  fill down shifting relative refs, insert/delete rows → ops, undo inversion.
- [ ] **Step 2:** Implement per spec "Editing" (commit on Enter/Tab/blur only).
- [ ] **Step 3:** Verify two tabs: different cells of one row; insert rows above a cell another tab is editing;
  delete the end row of a summed range; paste 500 rows from TSV; undo/redo; rollback on refusal. Stop and report.

### Task 9: Touch editing

**Files:** `sheet@1.js`, `sheet@1.css`.

- [ ] **Step 1:** Implement per spec "Touch"; phone layout at 390×844 (toolbar above the keyboard, safe areas).
- [ ] **Step 2:** Verify in a touch-emulated 390×844 tab through the app's view page plus a desktop tab watching:
  select, edit Vietnamese text, formula with references, extend selection by handles, long-press menu, insert/delete
  row, undo. Stop and report.

### Task 10: Deploy and end-to-end

- [ ] Ask the user first. Then: back up the DB, deploy the binary, publish a test sheet, check SSE through the
  production proxy, export `.xlsx` and open it, MCP read/write; hand the user the commit command.
