<div align="center">

<img src="docs/brand/artifold-icon.svg" width="96" alt="Artifold logo">

# Artifold

**Publish an HTML page. Share it with your team. Let Claude Code do the publishing.**

A small, self-hosted home for the HTML artifacts your team makes: reports, dashboards,
prototypes, one-off tools. One Go binary, one SQLite file.

[![License: MIT](https://img.shields.io/badge/license-MIT-b94e28.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.27-00ADD8.svg?logo=go&logoColor=white)](go.mod)
[![iOS app](https://img.shields.io/badge/iOS-SwiftUI-2b2622.svg?logo=apple)](https://github.com/tinhbv101/artifold-ios)
[![Android app](https://img.shields.io/badge/Android-Compose-2b2622.svg?logo=android)](https://github.com/tinhbv101/artifold-android)

[Features](#features) · [How it works](#how-it-works) · [Quick start](#quick-start) ·
[Claude Code](#publish-from-claude-code-mcp) · [Deploy](docs/deploy.md) · [API](#json-api)

<img src="docs/screenshots/pages-light.png" alt="Artifold page grid with live thumbnails" width="860">

</div>

## Features

- **Upload anything static**: one HTML file, or a folder with an `index.html` and its assets.
- **Live thumbnails** in a card grid, with search, list view, a trash and a light/dark paper theme.
- **Share** with teammates as viewer or editor, open a page to the whole team, or create a
  **public link** that anyone can open without signing in.
- **Version history**: every upload is a version you can view or restore.
- **Comments** and **pins** on each page.
- **Templates**: "Trang mới" offers ready pages: whiteboards (Họp nhìn lại, Kiến trúc hệ thống, Lưu đồ phê
  duyệt, Sơ đồ ER mẫu, Sơ đồ tư duy), Design (Trang giới thiệu, Ứng dụng 3 màn hình, Bài trình bày 5 trang)
  and Sheets (Ngân sách, Theo dõi công việc). The seed files live in `internal/templates`.
- **Live page history**: whiteboards, sheets and design pages keep restorable snapshots ("Lịch sử"):
  one at most every 10 minutes while edited and before large MCP writes, imports and restores, 50 per
  page plus up to 20 older daily ones. Each one can be previewed and restored by editors.
- **Whiteboard comments**: pin a thread to a point or an element, reply, resolve and @mention; hidden
  from public links and thumbnails.
- **Team shape library**: save a whiteboard selection under "Của nhóm" in the library panel for the whole
  team; the author or an admin can delete it.
- **Exports**: whiteboards export the board or the selection to PNG, SVG and PDF in the browser, and
  diagrams to Mermaid text (flowchart, sequence, ER, class) on the clipboard.
- **Monitoring**: `GET /healthz` for uptime checks and the admin page "Tình trạng" (`/admin/status`) with
  database size, free disk, counts, recent errors and render failures; optional alerts to a webhook
  (`TP_ALERT_WEBHOOK`). See [deploy](docs/deploy.md).
- **Claude Code over MCP**: page, sharing, comment, version and notification tools with per-user API keys (see [Publish from Claude Code (MCP)](#publish-from-claude-code-mcp)).
- **Live Notion data**: attach a Notion database to a page and read it from page code.
- **Organize and find**: tags, folders (one level deep) and saved filter views ("Góc nhìn") on the page list;
  search also covers comments, tags and owner names; ⌘K / Ctrl+K opens a quick switcher, also from inside a
  live page.
- **Live documents** ("Tài liệu"): collaborative rich text with headings, lists, tables, images, per-block
  comments with @mentions, Markdown in and out, and PDF export.
- **Retro tools on whiteboards**: follow a presenter's view, dot voting (totals hidden until revealed), a shared
  timer on the server clock, hidden writing and "Gom nhóm". Design pages can follow a presenter too.
- **Sheets**: charts, dropdown lists, colour rules, per-user filter and sort views (read-only while on), sorting
  in Vietnamese order, and CSV/XLSX import into a new tab.
- **Design components**: masters with text overrides, nested instances, detach, and "Tải .html" standalone export.
- **Share links**: an opening time, an expiry day, an optional password (at least 8 characters; changing any of these
  signs out open viewers), embed code, a QR code, and guest comments under a display name.
- **Audit log and backups**: `/admin/audit`, per-page activity for owners, storage per user, "Tải tất cả trang"
  zip export, daily local backups with optional S3 upload. See [deploy](docs/deploy.md).
- **Team channels**: admins post mentions, comments and shares of team pages to Slack or Telegram
  ("Kênh thông báo", `/admin/channels`).
- **Task boards** ("Bảng việc"): columns, cards with assignees, due dates, labels, checklists and page
  links, list and month views, card comments; assignment and due-date notifications (none for cards in a
  column marked done, by default "Xong").
- **Review workflow**: request a review from up to five members, who approve or ask for changes; status
  badge, history, list filter and notifications.
- **Forms** ("Biểu mẫu"): questions of several types, answers from members or through the public link
  (rate-limited), collected into a linked sheet; conditions, several pages and file answers.
- **Page links and embeds**: `[[` to link pages in docs and comments, "Được nhắc đến ở" backlinks, and
  read-only embeds of other pages in docs and whiteboards, shown with the viewer's own access in an
  isolated frame the host page cannot read.
- **Version diff**: compare versions of plain pages (text and side-by-side image) and history snapshots
  of docs, sheets, boards and designs.
- **Import**: Markdown and Notion zips, Word `.docx`, Confluence HTML and draw.io diagrams, in the
  background with a summary of what was skipped.
- **AI assistant** with each member's own provider key: page summaries, "Vẽ bằng AI" on whiteboards,
  doc rewrite and translate, sheet formulas and `@ai` in comments. See [deploy](docs/deploy.md)
  (`TP_AI_ALLOW_PRIVATE`).
- **Websites** ("Trang web"): publish a group of your pages with navigation, search and a theme at
  `/s/<slug>/`, optionally on its own domain (`TP_SITE_HOSTS`, see [deploy](docs/deploy.md)).
- **View analytics**: owners see who viewed a page over 30 days; admins see the most viewed pages.
- **Groups and workspaces**: admins create member groups and workspaces; share a page with a group, and
  keep a workspace's pages, folders and channels to its members.
- **Help center** ("Trợ giúp", `/help`): short articles in Vietnamese and English with accent-insensitive search,
  "?" links next to features, and a first-run tour. Articles live in `internal/help/articles`; text in bold must be
  an exact UI label (a test checks it).
- **Email digest**: optional daily or weekly summary by email (`TP_SMTP_*`, see [deploy](docs/deploy.md)).
- **Automations** ("Tự động hoá", `/automations`, API and MCP): "khi <trigger> thì <action>" rules per page or
  workspace (form response, card created/moved/assigned/due, review requested/decided, page created/versioned,
  comment keyword, daily/weekly schedule → create/move card, label, tag, notify, post to a channel, send a
  webhook, append a sheet row), run as their owner with access re-checked each run, loop-protected and capped
  at 50 runs an hour, with a 30-day run log. Form rules of the form's owner/editors can use `{{answer_1}}`….
- **Webhooks** (`/settings/webhooks`): incoming secret URLs that append a sheet row or create a card from JSON,
  and outgoing HMAC-signed event subscriptions with retries and a delivery log.
- **Calendar feed**: a personal secret ICS URL with your cards' due dates (and optionally pinned boards).
- **GitHub/GitLab links on cards**: PR/MR state, CI and approvals read with your own token (each person sees
  only what their token fetched), plus a per-board forge webhook that moves cards when a PR/MR merges.
- **Databases** ("Cơ sở dữ liệu"): typed properties, relations and rollups, table/board/calendar/gallery
  views, a doc-like body per row, CSV import and CSV/XLSX export.
- **Sheet power features**: pivot tables, protected ranges (owner plus listed members), named ranges,
  FILTER/SORT/UNIQUE spilling arrays (also inside SUM, COUNT…), SUMIFS/COUNTIFS/AVERAGEIFS.
- **Doc suggestions**: suggestion mode for everyone who can view a doc (editors accept or reject), comment
  reactions everywhere, and a table-of-contents block. Public links show accepted text only.
- **Board presentation** with presenter follow, and "Gom nhóm bằng AI" for selected stickies.
- **Team templates**: save a page as a template for the team (page owner or admin) or a workspace, with
  `{{tên}}` placeholders filled when creating from it.
- **Semantic search and "Hỏi"**: an opt-in personal index built with your own AI key; answers cite pages
  (and doc blocks) you can view now.
- **Guest accounts**: invite an outside email to specific pages with an expiry; guests see only those pages.
- **Sign-in** with Google, Microsoft, GitHub, a generic OIDC provider or a passkey, all behind the email whitelist
  (optionally limited to email domains); per-user storage quotas, trash auto-purge and workspace retention.
- **Page tree** ("Cây trang"): give a page a parent, drag to move or reorder, and let a subpage inherit its
  parent's access; a move that would let more people in asks first.
- **Timeline** ("Dòng thời gian") on task boards and databases: start and end dates, dependencies, milestones,
  repeating cards and the critical path.
- **Workload** ("Khối lượng"): estimated hours of open cards per person and week, over the task boards the viewer can
  open, against each person's weekly hours.
- **Time log** ("Ghi giờ"): hours written down per card, by hand or with one running clock per person, with a week
  screen and CSV. Only the person and the present owner of the board see them; administrators do not.
- **Attachments** (25 MB each) with a PDF and image viewer where comments are pinned to a region.
- **Search in files and comments**: the text of PDF, Word, Markdown, CSV and text attachments and of comments, shown
  only to people who can open the page. PDF text needs Chrome on the server.
- **Ask for access, hand over, confirm reading**: a member asks the owner for a page they cannot open, an owner gives
  pages to another member, and a page can ask people to confirm that they have read it.
- **Review day and broken links**: a page can name a person in charge and a day to check it again; a screen lists
  links to pages that are gone.
- **Dashboards** ("Bảng điều khiển"): number, chart, table and text cards fed live by sheets and databases, each
  computed with the reader's own access.
- **Document blocks and find**: callouts, folding headings, coloured code, Mermaid diagrams and formulas; find and
  replace in documents and sheets with one undo.
- **Present a document** ("Trình chiếu"): slides made from the live document at its headings and dividers, with a
  presenter window, on public links and sites too, and printable one slide a page.
- **Private drafts** of documents, published back block by block with a choice where both sides changed.
- **Inbox**: snooze a notification, follow or mute a page, and see your open threads in "Góp ý của tôi".
- **Remind me** ("Nhắc tôi"): a private reminder about a page or a comment at a chosen time, with a note.
- **My work** ("Việc của tôi"): cards, document tasks, review and approval requests, pages to confirm, review days and
  reminders waiting for the reader, grouped by day; cards and tasks can be ticked and undone there.
- **Marked forms** ("Chấm điểm"): an answer key only editors can read, points and a pass mark, a limit on tries, long
  text marked by hand, and the score in the answer sheet.
- **Team calendar** ("Lịch"): month and week view of due dates, database dates, document tasks, review days and own
  reminders, over the pages the reader can open.
- **Team events** ("Sự kiện"): meetings and shared days on the calendar, repeating or not, with invitations, answers and
  reminders; for the team, a workspace or only the invited people. Also in the private calendar address.
- **Meeting times** ("Giờ rảnh"): offer 2 to 20 times, let people say yes, if needed or no, then turn one into a team
  event with one click; everyone sees marks for their own days away and other events, and nobody else's.
- **Daily reports** ("Báo cáo ngày"): the same few questions to chosen people on chosen weekdays, answered on one page that
  only they and the author see; no scores or rankings, a private document from a day or a week, answers kept for a year.
- **Time off** ("Ngày vắng"): whole or half days members are away, without any reason, and team holidays; shown to members
  on the calendar, taken off the weekly hours in the workload, and hinted at when someone gets a task or an invitation.
- **Goals** ("Mục tiêu"): goals of a quarter for the team or a workspace, with key results typed by hand or read from a
  sheet, a database or a task board with the access of the person who set them up, weekly check-ins and a daily chart.
- **Reading paths** ("Lộ trình đọc"): up to 50 pages in order, given to people or a group with a day if needed; ticked on
  the page itself or finished by passing its quiz. A path gives no access, and only its author and those in charge see progress.
- **Decisions** ("Quyết định"): a block in a document with a status, a day, who decided and a link to the decision that
  replaced it, and one searchable list over the documents the reader can open; public copies never name the person.
- **Team glossary** ("Từ điển"): terms of the team or a workspace, lightly underlined and explained in documents for
  members only, without ever being written into the text.
- **English and Vietnamese** interface, light and dark theme, both saved per member.
- **Public API** described in OpenAPI 3.1 (`/api/v1/openapi.json`, readable at `/docs/api`), with full, read-only and
  clipper-only keys.
- **Browser extension "Lưu vào Artifold"** (`extension/`): clip a page, a selection or a screenshot into a doc
  or board with an extension-only API key.
- **App quick actions**: approve/request changes and mark cards done from push notifications.
- **Native apps** for [iOS](https://github.com/tinhbv101/artifold-ios) and
  [Android](https://github.com/tinhbv101/artifold-android) on a JSON API with PKCE sign-in.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/page-view.png" alt="Viewing a page"></td>
    <td width="50%"><img src="docs/screenshots/pages-dark.png" alt="Dark theme"></td>
  </tr>
  <tr>
    <td align="center"><sub>Viewing a page, with versions, pin and share</sub></td>
    <td align="center"><sub>Dark theme</sub></td>
  </tr>
</table>

## How it works

```mermaid
flowchart LR
  B[Browser] -->|app.example.com| P[Reverse proxy<br/>TLS]
  C[Claude Code<br/>MCP] -->|app.example.com/mcp| P
  M[iOS / Android] -->|app.example.com/api/v1| P
  I[Sandboxed iframe] -->|content.example.com| P
  P --> A[artifold binary<br/>127.0.0.1:18640]
  A --> D[(SQLite + page files)]
```

- **Two origins, one binary.** The app origin serves the UI, sign-in, MCP and the API. The
  content origin serves uploaded pages through short-lived signed URLs. The binary routes by
  the `Host` header.
- **Uploaded pages are untrusted.** They run on the content origin inside a sandboxed iframe,
  so a page cannot read the app's cookies or call the API as the viewer.
- **No moving parts.** Server-rendered Go templates with htmx and Alpine (CSP build), Tailwind
  CSS, and SQLite (pure Go driver). The schema migrates itself on start.

## Quick start

Requirements: Go (see `go.mod`), a Google OAuth client, and the Tailwind CLI 4.3.5
(`brew install tailwindcss`) if you change templates.

```sh
git clone https://github.com/tinhbv101/artifold.git && cd artifold

export TP_APP_ORIGIN=http://localhost:18640
export TP_CONTENT_ORIGIN=http://127.0.0.1:18640
export TP_LISTEN_ADDR=127.0.0.1:18640
export TP_DATA_DIR=./data
export TP_ADMIN_EMAIL=you@example.com
export TP_GOOGLE_CLIENT_ID=... TP_GOOGLE_CLIENT_SECRET=...
export TP_SIGNING_KEY=$(openssl rand -hex 32)
go run ./cmd/teampages
```

Open `http://localhost:18640` and sign in as `TP_ADMIN_EMAIL`. The OAuth client must list
`http://localhost:18640/auth/callback` as a redirect URI.

<details>
<summary>Development notes</summary>

- The two origins can share one port in development because the app tells them apart by `Host`.
- Plain `http` is accepted only for `localhost` and `127.0.0.1`. The session cookie is
  `__Host-` prefixed and `Secure`; browsers accept it on `http://localhost` only.
- Rebuild CSS with `make css` after changing templates or `internal/web/tailwind.css`.
- Vendored front-end files in `internal/web/static/`: htmx 2.0.11 and @alpinejs/csp 3.17.6.
- Tests: `go test -race ./...`, `go vet ./...` and `node --test internal/runtimes/*.mjs`.
- Browser suite: `make e2e` (see below).
- Load test: `cmd/loadtest`, on a copy only (see [deploy](docs/deploy.md), "Load test").

</details>

### Browser suite

`make e2e` builds the server, starts it on a free port with a temporary data directory, and plays about 40 journeys
in headless Chrome: real clicks, keys and drags, checked against what is on the screen. It needs Go, Node 26 or
later and Chrome or Chromium, no npm packages, and takes about a minute.

- `make e2e ONLY="Sheet:"` plays the journeys whose name contains that text; separate several with `|`.
- An uncaught page error or a blocked content policy fails the journey. A failure leaves a screenshot per person, the
  console and the server log in `e2e/out/`.
- `E2E_CHROME` is the path of the browser, `E2E_CHROME_ARGS` adds flags, `E2E_PATIENCE` is how long a step may take in
  milliseconds (default 10000).
- Journeys are in `e2e/journeys/`. Each has its own people, signed in through sessions written before the server
  starts; there is no test sign-in in the product. The AI provider is a local fake (`e2e/ai.mjs`).
- Two things are not done the way a person does them: `<select>` and date fields are set directly, because their
  native pop-ups are outside the page.
- On GitHub the "Browser suite" workflow runs only when started by hand.

For a production setup (DNS, Google OAuth, systemd, Nginx Proxy Manager or Caddy, backups and
upgrades) follow **[docs/deploy.md](docs/deploy.md)**.

## Publish from Claude Code (MCP)

1. Sign in, open **Settings** and create a key in the **API keys** section. It is shown once.
2. Run the command shown with the key, or:

   ```sh
   claude mcp add --transport http pages https://app.example.com/mcp \
     --header "Authorization: Bearer <your-key>"
   ```

3. Ask Claude to "publish this as a page". New pages are private until you share them.

The server offers:

- Pages: `publish` (with an optional `template`), `templates`, `update`, `read`, `list` (`trash: true` for your trash), `rename`, `delete` (to the trash), `restore`, `versions`, `restore_version`, `pin`, `lock` (lock or unlock a page), `copy` (a private copy of a page you can open), `export`.
- Sharing (owner only): `sharing`, `share`, `team_access`, `public_link`.
- Comments and notifications: `comments`, `comment`, `delete_comment`, `notifications`, `mark_read`, `reminders`, `remind` (your user's own reminders), `my_work` (what waits for your user, by day).
- Glossary: `glossary`, `glossary_write`.
- Decisions: `decisions` (search them; write them with `doc_write`).
- Team events: `events`, `event_write`.
- Meeting times: `time_choices`, `time_choice_write`.
- Daily reports: `daily_reports`, `daily_report_write`.
- Time off and holidays: `time_off`, `time_off_write`.
- Time log and clock: `time_log`, `time_log_write`.
- Goals: `goals`, `goal_write`.
- Reading paths: `paths`, `path_write`.
- Live pages: `board_read`/`board_write` (including board comment threads), `sheet_read`/`sheet_write`, `design_read`/`design_write`, `live_history`/`live_restore`; Notion data: `set_data_sources`.

Creating a webhook, changing a webhook's address or key, and changing the calendar address need a signed-in session:
do them in **Settings**. An API key, MCP included, can only list, resume and delete them. A rule made with a
key keeps running after the key is revoked; delete it under **Automations**.

Notes for page authors:

- Pages run in a sandboxed iframe on another origin: **no `localStorage`, `sessionStorage` or
  cookies**. Scripts, forms, popups, modals and downloads work. Keep state in memory or in the URL.
- A link that leaves the page opens in a new tab: the server adds a small script after the HTML it shows in the frame.
- Web Workers loaded from a URL (`new Worker("w.js")`) do not work in the sandbox.
- `update` needs the new and changed files plus, in `keep`, the paths to carry over unchanged; files in neither are dropped and named in `removed`. `read` takes `paths` to read only some files.

Removing an email from the whitelist revokes its sessions, passkeys and API keys.
People see and end their own sessions at `/settings/devices`; ending sessions leaves API keys alone.

### Notion data

1. In Notion, create an **internal integration** and copy its token.
2. Share each database the page needs with that integration (**Connections** in the database menu).
3. In Artifold, open **Settings** and paste the token. It is stored encrypted and never shown again.
4. Attach sources to a page you own: **Data sources** on its view page, or ask Claude to call
   `set_data_sources`. Each source has a name such as `tasks`, a database link or id, and an
   optional list of properties.
5. Page code reads a source from `<base>/_data/<name>`:

   ```js
   const base = location.pathname.split("/").slice(0, 3).join("/");
   const { rows } = await fetch(`${base}/_data/tasks`).then((r) => r.json());
   ```

The response is
`{"source", "fetched_at", "truncated", "rows": [{"id", "url", "created_time", "last_edited_time", "props"}]}`,
with each property flattened to a plain value in `props`. Results are cached for 60 seconds and
capped at 2,000 rows (`truncated: true`). Public links get no data.

### Runtimes

Shared CSS/JS served at `<base>/_rt/<name>`, so pages stay small. Paths below are from a root
file; nested files use `${base}/_rt/` (`base` as in Notion data).

- **Docs**: `<link rel="stylesheet" href="_rt/docs@1.css">` and
  `<script src="_rt/docs@1.js" defer></script>`. Put the content in `<article>` (the reading
  width applies only there). Adds heading anchors, fills an empty
  `<nav data-toc></nav>` with a table of contents, and styles callouts
  `<aside class="note|tip|warn">`.
- **Slides**: `<link rel="stylesheet" href="_rt/slides@1.css">` and
  `<script src="_rt/slides@1.js" defer></script>`. One `<section>` per 1920×1080 slide inside
  `<main class="deck">`, scaled to fit; `<aside class="notes">` is hidden. Keys ←/→, F for
  fullscreen, `#n` links to slide n.
- **Dashboards**: `<script src="_rt/d3@7.js"></script>` (optional, for charts),
  `<link rel="stylesheet" href="_rt/dash@1.css">`, then set `window.DASH_SOURCES` before
  `<script src="_rt/dash@1.js"></script>`. It provides the claude.ai dashboard API `dash`
  (`dash.data`, `dash.loader`, `dash.calc`, `dash.draw`, `dash.params`, ...). Each source is
  `{rows: [...]}` (inline), `{csv: "file.csv"}` (a file in the page), `{notion: true}` (reads
  `<base>/_data/<name>`, so the key must equal the attached source name: lowercase `a-z0-9`,
  `_` or `-`, up to 40 characters, starting with a letter or digit; see Notion data) or
  `{empty: true}`. Wrap the content in `<div id="dash-root">`; `dash.draw("name", fn)` renders
  into each `<div data-draw="name">`, and `dash.data(id)` returns
  `{status, data, columns, message}`.
- **Whiteboard**: `<link rel="stylesheet" href="_rt/whiteboard@1.css">`, `<div id="board"></div>`
  and `<script src="_rt/whiteboard@1.js" defer></script>`. A page whose root `index.html` loads this
  script is a live board (marked "Bảng trắng" in the page list): everyone with access sees changes
  as they happen, and editors can draw, on phones too. The view page shows who has it open.
  - The board lives in the database, not in files, and page version restores never touch it.
    Claude reads it with `board_read {id}` (view access; returns `seq`, `meta`, `elements` and
    `editors_online`) and changes it with `board_write {id, ops, if_seq?}` (edit access). Read
    first on a board others edit and write only what changes.
  - A root `board.json` (`{meta, elements: {id: {...}}}`) seeds an empty board once, on first open
    or first `board_read`; after that it is ignored. This is also how to bring over a claude.ai
    board.
  - Limits: 2,000 elements and 4 MB per board, 200 KB per element, 100 ops per write, 20 writes
    per second per user per board. Element ids use `A-Z a-z 0-9 _ . ~ : @ + -`, up to 40 characters.
  - Public links get a read-only board, with every name shown as "Thành viên".
  - Behind a proxy, the live stream (server-sent events under `/t/*/_live/*` on the content
    origin) must not be buffered or compressed. With Caddy, set `flush_interval -1` on the
    content site's `reverse_proxy` and skip `encode` for `/t/*/_live/*`, as in
    [`deploy/Caddyfile`](deploy/Caddyfile).
- **Sheets**: `<link rel="stylesheet" href="_rt/sheet@1.css">`, `<div id="sheet"></div>`,
  `<script src="_rt/live@1.js" defer></script>`, `<script src="_rt/sheet-engine@1.js" defer></script>`,
  `<script src="_rt/sheet-edit@1.js" defer></script>`, `<script src="_rt/sheet-extras@1.js" defer></script>` and
  `<script src="_rt/sheet@1.js" defer></script>`, in that order (a page without `sheet-extras@1.js` loads it itself).
  A page whose root `index.html` loads `sheet@1.js` is a live spreadsheet (marked "Bảng tính"):
  editors change cells together, viewers and public links see it live, read-only.
  - Like a board, the sheet lives in the database. Claude reads it with
    `sheet_read {id, tab?, range?}` (cells with `input` in A1 form and `value` computed by the
    server) and changes it with `sheet_write {id, ops, if_seq?}` using A1 ops such as
    `{set:"B2", input:"=SUM(B3:B9)"}`, `{clear:"A1:C9"}`, `{format:"C2:C9", fmt:{k:"cur", cur:"VND"}}`,
    `{insert_rows:{at:5, count:2}}` or `{add_tab:"Chi phí"}`.
  - A root `sheet.json` (the same op list, or `{tabs:{name:[[row…]…]}}`) seeds an empty sheet once.
  - Formulas: about 40 Excel functions (SUM, IF, VLOOKUP, XLOOKUP, TEXT, DATE, …); `;` is accepted
    as the argument separator. Dates are Excel serial numbers.
  - Signed-in members with view access download it as `.xlsx` ("Tải .xlsx" on the view page,
    `GET /a/<id>/export.xlsx`): formulas with cached values (Excel recalculates on open), number
    formats, column widths, bold/italic/colours, one worksheet per tab.
  - Limits: 10,000 records and 8 MB per sheet, 20 tabs, 200 columns per tab, 10,000 characters
    per cell, 2,000 record ops per `sheet_write`.
- **Design**: `<link rel="stylesheet" href="_rt/design@1.css">`, `<div id="design"></div>`,
  `<script src="_rt/live@1.js" defer></script>`, `<script src="_rt/design-edit@1.js" defer></script>`,
  `<script src="_rt/design-comments@1.js" defer></script>`, `<script src="_rt/design-text@1.js" defer></script>` and
  `<script src="_rt/design@1.js" defer></script>`, in that order. Without `design-edit@1.js` the canvas is view-only;
  without `design-comments@1.js` it shows no comments; without `design-text@1.js` text cannot be edited in place.
  A page whose root `index.html` loads `design@1.js` is a live design canvas (marked "Thiết kế"): artboards
  (`web` 1440×900, `mobile` 390×844, `slide` 1920×1080, `doc` 1200 wide, `other`), each one complete HTML
  document shown in a sandboxed frame, with comment threads pinned on them. See
  [`docs/examples/runtime-design`](docs/examples/runtime-design).
  - Like a board, the design lives in the database. Claude reads it with `design_read {id, artboard?}`
    (artboards with an outline of headings, buttons and links, comment threads (open first, then resolved),
    `seq`; with `artboard` also its full `html` and `html_seq`) and changes it with
    `design_write {id, ops, if_seq?}` using ops such as `{add:{name, kind, html}}`,
    `{update:{artboard, html, html_seq}}`, `{comment:{artboard, x, y, text}}`, `{reply:{thread, text}}`,
    `{resolve:thread}` or `{order:[…]}`.
  - Prototype links inside an artboard: `<a href="#artboard:Name">` or `data-goto="Name"`; `start:1` marks
    where the prototype starts. `slide` artboards present in order as a deck.
  - A root `design.json` (`{artboards:[{name, kind?, w?, h?, x?, y?, html, start?}]}`) seeds an empty design once.
  - Editors on a desktop edit text in place: "Sửa chữ" (or T) in the focus view, then click a text element
    (one holding only text and `<br>`). Enter saves, Shift+Enter adds a line break, Esc cancels. A write is
    refused when the artboard changed since; the person's text is then shown to copy.
  - Limits: 1,000 records and 8 MB per design, 700 KB of HTML per artboard, 4,000 characters per comment,
    50 ops per `design_write`.

A minimal deck:

```html
<!DOCTYPE html>
<html><head><meta charset="utf-8"><title>Demo</title>
<link rel="stylesheet" href="_rt/slides@1.css">
<script src="_rt/slides@1.js" defer></script>
</head><body><main class="deck">
<section><h1>Quarterly plan</h1><aside class="notes">Intro, one minute.</aside></section>
<section><h2>Goals</h2><ul><li>Ship the beta</li><li>Halve support tickets</li></ul></section>
</main></body></html>
```

## JSON API

The mobile apps use `/api/v1` on the app origin. The full contract is in the
[mobile design](docs/superpowers/specs/2026-12-07-mobile-apps-design.md).

- **Sign-in**: the app opens `/auth/mobile/start?code_challenge=<S256>` in the system browser.
  Without `provider`, and when there is more than one provider or someone here has a passkey, a page
  lets the person choose; `provider=google` goes
  straight to Google. After sign-in the server redirects to `artifold://auth?code=…`. The code is single use,
  valid for 60 s and bound to the challenge. The app posts `{code, code_verifier}` to
  `POST /api/v1/auth/token` and gets `{token, user}`.
- **Auth**: every other call sends `Authorization: Bearer <token>`. The token is a normal session,
  with the same lifetime, logout (`DELETE /api/v1/auth/session`) and whitelist revocation as the
  web. Cookies and MCP API keys are not accepted.
- **Errors** are `{"error": "…"}` with the same status codes as the web. A version conflict (409)
  also carries `current_version`.
- **Roles** are `owner`, `editor` and `viewer`. Team access is `none`, `viewer` or `editor`.
- **Sheets**: a sheet page's JSON has `export_url` (otherwise `null`), which returns the `.xlsx`
  with the same Bearer token.
- Nothing extra is needed on the proxy or in Google: `/auth/mobile/start` reuses `/auth/callback`.
- **Templates and history**: `GET /api/v1/templates`; `GET /api/v1/pages/{id}/history` and
  `POST /api/v1/pages/{id}/history/{sid}/restore` for live pages.
- **Organize**: `GET /api/v1/pages` takes `tab=all`, `kind`, `owner`, `tag`, `folder`, `updated_from`,
  `updated_to`; `GET /api/v1/pages/recent`, `/tags`, `/owners`, `/folders`, `/views` and the matching writes.
- **Public link options**: `GET` and `PATCH /api/v1/pages/{id}/public-link` with `{expires: "YYYY-MM-DD" | "",
  opens_at: RFC 3339 | "", password, clear_password, guest_comments}`; omitted fields keep their value, also across off and on.
- **Notifications**: `POST /api/v1/notifications/read` takes `{"ids": [...]}`, `{"all": true}` or
  `{"page_id": "…"}`; the apps send `page_id` once a page has loaded.

## Related repositories

| Repo | What |
|---|---|
| [artifold](https://github.com/tinhbv101/artifold) | Go server and web app (this repo) |
| [artifold-ios](https://github.com/tinhbv101/artifold-ios) | SwiftUI app for iPhone |
| [artifold-android](https://github.com/tinhbv101/artifold-android) | Kotlin and Jetpack Compose app |

## License

[MIT](LICENSE)
