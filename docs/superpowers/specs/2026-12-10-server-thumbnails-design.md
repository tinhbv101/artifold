# Server-rendered thumbnails

## Why

Thumbnails are slow on the web, Android and iOS. No thumbnail is stored anywhere: each one is the whole page loaded and run.

- Web list: every card is an `<iframe>` of the full page. Each visit reloads them all (the URL carries a fresh token, so nothing is cached), and the list's periodic token refresh reloads them again.
- Apps: one hidden WebView renders pages one at a time, about 2–3 s each, up to 15 s when a page never finishes. Bitmaps are cached per `id@version`, so it is slow the first time and after every new version.
- Pages average ~100 KB, a few are 1–3 MB, many draw diagrams in JS and load Google Fonts.

Goal: the server renders a small JPEG once per page version; every client shows a plain image.

## Goals, non-goals, anti-goals

- Goal: a list of pages shows its thumbnails in well under a second once rendered, on web, Android and iOS.
- Goal: a new page or version gets its thumbnail within seconds of being published, without anyone opening it.
- Non-goal: thumbnails for live pages (board, sheet, design). They keep their kind icon, as today.
- Non-goal: pixel-perfect thumbnails. A page that takes longer than the render budget shows what it painted by then.
- Anti-goal: the renderer must never become a way into the server. Page HTML is written by any team member; a page that could read `127.0.0.1`, the cloud metadata address, the database or the signing key would be a serious breach. If the renderer cannot run safely, thumbnails are off (placeholders), never unsafe.
- Anti-goal: no new Go dependencies.

## Approaches considered

- **A. Server renders with headless Chromium (chosen by the user).** One JPEG per version, served as a static image. Cost: Chromium on the VPS, a network guard, changes on server and all three clients.
- B. Optimise each client (parallel renders, lazy iframes). 2–3× faster at best; still runs every page, still reloads on every web visit.
- C. Apps upload the thumbnails they render. Web cannot capture cross-origin iframes, so web stays slow; any viewer could upload a misleading image.

## Design

### Renderer

- Spawn Google's **chrome-headless-shell** (Chrome for Testing build, installed under `/opt/chrome-headless-shell/`) per render with `--screenshot`, no Go library. Path from a new env var `TP_CHROME`; empty means thumbnails are disabled (local dev, tests).
- Output size: window 1280×960, device scale 0.375, giving 480×360 directly; convert the PNG to JPEG (quality 80) with the standard library.
- JS gets a virtual-time budget of 5 s; the process is killed after 20 s wall time.
- One render at a time (a single worker goroutine with a deduplicated queue). A render failure is logged and remembered for that version until restart; the client shows its placeholder.
- The page is loaded from its normal signed content URL (`frameURL` with a short-lived token for the page owner), so it renders exactly as members see it, including `_data/` sources.
- Path to the content origin: the public URL, through the guard proxy, with no exception for local addresses. Checked on the VPS: the content host resolves to the CDN in front of the site (public addresses) and answers from the box in ~0.4 s. (Builder's call, confirmed: no special case in the address check.) If the CDN challenges headless clients, pass a regular Chrome user agent with `--user-agent`.
- The Chrome child gets a minimal environment (no signing key, OAuth secret or other server env), with `HOME` and cache dirs under the throwaway profile dir.

### Safety (hard requirements)

1. **Chrome's sandbox stays on.** Never pass `--no-sandbox`. Ubuntu 24.04 restricts unprivileged user namespaces through AppArmor, so the deploy adds an AppArmor profile that allows `userns` for the chrome-headless-shell binary only. If Chrome fails to start sandboxed, the renderer disables itself and logs why.
2. **All Chrome traffic goes through an in-process forward proxy** (HTTP CONNECT and plain HTTP) bound to 127.0.0.1 on a random port. Chrome flags: `--proxy-server=http://127.0.0.1:<port>`, `--proxy-bypass-list=<-loopback>` (so loopback also goes through the proxy), `--disable-quic`, `--force-webrtc-ip-handling-policy=disable_non_proxied_udp`, no DNS prefetch.
3. The proxy resolves each host itself and **refuses any address that is not public unicast**: loopback, private (RFC 1918, fc00::/7), link-local (incl. 169.254.169.254), CGNAT, unspecified, multicast. It dials the checked IP, not the name again (no DNS rebinding). Only ports 80 and 443.
4. Chrome runs with a throwaway `--user-data-dir` under `TP_DATA_DIR/tmp`, deleted after each render; the systemd unit's `ProtectSystem=strict` stays as it is.

### Storage and lifecycle

- File: `TP_DATA_DIR/thumbs/<page-id>/<version>.jpg`, written atomically (temp file + rename).
- Enqueue on: page create, new version, version restore (restore already creates a new version), for non-live pages only, from `internal/pages`.
- On startup: enqueue the current version of every non-deleted, non-live page that has no file (backfill; ~80 pages today).
- Old versions' files are removed when a new one is written; the page's folder is removed when the page is purged from trash.

### Serving

- New reserved content route `/t/{token}/_thumb.jpg`, checked before file serving like `_data/` and `_runtime` so no page file can shadow it. It verifies the token and serves the file for the token's page and version.
  - `Content-Type: image/jpeg`, `Cache-Control: private, max-age=86400`.
  - 404 when there is no file yet. The other content headers stay (CSP sandbox, nosniff).
- API `thumb_url` (non-live, non-deleted pages) becomes that signed URL **only when the JPEG exists** (a stat per page), else `null`; clients show their placeholder for `null`. (My call: an already-installed iOS build snapshots whatever its WebView loads and caches it, so a 404 would be cached as the thumbnail until the next version.) Already-installed app builds keep working with the image URL, though old iOS may frame the small image oddly until updated.
- The web list's tokens stay per-visit, so the browser refetches the small JPEGs on each visit (~20–30 KB each). (My call: a stable thumbnail-only token would change the token scheme and how long a leaked URL stays valid; not worth it now.)
- Add the content origin to the app pages' CSP `img-src`.
- Web list: replace the `<iframe>` in `_page_rows.html` with `<img loading="lazy" alt="">` of the same URL; on error it shows the existing blank placeholder. The periodic token refresh stays (tokens still expire) but now only refetches small images.

### Clients

- Android and iOS: replace the hidden-WebView renderer with a plain image download of `thumb_url` (no bearer token: the URL is signed), keeping the existing memory + disk cache keyed by `id@version`. A failure (404 or network) shows the placeholder and is retried on the next list load, not cached.
- This deletes the offscreen WebView code in both apps.

## Constraints

- No new Go modules. Standard library for the proxy, PNG decode and JPEG encode.
- Tests: the proxy's address check and the queue are unit-tested; the renderer is behind an interface so tests use a fake. One test proves the content route cannot be shadowed by a page file named `_thumb.jpg`.
- Comments in English, short. Nothing in the repo names real domains, IPs or emails.
- Deploy is a separate, approved step: install chrome-headless-shell (a download from Google's Chrome for Testing) plus the system libraries it needs and fonts that cover Vietnamese, CJK and emoji (`fonts-noto-core`, `fonts-noto-cjk`, `fonts-noto-color-emoji`) with apt, add the AppArmor profile, set `TP_CHROME`, back up the DB, swap the binary. Whether the AppArmor `userns` profile works under the unit's `NoNewPrivileges=yes` is checked on the VPS at deploy; if not, the renderer stays off.

## Left to the builder

- Exact Chrome flags beyond those listed, and how to detect a sandbox failure from its exit/stderr.
- Queue size limits and logging format.
- Whether the web `<img>` placeholder swap uses an `onerror` attribute or a small script in `app.js` (CSP of the app pages decides).
- Retry policy for failed renders beyond "remembered until restart".
