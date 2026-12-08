# Artifold

A small self-hosted app for publishing and sharing HTML pages inside a team. Sign in with Google
(email whitelist), upload a file or a folder with an `index.html`, and share the page with
teammates as viewer or editor. Claude Code can publish and update pages over MCP.

- App: `https://app.example.com` (UI, login, MCP endpoint at `/mcp`)
- Content: `https://content.example.com` (serves the uploaded pages through short-lived signed URLs)

Both hostnames point at one Go binary listening on `127.0.0.1:18640` behind a reverse proxy (Nginx Proxy
Manager or Caddy). The binary routes
by the `Host` header, so the proxy must pass it through unchanged. Uploaded pages are untrusted:
they run on the separate content origin inside a sandboxed iframe.

## Deploy on a VPS

Run the steps in order. Commands marked "on the VPS" assume a Debian/Ubuntu host with sudo.

### 1. DNS

Create two records pointing at the VPS (A, and AAAA if it has IPv6):

```
app.example.com          A     <vps-ip>
content.example.com  A     <vps-ip>
```

The reverse proxy (step 6) can only get TLS certificates once DNS resolves.

### 2. Google OAuth client

1. In Google Cloud Console, open **APIs & Services > OAuth consent screen** and configure it
   (scopes `openid`, `email`, `profile` are enough). Set the publishing status to **In production**
   (these scopes are non-sensitive, so no Google review is needed), or the user type to **Internal**
   for a Google Workspace org. While it stays in **Testing**, only the listed test users can sign in.
2. Open **Credentials > Create credentials > OAuth client ID**, type **Web application**.
3. Authorized redirect URI: `https://app.example.com/auth/callback`
4. Keep the client ID and secret for step 4.

### 3. Build, copy and create the service user

On your machine:

```sh
make build                                   # builds CSS, then bin/teampages for linux/amd64
rsync -avz bin/teampages deploy user@vps:/tmp/teampages/
```

On the VPS:

```sh
sudo useradd --system --home /var/lib/teampages --shell /usr/sbin/nologin teampages
sudo install -d -o teampages -g teampages -m 0700 /var/lib/teampages
sudo install -m 0755 /tmp/teampages/teampages /usr/local/bin/teampages
```

### 4. Configuration

On the VPS, install the example as `/etc/teampages.env` (it holds secrets, so root-owned and
readable only by the `teampages` group), then fill in the placeholders:

```sh
sudo install -m 0640 -o root -g teampages /tmp/teampages/deploy/teampages.env.example /etc/teampages.env
openssl rand -hex 32                         # paste as TP_SIGNING_KEY
sudo nano /etc/teampages.env
```

`TP_ADMIN_EMAIL` is always allowed to sign in and manages the whitelist at `/admin/whitelist`.
Optional limits and TTLs are listed (commented out, with defaults) in the example file.
If the reverse proxy runs in Docker, change `TP_LISTEN_ADDR` now (see step 6).

### 5. Install and start the service

On the VPS:

```sh
sudo install -m 0644 /tmp/teampages/deploy/teampages.service /etc/systemd/system/teampages.service
sudo systemctl daemon-reload
sudo systemctl enable --now teampages
sudo systemctl status teampages
```

The service stops gracefully on SIGTERM (in-flight requests get up to 30 s, then open
connections are closed). Once an hour it permanently deletes pages that have been in the trash
longer than `TP_TRASH_RETENTION` (default 30 days) and removes expired login sessions.

### 6. Reverse proxy

Both hostnames go to the same upstream port. The app routes by the `Host` header, so the proxy
must pass it through unchanged.

#### Nginx Proxy Manager

Create two proxy hosts, `app.example.com` and `content.example.com`, both with
scheme `http` and the same upstream `<host>:18640`:

- **NPM installed on the host**: upstream `127.0.0.1`, keep the default `TP_LISTEN_ADDR=127.0.0.1:18640`.
- **NPM in Docker**: `127.0.0.1` is the NPM container itself. Use the Docker bridge IP (usually
  `172.17.0.1`, check with `ip -4 addr show docker0`) as the upstream and set
  `TP_LISTEN_ADDR=172.17.0.1:18640` in `/etc/teampages.env`. Do not use `0.0.0.0`, which would expose
  the app without TLS on every interface. The bridge address only exists once Docker is up, so
  order the service after it:

  ```sh
  sudo mkdir -p /etc/systemd/system/teampages.service.d
  printf '[Unit]\nAfter=docker.service\n' | sudo tee /etc/systemd/system/teampages.service.d/docker.conf
  sudo systemctl daemon-reload
  sudo systemctl restart teampages
  ```

  If ufw is active (`sudo ufw status`), it drops traffic from the NPM container to the host
  (NPM shows 502). NPM sits on its own Docker network, not always `docker0`, so look up that
  network's subnet and allow it to reach the app port only:

  ```sh
  docker inspect <npm-container> --format '{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}'
  docker network inspect <network> --format '{{(index .IPAM.Config 0).Subnet}}'
  sudo ufw allow from <subnet> to 172.17.0.1 port 18640 proto tcp
  ```

On both proxy hosts:

- **SSL** tab: request a Let's Encrypt certificate, enable **Force SSL** and **HTTP/2 Support**.
- **Details** tab: turn **Cache Assets** off (especially on the content host).
- Do not add a custom `Host` header; NPM forwards the original one.

On the app host (`app.example.com`), **Advanced** tab, add:

```
client_max_body_size 64m;
location /mcp {
    proxy_pass http://172.17.0.1:18640;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

The `proxy_pass` address must match the upstream you chose above (`127.0.0.1:18640` when NPM runs
on the host). The body limit allows the 30 MB upload cap, including MCP's base64 overhead; raise
`client_max_body_size` if you set `TP_MAX_VERSION_MB` above about 45. The `/mcp` block keeps MCP
streams unbuffered and open.

#### Caddy (alternative)

Add the two site blocks from `deploy/Caddyfile` to `/etc/caddy/Caddyfile`, then
`sudo systemctl reload caddy`. Caddy gets the certificates itself. Do not add
`header_up Host ...`: the app needs the original Host.

## Backup

All state lives in `TP_DATA_DIR` (`/var/lib/teampages`): `app.db` (SQLite) and `pages/` (files).
Take a consistent database copy with the SQLite backup command, then copy it and the files to a
backup folder (the data dir is readable only by `teampages`, hence `sudo`):

```sh
sudo apt install sqlite3
sudo -u teampages sqlite3 /var/lib/teampages/app.db ".backup /var/lib/teampages/app-backup.db"
sudo install -d -m 0700 /var/backups/teampages
sudo rsync -a /var/lib/teampages/app-backup.db /var/lib/teampages/pages /var/backups/teampages/
```

Then copy `/var/backups/teampages` off the VPS with your usual tool.

Do not copy `app.db` directly while the service runs. Also keep `/etc/teampages.env` somewhere safe:
a new `TP_SIGNING_KEY` invalidates open frame links and form tokens (users reload the page),
but not sessions, keys or pages.

To restore: stop the service, put `app-backup.db` back as `/var/lib/teampages/app.db` and `pages/`
beside it, owned by `teampages` (`sudo chown -R teampages:teampages /var/lib/teampages`), then
start the service.

## Upgrading

Take a backup first.

```sh
make build
rsync -avz bin/teampages deploy user@vps:/tmp/teampages/
# on the VPS
sudo install -m 0755 /tmp/teampages/teampages /usr/local/bin/teampages
sudo systemctl restart teampages
```

If `deploy/teampages.service` changed, re-install it before the restart:
`sudo install -m 0644 /tmp/teampages/deploy/teampages.service /etc/systemd/system/teampages.service && sudo systemctl daemon-reload`.

The binary creates and migrates the SQLite schema on start
(`PRAGMA user_version`), so no manual migration step is needed.

## Using it from Claude Code (MCP)

1. Sign in, open **API keys**, and create a key. It is shown once.
2. Copy the command shown with the key, or run:

   ```sh
   claude mcp add --transport http pages https://app.example.com/mcp \
     --header "Authorization: Bearer <your-key>"
   ```

The server offers `publish`, `update`, `list` and `read` tools. Notes for page authors:

- New pages are private. Share them from the web UI.
- Pages run in a sandboxed iframe on another origin: **no `localStorage`, `sessionStorage` or
  cookies**. Scripts, forms, popups, modals and downloads work. Keep state in memory or in the URL.
- Web Workers loaded from a URL (`new Worker("w.js")`) do not work in the sandbox either.
- `update` needs the complete file set; files left out are dropped.

Removing an email from the whitelist revokes its sessions and API keys.

## JSON API (mobile apps)

The iOS and Android apps use `/api/v1` on the app origin. The full contract is in
`docs/superpowers/specs/2026-12-07-mobile-apps-design.md`. The apps live in their own repos:
[artifold-ios](https://github.com/tinhbv101/artifold-ios) and
[artifold-android](https://github.com/tinhbv101/artifold-android).

- **Sign-in**: the app opens `/auth/mobile/start?code_challenge=<S256>` in the system browser.
  After Google sign-in the server redirects to `artifold://auth?code=…`. The code is single use,
  valid for 60 s and bound to the challenge. The app then posts `{code, code_verifier}` to
  `POST /api/v1/auth/token` and gets `{token, user}`.
- **Auth**: every other call sends `Authorization: Bearer <token>`. The token is a normal session,
  with the same lifetime, logout (`DELETE /api/v1/auth/session`) and whitelist revocation as the
  web. Cookies and MCP API keys are not accepted.
- **Errors** are `{"error": "…"}`, with the same status codes as the web. A version conflict (409)
  also carries `current_version`.
- **Roles** on the wire are `owner`, `editor` and `viewer`. Team access is `none`, `viewer` or
  `editor`.
- Nothing extra is needed on the proxy or in Google: `/auth/mobile/start` reuses the existing
  `/auth/callback`.

## Local development

Requirements: Go (see `go.mod`), and the Tailwind CLI 4.3.5 (`brew install tailwindcss`) to rebuild
CSS with `make css` after changing templates or `internal/web/tailwind.css`.

Vendored front-end files in `internal/web/static/`: htmx 2.0.11 (`htmx.min.js`) and
@alpinejs/csp 3.17.6 (`alpine-csp.min.js`).

The two origins can share one port in development, since the app tells them apart by `Host`:

```sh
export TP_APP_ORIGIN=http://localhost:18640
export TP_CONTENT_ORIGIN=http://127.0.0.1:18640
export TP_LISTEN_ADDR=127.0.0.1:18640
export TP_DATA_DIR=./data
export TP_ADMIN_EMAIL=you@example.com
export TP_GOOGLE_CLIENT_ID=... TP_GOOGLE_CLIENT_SECRET=...
export TP_SIGNING_KEY=$(openssl rand -hex 32)
go run ./cmd/teampages
```

Open `http://localhost:18640`. The OAuth client must also list
`http://localhost:18640/auth/callback` as a redirect URI. Plain `http` is accepted only for
`localhost` and `127.0.0.1`.

Note the session cookie is `__Host-` prefixed and `Secure`; browsers accept it on
`http://localhost`, but not on other plain-http hosts.

Tests: `go test -race ./...` and `go vet ./...`.
