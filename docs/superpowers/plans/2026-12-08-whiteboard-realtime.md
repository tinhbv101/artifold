# Realtime Whiteboard Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pages that load `_rt/whiteboard@1.js` become live whiteboards: elements stored per page in SQLite, edited by
several people at once (mouse and touch) with live cursors, and readable/writable by Claude over MCP.

**Architecture:** A generic live store (`internal/live`) keeps `(page, coll, id) → JSON` records with a page-wide
sequence; batches of set/patch/delete ops are applied in one transaction with field-level last-write-wins and fanned
out by an in-memory hub over SSE on the content origin. Writes arrive by POST with a 12 h live token. The whiteboard
runtime renders and edits the claude.ai Whiteboard element format.

**Tech Stack:** Go 1.24 `net/http`, SQLite (modernc), embedded runtimes, vanilla JS (SVG + HTML), node:test.

**Spec:** `docs/superpowers/specs/2026-12-08-whiteboard-realtime-design.md` (read Appendix A for the element format).

## Global Constraints

- No new Go dependencies; no new process; Caddy is the only proxy.
- Agents never `git commit`, `git add` or `git push`; the user commits. "Commit" steps below mean: stop, report.
- Code comments in English, one short line, only the why. User-facing strings in Vietnamese.
- Content origin CSP stays `sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads`; runtimes
  never touch localStorage/sessionStorage/cookies and fetch nothing from third parties.
- Live record ids `^[A-Za-z0-9_.~:@+-]{1,40}$`, not all dots; colls `^[a-z][a-z0-9_]{0,19}$`.
- Limits: 2,000 live records per page (tombstones excluded), 200 KB per record, 4 MB per page, 100 ops per batch,
  1 MB per request body, 20 batches/s per user per page, presence 10/s per client.
- Live token TTL 12 h; content token TTL unchanged (15 min); SSE ping every 25 s; tombstones purged after 30 days.
- Public-link viewers: read-only stream, no live token, every author/cursor name shown as "Thành viên".
- Element format = spec Appendix A; unknown fields and types are kept and round-tripped.
- No private data (real domains, emails, tokens, personal data) in code, tests, samples or docs: this repo is public.

## Review Focus

1. A viewer, public visitor, expired or revoked user sending `_live/ops` → 403, nothing applied, nothing broadcast
   (Task 4 tests `TestOpsRefusedForViewer`, `TestOpsRefusedAfterUnshare`, `TestPublicStreamNoToken`).
2. Two clients patching different fields of one element at once → both fields survive; deleting while another
   patches → the patch is refused for that id and the client rolls it back (Task 3 `TestPatchFieldsMerge`,
   `TestPatchAfterDeleteRefused`; Task 7 rollback test).
3. A client reconnecting after missing batches (laptop sleep, phone background) → catches up to the exact state
   without reload (Task 4 `TestStreamSinceReplaysChanges` incl. tombstones; Task 6 reconnect test).
4. A board open longer than 15 min keeps saving (Task 4 `TestOpsWithLiveTokenAfterContentTokenExpiry`).
5. Vietnamese text with diacritics wraps and edits correctly in blocks on mouse and touch (Task 6/8 browser checks).

---

### Task 1: Tokens carry the user; live tokens

**Files:** modify `internal/content/token.go`, `token_test.go`, `internal/web/pages.go` (`signFrameURL`),
`internal/web/public.go` if it signs, tests in `internal/web/pages_test.go`.

**Interfaces — Produces:**
- `content.Token` gains `UserID int64` (0 for public). Payload becomes `page|version|exp|kind|uid` (5 parts);
  `Verify` still accepts the old 4-part payload with `UserID 0`.
- `content.LiveToken{PageID string; UserID int64; Exp time.Time}`;
  `content.SignLive(key []byte, t LiveToken) string`, `content.VerifyLive(key []byte, s string, now time.Time) (LiveToken, error)`.
  Payload `live|page|uid|exp` so a live token never verifies as a content token and vice versa.

- [ ] **Step 1: Failing tests** in `token_test.go`: `TestSignVerifyCarriesUser` (UserID 42 round-trips),
  `TestVerifyAcceptsOldPayload` (hand-built 4-part payload → UserID 0), `TestLiveTokenRoundTrip`,
  `TestLiveTokenIsNotContentToken` (each Verify rejects the other kind), `TestLiveTokenExpires`.
  Run `go test ./internal/content/` — FAIL.
- [ ] **Step 2: Implement**; `signFrameURL` takes the viewer's user id (member) or 0 (public). Add
  `TestFrameURLCarriesUser` in web tests decoding the token from the view page.
- [ ] **Step 3:** `go test ./...` — PASS. Stop and report.

### Task 2: Live kind on pages, role lookup, access-change hook

**Files:** create `internal/db/migrate_5.sql`; modify `internal/db/db.go`, `internal/pages/service.go`,
`shares.go`, `links.go`, `versions.go` (via NewVersion), tests in `internal/pages/`.

**Interfaces — Produces:**
- Migration 5: `ALTER TABLE pages ADD COLUMN live_kind TEXT NOT NULL DEFAULT ''`; tables
  `live_stores(page_id TEXT PRIMARY KEY REFERENCES pages(id) ON DELETE CASCADE, seq INTEGER NOT NULL, bytes INTEGER NOT NULL, records INTEGER NOT NULL)`
  and `live_records(page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE, coll TEXT NOT NULL, id TEXT NOT NULL, data TEXT, seq INTEGER NOT NULL, updated_by INTEGER NOT NULL, updated_at INTEGER NOT NULL, deleted INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(page_id, coll, id))`,
  index `live_records_seq ON live_records(page_id, seq)`.
- `pages.LiveKind(files []File) string`: `"board"` when root `index.html` contains `_rt/whiteboard@1.js`, else `""`.
- `pages.Page.LiveKind string`, set by Create/NewVersion (so RestoreVersion too) and scanned by `pageSelect`.
- `(*pages.Service).Access(ctx context.Context, userID int64, pageID string) (Page, error)`: page with `MyRole` for
  that user id; `ErrNotFound` for none/trashed.
- `(*pages.Service).OnAccessChange(fn func(pageID string))`: fn runs after SetShare, RemoveShare, SetTeamAccess,
  Delete, DisablePublicLink, PurgeTrash (per purged page) and NewVersion.

- [ ] **Step 1: Failing tests**: `TestLiveKindDetection` (table: shell → board, plain page → "", nested
  `sub/index.html` → ""), `TestNewVersionUpdatesLiveKind` (board → plain → board), `TestAccessByUserID` (owner,
  share view/edit, team edit, stranger → ErrNotFound, trashed → ErrNotFound for non-owner),
  `TestOnAccessChangeFires` (each listed mutation calls fn with the page id), `TestMigrate5` (fresh and v4 DBs).
- [ ] **Step 2: Implement.** Run `go test ./...` — PASS. Stop and report.

### Task 3: Live store

**Files:** create `internal/live/store.go`, `ops.go`, `store_test.go`.

**Interfaces — Consumes:** migration 5 tables. **Produces:**
- `type Author struct{ ID int64; Name string }`
- `type Op struct{ Op, Coll, ID string; Data json.RawMessage; Fields map[string]json.RawMessage; IfSeq *int64 }`
  with JSON tags `op, coll, id, data, fields, if_seq`.
- `type Record struct{ Coll, ID string; Data json.RawMessage; Seq int64; Deleted bool }`
- `type Validator func(coll, id string, data map[string]json.RawMessage) error`
- `type RefusedError struct{ IDs []string; Reason string }` (implements error; Reason Vietnamese, short).
- `var ErrLimit = errors.New(...)`, `ErrConflict` (an `if_seq` lost).
- `NewStore(db *sql.DB, now func() time.Time) *Store`
- `(*Store).Apply(ctx, pageID string, by Author, ops []Op, v Validator) (seq int64, applied []Record, err error)`:
  one transaction; validates every op first (shape, ids, sizes, validator on the merged object); `set` replaces,
  `patch` merges top-level fields (`null` removes a field) into the current object, `delete` tombstones;
  `patch`/`delete` on a missing or deleted record → `RefusedError`; any refusal refuses the whole batch; enforces
  record/byte limits from `live_stores`; bumps `live_stores.seq` once per batch and stamps touched rows with it.
- `(*Store).Snapshot(ctx, pageID) (seq int64, recs []Record, err error)`: live records only.
- `(*Store).Since(ctx, pageID string, after int64) (seq int64, recs []Record, err error)`: every row with
  `seq > after`, tombstones included.
- `(*Store).PurgeTombstones(ctx, olderThan time.Time) (int, error)`; wired into `maintain` in `cmd/teampages`.

- [ ] **Step 1: Failing tests**: `TestSetThenSnapshot`, `TestPatchFieldsMerge` (two patches on one id, different
  fields, both kept), `TestPatchNullRemovesField`, `TestPatchAfterDeleteRefused`, `TestBatchIsAtomic` (one bad op →
  nothing applied, seq unchanged), `TestIfSeqConflict`, `TestLimits` (records, record size, page bytes, ops per
  batch), `TestBadIDsAndColls`, `TestSinceIncludesTombstones`, `TestSeqMonotonic`, `TestPurgeTombstones`.
- [ ] **Step 2: Implement.** `go test ./internal/live/` — PASS. Stop and report.

### Task 4: Hub and live HTTP routes

**Files:** create `internal/live/hub.go`, `http.go`, `http_test.go`; modify `internal/content/handler.go` (+ test),
`cmd/teampages/main.go`, `deploy/Caddyfile`.

**Interfaces — Consumes:** Tasks 1–3. **Produces:**
- `content.LiveServer interface{ ServeLive(w http.ResponseWriter, r *http.Request, rawTok, rest string) }`; the
  content handler routes `/t/{raw}/_live/{rest}` to it before token verification and method checks (it verifies
  itself), for GET, POST and OPTIONS; every other path keeps today's behaviour.
- `live.NewHub() *Hub`; `(*Hub).Subscribe(pageID string, c *Client) func()`, `Publish(pageID string, ev Event)`,
  `CloseAll(pageID string)`, `Online(pageID string) []Author`.
- `live.NewServer(store *Store, hub *Hub, pages Access, key []byte, kinds map[string]Validator, now func() time.Time) *Server`
  where `type Access interface{ Access(ctx, userID int64, pageID string) (pages.Page, error); UserName(ctx, id int64) (string, error) }`
  (a small adapter in main over `pages.Service` and `auth.Store`); `pages.OnAccessChange(hub.CloseAll)`.
- Routes:
  - `GET _live/stream?since=n` with a content token (member or public) **or** a live token: SSE
    (`text/event-stream`, `Cache-Control: no-store`, `X-Accel-Buffering: no`). Events: `hello`
    `{seq, me:{id,name,color,canEdit}, liveToken?, snapshot?:[Record], changes?:[Record]}` (snapshot when `since`
    is 0, else `changes` from `Since`), `batch` `{seq, by:{id,name}, ops}`, `presence` `{client, by, cursor,
    selection}` / `{client, gone:true}`, comment ping every 25 s. Refused (403/404) before headers if no access or
    `live_kind` empty.
  - `POST _live/ops` (live token only): body text/plain JSON `{ops, client_batch_id}` → `200 {seq}`;
    `409 {error, refused:[ids]}`; `403`; `413`; `429`. Role re-checked (≥ edit) per request.
  - `POST _live/presence` (live token only): fan-out only, throttled.
  - `OPTIONS` → 204 with `Access-Control-Allow-Methods: GET, POST` (defensive; clients send no preflight).
- `deploy/Caddyfile` content site: `encode` must not compress `text/event-stream`; `reverse_proxy` with
  `flush_interval -1`.

- [ ] **Step 1: Failing tests** (httptest, real SQLite temp DB): `TestStreamHelloSnapshot`,
  `TestStreamSinceReplaysChanges`, `TestOpsBroadcastToOtherStreams`, `TestOpsRefusedForViewer`,
  `TestOpsRefusedAfterUnshare` (stream closed + POST 403), `TestPublicStreamNoToken` (canEdit false, no liveToken,
  names "Thành viên"), `TestOpsWithLiveTokenAfterContentTokenExpiry`, `TestNotLivePage404`, `TestRateLimit429`,
  `TestPresenceFanOutNotStored`, `TestContentHandlerRoutesLive` (other paths unchanged, POST elsewhere still 405).
- [ ] **Step 2: Implement.** `go test ./... -race` — PASS. Stop and report.

### Task 5: Board kind, seeding, MCP tools

**Files:** create `internal/live/board.go`, `board_test.go`; modify `internal/live/http.go` (seed on first
stream), `internal/mcpserver/server.go` (+ test), README "Runtimes".

**Interfaces — Produces:**
- `live.BoardValidator` (`Validator`): coll `elements` requires `type` string and numeric `x`,`y` for placed types
  (not `arrow`), `points` length even and ≤ 8,000 numbers for `stroke`, `image.src` only
  `data:image/(svg+xml|png|jpeg|webp)` ≤ 200 KB; coll `meta` only id `board`, `order` array of ids. Unknown types and
  fields pass.
- `(*live.Server).SeedIfEmpty(ctx, pageID string, version int) error`: if the store has no rows and the version has
  a root `board.json` `{meta, elements:{id:{…}}}`, applies it as one batch by the page owner.
- `(*live.Server).Read(ctx, userID int64, pageID string) (seq int64, meta json.RawMessage, elements []Record, online []Author, err error)`
  and `Write(ctx, userID int64, pageID string, ops []Op) (int64, error)` (edit role, broadcasts like a POST).
- MCP tools `board_read {id}` → `{seq, meta, elements:[{id,…}], online:[name]}` and `board_write {id, ops}` →
  `{seq}`; refused/conflict errors returned as tool errors naming the ids. `pageNotes` gains a short Whiteboard
  paragraph (include lines, `<div id="board"></div>`, content via `board_write`, element subset, Appendix B in
  ≤ 3 sentences). Test asserts `board_write` and `whiteboard@1.js` appear in the publish description.

- [ ] **Step 1: Failing tests**: `TestBoardValidator` (table), `TestSeedOnceFromBoardJSON` (second open does not
  re-seed; edited board not overwritten), `TestMCPBoardReadWrite` (viewer can read, cannot write; write visible
  in a subscribed stream), `TestPublishDescriptionMentionsWhiteboard`.
- [ ] **Step 2: Implement.** `go test ./...` — PASS. Stop and report.

### Task 6: Whiteboard runtime — view and live sync

**Files:** create `internal/runtimes/files/whiteboard@1.js`, `whiteboard@1.css`, `internal/runtimes/whiteboard_test.mjs`,
sample `docs/examples/runtime-whiteboard/index.html` + `board.json`; add `TestWhiteboardRuntimeNames`.

**Interfaces — Consumes:** Task 4 routes. **Produces** (test hook `window.__wb`, used by Tasks 7–8):
`applyOps(state, ops)` (same merge rules as Task 3), `layoutText(text, size, wrap)` estimate, `routeArrow(fromBox,
toBox, fromSide?, toSide?) → points`, `hitTest(state, x, y) → id|null`, `toBoard(view, clientX, clientY)`.

- [ ] **Step 1: Failing node tests** for the five pure functions (merge parity with Task 3 cases; routing straight
  when facing sides < 44 apart; hit-test respects z-order from `meta.order`).
- [ ] **Step 2: Implement** per spec "Whiteboard runtime" view half: connect `base/_live/stream`, render all v1
  types (SVG shapes/arrows/strokes, HTML text with inline marks via textContent-built nodes only), sections, tables,
  `data:` images as `<img>`, placeholder for unknown types; pan/zoom (mouse, wheel, two-finger), fit on open;
  cursors + online strip from presence; reconnect with backoff using `since`; status "Đang kết nối…" / "Mất kết nối";
  light/dark.
- [ ] **Step 3: Verify** with the sample on local dev: two browser tabs, an MCP `board_write` appears in both;
  800-element generated board pans smoothly; screenshots light/dark. Stop and report.

### Task 7: Runtime editing — mouse and keyboard

**Files:** modify `whiteboard@1.js/.css`, `whiteboard_test.mjs`.

**Interfaces — Produces:** `__wb.undoStack` ops inversion `invert(ops, before) → ops`, batching `Outbox` (≤ every
100 ms while dragging).

- [ ] **Step 1: Failing node tests**: `invert` round-trips set/patch/delete; outbox coalesces patches to one id;
  rollback on a 409 restores server state for refused ids only.
- [ ] **Step 2: Implement** (canEdit only): select/shift/marquee, move (sections carry contents; arrows follow),
  resize handles, double-click text edit, Delete/Backspace, toolbar (block, sticky, text, section, arrow by
  dragging from a block edge, pen), 7-swatch colour, Cmd/Ctrl+Z / Shift+Z for own ops, optimistic apply with
  rollback + Vietnamese toast; presence sends cursor + selection; ids `<clientId>:<n>`.
- [ ] **Step 3: Verify** two tabs editing the same element (move vs retype both survive), delete-while-editing
  rollback visible. Stop and report.

### Task 8: Runtime editing — touch

**Files:** modify `whiteboard@1.js/.css`.

- [ ] **Step 1: Implement** per spec touch list with Pointer Events (one code path): one-finger drag element /
  pan empty space, pinch, tap selected to edit text, long-press marquee, floating action bar (xoá, màu, nhân bản,
  đưa lên trên), on-screen undo/redo, ≥ 44 px handles, connector dot for arrows, pen tool.
- [ ] **Step 2: Verify** in a 390×844 touch viewport (built-in browser `resize_window` mobile) and, if available,
  the iOS simulator WebView: create, move, edit Vietnamese text, delete, draw, undo; plus one desktop tab watching
  live. Stop and report.

### Task 9: App surface and docs

**Files:** modify `internal/web/templates/list.html`/rows partial, `view.html`, `internal/web/pages.go` (+ tests),
README.

- [ ] **Step 1: Failing web tests**: list row shows "Bảng trắng" badge for `LiveKind == "board"`; view page shows an
  online-people slot filled from `hub.Online` (names; nothing for public page).
- [ ] **Step 2: Implement**; README "Runtimes" gains Whiteboard (shell, `board.json` seeding, MCP tools, Caddy note).
  `go test ./...` — PASS. Stop and report.

### Task 10: Deploy and end-to-end check (needs the user's go-ahead)

- [ ] Ask the user before deploying. Then back up the DB, deploy the binary (migration 5 runs on start), apply the
  Caddyfile change on the VPS, and check: stream stays open > 2 min through Caddy, two real browsers + one phone edit
  one board, MCP `board_write` appears live, a public link sees updates read-only.
