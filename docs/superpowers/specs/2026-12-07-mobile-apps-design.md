# Artifold native mobile apps: design

## Intent

The team should be able to use Artifold on their phones, everything the web app can do: browse and
read pages, pin, comment, see and restore versions, share, toggle public links, upload pages, and
manage API keys and members (for admins). Pages are still mostly published from Claude Code
through MCP; the apps add reading and managing on the go.

## Decisions (made by the user)

- Two native apps: **iOS in SwiftUI**, **Android in Kotlin and Jetpack Compose**. No cross-platform
  framework and no web wrapper.
- **Full feature parity** with the web app, including upload, API keys and the admin whitelist.
- **Internal distribution**: iOS through TestFlight (needs an Apple Developer account), Android as
  a signed APK installed directly. No public store listing.
- **Sign-in with Google in the system browser** (ASWebAuthenticationSession / Custom Tabs), reusing
  the existing web OAuth client. No native Google SDK and no extra OAuth clients.

## Non-goals

- Offline mode, push notifications, and editing HTML on the phone.
- Public store release (App Store review, privacy-policy pages and store screenshots).
- Any change to how content is isolated: pages still render only from the content origin through
  short-lived signed URLs.

## Architecture

```
mobile app ── Bearer <session token> ──▶ /api/v1/* (JSON, app origin)
           ── system browser ──▶ /auth/mobile/start ─▶ Google ─▶ /auth/callback
                                  ◀── artifold://auth?code=… (one-time, PKCE-bound)
           ── POST /api/v1/auth/token {code, verifier} ──▶ session token (Keychain / EncryptedSharedPreferences)
           ── WebView ──▶ https://artifact-content…/t/<signed token>/index.html
```

Three repos: `artifold` (Go server, this contract), `artifold-ios` and `artifold-android`, sharing the contract
in this document.

### Backend additions (Go)

1. **Mobile sign-in (RFC 8252 with PKCE).**
   - `GET /auth/mobile/start?code_challenge=<S256 b64url>` starts the existing Google flow with a
     mobile marker in the OAuth state cookie.
   - On a successful callback the server stores a **one-time code**: random, kept only as a hash,
     valid for 60 s, single use, and bound to the challenge and the user. It then redirects to
     `artifold://auth?code=<code>`. The redirect target is fixed: the client never supplies a
     redirect URI.
   - `POST /api/v1/auth/token` with `{"code","code_verifier"}` checks the verifier against the
     challenge, consumes the code, and returns `{"token","user"}`. The token is a normal session
     row (the existing `CreateSession`, with the same TTL), so revoking works as for the web.
   - Not-whitelisted accounts get the existing "Not authorized" page in the browser, and no code
     is issued.
   - Accepted risk: with a custom scheme, PKCE only binds the code to whoever started the flow. A
     hostile app that registers `artifold://` and starts its own flow could get a session if the
     user picks their account (`prompt=select_account` shows the chooser). Fine for internal
     distribution; move to Universal Links / App Links before any wider rollout.
2. **`/api/v1` JSON API.**
   - Authenticates **only** with `Authorization: Bearer <session token>` and never reads cookies,
     so CSRF does not apply. A request that carries a cookie but no bearer token gets 401.
   - Handlers are thin wrappers over `internal/pages`, `internal/apikey` and `internal/auth`, with
     the same rules and limits as the web.
   - Errors use `{"error": "<message>"}` with the same status codes as the web handlers.
3. A bearer token is a session token, so the session purge and logout work unchanged.

### API contract (v1)

All times are RFC 3339 UTC strings. IDs are the existing page UUIDs.

| Method & path | Body / query | Response |
|---|---|---|
| `POST /api/v1/auth/token` | `{code, code_verifier}` | `{token, user}` |
| `DELETE /api/v1/auth/session` | – | 204 (logout) |
| `GET /api/v1/me` | – | `user` = `{id, email, name, avatar_url, is_admin}` |
| `GET /api/v1/pages` | `?tab=mine\|shared\|team\|trash&q=` | `{pages:[page]}`, pinned first |
| `POST /api/v1/pages` | multipart `title`, `files[]` (relative paths kept) | `page` |
| `GET /api/v1/pages/{id}` | – | `page` + `frame_url` (signed content URL) + `refresh_after_ms` |
| `GET /api/v1/pages/{id}/frame-url` | – | `{url, refresh_after_ms}` |
| `POST /api/v1/pages/{id}/versions` | multipart `base_version`, `files[]`, optional `title` | `page` |
| `GET /api/v1/pages/{id}/versions` | – | `{versions:[{version, created_at, created_by, frame_url}]}` |
| `POST /api/v1/pages/{id}/versions/{v}/restore` | – | `page` |
| `PATCH /api/v1/pages/{id}` | `{title}` | `page` |
| `DELETE /api/v1/pages/{id}` | – | 204 (to trash) |
| `POST /api/v1/pages/{id}/restore` | – | `page` |
| `PUT` / `DELETE /api/v1/pages/{id}/pin` | – | 204 |
| `GET /api/v1/pages/{id}/comments` | – | `{comments:[{id, body, created_at, author:{email,name}, can_delete}]}` |
| `POST /api/v1/pages/{id}/comments` | `{body}` | `comment` |
| `DELETE /api/v1/pages/{id}/comments/{cid}` | – | 204 |
| `GET /api/v1/pages/{id}/sharing` | – | `{shares:[{email, role}], team_role, public_url\|null}` |
| `PUT /api/v1/pages/{id}/shares` | `{email, role}` | 204 |
| `DELETE /api/v1/pages/{id}/shares/{email}` | – | 204 |
| `PUT /api/v1/pages/{id}/team-access` | `{role: none\|viewer\|editor}` | 204 |
| `PUT` / `DELETE /api/v1/pages/{id}/public-link` | – | `{public_url}` / 204 |
| `GET /api/v1/emails` | `?q=` | `{emails:[string]}` (share autocomplete) |
| `GET` / `POST /api/v1/keys`, `DELETE /api/v1/keys/{id}` | `{name}` | list / `{key (shown once), item}` / 204 |
| `GET` / `POST /api/v1/admin/whitelist`, `DELETE /api/v1/admin/whitelist/{email}` | `{email}` | admin only |

`page` = `{id, title, version, owner:{email,name}, role: owner|editor|viewer, visibility:
private|shared|team, pinned, deleted_at|null, updated_at, thumb_url|null}`. `thumb_url` is a signed
content URL; it is null for pages in the trash.

### Apps

The iOS and Android apps follow the same structure:

- **Screens**:
  - Sign-in.
  - Pages, with tabs (Mine, Shared, Team, Trash), search, pull-to-refresh and pinned pages first,
    shown as a card grid or list with live thumbnails.
  - Page view:
    - full-screen content web view;
    - toolbar with pin, share, comments, versions, open-in-browser, and the ⋯ menu (rename, new
      version, trash/restore);
    - share sheet: invite with autocomplete, roles, team access, public-link toggle and copy, plus
      the system share sheet.
  - Comments sheet.
  - Versions sheet: preview and restore.
  - New page (pick files or a .zip from Files / the system picker).
  - API keys.
  - Members (admins only).
  - Settings: account, theme, sign out.
- **Content web view**:
  - WKWebView on iOS and android.webkit.WebView on Android.
  - JavaScript on; no access from the page to the app, and no JS bridge.
  - Navigation stays on the content origin, and external links open in the system browser.
  - Reload with a fresh `frame_url` once `refresh_after_ms` has passed or on return to the
    foreground.
- **Thumbnails**: render the `thumb_url` in a small off-screen web view, snapshot it to an image,
  and cache the image by `id@version`. Never keep dozens of live web views in a list.
- **Look**: the Paper design.
  - Light tokens: paper `#f7f3ec`, card `#fffdf9`, ink `#2b2622`, muted `#7a6f63`, line
    `#e6dccd`, clay `#b94e28`.
  - Dark tokens: paper `#1b1815`, card `#24201c`, ink `#ede6db`, clay `#e07a52`.
  - Serif titles (New York on iOS, a bundled serif or the system serif on Android) and the
    Artifold paper-fold "A" icon (`docs/brand/artifold-icon.svg`).
- **Token storage**: Keychain on iOS, EncryptedSharedPreferences or DataStore with the Android
  Keystore on Android. A 401 from the API clears the token and returns to sign-in.
- **Config**: the base URL `https://app.example.com`, overridable in debug builds for
  `http://localhost:8080`.
- **Bundle and package ID**: `app.artifold`. URL scheme: `artifold`.

## Order of work

1. Backend `/api/v1` and mobile sign-in, with Go tests and a security review. The apps can start in
   parallel against this contract.
2. iOS app in the `artifold-ios` repo, with an XcodeGen `project.yml` or a checked-in `.xcodeproj` (the
   builder's call), and unit tests for the API client and the PKCE code.
3. Android app in the `artifold-android` repo: Gradle Kotlin DSL, Compose and Material 3 themed to Paper,
   with unit tests for the API client and the PKCE code.

## Left to the builders

- Networking libraries: prefer the platform's own (URLSession, OkHttp/Ktor).
- Navigation structure, image caching details, and exact component layout within the Paper look.
- Whether `/api/v1` handlers live in a new `internal/api` package. Recommended.

## Needs from the user later

- An Apple Developer account and team ID for TestFlight. Until then, the iOS app runs in the
  Simulator and on the user's own device.
- Acceptance of the Android SDK licenses.
- A release keystore for signing the APK. It is generated locally and must never be committed.
