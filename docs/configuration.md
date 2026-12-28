# Configuration

Kallisti reads its settings from environment variables. Defaults are in
brackets.

- With the systemd service: `/etc/kallisti.env`.
- With compose: only the variables in the `environment:` section of the
  compose file reach Kallisti (some of them take their value from
  `deploy/.env`). A setting that is only in `deploy/.env` does nothing: add
  it to `environment:` too.
- In `deploy/.env`, compose reads `$` as the start of a variable: put
  values with `$` in single quotes (`SUPERUSER_PASSWORD='pa$$word'`).

## Web and general

- `ALLOWED_ORIGINS` (required): the address of the web app, for example
  `https://chat.example.org`; comma-separated for several, `*` only for
  development.
- `LISTEN_PORT` (8080): the web app and the web clients' connections.
- `LISTEN_ADDR` (all addresses): the one address `LISTEN_PORT` listens on, a
  plain IPv4 or IPv6 address (no host name, brackets or port). With the
  reverse proxy on the same host, set `127.0.0.1`: other machines cannot
  reach the port then. `0.0.0.0` and `::` both mean all addresses, IPv4 and
  IPv6. The Mumble port (`MUMBLE_LISTEN`) and `WHIP_UDP_PORT` are not
  covered. Do not set it with compose: Caddy is another container there and
  could not reach the app.
- `WEB_DIR` (none): the built web app (`apps/web/dist`). Without it the
  server only answers web clients' connections (development with Vite).
- `TRUST_FORWARDED_FOR=1`: use the last `X-Forwarded-For` address (the one
  your reverse proxy adds) as the client's IP. Only with exactly one proxy
  in front that sets it: clients can fake the header. Caddy replaces the
  header and nginx with `$proxy_add_x_forwarded_for` adds to it; both work.
  With two proxies (for example Cloudflare and nginx), all users would get
  the first proxy's address.
  It also trusts `X-Forwarded-Proto` for HTTPS: secure login cookies (with
  the `__Host-` prefix) need the proxy to set it (Caddy does; nginx:
  `proxy_set_header X-Forwarded-Proto $scheme;`).
  The web listener itself serves plain HTTP. If `ALLOWED_ORIGINS` includes
  an HTTPS address without `TRUST_FORWARDED_FOR=1`, startup logs a warning:
  login cookies will lack `Secure` and the `__Host-` prefix. Startup still
  succeeds. Enable trust only when the proxy sets these headers and clients
  cannot reach the app port directly (`LISTEN_ADDR` or a firewall rule);
  otherwise clients can forge both their IP and the HTTPS indication. The
  supplied Compose and Kubernetes configurations already enable trust.
  Compose does not publish the app port (containers on the same Docker
  network can reach it). The Kubernetes chart sets `LISTEN_ADDR`; an app
  image from before this setting ignores it, and other pods can then reach
  the app port.
- `MAX_CONNECTIONS` (100) and `MAX_CONNECTIONS_PER_IP` (10): web connections.
  Connections for screen shares and cameras (`/api/stream`) are counted
  separately, with the same two limits. Per-address limits
  (also login attempts) count an IPv6 /64 as one address: devices on one
  network that share a /64 share the limit.
- `DB_PATH` (`kallisti.db`): the SQLite database.
- `TEXT_CHANNELS` (`general`, comma-separated): with the built-in server
  only the first start uses it, then admins manage text channels in the app;
  in front of a Murmur it is read at each start.
- `UPLOAD_DIR` (`uploads`), `UPLOAD_MAX_MB` (10 per file),
  `UPLOAD_QUOTA_MB` (100 per user per day).
- Uploads to chats are refused when they would leave less than a tenth of
  the disk of `UPLOAD_DIR` free (1 GiB on disks over 10 GiB). This leaves
  room for the database and its backups if they are on the same disk. The
  app shows an error, and the server logs a warning. Nothing is deleted:
  free some space, and uploads work again. Other data is not checked and
  can still fill the disk: previews, emoji, stickers, avatars, messages,
  backups, recordings, translation models. Uploads are not refused where
  the free space is unknown (some network volumes, and systems other than
  Linux and macOS).
- Admins see a banner in the app when that disk has less than twice this
  reserve free, until it has more than three times the reserve.
  Admins who are not in the web app get one push notification a minute
  later (another one after a restart), if they turned these on and are not
  on "do not disturb".
  Not with an external Murmur server, nor where the free space is unknown.
  Only the disk of `UPLOAD_DIR` is checked.
- `UPLOAD_RANDOM_IMAGE_NAMES=1` (off by default): replace the original
  filenames of uploads (images, videos and other files) with 12 random
  hexadecimal characters and an extension.
  With the built-in Mumble server, admins can change **Randomize upload filenames**
  in the web client's server settings. The environment supplies the initial
  default until an admin saves a choice; the saved value then wins, including
  an explicit off, and survives restarts. With `MUMBLE_HOST` set, the environment
  variable alone controls this behavior.
  Changes apply to new uploads only. When off, original filenames are kept
  (with the usual filename sanitization). When on, images get a suitable image
  extension; other files keep their extension when it is a plain one (up to 8
  letters or digits, as `.mp4`), else they get none. Any last dot-word that
  looks like an extension is kept: `salary.john` becomes `<random>.john`. Spoiler markers are
  preserved. Existing uploads, file contents and metadata (including EXIF) are
  not changed. Docker and Helm deployments can supply
  `UPLOAD_RANDOM_IMAGE_NAMES=1` through their container environment.
- `EXPERIMENTAL_PRIVATE_ROOM_MEDIA=1` (off by default): files of private
  rooms only for who may read the room (built-in server only). See
  [private-room media](#private-room-media-experiment).
  `PRIVATE_ROOM_MEDIA_NO_SIGNED_LINKS=1` with it: no signed links (see there).
- `BACKUP_DIR` (none: no backups) and `BACKUP_KEEP` (7): see
  [backups](backups.md).
- `LINK_PREVIEWS=0`: the server fetches no pages for link previews. By
  default it fetches the first link of a message, only from public
  addresses, so linked sites see the server's address.
- `TRANSLATION_LANGUAGES` (`de,es,fr,ja,zh,zh-Hant`): the languages whose
  translation models (to and from English) the server offers for
  translating messages on the reader's device; `*`: all 58, `TRANSLATION=0`:
  none. The server downloads a model the first time a client needs it
  (17–55 MB per direction, from a pinned mirror of Firefox's models on
  Hugging Face, checked by SHA-256) and keeps it in `TRANSLATION_DIR`
  (`translation-models` next to the database). Clients get models only
  from the server.
- `TRANSLATION_LLM=0`: no "Better translation" model (Hy-MT2, 1.4 GB, for
  clients with WebGPU). By default the server fetches it the first time a
  client turns it on and asks; that first request waits until the server
  has all of it (about a minute on a fast line). A reverse proxy with a short
  read timeout can end that request first: the client then translates with
  the smaller models, and the next request gets the model.
- `FEDI_LOGIN=0`: no "Log in with the fediverse". By default users can
  log in, create accounts and link accounts with a fediverse account
  (Mastodon API: Mastodon, Pleroma/Akkoma, GoToSocial, ...; Misskey 2023.9.0
  or later with its own OAuth). Misskey reads the app's name and callback
  from `/api/fedi/client` on the public address; the login asks only for
  `read:account`, and the token is revoked after the account was read
  (servers that do not allow that keep it; the login still works). It needs the
  server's public address: the first `ALLOWED_ORIGINS` entry (not `*`),
  where instances send the browser back to (`/api/fedi/callback`). The
  server contacts the instance users name, only on public addresses and
  HTTPS. A linked fediverse account logs in to its Kallisti account, so
  the admins of its instance could too: users should link accounts only
  on instances they trust.
- `FEDI_INSECURE_DEV_INSTANCES=1`: development and tests only. Fediverse
  instances may also be local addresses and plain HTTP (for a fake test
  instance, see `server/cmd/fakefedi`). Never on a public server: users
  could make the server send requests into its local network.
- `OIDC_ISSUER`, `OIDC_CLIENT_ID`, and `OIDC_CLIENT_SECRET` (all unset):
  enable an additional OpenID Connect login provider for the web app.
  `OIDC_CLIENT_SECRET_FILE` can replace `OIDC_CLIENT_SECRET` with a mounted
  secret file. Set only one secret source. The issuer must use HTTPS.
  `OIDC_NAME` defaults to `OpenID Connect`; `OIDC_REDIRECT_URL` defaults to
  the first explicit allowed origin plus `/api/oidc/callback`. The callback
  must use HTTPS and its origin must be explicitly listed in `ALLOWED_ORIGINS`.
  See [OpenID Connect setup](oidc.md) for provider registration, account
  linking, invitation rules, and session limitations.
- `FFMPEG_PATH` (none: `ffmpeg` on `PATH`) and `MEDIA_PREVIEWS=0`: with
  ffmpeg, videos get a thumbnail (a frame at 1 s, at most 480 px) and large
  pictures (over 1600 px on a side, or over 1 MB) a smaller copy for the
  chat (1000 px); the original opens in the lightbox. WebP if the ffmpeg
  build has libwebp, else JPEG (then PNG and WebP pictures get none, to keep
  their transparency). At most 2 ffmpeg processes run at once, at low
  priority, for at most 20 s each, on the stored file only. The log says at
  start whether previews are on. Without ffmpeg, or with
  `MEDIA_PREVIEWS=0`, there are none. The Docker image has ffmpeg (about
  110 MB more).

## The built-in Mumble server

Used unless `MUMBLE_HOST` is set.

- `MUMBLE_LISTEN` (`:64738`, TCP and UDP): Mumble clients and the desktop
  app.
- `MUMBLE_PUBLIC_PORT` (the port of `MUMBLE_LISTEN`): the Mumble port as
  clients reach it, if Docker or a firewall maps it to another one. The
  desktop and Android apps send voice to it over UDP (better on bad
  networks); without UDP they keep voice in the WebSocket. `0`: never UDP.
- `SERVER_NAME` (`Kallisti`), `MUMBLE_WELCOME` (the welcome text).
- `MUMBLE_PASSWORD`: a server password for guests. With it, saved avatars
  are not served to everyone (the server is private).
- `MUMBLE_MAX_USERS` (100).
- `MUMBLE_MAX_PER_IP` (no limit): connections to the Mumble port per address
  (an IPv6 /64 counts as one), logged in or not. Web clients do not count.
  Connections that are still logging in are always limited, to 50 per
  address and 500 in all, and each has 10 s to send its login.
- `MUMBLED_SUPERUSER_PASSWORD`: sets SuperUser's password at the start
  (unset: the password from an earlier start stays).
- `CERT_DIR` (the folder of `DB_PATH`): the self-signed server certificate,
  made on the first start.
- `MUMBLE_CERT_FILE` and `MUMBLE_KEY_FILE`: PEM files of a certificate for
  the server's name (for example Let's Encrypt), so Mumble clients do not ask
  to trust a self-signed one. Reloaded when they change; until they exist the
  self-signed certificate is used. They must be readable by the server's
  user.
- Push notifications (on by default): users with a password can turn them
  on in Settings. A mention, a reply, `@everyone` (in a channel they may
  read) or a direct message then reaches their browsers and installed apps,
  but only while they have no open connection (the open app notifies
  them) and are not in "do not disturb". `@here` sends none. The push says
  who and where, never the message. At most one per user and chat per
  minute (later pings in that minute are dropped). A channel set to
  "Nothing" on a device, and users blocked there, send none to that
  device; mutes do not stop mentions, as in the app. A subscription ends
  with the login session that made it (log out, password change, expiry).
  The server sends only to the browsers' push services (Google, Mozilla,
  Apple, Microsoft), so it needs outgoing HTTPS, and browsers allow push
  only over HTTPS (or on `localhost`).
  - `PUSH=0`: no push notifications.
  - `VAPID_PUBLIC_KEY` and `VAPID_PRIVATE_KEY` (made on the first start and
    kept in the database): the server's push keys, base64url. With changed
    keys, browsers subscribe again when the app next opens there.
  - `PUSH_SUBJECT` (the first `ALLOWED_ORIGINS` address if it is HTTPS,
    else `https://kallisti.chat`): a `mailto:` or `https:` contact that
    push services see.
- `RECORDING_DIR` (`recordings` next to `DB_PATH`): channel recordings
  (admins and moderators record a voice channel; one Ogg Opus file per
  speaker). Back it up or not: finished recordings are removed after
  `RECORDING_KEEP_DAYS` (7).
- `RECORDING_MAX_MINUTES` (240) and `RECORDING_MAX_MB` (1024): one
  recording stops by itself at either limit.

### Invite-only registration

Admins turn it on in Server settings → Registration (off by default, also
after an upgrade). Then a new account needs an account invitation link from
an admin, and new guests (web and Mumble) are refused. Existing accounts,
their sessions and registered Mumble users keep their access; guest
accounts from before can still get a password. Channel invitations do not
admit new accounts. It needs the built-in Mumble server.

Bots that connect over Mumble (Jukebox, Kallisti TV) count as guests unless
their certificate is registered: register them before the switch goes on
(connected, a SuperUser or admin registers them in a Mumble client, or the
bot registers itself), else they are refused.

### Streams from OBS (WHIP)

Users stream from OBS 30 or newer (or another WHIP encoder) into their voice
channel; it shows like a screen share. Each user makes a stream key in a
voice channel: voice bar → "Go live" → "Stream from OBS…", which also
shows the server address
(`https://<your domain>/api/whip`) and the OBS settings. Off unless
`WHIP_UDP_PORT` is set (`deploy/compose.yml` sets it).

- `WHIP_UDP_PORT` (off): one UDP port for all streams (8189 in the compose
  file). Open it in the firewall. No TURN or STUN server is needed.
- `WHIP_PUBLIC_IP`: the server's public IPv4 address (or a name, resolved at
  the start), sent to OBS as the address to reach. Needed where the server
  does not see it, as in Docker (the compose file uses `DOMAIN`). Behind
  Cloudflare's proxy, set the IP address itself. Unset: the addresses of the
  server's interfaces.
- Only IPv4, only UDP (OBS has no ICE over TCP).
- A stream needs a registered account (no guest accounts), connected to
  voice in a channel where it may speak. A new password or "log out
  everywhere" removes the key. A stream ends when OBS stops, the
  connection fails, or the user leaves the channel or disconnects.
- OBS must send H.264 (packetization-mode 1) and Opus. The server forwards
  the video as it comes: viewers need a browser that decodes H.264, and the
  stream should have no B-frames (x264: `bframes=0` in "x264 Options";
  NVENC, QuickSync, AMF: B-Frames 0), a keyframe every 1 or 2 seconds, and
  at most 4096 pixels per side (larger streams are refused). Pictures above
  8 Mbit/s are dropped; at most 20 streams from OBS at once.

## Metrics

- `METRICS_LISTEN` (none: off): host:port of a listener of its own that
  serves the server's totals at `/metrics`, in the Prometheus text format,
  for Prometheus, Grafana and similar tools. Use another port than
  `LISTEN_PORT`: the web app's port never serves them.

**Keep it private.** It has no login: whoever reaches the port reads the
numbers. Do not publish the port, and do not put it behind the reverse
proxy. There are only totals, never a name, an address or a text, but on a
very small server these say something about people too ("one person in
voice").

The numbers:

- `kallisti_people_online`: people connected, from the web or with a Mumble
  client. An account counts once, whatever its devices; a guest without an
  account once per connection.
- `kallisti_people_in_voice`: those in a voice channel, muted ones too. The
  lobby and text channels do not count.
- `kallisti_streams`: screens and cameras being shared, from browsers and
  OBS. One person can have two.
- `kallisti_messages_total`: chat messages ever stored, deleted ones too. It
  goes on after a restart. On an old database, messages deleted before
  Kallisti kept this count may be missing. A private Mumble text to or from a
  guest without an account is not stored, so it is not in it.
- `kallisti_upload_storage_bytes`: the uploaded files, without previews,
  recordings, emoji and stickers. Updated every minute; missing while it
  cannot be read.
- `kallisti_database_bytes`: the database file with its `-wal` and `-shm`
  files, without backups.
- `kallisti_last_backup_timestamp_seconds`: when the newest finished copy in
  `BACKUP_DIR` was started. Missing while there is none.
- `kallisti_failed_logins_total`: logins with a wrong name, password or
  certificate since the start, by `source`: `web` (the login form) or
  `mumble` (the voice server). Wrong passwords elsewhere (changing it,
  linking a login), QR logins, and tokens and keys do not count. While the
  voice server refuses an address after too many failed logins, a web login
  from there with a Mumble registration counts as `web`, whatever the
  password.
- `kallisti_rate_limited_total`: requests refused since the start because
  too many came in a short time, by `limit`: `accounts` (login, sign-up and
  the like), `chat`, `api` (the agent API and webhooks) and `mumble_login`
  (addresses with too many failed logins on the voice server). Not in it:
  limits on open connections, guest accounts and upload space, slow mode, and
  what the voice server drops.

With an existing Murmur, the numbers of people and streams, `mumble` and
`mumble_login` are missing, and messages are only those Kallisti stores.

Free disk space, memory and CPU are not here: Prometheus's node_exporter
has them.

Without containers, set `METRICS_LISTEN=127.0.0.1:9464` and let a
Prometheus on the same machine read it:

```yaml
scrape_configs:
  - job_name: kallisti
    static_configs:
      - targets: ["127.0.0.1:9464"]
```

With compose, Prometheus runs next to Kallisti and reaches it on their own
network, so there is no `ports:` entry for 9464. Every container on that
network can read it. Save this as
`deploy/compose.metrics.yml` (inline `content` needs Docker Compose 2.23.1
or later):

```yaml
services:
  kallisti:
    environment:
      METRICS_LISTEN: ":9464"
  prometheus:
    image: docker.io/prom/prometheus:v3.17.0
    restart: unless-stopped
    configs:
      - source: prometheus
        target: /etc/prometheus/prometheus.yml
    volumes:
      - prometheus-data:/prometheus
configs:
  prometheus:
    content: |
      scrape_configs:
        - job_name: kallisti
          static_configs:
            - targets: ["kallisti:9464"]
volumes:
  prometheus-data:
```

Then start both and, after a minute, ask Prometheus for a number:

```sh
docker compose -f deploy/compose.yml -f deploy/compose.metrics.yml up -d
docker compose -f deploy/compose.yml -f deploy/compose.metrics.yml exec prometheus \
  promtool query instant http://127.0.0.1:9090 kallisti_people_online
```

## In front of an existing Murmur

- `MUMBLE_HOST`: the Murmur server (this turns the built-in server off).
- `MUMBLE_PORT` (64738).
- `MUMBLE_INSECURE_TLS=1`: accept Murmur's self-signed certificate. The
  server defaults to checking the certificate; `deploy/compose.murmur.yml`
  keeps its earlier default of 1 for common self-signed Murmur setups.
  Set it to 0 in `deploy/.env` when Murmur has a trusted certificate.

## What the server logs about staff changes

Changes by admins and moderators (those of single channels too) write one line
each to the server's log, so that after an incident you can see what was
changed and by whom:

```
2026/12/23 12:50:24 INFO staff change action=delete-webhook by=alice by_id=1 target=webhook:3 channel=2
```

Logged are roles, bans, kicks and time-outs; permissions and private channels;
server and registration settings; invites, webhooks and recovery links; the
logo, emoji and stickers; recordings started or stopped; and other people's
registrations made, renamed or deleted. Not logged: refused requests; muting
and moving people, and clearing their comments or avatars; a temporary
channel's ACL, listen-only and read-only settings; and everyday changes such as
creating, renaming and linking channels, topics, slow mode and pins. A channel
that is private from the start, or a deleted one brought back as private, has no
line. A category made private has one, and so has each later change of who
sees a channel.

Logged too are channels moved or deleted (not temporary ones), categories and
threads deleted, and other people's messages deleted (not in direct chats).

Read the lines with the one that fits your installation:

```sh
docker compose -f deploy/compose.yml logs kallisti | grep 'staff change'
journalctl -u kallisti | grep 'staff change'
kubectl -n <namespace> logs deployment/kallisti -c kallisti | grep 'staff change'
```

- `by_id` is the user's id on the voice server (0: SuperUser). Go by the id:
  names can change or look alike. Without a registration there is `by_session`
  (the connection's number) instead.
- `saved=false`: the change works but could not be written to the database,
  and may be gone after a restart.
- `action=delete-account` with `registered=true`: the account is deleted, but
  its registration on the voice server could not be.
- A text channel has two numbers: its own (`channel`) and that of its voice
  server channel (`voice`), which lines about permissions use.
- The lines hold no tokens, addresses, message texts or ban reasons, and name
  channels only by number. They do hold user names and who was banned: treat
  the log as you treat the user list. Docker, the journal or the cluster
  decides how long it is kept.
- Two changes made in the same moment can be logged in the other order.
- With an existing Murmur, changes made in Murmur are in Murmur's own log.

## Development

- `VITE_PROXY_URL` (web client, build time): the WebSocket address of another
  server (`wss://host/ws`); the API address comes from it.

## Private-room media experiment

Without it, anyone with a file's link can load the file. With
`EXPERIMENTAL_PRIVATE_ROOM_MEDIA=1`, a room's files (originals, previews,
downloads) follow the room's current access, as its chat does. Threads follow
their channel. Files of public rooms stay readable by everyone; files in
direct messages keep their old rule (anyone with the link).

Enable it in the server environment and restart: in Compose,
`EXPERIMENTAL_PRIVATE_ROOM_MEDIA=1` in `deploy/.env` (or in the `kallisti`
service's `environment`), then `docker compose up -d` with your usual Compose files
(`docker compose restart` does not apply environment changes); in the Helm
chart, `experimentalPrivateRoomMedia: true`. It
needs the built-in Mumble server: with `MUMBLE_HOST` the server does not start.
Turn it off and restart, and file links are public again.

How it works:

- The server gives file links only to a chat's readers, in its messages.
  These links are signed and work for a day (24 to 25 hours), with no session,
  as Discord's. So the web client, the desktop and Android apps, other servers'
  tabs and Mumble clients (links in their chat) all load the files. A client
  that stays open asks for fresh links before they expire.
- A link copied out of the chat works for anyone until it expires. A member
  removed from the room also keeps the links they have until then.
- A link without a signature (an old one, or a copied link without its query)
  works for a browser logged in to this server whose account may read the
  room. Otherwise the answer is 404, the same as for a file that does not
  exist.
- Files not yet sent have no room: 404 (the composer shows its own previews).

Without signed links (`PRIVATE_ROOM_MEDIA_NO_SIGNED_LINKS=1`, Helm
`privateRoomMediaNoSignedLinks: true`): messages carry plain links, and every
file request needs a browser logged in to this server whose account may read
the room. No link works outside the chat, not even for a day. The price: the
desktop and Android apps, other servers' tabs and Mumble clients show the files
of private rooms as broken (their pictures and videos send no session), and
each request checks the session and the room again (no browser cache).

Caches: a signed link's file may stay in the reader's browser cache
(`private`); other answers are `private, no-store`. The server's link previews
show no picture from such answers. Files that were served before the setting
was on may still be in shared caches (one year, `public`): enabling it cannot
take those back.
