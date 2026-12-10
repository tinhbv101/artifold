# Server-rendered thumbnails Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The server renders one small JPEG per non-live page version with sandboxed headless Chrome behind an address-checking proxy; web, Android and iOS show it as a plain image.

**Architecture:** A new package `internal/thumbs` holds the guard proxy, the Chrome renderer (behind a `Renderer` interface), the on-disk store and a single-worker queue. `internal/pages` calls a hook after each new version; `internal/content` serves `/t/{token}/_thumb.jpg`; `internal/api` and `internal/web` hand out that URL only when the file exists. Both apps drop their hidden-WebView renderer for a plain download.

**Tech Stack:** Go standard library only (net/http, net/netip, os/exec, image/png, image/jpeg), chrome-headless-shell on the VPS, Kotlin/Compose, SwiftUI.

**Spec:** docs/superpowers/specs/2026-12-10-server-thumbnails-design.md

## Global Constraints

- No new Go modules; no new app dependencies.
- Chrome sandbox always on: never pass `--no-sandbox`. If Chrome cannot start, the renderer disables itself (placeholders), never runs unsafely.
- All Chrome traffic through the guard proxy: `--proxy-server=http://127.0.0.1:<port>`, `--proxy-bypass-list=<-loopback>`, `--disable-quic`, `--force-webrtc-ip-handling-policy=disable_non_proxied_udp`; DNS prefetch off.
- Proxy refuses any non-public-unicast address (loopback, RFC 1918, fc00::/7, link-local incl. 169.254.169.254, 100.64.0.0/10 CGNAT, unspecified, multicast, IPv4-mapped forms of these); dials the checked IP; ports 80 and 443 only.
- Output: window 1280×960, `--force-device-scale-factor=0.375` → 480×360; JPEG quality 80. Virtual-time budget 5000 ms; kill after 20 s.
- Chrome child env: only `HOME`, `TMPDIR` (inside a throwaway dir under `TP_DATA_DIR/tmp`, deleted after the render) and `PATH`; never the server's env.
- `TP_CHROME` empty = thumbnails disabled.
- Live pages (`LiveKind != ""`) and deleted pages never get thumbnails or a `thumb_url`.
- Comments English, one line, only the why. No real domains, IPs or emails in the repo.
- Do not commit, stage or push.

## Review Focus

1. A page file literally named `_thumb.jpg` must never be served in place of the thumbnail route (and the route must not serve another page's thumbnail for a token of page A).
2. Hostnames resolving to a mix of public and private addresses must be refused (no "first public one wins"); an IP literal host (`http://127.0.0.1/`, `http://[::1]/`, `http://0x7f.1/`, `http://2130706433/`) must be refused.
3. A render that hangs (page with an endless script) must not stall the queue: the 20 s kill fires and the next page renders.
4. Many enqueues of the same page/version while a render runs produce one render; a newer version supersedes an older queued one.
5. `thumb_url` is `null` (API) / no `<img>` (web) when the JPEG is missing, so already-installed iOS builds never cache an error page.

---

### Task 1: Guard proxy

**Files:**
- Create: `internal/thumbs/proxy.go`, `internal/thumbs/proxy_test.go`

**Interfaces:**
- Produces:
  - `func PublicAddr(a netip.Addr) bool`
  - `type Proxy struct{...}`; `func NewProxy(resolve func(ctx context.Context, host string) ([]netip.Addr, error)) (*Proxy, error)` listening on `127.0.0.1:0` (nil `resolve` → `net.DefaultResolver.LookupNetIP(ctx, "ip", host)`); `func (p *Proxy) Addr() string`; `func (p *Proxy) Close() error`.

- [ ] **Step 1: Write failing tests**
  - `TestPublicAddr`: table of addresses → want. True: `198.51.100.1`, `2001:db8::1`. False: `127.0.0.1`, `::1`, `10.1.2.3`, `172.16.0.1`, `192.168.1.1`, `169.254.169.254`, `fe80::1`, `fd00::1`, `100.64.0.1`, `0.0.0.0`, `::`, `224.0.0.1`, `::ffff:127.0.0.1`, `::ffff:10.0.0.1`.
  - `TestProxyRefusesPrivateTargets`: with a fake resolver, `CONNECT internal.test:443` where the name resolves to `[203.0.113.5, 10.0.0.1]` → 403; IP-literal hosts `127.0.0.1:443`, `[::1]:443` → 403; port 22 on a public address → 403; plain `GET http://127.0.0.1/` through the proxy → 403.
  - `TestProxyTunnelsPublicTarget`: start an `httptest.Server`; the fake resolver maps `site.test` to its IP, with the address check swapped for the test via an unexported field (the real check would refuse loopback) — the CONNECT succeeds and bytes flow both ways. Also plain HTTP GET forwarding returns the server's body.
- [ ] **Step 2:** `go test ./internal/thumbs -run 'Public|Proxy'` → FAIL (undefined).
- [ ] **Step 3: Implement.** CONNECT: resolve, require every address public, dial the first with `net.Dialer{Timeout: 10s}` to `netip.AddrPortFrom(addr, port)`, hijack, copy both ways with deadlines. Plain HTTP: same check on `r.URL.Host`, forward with an `http.Transport` whose `DialContext` re-checks the address it dials. Unmap IPv4-mapped addresses before checking. Use `netip.Addr` methods (`IsLoopback`, `IsPrivate`, `IsLinkLocalUnicast`, …) plus an explicit 100.64.0.0/10 prefix.
- [ ] **Step 4:** tests PASS; `go vet ./internal/thumbs`.

### Task 2: Chrome renderer

**Files:**
- Create: `internal/thumbs/chrome.go`, `internal/thumbs/chrome_test.go`

**Interfaces:**
- Produces:
  - `type Renderer interface { Render(ctx context.Context, url string) ([]byte, error) }` (returns JPEG bytes)
  - `type Chrome struct{...}`; `func NewChrome(bin, tmpDir, proxyAddr string) *Chrome` implements `Renderer`.
  - `func chromeArgs(proxyAddr, profileDir, outFile, url string) []string` (unexported, tested).
  - `func toJPEG(png []byte) ([]byte, error)`.

- [ ] **Step 1: Write failing tests**
  - `TestChromeArgs`: contains `--headless`, `--screenshot=<outFile>`, `--window-size=1280,960`, `--force-device-scale-factor=0.375`, `--virtual-time-budget=5000`, `--hide-scrollbars`, `--proxy-server=http://<proxyAddr>`, `--proxy-bypass-list=<-loopback>`, `--disable-quic`, `--force-webrtc-ip-handling-policy=disable_non_proxied_udp`, `--user-data-dir=<profileDir>`; never contains `--no-sandbox` or `--disable-setuid-sandbox`; the URL is the last argument.
  - `TestToJPEG`: a 480×360 PNG built in the test → decodes as JPEG with the same bounds.
  - `TestChromeKillsHungProcess`: `bin` is a shell script in `t.TempDir()` that sleeps 60 s; with the wall timeout lowered through an unexported field to 200 ms, `Render` returns an error within 2 s.
  - `TestChromeEnvIsMinimal`: `bin` is a script that writes `env` to a file; set `TP_SIGNING_KEY=secret` in the test process (`t.Setenv`); the child's env has no `TP_` variables and has `HOME` inside the profile dir.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3: Implement** with `exec.CommandContext` (20 s), a fresh `os.MkdirTemp(tmpDir, "chrome-")` per render removed afterwards, `cmd.Env` set explicitly, `cmd.WaitDelay` so a hung child cannot block, stderr kept (last 4 KB) for the error message. A missing or empty screenshot file is an error.
- [ ] **Step 4:** PASS.

### Task 3: Store and queue

**Files:**
- Create: `internal/thumbs/service.go`, `internal/thumbs/service_test.go`

**Interfaces:**
- Consumes: `Renderer` (Task 2).
- Produces:
  - `func Path(dataDir, pageID string, version int) string` = `<dataDir>/pages/<pageID>/thumbs/<version>.jpg` (inside the page folder so trash purge already removes it; outside every version folder so no page file can be served from it).
  - `type Service struct{...}`; `func NewService(dataDir string, r Renderer, frameURL func(pageID string, version int, ownerID int64) string) *Service` (`r == nil` → disabled: `Enqueue` is a no-op, `Has` still reads the disk).
  - `func (s *Service) Enqueue(pageID string, version int, ownerID int64)`
  - `func (s *Service) Has(pageID string, version int) bool`
  - `func (s *Service) Run(ctx context.Context)` — the single worker; returns when ctx is done.

- [ ] **Step 1: Write failing tests** (fake renderer recording URLs, returning fixed bytes or an error, optionally blocking on a channel)
  - `TestRenderWritesFileAndRemovesOlder`: enqueue p@1 → file at `Path(dir,"p",1)`; enqueue p@2 → `p/thumbs/2.jpg` exists, `1.jpg` gone; `Has` follows.
  - `TestEnqueueDedupesAndSupersedes`: while the fake blocks on q@1, enqueue p@1 three times and then p@2 → after unblocking, p is rendered exactly once, for version 2.
  - `TestFailedRenderIsNotRetried`: the fake fails for p@1; enqueue twice → one call; no file; `Has` false.
  - `TestDisabledServiceDoesNothing`: `NewService(dir, nil, …)`; `Enqueue` returns at once, no file.
  - `TestAtomicWrite`: no `*.tmp` left in the thumbs folder after a render.
- [ ] **Step 2:** FAIL.
- [ ] **Step 3: Implement**: a mutex-guarded map `pageID → {version, ownerID}` of pending work plus a wake channel (cap 1); the worker takes any pending entry, renders `frameURL(...)`, writes `<n>.jpg.tmp` then renames, then removes other `*.jpg` in that folder. Failed `(id, version)` kept in a set. Skip writing if the page folder no longer exists (page purged meanwhile).
- [ ] **Step 4:** PASS.

### Task 4: Wiring — config, pages hook, backfill, startup check

**Files:**
- Modify: `internal/config/config.go` (+test), `internal/pages/service.go` (+test), `cmd/teampages/main.go`

**Interfaces:**
- Consumes: Tasks 1–3.
- Produces:
  - `config.Config.Chrome string` from `TP_CHROME` (optional, default empty).
  - `func (s *pages.Service) OnNewVersion(fn func(pageID string, version int, ownerID int64))` — called after a successful `Create`, `NewVersion` and `RestoreVersion` commit, only when the resulting page has `LiveKind == ""`.
  - `func (s *pages.Service) ThumbTargets(ctx context.Context) ([]pages.ThumbTarget, error)` with `type ThumbTarget struct{ ID string; Version int; OwnerID int64 }` — non-deleted, non-live pages at their current version.
  - `func (c *thumbs.Chrome) Check(ctx context.Context) error` — renders `about:blank` once (proving Chrome starts sandboxed through the proxy setup).

- [ ] **Step 1: Write failing tests**
  - config: `TP_CHROME` unset → `""`; set → value.
  - pages: `TestOnNewVersionFiresForPlainPagesOnly`: create a plain page, a new version, a restore → hook sees (id,1), (id,2), (id,3) with the owner's ID; creating a page whose index loads a live runtime marker → no call. `TestThumbTargets` skips deleted and live pages.
- [ ] **Step 2:** FAIL.
- [ ] **Step 3: Implement.** In `main.go`: if `cfg.Chrome != ""`, start the proxy, build `Chrome` with `tmpDir = filepath.Join(cfg.DataDir, "tmp")`, run `Check` with a 30 s timeout; on error log `thumbnails disabled: <err>` and use a nil renderer. `frameURL` signs a content token for the owner exactly like the API's `frameURL` (same TTL). Register `ps.OnNewVersion(thumbs.Enqueue)`, start `Run` in a goroutine tied to the server's lifetime, then enqueue every `ThumbTargets` entry whose file is missing (backfill). Close the proxy on shutdown.
- [ ] **Step 4:** `go test ./...` PASS.

### Task 5: Serving — content route, API, web list

**Files:**
- Modify: `internal/content/handler.go` (+test), `internal/api/pages.go`, `internal/api/api.go` (Deps) (+tests), `internal/web/pages.go`, `internal/web/server.go` (CSP), `internal/web/templates/_page_rows.html`, `internal/web/tailwind.css` (+ rebuilt `static/app.css`), `cmd/teampages/main.go`

**Interfaces:**
- Consumes: `thumbs.Path`, `(*thumbs.Service).Has`.
- Produces:
  - `content.NewHandler(key, fileOnDisk, thumbPath func(pageID string, version int) string, data, live, now)` — new third parameter.
  - `api.Deps.Thumbs` and `web.Deps.Thumbs` of type `interface{ Has(pageID string, version int) bool }`.

- [ ] **Step 1: Write failing tests**
  - content: `TestThumbRoute`: a valid token for p@2 with a file at `thumbPath("p",2)` → 200, `image/jpeg`, `Cache-Control: private, max-age=86400`, the CSP/nosniff headers still set; no file → 404; the page version also contains a file named `_thumb.jpg` with different bytes → the route still returns the thumbnail bytes; a token for page q never returns p's file; a public token → still served (thumbnails follow the token's page).
  - api: `TestThumbURLOnlyWhenRendered`: fake `Thumbs` says false → `thumb_url` null; true → `<content origin>/t/<tok>/_thumb.jpg`; live page → null either way.
  - web: the list HTML has `<img` with `_thumb.jpg` for a rendered page, the blank placeholder for an unrendered one, and no `<iframe`; the app CSP `img-src` includes the content origin.
- [ ] **Step 2:** FAIL.
- [ ] **Step 3: Implement.** Content: handle `p == "_thumb.jpg"` before `serveFile` (after the token check), open `thumbPath(tok.PageID, tok.Version)`, serve with `http.ServeContent`. API/web: build the URL with the existing signing helper and the path `_thumb.jpg`. Web template: `<img src="…" loading="lazy" decoding="async" alt="">` inside the existing `.peek-sheet`, styled to cover it (object-fit: cover, top aligned); keep the `.peek-blank` placeholder for pages without a thumbnail. Keep the periodic rows refresh.
- [ ] **Step 4:** `go test ./...`, `node --test internal/runtimes/*.mjs`, `make css` PASS.

### Task 6: Android — plain image thumbnails

**Files:**
- Modify: `artifold-android/app/src/main/java/app/artifold/ui/Thumbnails.kt`, `MainActivity.kt` (remove renderer attach/detach), tests in `app/src/test/...`

**Interfaces:**
- Consumes: `Page.thumbUrl` (now an image URL or null).
- Produces: `object ThumbnailCache` unchanged (key `id@version`); `suspend fun loadThumbnail(ctx, page): Bitmap?` downloads with the app's existing HTTP stack **without** the Authorization header (the URL is signed; never send the bearer to the content origin), max 2 MB, decodes with `BitmapFactory`, caches; failures return null and are not cached.

- [ ] **Step 1: Failing unit test** for the pure part (e.g. a `thumbnailRequest(url)` builder asserting no Authorization header, or the size cap), in the existing test style.
- [ ] **Step 2–4:** implement, delete the hidden WebView renderer, `./gradlew testDebugUnitTest assembleDebug` PASS. Mock mode: mock pages either get an image from the mock server or null.

### Task 7: iOS — plain image thumbnails

**Files:**
- Modify: `artifold-ios/Artifold/UI/Thumbnails.swift`, mock server data if needed, tests in `ArtifoldTests/`

**Interfaces:** same behaviour as Task 6: `URLSession` ephemeral (no cookies), no Authorization header, 2 MB cap, `UIImage(data:)`, memory + disk cache by `id@version`, failures not cached; delete the offscreen WKWebView renderer.

- [ ] **Step 1:** failing XCTest for the pure part (request has no Authorization header; oversize rejected).
- [ ] **Step 2–4:** implement; `xcodegen generate`; `xcodebuild test` on the simulator PASS.

### Task 8: Deploy (ask the user first)

Not for agents. On the VPS, after approval: install chrome-headless-shell (Chrome for Testing) under `/opt/chrome-headless-shell/`, its apt dependencies and `fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji`; add an AppArmor profile allowing `userns` for that binary; set `TP_CHROME` in `/etc/teampages.env`; back up the DB; swap the binary; check the journal for `thumbnails disabled` and that backfill writes files; verify `/t/<tok>/_thumb.jpg` and the web list.
