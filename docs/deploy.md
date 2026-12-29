# Deploying Artifold

Run the steps in order. Commands marked "on the VPS" assume a Debian/Ubuntu host with sudo.
The examples use `app.example.com` for the app and `content.example.com` for uploaded pages.

## 1. DNS

Create two records pointing at the VPS (A, and AAAA if it has IPv6):

```
app.example.com          A     <vps-ip>
content.example.com      A     <vps-ip>
```

The reverse proxy (step 6) can only get TLS certificates once DNS resolves.

## 2. Google OAuth client

1. In Google Cloud Console, open **APIs & Services > OAuth consent screen** and configure it
   (scopes `openid`, `email`, `profile` are enough). Set the publishing status to **In production**
   (these scopes are non-sensitive, so no Google review is needed), or the user type to **Internal**
   for a Google Workspace org. While it stays in **Testing**, only the listed test users can sign in.
2. Open **Credentials > Create credentials > OAuth client ID**, type **Web application**.
3. Authorized redirect URI: `https://app.example.com/auth/callback`
4. Keep the client ID and secret for step 4.

## 3. Build, copy and create the service user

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

## 4. Configuration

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

## 5. Install and start the service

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

## 6. Reverse proxy

Both hostnames go to the same upstream port. The app routes by the `Host` header, so the proxy
must pass it through unchanged.

### Nginx Proxy Manager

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

### Client addresses (`TP_TRUSTED_PROXIES`)

Rate limits on public links (password attempts, guest comments) count per client address. The server
reads the client from the right-most `X-Forwarded-For` entry only when the request comes from a trusted
proxy, by default loopback and the Docker bridge range `172.16.0.0/12`. If your proxy reaches the app
from another address, list it (CIDRs or single addresses, comma-separated):

```sh
TP_TRUSTED_PROXIES=127.0.0.1/32,172.16.0.0/12,10.0.0.5
```

IPv6 clients are counted per /64.

### Published websites on their own domain (`TP_SITE_HOSTS`)

A published website ("Trang web") is always served at `https://app.example.com/s/<slug>/`. To serve
one at the root of its own domain, say `docs.example.org`:

1. Point the domain's DNS at the server, like the other two hosts.
2. Add a third proxy host for `docs.example.org` with the same upstream as the app host, request a
   certificate and enable **Force SSL** (the app does no TLS itself and gets no certificate on its own).
   Pass the original `Host` header, as for the other hosts. No `/mcp` block and no large body limit are
   needed: the domain answers only GET requests for the site.
3. Map the host to the site's slug and restart:

   ```sh
   TP_SITE_HOSTS=docs.example.org=handbook,wiki.example.org=team-wiki
   ```

   Hosts are compared without case and include the port if the proxy forwards one. The app and content
   hosts cannot be listed.

   At startup each slug is resolved once to its site, and the host stays pinned to that site: renaming
   the site keeps it on the domain, and nobody else can take a mapped slug. Create and publish the site
   before adding its mapping. A slug that names no site at startup is logged; that host answers 404 and
   nobody may create a site with that slug until the mapping is fixed and the app restarted. A host
   whose site is unpublished or deleted answers 404.

   Old slugs stay with their owner: after a rename, `/s/<old-slug>/…` redirects to the new address, and
   after a delete no other member can reuse the slug.

On a mapped host the app serves only that site (`/`, `/<page>`, `/_search`) and `/static/`; sign-in,
the API and MCP stay on the app host. Page content still loads from the content host in a sandboxed
frame, exactly as on public links.

With Caddy, add a block per domain:

```
docs.example.org {
	reverse_proxy 127.0.0.1:18640
}
```

### Caddy (alternative)

Add the two site blocks from `deploy/Caddyfile` to `/etc/caddy/Caddyfile`, then
`sudo systemctl reload caddy`. Caddy gets the certificates itself. Do not add
`header_up Host ...`: the app needs the original Host.

## Thumbnails

Page previews are rendered on the server by `chrome-headless-shell` (Chrome for Testing). Without
`TP_CHROME` the server runs as usual and pages show no preview image. The same Chrome reads the words
of PDF attachments for search, one file at a time between previews, with no network and at most 30 s
a file. Without it PDFs wait and the status page says so; they are read once Chrome is there.

1. Install the binary under `/opt`. From the Chrome for Testing "last known good versions" JSON,
   take the **Stable** channel, platform `linux64`, download `chrome-headless-shell`, then:

   ```sh
   sudo unzip -o chrome-headless-shell-linux64.zip -d /opt
   sudo chown -R root:root /opt/chrome-headless-shell-linux64
   ldd /opt/chrome-headless-shell-linux64/chrome-headless-shell | grep 'not found'   # install each missing lib with apt
   sudo apt install fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji
   ```

2. Ubuntu 24.04 blocks unprivileged user namespaces, which Chrome's sandbox needs. Allow them for
   this binary only, in `/etc/apparmor.d/chrome-headless-shell`:

   ```
   abi <abi/4.0>,
   include <tunables/global>

   profile chrome-headless-shell /opt/chrome-headless-shell-linux64/chrome-headless-shell flags=(unconfined) {
     userns,
   }
   ```

   ```sh
   sudo apparmor_parser -r /etc/apparmor.d/chrome-headless-shell
   ```

   Never add `--no-sandbox`: if the sandbox cannot start, the server turns thumbnails off.

3. In `/etc/teampages.env` set:

   ```sh
   TP_CHROME=/opt/chrome-headless-shell-linux64/chrome-headless-shell
   TP_CHROME_TMP=/var/lib/teampages-chrome/profiles
   ```

   `deploy/teampages.service` mounts a 256 MB tmpfs at `/var/lib/teampages-chrome`, visible only to
   the service, so Chrome profiles never touch the data disk. `TP_CHROME_TMP` must be a folder
   inside it (the server creates it with mode 0700). Create the mount point once and re-install the
   unit (step 5):

   ```sh
   sudo install -d -m 0755 /var/lib/teampages-chrome
   ```

4. Restart and check the log:

   ```sh
   sudo systemctl restart teampages
   sudo journalctl -u teampages -b | grep -E 'thumbnails (enabled|disabled:)'
   ```

   `thumbnails enabled` means Chrome started sandboxed. `thumbnails disabled: <reason>` names what
   failed (missing library, sandbox, folder permissions). Then publish a test page and check that a
   480x360 JPEG appears under `/var/lib/teampages/pages/<id>/thumbs/`.

**Updates.** Chrome for Testing never updates itself, and any member can publish a page that
Chrome opens. Once a month, and whenever Chrome ships a security release, download the current
Stable `chrome-headless-shell` again, replace `/opt/chrome-headless-shell-linux64` (step 1; keep the
same path so the AppArmor profile still matches), then `sudo systemctl restart teampages` and check
the log as in step 4.

**Memory.** Reading one hostile PDF took about 900 MB for Chrome in a test, and that is not a ceiling;
page exports may run two more Chromes at the same time. Two lines in `deploy/teampages.service` keep
a file that uses up the memory from taking the server down:

- `OOMPolicy=continue`: when the kernel kills a Chrome process, the server goes on. The usual default
  stops the whole service, and after 5 starts in 300 s systemd leaves it stopped.
- `MemoryMax=75%`: the most the service, its Chromes and its tmpfs may use together. Adapt it to the
  server: lower it when a proxy, a database or other services share the machine; an amount such as
  `MemoryMax=3G` works too. With less than about 2 GB for the service, large PDFs may stay unread.

An existing install gets both only when the unit file is installed again, followed by
`sudo systemctl daemon-reload` and a restart. Then check:

```sh
systemctl show teampages -p OOMPolicy -p MemoryMax     # OOMPolicy=continue, MemoryMax in bytes
sudo journalctl -k | grep -i 'killed process'          # after an out-of-memory kill: Chrome, not teampages
```

A file whose reading is cut short three times, by a crash or by a restart, is marked unreadable.

## Push notifications

Phones get a push for each new notification (mention, reply, comment, share). Push is optional:
a provider with any of its variables missing is off, and in-app notifications work either way.
Push only reaches app builds signed with the same Firebase project and Apple team as these keys.

The key files are secrets. Keep them outside any repo, owned by the service user, mode 0600. Copy
them to the VPS through a private staging folder (never `/tmp`, which other users can list):

```sh
umask 077
mkdir -m 0700 ~/push-keys                     # scp the two files into it
sudo install -d -o root -g teampages -m 0750 /etc/teampages
sudo install -m 0600 -o teampages -g teampages ~/push-keys/fcm-service-account.json /etc/teampages/fcm.json
sudo install -m 0600 -o teampages -g teampages ~/push-keys/AuthKey_KEYID.p8 /etc/teampages/apns.p8
rm -r ~/push-keys
```

**Android (FCM).** In the Firebase console open the project → Project settings → Service accounts →
Generate new private key. That downloads the service-account JSON.

**iOS (APNs).** In the Apple Developer account open Certificates, Identifiers & Profiles → Keys → +,
tick Apple Push Notifications service (APNs), continue and download the `.p8`. Apple lets you
download it only once. The Key ID is shown on the key's page, the Team ID under Membership, and
`TP_APNS_TOPIC` must be exactly the iOS app's bundle id (`PRODUCT_BUNDLE_IDENTIFIER` in the iOS
repo's `project.yml`, `app.artifold`). One key serves both production and sandbox; each device tells the
server which one it uses.

In `/etc/teampages.env` set:

```sh
TP_FCM_CREDENTIALS=/etc/teampages/fcm.json
TP_APNS_KEY=/etc/teampages/apns.p8
TP_APNS_KEY_ID=ABC123DEFG
TP_APNS_TEAM_ID=TEAM123456
TP_APNS_TOPIC=app.artifold
```

Restart and check the log:

```sh
sudo systemctl restart teampages
sudo journalctl -u teampages -b | grep -E 'push (fcm|apns) (enabled|disabled:)'
```

`push fcm disabled: <reason>` names what failed (missing file, permissions, not a valid key). The
server never logs key contents or device tokens. A wrong topic or Firebase project shows up as
`push: config error: <platform>: ...` (`DeviceTokenNotForTopic`, `SENDER_ID_MISMATCH`); devices are
kept, so fix the config and restart.

## AI assistant (`TP_AI_ALLOW_PRIVATE`)

Each member adds their own provider keys under Cài đặt › Trợ lý AI (Anthropic, OpenAI, Google
Gemini, OpenRouter, or one custom OpenAI-compatible endpoint). There is no team key. Keys are sealed
with `TP_SIGNING_KEY`, never sent back to the browser, and used only for that member's requests.
Changing a custom endpoint's address requires entering the key again.

Requests start only from buttons in the app itself (summary panel, the "Gửi" button of the AI dialog);
a page can only ask the app to open that dialog. Each member gets 20 requests a minute and at most two
at a time. Prompts and replies are not logged.

Provider calls leave the server over HTTPS only. Custom endpoints on private, loopback, link-local or
other reserved addresses are refused at save time and again at every call, unless you set:

```sh
TP_AI_ALLOW_PRIVATE=1   # allow custom AI endpoints on private networks (https is still required)
```

Allow outbound HTTPS from the server to the providers your members use.

## Email digest

Members can choose in Settings → "Email tóm tắt" to get an email at 08:00 server time, daily or
weekly (Monday). It lists unread notifications (titles and who acted, never comment text), task
cards assigned to them that are due in the next 7 days, pages waiting for their review and pages
newly shared with them. Access is checked again when the email is built, so a page they can no
longer view is left out. Nothing is sent when every list is empty, and at most one email goes out
per member per day (or week). The setting is off by default.

The digest is optional and needs an SMTP relay. Without `TP_SMTP_HOST` the setting shows as not
configured and nothing is sent. In `/etc/teampages.env` set:

```sh
TP_SMTP_HOST=smtp.example.test
TP_SMTP_PORT=587                      # default; 465 uses implicit TLS
TP_SMTP_USER=digest@example.test      # leave empty for a relay without login
TP_SMTP_PASS=...
TP_SMTP_FROM="Artifold <digest@example.test>"
```

The connection must use TLS: implicit TLS on port 465, otherwise STARTTLS, which is required
unless the host is `localhost` or a loopback address. The certificate is checked against the
system roots. The password is never logged. Mail goes out from the hourly maintenance run, with a
short pause between messages; the server's time zone decides when 08:00 is, so set it on the VPS
(`timedatectl set-timezone Asia/Ho_Chi_Minh`) and restart.

Each email has a signed unsubscribe link (valid 60 days) and `List-Unsubscribe` /
`List-Unsubscribe-Post` headers, so mail clients offer one-click unsubscribe. Configure SPF and DKIM
for the `From` domain at your mail provider, or the emails will likely land in spam.

Failed sends are counted on the status page as "Email tóm tắt", and three failures in a row raise
an alert to `TP_ALERT_WEBHOOK` (see "Alerts"). A failed email is retried at the next hourly run.

## Monitoring

### Health check

`GET /healthz` needs no login and answers on any host name, so it works both on the VPS and
through the proxy:

```sh
curl -s http://127.0.0.1:18640/healthz
curl -s https://app.example.com/healthz
# {"ok":true,"db":"ok","disk_free_pct":63.2,"chrome":"ok","version":"1a2b3c4d5e6f"}
```

It answers 200 when the database responds, the data disk has at least 10% free and Chrome is not
failing, and 503 otherwise. `chrome` is `off` when `TP_CHROME` is empty (that is not an error),
and `failing` when the startup check failed or at least 5 thumbnail/export renders failed in the
last 10 minutes with no success since. The body holds no user data.

Point an uptime monitor (UptimeRobot, Healthchecks, Uptime Kuma, ...) at
`https://app.example.com/healthz`, checking every 1-5 minutes and alerting on any non-200 answer
or a timeout.

### Status page

Signed in as `TP_ADMIN_EMAIL`, open **Tình trạng** (`/admin/status`): database size, free disk,
page/live page/user counts, uptime, success and failure counts for thumbnails, exports and push
since the last start, and the last 20 server errors (route only, never the URL or error text).
Counters live in memory and reset on restart; details stay in `journalctl -u teampages`.

### Alerts

Set `TP_ALERT_WEBHOOK` in `/etc/teampages.env` and restart. The server POSTs
`{"text": "[app.example.com] ..."}` there when:

- it starts after a crash or kill (the `running` marker in `TP_DATA_DIR` was not removed by a
  clean shutdown),
- the data disk has less than 10% free (checked hourly and on every `/healthz` call),
- 5 or more thumbnail/export renders fail within 10 minutes,
- a push provider is misconfigured (key file unreadable at start, or the provider rejects the
  server's config).

Each kind is sent at most once per hour. Messages never carry tokens, paths or page content; a
failed send is only logged. The URL must be https (http only for `localhost`/`127.0.0.1`).

- **Slack**: create an Incoming Webhook for a channel and paste its URL.
- **Telegram**: Telegram's bot API expects `chat_id` and `text`, so run a small relay that receives
  `{"text": ...}` and calls `sendMessage` (for example a local relay on `http://127.0.0.1:<port>/`),
  and paste the relay's URL.

The unit restarts the service 5 s after a crash (`Restart=on-failure`) and gives up after 5 failed
starts within 5 minutes (`StartLimitIntervalSec`/`StartLimitBurst`); then run
`sudo systemctl reset-failed teampages && sudo systemctl start teampages` once the cause is fixed.

## Backup

All state lives in `TP_DATA_DIR` (`/var/lib/teampages`): `app.db` (SQLite) and `pages/` (files).
Thumbnails, `tmp/` and search data are rebuilt on their own and are not backed up.

### Daily backups

The server backs itself up once a day during the 03:00 hour, server local time (set `TZ` in the unit
or the VPS time zone if 03:00 UTC is not quiet for your team). Each run:

1. copies the database with `VACUUM INTO` (a consistent copy taken while the service runs; other
   requests wait for it, usually a few seconds),
2. packs that copy as `app.db` plus the `pages/` folder into
   `backup-YYYYMMDD-HHMMSS.tar.gz` in `TP_BACKUP_DIR` (default `/var/lib/teampages/backups`,
   readable only by `teampages`; a folder outside `/var/lib/teampages` must also be added to
   `ReadWritePaths=` in the unit, or the sandbox refuses the write),
3. deletes all but the newest 14 backups in that folder (only files named `backup-*.tar.gz`),
4. uploads the file to an S3-compatible bucket when `TP_BACKUP_S3_*` is set.

`/admin/status` shows the last backup's time, size and result. A failed backup or upload sends an
alert to `TP_ALERT_WEBHOOK` (see "Alerts"); the error itself is in the journal
(`journalctl -u teampages | grep backup`). Keep an eye on disk use: 14 backups take about 14 times
the data dir.

After each backup the server restores it as a test, and `/admin/status` has a button to do the same at any
time. The check reads the whole archive, writes only the database to `.check/` in `TP_BACKUP_DIR` (removed
afterwards, also after a crash), runs SQLite's integrity and foreign key checks, runs the current
migrations on the copy, and compares the files of every version and attachment with the sizes in the database.
It needs free space of twice the database plus a reserve of 10% of the disk (at most 1 GiB), runs one at a time and stops after 2 hours.
The last result is kept in `.check.json` in the same folder. A broken backup, or none from the last 03:00 run
by 05:00, shows a warning to administrators in the web app and sends one alert to `TP_ALERT_WEBHOOK` per cause until
it is resolved. A check that could not run (no backup yet, no space, timeout) is shown as such and sends no alert.
It covers the local copy only, not the one in the bucket.

Also keep `/etc/teampages.env` somewhere safe: a new `TP_SIGNING_KEY` invalidates open frame links
and form tokens (users reload the page), but not sessions, keys or pages. Backups do not contain it.

### Off-site copy (S3-compatible)

Set all five variables in `/etc/teampages.env`, then restart:

```sh
TP_BACKUP_S3_ENDPOINT=https://s3.example.com      # your provider's S3-compatible https endpoint
TP_BACKUP_S3_BUCKET=teampages-backups
TP_BACKUP_S3_KEY_ID=...
TP_BACKUP_S3_SECRET=...
TP_BACKUP_S3_REGION=auto        # the provider's region name; for example "auto" or "us-east-1"
```

Backups hold `app.db` unencrypted: page content, comments, emails and the sealed channel and Notion
secrets. Treat the bucket and its keys as being as sensitive as the VPS itself; client-side encryption
is not built in.

Uploads use path-style URLs (`<endpoint>/<bucket>/<file>`) and one signed PUT (AWS Signature
Version 4), so a single backup can be at most **5 GiB**; a larger one stays on the VPS and the
upload failure is alerted. Give the key write access to that bucket only, and set a lifecycle rule
on the bucket to expire old objects, since the server never deletes uploaded backups.

### Restore

Test this on a copy first (another machine or another data dir), then on the VPS:

```sh
sudo systemctl stop teampages
sudo mv /var/lib/teampages /var/lib/teampages.old          # keep until the restore is checked
sudo install -d -o teampages -g teampages -m 0700 /var/lib/teampages
sudo tar --no-same-owner -xzf /var/lib/teampages.old/backups/backup-YYYYMMDD-HHMMSS.tar.gz -C /var/lib/teampages
sudo mv /var/lib/teampages.old/backups /var/lib/teampages/  # keep the backup history
sudo chown -R teampages:teampages /var/lib/teampages
sudo systemctl start teampages
curl -fsS http://127.0.0.1:18640/healthz
```

For a backup from the bucket, download it first (with your provider's tool or console) and use that
file in the `tar` line. The server migrates an older database on start, so a backup from an
earlier release restores as is; a backup never needs the old `app.db-wal` file. Once pages open
and sign-in works, remove `/var/lib/teampages.old`.

### Manual backup

To take one outside the schedule, for example before an upgrade:

```sh
sudo apt install sqlite3
sudo -u teampages sqlite3 /var/lib/teampages/app.db ".backup /var/lib/teampages/app-backup.db"
sudo install -d -m 0700 /var/backups/teampages
sudo rsync -a /var/lib/teampages/app-backup.db /var/lib/teampages/pages /var/backups/teampages/
```

Do not copy `app.db` directly while the service runs. To restore this kind of copy, stop the
service, put `app-backup.db` back as `/var/lib/teampages/app.db` and `pages/` beside it, owned by
`teampages`, then start the service.

### Export for users

Each user can download all their own pages from the account menu ("Tải tất cả trang", a POST with the
form token): a zip with
`pages.json` (titles and ids), each page's current files under `<page id>/`, and live pages' data
as `live/<page id>.json`. A live page nobody has opened yet is exported from its seed without
being written. Exports are capped at 500 MiB of page data and one per user every
10 minutes.

### Audit log

Who created, published, renamed, trashed, restored, shared or unshared a page, changed team access
or its public link, restored live history, changed the team library or the whitelist, and who
exported their pages, changed a public link's options (expiry, password set or cleared, guest
comments), and added, removed or test-sent a team channel is logged for 365 days. Admins see it at `/admin/audit` (filter by email,
action, page id and dates); page owners see their page's entries under the page menu,
"Hoạt động của trang". Entries hold ids, emails, roles and titles, never page content or link tokens.

## Sign-in providers

Google stays the default. Microsoft, GitHub and any OpenID Connect provider can be added; the login page
shows a button for each configured one. The email whitelist and guest invites apply to every provider, and a
provider's email must be verified:

| Provider | Variables | Redirect URI to register |
|---|---|---|
| Microsoft (Entra ID) | `TP_MS_CLIENT_ID`, `TP_MS_CLIENT_SECRET`, `TP_MS_TENANT` (default `common`; `organizations`, `consumers` or a tenant id/domain) | `<TP_APP_ORIGIN>/auth/microsoft/callback` |
| GitHub (OAuth app) | `TP_GITHUB_CLIENT_ID`, `TP_GITHUB_CLIENT_SECRET` | `<TP_APP_ORIGIN>/auth/github/callback` |
| Generic OIDC | `TP_OIDC_ISSUER` (https), `TP_OIDC_CLIENT_ID`, `TP_OIDC_CLIENT_SECRET`, `TP_OIDC_NAME` (button label, default "SSO") | `<TP_APP_ORIGIN>/auth/oidc/callback` |

What is trusted as a verified email:

- **Microsoft**: the `email` claim only when `xms_edov` is true (the tenant verified the domain), or for
  personal Microsoft accounts (the consumer tenant, whose emails Microsoft verifies). Add the optional claims
  `email` and `xms_edov` to the app registration's ID token, or organisation accounts are refused.
- **GitHub**: the primary address from `/user/emails`, and only when it is verified.
- **OIDC and Google**: `email_verified` must be true; a provider that omits it is refused.

To accept only some domains from a provider, set `TP_GOOGLE_ALLOWED_DOMAINS`, `TP_MS_ALLOWED_DOMAINS`,
`TP_GITHUB_ALLOWED_DOMAINS` or `TP_OIDC_ALLOWED_DOMAINS` (comma-separated). This narrows the whitelist; it
never widens it, and it applies to `TP_ADMIN_EMAIL` too, so keep the admin's domain in the list of any provider
the admin signs in with.

Mobile sign-in (`/auth/mobile/start?provider=google|microsoft|github|oidc|passkey`) ends on a page of this server
asking "Đăng nhập ứng dụng Artifold với tài khoản …?"; only the confirm button hands the app its one-time
code. Mobile starts ask the provider to show its account picker (`prompt=select_account`, or `prompt=login`
for OIDC). The apps send no `provider`: with several providers, or once anyone on
the server has a passkey, this server first shows a page to choose; otherwise it goes straight to Google. Guests cannot use the apps.

### Passkeys

Members add passkeys at `/settings/passkeys` and use them on the sign-in page, so they get in when an identity
provider is down. There is nothing to configure and no service is called. Things to know:

- The passkey is tied to the host name of `TP_APP_ORIGIN`. Changing that host makes every passkey useless;
  members sign in another way and add new ones. An IP address cannot have passkeys: the server logs
  `passkeys off` and hides them.
- Adding one needs a sign-in from the last 10 minutes, and the person gets a notification when one is
  added or removed. Guests cannot add or
  use them. The whitelist is checked again at each sign-in; removing a member deletes their passkeys.
- `TP_*_ALLOWED_DOMAINS` narrows its own provider only and does not apply to passkeys. A passkey keeps
  working after the company account is closed, until the person is removed at `/admin/whitelist`.
- Administrators see and remove members' passkeys at `/admin/whitelist`. Removing a passkey also ends the
  sessions it opened. The audit log has each sign-in, addition,
  removal, and refusal of a passkey whose sign counter went backwards (a possible clone).

### Signed-in devices

Members see and end their sessions at `/settings/devices` and are notified of a sign-in from a browser or app not
seen before. Administrators can end all sessions of a member at `/admin/whitelist`, without seeing the list. Things to know:

- A browser is recognised by a random cookie kept for a year and stored only as a hash. An app is recognised by the
  same cookie of the phone's browser, which it signs in through. The cookie grants nothing.
- Only the browser, the system and the network address cut to /24 (IPv6: /48) are stored, never the full address.
- Ending a session stops the app, the API and live streams at once. Links already signed for a page's files work until
  they expire (`TP_CONTENT_TOKEN_TTL`, 15 minutes by default). API keys are not affected.
- Sessions from before the upgrade stay valid and show as unknown. A page left open during the upgrade keeps its live
  connection for at most 12 hours, even if its session ends.

## Guests, storage quotas and retention

- **Guests**: page owners and editors invite an outside email from "Mời khách" on a page, with a role and an
  expiry. Guests sign in with any configured provider but only see the pages they were invited to, with no
  member emails, search beyond those pages, MCP or API keys. Admins list and revoke all guests at
  `/admin/guests`.
- **Storage quota** (`/admin/storage`): a default for every account (0, unlimited, until you set one) and, where
  needed, a person's own quota, which wins over it (0 is unlimited, an empty box means the default). It counts
  every version, live data, drafts, attachments and form files of the user's pages that are not in the trash;
  publishes, uploads and live writes over it are refused with a message. The same page sets the trash auto-purge in days (default `TP_TRASH_RETENTION`).
- **Workspace retention** (`/admin/workspaces`, off by default): pages untouched for N days get a warning
  notification, then move to the trash after the grace days unless edited.

## Automations, webhooks, calendar feeds and GitHub/GitLab

Rules ("Tự động hoá", `/automations`) run as their owner with the owner's current access, at most 50 runs per
rule per hour; their run log is kept 30 days. Notify and channel actions need edit access to the page that
triggered them. Automation-caused events never trigger rules again.

**Incoming webhooks** (`/settings/webhooks`): `POST <TP_APP_ORIGIN>/hooks/in/<token>` with a JSON body of at
most 64 KB appends a sheet row or creates a card, as the hook's creator (paused if the creator loses edit
access). 120 requests a minute per IP and 60 per token.

**Outgoing webhooks** POST JSON over https with these headers, and retry twice (after 2 s and 10 s):

```
X-Artifold-Event: task.moved
X-Artifold-Timestamp: 1766300000
X-Artifold-Signature: sha256=<hex HMAC-SHA256(secret, "<timestamp>.<body>")>
```

Receivers should reject timestamps more than 5 minutes old. Deliveries run concurrently (8 at once, 2 per
subscription owner, one per subscription), so one slow receiver cannot hold up other members' events. Every
URL is checked before each attempt and at dial time: private, loopback, link-local and metadata addresses
are refused. To allow private networks (for example an internal service) set:

```sh
TP_WEBHOOKS_ALLOW_PRIVATE=1   # loopback, link-local (169.254.0.0/16, fe80::/10) and metadata stay blocked
```

`TP_AI_ALLOW_PRIVATE` does not affect webhooks or GitLab.

**Calendar feed**: each member can create a secret ICS URL (`<TP_APP_ORIGIN>/cal/<token>.ics`) in the same
settings page; access is re-checked at every fetch.

Webhooks can be created, and webhook and calendar addresses changed, only from a signed-in session, never with an API
key or over MCP. Revoking a key does not stop the rules made with it: they belong to the member and stay listed under
"Tự động hoá" until deleted.

**GitHub/GitLab**: members store a personal access token at `/settings/forges` (sealed with
`TP_SIGNING_KEY`, read-only use). Linked PR/MR status is fetched when a card opens and every 10 minutes, with
each member's own token, and each member sees only the status their own token fetched. Self-hosted GitLab
must be https and is subject to the same address rules as webhooks. A board's forge hook
(`<TP_APP_ORIGIN>/hooks/forge/<token>`, GitHub secret in `X-Hub-Signature-256`, GitLab in
`X-Gitlab-Token`) moves linked cards when a PR/MR merges. Allow outbound HTTPS to `api.github.com` and your
GitLab.

## Semantic search ("Tìm theo ý nghĩa", "Hỏi")

Each member opts in under Cài đặt › Trợ lý AI with one of their own keys that has an embeddings API
(OpenAI, Gemini, OpenRouter or a custom OpenAI-compatible endpoint). The index covers only pages the member
can view, is rebuilt in the background with that key (page text is sent to the provider, at the member's
cost), and is capped at 50,000 chunks and 20,000 embedded chunks a day. Results are re-checked against
current access. Turning it off, or deleting the key it uses, deletes the index.

## Browser extension

Build the Chrome/Edge and Firefox packages from the repository:

```sh
scripts/build-extension.sh   # writes extension/dist/artifold-chromium.zip and artifold-firefox.zip
```

Load `extension/dist/chromium` unpacked (Chrome/Edge, developer mode) or
`extension/dist/firefox/manifest.json` as a temporary add-on. In Artifold, create an API key with
the scope "Chỉ tiện ích Lưu vào Artifold" ("Save to Artifold clipper only"): it works only for clips, never for MCP or the rest of the API. The server address must be https
(http only for localhost). See `extension/README.md`.

## App quick actions

Review and task-assignment pushes carry "Approve", "Request changes" (optional note) and "Mark done"
actions. Android receives these pushes as data messages that the app draws, so **ship the Android app with
this server version**: older Android builds show nothing for review and task pushes. Other pushes are
unchanged.

## Offline copies and the service worker (`TP_OFFLINE_OFF`)

Members' browsers register `/sw` on the app host and keep read-only copies of recently opened pages. The worker
carries the version of the static files, so a deploy replaces it and its stored files by itself. The reverse proxy must
not cache `/sw` or set another `Cache-Control` on it. The path has no `.js` ending because many proxies and CDNs cache
that ending whatever the header says; `/sw.js` answers the same for browsers that registered it earlier. While the app is down it should answer 502 or
503, not 404: a 404 makes open tabs delete their copies until the next sync.

To switch it off, set `TP_OFFLINE_OFF=1` and restart. `/sw` then unregisters itself and deletes every copy, and every
page does the same when it loads; browsers act the next time they reach the server. Leave it on until members have
opened the app at least once, then unset it to bring the feature back.

To roll back to a release without this feature, switch it off first and roll back after members have opened the app: an
older release answers 404 for `/sw`, and browsers then keep the worker and its copies instead of removing them.
Browsers that never came back in between keep both until their site data is cleared.

## Load test

`cmd/loadtest` plays members using a server at the same time and prints latency (p50, p95, p99), errors, how long an
edit or a cursor takes to reach the others, and the server's CPU, memory and goroutines. It never signs in: it uses
sessions that `e2e/seed` writes into the data directory before the server starts. **Never run it on the live
data directory or against the live service**: it creates about 400 pages and keeps editing them.

`TP_DEBUG_ADDR=127.0.0.1:18741` opens a second listener with Go profiles (`/debug/pprof/`) and process counters
(`/debug/stats`). It has no login, so only a loopback IP is accepted. Leave it unset in production.

Scenarios: `board`, `sheet`, `doc` (everyone on one page), `browse` (list, tree, search, open pages), `dashboard`
(up to 10 people edit the sheet it reads, the rest watch) and `mix` (all of these and a task board).

### Against a staging copy on the VPS

The copy runs next to the live service, on its own port and data directory, and takes CPU and disk from it: choose a
quiet hour, and stop at once if the live service slows down.

1. Build on your machine. Two binaries go to the VPS in step 3; `loadtest` stays on your machine:

   ```sh
   GOOS=linux GOARCH=amd64 go build -o bin/teampages ./cmd/teampages
   GOOS=linux GOARCH=amd64 go build -o bin/seed ./e2e/seed
   go build -o bin/loadtest ./cmd/loadtest
   ```

2. On the VPS, as root, make the copy, then take out everything that can reach real people or other services. With a new
   signing key the sealed secrets cannot be opened either:

   ```sh
   install -d -m 0700 /var/tmp/artifold-staging
   sqlite3 /var/lib/teampages/app.db ".backup /var/tmp/artifold-staging/app.db"
   cp -a /var/lib/teampages/pages /var/tmp/artifold-staging/
   sqlite3 /var/tmp/artifold-staging/app.db "
     DELETE FROM team_channels; DELETE FROM webhook_deliveries; DELETE FROM webhooks_out; DELETE FROM webhooks_in;
     DELETE FROM automations; DELETE FROM forge_hooks; DELETE FROM forge_tokens; DELETE FROM push_devices;
     DELETE FROM digest_settings; DELETE FROM notion_connections; DELETE FROM ai_keys; DELETE FROM sessions;"
   ```

3. Copy `bin/teampages` and `bin/seed` into `/var/tmp/artifold-staging` (`scp`, then `chmod +x`). Write 100 test members and
   their sessions, then start the copy. `env -i` keeps the live settings (SMTP, push,
   alerts, backups) out:

   ```sh
   cd /var/tmp/artifold-staging
   python3 -c 'import json; print(json.dumps([{"email": f"load{i:03d}@example.test", "name": f"Load {i}"} for i in range(100)]))' |
     TP_ADMIN_EMAIL=load000@example.test ./seed users . > accounts.json
   env -i TP_APP_ORIGIN=http://localhost:18740 TP_CONTENT_ORIGIN=http://127.0.0.1:18740 TP_LISTEN_ADDR=127.0.0.1:18740 \
     TP_DEBUG_ADDR=127.0.0.1:18741 TP_DATA_DIR=. TP_ADMIN_EMAIL=load000@example.test TP_GOOGLE_CLIENT_ID=x \
     TP_GOOGLE_CLIENT_SECRET=x TP_SIGNING_KEY=$(openssl rand -hex 32) ./teampages
   ```

4. From your machine, with `accounts.json` copied back, open a tunnel on the same port numbers (the server checks the
   host name) and run:

   ```sh
   ssh -N -L 18740:127.0.0.1:18740 -L 18741:127.0.0.1:18741 you@vps &
   bin/loadtest -prepare -app http://localhost:18740
   for n in 25 50 100; do
     bin/loadtest -app http://localhost:18740 -debug http://127.0.0.1:18741 -scenario mix -users $n -out results.jsonl
   done
   ```

   The times then include the network between you and the VPS. A profile of a slow scenario:
   `go tool pprof -top bin/teampages "http://127.0.0.1:18741/debug/pprof/profile?seconds=30"`.

5. Stop the copy and the tunnel, and delete `/var/tmp/artifold-staging`: it holds everyone's pages.

The tool refuses to connect to any address that is not loopback. `-allow-remote` lifts that, for a staging host that
has its own address. A tunnel looks like loopback, so make sure yours ends at the copy and not at port 18640.

The disk decides how fast edits are saved: each saved edit waits for one flush, and only one thing uses the database at
a time. Measure it on the VPS with `dd if=/dev/zero of=/var/tmp/flush bs=4k count=500 oflag=dsync; rm /var/tmp/flush`
and divide the time by 500.

What to expect, from runs on a developer Mac with the server held to 2 cores (not from the VPS): 100 members in `mix`
used about a third of one core and 180 MB, and 95% of edits reached the others within 20 ms. A VPS core is slower, its disk
flush is much slower than a Mac's, and thumbnails, TLS and the network come on top. Until a staging run says
otherwise, plan for **50 people at the same time** on 2 vCPUs with a flush of 5 ms or less. One page takes at most 100 open
connections whatever the server; a second tab counts again.

## Upgrading

Take a backup first.

Round 3 (database migrations 10 to 14) notes:

- The first start reindexes search for every page (migration 11 clears the index so comments, tags and
  owner names get indexed); until it finishes, search results are incomplete.
- Existing public links keep working; their content tokens stay valid until they expire as before.
- Team channels queue events for up to 60 seconds; events still queued when the service stops or
  restarts are dropped, not sent later.
- Channel secrets are sealed with `TP_SIGNING_KEY`; after changing the key, re-add each channel.

Round 5 (database migrations 24 to 30) notes:

- Migrations add webhooks, calendar feeds, comment reactions, automations and forge tables, team templates,
  the semantic index, guest invites (and a rebuilt `page_access` view that keeps guests out of team,
  workspace and owner access), quotas, retention and an API key `scope` column. Existing data is kept.
- Ship the Android and iOS apps together with this server (see "App quick actions").
- After the upgrade, existing API keys keep full access (round 6 migration 32 marks them `full`); create a key with the
  scope "Chỉ tiện ích Lưu vào Artifold" (`clips`) for the extension. Keys can also be `read` (GET routes, MCP read tools).
- Migrations 26 and 30 were changed during round-5 integration (forge status per token owner, API key scope). A
  database that a pre-release round-5 build already took to version 30 must be recreated from a version-23
  backup; databases at 23 or older migrate normally.

Round 6 (database migrations 31 to 40) notes:

- Migrations add snoozed notifications, page watch, the page tree (and a rebuilt `page_access` view), private drafts (which
  rebuilds `live_snapshots`, keeping every row), attachments, language and theme settings, tours, and the kind each
  page's live data belongs to. Existing data is kept. Take a backup first; there is no way back to version 30.
- Everyone starts with the Vietnamese interface and the theme of their device, and sees each short tour once.
- API keys no longer reach the admin routes, webhook creation, address changes or push device registration.
- A tab left open during the upgrade shows empty database relations until it is reloaded.
- Update the Android and iOS apps after the server: restoring a page can now ask for confirmation.

Before deploying the Notion data release, check that no page has a top-level `_data` folder, which
that route would now shadow. This must print nothing:

```sh
sudo find /var/lib/teampages/pages -mindepth 3 -maxdepth 3 -name _data
```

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

