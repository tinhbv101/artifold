# Realtime whiteboard: design

## Intent

claude.ai has a Whiteboard artifact type: an infinite canvas of blocks, text, arrows, sections and pen strokes that a
team rearranges together, with live cursors, and that Claude fills through tools. Artifold pages today are static files
in a sandboxed iframe: nobody can change them in the browser. The user wants the same whiteboard on Artifold, editable
in the browser by several people at once, saved on the server, and fillable by Claude through MCP.

This is the first of three editable types (Whiteboard, then Sheets, then Design). It builds the shared live-sync layer
the other two will reuse, so that layer is designed for "a page has a live store of records", not for boards only.

## Goals

- A page can carry a live board: its elements live in the database, not in the page's files.
- People with edit access change it in the browser; everyone who has the page open sees each change within about a
  second, plus the other editors' cursors and names.
- Concurrent edits to different elements never lose anything. Concurrent edits to different fields of one element
  (one person moves it while another retypes it) both survive.
- Claude reads and writes the board through MCP, and people watching see Claude's changes live.
- Viewers and public-link visitors see the board live, read-only.

## Non-goals (v1)

- Character-level merging of two people typing into the same text at the same time (the later write wins for that
  field). This is the accepted trade-off of the chosen approach.
- Embeds (claude.ai `html` elements), image uploads, stickers/votes, board pages (multiple canvases), comments on the
  board (Artifold's page comments already exist), version history / restore of board content.
- Sheets and Design editors (later specs, same sync layer).
- Offline editing. A client that loses its connection shows that it is offline and blocks edits until it reconnects.

## Anti-goals

- Losing someone's work silently: a write that is refused (permission, size, conflict on delete) must be visible to
  the person who made it.
- A viewer, public visitor, or expired session being able to write.
- A board change rewriting page files or creating page versions.

## Constraints

- Single Go binary, SQLite, one VPS behind Caddy. One process: in-memory fan-out is fine.
- Content origin serves `/t/{token}/…` under `sandbox allow-scripts …` CSP: opaque origin, no storage, no cookies.
  Content tokens are HMAC-signed, 15 min TTL, and today carry page id, version and member/public, but no user.
- The app page reloads the iframe only on focus/visibility after the token expired; a running iframe keeps running.
- Pages roles: none < view < edit < owner, via owner, `page_shares` and `team_access`.
- No new Go dependencies unless unavoidable (approach 1 was chosen partly to avoid them).
- Runtimes are served from `_rt/` (embedded, versioned names), as built for Data/Docs/Slides.

## Approaches (decided)

1. **Go server, per-element records, field-level last-write-wins, SSE down + POST up (chosen).** All Go and
   `net/http`, no new process, fits the token model.
2. Yjs CRDT in the browser, Go relays and stores the update log. Character merging, but the server can't read or
   validate the data, and compaction depends on clients.
3. A Node y-websocket sidecar. Most mature, but a second service, two auth systems, WebSocket through Caddy.

The user picked 1, Whiteboard first.

## Design

### Live store (shared layer, `internal/live`)

- A page may have a live store: a set of records `(page_id, coll, id) → JSON object`, plus a page-wide sequence number.
  For a board, `coll` is `elements`, plus one `meta` record (`board/meta`: title, `order`).
- Table (migration 5):
  `live_records(page_id, coll, id, data TEXT JSON, seq INTEGER, updated_by INTEGER, updated_at INTEGER, deleted INTEGER)`,
  primary key `(page_id, coll, id)`, index `(page_id, seq)`; and `live_stores(page_id PK, seq INTEGER, kind TEXT)`.
  Deleted records are kept as tombstones (`deleted=1`, `data` null) so late clients learn of the delete; tombstones
  older than 30 days may be purged.
- **Op format** (one write = a batch of ops, applied atomically in one transaction):
  - `{"op":"set","coll","id","data":{…}}` creates or replaces a record.
  - `{"op":"patch","coll","id","fields":{…}}` merges top-level fields (a field set to `null` is removed). This is the
    normal edit; it is what makes "move" and "retype" on one element both survive.
  - `{"op":"delete","coll","id"}`.
  - Optional `"if_seq": n` on any op: refuse the batch if that record's `seq` is now higher (used by MCP writes, like
    `base_version` today). Browser edits don't send it (LWW).
- The server assigns each applied batch the next page `seq`, stamps every touched record with it, and broadcasts
  `{seq, by:{id,name}, ops}` to all open streams of that page. A patch on a deleted record is dropped (reported back as
  refused for that id), not resurrected.
- Limits (constants, can become config later): 2,000 live records per page, 200 KB per record, 4 MB per page, 100 ops
  per batch, 1 MB per request, 20 batches per second per user per page.
- Validation: the store validates only shape (ids `[A-Za-z0-9_.~:@+-]{1,40}`, coll names, JSON object, sizes). The
  board kind adds a validator for element `type` and known fields so junk can't render.

### Transport (content origin)

- New routes under the existing token prefix, checked before page files like `_data`/`_rt`:
  - `GET /t/{tok}/_live/stream?since=<seq>`: SSE. First event `hello`:
    `{seq, me:{id,name,color,canEdit}, liveToken, snapshot?}`. With `since` older than what the server can replay
    (or 0), it sends the full snapshot (all live records); otherwise the batches after `since`. Then `batch` events
    as they happen, `presence` events, and a `ping` comment every 25 s.
  - `POST /t/{liveToken}/_live/ops`: body `{ops:[…], client_batch_id}` → `{seq}` or `{error, refused:[ids]}`.
  - `POST /t/{liveToken}/_live/presence`: `{cursor:{x,y}|null, selection:[ids]}`; server throttles to 10/s per client
    and fans out; never stored.
- Requests use `Content-Type: text/plain` bodies holding JSON so the opaque-origin `fetch` needs no CORS preflight;
  responses keep `Access-Control-Allow-Origin: *`, no credentials.
- **Identity in tokens.** Member content tokens gain the user id (`kind m` payload grows a user field; old tokens stay
  verifiable until they expire). The stream resolves the user's role on the page at connect time.
  `hello.liveToken` is a separate signed token `{page, user, role, exp = now + 12 h}` used for POSTs and reconnects, so a
  board left open past the 15-min content token keeps working. Public-link tokens get a stream with `canEdit:false`
  and no liveToken.
- Revocation: when a share, team access or the page itself changes (unshare, delete, trash), the hub closes that
  page's streams; clients reconnect with their liveToken, and the server re-checks the role on every reconnect and on
  every POST (role lookup is one indexed query).
- Caddy: SSE must not be buffered or compressed (`encode` must skip `text/event-stream`; set
  `flush_interval -1` on the content site). The deploy Caddyfile example is updated.

### Whiteboard runtime (`_rt/whiteboard@1.js` + `.css`)

- A page opts in with the usual include lines and `<div id="board"></div>`; its files are just that shell. The board
  content is the live store, not files.
- Element format: the claude.ai Whiteboard format (so Claude's knowledge and migrated boards carry over), v1 subset:
  `shape` (kinds rect, rounded, ellipse, diamond, pill; color, stroke, hollow, text, size, textAlign), `text`
  (size, wrap, color, textAlign, inline marks `**bold**` `*italic*` and `- ` lists), `container` (section with
  title), `arrow` (`from`/`to` element ids or a point, sides, head/heads, dash, label, auto right-angle routing; `bends`
  ignored in v1 and routed by the runtime), `stroke` (pen line, points), `table` (cols/rows/fills), `image` with
  `data:` `src` only (incl. Claude's SVG drawings). `board/meta` `{v:1,title,order}` gives z-order. Unknown types render
  as a labelled placeholder and are kept untouched.
- Viewing: pan (drag empty space / space+drag / two-finger), zoom (wheel/pinch, 10%–400%), fit-to-content on open,
  live cursors with name labels, a "who's here" strip, connection state ("Đang kết nối…", "Mất kết nối").
- Editing (canEdit): select (click, shift-click, marquee), move, resize (shapes/containers/images/tables), edit text
  in place (double-click), delete (Delete/Backspace), add from a small toolbar (rounded block, sticky = yellow rounded,
  text, section, arrow by dragging from a block's edge, pen), change color from a 7-swatch palette, local undo/redo
  of your own ops (Ctrl/Cmd+Z, Shift+Z). Moving a section moves what lies inside it. Arrows follow their ends.
- Touch (phones and tablets, including the iOS/Android WebView apps) edits too, not just views:
  - one finger on an element: select and drag it; on empty space: pan; two fingers: pan + pinch zoom;
  - tap a selected block or text: edit its text (on-screen keyboard); long-press empty space: marquee select;
  - a floating action bar on the selection: delete, colour, duplicate, bring to front; undo/redo buttons in the
    toolbar (no keyboard needed);
  - resize via handles at least 44×44 px touch targets; arrows by dragging from a visible connector dot on a
    selected block; pen draws with one finger while the pen tool is active;
  - one code path: Pointer Events for mouse, pen and touch.
- Optimistic UI: local edits apply at once and are sent batched (≤ every 100 ms while dragging; final position on
  drop). A refused batch rolls the affected elements back to server state and shows a short message in Vietnamese.
- Rendering: SVG for shapes/arrows/strokes, HTML for text (foreignObject or overlaid divs: builder's call), so
  Vietnamese text wraps correctly. Must stay smooth with 800 elements.
- Light and dark, Vietnamese UI strings, no storage, no third-party fetches.

### Claude / MCP

- `board_read {id}` → `{seq, meta, elements:[{id,…}], editors_online}` for a page the caller can view.
- `board_write {id, ops}` → `{seq}`; same op format as the browser plus optional `if_seq`; caller needs edit. People
  watching see it live, attributed to the caller's name.
- `publish`/`update` notes gain a Whiteboard paragraph: the shell include lines, that content goes through
  `board_write` not files, the element subset, and the layout guidance from claude.ai condensed to a few lines.
- Seeding: a page published with a root `board.json` (`{meta, elements}`) seeds an empty store once, on first open or
  first `board_read`; after that `board.json` is ignored. This is also the migration path for claude.ai boards.

### App UI

- Page list/view mark live pages ("Bảng trắng"); the view page shows who's online (from the hub) next to Share.
- Nothing else in the app changes: sharing, team access and public links already express who can edit.

### Which pages are live

- A page's live kind is derived from its **current version** at publish/update time: `board` if its root `index.html`
  references `_rt/whiteboard@1.js`, else none. Stored as `pages.live_kind` (migration 5), recomputed on every
  publish, update and version restore.
- Store rows are created lazily by the first accepted write or seed. Seeding from the current version's `board.json`
  happens on the first authorized open (any role, including public) or first `board_read`, attributed to the owner;
  a seed that fails is not retried for that version. Otherwise only editors (browser or MCP) cause writes, and
  reading an empty store returns an empty board.
- Writes to a page whose `live_kind` is none are refused (`không phải bảng trắng`). If a later update drops the shell,
  the records stay in the database untouched and come back if the shell returns. Trash hides the page as today;
  purge deletes the records with the page (`ON DELETE CASCADE`).
- Sheets and Design will add their own runtime names to the same detection.

## Calls made while writing (builder may revisit with reason)

- Field-level LWW with server `seq`, no vector clocks: one process orders everything.
- Tombstones kept 30 days; no board history in v1. Page version restore never touches the board.
- liveToken TTL 12 h; content token gains user id.
- Public visitors see editors' cursors labelled "Thành viên", not names or emails.
- Element format follows claude.ai's, subset above; `html` embeds excluded for security and scope.

## Left to the builder

- Internal structure of the hub (per-page goroutine vs mutex), SSE replay buffer size.
- Rendering technique details, arrow routing algorithm, hit-testing.
- Exact toolbar look (match docs@1/slides@1 warm palette).
- Test strategy beyond: Go tests for store ops, conflicts, limits, auth/revocation, SSE replay; node tests for the
  runtime's pure parts (op merge, routing, hit-test); a two-client end-to-end check in a real browser, one of them a phone-sized touch viewport (and the iOS simulator if available).

## Appendix A: element format (v1 subset, from claude.ai's Whiteboard type)

Board coordinates are CSS px on an unbounded plane; `x`,`y` are the **top-left** of an element's box.

- `board/meta`: `{v:1, title, order:[ids back to front]}`. Ids: 1–40 chars of `[A-Za-z0-9_.~:@+-]`, not all dots.
  New ids from Claude are `e1`, `e2`, … above the highest; the browser uses `<clientId>:<n>` to avoid collisions.
- `shape`: `{type, kind, x, y, w, h, color?, stroke?, hollow?, text?, size?, textAlign?}`. `kind` rect | rounded |
  ellipse | diamond | pill (other claude.ai kinds render as rounded). Block `color`: yellow | peach | pink | green |
  blue | purple | white | `#rrggbb`; default green. `stroke`: ink | terracotta | blue | green | purple | `#rrggbb`.
  `size`: small 14 | body 16 | large 28 | title 48 | huge 96 (default: text 15px in blocks). `textAlign` left | center
  (default) | right. A sticky note is a yellow `rounded` shape.
- `container` (section): `{type, x, y, w, h, text, color?}`; title drawn 28 px above the box, one line.
- `text`: `{type, x, y, text, size?, color?, wrap?, textAlign?, placeholder?}`; no w/h (measured); `wrap` = wrap width.
  Inline marks: `**bold**`, `*italic*`, `***both***`, backtick code, `[label](https://…)`, lines starting `- ` / `1. `.
  Max 4,000 chars.
- `arrow`: `{type, from, to, fromSide?, toSide?, label?, head?, heads?, dash?, color?}`. `from`/`to`: an element id or
  a point `[x, y]`. Sides top | right | bottom | left. `head` end (default) | both | none; `heads [from,to]` each none |
  arrow | circle, wins over `head`. Right-angle legs; straight when facing sides are < 44 apart. `bends` kept, ignored.
- `stroke` (pen): `{type, x, y, points:[x0,y0,x1,y1,…] relative to x,y, color?, width?}`; ≤ 4,000 points; ≥ 3 points
  are smoothed.
- `table`: `{type, x, y, cols:{cid:{at,w}}, rows:{rid:{at, cid:text…}}, fills?:{rid:{cid:color}}, size?, textAlign?}`;
  row `at` 1 is the header (bold).
- `image`: `{type, x, y, w, h, alt, src, by?, style?}`; v1 accepts only `data:image/(svg+xml|png|jpeg|webp)` src up to
  200 KB (SVG drawn as an `<img>`, never inline, so its scripts can't run).
- Any field not listed is kept and round-tripped unchanged; any other `type` (note, sticker, html, link, …) renders as
  a labelled grey placeholder and is kept.
- Common optional fields kept: `groups:[ids]` (move together), `locked` (can't be moved/removed in the UI),
  `page` (ignored in v1; everything is one canvas).

## Appendix B: guidance for Claude (to condense into MCP notes)

Lead with a title (`text`, size title) and a short summary; things people will move are one block each; ≤ 4 colours
meaning one thing each; keep a new board within about 1,500 × 750; 24 px between neighbours, 64 where an arrow runs,
144 with a label; align centres of what an arrow joins; tables for point-by-point comparison; time runs left to right
at a fixed scale; read before changing a board others edit, write only what changes, never rebuild.

## Appendix C: security notes (from review)

- Page code runs in the same document as the runtime, so a script written by any editor of the page can read the
  viewer's content token and live token. Accepted risk: a live token only writes that page's live records, the role is
  re-checked on every POST and reconnect, and a page editor can already change the board. Impact is attribution: such
  a script could write under another viewer's name for up to 12 h. A `connect-src` restriction was rejected because
  existing pages fetch other origins. Revisit if boards ever hold data more sensitive than their page.
- A member content token with `UserID 0` (old payload or a signer bug) carries no identity: no live token, no writes.
- Live tokens carry no role; the server always looks the role up.
