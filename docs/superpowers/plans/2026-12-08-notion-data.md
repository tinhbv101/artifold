# Live Notion Data Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A page owner attaches named, read-only Notion sources to a page; page code reads
`/t/<token>/_data/<name>` on the content origin and gets current rows as JSON.

**Architecture:** The content token gains a member/public kind. The content handler routes the
reserved `_data/` prefix to a new `internal/livedata` service, which checks the source, loads the
owner's encrypted Notion token, and queries Notion through a new `internal/notion` client with a
60 s cache. Owners manage the token in Settings and sources in a view-page dialog or through MCP.

**Tech Stack:** Go 1.27 stdlib (`net/http`, `crypto/aes`, `crypto/cipher`, `crypto/hkdf`,
`encoding/json`), modernc sqlite, html/template + htmx, the existing MCP Go SDK. No new dependency.

**Spec:** `docs/superpowers/specs/2026-12-08-notion-data-design.md`

## Global Constraints

- Notion host `https://api.notion.com`, header `Notion-Version: 2026-03-11`, `page_size: 100`,
  row cap 2,000 with `truncated: true`, 20 s total timeout per data request.
- On 429: wait `Retry-After` (max 5 s), retry once, else 502.
- Source name `^[a-z0-9][a-z0-9_-]{0,39}$`; at most 20 sources per page.
- Notion ids: 32 hex digits, dashes allowed, stored lowercase without dashes.
- Cache: 60 s; concurrent misses for one key make one Notion call.
- Data route errors are JSON `{"error": "..."}`: 403 bad/public token, 404 page gone or unknown
  source, 409 not connected (or token unreadable), 502 Notion failed, 504 Notion timeout.
- Public-token message, exact: `data is not available through a public link`.
- Success headers: `Content-Type: application/json`, `Cache-Control: no-store`.
- Encryption: AES-256-GCM, nonce prepended, key = HKDF-SHA256(`TP_SIGNING_KEY`, info
  `artifold notion token v1`).
- The Notion token never appears in any HTTP response, MCP result, template or log line.
- Log one line per data request: page id, source, status, rows, cache hit, duration.
- No real domain or other private info in any committed file (the repo is public).
- Comments in English, short. No commits or pushes by agents; leave the working tree for the user.

## Review Focus

1. A public-link visitor's *first* page load (`publicView`) must carry a `p` token, not only the
   refresh endpoint. Test: Task 1 `TestPublicViewSignsPublicToken`.
2. A Notion error response must not leak into our body beyond status and Notion's error `code`.
   Test: Task 4 `TestServeDataNotionErrorHidesDetails`.
3. Rich text with several segments, null selects, empty dates and nested rollup arrays flatten
   without panics. Test: Task 3 `TestFlattenEdgeCases`.
4. After Disconnect or Replace, a cached result must not keep being served. Test: Task 4
   `TestCacheDroppedOnConnectionChange`.
5. A stored token that no longer decrypts (signing key rotated) reports "reconnect" in Settings and
   409 on data, never 500. Test: Task 4 `TestUnreadableTokenIs409`.

---

### Task 1: Content token kind

**Files:**
- Modify: `internal/content/token.go`, `internal/content/token_test.go`
- Modify: `internal/web/pages.go:196` (`frameURL`), `internal/web/public.go:43-56`
- Modify: `internal/api/api.go:195` (`frameURL`)
- Test: `internal/web/public_test.go`

**Interfaces:**
- Produces: `content.Token{PageID string; Version int; Exp time.Time; Public bool}`; payload
  `"<id>|<v>|<exp>|m"` or `"…|p"`. `Verify` rejects any payload without exactly 4 fields or with a
  kind other than `m`/`p`.
- Produces: `func (h pageHandlers) publicFrameURL(id string, version int) string` used by both
  `publicView` and the public refresh handler (rename the existing handler method if the name
  clashes).

- [ ] **Step 1: Write failing tests**
  - `TestTokenKindRoundTrip`: sign `Public:false` and `Public:true`, verify, assert `Public` matches.
  - `TestVerifyRejectsThreeFieldToken`: hand-build a signed 3-field payload with the same HMAC
    scheme; `Verify` returns `ErrBadToken`.
  - `TestPublicViewSignsPublicToken`: GET `/p/{token}` and `/p/{token}/frame-url`; extract the
    token from the frame URL; `content.Verify` gives `Public == true`. GET `/a/{id}/frame-url` as a
    member gives `Public == false`.
- [ ] **Step 2: Run `go test ./internal/content/ ./internal/web/` and see them fail**
- [ ] **Step 3: Implement** the fourth field and the public signer; every member issuer passes
  `Public:false` explicitly.
- [ ] **Step 4: Run `go test ./...`, all pass**
- [ ] **Step 5: Stop for the user to commit** (`feat: mark content tokens as member or public`)

### Task 2: Schema, reserved folder, deprovisioning

**Files:**
- Create: `internal/db/migrate_4.sql` (the two tables exactly as in the spec "Storage" section)
- Modify: `internal/db/db.go` (embed and append `migrate4`)
- Modify: `internal/pages/files.go` (`NormalizeUpload`)
- Modify: `internal/auth/store.go` (`RemoveAllowed`)
- Test: `internal/db/db_test.go`, `internal/pages/files_test.go`, `internal/auth/store_test.go`

**Interfaces:**
- Produces: tables `notion_connections`, `page_data_sources`; `schemaVersion == 4`.

- [ ] **Step 1: Write failing tests**
  - `TestMigrateToV4`: open a v3 database, migrate, insert one row into each new table.
  - `TestUploadRejectsDataFolder`: `NormalizeUpload` with `_data/x.json` → `ErrInvalid`; with
    `sub/_data/x.json` → accepted. It must also reject `_data/x` *after* single-folder stripping
    (`site/_data/x` + `site/index.html`).
  - `TestRemoveAllowedDeletesNotionConnection`: insert a connection row, remove the email, row gone.
- [ ] **Step 2: Run and see them fail**
- [ ] **Step 3: Implement** (the `_data` check goes after the wrapper folder is stripped)
- [ ] **Step 4: Run `go test ./...`, all pass**
- [ ] **Step 5: Stop for the user to commit** (`feat: add notion data tables and reserve _data`)

### Task 3: `internal/notion` client, flattening, sealing

**Files:**
- Create: `internal/notion/client.go`, `internal/notion/flatten.go`, `internal/notion/seal.go`,
  `internal/notion/ref.go` and a `_test.go` for each

**Interfaces:**
- Produces:
  - `type Client struct { BaseURL string; HTTP *http.Client }`; `func New() *Client` sets
    `BaseURL = "https://api.notion.com"`. Only tests change `BaseURL`.
  - `func (c *Client) Me(ctx context.Context, token string) (workspace string, err error)` —
    `GET /v1/users/me`, workspace from `bot.workspace_name`.
  - `func (c *Client) Resolve(ctx context.Context, token, ref string) (dsID, title string, err error)`
    — `ParseRef`, then `GET /v1/data_sources/{id}`; on 404 `GET /v1/databases/{id}` and use its
    single `data_sources` entry (several → `ErrAmbiguous`).
  - `func (c *Client) Query(ctx context.Context, token, dsID string, props []string, maxRows int) (rows []Row, truncated bool, err error)`
  - `type Row struct { ID string \`json:"id"\`; URL string \`json:"url"\`; CreatedTime string \`json:"created_time"\`; LastEditedTime string \`json:"last_edited_time"\`; Props map[string]any \`json:"props"\` }`
  - `type APIError struct { Status int; Code string }` with `Error() == "notion: <status> <code>"`;
    the body's `message` is never kept.
  - `var ErrAmbiguous = errors.New("database has several data sources; give the data source id")`
  - `func ParseRef(s string) (string, error)` — accepts a bare id, a dashed UUID, or a notion.so /
    notion.com URL (database or view), returns 32 lowercase hex.
  - `func Flatten(prop map[string]any) any` per the spec's flattening table.
  - `func NewSealer(signingKey []byte) (*Sealer, error)`; `(*Sealer).Seal(plain []byte) ([]byte, error)`;
    `(*Sealer).Open(sealed []byte) ([]byte, error)`; `var ErrUnreadable`.

- [ ] **Step 1: Write failing tests** against an `httptest.Server` fake Notion:
  - `TestQueryPaginatesAndCaps`: fake returns 3 pages of 100 with `has_more`; `maxRows 250` →
    250 rows, `truncated true`; asserts `Notion-Version: 2026-03-11`, `Authorization: Bearer tok`,
    `page_size 100`, and `filter_properties` repeated once per prop in the query string.
  - `TestQueryRetriesOnce429`: first call 429 `Retry-After: 0`, second 200 → ok; two 429s → `APIError{429}`.
  - `TestResolveDatabaseFallback`: data source 404 → database with one source → its id and title;
    two sources → `ErrAmbiguous`.
  - `TestAPIErrorDropsMessage`: fake returns 401 with a message containing `tok`; `err.Error()`
    has no `tok`.
  - `TestParseRef`: bare, dashed, `https://www.notion.so/x-<id>?v=…`, `https://app.notion.com/p/<id>`
    → same id; `javascript:…`, 31 hex, non-hex → error.
  - `TestFlattenTypes`: one case per table row in the spec.
  - `TestFlattenEdgeCases`: multi-segment rich text joins; null select → nil; date without end →
    string; rollup array of numbers → `[]any`; unknown type → nil.
  - `TestSealRoundTrip` and `TestOpenWithOtherKeyIsUnreadable`.
- [ ] **Step 2: Run `go test ./internal/notion/` and see them fail**
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run, all pass; `go vet ./...` clean**
- [ ] **Step 5: Stop for the user to commit** (`feat: add notion client`)

### Task 4: `internal/livedata` service and the data route

**Files:**
- Create: `internal/livedata/service.go` (store + owner checks), `internal/livedata/serve.go`
  (cache, `ServeData`), tests for both
- Modify: `internal/content/handler.go` (`NewHandler` signature, `_data/` routing)
- Modify: `cmd/teampages/main.go` (wiring)

**Interfaces:**
- Consumes: Task 1 `Token.Public`; Task 3 `notion.Client`, `Sealer`, `APIError`, `Row`;
  `pages.Service.Get` (role via `Page.MyRole`), `pages.ErrNotFound/ErrForbidden/ErrInvalid`.
- Produces:
  - `func NewService(db *sql.DB, ps *pages.Service, nc *notion.Client, sealer *notion.Sealer, now func() time.Time) *Service`
  - `type Connection struct { Workspace string; Connected, Unreadable bool }`
  - `type Source struct { Name, DataSourceID, Title string; Properties []string }`
  - `type SourceInput struct { Name, Notion string; Properties []string }`
  - `var ErrNotConnected = errors.New("connect Notion in Settings first")`
  - `(s *Service) Connection(ctx, u auth.User) (Connection, error)`
  - `(s *Service) Connect(ctx, u auth.User, token string) (unreadable []Source, err error)` —
    checks with `Me`, stores, then one-row `Query` per source of pages the user owns; returns those
    that fail.
  - `(s *Service) Disconnect(ctx, u auth.User) error`
  - `(s *Service) Sources(ctx, u auth.User, pageID string) ([]Source, error)` — view role.
  - `(s *Service) AddSource(ctx, u auth.User, pageID string, in SourceInput) (Source, error)` —
    owner, connected, name rule, cap 20, `Resolve` + one-row `Query`.
  - `(s *Service) RemoveSource(ctx, u auth.User, pageID, name string) error` — owner.
  - `(s *Service) SetSources(ctx, u auth.User, pageID string, in []SourceInput) ([]Source, error)` —
    owner; resolves all first, then replaces in one transaction.
  - `(s *Service) ServeData(w http.ResponseWriter, r *http.Request, pageID, name string)`
  - `content.DataServer interface { ServeData(w http.ResponseWriter, r *http.Request, pageID, name string) }`
  - `content.NewHandler(key []byte, fileOnDisk func(string, int, string) string, data content.DataServer, now func() time.Time) http.Handler`
- Ruling: the spec placed the store in `internal/pages/datasources.go`; it goes in
  `internal/livedata` so `pages` does not depend on `notion`.
- Shortcut allowed: any connection or source write clears the whole cache (comment it as a
  `shortcut:` line; upgrade to per-key invalidation if traffic grows).

- [ ] **Step 1: Write failing tests** (fake Notion via `httptest`, real sqlite via the existing
  test DB helper):
  - `TestDataRouteRefusesPublicToken`: 403 with the exact message.
  - `TestServeDataHappyPath`: JSON body has `source`, `fetched_at`, `truncated`, flattened `rows`;
    headers `application/json` and `no-store`.
  - `TestServeDataStatuses`: trashed page 404, unknown source 404, owner not connected 409,
    Notion 500 → 502, Notion slower than the context deadline → 504 (inject a short timeout).
  - `TestServeDataNotionErrorHidesDetails`: body contains neither the token nor Notion's message.
  - `TestServeDataCaches`: two requests within 60 s → one Notion call; at 61 s (fake clock) → two.
  - `TestServeDataCollapsesConcurrentMisses`: 10 goroutines → one Notion call.
  - `TestCacheDroppedOnConnectionChange`: serve, `Disconnect`, serve → 409, not cached data.
  - `TestUnreadableTokenIs409`: store a token sealed with another key → `Connection.Unreadable`
    true, data 409.
  - `TestOnlyOwnerEditsSources`: editor and viewer get `ErrForbidden` from Add/Remove/Set.
  - `TestAddSourceValidates`: bad name, 21st source, unreadable database → `ErrInvalid` with a
    readable message.
  - `TestConnectReportsUnreadableSources`.
  - `TestTokenNeverLogged`: capture `slog` output across all of the above; it never contains the
    token string.
- [ ] **Step 2: Run `go test ./internal/livedata/ ./internal/content/` and see them fail**
- [ ] **Step 3: Implement**; wire in `main.go`: `notion.New()`, `notion.NewSealer(cfg.SigningKey)`,
  `livedata.NewService(...)`, pass it to `content.NewHandler` and keep it for Tasks 5-6 (`web.Deps`
  and `mcpserver.New` gain a `*livedata.Service` parameter).
- [ ] **Step 4: Run `go test ./...`, all pass**
- [ ] **Step 5: Stop for the user to commit** (`feat: serve notion data to pages`)

### Task 5: Web UI

**Files:**
- Modify: `internal/web/server.go` (routes), `internal/web/keys.go`, `internal/web/share.go`
- Create: `internal/web/datasources.go`, `internal/web/templates/_data_sources_dialog.html`
- Modify: `internal/web/templates/keys.html`, `view.html` (owner menu item + dialog like Share),
  `_share_dialog.html` (note), `layout.html` (nav label "Settings", title check)
- Test: `internal/web/datasources_test.go`, `internal/web/keys_test.go`, `internal/web/share_test.go`

**Interfaces:**
- Consumes: Task 4 service methods.
- Produces routes (all behind the existing session + CSRF middleware):
  `POST /settings/notion` (field `token`), `POST /settings/notion/delete`,
  `GET /a/{id}/data-sources`, `POST /a/{id}/data-sources` (fields `name`, `notion`, `properties`
  one per line), `POST /a/{id}/data-sources/delete` (field `name`).

- [ ] **Step 1: Write failing tests**
  - `TestNotionSettingsFlow`: connect (fake Notion) → page shows "Connected to <workspace>", the
    token is absent from the HTML; replace lists unreadable sources; disconnect.
  - `TestDataSourcesDialog`: owner adds and removes a source; the dialog lists name → title;
    an editor's GET shows the list without forms, and an editor's POST gets 403.
  - `TestShareDialogDataNote`: page with a source shows the public-link note; without, it does not.
- [ ] **Step 2: Run and see them fail**
- [ ] **Step 3: Implement** following the share dialog's htmx and template patterns; run
  `make css` if new classes are used.
- [ ] **Step 4: Run `go test ./...`; start the dev server and check both screens in light and dark**
- [ ] **Step 5: Stop for the user to commit** (`feat: notion settings and data sources dialog`)

### Task 6: MCP tool, notes, docs

**Files:**
- Modify: `internal/mcpserver/server.go`, `internal/mcpserver/server_test.go`
- Modify: `README.md` (one Features bullet, one MCP line), `docs/deploy.md` (pre-deploy check)

**Interfaces:**
- Produces: tool `set_data_sources` with input
  `{"page_id": string, "sources": [{"name": string, "notion": string, "properties": [string]}]}`
  and output `{"sources": [{"name","title","data_source_id","properties"}]}`; `ReadOut` gains
  `DataSources []string \`json:"data_sources"\``.
- `pageNotes` gains: pages read attached Notion sources at `<base>/_data/<name>` where
  `base = location.pathname.split("/").slice(0, 3).join("/")`; attach sources with
  `set_data_sources` (owner only); not available through public links.
- `docs/deploy.md` pre-deploy check:
  `find "$TP_DATA_DIR/pages" -mindepth 3 -maxdepth 3 -name _data` must print nothing
  (layout: `pages/<id>/<version>/<files>`).

- [ ] **Step 1: Write failing tests**: `TestSetDataSources` (owner ok, editor error, bad name
  error), `TestReadListsDataSources`, `TestNoTokenInToolResults`.
- [ ] **Step 2: Run and see them fail**
- [ ] **Step 3: Implement**
- [ ] **Step 4: Run `go test ./...` and `go vet ./...`; grep the diff for the real domain and any
  private data (must be none)**
- [ ] **Step 5: Stop for the user to commit** (`feat: set_data_sources MCP tool`)

### After all tasks

Whole-branch review with the security reviewer (this touches secrets, auth and a token-bearing
route). Then the user deploys; the first real check is connecting a real integration token and
attaching one database.
