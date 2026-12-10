# Export pages to PDF and PNG

## Why

People want to hand a page to someone outside Artifold: a one-pager as PDF, a slide deck as PDF, a screen or artboard as PNG, and Claude wants the same file to attach elsewhere. Today only sheets export (.xlsx) and a design artboard exports as raw .html. The sandboxed headless Chrome behind the guard proxy (`internal/thumbs`) already renders every page for thumbnails; export reuses it on demand. User approved the direction: reuse server Chrome; buttons on web and both apps; an MCP tool; one export per person at a time, about 30 s max, nothing kept on the server.

## Goals, non-goals, anti-goals

- Goals:
  - Plain page: PDF (whole page, printed) and PNG (first screen).
  - Whiteboard and sheet: PNG of what the page shows.
  - Design: PNG of one artboard at its own size; PDF of all slide artboards, one slide per PDF page, in canvas order.
  - Download from web (view page), Android, iOS; MCP tool `export` for Claude.
- Non-goals: full-page PNG of long plain pages, PDF for whiteboards/sheets, export of a single sheet tab or a whiteboard region, server-side storage or sharing links of exports, batch export.
- Anti-goals:
  - Export must not widen access: the requester must be able to view the page; the rendered data is what the existing render tokens give (plain: same as thumbnails; live: public-viewer data, so design comments and cursors never appear).
  - Export must not become a way to run Chrome without bound: a stuck or hostile page cannot hold Chrome past the time limit, and one person cannot queue many renders.
  - No new path for page code to reach the server or the network beyond what thumbnails already allow (same proxy, same sandbox, same env scrubbing).

## Approaches considered

1. **Reuse the thumbnail Chrome CLI per request (chosen).** Run `chrome-headless-shell` once per export with `--screenshot` or `--print-to-pdf`, synchronously in the request, under a global slot limit. Small: new flags on the existing runner, one handler, small runtime hooks for design. Cost: PNG is viewport-sized only (no full-page capture on the CLI).
2. **Drive Chrome over the DevTools protocol.** Full-page screenshots, per-element clips, wait-for-selector. Costs a CDP client (dependency or a hand-written websocket client) and a long-lived browser process; more attack surface and code than v1 needs.
3. **Client-side export in the browser (html2canvas / window.print).** No server cost, but artboards run in isolated blob frames that canvas capture cannot read, results differ per device, and MCP would get nothing.

## Design

### Formats per page kind

| Kind | `pdf` | `png` |
|---|---|---|
| plain | page printed by Chrome, page's own print CSS, A4 unless the page sets `@page size`, backgrounds kept | first screen 1280×800 CSS px at 2× (2560×1600) |
| board | — | 1600×1000 at 2×, the board as its final-hello render fits it |
| sheet | — | 1600×1000 at 2× |
| design | slide artboards only, page size = each slide's w×h, one per page, canvas order | one artboard (`artboard` param required) at w×h, 2× unless w·h·4 > 16 M px, then 1×; `doc` artboards grow taller than their stored h, so they render in a window up to 6000 CSS px tall and the server trims the blank rows below the content |

Unsupported pairs answer 404 with a short message; a design PDF with no slides answers 409 "Không có slide nào".

### Render runner

- `internal/thumbs.Chrome` gains a general entry: `Capture(ctx, url, Capture{Kind: PNG|PDF, W, H, Scale})` returning raw bytes; `Render` (thumbnails) becomes a call to it plus the existing JPEG conversion. Same profile/tmp handling, process-group kill, env scrubbing, URL check, proxy flags. PDF adds `--print-to-pdf=<out> --no-pdf-header-footer`; PNG uses `--screenshot`, `--window-size=W,H`, `--force-device-scale-factor=Scale`.
- Export timeout 30 s (thumbnail stays 20 s). Output read back with a size cap (PNG 40 MB, PDF 50 MB); over the cap is an error, not a truncated file.
- Verified on the VPS Chrome: `--print-to-pdf` honours CSS `@page { size: 1280px 720px; margin: 0 }`, one page per `break-after: page`, no header/footer.

### Export service

- New `internal/export` (or a file in `internal/thumbs`; builder's call): `Export(ctx, userID, pageID, format, artboardID) (data []byte, mime, filename string, err error)`.
- Access: `pages.Service.Access(ctx, userID, pageID)`; trashed pages refuse. The URL Chrome loads is signed the same way thumbnails sign theirs (plain: the member uid-0 token for the current version; live: the render token for the owner), so export shows exactly what a thumbnail would, at full size.
- Limits: a global semaphore of 2 concurrent Chrome exports (VPS has 4 cores; thumbnails keep their own single worker), and one in-flight export per user. A second request from the same user while one runs gets 429 "Đang xuất một file khác"; a full global slot waits up to 10 s then 503 "Máy chủ đang bận".
- Filename: page title (or artboard name) + `.pdf`/`.png`, same RFC 5987 helper as the .xlsx export (`sheet.ContentDisposition`, generalised to take the extension).
- Nothing written outside Chrome's throwaway profile; bytes stream to the client and are dropped.

### Design runtime hooks (`design@1.js`)

Only active on a final (render-token) hello, so a normal viewer can never trigger them:
- `#only=<artboardId>`: show that one artboard alone at 1:1, top-left at 0,0, no canvas chrome, page background transparent-white; the window size the server picks equals the artboard's w×h.
- `#print=slides`: lay every slide artboard out in canvas order, each in a block of its own w×h with `break-after: page`, and inject `@page { size: <w>px <h>px; margin: 0 }` per slide (named pages, or one size when all slides share it), plus `print-color-adjust: exact`.
- Artboards keep running in their isolated frames; the hooks only change layout. A frame that reports its height later is fine: Chrome waits on the virtual-time budget as for thumbnails.

### Entry points

- Web: `GET /a/{id}/export.{pdf|png}[?artboard=<id>]` (session auth, `read`). View page gets a "Tải về" menu listing what the kind supports: plain → PDF, PNG; board/sheet → PNG (sheet keeps .xlsx); design → "PDF các slide" and, in the artboard focus view, "Tải PNG" beside the existing "Tải .html".
- API: `GET /api/v1/pages/{id}/export.{pdf|png}[?artboard=]` (bearer). Page JSON gains `exports: ["pdf","png"]` (formats the kind supports) so apps show only valid items; `export_url` (.xlsx) stays.
- Apps: the page menu gains "Export PDF"/"Export PNG" from `exports`; the file goes through the same share/save path the .xlsx export already uses (Android share sheet / iOS share sheet), with the same one-at-a-time guard. Design artboard PNG stays web/MCP only in v1.
- MCP: tool `export {id, format: "pdf"|"png", artboard?}`. Clients accept only small results (a few MB images, ~25k tokens text), so:
  - `png`: renders as above, then returns MCP image content downscaled to at most 1568 px on the long side (JPEG q85), so Claude can see it, plus the web download link for the full-size file.
  - `pdf`: does not render; returns the web download link (`<app>/a/{id}/export.pdf`), which needs the user's login, so no new token or public link exists.
  Same access check as the web; PNG counts against the same limits.
- Version: exports always use the page's current version. The web menu is hidden while an older version is open; the API route takes no version.

## Constraints

- No new dependencies. Comments English, one line. No real domains/IPs/emails in repo files. No commit/push.
- Export only when Chrome is enabled (`TP_CHROME` set and the startup check passed); otherwise the routes answer 503 and `exports` is empty, so clients hide the menu.
- Errors to clients never include the signed URL or Chrome stderr.

## Calls made without asking (check these)

- PNG of a plain page is the first screen only (CLI cannot capture full height); full-page needs approach 2 later.
- Whiteboard and sheet export PNG only; design PDF contains slides only.
- Artboard PNG is web and MCP only in v1; apps get page-level exports.
- Global limit 2 concurrent exports, 1 per user, 30 s each.
- MCP returns a downscaled PNG preview plus a login-only download link; PDF via MCP is the link only.
- Exports always use the current version; the menu hides on older versions.
- Long `doc` artboards: up to 6000 CSS px tall, blank rows trimmed.
- First plan step: on the VPS, confirm Chrome prints the design's sandboxed blob iframes and mixed `@page` sizes before building the slide PDF on it.

## Left to the builder

Package placement, exact struct shapes, how the web menu is built (htmx/Alpine pattern already in `view.html`), test layout.
