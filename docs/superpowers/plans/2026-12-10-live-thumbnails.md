# Live-Page Thumbnails Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development.

**Goal:** Thumbnails for whiteboard/sheet/design pages, re-rendered at most every 5 minutes after edits, shown on web and both apps.

**Spec:** docs/superpowers/specs/2026-12-10-live-thumbnails-design.md

## Global Constraints

- Render token kind `r`; `Verify` yields `UserID == 0`, `Public == false`, `Render == true`, `RenderFor == ownerID`; TTL 2 minutes (existing `renderTokenTTL`).
- Render stream: read-only, public-viewer data (no private colls), no live token, no presence, not counted toward viewer limits beyond the per-page total, hello has `"final": true`, stream closes after hello.
- Live thumbnail: one file `<data>/pages/<id>/thumbs/live.jpg`; throttle 5 minutes per page; API `thumb_rev` = file mtime Unix seconds.
- No new modules. English one-line comments. No real domains/IPs/emails. No commit/stage/push.

## Review Focus

1. A render token used against `/ops`, presence, livedata (Notion), or any route that checks `UserID > 0` must be refused.
2. Render token for a trashed page, a non-live page, or an owner who lost access → 403/404, no data.
3. A design page's comments never reach the render stream.
4. 100 edits in a minute → one render; edits after the render → next one ≥ 5 min later; no goroutine/timer per page leak.
5. Runtimes: `final` hello never triggers the disconnected banner or a reconnect loop; normal viewers unaffected.

---

### Task 1: Server — render token, render stream, live thumbnail jobs, API/web

**Files:** `internal/content/token.go` (+test), `internal/content/handler.go` (`_thumb.jpg` for live), `internal/live/http.go` (+test), `internal/thumbs/service.go` (+test), `cmd/teampages/main.go` (+test), `internal/api/pages.go` (+test), `internal/web/templates/_page_rows.html`, `internal/web/pages.go`.

- [ ] Tests first for every Review Focus item 1–4, token round-trip for kind `r`, API `thumb_url`/`thumb_rev` for a live page once `live.jpg` exists, web row renders `<img>` for a live page with a thumbnail.
- [ ] Implement. `go vet ./... && go test ./...`.

### Task 2: Runtimes — `final` hello

**Files:** `internal/runtimes/files/live@1.js`, `internal/runtimes/files/whiteboard@1.js`, their `*.test.mjs`.

- [ ] Tests first: a `final` hello renders the snapshot, closes the stream, schedules no reconnect, shows no banner; a normal hello unchanged.
- [ ] Implement. `node --test internal/runtimes/*.mjs`.

### Task 3: Apps — live thumbnails

**Files:** artifold-android `core/Models.kt`, `ui/Thumbnails.kt`, `ui/PagesScreen.kt` (+tests); artifold-ios `Core/Models.swift`, `UI/Thumbnails.swift`, `UI/PagesView.swift` (+tests).

- [ ] Tests first: `thumb_rev` decoded (absent → 0); cache key `id@version@rev`; live page with `thumb_url` shows the image, without shows the icon.
- [ ] Implement. Android `./gradlew testDebugUnitTest assembleDebug`; iOS `xcodebuild test` on a simulator.
