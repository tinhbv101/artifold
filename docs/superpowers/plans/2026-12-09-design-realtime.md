# Realtime Design Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pages that load `_rt/design@1.js` become live design canvases: Claude writes HTML artboards through MCP,
the team arranges them, pins comments, edits text in place, clicks through prototypes and presents slides, all live.

**Architecture:** A new live kind `design` on the per-kind layer built for Sheets. Records `meta/design`,
`artboards/*` (layout), `html/*` (one HTML document per artboard, same id) and `comments/*`. The shared layer gains a
per-kind record-size limit, a `Stamp` hook that sees the writer (comment authorship), and per-kind collections
withheld from public streams; boards and sheets leave all three at their defaults. The browser runtime
`design@1.js` renders each artboard in a sandboxed iframe loaded from a `blob:` URL with a small `postMessage` bridge.

**Tech Stack:** Go 1.27 `net/http`, SQLite (modernc), MCP go-sdk, embedded runtimes, vanilla JS, node:test.

**Spec:** `docs/superpowers/specs/2026-12-09-design-realtime-design.md` (builds on the Whiteboard and Sheets specs).

## Global Constraints

- No new Go dependencies (no HTML parser module: the Go outline is a best-effort tokenizer); no new process.
- Agents never `git commit`, `git add` or `git push`; the user commits. "Stop and report" ends each task.
- Code comments in English, one short line, only the why. User-facing strings in Vietnamese.
- Content-origin CSP unchanged. Runtimes fetch nothing from third parties, never touch cookies/storage, put data into
  the DOM only via `textContent` (artboard HTML goes only into the sandboxed blob iframe).
- Whiteboard and Sheets are in production: every existing Go and node test passes unchanged after each task.
- Design limits: 1,000 records and 8 MB per page; 1 MB per record (JSON); artboard HTML ≤ 700 KB of text (700×1024
  bytes); comment text ≤ 4,000 characters; `w`,`h` 1–10,000; `design_write` ≤ 50 ops. Boards and sheets keep 200 KB
  per record. POST body 1 MB, 100 ops per browser batch, hub buffer, write deadline, MCP body and 10 MB seed-file
  caps unchanged.
- Kinds and default sizes: `web` 1440×900, `mobile` 390×844, `slide` 1920×1080, `doc` 1200 wide (height from
  content, ≤ 10,000), `other`.
- Artboard iframes: `sandbox="allow-scripts allow-forms allow-modals"`, `referrerpolicy="no-referrer"`, `src` = a
  `blob:` URL; never `srcdoc`, never `allow-same-origin`. At most 12 live frames.
- Marker `_rt/design@1.js`, seed file `design.json`, label "Thiết kế".
- No private data (real domains, emails, tokens) in code, tests, samples or docs: this repo is public.

## Review Focus

1. Artboard code tries to reach Artifold: reads `document.baseURI`, `document.referrer`, `location`, `parent`,
   `top`, opens `/live/...` → no content or live token anywhere, no access to the parent (Task 5 frame-isolation
   check in Chrome and WebKit).
2. Someone moves or renames an artboard while another person edits its text → the text edit still lands (separate
   records; Task 3 store test, Task 8 two-tab check); Claude rewrites an artboard after a person edited text →
   Claude's write is refused, not merged over it (Task 3 `TestDesignWriteStaleHTML`).
3. A guarded text write queued behind an unguarded patch of the same record in the outbox → keeps its `if_seq`
   (Task 6 Outbox test).
4. Public link visitor → never receives a comment through hello, replay or a batch (Task 1 stream tests).
5. A near-limit artboard (700 KB HTML with Vietnamese text and escaped quotes) → its record stays under 1 MB as
   JSON and a browser text edit of it fits one POST (Task 2 limit test, Task 8 check).

---

### Task 1: Shared layer — per-kind record size, Stamp, private collections

**Files:** modify `internal/live/ops.go`, `store.go`, `http.go`, `hub.go`, `edit.go`; tests alongside.

**Interfaces — Produces:**
- `live.Limits{MaxRecords, MaxBytes, MaxRecordBytes int}`; `MaxRecordBytes == 0` means the old 200 KB, so board and
  sheet kinds need no change.
- `Kind.Stamp func(a Author, op Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error)`:
  runs in `applyOp` after the merge and before `Validate` (`old` nil on create, `merged` nil on delete); returns the
  object to store; an error refuses the op with its text. Called with `Author{ID:0}` for system edits. nil: no-op.
  `Store.apply` takes the kind (or Stamp + limits) instead of loose arguments; callers updated.
- `Kind.Private []string`: collections withheld from public clients in hello snapshots, `Since` replays and
  `batch` events (the public payload carries the batch's other ops and its seq, even when empty).

- [ ] **Step 1:** Failing tests: `TestRecordSizePerKind` (design-like kind takes a 900 KB record, board refuses
  201 KB as today), `TestStampSeesAuthor` (create stamps `uid`; patch by another uid refused; system author allowed),
  `TestPrivateCollsHiddenFromPublic` (public hello snapshot, `?since` replay and batch omit `comments`; member stream
  gets them; seq still advances for public), existing board/sheet tests unchanged.
- [ ] **Step 2:** Implement; `go test -race ./...` — PASS. Stop and report.

### Task 2: Design model (Go)

**Files:** create `internal/live/design/{model,validate,stamp,outline,compact}.go` + tests; register in
`cmd/teampages/main.go` (kind list, `maintain` compaction).

**Interfaces — Produces:**
- `design.Kind = live.Kind{Name:"design", Marker:"_rt/design@1.js", SeedFile:"design.json", Label:"Thiết kế",
  Validate, Check, Stamp, ParseSeed, Reclaim, Limits{1000, 8<<20, 1<<20}, Private: []string{"comments"}}`.
- `design.Validate`: exact fields per spec "Records" for `meta/design`, `artboards`, `html` (id must equal an
  artboard id, checked in Check), `comments`; unknown collections and fields refused; messages in Vietnamese.
- `design.Check`: `html/<id>` and `comments.board` point at an existing artboard; `comments.parent` at a top-level
  comment of the same board; `meta.order` holds only existing artboard ids (gone allowed).
- `design.Stamp`: on comment create sets `by`, `uid`, `at` from the writer and server time, ignoring client values;
  `text` change or delete only when writer uid == `uid` (system allowed); `resolved` by anyone; other collections
  untouched.
- `design.Load(recs []live.Record) *Design` with `Artboards()` in `meta.order` (unlisted appended by `x`), `ByName`,
  `ByID`, `HTML(id) (string, seq int64)`, `Threads(open bool)`.
- `design.Outline(html string) []string`: up to 20 lines of h1–h3, button and link text, whitespace collapsed,
  ≤ 80 chars each.
- `design.ParseSeed(b []byte) ([]live.Op, error)` for `{artboards:[{name, kind?, w?, h?, x?, y?, html, start?}]}`;
  missing file → one empty `web` artboard "Màn hình 1".
- `design.Reclaim` and `design.Compact(ctx, srv, pageID, now)`: drop gone artboards with their `html` and comments
  (30 days in `Compact`, any age in `Reclaim`), remove their ids from `meta.order`.

- [ ] **Step 1:** Failing tests: `TestValidateDesign` (table incl. 700 KB HTML ok, 700 KB + 1 refused, unknown kind,
  bad w/h, comment 4,001 chars), `TestHTMLRecordUnder1MB` (700 KB of `"` and Vietnamese text marshals < 1 MB),
  `TestCheckRefs`, `TestStampComments`, `TestOutline`, `TestSeedDesign`, `TestCompactDropsGone`.
- [ ] **Step 2:** Implement; `go test -race ./...` — PASS. Stop and report.

### Task 3: MCP tools

**Files:** modify `internal/mcpserver/server.go` (+ `design_test.go`), live-kind tool map, `pageNotes`.

**Interfaces — Produces:**
- `design_read {id, artboard?}` → `{title, seq, editors_online, artboards:[{id, name, kind, w, h, x, y, start,
  html_bytes, outline}], threads:[{id, artboard, x, y, text, by, at, resolved, replies:[…]}]}`; with `artboard`
  (id or exact name) also `html` and `html_seq`. Any member who can view may read.
- `design_write {id, ops, if_seq?}`, ops per spec "Claude / MCP", ≤ 50, applied through `live.Server.Update`
  atomically. An `update` with `html` requires `html_seq`; the edit function refuses when the current `html` record's
  seq differs ("Artboard đã được sửa sau lần đọc — đọc lại rồi ghép thay đổi") and also sets `IfSeq` on that op.
  `add` without x/y goes 80 px right of the rightmost artboard; sizes default from kind. Names resolve by id first,
  then exact name; ambiguous name → error listing ids.
- Tool descriptions and `pageNotes` Design paragraph per spec (shell lines, `design.json` format, prototype links,
  slide kind, apply-comments loop).

- [ ] **Step 1:** Failing tests: `TestDesignWriteAddUpdate`, `TestDesignWriteStaleHTML`, `TestDesignWriteNeedsSeq`,
  `TestDesignCommentOps` (reply/resolve/reopen, by = caller), `TestDesignReadOutline`, `TestDesignViewerRefused`,
  `TestDesignWriteVisibleInStream`, publish description mentions `design_write` and `design@1.js`.
- [ ] **Step 2:** Implement; `go test -race ./...` — PASS. Stop and report.

### Task 4: App surface and sample

**Files:** `internal/web` (badge via `LiveLabels`, no thumbnail for design pages), `internal/api` (live kind in page
JSON already generic: add test), `internal/runtimes/runtimes_test.go` (`design@1.js`, `design@1.css`), README
"Runtimes" Design section, `docs/examples/runtime-design/{index.html, design.json}` (3 artboards: web landing,
mobile screen linked by `data-goto`, two slides).

- [ ] **Step 1:** Failing tests: badge "Thiết kế" in list and view, `TestLiveKindFollowsRegistry` covers design,
  runtime names include the new files (empty stubs allowed until Task 5).
- [ ] **Step 2:** Implement; `go test ./...` — PASS. Stop and report.

### Task 5: Runtime — canvas view, frames and bridge

**Files:** create `internal/runtimes/files/design@1.js`, `design@1.css`, `internal/runtimes/design_test.mjs`.

**Interfaces — Produces:**
- `window.DesignCore` (pure, node-testable): `load(records)`, `order()`, `visibleFrames(viewport, zoom, max=12)`,
  `withBridge(html, token) → string` (bridge appended as last child of `<body>`, or of the document when no body),
  `editPath(doc, el)`/`applyTextEdit(html, path, oldText, newText) → html|null`.
- Bridge messages (`{t:token, k:...}`): `goto {name}`, `height {px}`, `edit {path, old, text}`, `ready`.

- [ ] **Step 1: Spike, then rule.** In the sandboxed content origin, load an artboard via `blob:` in Chrome and in
  WebKit (Playwright `webkit` if installed, else Safari through the user later — note it). Inside the frame log
  `document.baseURI`, `document.referrer`, `location.href`, try `parent.document`, `fetch('/live/…')`. Pass: no
  `/t/` token anywhere, parent access throws. If `blob:` fails to load in a sandboxed opaque-origin page, fall back to
  a `data:text/html;base64,` URL (same checks) and record the ruling.
- [ ] **Step 2:** Failing node tests: `withBridge` placement, `visibleFrames` culling and cap, message token check,
  `applyTextEdit` (path found, old text mismatch → null, text inserted as text not HTML, Vietnamese).
- [ ] **Step 3:** Implement per spec "Rendering artboards", "Canvas" (pan/zoom/fit, placeholders, presence, online
  avatars, connection state, light/dark), "Focus view, prototype and present" (keys as `slides@1`), "Tải .html"
  (stored HTML without bridge). Viewers and public get no editing chrome.
- [ ] **Step 4:** Verify locally (one server, one headless Chrome): sample seeds; MCP `design_write` appears in two
  tabs within 1 s; prototype `data-goto` and `#artboard:Name` work; present mode; 40-artboard page stays smooth with
  ≤ 12 frames; screenshots light/dark. Stop and report.

### Task 6: Canvas editing and outbox guard

**Files:** `design@1.js`, `design@1.css`, `internal/runtimes/files/live@1.js`, `live_test.mjs`, `design_test.mjs`.

- [ ] **Step 1:** Failing tests: `Outbox` never folds an op that has `if_seq` into a queued op, nor folds a later
  op into it (existing whiteboard/sheet outbox tests unchanged); undo inversion for move/rename/delete/order/start
  that skips a record changed remotely since.
- [ ] **Step 2:** Implement per spec "Canvas": select, shift-select, drag title bar (batched `x`/`y` patches),
  rename, duplicate (new artboard + html record, name "… (bản sao)"), delete (soft), bring forward/back, set start,
  undo/redo. Desktop only; phones keep view/pan/zoom.
- [ ] **Step 3:** Verify two tabs: moves and renames appear live; delete then undo; order change reflects in
  present mode. Stop and report.

### Task 7: Comments

**Files:** `design@1.js`, `design@1.css`, `design_test.mjs`.

- [ ] **Step 1:** Failing node tests: pin placement to fractions and back after a resize, thread grouping and
  open-first order, filter by artboard.
- [ ] **Step 2:** Implement per spec "Comments": C mode, pin markers on canvas and focus view, side panel, reply,
  resolve/reopen, edit/delete own; viewers read-only; nothing shown for public.
- [ ] **Step 3:** Verify: two members comment and reply live; a public link stream carries no comment (network log);
  MCP `design_read` lists the threads and a `resolve` from MCP shows live. Stop and report.

### Task 8: Text editing

**Files:** `design@1.js` (bridge edit mode), `design@1.css`, `design_test.mjs`.

- [ ] **Step 1:** Failing node tests: edits within 1 s on one artboard coalesce into one guarded write; a refusal
  keeps the person's text for the "Nội dung đã thay đổi, bạn sửa lại nhé" box; undo writes the element's previous
  text with a guard; `isComposing` Enter does not commit.
- [ ] **Step 2:** Implement per spec "Text editing" (T mode, editable-element rule, frame click handlers blocked
  while editing, Enter/Shift+Enter/Escape/blur).
- [ ] **Step 3:** Verify two tabs: tab A edits a heading while tab B moves the artboard → edit lands; tab B edits
  the same artboard's text first → tab A sees the box; MCP rewrite with a stale `html_seq` refused after a browser
  edit; edit near the 700 KB limit succeeds. Stop and report.

### Task 9: Deploy and end-to-end

- [ ] Ask the user first. Then: back up the DB, deploy the binary (keep the previous one), publish a test design via
  MCP, check SSE through the production proxy, frame isolation on production (token absent in frame), prototype,
  present, comment, text edit, a whiteboard and a sheet page still work; hand the user the commit command.
