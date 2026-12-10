# Realtime design canvas: design

## Intent

The third editable page type, after Whiteboard and Sheets. A team turns natural-language descriptions into visual
work: website screens, clickable prototypes, slide decks, one-pagers and other visuals. Claude does the building:
the user describes what they want in Claude, and Claude writes artboards into an Artifold Design page through MCP.
The team then works on that page in the browser, together and live: they arrange artboards on a canvas, pin
comments on the exact spot that needs changing, fix wording in place, click through prototypes and present slides.
When they want a bigger change, they ask Claude to "apply the comments"; Claude reads the open comments, rewrites the
affected artboards and resolves the comments.

The user chose:
- descriptions are typed in Claude, which writes through MCP; Artifold itself does not call a model;
- light editing in the browser: arrange, comment, edit text in place, click through, present. Figma-style visual
  editing (dragging boxes inside an artboard, colours, spacing, adding elements) is out;
- everything lives in the live store: each artboard is a record holding its HTML.

It reuses the live layer built for Whiteboard and extended for Sheets (`internal/live`, `live@1.js`).

## Goals

- A page can carry a live design: artboards and comments live in the database, not in the page's files.
- Claude creates, rewrites, renames, resizes, moves and deletes artboards through MCP, reads open comments, replies
  and resolves them. People with the page open see each change within about a second.
- Editors in the browser:
  - pan and zoom a canvas of artboards;
  - move, rename, duplicate, reorder and delete artboards;
  - pin a comment to a point on an artboard, reply, resolve, reopen;
  - edit visible text inside an artboard in place.
- Everyone who can view:
  - sees the canvas live, plus who is online;
  - opens an artboard large;
  - clicks through a prototype across artboards;
  - presents a deck of slide artboards full screen;
  - downloads one artboard as a standalone `.html` file.
- Artboard HTML can run its own scripts (prototype interactions) without reaching the page, the app, other artboards
  or any Artifold data.

## Non-goals (v1)

- A prompt box or any model call from Artifold (option B, rejected).
- Visual editing inside artboards: moving or resizing elements, colours, fonts, spacing, adding or removing
  elements. These go through a comment and Claude.
- Character-level merge when two people edit text in the same artboard at once (see "Text editing").
- Version history of artboards (Claude can be asked to keep a copy as another artboard). Image upload. Shared
  component libraries or design tokens across artboards. PDF/PNG export. Animations between artboards.
- Offline editing (same as Whiteboard).

## Anti-goals

- An edit or comment lost silently. A text edit that overwrites a newer Claude rewrite, or the reverse, without the
  person seeing it.
- Artboard code that can read cookies, tokens, other artboards, the comments or the live stream, or navigate the page.
- A viewer, public visitor or expired session being able to write.
- A design change rewriting page files or creating page versions.

## Constraints

- Everything in the Whiteboard spec's Constraints and live store, transport, token and revocation design holds
  (`docs/superpowers/specs/2026-12-08-whiteboard-realtime-design.md`), with the per-kind registry from Sheets
  (`docs/superpowers/specs/2026-12-09-sheets-realtime-design.md`, "Which pages are live").
- Limits for the design kind: 1,000 records (artboards, their HTML records, comments and meta together) and 8 MB per
  page; **artboard HTML up to 700 KB of text**, so its record stays under 1 MB as JSON and a single browser patch
  fits the existing 1 MB POST body cap. The record-size limit, today a global 200 KB, becomes part of `live.Limits`
  per kind (design: 1 MB; boards and sheets keep 200 KB). Other shared caps (POST body 1 MB, hub buffer, write
  deadline, MCP body, 10 MB seed file) stay as they are; 8 MB per page keeps the hello event and the `design.json`
  seed within them. Comments stay small (text up to 4,000 characters).
- Whiteboard and Sheets are in production: the shared-layer change must keep every board and sheet behaving as today.
- Pages are served on the sandboxed content origin (`sandbox allow-scripts …`, no same-origin). Artboards render in
  nested iframes with `sandbox="allow-scripts allow-forms allow-modals"`, no `allow-same-origin`, and
  `referrerpolicy="no-referrer"`, loaded from a `blob:` URL the runtime creates (not `srcdoc`: a srcdoc document
  inherits the parent's base URL, which carries the page's content token, and the stream accepts that token). Each
  artboard then has an opaque origin, and neither `document.baseURI` nor `document.referrer` holds the token; a test
  checks both.
- No new Go dependencies. No network use by the runtime beyond the live endpoints.

## Approaches (decided)

1. **Everything in the live store (chosen).** An artboard is one record holding its HTML; comments are records. Live
   updates, one store, the existing MCP pattern. Cost: an artboard is capped at 1 MB, and a text edit resends the
   whole artboard's HTML.
2. HTML in page files, layout and comments live. Rejected: every Claude rewrite becomes a page version that reloads
   viewers, text edits in the browser would create versions, and two stores can disagree.

Text editing, given HTML stored whole:
- **Edit the HTML and write it back with a seq guard (chosen).** The runtime parses the artboard's HTML, finds the
  edited element by its path, replaces its text, serialises, and writes the artboard's `html` record with `if_seq` set to
  the seq it last saw for that artboard. If anyone changed that artboard in between, the write is refused and the
  person sees the new version with their text kept in a box to re-apply.
- Rejected: text overrides stored apart from the HTML (two sources of truth that Claude must merge), and stable ids
  injected into every text node (rewrites Claude's HTML on every edit).

## Design

### Records

Collections:

- `meta/design` `{v:1, title, order:[artboard ids]}`: `order` is the canvas and presentation order (front to back on
  the canvas, first to last when presenting).
- `artboards/<id>` `{name, kind, x, y, w, h, start?, gone?}`: the layout record. Moves, renames and resizes touch only
  this small record.
- `html/<id>` `{html}`, same id as its artboard: the content record, at most 700 KB of text. Kept apart so a move
  never resends the HTML and never trips a guarded text edit, and so `if_seq` (which the store checks per record)
  guards exactly the content.
  - `kind`: `web` (default 1440×900), `mobile` (390×844), `slide` (1920×1080), `doc` (one-pager, 1200 wide, height
    from content up to 10,000) or `other`.
  - `x`, `y`: position on the canvas in px; `w`, `h`: the artboard's own size in CSS px (1–10,000).
  - `start: 1` marks the prototype start artboard.
  - Deletes are soft (`gone: 1`) for 30 days, so undo works and comments keep their target; compaction then drops
    the artboard, its `html` record and its comments, as Sheets does. Gone artboards count toward the limits; when a
    write would pass the cap, the server first drops gone artboards (with their HTML and comments) of any age, as
    Sheets' reclaim does.
- `comments/<id>` `{board, x, y, text, by, at, parent?, resolved?, gone?}`
  - `board`: artboard id. `x`, `y`: the pin as fractions 0–1 of the artboard size, so pins survive resizes.
  - `parent`: the id of the first comment of a thread for replies; replies carry no pin.
  - `by` (display name), `uid` (user id) and `at` (server time) are stamped by the server on creation through a
    new optional `Kind` hook that sees the writer (`Stamp`); values sent by the client are replaced. Edits to `text`
    and deletes are allowed only when the writer's id equals `uid`; any editor may set or clear `resolved`. Boards and
    sheets leave the hook nil.
  - `resolved: 1` on the thread's first comment closes the thread.
  - Authors edit and delete their own comments; editors resolve and reopen any thread.

Validation (`design.Validate`, server side): exact field names and types, the size limits, `kind` from the list,
`board`/`parent` pointing at ids of the right collection (checked in `Check` against the merged state), unknown
collections refused. `Check` also keeps `meta.order` free of unknown ids.

### Rendering artboards

- The runtime is `design@1.js` + `design@1.css` (shell loads `live@1.js` first). Marker `_rt/design@1.js`, seed file
  `design.json`, label "Thiết kế".
- Each visible artboard is an `<iframe>` loading its blob URL, with the sandbox above, sized `w×h` and scaled with a CSS transform to
  the canvas zoom. Off-screen artboards and artboards drawn smaller than about 120 px wide show a placeholder with
  their name instead of a live frame; at most 12 live frames at once. A frame is rebuilt (new blob, old one revoked) only when its `html` record changes.
- The runtime appends a small bridge script to each artboard document before making its blob (as the last child of
  `<body>`). The bridge talks to the
  runtime only through `postMessage` with a per-frame random token, and only does three things:
  - prototype links: a click on `<a href="#artboard:Name">` or an element with `data-goto="Name"` posts "go to Name";
  - text editing mode (below);
  - reports the document height for `doc` artboards.
- The runtime ignores any message without the frame's token or from a window that is not that frame. Artboard code
  can post anything; the worst it can do is ask to navigate to another artboard of the same design.

### Canvas

- Pan by drag on the background, space+drag, or two fingers; zoom with ctrl/cmd+wheel, pinch, or the zoom control
  (10–200%), "Vừa màn hình" fits all artboards.
- Select an artboard by clicking its title bar; drag the title bar to move; shift-click to select several; arrange
  moves are batched as `x`/`y` patches. Rename by double-clicking the title. Duplicate, delete, "Đưa lên trước"/"Đưa
  ra sau", set as prototype start, from a menu. Undo/redo for own canvas actions, with the same "do not clobber a
  newer remote change" rule as Sheets.
- Presence: online avatars as in Whiteboard; a coloured outline on the artboard another editor has open or selected.
- Phone: view, pan, zoom, open, comment, present and click through work; moving artboards and text editing are
  desktop only in v1.

### Focus view, prototype and present

- Open an artboard large (double-click or "Mở"): the artboard at 100% (or fit-to-width), live and interactive, with a
  strip of the other artboards; Escape returns to the canvas.
- Prototype: "Chạy thử" opens the start artboard (or the selected one) full screen; links navigate between artboards;
  Back returns along the path; Escape exits.
- Present: "Trình chiếu" shows the `slide` artboards in `order`, full screen, scaled to fit, with ←/→, Space, F,
  number + Enter, and a counter. Same keys as `slides@1`.

### Comments

- Comment mode (key C or the toolbar): click a point on an artboard to drop a pin and type. Pins show as numbered
  markers on the artboard on the canvas and in the focus view; a side panel lists threads, open first, filterable by
  artboard. Replies, resolve and reopen from the panel or the pin.
- Viewers can read comments. Commenting needs edit rights in v1 (Artifold has no separate comment role). Public
  visitors see no comments: a new optional `Kind` field lists collections withheld from public streams (hello,
  replay and batches); design sets it to `comments`, boards and sheets leave it empty, so their streams are
  unchanged.

### Text editing

- "Sửa chữ" mode (key T, desktop): the bridge marks text-bearing elements in the frame editable (elements whose
  direct children are only text and inline formatting, such as headings, paragraphs, buttons, links, list items,
  table cells), blocks the frame's own click handlers while in this mode, and posts the element's path (child
  indexes from `<body>`) and new text on commit (Enter or blur; Shift+Enter for a line break; Escape cancels).
- The runtime applies the change to its own parse of the stored `html` (`DOMParser`), checks that the node at that
  path still has the old text, writes the new text as text (never as HTML), serialises, and sets the artboard's
  `html` record with `if_seq` = the seq of that record it last saw. Several edits made within a second on one artboard
  go as one write. In the outbox a guarded write is never merged into another queued op, so its guard is never lost.
- On a refusal (someone else or Claude changed the artboard), the frame reloads with the new HTML and a small box
  shows "Nội dung đã thay đổi, bạn sửa lại nhé" with the person's text, copyable. Nothing is applied silently.
- Text edits are undoable (an undo is another guarded patch with the previous HTML of that element).
- Vietnamese IME: the `isComposing` guard as in Sheets.

### Claude / MCP

- `design_read {id, artboard?}`: title, the artboard list in order (id, name, kind, size, position, start, a short
  outline of each artboard's headings and buttons, its HTML size), open comment threads with replies, who is editing,
  and `seq`. With `artboard`, also that artboard's full `html` and `html_seq` (the seq of its `html` record).
- `design_write {id, ops, if_seq?}`, ops applied atomically, at most 50 per call:
  - `{add: {name, kind?, w?, h?, x?, y?, html}}`: placed to the right of the last artboard when x/y are omitted;
  - `{update: {artboard, name?, kind?, w?, h?, x?, y?, html?, html_seq?, start?}}`: an update that changes `html`
    must carry the `html_seq` from `design_read`; if the artboard's HTML changed since (a person edited text), the call
    is refused with a message to read again and merge, so Claude never overwrites a newer human edit;
  - `{delete: artboard}` (soft);
  - `{reply: {thread, text}}`, `{resolve: thread}`, `{reopen: thread}`, `{comment: {artboard, x, y, text}}`;
  - `{order: [artboard ids or names]}`.
  - Artboards can be named by id or by exact name.
- The tool descriptions tell Claude how to write good artboards: one complete HTML document per artboard, inline CSS
  and scripts, no external fonts required, data-URL images kept small, `#artboard:Name` or `data-goto` for prototype
  links, `kind:"slide"` at 1920×1080 for decks, plain text in text elements so people can edit it, and to read open
  comments, apply them, then reply and resolve.
- The publish notes gain a Design paragraph (shell, `design.json` seed format `{artboards:[{name, kind, html, …}]}`).
- Writes broadcast like browser writes, under the caller's name.

### App UI and export

- Badge "Thiết kế" in lists; no thumbnail for design pages (as boards).
- "Tải .html" on an artboard (the runtime builds a Blob of its stored HTML, without the bridge, and downloads it);
  this works for anyone who can view, including public links, since it carries only what the viewer already sees.

## Calls made while writing (builder's)

- Comments require edit rights; viewers read them; public visitors do not see them.
- 700 KB of HTML per artboard, 8 MB and 1,000 records per design page; max 12 live frames on screen.
- Layout and HTML in separate records; HTML rewrites from Claude require `html_seq`.
- Artboards load from `blob:` URLs, not `srcdoc`, so the content token cannot leak into artboard code.
- Comment authorship stamped server-side through a new `Kind` hook; comments withheld from public streams through a
  new per-kind field. Both hooks are nil for boards and sheets.
- Pins stored as fractions of the artboard size.
- Text edit identified by element path plus old-text check, not by injected ids.
- Moving and text editing are desktop-only in v1; phones view, comment and present.

## Left to the builder

- Exact bridge protocol and the editable-element heuristic, the outline format in `design_read`, layout of the canvas
  toolbar and comment panel, placeholder look, keyboard map beyond the keys named here.
