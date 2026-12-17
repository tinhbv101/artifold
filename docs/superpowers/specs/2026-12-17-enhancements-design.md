# Enhancements round (12 items)

The owner approved all twelve proposed enhancements. Each item below says what done means.

1. **Whiteboard on phones**: no sideways-scrolling toolbar. Rarely used tools move into a "Thêm" menu; the library, props bar, pen options and other panels open as bottom sheets on narrow screens and never cover each other; dragging a library item out works in any direction (or tap places it). Desktop unchanged.
2. **Concurrent row edits on records** (UML class / ER table): two editors changing different rows of the same record both keep their change. Approach is the builder's call (e.g. compare-and-retry with a row-level re-apply on conflict using `if_seq`, or per-row records); the stored format must stay readable by old clients and MCP.
3. **Notification polish**: opening a page from a push or from "Hoạt động" marks that page's unread notifications read (server endpoint `POST /api/v1/notifications/read {page_id}` plus web/app use); Android "Hoạt động" loads more with `before`; restoring a soft-deleted design comment never notifies again.
4. **Safari and devices**: the whiteboard, Design and Sheets runtimes are checked in WebKit (iOS Simulator Safari via `xcrun simctl`, and Playwright WebKit if it can be installed without touching system settings); PNG export works in Safari or fails with the existing toast; fixes for anything broken.
5. **Live page history**: whiteboards, sheets and design pages keep restorable snapshots: one at most every 10 minutes while edited, one before every MCP write batch over 20 ops and before Mermaid imports/clears, keep 50 per page (older thinned to daily); the web view lists them ("Lịch sử") with time and author, previews by rendering, and restores (owner/editors) as one live batch everyone sees; MCP tools `live_history` and `live_restore`. Snapshots are stored server-side in SQLite, bounded by page size limits.
6. **Pinned comments on whiteboards**: like Design comments — pin to a point or element, threads, replies, resolve, @mentions with notifications, hidden from public links and thumbnails.
7. **Templates**: "Trang mới" offers templates: whiteboard (Retro, Kiến trúc hệ thống, Lưu đồ phê duyệt, Sơ đồ ER mẫu, Mind map), Design (landing page, app 3 màn hình, slide 5 trang) and Sheets (ngân sách, theo dõi công việc). Templates are seed files in the repo; MCP `publish` can name a template.
8. **Exports**: whiteboard selection/board to SVG and PDF (in the browser, like PNG); export a diagram selection back to Mermaid text (flowchart, sequence, ER, class) copied to the clipboard.
9. **Team shape library**: save the selection as a named library item for the whole team (stored server-side, members of the whitelist can add, the author or admin can delete); appears in the library panel under "Của nhóm"; inserted as a fresh copy.
10. **Core split**: `whiteboard@1.js` (~2,200 lines) split into focused files of at most ~800 lines (rendering, arrows, editing, plugin API) with the same behaviour; done after every other whiteboard item lands.
11. **Thumbnails**: server-rendered thumbnails of boards using all modules and diagram types are checked on the VPS-like setup (real Chrome); fix anything missing (module wait, fonts).
12. **Monitoring**: `GET /healthz` (DB, disk free, Chrome render health, last errors) for uptime checks; systemd `Restart=on-failure` with limits; an admin page "Tình trạng" with DB size, disk free, page/live counts, recent errors and thumbnail/export failure counts; optional `TP_ALERT_WEBHOOK` (Slack/Telegram-compatible JSON POST) for server crash-restarts, low disk (<10%) and repeated render failures, rate-limited.

Constraints: same as previous rounds (no code comments, Vietnamese UI copy, tests first, no new dependencies unless unavoidable and named, no real domains/IPs/emails, agents never commit).

## Known limits (accepted at integration)

- Records (item 2): undo of a row edit restores the whole `sections`/`lanes` list, so it can remove another editor's row change made in between; two editors changing the same row at once: the first write wins and the second is dropped without a toast; old clients and MCP still write whole `sections` without `if_seq` and can overwrite a row edit.
- Monitoring (item 12): `/healthz` is unauthenticated and shows the free disk percentage and a 12-character commit hash; failure counters live in memory and reset on restart.
- History (item 5): storage is up to 50 x the page size (gzip'd) per live page; restore replaces whole records (no per-field merge). Snapshots record the live kind and a restore refuses a snapshot of another kind.
- Exports (item 8): the SVG keeps the board's `foreignObject` HTML text, so it opens in browsers but not in Inkscape or Illustrator; the PDF is a raster JPEG. Text that itself contains a Mermaid entity code (for example the literal characters `#59;`) is decoded on re-import.
- Comments (item 6): a thread whose pinned element was deleted has no pin; it stays only in the list, marked "phần tử đã xoá". A removed comment keeps its record with empty text (`gone`).
- Phones (item 1): in landscape, a selection under the top bars shows no action bar until the board is panned (existing rule); the phone CSS uses `:has()`, which needs Safari 15.4 or newer. Library touch behaviour (no native scroll on items, long press) applies to tablets too; tap-to-place works there.
- Notifications (item 3): `Result.Created` leaves out records set again after a delete, so a comment restored by undo never notifies again; once its tombstone is purged, a re-created comment counts as new and notifies.
- Thumbnails (item 11): server renders use the same Chrome renderer as exports; check at deploy by exporting a board that uses every module and looking at one thumbnail file on the VPS.
