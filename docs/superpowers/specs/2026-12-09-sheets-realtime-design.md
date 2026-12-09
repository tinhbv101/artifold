# Realtime sheets: design

## Intent

The second editable page type, after Whiteboard. A team keeps everyday tables in Artifold (budgets and costs,
schedules, trackers, small reports) as a spreadsheet: a grid of cells with formulas, several tabs, edited in the
browser by several people at once, saved on the server, filled and read by Claude through MCP, and downloadable as
`.xlsx`. It reuses the live-sync layer built for Whiteboard (`internal/live`, SSE down, POST up, field-level
last-write-wins).

The user chose a formula spreadsheet (Google Sheets, trimmed) over a typed-column tracker, and handed the rest of the
how to the builder; the calls below are the builder's.

## Goals

- A page can carry a live sheet: cells live in the database, not in the page's files.
- Editors change cells, formulas, formats, rows, columns and tabs in the browser (mouse, keyboard and touch); everyone
  with the page open sees each change within about a second, plus the other editors' selected cells and names.
- Concurrent edits to different cells never lose anything, including two cells on the same row. Inserting or
  deleting rows and columns while others edit never shifts their edits onto the wrong cell, and formulas keep pointing
  at the cells they meant.
- Formulas recalculate in the browser at once; Claude reads computed values, not only formulas.
- Claude reads and writes by A1 address through MCP; people watching see it live.
- Viewers and public-link visitors see the sheet live, read-only. Anyone who can view can download `.xlsx`.

## Non-goals (v1)

- Character-level merging when two people type into the same cell at once (later write wins for that cell).
- Charts, pivot tables, conditional formatting, data validation, merged cells, frozen columns (the first row may be
  frozen), comments on cells, filters and sort that rewrite data (a view-only sort/filter is also out), named ranges,
  array formulas, macros, `.xlsx` import (Claude can fill a sheet from one instead), version history of cell data.
- Offline editing (same as Whiteboard).

## Anti-goals

- Losing someone's edit silently, or moving it to another cell after a row/column insert.
- A formula that silently computes a wrong number: unsupported functions and broken references show an error value.
- A viewer, public visitor or expired session being able to write.
- A sheet change rewriting page files or creating page versions.

## Constraints

- Everything in the Whiteboard spec's Constraints and its live store, transport, token and revocation design holds
  unchanged (`docs/superpowers/specs/2026-12-08-whiteboard-realtime-design.md`), including its limits of 200 KB per
  record, 4 MB per page, 100 ops per browser batch and 20 batches/s. Record and page-byte limits become per kind: boards
  keep 2,000 records and 4 MB; sheets get 10,000 records (row, column, tab and meta together) and 8 MB.
- Whiteboard is in production: changes to the shared layer must keep every board behaving as today.
- No new Go dependencies; `.xlsx` is written with `archive/zip` + `encoding/xml`.

## Approaches (decided)

Data shape, given the shared record store:

1. **One record per row, one top-level field per column id holding that cell (chosen).** Field-level merge then is
   cell-level merge for free; a 2,000-row sheet fits the record limit; insert/delete of a row is one record.
2. One record per cell: simplest merge, but 2,000 records is a 45×45 sheet, and snapshots carry 10× the overhead.
3. One record per tab with a cell map: every keystroke would rewrite the tab and two editors would overwrite each
   other.

Addresses: rows and columns get stable ids ordered by a fractional key; formulas are stored with ids, shown as A1.
Storing A1 text instead would need every insert to rewrite every affected formula in one batch (over the op limit,
and racing other editors).

Formula engine: written twice, once in the runtime (live recalculation) and once in Go (MCP reads, `.xlsx` cached
values), both held to one shared table of test cases. Rejected: browser-only evaluation (Claude would read formulas
but no numbers) and browser-written cached values (every recalculation would become a write by whoever's tab is open).

## Design

### Records (`coll`, `id` → JSON)

- `meta/sheet`: `{v:1, title, tabs:[tabId…]}` (tab order).
- `tabs/<tabId>`: `{name, frozen?:1}`. Names unique per sheet, 1–60 chars, no `'` `!` `[` `]` `*` `?` `/` `\` `:`.
- `cols/<colId>`: `{tab, at, w?}`; `rows/<rowId>`: `{tab, at, h?, <colId>: cell, …}`.
- **Extent.** Rows and columns exist as records only up to the sheet's materialised extent; A1 is the rank among
  them, so there are never gaps. A new sheet starts with 1 tab, 26 columns and 50 rows (77 records). The grid shows a
  "Thêm 50 dòng" button below the last row; typing into the last row or column, pasting past the end, or entering a
  formula that references beyond the extent creates the missing rows/columns in the same edit. `sheet_write` and
  seeding follow the same rule. A row is limited by the 200 KB record cap; a write that would exceed it is refused with
  "Dòng quá lớn (giới hạn 200 KB)".
- `at` is a fractional-index string (base-62, ordered by plain string compare, a key strictly between any two keys
  always exists); ties broken by id. Inserting between two rows creates one record. The visible A1 address of a cell is
  its column's and row's rank within its tab.
- Cell: `{in, fmt?, b?, i?, color?, bg?, align?}`. Typing `'` first stores the rest as a string (`'=x` is the text
  `=x`). `in` is the raw input as typed, stored id-form for formulas: a
  number (`12.5`), a string (`"chi phí"`), a boolean, or a formula string beginning with `=`. Formula references are
  stored as `{r:rowId,c:colId}` tokens inside the text, e.g. `=SUM({r:a1b,c:x9}:{r:q7,c:x9})`, absolute markers kept
  as `$` flags (`{r:…,c:…,$c}`), other tabs as `{t:tabId,r:…,c:…}`. Clients and the server convert to and from A1.
  Deleting a row is a `set` to `{tab, at, gone:1}` (its cells dropped); deleting a column is a `set` of the column
  to `{tab, at, gone:1}` and its cells stay in the rows as ignored fields until compaction; deleting a tab is a `set`
  of the tab to `{name, gone:1}`, its rows and columns ignored. Each is one op, so structural deletes stay atomic
  within the 100-op batch. Positions survive: a range whose endpoint row/column is gone shrinks to the nearest surviving one inside it (as
  Excel does), and a single reference to a gone cell becomes `#REF!`. Gone columns don't count toward the 200-column limit.
- **Compaction** (server, in the daily maintenance pass): records gone for more than 30 days are store-deleted when no
  live formula references them, cells of gone columns are removed from rows (a `patch` setting those fields to
  `null`), and rows/columns of a gone tab go with it. Done by the server as one batch per page attributed to no user,
  so the record and byte limits recover on a sheet that is edited daily.
- `fmt`: `{k: num|cur|pct|date|text, d?: decimals, cur?: "VND"|"USD"|"EUR"}`; display uses `vi-VN` grouping
  (`1.234.567`, `12,5%`, `09/12/2026`). Dates are serial numbers as in Excel (1900 system), so `.xlsx` round-trips.
- Limits beyond the store's: 200 columns per tab, 20 tabs, 10,000 chars per cell input, formula nesting 64.
- Ids: browser `<clientId>:<n>`; Claude's writes go through A1 so the server makes ids.

### Formula engine (`sheet-engine@1.js` and `internal/live/sheet` in Go)

- Grammar: numbers, strings, booleans, A1 refs and ranges (`A1`, `$B$2`, `A1:C9`, `A:A`, `2:2`, `'Chi phí'!B2`),
  operators `+ - * / ^ & = <> < <= > >=`, unary `-`, `%` postfix, parentheses, function calls. Vietnamese users type
  `;` as the argument separator: both `,` and `;` are accepted, `,` is stored.
- Functions (v1, ~30): SUM, AVERAGE, MIN, MAX, COUNT, COUNTA, COUNTIF, SUMIF, IF, IFERROR, AND, OR, NOT, ROUND,
  ROUNDUP, ROUNDDOWN, ABS, INT, MOD, VLOOKUP (exact and approximate), XLOOKUP (basic), MATCH, INDEX, CONCAT, LEN, LEFT,
  RIGHT, MID, UPPER, LOWER, TRIM, TEXT (number/date formats), TODAY, NOW, DATE, YEAR, MONTH, DAY.
- Errors: `#DIV/0!`, `#VALUE!`, `#REF!`, `#NAME?` (unknown function), `#N/A`, `#NUM!`, `#CYCLE!` (circular). Errors
  propagate like Excel.
- `TODAY()`/`NOW()` use `meta.tz` (default `Asia/Ho_Chi_Minh`) in the browser and in Go, so values agree.
- ROUND/ROUNDUP/ROUNDDOWN round half away from zero on the decimal value (not JS `Math.round`); the shared cases cover
  negative halves and float sums like `0.1+0.2`.
- Recalculation is dependency-ordered and incremental in the browser; a sheet of 2,000 × 30 cells with 5,000 formulas
  recalculates within 100 ms on a laptop.
- `internal/runtimes/testdata/sheet_cases.json` holds the cases (input grid, expected values, A1↔id round-trips); the
  Go tests and the node tests both run all of them.

### Sheet runtime (`_rt/live@1.js` + `_rt/sheet-engine@1.js` + `_rt/sheet-edit@1.js` + `_rt/sheet@1.js` + `_rt/sheet@1.css`)

- Shell: `<link rel="stylesheet" href="_rt/sheet@1.css">`, `<script src="_rt/live@1.js" defer>`,
  `<script src="_rt/sheet-engine@1.js" defer>`, `<script src="_rt/sheet-edit@1.js" defer>`, `<script src="_rt/sheet@1.js" defer>` (in that order),
  `<div id="sheet"></div>`. The formula engine lives in `sheet-engine@1.js` (`window.SheetEngine`), the edit-op builders and undo in
  `sheet-edit@1.js` (`window.SheetEdit`); `sheet@1.js` is the UI. The live marker stays `_rt/sheet@1.js`.
- `live@1.js` is the sync core extracted (copied, not rewritten) from the current `whiteboard@1.js` (stream, reconnect with `since`, applyOps, Outbox,
  rollback, rights loss, presence) behind a small API, with its node tests. It keeps every fix made there: null-prototype maps,
  `revoke()` on lost rights, one reconnect on a POST 403, the 401/403/404 probe, presence only after hello.
  The `isComposing` IME guard (Enter/Escape during Vietnamese composition) belongs to the cell editor, not `live@1.js`. Board-only state (`metaMissing`, `meta.order`) stays in the whiteboard. Whiteboard keeps its own copy for now and
  moves to `live@1.js` later; production boards are not touched by this work.
- Viewing: virtualised grid (column letters, row numbers, frozen first row when set), tab strip, formula bar showing
  the A1 form of the selected cell, other editors' selected cells outlined in their colour with a name tag,
  connection state, light/dark, Vietnamese UI.
- Editing (canEdit): select a cell or range (click, shift-click, drag, keyboard arrows, shift+arrows, Ctrl/Cmd+A);
  type to replace, Enter/F2/double-click to edit, Enter/Tab/Esc; formula entry with click-to-insert references;
  Delete clears; copy/cut/paste as TSV (to and from Google Sheets, Excel, Numbers; formulas adjust relative refs);
  fill down/right (Ctrl/Cmd+D/R); insert/delete rows and columns (context menu and toolbar); resize columns; add,
  rename, reorder, delete tabs; toolbar: number format (số, tiền, %, ngày, chữ), decimals ±, bold, italic, text
  colour, fill colour, align; undo/redo of one's own ops.
- Touch (phones, tablets, WebView apps): tap selects, tap the selected cell or the formula bar to edit with the
  on-screen keyboard, drag the selection handles (≥ 44 px) to extend, native scrolling of the grid, long-press for the
  row/column/cell menu, toolbar above the keyboard. Same Pointer Events path as Whiteboard.
- Optimistic edits and rollback with a Vietnamese message, as Whiteboard. A cell edit is sent when committed (Enter,
  Tab, blur, paste), never per keystroke, since each patch broadcasts the whole row. Large edits (paste, fill, insert
  many rows) are split into batches of ≤ 100 ops sent in order within the rate limit; a refused batch rolls back only
  its own cells and says so.

### Claude / MCP

- `sheet_read {id, tab?, range?}` → `{seq, title, tabs:[{name, rows, cols}], tab, range, cells:[{a1, input, value,
  fmt?}], editors_online}`; `input` in A1 form, `value` computed by the Go engine. Default range: the used range of the
  first (or named) tab, capped at 5,000 cells with a `truncated` flag.
- `sheet_write {id, ops}` with A1-addressed ops, applied atomically; the server turns them into record ops:
  `{set:"B2", input:"=SUM(B3:B9)", fmt?}`, `{set:"A1:C1", inputs:[[…]]}` (a block), `{clear:"A1:C9"}`,
  `{format:"C2:C9", fmt}`, `{insert_rows:{at:5, count:2}}`, `{delete_rows:{at:5, count:2}}`, the same for cols,
  `{add_tab:name}`, `{rename_tab:[old,new]}`, `{delete_tab:name}`, each with optional `tab`. Returns `{seq}`; edit
  role required. One call may expand to at most 2,000 record ops, applied atomically with a raised op cap (as
  seeding does); bigger calls are refused with a message to split them. Position-based ops (`insert_rows at:5`) can
  race a browser insert and land one row off; accepted, and `if_seq` from the last `sheet_read` makes the call refuse
  instead.
- Seeding: a page published with a root `sheet.json` (the same A1-addressed op list, or `{tabs:{name:[[row…]…]}}`)
  seeds an empty store once, as `board.json` does.
- Publish notes gain a Sheets paragraph: shell lines, content via `sheet_write`, A1 ops, the function list.

### App UI and export

- Badge "Bảng tính" in the list and on the view page; online names as for boards; phone layout as for boards
  (full-screen frame, "⋯" toggle).
- `GET /a/{id}/export.xlsx` (view role, app origin): formulas in A1 form with the Go engine's value cached and
  `fullCalcOnLoad` set so Excel recomputes; a `#CYCLE!` cell is written with its formula and no cached value; text that
  begins with `=` (entered as `'=…`, as in Google Sheets) is written as a string, never a formula; plain values, number formats, column widths,
  bold/italic/fills, one worksheet per tab; filename from the title. A "Tải .xlsx" action on the view page; the API
  page JSON gains `export_url` for the mobile apps.

### Which pages are live

- First plan task, before any sheet code: make the live layer per-kind. Acceptance: every existing board test passes
  unchanged, and badge, seeding, phone layout, online list, missing thumbnail and MCP errors work for any live kind.
- `pages.LiveKind`: `sheet` when the root `index.html` references `_rt/sheet@1.js`, `board` for
  `_rt/whiteboard@1.js`. The live layer becomes per-kind: a kind registers its validator, seed file name and runtime
  marker; the hard-coded `board` checks in stream seeding, `boardPage`, the web view and the API thumbnail rule go
  through the registry (`live_kind != ""` means live). Everything else in "Which pages are live" of the Whiteboard
  spec holds as written.

## Calls made while writing (builder may revisit with reason)

- Row-records with cell fields; fractional-index `at`; id-form formulas; engine in JS and Go with shared cases.
- `live@1.js` split out now for Sheets (and Design later); Whiteboard migrates later.
- Last write wins per cell, including format vs value on one cell (the cell object is replaced as a whole).
- Dates as Excel serials; `vi-VN` display; `,` stored as argument separator.
- Export only; no `.xlsx` import in v1.

## Left to the builder

- Fractional-key algorithm details, grid virtualisation technique, recalculation graph structure.
- Toolbar look (match the warm palette of the other runtimes).
- Test strategy beyond: shared formula cases in Go and node; Go tests for the validator, A1 translation, MCP ops,
  seeding and export; node tests for the runtime's pure parts; two-client end-to-end in a browser including a
  390×844 touch viewport.
