# Notifications, mentions and push Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Tell people when someone mentions them, replies in their design thread, comments on their page or shares a page with them: an "Hoạt động" list on web and both apps, plus push on Android (FCM) and iOS (APNs).

**Architecture:** A new `internal/notify` package owns the `notifications` table, mention parsing and the event rules; `pages.Service` and the live server call it through callbacks the same way thumbnails and search are wired in `cmd/teampages/main.go`. A new `internal/push` package owns `push_devices`, the FCM and APNs senders and a small worker fed by `notify`. Web, API and apps read the list and register devices.

**Tech Stack:** Go standard library only on the server (crypto/rsa, crypto/ecdsa, net/http with HTTP/2 for APNs); SQLite migration 7; htmx/Alpine-CSP web; design runtime JS; Android Firebase Messaging; iOS UserNotifications.

**Spec:** `docs/superpowers/specs/2026-12-11-notifications-design.md`

## Global Constraints

- No new Go dependency. Android adds only `com.google.firebase:firebase-messaging` (+ the google-services Gradle plugin); iOS adds none.
- `google-services.json`, the FCM service-account JSON and the APNs `.p8` never enter any repo; `google-services.json` is git-ignored and the Android build must still succeed without it (push off).
- No real domains, IPs or emails in code, tests, docs or fixtures (use `example.com`, `198.51.100.x`).
- Push payloads carry only: actor name, action, page title, `page_id`, `ref`. Never comment text.
- Never notify the actor; never notify someone who cannot view the page (checked at insert and again at list time).
- Kinds and precedence for one event: `mention` > `reply` > `comment`; `share` stands alone. At most one row per recipient per event.
- Retention: delete rows older than 90 days, keep at most 500 rows per user; runs daily.
- Mention token: `@localpart` or `@full@email`, matched case-insensitively against people who can view the page; an ambiguous `@localpart` notifies no one.
- Push collapse key per page: APNs `apns-collapse-id` = page id, FCM `android.notification.tag` = page id. No rate limit.
- Device platforms: `fcm`, `apns`, `apns_sandbox`; an invalid-token response deletes only that row.
- Env: `TP_FCM_CREDENTIALS`, `TP_APNS_KEY`, `TP_APNS_KEY_ID`, `TP_APNS_TEAM_ID`, `TP_APNS_TOPIC`. A provider missing any of its vars is off; in-app notifications work regardless.
- Deep link: `/a/{id}#thread=<thread id>` opens that design thread; page comments open the comment panel (`#comments`).
- User-facing copy in Vietnamese; code comments in English, one line.

## Review Focus

1. A viewer loses access (share removed, team access off, page trashed) after a notification was made: the list must drop it and tapping must not reveal the title. Test in Task 1 (`TestListHidesPagesNoLongerViewable`).
2. A design comment edited, resolved or soft-deleted (`gone`) must not notify again; only creation does. Test in Task 2 (`TestDesignEditDoesNotNotify`).
3. Self-mention, mentioning someone without access, and `@an` matching two viewers: no rows. Test in Task 1 (`TestMentionsEdgeCases`).
4. Push provider down or slow must never block or fail the comment/share request. Test in Task 5 (`TestSendDoesNotBlockEmit`).
5. Switching server or signing out on a device leaves no live token on the old server (best effort; failure is logged, not shown). Tests in Tasks 6 and 7.

---

### Task 1: Notification store and mentions

**Files:**
- Create: `internal/db/migrate_7.sql`; Modify: `internal/db/db.go` (embed, append, `schemaVersion` 7)
- Create: `internal/notify/store.go`, `internal/notify/mentions.go`, `internal/notify/store_test.go`, `internal/notify/mentions_test.go`
- Modify: `internal/pages/service.go` (add `Viewers`), `internal/pages/service_test.go`

**Interfaces:**
- Produces:
  - Tables: `notifications(id INTEGER PK, user_id INT NOT NULL REFERENCES users(id) ON DELETE CASCADE, kind TEXT NOT NULL CHECK(kind IN ('mention','reply','comment','share')), page_id TEXT NOT NULL REFERENCES pages(id) ON DELETE CASCADE, actor_id INT NOT NULL REFERENCES users(id), ref TEXT NOT NULL DEFAULT '', created_at INT NOT NULL, read_at INT)`, index `(user_id, id)`; `push_devices(id INTEGER PK, user_id INT NOT NULL REFERENCES users(id) ON DELETE CASCADE, platform TEXT NOT NULL CHECK(platform IN ('fcm','apns','apns_sandbox')), token TEXT NOT NULL, created_at INT NOT NULL, last_seen_at INT NOT NULL, UNIQUE(platform, token))`.
  - `pages.(*Service).Viewers(ctx, pageID string) ([]auth.User, error)` — owner, users whose email is in `page_shares`, and every whitelisted user when `team_access` is set; excludes de-whitelisted users and returns none for a trashed page.
  - `notify.Mentions(text string, viewers []auth.User) []int64` — user ids, deduped, in order of first mention.
  - `notify.Store` with `NewStore(db *sql.DB, now func() time.Time) *Store`, `Insert(ctx, n []Note) ([]Note, error)` (assigns IDs), `List(ctx, userID int64, beforeID int64, limit int) ([]Note, error)` newest first, `MarkRead(ctx, userID int64, ids []int64) error` (nil ids = all), `Unread(ctx, userID int64) (int, error)`, `Purge(ctx) error`.
  - `type Note struct { ID, UserID, ActorID int64; Kind, PageID, Ref string; CreatedAt time.Time; Read bool }`.

- [ ] **Step 1: Write failing tests**
  - `TestMentionsEdgeCases`: viewers `tinh@example.com`, `an@example.com`, `an@example.org`, `bo@example.com`; `Mentions("@tinh và @Bo, @an, @an@example.org, email a@tinh", viewers)` == ids of tinh, bo, an@example.org (ambiguous `@an` dropped; `a@tinh` is not a mention because `@` is preceded by a word char); `Mentions("@nobody", viewers)` empty.
  - `TestViewers`: owner + one share + a de-whitelisted share → owner and the whitelisted share only; with team access set, every whitelisted user; trashed page → empty.
  - `TestStoreListReadPurge`: insert 3 notes for user 1, 1 for user 2; `List(1, 0, 10)` newest first, `Unread(1)==3`; `MarkRead(1, [id])` → 2; `MarkRead(1, nil)` → 0 and does not touch user 2; with `now` moved 91 days ahead `Purge` deletes them; 502 notes for one user → `Purge` keeps the newest 500.
- [ ] **Step 2:** `go test ./internal/notify ./internal/pages ./internal/db` — FAIL (undefined).
- [ ] **Step 3:** Implement. Mention regex: `(?:^|[^\pL\pN_])@([A-Za-z0-9._-]+(?:@[A-Za-z0-9.-]+\.[A-Za-z]{2,})?)`; strip trailing `.` from a token. A token containing `@` matches the full email; otherwise it matches a local part held by exactly one viewer.
- [ ] **Step 4:** `go vet ./... && go test ./internal/notify ./internal/pages ./internal/db` — PASS.

### Task 2: Events from comments, design threads and shares

**Files:**
- Create: `internal/notify/service.go`, `internal/notify/service_test.go`
- Modify: `internal/pages/comments.go`, `internal/pages/shares.go`, `internal/pages/service.go` (callbacks), `internal/live/ops.go` (`Result.Created`), `internal/live/store.go`, `internal/live/http.go` + `internal/live/text.go` (OnCommit signature), `cmd/teampages/main.go`, affected tests.

**Interfaces:**
- Consumes: Task 1.
- Produces:
  - `pages.(*Service).OnComment(fn func(pageID string, actor auth.User, c Comment))`, `pages.(*Service).OnShare(fn func(pageID string, actor auth.User, email string))` — `OnShare` fires only when the email had no row before (new access, not a role change).
  - `live.Result.Created []Record` — records that did not exist (or were deleted) before this batch, from `row.origLive == false && row.live`.
  - `live.(*Server).OnCommit(fn func(pageID, kind string, a Author, res Result))` — replaces `func(pageID string)`; existing search/thumb callers updated.
  - `notify.Service`: `New(store *Store, pages Pages, users Users) *Service`; `PageComment(ctx, pageID string, actor auth.User, commentID int64, body string)`; `DesignComments(ctx, pageID string, a live.Author, created []live.Record)`; `Share(ctx, pageID string, actor auth.User, email string)`; `OnNew(fn func([]Note))` for the push worker. `Pages` is an interface with `Viewers`, `Access` and owner lookup; `Users` resolves email → user.
  - Refs: page comment `c<commentID>`; design `t<thread id>` where thread id is the comment's `parent` or its own id.

- [ ] **Step 1: Write failing tests** (`internal/notify/service_test.go`, fake Pages/Users):
  - `TestPageCommentKinds`: owner O, viewers A, B; A writes "xem giúp @b" → B gets `mention`, O gets `comment`, A gets nothing; O writes "ok" → nobody.
  - `TestDesignThreadReplies`: thread by A, reply by B, then reply by C mentioning A → A gets `mention` (not `reply`), B gets `reply`, owner O gets `comment`; ref `t<thread>`.
  - `TestDesignEditDoesNotNotify`: `DesignComments` with an empty `created` slice → no rows; and in `internal/live` a test that a `patch` to `resolved` and a `gone` soft delete do not appear in `Result.Created` while a new comment does.
  - `TestShareNotifiesNewOnly`: new share to an existing user → `share`; role change → nothing; share to an email with no user row → nothing.
  - `TestSystemAuthorIgnored`: author id 0 → nothing.
- [ ] **Step 2:** run, FAIL.
- [ ] **Step 3:** Implement; wire in `main.go`: `ps.OnComment`, `ps.OnShare`, and in the live `OnCommit` callback call `notify.DesignComments` when `kind == "design"` and any `res.Created` is in coll `comments`. Notify errors are logged, never returned to the writer. Run `Purge` daily on the existing maintenance ticker (or a new 24 h ticker if none).
- [ ] **Step 4:** `go vet ./... && go test ./...` — PASS.

### Task 3: API and web activity

**Files:**
- Create: `internal/api/notifications.go`, `internal/api/notifications_test.go`, `internal/web/notifications.go`, `internal/web/templates/activity.html`, `internal/web/notifications_test.go`
- Modify: `internal/api/api.go`, `internal/api/account.go` (`me`), `internal/web/server.go`, `internal/web/templates/layout.html`, `internal/web/pages.go` (viewData), `internal/web/static/app.js` (only if the bell needs it), `internal/web/tailwind.css` if classes are new.

**Interfaces:**
- Consumes: Tasks 1–2.
- Produces:
  - `GET /api/v1/notifications?before=<id>&limit=<1..100, default 50>` → `{"items":[{"id","kind","page_id","page_title","actor_name","ref","created_at","read"}],"unread":N}`; items whose page the user can no longer view are omitted.
  - `POST /api/v1/notifications/read` body `{"ids":[...]}` or `{"all":true}` → `{"unread":N}`.
  - `GET /api/v1/pages` (list) gains top-level `"unread": N` so apps refresh the badge with the list.
  - `GET /api/v1/me` gains `"unread": N` and `"push": ["fcm"?, "apns"?]` (providers configured; empty array when none).
  - `GET /api/v1/pages/{id}/people` and `GET /a/{id}/people` → `{"people":[{"name","email","token"}]}` where `token` is the unique mention form; view access required.
  - Web: bell in the header (before the theme toggle) linking to `/activity`, showing the unread count badge when >0; `GET /activity` lists items (Vietnamese copy: "<Tên> nhắc bạn trong …", "… trả lời bình luận trong …", "… bình luận trong …", "… chia sẻ … với bạn"), each a link to `/a/{id}#thread=<t…>` or `/a/{id}#comments` or `/a/{id}`; opening `/activity` marks the shown items read; "Đánh dấu đã đọc tất cả" button posts to `POST /activity/read`.

- [ ] **Step 1: Write failing tests**
  - `TestNotificationsAPI`: list paging with `before`, `read` with ids and with all, `unread` in `/me`, `push` is `[]` with no config.
  - `TestListHidesPagesNoLongerViewable`: notification for page P, then the share is removed → item gone from the API list and `/activity`, and `unread` excludes it.
  - `TestPeopleEndpoint`: two `an@` viewers → tokens `@an@example.com`, `@an@example.org`; unique one → `@bo`; non-viewer gets 404.
  - `TestActivityPageMarksRead` (web): GET `/activity` renders the item and its link, unread becomes 0; header shows the badge before and not after.
- [ ] **Step 2:** run, FAIL.
- [ ] **Step 3:** Implement following the existing `j(...)`/`read(...)`/`write(...)` wrappers and CSRF pattern. Unread count for the header comes from the same store call in the layout data builder.
- [ ] **Step 4:** `go vet ./... && go test ./...` — PASS.

### Task 4: Mention picker and deep links in the browser

**Files:**
- Modify: `internal/web/templates/view.html` (comment box), `internal/web/static/app.js`, `internal/runtimes/files/design-comments@1.js`, `internal/runtimes/files/design@1.js` (fragment), `internal/runtimes/files/design@1.css`, `internal/runtimes/design_test.mjs`, `internal/runtimes/testdata/fakedom.mjs` if needed.

**Interfaces:**
- Consumes: `GET /a/{id}/people` (web) and, inside the design runtime, a parent→frame message `{k:'people', list:[{name,email,token}]}` the view page sends after the existing `export-ready` handshake (the runtime has no session cookie).
- Produces:
  - Typing `@` + letters in the page comment box or a design comment/reply box opens a list filtered by name or email (max 6); Enter/click inserts `token` + space; Esc closes; arrow keys move; works with the keyboard and has `role="listbox"`/`aria-activedescendant`.
  - Rendered comment text wraps resolved mention tokens (those in the people list) in `<span class="mention">`; text stays escaped.
  - Design runtime: on load and on `hashchange`, `#thread=<id>` selects that thread, opens its artboard full-size and scrolls the pin into view; unknown id does nothing. View page: `#comments` opens the comment panel.

- [ ] **Step 1: Write failing tests** in `design_test.mjs`: picker filters "ti" to Tính, Enter inserts `@tinh `; ambiguous person inserts the full-email token; `#thread=c1` opens c1's artboard and thread; unknown `#thread=zz` leaves the canvas unchanged; mention span is escaped (`@<b>` stays text).
- [ ] **Step 2:** `node --test internal/runtimes/*.mjs` — FAIL.
- [ ] **Step 3:** Implement; reuse the existing comment box and parent-message channel (`e.source` check as in `app.js`).
- [ ] **Step 4:** node tests PASS; `go test ./internal/web ./internal/runtimes` PASS; check the page in the built-in browser on a local server: type `@` in both boxes, open `/a/{id}#thread=…`.

### Task 5: Push on the server

**Files:**
- Create: `internal/push/devices.go`, `internal/push/fcm.go`, `internal/push/apns.go`, `internal/push/worker.go`, `internal/push/*_test.go`
- Modify: `internal/config/config.go`, `internal/api/api.go` (+ `internal/api/push.go`, test), `cmd/teampages/main.go`, `docs/deploy.md` (new env vars, how to create the keys, where the files live with mode 0600 owned by the service user).

**Interfaces:**
- Consumes: `notify.Service.OnNew`, `push_devices` table from Task 1.
- Produces:
  - `POST /api/v1/push/devices {platform, token}` (upsert, bump `last_seen_at`, re-own to the caller if the token was another user's); `DELETE /api/v1/push/devices {platform, token}`; platform must be one of the three and enabled, token 1–4096 chars.
  - `push.Sender` interface `Send(ctx, d Device, m Message) error` with `ErrInvalidToken`; `Message{Title, Body, PageID, Ref, Collapse string}`.
  - FCM: OAuth2 JWT-bearer (RS256, scope `https://www.googleapis.com/auth/firebase.messaging`) against `token_uri` from the credentials file, cached until 5 min before expiry; `POST https://fcm.googleapis.com/v1/projects/{project_id}/messages:send` with `notification{title,body}`, `data{page_id,ref}`, `android.notification.tag`. 404 UNREGISTERED / 400 INVALID_ARGUMENT on token → `ErrInvalidToken`.
  - APNs: ES256 provider token (kid, iss=team, iat) reused for 50 min; `https://api.push.apple.com` for `apns`, `https://api.sandbox.push.apple.com` for `apns_sandbox`; headers `apns-topic`, `apns-push-type: alert`, `apns-collapse-id`; body `{"aps":{"alert":{"title","body"},"sound":"default","badge":<unread>},"page_id","ref"}`. 410 or 400 BadDeviceToken/Unregistered → `ErrInvalidToken`.
  - Worker: buffered channel (256); `OnNew` enqueues without blocking (drops and logs when full); 2 goroutines; per message 10 s timeout, one retry after 2 s on 5xx/timeout; title = page title, body = Vietnamese action line ("<Tên> nhắc bạn", "… trả lời bình luận của bạn", "… bình luận", "… chia sẻ trang với bạn").
  - Hosts are configurable only in tests (unexported fields), so tests use `httptest.NewTLSServer`.

- [ ] **Step 1: Write failing tests**: FCM token exchange + send with a generated RSA key against a fake server (assert JWT claims, bearer header, body has no comment text, tag = page id); APNs send with a generated P-256 key over an HTTP/2 TLS test server (assert path `/3/device/<token>`, headers, collapse id, sandbox vs prod host chosen by platform); invalid-token responses delete the device row; `TestSendDoesNotBlockEmit` (sender blocks forever → `notify` insert path returns immediately); device API validation (unknown platform 400, disabled provider 400, re-own on another user's token); config with a missing APNs var leaves APNs off and `me.push` lists only enabled ones.
- [ ] **Step 2:** run, FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go vet ./... && go test ./...` PASS.

### Task 6: Android

**Files (repo `artifold-android`):**
- Modify: `build.gradle.kts`, `app/build.gradle.kts` (Firebase Messaging; apply the google-services plugin only when `app/google-services.json` exists), `.gitignore` (`app/google-services.json`), `AndroidManifest.xml` (service, `POST_NOTIFICATIONS`), `core/ApiClient.kt`, `core/Models.kt`, `AppModel.kt`, `ui/PagesScreen.kt`, `ui/Root.kt`, `ui/PageScreen.kt` (open with fragment), DevHooks/mock server.
- Create: `push/ArtifoldMessagingService.kt`, `ui/ActivityScreen.kt`, tests under `app/src/test`.

**Interfaces:**
- Consumes: Task 3 and Task 5 endpoints, `me.push`, the list's `unread`.
- Produces: bell with unread badge on the pages list → "Hoạt động" screen (list, tap opens the page with its fragment, "Đánh dấu đã đọc tất cả"); after sign-in, when `me.push` contains `fcm` and Firebase is configured, request `POST_NOTIFICATIONS` (API 33+) once and register the FCM token (also on `onNewToken`); notification tap opens the page; sign-out and "Change server" call `DELETE /api/v1/push/devices` first (best effort, 5 s timeout) and delete the local FCM token.

- [ ] **Step 1: Write failing tests**: notifications JSON parsing; Vietnamese line per kind; deep-link builder (`t…` → `#thread=…`, `c…` → `#comments`); `PushRegistrar` skips when `me.push` lacks `fcm`, registers once per token, unregisters on sign-out and server change (mock API).
- [ ] **Step 2:** `./gradlew testDebugUnitTest` FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** unit tests PASS; `./gradlew assembleDebug` succeeds both with and without `app/google-services.json`; on the emulator against a local server with the mock data, the Activity screen lists items and tapping opens the page.

### Task 7: iOS

**Files (repo `artifold-ios`):**
- Modify: `project.yml` (Push Notifications capability: `aps-environment` entitlement `development` for Debug, `production` for Release), `Artifold/Core/APIClient.swift`, `Artifold/Core/Models.swift`, app entry (UIApplicationDelegateAdaptor for token callbacks), `Artifold/UI/PagesView.swift`, `Artifold/UI/PageView.swift` (fragment), `MockServer.swift`.
- Create: `Artifold/Core/PushRegistrar.swift`, `Artifold/UI/ActivityView.swift`, tests.

**Interfaces:**
- Consumes: Task 3 and Task 5 endpoints.
- Produces: same screens and behaviour as Android; platform `apns_sandbox` in Debug builds and `apns` in Release (compile-time flag); permission prompt after sign-in only when `me.push` contains `apns`; notification tap opens the page; unregister on sign-out and server change.

- [ ] **Step 1: Write failing tests**: parsing, copy per kind, deep link, registrar platform choice by build config, skip when off, unregister paths (mock API).
- [ ] **Step 2:** `xcodebuild test` FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** tests PASS; Debug build runs in the simulator against a local server, Activity screen lists items and tapping opens the page.

### Task 8: Deploy and keys (ask the user first)

- [ ] Deploy the server (backup DB, keep the previous binary). In-app notifications work immediately; push stays off until keys exist.
- [ ] Hand the user a step-by-step: create the Firebase project and Android app `app.artifold`, download `google-services.json` (local only) and a service-account key; create an APNs auth key in the Apple Developer account; copy the two key files to the VPS with mode 0600; add the five env vars; restart. Then verify `me.push`, register a device, comment with a mention from another account, and see the push on a real phone.
