# Live Notion data in pages: design

## Intent

On claude.ai, a page can read the owner's Notion databases live through a connector, so a dashboard
always shows current rows. Artifold pages are static files, so a page that needs Notion data today
must have a snapshot baked in. Snapshots go stale, and for sensitive data copying rows into page
files is worse than reading them on demand.

This feature lets a page owner attach **named, read-only Notion sources** to a page. Page code
fetches a source by name and gets the current rows as JSON. The Notion token stays on the server.

## Decisions (made by the user)

- **Approach A: the owner's token.** Each user pastes a Notion *internal integration* token once.
  A page's sources run with its owner's token, so **anyone who can view the page sees the data**,
  the same as a shared connector on claude.ai.
- Not B (per-viewer OAuth: needs a public Notion integration, an OAuth flow and per-viewer tokens)
  and not C (scheduled sync to files: data is never live).

## Goals

- `fetch(base + "/_data/tasks")` from page code returns the rows of the Notion source the owner
  named `tasks`, current to within a minute.
- Works unchanged in the web app, the public-link view (refused, see below) and the iOS and Android
  WebViews, because the data is served from the content origin the page already loads from.
- The owner adds, edits and removes sources in the web UI and through MCP, so Claude can wire a
  page's sources while publishing it.

## Non-goals

- Writing to Notion. No create, update or delete, ever.
- Filters, sorts or queries chosen by page code. A source is a fixed query set by the owner; page
  code filters and sorts the returned rows itself.
- Sources other than Notion, and per-viewer stores (data each viewer saves for themself).
- Managing connections or sources from the mobile apps (they only display pages; data works there
  with no app change).
- Notion views: the API does not apply a view's filter or sort, so a view URL is used only to find
  its database.

## Anti-goals

- The Notion token reaching any browser, page file, log line or API response.
- Data reachable through a public link, or by anyone who cannot view the page.
- Page code able to name a Notion database the owner did not attach.

## How it works

```
page JS (sandboxed, content origin)
  └─ GET /t/<content token>/_data/<name>          same origin, no cookies needed
       content host: verify token (page, version, expiry, kind = member)
         → page exists, not in trash
         → source <name> is attached to the page
         → owner's Notion connection exists
         → cache hit (≤ 60 s)? return it
         → POST api.notion.com/v1/data_sources/<id>/query (paged) with owner's token
         → flatten properties → JSON
```

The content token is already the proof that its holder was allowed to view this page version: the
app origin issues it only after checking the viewer's role (or the public link). Reusing it means no
postMessage bridge, no new credential and no mobile change.

### Content token gains a kind

`content.Token` gets `Public bool`, signed as a fourth payload field (`m` for member, `p` for public
link). Both public-link paths sign `p`: `publicView`'s first frame URL (today it reuses the
shared `frameURL` helper, so it needs its own) and `publicFrameURL`. The member view, its
frame-URL refresh and `/api/v1/pages/{id}/frame-url` sign `m`. `Verify` accepts only the
four-field form, so tokens issued before the deploy stop working; open frames recover on their next
frame-URL refresh (at most `TP_CONTENT_TOKEN_TTL`, 15 min). The data route refuses `p` tokens with
403 `{"error":"data is not available through a public link"}`. File serving ignores the kind.

Accepted: a viewer whose share is removed can read data until their token expires (≤ 15 min), the
same window that already applies to page files.

### Data route

- Path: `GET|HEAD /t/<token>/_data/<name>`. `name` matches `^[a-z0-9][a-z0-9_-]{0,39}$`.
- The `_data` top-level folder becomes reserved: `NormalizeUpload` rejects a file whose path starts
  with `_data/`, so a page file can never shadow the route. Before deploying, check the production
  data directory for existing versions with a top-level `_data/` folder; none is expected.
- Success: `200`, `Content-Type: application/json`, `Cache-Control: no-store`, the body below.
- Errors, all JSON `{"error": "<message>"}`: 403 bad or public token, 404 page gone or unknown
  source, 409 owner has no Notion connection, 502 Notion refused or failed (message names the
  Notion status, never the token), 504 Notion timed out (20 s total per request).
- Page code helper, documented in the MCP `publish` notes:
  `const base = location.pathname.split("/").slice(0, 3).join("/"); // "/t/<token>"`.

### Response body

```json
{
  "source": "tasks",
  "fetched_at": "2026-12-08T09:30:00Z",
  "truncated": false,
  "rows": [
    {"id": "…", "url": "https://www.notion.so/…", "created_time": "…", "last_edited_time": "…",
     "props": {"Name": "Ship v2", "Points": 5, "Status": "In progress", "Due": "2026-12-20"}}
  ]
}
```

Property flattening (by Notion property type):

| Type | Value |
|---|---|
| title, rich_text | plain text string |
| number, checkbox, url, email, phone_number | as is |
| select, status | option name or null |
| multi_select | array of names |
| date | `start` string; object `{start, end}` when `end` is set |
| people | array of names (no emails) |
| relation | array of page ids |
| formula, rollup | the inner value, flattened by the same rules |
| files | array of URLs (Notion's signed links expire in about an hour) |
| created_time, last_edited_time, unique_id, created_by, last_edited_by | string / `PREFIX-n` / name |
| anything else | null |

### Fetching and caching

- Notion API: `POST https://api.notion.com/v1/data_sources/{id}/query`, header
  `Notion-Version: 2026-03-11`, `page_size: 100`, following `next_cursor`. The host is fixed; ids
  are validated as 32 hex digits (dashes allowed) before use.
- `filter_properties` comes from the source's property list when set.
- Cap: 2,000 rows (20 pages). Past it, return what was fetched with `truncated: true`.
- On 429, wait `Retry-After` (max 5 s) and retry once; otherwise fail with 502.
- In-memory cache keyed by source id, 60 s, with concurrent misses collapsed into one fetch
  (`singleflight`-style, hand-rolled with a mutex and a map: no new dependency). Removing or editing
  a source, or deleting a connection, drops its cache entries.

### Storage (migration 4)

```sql
CREATE TABLE notion_connections (
    user_id        INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_enc      BLOB NOT NULL,        -- AES-256-GCM, nonce prepended
    workspace_name TEXT NOT NULL,
    created_at     INTEGER NOT NULL
);

CREATE TABLE page_data_sources (
    page_id        TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    data_source_id TEXT NOT NULL,
    title          TEXT NOT NULL,        -- Notion data source title, for the UI
    properties     TEXT NOT NULL DEFAULT '[]',  -- JSON array of property names; empty = all
    created_at     INTEGER NOT NULL,
    PRIMARY KEY (page_id, name)
);
```

- Sources belong to the page, not to a version, so uploading a new version keeps them.
- At most 20 sources per page.
- Encryption key: HKDF-SHA256 from `TP_SIGNING_KEY` with info `artifold notion token v1`. No new
  setting. Cost: rotating the signing key makes stored tokens unreadable; users then reconnect
  (the UI shows "reconnect" when decryption fails).

### Who may do what

- Connect, replace or remove a Notion token: the user, for themself only.
- Add, edit or remove a page's sources: **the page owner only**, and only while connected. Editors
  can still upload versions whose code reads existing sources; they already see the data.
- Read data: anyone holding a member content token for the page.
- Deleting the connection leaves sources in place; they answer 409 until the owner reconnects.
- Removing a user's email from the whitelist (which already ends their sessions, keys and public
  links) also deletes their Notion connection, so a departed owner's pages stop serving data.
  *(Designer's call.)*

### Web UI

- **Settings → Notion** (new section on the existing `/keys` page, renamed in the nav to
  "Settings"): paste token, server calls `GET /v1/users/me` to check it and stores the bot's
  workspace name; shows "Connected to <workspace>" with Replace and Disconnect. Replace stores the
  new token, then re-runs the one-row check on each of the user's sources and lists the ones it can
  no longer read. *(Designer's call: warn, don't refuse.)* The token field is
  write-only; the token is never rendered back.
- **View page → owner menu → "Data sources"** dialog (htmx, same pattern as the share dialog): a
  list of `name → Notion title` with Remove, and an add form: name, Notion link (database URL,
  view URL or data source id), optional property names (one per line). On save the server
  resolves the link: try `GET /v1/data_sources/{id}`; on 404 `GET /v1/databases/{id}` and use its
  single data source (more than one: ask for the data source id). It then runs a one-row query to
  prove the integration can read it, and stores the Notion title.
- Share dialog: when the page has sources, the public-link toggle shows "Notion data is not
  shown through a public link".

### MCP

- New tool `set_data_sources(page_id, sources: [{name, notion, properties?}])`: replaces the whole
  list, owner only, same resolution and checks as the web form. Returns the stored list.
- `read` output includes the page's source names, so Claude knows what page code may fetch.
- `publish`/`update` notes gain two lines: the `_data/<name>` route, the base-path helper, and that
  data needs `set_data_sources` first.

### Logging

One line per data request: page id, source name, status, row count, cache hit, duration. Never the
token, never row content.

## Code layout

- `internal/notion`: HTTP client (query, retrieve database / data source, users/me), property
  flattening, token encryption. Pure, tested with an `httptest` fake Notion.
- `internal/pages/datasources.go`: connection and source store, owner checks, cache invalidation.
- `internal/content`: token kind; `NewHandler` takes a data handler for the `_data/` prefix.
- `internal/web`: settings section, data sources dialog, share-dialog note.
- `internal/mcpserver`: `set_data_sources`, `read` field, notes.

## Tests (must exist)

- Token: `m`/`p` round-trip; three-field tokens rejected.
- Data route: public token 403; trashed page 404; unknown source 404; no connection 409; Notion 500
  → 502 with no token in the body; happy path flattens every listed type; pagination stops at
  2,000 with `truncated`; second request within 60 s does not hit Notion; concurrent misses make
  one Notion call.
- Upload of a `_data/x` file is rejected.
- Only the owner can change sources (editor and viewer get 403 in web and MCP).
- The token never appears in any web response, MCP result or log line (assert on captured output).
- Encrypt/decrypt round-trip; wrong key reports "reconnect".

## Left to the builder

Template copy and layout of the two UI pieces, error wording beyond the codes above, and the exact
cache structure.

## Follow-up after this ships

Move dashboards that read Notion on claude.ai onto this feature instead of data snapshots; parts
that save per-viewer data stay out until a per-viewer store exists.
