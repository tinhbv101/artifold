# Notifications, mentions and push

## Why

Today a comment, a reply or a new share is only seen by someone who happens to open the page. The team wants to know when someone needs them. User chose the full version: in-app activity plus push on Android (FCM) and iOS (APNs). The user will create a Firebase project and an APNs key when the push step comes.

## Goals, non-goals, anti-goals

- Goals:
  - A notification is created when someone (a) mentions you with `@` in a comment, (b) replies to a comment thread you wrote or replied in, (c) comments on a page you own, (d) shares a page with you.
  - Web and both apps show an "Hoạt động" list with an unread count; tapping an item opens the page (and, on design pages, the artboard of the comment).
  - Push to every device you are signed in on (Android FCM, iOS APNs) for the same events. iOS push requires a paid Apple Developer Program team; a free personal team cannot enable the Push Notifications capability. The owner confirmed a paid team (2026-12-11).
- Non-goals: email notifications, per-event settings or muting (v1 has one switch: the OS notification permission), digests, live-updating the list (it refreshes on open and on the existing page refresh), notifications for whiteboard/sheet edits, notifications for page versions.
- Anti-goals:
  - Never notify someone about a page they cannot view (checked when the notification is created and again when it is listed).
  - Push payloads never carry comment text or page content: only "<Người gửi> nhắc bạn / trả lời / bình luận / chia sẻ" and the page title, so nothing sensitive sits on lock screens or in Google/Apple logs beyond the title.
  - Never notify the actor about their own action.
  - Push credentials (FCM service-account key, APNs .p8 key) live only in the server env file, never in a repo.

## Approaches considered

1. **Events written by the server where the action happens, push sent directly to FCM/APNs (chosen).** One `notifications` table; the comment, reply and share code paths insert rows; a small worker sends push. FCM HTTP v1 and APNs HTTP/2 both need only a signed JWT (RSA for FCM's OAuth token, ES256 for APNs), which the standard library can sign, so the server takes no new Go dependency.
2. **A push relay service (OneSignal, Expo push).** Less server code, but a third party sees every device token and title, adds an account, and still needs FCM/APNs keys behind it.
3. **Polling only, no push.** Smallest, but the user explicitly chose push.

## Design

### Mentions

- Syntax: `@` + the email's local part (the text before `@` in the person's email), case-insensitive, letters/digits/`.`/`_`/`-`. Vietnamese display names have spaces, so they cannot be typed unambiguously after `@`.
- Resolved on the server against users who can view the page at that moment; a token that matches nobody, or someone without access, stays plain text and notifies no one.
- Web comment box and design comment box: typing `@` opens a small picker of people who can view the page (name + email), inserting `@localpart`. Apps show the text as typed (no picker in v1; non-goal for apps).
- Rendered comments highlight resolved mentions (web, design runtime).

### Data

- `notifications(id, user_id, kind, page_id, actor_id, ref, created_at, read_at)`; `kind` ∈ `mention|reply|comment|share`; `ref` = comment id (page comment) or design thread id + artboard id, empty for share. Index `(user_id, id)`. Rows older than 90 days are deleted daily; at most 500 rows kept per user.
- `push_devices(id, user_id, platform, token, created_at, last_seen_at)`; `platform` ∈ `fcm|apns`; unique `(platform, token)`; a token that FCM/APNs reports as invalid is deleted.
- One event produces at most one notification per recipient (mention beats reply beats comment).

### Where events come from

- Page comments: `pages.Service.AddComment` (mentions; `comment` to the owner).
- Design comments: after a design `comments` record is created (thread or reply) through the live store, using the stamped author (`uid`) — mentions, `reply` to earlier participants of that thread, `comment` to the page owner. Edits and resolves do not notify. Hook point is the builder's call (a per-kind post-commit callback with the created records is the expected shape).
- Shares: `pages.Service.SetShare` when a new email gets access and a user with that email exists (pending emails get nothing; they see the page when they sign in).

### Delivery

- In-app: `GET /api/v1/notifications` (newest first, cursor), `POST /api/v1/notifications/read` (ids or `all`), unread count in the existing page-list response and on the web header. Web: a bell in the header with the count, a `/activity` page.
- Push: a worker sends each new notification to the recipient's devices, rate-limited to one push per recipient per page per minute (bursts collapse). Retries once on 5xx/timeouts; invalid tokens are dropped. The push carries `page_id` (and `ref`) as data so the app opens the page.
- Devices register with `POST /api/v1/push/devices {platform, token}` after sign-in and unregister on sign-out (`DELETE`).

### Apps

- Android: Firebase Messaging (new dependency, unavoidable for FCM) and `google-services.json` supplied by the user at build time and git-ignored; ask for POST_NOTIFICATIONS permission when the user first opens "Hoạt động" or after the first sign-in (builder's call, Android 13+); notification tap opens the page.
- iOS: APNs via UserNotifications (no new dependency), Push Notifications capability, permission prompt after sign-in; tap opens the page.
- Both: an "Hoạt động" screen reachable from the page list, with unread badge.

### Config

- `TP_FCM_CREDENTIALS` (path to the service-account JSON), `TP_APNS_KEY` (path to the .p8), `TP_APNS_KEY_ID`, `TP_APNS_TEAM_ID`, `TP_APNS_TOPIC` (bundle id). Any provider without its config is off; in-app notifications work regardless.

### Decisions after the builder check

- **Push belongs to one deployment.** FCM/APNs deliver only to app builds signed with the same project/team the server's keys come from, so push works for the owner's server and the owner's app builds. Anyone else self-hosting builds the apps with their own keys. The server reports which push providers are on (`push: ["fcm","apns"]` in the existing config/me response); an app skips the permission prompt and registration when its provider is off. Changing server in the app unregisters the device on the old server first (best effort).
- **APNs environment is per device, not per server.** Devices register as `apns` (production: TestFlight/App Store/ad-hoc) or `apns_sandbox` (debug builds); the server sends to the matching APNs host. `TP_APNS_SANDBOX` is dropped. A BadDeviceToken from one environment deletes only that row.
- **Bursts:** no rate limit. Every notification pushes, with a collapse key per page (`apns-collapse-id`, FCM `tag`) so a newer push replaces an older one for the same page on the lock screen instead of stacking. Mentions are never held back behind anything.
- **Mention syntax:** `@localpart` when the local part is unique among people who can view the page, otherwise `@full@email`; both are accepted by the server. An ambiguous `@localpart` notifies no one. The picker always inserts the unique form.
- **Deep link to a design comment:** web and apps open `/a/{id}#thread=<thread id>`; the design runtime reads the fragment, opens that artboard and that thread. Page comments open the page's comment panel.
- Page comments have no threads, so `reply` came only from design threads; since 2026-12-29 it also goes to people who commented earlier on the page (the owner keeps `comment`). System-written comments (uid 0) notify no one.

## Build order

1. Server: tables, events, mentions, API, web bell and `/activity`, mention picker (web and design runtime). Deployable alone.
2. Push server side + device registration API (needs no keys to test: fake FCM/APNs endpoints in tests).
3. Apps: "Hoạt động" screens and push. The user creates the Firebase project and APNs key here; I write the step-by-step.

## Calls made without asking (check these)

- Mention = `@email-local-part`, with a picker on web and design; apps type it by hand.
- Owner gets `comment` for every comment on their pages; thread participants get `reply`.
- No per-event settings in v1; OS permission is the only switch.
- Push text has no comment content, only actor + action + page title.
- Pending (not-yet-signed-in) share recipients get no notification.
- 90-day / 500-row retention.

## Left to the builder

Package placement, hook mechanics in the live store, JWT signing helpers, list pagination shape, UI layout within existing patterns.
