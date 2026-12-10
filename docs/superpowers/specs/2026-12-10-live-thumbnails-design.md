# Live-page thumbnails

## Why

Whiteboards, sheets and designs show a kind icon in every list; plain pages show a server-rendered image. The renderer already exists (sandboxed headless Chrome, `internal/thumbs`). User approved: a read-only render path for the renderer, re-rendered at most once every 5 minutes after edits.

## Goals, non-goals, anti-goals

- Goal: live pages get a thumbnail of their current state on web, Android and iOS; it refreshes after edits (throttled 5 min).
- Non-goal: live-updating thumbnails, comments or cursors in the image.
- Anti-goal: the render path must not write, must not appear as a viewer (no presence, no "đang xem"), must not see private collections (design comments), and must not be usable as a member identity anywhere (the earlier fix that made render tokens carry no user stays).

## Design

- **Render token.** New content-token kind `r` ("render"): `Token{Render: true, RenderFor: ownerID}`; `Verify` returns `UserID = 0` for it, so every existing `UserID > 0` / `Public` check treats it as nobody. Signed with the same 2-minute TTL as today's render tokens. Only `thumbFrameURL` creates it.
- **Live stream for render tokens.** `live.Server.stream` accepts a render token: access is re-checked as the owner (`RenderFor`) — page live, not trashed, owner still has access — but the client is read-only (`canEdit=false`), gets public-viewer data (no private collections, no live token), is not counted as a viewer and publishes no presence. The hello carries `"final": true` and the server closes the stream right after it.
- **Runtimes.** `live@1.js` and `whiteboard@1.js`: on a hello with `final`, render the snapshot, close the EventSource, never reconnect and never show the connection banner. So the page reaches network idle and Chrome's virtual-time budget completes.
- **When to render.** `thumbFrameURL` allows live kinds. Live edits (the existing `live.Server.OnCommit` hook) enqueue a live thumbnail job, at most once per 5 minutes per page (first edit after a quiet period renders after the debounce, not instantly; a burst renders once). Startup backfill also covers live pages without a thumbnail. Live thumbnails overwrite one file per page (`thumbs/live.jpg`), atomically.
- **Serving.** `thumb_url` is now set for live pages too once the file exists; new field `thumb_rev` (int64, file mtime in Unix seconds) on every page with a thumbnail, so clients can cache by `id@version@rev`. Content route `_thumb.jpg` serves `live.jpg` for live pages. Web list shows the image for live pages (kind badge stays).
- **Apps.** Android and iOS: show the server thumbnail for live kinds when `thumb_url` is present (icon otherwise), cache key includes `thumb_rev`.

## Constraints

- No new dependencies. Comments English, one line. No real domains/IPs/emails. No commit/push.
- The render token must not grant anything a public viewer of that page would not get, except that the page need not be public.

## Left to the builder

Exact struct shapes, where the throttle state lives, test layout.
