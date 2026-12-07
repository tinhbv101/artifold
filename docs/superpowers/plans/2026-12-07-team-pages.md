# Team Pages Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A self-hosted, Claude-artifact-like page platform for an internal team: Google login with an admin whitelist, view/edit sharing, a light htmx UI, and an MCP endpoint so Claude Code can publish pages.

**Architecture:** One Go binary serving two hosts. `app.example.com` serves the UI, auth and `/mcp`. `content.example.com` serves page files only, behind 15-minute signed path tokens, always sandboxed. SQLite (WAL) holds metadata, and immutable version snapshots live on disk.

**Tech Stack:** Go 1.27, `net/http` (1.22+ patterns), `modernc.org/sqlite`, `golang.org/x/oauth2` + `github.com/coreos/go-oidc/v3`, `github.com/modelcontextprotocol/go-sdk` (`mcp`, `auth`), `html/template` + htmx 2.x + Alpine.js 3.x CSP build + Tailwind (standalone CLI), all embedded with `embed`.

**Spec:** `docs/superpowers/specs/2026-12-07-team-pages-design.md`

## Global Constraints

- Go module root: `the repository root`, module name `teampages`.
- **Never `git commit` or `git push`** (user rule). Each task ends with a checkpoint: list the changed files and hand the user a `git commit -m "<type>: <desc>"` command. The folder is not a git repo yet; the user runs `git init` themselves.
- No new dependency beyond the Tech Stack list without asking. Ask the user before any download (Tailwind CLI, htmx, Alpine files).
- Config comes only from env vars (prefix `TP_`). No hardcoded domains, secrets or limits in code.
- `APP_ORIGIN=https://app.example.com`, `CONTENT_ORIGIN=https://content.example.com` (values in `deploy/teampages.env.example` only).
- Limits (defaults): 10 MB per file, 30 MB and 200 files per version, title 1–200 chars after trim.
- Content token TTL: 15 minutes. Session TTL default 720h. Trash retention default 720h.
- Session cookie `__Host-tp_session` (`Path=/; Secure; HttpOnly; SameSite=Lax`, no `Domain`). The content host never sets cookies.
- Every content response: `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads; frame-ancestors <APP_ORIGIN>`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`.
- App CSP: `default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: https://*.googleusercontent.com; frame-src <CONTENT_ORIGIN>; frame-ancestors 'none'; base-uri 'none'; form-action 'self' https://accounts.google.com`.
- Emails are compared only after `NormalizeEmail` (trim + lowercase).
- A page a user cannot view returns 404, never 403, so it does not reveal that the page exists.
- Code comments in English, short. Tests are Go table-driven where there are several cases. Run with `go test ./...`.

## Review Focus

1. **Folder upload wrapped in one top-level folder** (`webkitdirectory` sends `my-site/index.html`): strip the single common top-level folder so `index.html` lands at the root. Pinned in Task 4.
2. **Unicode or space file names** (`ảnh 1.png`, `css/main style.css`): accept them on upload and serve them via percent-encoded URLs. Pinned in Tasks 4 and 5.
3. **Email case and whitespace** (`Tinh@Example.com ` vs `tinh@example.com`): login, whitelist and share all match. Pinned in Tasks 2 and 6.
4. **Two concurrent updates from the same `base_version`**: exactly one succeeds, the other gets a conflict with the current version, and no orphan folder is left on disk. Pinned in Task 4.
5. **Viewer leaves the tab open past 15 minutes**: an asset request with an expired token gets 403, and returning to the tab fetches a fresh frame URL. Pinned in Tasks 5 and 8.

---

## File Structure

```
cmd/teampages/main.go            wiring: config, db, services, host router, purge loop
internal/config/config.go        Config + Load(getenv)
internal/db/db.go, schema.sql    Open(path): pragmas + embedded schema
internal/auth/store.go           whitelist, users, sessions
internal/auth/google.go          OIDC login flow handlers
internal/auth/middleware.go      session loading, CSRF, origin check
internal/apikey/apikey.go        create / verify / list / revoke
internal/pages/files.go          path + upload validation, top-folder strip
internal/pages/role.go           Role + EffectiveRole
internal/pages/service.go        pages, versions, trash
internal/pages/shares.go         shares + team access
internal/content/token.go        Sign / Verify
internal/content/handler.go      content host handler
internal/mcpserver/server.go     MCP tools over streamable HTTP
internal/web/server.go           routes, host router, security headers
internal/web/pages.go            list / view / upload / rename / delete handlers
internal/web/share.go, keys.go, admin.go
internal/web/templates/*.html    layout + pages + partials
internal/web/static/             app.css (built), htmx.min.js, alpine-csp.min.js, app.js
internal/web/tailwind.css        Tailwind input
deploy/Caddyfile, deploy/teampages.service, deploy/teampages.env.example
Makefile, README.md
```

---

### Task 1: Module, config and database

**Files:**
- Create: `go.mod`, `internal/config/config.go`, `internal/db/db.go`, `internal/db/schema.sql`, `cmd/teampages/main.go` (stub that loads config and opens the DB)
- Test: `internal/config/config_test.go`, `internal/db/db_test.go`

**Interfaces:**
- Produces:
  - `type Config struct { AppOrigin, ContentOrigin, ListenAddr, DataDir, AdminEmail, GoogleClientID, GoogleClientSecret string; SigningKey []byte; MaxFileBytes, MaxVersionBytes int64; MaxVersionFiles int; ContentTokenTTL, SessionTTL, TrashRetention time.Duration }`
  - `config.Load(getenv func(string) string) (Config, error)`
  - `db.Open(path string) (*sql.DB, error)`
- Env vars:
  - `TP_APP_ORIGIN`, `TP_CONTENT_ORIGIN`, `TP_DATA_DIR`, `TP_ADMIN_EMAIL`, `TP_GOOGLE_CLIENT_ID`, `TP_GOOGLE_CLIENT_SECRET`: required.
  - `TP_SIGNING_KEY`: required, hex, at least 32 bytes.
  - `TP_LISTEN_ADDR`: default `127.0.0.1:8080`.
  - `TP_MAX_FILE_MB` (10), `TP_MAX_VERSION_MB` (30), `TP_MAX_VERSION_FILES` (200), `TP_CONTENT_TOKEN_TTL` (15m), `TP_SESSION_TTL` (720h), `TP_TRASH_RETENTION` (720h).
- Schema (spec 8.3) with these additions:
  - `pages.team_access` is TEXT, one of `'view'`, `'edit'` or NULL.
  - `page_versions` has `UNIQUE(page_id, version)`.
  - `api_keys.prefix` is UNIQUE.
  - Foreign keys `ON DELETE CASCADE` from shares and versions to pages.
  - Schema versioning uses `PRAGMA user_version`.

- [ ] **Step 1: Write failing tests**
  - `TestLoad_Defaults`: a full required env gives `MaxFileBytes == 10<<20`, `MaxVersionFiles == 200`, `ContentTokenTTL == 15*time.Minute`, `ListenAddr == "127.0.0.1:8080"`.
  - `TestLoad_Errors` (table): each required var missing → error naming that var; `TP_SIGNING_KEY` of 16 bytes → error; `TP_APP_ORIGIN == TP_CONTENT_ORIGIN` → error; an origin without `https://` → error, except `http://localhost…` (dev).
  - `TestOpen_CreatesSchema`: `Open(t.TempDir()+"/a.db")` → tables `allowed_emails, users, sessions, api_keys, pages, page_shares, page_versions` exist; `PRAGMA journal_mode` is `wal`; `PRAGMA foreign_keys` is `1`; a second `Open` on the same file succeeds and does not re-run the schema.
- [ ] **Step 2:** Run `go test ./internal/config/ ./internal/db/`. Expect FAIL (undefined).
- [ ] **Step 3:** Implement. `Open` sets `journal_mode=WAL`, `foreign_keys=ON` and `busy_timeout=5000` through DSN `_pragma` params, then applies the embedded `schema.sql` when `user_version` is 0 and sets it to 1. `SetMaxOpenConns(1)` for writes is the builder's call.
- [ ] **Step 4:** Run the same command. Expect PASS.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: config loading and sqlite schema"`.

---

### Task 2: Whitelist, users and sessions

**Files:**
- Create: `internal/auth/store.go`
- Test: `internal/auth/store_test.go`

**Interfaces:**
- Consumes: `db.Open`
- Produces:
  - `type User struct { ID int64; Email, Name, AvatarURL string; IsAdmin bool }`
  - `type AllowedEmail struct { Email string; AddedAt time.Time }`
  - `auth.NormalizeEmail(s string) string`
  - `auth.NewStore(db *sql.DB, adminEmail string, sessionTTL time.Duration, now func() time.Time) *Store`
  - `(*Store) IsAllowed(ctx, email string) (bool, error)`: the admin is always allowed.
  - `(*Store) AddAllowed(ctx, email string) error`, `RemoveAllowed(ctx, email string) error`, `ListAllowed(ctx) ([]AllowedEmail, error)`
  - `(*Store) UpsertUser(ctx, email, name, avatarURL string) (User, error)`
  - `(*Store) CreateSession(ctx, userID int64) (token string, err error)`: 32 random bytes, base64url; stores sha256 only.
  - `(*Store) SessionUser(ctx, token string) (User, error)`, `DeleteSession(ctx, token string) error`
  - `var ErrNoSession = errors.New("no session")`

- [ ] **Step 1: Write failing tests**
  - `TestNormalizeEmail` (table): `" Tinh@Example.COM "` → `"tinh@example.com"`.
  - `TestIsAllowed`: an email added as `"A@x.com"` is allowed as `"a@x.com "`; an unknown email is not; the admin email is allowed without a row.
  - `TestRemoveAllowed_RevokesEverything`: user U has a session and an `api_keys` row inserted with raw SQL. After `RemoveAllowed`, `SessionUser` returns `ErrNoSession`, the key row has `revoked_at` set, and a later `AddAllowed` leaves `revoked_at` set.
  - `TestRemoveAllowed_AdminRefused`: removing the admin email returns an error.
  - `TestSessionUser`: an expired session (via `now`) → `ErrNoSession`; an unknown token → `ErrNoSession`; a valid token → the user with `IsAdmin` true only for the admin email; the DB stores a value different from the raw token.
- [ ] **Step 2:** Run `go test ./internal/auth/`. Expect FAIL.
- [ ] **Step 3:** Implement. `RemoveAllowed` does its three writes (delete row, delete sessions, revoke keys) in one transaction. `SessionUser` also checks `IsAllowed`, so a removed email fails even if a session row survived.
- [ ] **Step 4:** Run the same command. Expect PASS.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: whitelist, users and sessions"`.

---

### Task 3: API keys

**Files:**
- Create: `internal/apikey/apikey.go`
- Test: `internal/apikey/apikey_test.go`

**Interfaces:**
- Consumes: `auth.Store` (`IsAllowed`), `auth.User`
- Produces:
  - `type Key struct { ID int64; Name, Prefix string; CreatedAt time.Time; LastUsedAt, RevokedAt *time.Time }`
  - `apikey.NewService(db *sql.DB, users *auth.Store, now func() time.Time) *Service`
  - `(*Service) Create(ctx, userID int64, name string) (plaintext string, k Key, err error)`: format `tp_<8 hex prefix>_<43 char base64url secret>`.
  - `(*Service) Verify(ctx, plaintext string) (auth.User, error)`: looks up by prefix, compares sha256 in constant time, rejects revoked keys and emails no longer whitelisted, updates `last_used_at` at most once a minute.
  - `(*Service) List(ctx, userID int64) ([]Key, error)`, `Revoke(ctx, userID, keyID int64) error`: revoking another user's key returns `ErrNotFound`.
  - `var ErrInvalidKey, ErrNotFound`

- [ ] **Step 1: Write failing tests**
  - `TestCreateVerify`: the created plaintext verifies to the owner. A plaintext with one changed char → `ErrInvalidKey`. Garbage strings `""`, `"tp_"`, `"Bearer x"` → `ErrInvalidKey`.
  - `TestVerify_RevokedAndRemoved` (table): a revoked key → `ErrInvalidKey`; an owner removed from the whitelist → `ErrInvalidKey`.
  - `TestRevoke_OtherUser`: → `ErrNotFound`, and the key still verifies.
  - `TestCreate_NameValidation`: an empty or over-100-char name → error.
- [ ] **Step 2:** Run `go test ./internal/apikey/`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run the same command. Expect PASS.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: api keys"`.

---

### Task 4: Pages, versions, roles and trash

**Files:**
- Create: `internal/pages/files.go`, `internal/pages/role.go`, `internal/pages/service.go`, `internal/pages/shares.go`
- Test: `internal/pages/files_test.go`, `internal/pages/role_test.go`, `internal/pages/service_test.go`, `internal/pages/shares_test.go`

**Interfaces:**
- Consumes: `auth.User`, `auth.Store.IsAllowed`, `auth.NormalizeEmail`, `config.Config` limits
- Produces:
  - `type Role int` with `RoleNone, RoleView, RoleEdit, RoleOwner` (in that order), plus `ParseRole(string) (Role, error)` for `"view"`/`"edit"` and `(Role) String()`.
  - `pages.EffectiveRole(ownerID, userID int64, share, team Role) Role`
  - `type File struct { Path string; Data []byte }`
  - `type Limits struct { MaxFileBytes, MaxVersionBytes int64; MaxFiles int }`
  - `pages.ValidatePath(p string) error`
  - `pages.NormalizeUpload(files []File, lim Limits) ([]File, error)`: strips one common top-level folder, validates every path, rejects duplicates, enforces the limits, and requires a root `index.html`.
  - `type Page struct { ID, Title, OwnerEmail string; OwnerID int64; TeamAccess Role; CurrentVersion int; CreatedAt, UpdatedAt time.Time; DeletedAt *time.Time; MyRole Role }`
  - `type Tab string` with `TabMine, TabShared, TabTeam, TabTrash`; `type ListFilter struct { Tab Tab; Query string }`
  - `pages.NewService(db *sql.DB, users *auth.Store, dataDir string, lim Limits, now func() time.Time) *Service`
  - `Create(ctx, u auth.User, title string, files []File) (Page, error)`
  - `Get(ctx, u auth.User, id string) (Page, error)`
  - `NewVersion(ctx, u auth.User, id string, baseVersion int, files []File, title *string) (Page, error)`
  - `Rename(ctx, u auth.User, id, title string) error`
  - `Delete(ctx, u auth.User, id string) error`, `Restore(ctx, u auth.User, id string) error`
  - `List(ctx, u auth.User, f ListFilter) ([]Page, error)`
  - `ReadFiles(ctx, u auth.User, id string, version int) ([]File, error)`: version 0 means current.
  - `FileOnDisk(id string, version int, path string) string`
  - `PurgeTrash(ctx, olderThan time.Time) (int, error)`
  - `type Share struct { Email string; Role Role }`
  - `ListShares(ctx, u auth.User, id string) ([]Share, error)`
  - `SetShare(ctx, u auth.User, id, email string, r Role) error`: the email must be whitelisted (Claude's call, to catch typos).
  - `RemoveShare(ctx, u auth.User, id, email string) error`
  - `SetTeamAccess(ctx, u auth.User, id string, r Role) error`: `RoleNone` means off.
  - `var ErrNotFound, ErrForbidden, ErrInvalid`; `type ConflictError struct { Current int }`
- Rules:
  - Get, List and ReadFiles return `ErrNotFound` for `RoleNone`.
  - NewVersion and Rename require edit or higher; otherwise `ErrForbidden`, or `ErrNotFound` for `RoleNone`.
  - Share, team access, Delete and Restore require owner.
  - Trashed pages are visible only in `TabTrash` for the owner. `Get` on a trashed page returns `ErrNotFound` to non-owners.
- Storage:
  1. Write files to `dataDir/tmp/<random>/`.
  2. In one DB transaction, insert the `page_versions` row (the UNIQUE constraint decides concurrent races) and update `pages.current_version`.
  3. Rename the tmp folder to `dataDir/pages/<id>/<version>/`.
  4. If any step fails, remove the tmp folder.

- [ ] **Step 1: Write failing tests**
  - `TestValidatePath` (table):
    - OK: `index.html`, `css/main style.css`, `ảnh 1.png`.
    - Reject: `""`, `/abs`, `../x`, `a/../../x`, `a\b`, `a/./b`, a name containing `\x00` or `\n`, a path over 512 bytes.
  - `TestNormalizeUpload` (table):
    - `my-site/index.html` + `my-site/a.css` → `index.html`, `a.css`.
    - Already at the root → unchanged.
    - Two different top folders → unchanged, then rejected for missing `index.html`.
    - A duplicate path → `ErrInvalid`.
    - A file of 10 MB + 1 byte → `ErrInvalid`.
    - 201 files → `ErrInvalid`.
    - A total of 30 MB + 1 byte → `ErrInvalid`.
  - `TestEffectiveRole` (table): owner → `RoleOwner`; share view + team edit → `RoleEdit`; none + none → `RoleNone`.
  - `TestCreateAndGet`: the creator gets `MyRole == RoleOwner`, `CurrentVersion == 1`, `TeamAccess == RoleNone`, and the file is on disk at `FileOnDisk`. Another user gets `ErrNotFound`.
  - `TestNewVersion_Conflict`: `baseVersion` 1 → version 2; `baseVersion` 1 again → `ConflictError{Current: 2}`.
  - `TestNewVersion_Concurrent`: 2 goroutines both on `baseVersion` 1 → exactly one success, one `ConflictError`, and `dataDir/tmp` is empty afterwards.
  - `TestPermissions` (table over view, edit and owner):
    - NewVersion: view → `ErrForbidden`, edit → OK.
    - Delete: edit → `ErrForbidden`.
    - SetShare: edit → `ErrForbidden`.
    - A stranger → `ErrNotFound` for every operation.
  - `TestShares`:
    - `SetShare(.., "B@X.com ", RoleView)` lets `b@x.com` see the page in `TabShared`.
    - Sharing to a non-whitelisted email → `ErrInvalid`.
    - Team access edit lets any whitelisted user see the page in `TabTeam` with `RoleEdit`.
  - `TestTrash`:
    - Delete → gone from `TabMine`, shown in `TabTrash`, and a shared user gets `ErrNotFound`.
    - Restore → back.
    - `PurgeTrash` with `olderThan` after the delete removes the rows and the folder `dataDir/pages/<id>`.
  - `TestList_Query`: a query `"báo cáo"` matches the title `"Báo cáo Q4"` case-insensitively for ASCII. Unicode case-folding is the builder's call; at least an exact substring must match.
- [ ] **Step 2:** Run `go test ./internal/pages/`. Expect FAIL.
- [ ] **Step 3:** Implement as specified above. IDs come from `crypto/rand` UUIDv4.
- [ ] **Step 4:** Run `go test -race ./internal/pages/`. Expect PASS.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: pages, versions, sharing and trash"`.

---

### Task 5: Content tokens and content host

**Files:**
- Create: `internal/content/token.go`, `internal/content/handler.go`
- Test: `internal/content/token_test.go`, `internal/content/handler_test.go`

**Interfaces:**
- Consumes: `pages.Service.FileOnDisk`, `pages.ValidatePath`
- Produces:
  - `type Token struct { PageID string; Version int; Exp time.Time }`
  - `content.Sign(key []byte, t Token) string`: URL-safe, has no `/`, and uses HMAC-SHA256.
  - `content.Verify(key []byte, s string, now time.Time) (Token, error)`
  - `content.URL(contentOrigin, token, path string) string`: percent-encodes each path segment.
  - `content.NewHandler(key []byte, appOrigin string, fileOnDisk func(id string, v int, p string) string, now func() time.Time) http.Handler`: serves `GET /t/{token}/{path...}`. An empty path means `index.html`.

- [ ] **Step 1: Write failing tests**
  - `TestSignVerify`:
    - A round trip works.
    - A tampered signature → error.
    - A tampered version → error.
    - `now` after `Exp` → error.
    - A different key → error.
  - `TestHandler` (table, files in `t.TempDir()`):
    - A valid token with `index.html` → 200, `Content-Type` `text/html; charset=utf-8`, and the three security headers exactly as in Global Constraints. `Set-Cookie` is absent.
    - `ảnh%201.png` → 200, `image/png`.
    - A missing file → 404.
    - `..%2F..%2Fetc%2Fpasswd` → 404 and does not escape the version directory.
    - An expired token → 403.
    - A bad token → 403.
    - `POST` → 405.
    - The 403 and 404 responses also carry the sandbox CSP header.
- [ ] **Step 2:** Run `go test ./internal/content/`. Expect FAIL.
- [ ] **Step 3:** Implement. Set the headers in a wrapper before any branch, so error responses carry them too. Use `mime.TypeByExtension` with a fallback of `application/octet-stream`, and serve with `http.ServeContent`.
- [ ] **Step 4:** Run the same command. Expect PASS.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: signed content host"`.

---

### Task 6: Google login, session middleware, CSRF and host router

**Files:**
- Create: `internal/auth/google.go`, `internal/auth/middleware.go`, `internal/web/server.go` (host router, security headers, `/login`, `/logout`, auth routes)
- Modify: `cmd/teampages/main.go` (wire everything and listen)
- Test: `internal/auth/middleware_test.go`, `internal/auth/google_test.go`, `internal/web/server_test.go`

**Interfaces:**
- Consumes: `auth.Store`, `config.Config`, `content.NewHandler`
- Produces:
  - `auth.NewGoogle(cfg config.Config, store *Store) (*Google, error)`: the redirect URL is `AppOrigin + "/auth/callback"`.
  - `(*Google) Start(w, r)`: `GET /auth/google`. Puts `state`, `nonce` and a PKCE verifier in the `__Host-tp_oauth` cookie (10 min, HttpOnly).
  - `(*Google) Callback(w, r)`: `GET /auth/callback`.
    1. Check `state` and `nonce`, and require `email_verified`.
    2. If the email is not whitelisted, render a 403 "not authorized" page and create no session.
    3. Otherwise `UpsertUser`, `CreateSession`, set `__Host-tp_session`, and redirect to `/`.
  - `(*Google) handleClaims(ctx, email string, verified bool, name, picture string) (sessionToken string, err error)`: the testable core of `Callback`.
  - `auth.RequireUser(store *Store) func(http.Handler) http.Handler`: no valid session → redirect to `/login` for GET, 401 for others.
  - `auth.UserFrom(ctx) (User, bool)`
  - `auth.CSRFToken(key []byte, sessionToken string) string`: HMAC of the session token.
  - `auth.CheckWrite(key []byte) func(http.Handler) http.Handler`: for non-GET/HEAD requests, requires `Sec-Fetch-Site` to be `same-origin` (or absent with `Origin == AppOrigin`) and `X-CSRF-Token` or form `csrf` to equal `CSRFToken`.
  - `web.NewServer(deps Deps) http.Handler`: dispatches on `r.Host`. The content host goes to the content handler; the app host goes to the app mux. Any other host → 421 (`StatusMisdirectedRequest`).
  - `web.Deps struct { Cfg config.Config; Auth *auth.Store; Google *auth.Google; Keys *apikey.Service; Pages *pages.Service; MCP http.Handler; Content http.Handler }`
  - The app mux sets the App CSP from Global Constraints and `X-Frame-Options: DENY` on every response.

- [ ] **Step 1: Write failing tests**
  - `TestHandleClaims` (table):
    - A whitelisted email in mixed case → a session is created.
    - Not whitelisted → error, and no user row.
    - `verified == false` → error.
  - `TestRequireUser`: no cookie → 302 to `/login` on GET and 401 on POST; a valid cookie → the next handler sees `UserFrom`.
  - `TestCheckWrite` (table):
    - A POST with `Sec-Fetch-Site: cross-site` → 403.
    - Same-site from the content host (`Sec-Fetch-Site: same-site`) → 403.
    - A missing or wrong CSRF token → 403.
    - Same-origin with a correct token → passes.
    - GET always passes.
  - `TestHostRouter`:
    - `Host: artifact-content…` + `/login` → handled by the content handler (404/403), not the app.
    - The app host + `/` without a session → 302 `/login`.
    - An unknown host → 421.
    - App responses carry the App CSP and `X-Frame-Options: DENY`.
- [ ] **Step 2:** Run `go test ./internal/auth/ ./internal/web/`. Expect FAIL.
- [ ] **Step 3:** Implement. Use `oauth2.GenerateVerifier`, `oauth2.S256ChallengeOption` and `oidc.NewProvider(ctx, "https://accounts.google.com")`. `/logout` is a POST through `CheckWrite` that deletes the session and clears the cookie.
- [ ] **Step 4:** Run `go test ./...`. Expect PASS.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: google login, sessions, csrf and host routing"`.

---

### Task 7: UI shell, page list and page view

**Files:**
- Create:
  - `internal/web/templates/layout.html`, `login.html`, `list.html`, `_page_rows.html`, `view.html`, `new.html`, `error.html`
  - `internal/web/static/app.js`, `internal/web/tailwind.css`, `internal/web/pages.go`
  - `Makefile` with targets `css` (`tailwindcss -i internal/web/tailwind.css -o internal/web/static/app.css --minify`), `build` (`css` + `GOOS=linux GOARCH=amd64 go build -o bin/teampages ./cmd/teampages`) and `test`
- Vendor (ask the user before downloading): `internal/web/static/htmx.min.js` (htmx 2.x) and `internal/web/static/alpine-csp.min.js` (`@alpinejs/csp` 3.x). Record the versions in the README.
- Test: `internal/web/pages_test.go`

**Interfaces:**
- Consumes: `pages.Service` (Task 4), `content.Sign`/`content.URL` (Task 5), `auth.UserFrom`, `auth.CSRFToken` (Task 6)
- Produces routes:
  - `GET /?tab=mine|shared|team|trash&q=`: full page, or only `_page_rows.html` when `HX-Request: true`.
  - `GET /new`, `POST /pages`: multipart. The field `files` takes many files whose filenames carry the relative path (`webkitRelativePath`, sent by `app.js`), plus a `title` field. On success, 303 to `/a/{id}`.
  - `GET /a/{id}`: the view.
  - `GET /a/{id}/frame-url`: JSON `{"url": "..."}` with a fresh 15-minute token.
  - `POST /a/{id}/versions`: multipart `files`, `base_version`.
  - `POST /a/{id}/rename`, `POST /a/{id}/delete`, `POST /a/{id}/restore`
- Error mapping:
  - `ErrNotFound` → 404 page.
  - `ErrForbidden` → 403.
  - `ErrInvalid` → 400 with the message.
  - `ConflictError` → 409 "page changed, reload (current version N)".
- Templates:
  - Every POST form and the htmx `hx-headers` carry the CSRF token.
  - There are no inline scripts, styles or event handlers (CSP). Behaviour lives in `app.js` and in Alpine components registered with `Alpine.data`.
  - `htmx.config.allowEval = false` is set in `app.js`.
  - The view page's iframe uses `sandbox="allow-scripts allow-forms allow-popups allow-modals allow-downloads"` and `src` = the content URL.
  - `app.js` calls `/a/{id}/frame-url` when the tab regains focus after 14 minutes and swaps the `src`.
  - "Open full screen" fetches a fresh URL and opens it in a new tab.
- UI look: Tailwind, clean, with dark mode via `prefers-color-scheme` plus a toggle. Show an empty state on each tab and a toast for errors. Visual details are the builder's call; show the user screenshots in Task 10.

- [ ] **Step 1: Write failing tests** (`httptest` with a real `pages.Service` on a temp DB and a fake logged-in user via the session cookie)
  - `TestListTabs`: the owner sees the page in `mine` and not in `shared`; a user it is shared with sees it in `shared`. `q` filters it. `HX-Request` returns the rows without `<html`.
  - `TestTitleEscaped`: the title `<img src=x onerror=alert(1)> hx-get="/x"` renders escaped (no raw `<img`), including inside attributes.
  - `TestUploadFolder`: a multipart upload of `site/index.html`, `site/ảnh 1.png` → 303 `/a/{id}`, and `ReadFiles` gives `index.html`, `ảnh 1.png`.
  - `TestUploadErrors` (table): no `index.html` → 400; a missing CSRF token → 403.
  - `TestView`: the owner gets 200, the iframe `src` starts with `CONTENT_ORIGIN + "/t/"`, and the token verifies for this page and version. A stranger → 404.
  - `TestFrameURL`: returns a URL with a token whose `Exp` is `now + 15m`.
  - `TestNewVersionConflict`: a stale `base_version` → 409.
  - `TestDeleteRestore`: the owner deletes, then the page is in the trash tab, then restore. An editor deleting → 403.
- [ ] **Step 2:** Run `go test ./internal/web/`. Expect FAIL.
- [ ] **Step 3:** Implement the handlers, templates and `app.js`. Ask the user to install the Tailwind standalone CLI (for example `brew install tailwindcss`) and to approve the two vendor downloads, then run `make css`.
- [ ] **Step 4:** Run `go test ./...`. Expect PASS. Run `make css`. Expect `internal/web/static/app.css` to be written.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: page list, upload and view UI"`.

---

### Task 8: Share dialog, API keys page and admin whitelist

**Files:**
- Create:
  - `internal/web/share.go`, `internal/web/keys.go`, `internal/web/admin.go`
  - `internal/web/templates/_share_dialog.html`, `keys.html`, `_key_created.html`, `admin.html`
- Test: `internal/web/share_test.go`, `internal/web/keys_test.go`, `internal/web/admin_test.go`

**Interfaces:**
- Consumes: `pages.Service` shares (Task 4), `apikey.Service` (Task 3), `auth.Store` whitelist (Task 2)
- Produces routes:
  - `GET /a/{id}/share`: dialog partial, owner only.
  - `POST /a/{id}/shares` with `email`, `role` → re-rendered dialog.
  - `POST /a/{id}/shares/delete` with `email`.
  - `POST /a/{id}/team-access` with `role` = `off|view|edit`.
  - `GET /emails?q=`: datalist options of whitelisted emails, at most 10, for logged-in users.
  - `GET /keys`; `POST /keys` with `name` → `_key_created.html`, which shows the plaintext once and the copyable command `claude mcp add --transport http pages <AppOrigin>/mcp --header "Authorization: Bearer <key>"`.
  - `POST /keys/{id}/revoke`.
  - `GET /admin/whitelist`, `POST /admin/whitelist` with `email`, `POST /admin/whitelist/delete` with `email`. All are admin only; anyone else gets 404.

- [ ] **Step 1: Write failing tests**
  - `TestShareFlow`:
    - The owner shares edit with `B@x.com` → B can `POST /a/{id}/versions`.
    - The owner changes B to view → B gets 403 on a version POST.
    - The owner removes B → B gets 404 on the view.
    - An editor calling `GET /a/{id}/share` → 403.
  - `TestTeamAccess`: `role=view` → a third whitelisted user sees the page in the `team` tab; `role=off` → 404.
  - `TestKeysPage`: create → the response contains the plaintext and `claude mcp add`, and `GET /keys` afterwards does not contain the plaintext. Revoke → `apikey.Verify` fails.
  - `TestAdminWhitelist`: a non-admin → 404. The admin adds `" New@X.com"` → `IsAllowed("new@x.com")`. Deleting it → that user's session gets 302 to `/login` on the next request.
- [ ] **Step 2:** Run `go test ./internal/web/`. Expect FAIL.
- [ ] **Step 3:** Implement. The dialog is an Alpine component that opens and closes; its form posts with htmx and swaps the dialog body. Pin the Review Focus item 5 focus-refresh in `app.js` here if Task 7 left it out.
- [ ] **Step 4:** Run `go test ./...`. Expect PASS.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: sharing, api keys and whitelist admin UI"`.

---

### Task 9: MCP server

**Files:**
- Create: `internal/mcpserver/server.go`
- Modify: `cmd/teampages/main.go` (mount at `/mcp` on the app host, outside `RequireUser` and `CheckWrite`)
- Test: `internal/mcpserver/server_test.go`

**Interfaces:**
- Consumes: `apikey.Service.Verify`, `pages.Service` (Create, NewVersion, List, ReadFiles, Get), `auth.User`
- Produces: `mcpserver.New(keys *apikey.Service, svc *pages.Service, users func(ctx context.Context, id int64) (auth.User, error), appOrigin string) http.Handler`
  - It wraps `mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)` in `auth.RequireBearerToken(verifier, nil)`. Here `auth` is the go-sdk `auth` package; alias it `mcpauth` to avoid clashing with ours.
  - The verifier calls `keys.Verify` and returns `&mcpauth.TokenInfo{UserID: strconv.FormatInt(u.ID, 10), Expiration: now+1h}`. On failure it returns an error wrapping `mcpauth.ErrInvalidToken`.
  - Tool handlers read the user from `req.Extra.TokenInfo.UserID`. Confirm the field path in the SDK version you install.
- Tools, registered with `mcp.AddTool` and typed In/Out structs that have `jsonschema` descriptions:
  - Shared input type: `FileIn { Path string; Content string; Encoding string /* "utf8" (default) | "base64" */ }`
  - `publish`: In `{Title string; Files []FileIn}` → Out `{ID string; Version int; URL string /* AppOrigin + "/a/" + id */}`
  - `update`: In `{ID string; BaseVersion int; Files []FileIn; Title *string}` → the same Out. On `ConflictError`, return a tool error saying `"conflict: current version is N; call read and retry"`.
  - `list`: In `{Query string}` → Out `{Pages []{ID, Title, Owner, Role string; Version int; UpdatedAt string}}`
  - `read`: In `{ID string; Version int}` → Out `{Version int; Files []{Path string; Content string /* text only */; Size int; Binary bool}}`. A file is text when it is valid UTF-8 and its extension is in `html, htm, css, js, mjs, json, svg, txt, md, csv, xml`.
  - Tool descriptions must state:
    - New pages are private; share on the web.
    - Pages run sandboxed: no `localStorage` and no cookies.
    - `update` sends the complete file set.
- Errors: `ErrNotFound`, `ErrForbidden`, `ErrInvalid` and bad base64 become tool errors (`IsError: true`) with a short message, never a panic or a 500.

- [ ] **Step 1: Write failing tests** (start `httptest.NewServer(New(...))`, connect with the SDK client `mcp.NewClient` + `mcp.StreamableClientTransport` using an `http.Client` that adds the bearer header)
  - `TestMCP_Unauthorized`: no key, a bad key, or a revoked key → connecting fails with 401.
  - `TestMCP_PublishReadList`: `publish` with `index.html` + a base64 PNG → `URL` = `AppOrigin+"/a/"+ID`, the page is private (another user's `list` doesn't show it), and `read` returns the HTML text and the PNG as `Binary: true`.
  - `TestMCP_UpdateConflict`: `update` with `BaseVersion` 1 → version 2; repeating it → a tool error containing `"current version is 2"`.
  - `TestMCP_Permissions`: a view-only user's `update` → a tool error; an editor's `update` → OK.
  - `TestMCP_BadInput` (table): `../x` as a path, no `index.html`, or invalid base64 → a tool error, and the server keeps serving.
- [ ] **Step 2:** Run `go test ./internal/mcpserver/`. Expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./...`. Expect PASS.
- [ ] **Step 5: Checkpoint.** Hand the user `git commit -m "feat: mcp server for claude code"`.

---

### Task 10: Trash purge, deploy files, README and end-to-end check

**Files:**
- Modify: `cmd/teampages/main.go`. Add an hourly loop calling `PurgeTrash(now - TrashRetention)` and logging errors, and a graceful shutdown on SIGTERM.
- Create: `deploy/Caddyfile`, `deploy/teampages.service`, `deploy/teampages.env.example`, `README.md`
- Test: `cmd/teampages/main_test.go`

**Interfaces:**
- Consumes: everything above.
- `Caddyfile`: two site blocks, `app.example.com` and `content.example.com`, each with `reverse_proxy 127.0.0.1:8080` and `encode zstd gzip`.
- `teampages.service`:
  - Runs as a dedicated `teampages` user with `EnvironmentFile=/etc/teampages.env`.
  - Hardening: `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ReadWritePaths=/var/lib/teampages`.
  - `Restart=on-failure`.
- `README.md` covers:
  1. DNS records for both subdomains.
  2. Creating the Google OAuth client, with redirect URI `https://app.example.com/auth/callback`.
  3. Generating `TP_SIGNING_KEY` (`openssl rand -hex 32`).
  4. `make build`, rsync, install the unit, `systemctl enable --now`.
  5. Backup with `sqlite3 app.db ".backup app-backup.db"` + rsync `pages/`.
  6. Adding the MCP server to Claude Code.
  7. A note that pages cannot use `localStorage`.

- [ ] **Step 1: Write failing test**
  - `TestEndToEnd`: build `web.NewServer` with all real services on a temp dir and a fake session for 2 users.
    1. The owner uploads a page.
    2. The owner shares view with the second user.
    3. The second user opens `/a/{id}` and follows the iframe URL against the content host → 200 HTML.
    4. The owner removes the share → the second user gets 404 on `/a/{id}`.
    5. The purge with the page trashed 31 days ago removes it.
- [ ] **Step 2:** Run `go test ./cmd/teampages/`. Expect FAIL.
- [ ] **Step 3:** Implement the purge loop, the shutdown and the deploy files.
- [ ] **Step 4:** Run `go test -race ./...` and `go vet ./...`. Expect PASS with no vet output. Then run `make build`; expect `bin/teampages` to exist.
- [ ] **Step 5: Local visual check.**
  1. Run the binary on `127.0.0.1:8080` with `http://localhost:8080` as the app origin and `http://127.0.0.1:8080` as the content origin (the host router tells them apart by `Host`). Google's OAuth client must list `http://localhost:8080/auth/callback`. The dev exception in `config.Load` allows `http://localhost`; add `127.0.0.1` to it if needed.
  2. Use a whitelisted test Google account that the user signs in with in the browser pane.
  3. Screenshot the list, view, share dialog, keys page and admin page in light and dark modes, and show them to the user.
- [ ] **Step 6: Checkpoint.** Hand the user `git commit -m "feat: purge job, deploy files and readme"`.
