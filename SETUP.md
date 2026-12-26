# AgentRQ Self-Hosting Setup Guide

> Agent-friendly guide for setting up AgentRQ locally using Docker.
> Source: [Self-Hosting Docs](https://agentrq.com/docs/howto-self-hosting)

---

## Prerequisites

| Requirement | Details |
|---|---|
| **Docker** | Only runtime dependency. Install from [docs.docker.com/get-docker](https://docs.docker.com/get-docker/) |
| **Google OAuth2 credentials** | Client ID + Client Secret from [Google Cloud Console](https://console.cloud.google.com/apis/credentials) |
| **Domain or localhost** | `http://localhost` for local dev; a public domain for production |

---

## Quick Start (Development / Local)

### 1. Pull the image

```bash
docker pull agentrq/agentrq:latest
```

### 2. Create the `.env` file

Create a `.env` file in your working directory:

```env
# ── App ──────────────────────────────────────────────────
ENV=production
PORT=2026
AGENTRQ_BASE_URL=http://localhost:2026
AGENTRQ_DOMAIN=localhost

# ── TLS ──────────────────────────────────────────────────
# Disabled for local dev
AGENTRQ_SSL_ENABLED=false
AGENTRQ_SSL_LETSENCRYPT_EMAIL=
AGENTRQ_SSL_CACHE_DIR=/_certs

# ── Database: SQLite (default, zero setup) ───────────────
AGENTRQ_SQLITE_ENABLED=true
AGENTRQ_SQLITE_DSN=./_storage/agentrq.db

# ── Database: PostgreSQL (disabled for local dev) ────────
AGENTRQ_POSTGRES_ENABLED=false
AGENTRQ_POSTGRES_HOST=localhost
AGENTRQ_POSTGRES_PORT=5432
AGENTRQ_POSTGRES_USER=postgres
AGENTRQ_POSTGRES_PASSWORD=yourpassword
AGENTRQ_POSTGRES_DBNAME=agentrq

# ── Authentication ───────────────────────────────────────
# Signs people's sessions, and what agents and MCP clients hold. Read at the
# first start only. Make one of your own: openssl rand -hex 32
AGENTRQ_AUTH_JWT_SECRET=
# Encrypts the secrets the server stores (AES-256-GCM). Must be exactly 32 bytes:
# openssl rand -hex 16. A new server does not start without one.
# CRITICAL: Do not just change it once the server has run: it then refuses to
# start. To change it, follow docs/ENCRYPTION_KEY.md.
# Up to v0.28.2 it is named AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY.
# Make one: openssl rand -hex 16
AGENTRQ_SECRETS_ENCRYPTION_KEY=
# Root sign-in. Before v0.31.0 it is off unless this is true, and hides the Google
# button: turn it off at /admin/config, under Auth, once Google works. Newer
# servers have it on anyway unless an add-on signs people in. Read once.
AGENTRQ_AUTH_ROOT_LOGIN_ENABLED=true
# Signs in as root and to /admin/login. Make one of your own: openssl rand -hex 24
AGENTRQ_AUTH_ROOT_ACCESS_TOKEN=

# ── Google OAuth2 ────────────────────────────────────────
AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID=
AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET=

# ── SMTP (optional) ─────────────────────────────────────
AGENTRQ_SMTP_ENABLED=false
AGENTRQ_SMTP_HOST=smtp.example.com
AGENTRQ_SMTP_PORT=587
AGENTRQ_SMTP_USERNAME=user@example.com
AGENTRQ_SMTP_PASSWORD=yourpassword
AGENTRQ_SMTP_FROM=AgentRQ <no-reply@example.com>

# ── Slack (optional) ────────────────────────────────────
AGENTRQ_SLACK_ENABLED=false
AGENTRQ_SLACK_CLIENT_ID=your-slack-client-id
AGENTRQ_SLACK_CLIENT_SECRET=your-slack-client-secret
AGENTRQ_SLACK_SIGNING_SECRET=your-slack-signing-secret
AGENTRQ_SLACK_APP_ID=your-slack-app-id

# ── Web Push Notifications / PWA (optional) ──────────────
# Generate keys: npx web-push generate-vapid-keys
AGENTRQ_WEBPUSH_VAPID_PUBLIC_KEY=
AGENTRQ_WEBPUSH_VAPID_PRIVATE_KEY=
AGENTRQ_WEBPUSH_SUBSCRIBER=mailto:hi@example.com

# ── DDoS Protection ─────────────────────────────────────
AGENTRQ_DDOS_ENABLED=true
AGENTRQ_DDOS_MAX_REQ_PER_SEC=200
AGENTRQ_DDOS_BLOCK_DURATION=1m

# ── Rate Limiting ───────────────────────────────────────
AGENTRQ_RATELIMIT_ENABLED=true
AGENTRQ_RATELIMIT_MAX_PER_IP=1200
AGENTRQ_RATELIMIT_MAX_PER_USER=600
AGENTRQ_RATELIMIT_WINDOW=60s
AGENTRQ_TRUSTED_PROXIES=
AGENTRQ_CLIENT_IP_HEADER=X-Real-IP
```

### 3. Create storage directory and run

```bash
mkdir -p _storage
# The server's user (uid 65534) alone: it holds the database.
sudo chown 65534:65534 _storage && sudo chmod 0700 _storage
docker run -d \
    --name agentrq \
    --restart unless-stopped \
    -p 2026:2026 \
    --env-file .env \
    -v ./_storage:/_storage \
    agentrq/agentrq:latest
```

### 4. Verify

```bash
# Check container is running
docker ps --filter name=agentrq

# Check logs
docker logs agentrq

# Open in browser
open http://localhost:2026  # macOS
# or: xdg-open http://localhost:2026  # Linux
```

AgentRQ is now running at **http://localhost:2026**.

### Without Docker: the single binary

Every release after v0.12.1 attaches the server as one file per platform, with the web app built in: `agentrq_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows). It takes the same environment variables as the image and keeps its data in `./_storage`, which it creates:

```bash
tar -xzf agentrq_*_linux_amd64.tar.gz && cd agentrq_*_linux_amd64
set -a && . ../.env && set +a
./agentrq
```

---

## Production Setup

### Differences from local dev

| Setting | Local Dev | Production |
|---|---|---|
| `AGENTRQ_BASE_URL` | `http://localhost` | `https://app.your-domain.com` |
| `AGENTRQ_DOMAIN` | `localhost` | `your-domain.com` |
| `AGENTRQ_SSL_ENABLED` | `false` | `true` |
| `AGENTRQ_SSL_LETSENCRYPT_EMAIL` | (empty) | `you@example.com` |
| `AGENTRQ_AUTH_ROOT_LOGIN_ENABLED` (with a sign-in add-on) | `true` | `false` |
| Database | SQLite | PostgreSQL recommended |

### Production `.env` changes

```env
# ── App ──────────────────────────────────────────────────
ENV=production
PORT=80
AGENTRQ_BASE_URL=https://app.your-domain.com
AGENTRQ_DOMAIN=your-domain.com

# ── TLS (built-in Let's Encrypt) ─────────────────────────
AGENTRQ_SSL_ENABLED=true
AGENTRQ_SSL_LETSENCRYPT_EMAIL=you@example.com
AGENTRQ_SSL_CACHE_DIR=/_certs
# Optional: share certificates through a private bucket of their own
AGENTRQ_SSL_S3_ENABLED=false
AGENTRQ_SSL_S3_ENDPOINT=
AGENTRQ_SSL_S3_ACCESS_KEY=
AGENTRQ_SSL_S3_SECRET_ACCESS_KEY=
AGENTRQ_SSL_S3_REGION=us-east-1
AGENTRQ_SSL_S3_BUCKET=

# ── Database: PostgreSQL (recommended for production) ────
AGENTRQ_SQLITE_ENABLED=false
AGENTRQ_POSTGRES_ENABLED=true
AGENTRQ_POSTGRES_HOST=your-postgres-host
AGENTRQ_POSTGRES_PORT=5432
AGENTRQ_POSTGRES_USER=postgres
AGENTRQ_POSTGRES_PASSWORD=your-secure-password
AGENTRQ_POSTGRES_DBNAME=agentrq
# Over a network, only connect over TLS, checking the server's certificate
AGENTRQ_POSTGRES_SSL_MODE=verify-full
AGENTRQ_POSTGRES_SSL_ROOT_CERT=/path/to/ca.pem

# ── Authentication ───────────────────────────────────────
# Another than the local one. Make one of your own: openssl rand -hex 32
AGENTRQ_AUTH_JWT_SECRET=
# Counts only while an add-on signs people in (before v0.31.0, always). Read at
# the first start only: later, change Root login enabled at /admin/config,
# under Auth, and restart.
AGENTRQ_AUTH_ROOT_LOGIN_ENABLED=false
# Signs in to /admin/login too. Make one of your own: openssl rand -hex 24
AGENTRQ_AUTH_ROOT_ACCESS_TOKEN=
```

### Production docker run (with TLS)

```bash
mkdir -p _storage _certs
# The server's user (uid 65534) alone: they hold the database and the TLS key.
sudo chown 65534:65534 _storage _certs && sudo chmod 0700 _storage _certs
docker run -d \
    --name agentrq \
    --restart unless-stopped \
    -p 80:80 -p 443:443 \
    --env-file .env \
    -v ./_storage:/_storage \
    -v ./_certs:/_certs \
    agentrq/agentrq:latest
```

> **Note:** `app.<domain>` and `mcp.<domain>` must both point at this server, with ports 80 and 443 reachable from the internet: Let's Encrypt checks each name over port 80 (HTTP-01), when the certificate is first obtained and at every renewal.

> **Regions.** To run several deployments that people choose between at sign-up, each with its own database, see [Regions](docs/SETUP_PRODUCTION.md#regions-optional). Each region is set up as its own server, at `<region>.app.<domain>` and `<region>.mcp.<domain>`.

---

## Google OAuth2 Setup

> **Changing in the next minor release.** Signing in with Google, GitHub and other providers moves to AgentRQ Pro. After it, a server without AgentRQ Pro signs in with the root access token only, to a root account of its own. The upgrade turns that sign-in on by itself. Set a strong AGENTRQ_AUTH_ROOT_ACCESS_TOKEN of your own first: without one nobody can sign in. Accounts and their data stay in the database. To keep everyone signing in, move to AgentRQ Pro before that upgrade. A server that already has AgentRQ Pro turns on its sign-in add-on before that upgrade. To get AgentRQ Pro, email [hi@agentrq.com](mailto:hi@agentrq.com). The admin sign-in's own provider, MCP sign-in and agents are not affected. A server with a provider set logs this at each start.

Optional: the root access token signs you in without it. To add Google:

1. Go to [Google Cloud Console → APIs & Services → Credentials](https://console.cloud.google.com/apis/credentials)
2. Click **+ Create Credentials** → **OAuth 2.0 Client ID**
3. Application type: **Web application**
4. Add **Authorized Redirect URI**:
   - Production: `https://app.your-domain.com/api/v1/auth/google/callback`
   - With [regions](docs/SETUP_PRODUCTION.md#regions-optional), one for each region, `https://<region>.app.your-domain.com/api/v1/auth/google/callback`, and the production one above as well for the home region, where a sign-in started at `app.your-domain.com` finishes
   - Local dev: `http://localhost:2026/api/v1/auth/google/callback`

   The Auth tab of `/admin/config` shows the exact callback URL of the server you are signed in to.
5. Click **Create** — copy the Client ID and Client Secret into your `.env`:
   - `AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID=<Client ID>`
   - `AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET=<Client Secret>`

> Google allows multiple redirect URIs per credential, so you can use the same credential for both local and production.

---

## Web Push Notifications (PWA)

AgentRQ is a PWA and can send native push notifications to your device when agents create tasks, update task status, or reply. This is optional — the app works fully without it.

### 1. Generate VAPID keys

VAPID keys identify your server to push services (Google, Apple, Mozilla). Generate them once:

```bash
npx web-push generate-vapid-keys
```

Output:
```
Public Key:
BEl62iUYgUivxIkv69yViEuiBIa-Ib9-SkvMeAtA3LFgDzkrxZJjSgSnfckjBJuBkr3qBUYIHBQFLXYp5Nksh8U

Private Key:
UUxI4O8-FbRouAevSmBQ6co-ocp-k_2Wah5mfWFkQ58
```

Keep the **Private Key** secret — treat it like a password.

### 2. Add to your `.env`

```env
AGENTRQ_WEBPUSH_VAPID_PUBLIC_KEY=<Public Key from above>
AGENTRQ_WEBPUSH_VAPID_PRIVATE_KEY=<Private Key from above>
# Contact URI sent to push services (mailto: or https:). Required by VAPID spec.
AGENTRQ_WEBPUSH_SUBSCRIBER=mailto:hi@example.com
```

### 3. How it works

Once configured, users visiting the site will be prompted to allow notifications. Each device subscribes per workspace — notifications only arrive for workspaces the user subscribed to on that device.

**Notification types** users receive:
| Event | Title format |
|---|---|
| Agent opens a new task | `New task: <title>` |
| Agent changes task status | `Task COMPLETED: <title>` |
| Agent sends a reply | `Reply on: <title>` (body = first 100 chars of reply) |

> If `AGENTRQ_WEBPUSH_VAPID_PUBLIC_KEY` is not set, push notifications are silently disabled — no errors, no prompts.

---

## Starting an Agent

Agents run on a **machine**: a computer running `agentrqd`, the AgentRQ daemon. Sign in to your AgentRQ instance and create a workspace. Then open **Machines**, click **Add machine**, and run the two commands it shows on the computer that should run the agent, as yourself (never root). The enroll command already names your server:

```bash
curl -fsSL https://agentrq.com/install-agentrqd.sh | sh
agentrqd enroll --server https://your-agentrq-server --code ABCD-EFGH
```

The code works once and expires in minutes. When the machine is online, start the agent from the workspace's page. `agentrqd` writes the agent's MCP config into its working directory, so there is nothing to copy.

Every workspace has the same MCP URL, `https://mcp.your-domain.com/mcp/workspace` (`http://localhost:2026/mcp/workspace` for local dev), and the token says which workspace the agent works in.

See [docs/DAEMON.md](docs/DAEMON.md) for Windows, running at boot, and what enrolling a machine allows.

---

## Common Operations

```bash
# Stop
docker stop agentrq

# Start (after stop)
docker start agentrq

# Restart
docker restart agentrq

# Remove container
docker stop agentrq && docker rm agentrq

# Update to latest version
docker stop agentrq && docker rm agentrq
docker pull agentrq/agentrq:latest
# Then re-run the docker run command above

# View logs (follow mode)
docker logs -f agentrq

# View last 100 lines
docker logs --tail 100 agentrq
```

---

## Database Notes

| | SQLite | PostgreSQL |
|---|---|---|
| **Setup** | Zero config, default | Requires external Postgres instance |
| **Best for** | Personal use, small teams | Multi-user teams, high concurrency |
| **Storage** | Single file at `_storage/agentrq.db` | External database server |
| **Backups** | Copy the `_storage/` directory | Use `pg_dump` or managed backups |
| **Schema** | Auto-migrated on startup | Auto-migrated on startup |

### Important

- **File attachments** are stored in `_storage/` regardless of database choice — always back up this directory.
- **`AGENTRQ_AUTH_JWT_SECRET`** signs people's sessions, and what agents and MCP clients hold. It is read at the first start only, and a new server does not start on a blank value or an example from a guide: make one with `openssl rand -hex 32`. To change it later, see [Replace a secret](docs/SETUP_PRODUCTION.md#replace-a-secret).
- **`AGENTRQ_SECRETS_ENCRYPTION_KEY`** encrypts the secrets the server stores, via AES-256-GCM: its settings, and the Slack, GitLab and webhook credentials. Must be exactly 32 bytes: a new server does not start on a blank one or an example from a guide, so make one with `openssl rand -hex 16`. A server that has already run starts as before, and says so if it has no key of its own; give it one with `rekey`. **Do not just replace it once the server has run: the stored settings become unreadable and the server refuses to start.** To change it, see [Change the encryption key](docs/ENCRYPTION_KEY.md). Back it up, apart from the database: a backup of the database can't be read without it. It was named `AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY` up to v0.28.2; later releases still accept that name, so to rename it, keep the same value.
- **Never commit `.env`** to version control — it contains secrets. Add it to `.gitignore`.

---

## Environment Variable Reference

| Variable | Required | Default | Description |
|---|---|---|---|
| `ENV` | Yes | `production` | Environment mode |
| `PORT` | Yes | `3000` | HTTP listen port |
| `AGENTRQ_BASE_URL` | Yes | — | Full public URL (e.g. `https://app.your-domain.com`) |
| `AGENTRQ_DOMAIN` | Yes | — | Domain without protocol (e.g. `your-domain.com`) |
| `AGENTRQ_BASE_PATH` | No | — | Base path prefix when behind a reverse proxy (e.g., `/abc/def`) |
| `AGENTRQ_PROXY_DOMAIN` | No | — | Public domain name of the reverse proxy (e.g., `example.com`) |
| `AGENTRQ_APP_ALLOWED_HOSTS` | No | — | Other hosts the web app is served at, comma separated (e.g., `192.168.1.5,*.example.com`) |
| `AGENTRQ_COOKIE_SECURE` | No | — | Force cookie Secure flag for TLS-terminating proxies (`true`/`false`) |
| `AGENTRQ_MCP_HOST` | No | — | The MCP servers' host in full; `AGENTRQ_BASE_URL`'s host puts the app and MCP on [one host](docs/SETUP_PRODUCTION.md#one-host-for-the-app-and-mcp). Regions are off with it; empty keeps `mcp.<domain>` |
| `AGENTRQ_REGION` | No | — | This server's [region](docs/SETUP_PRODUCTION.md#regions-optional), such as `us`. Can't change once the region has accounts |
| `AGENTRQ_REGION_HOME` | No | `false` | `true` in the one region that also answers at `app.<domain>` and `mcp.<domain>` |
| `AGENTRQ_SSL_ENABLED` | No | `false` | Enable built-in TLS via Let's Encrypt |
| `AGENTRQ_SSL_LETSENCRYPT_EMAIL` | If TLS | — | Email for Let's Encrypt registration |
| `AGENTRQ_SSL_CACHE_DIR` | No | `/_certs` | Directory for TLS certificate cache |
| `AGENTRQ_SSL_S3_ENABLED` | No | `false` | Share certificates through a private bucket of their own, separate from `AGENTRQ_S3_*` |
| `AGENTRQ_SSL_S3_ENDPOINT` | If SSL S3 | — | Certificate bucket's S3 endpoint |
| `AGENTRQ_SSL_S3_ACCESS_KEY` | If SSL S3 | — | Certificate bucket's access key id |
| `AGENTRQ_SSL_S3_SECRET_ACCESS_KEY` | If SSL S3 | — | Certificate bucket's secret access key |
| `AGENTRQ_SSL_S3_REGION` | No | `us-east-1` | Certificate bucket's region |
| `AGENTRQ_SSL_S3_BUCKET` | If SSL S3 | — | Certificate bucket's name |
| `AGENTRQ_SQLITE_ENABLED` | No | `true` | Use SQLite as database backend |
| `AGENTRQ_SQLITE_DSN` | If SQLite | `./_storage/agentrq.db` | Path to SQLite database file |
| `AGENTRQ_POSTGRES_ENABLED` | No | `false` | Use PostgreSQL as database backend. If it does not answer, startup retries for about 1.5 minutes, then fails; it never falls back to SQLite |
| `AGENTRQ_POSTGRES_HOST` | If Postgres | — | PostgreSQL host |
| `AGENTRQ_POSTGRES_PORT` | If Postgres | `5432` | PostgreSQL port |
| `AGENTRQ_POSTGRES_USER` | If Postgres | — | PostgreSQL user |
| `AGENTRQ_POSTGRES_PASSWORD` | If Postgres | — | PostgreSQL password |
| `AGENTRQ_POSTGRES_DBNAME` | If Postgres | `agentrq` | PostgreSQL database name |
| `AGENTRQ_POSTGRES_SSL_MODE` | No | `disable` | TLS to PostgreSQL: `disable`, `require` (TLS, any certificate), `verify-ca` or `verify-full` (TLS, and the certificate checked; `verify-full` also checks the host name). A bad value stops startup |
| `AGENTRQ_POSTGRES_SSL_ROOT_CERT` | No | — | CA file to check the server's certificate with; empty uses the system's CAs |
| `AGENTRQ_AUTH_JWT_SECRET` | Yes | — | Signs people's sessions and what agents and MCP clients hold: `openssl rand -hex 32`. Read at the first start only |
| `AGENTRQ_SECRETS_ENCRYPTION_KEY` | Yes | — | AES-256-GCM key for the secrets the server stores (exactly 32 bytes; [change it with `rekey`](docs/ENCRYPTION_KEY.md)). `AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY` up to v0.28.2 |
| `AGENTRQ_AUTH_ROOT_LOGIN_ENABLED` | No | `false` | Counts only while an add-on signs people in: without one, root sign-in is always on (before v0.31.0 it counts always). After a wrong token its address waits 10 minutes: behind a proxy, set `AGENTRQ_TRUSTED_PROXIES`, or everyone waits. Read at the first start only: after it, change **Root login enabled** at `/admin/config`, under Auth, and restart |
| `AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` | Yes | — | Signs in as root, and to the admin pages. Both stay closed until it is a value of your own, such as one from `openssl rand -hex 24`; an example from a guide does not count |
| `AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID` | No | — | Google OAuth2 Client ID |
| `AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET` | No | — | Google OAuth2 Client Secret |
| `AGENTRQ_SMTP_ENABLED` | No | `false` | Enable email notifications |
| `AGENTRQ_SMTP_HOST` | If SMTP | — | SMTP server host |
| `AGENTRQ_SMTP_PORT` | If SMTP | `587` | SMTP server port |
| `AGENTRQ_SMTP_USERNAME` | If SMTP | — | SMTP username |
| `AGENTRQ_SMTP_PASSWORD` | If SMTP | — | SMTP password |
| `AGENTRQ_SMTP_FROM` | If SMTP | — | From address for emails |
| `AGENTRQ_SLACK_ENABLED` | No | `false` | Enable Slack integration |
| `AGENTRQ_SLACK_CLIENT_ID` | If Slack | — | Slack app Client ID |
| `AGENTRQ_SLACK_CLIENT_SECRET` | If Slack | — | Slack app Client Secret |
| `AGENTRQ_SLACK_SIGNING_SECRET` | If Slack | — | Slack app Signing Secret |
| `AGENTRQ_SLACK_APP_ID` | If Slack | — | Slack App ID |
| `AGENTRQ_WEBPUSH_VAPID_PUBLIC_KEY` | No | — | VAPID public key for Web Push (enables push notifications when set) |
| `AGENTRQ_WEBPUSH_VAPID_PRIVATE_KEY` | No | — | VAPID private key for Web Push (keep secret) |
| `AGENTRQ_WEBPUSH_SUBSCRIBER` | No | `mailto:hi@example.com` | Contact URI sent to push services (required by VAPID spec) |
| `AGENTRQ_DDOS_ENABLED` | No | `true` | Enable DDoS protection |
| `AGENTRQ_DDOS_MAX_REQ_PER_SEC` | No | `200` | Max requests per second per address before blocking |
| `AGENTRQ_DDOS_BLOCK_DURATION` | No | `1m` | How long to block offending IPs |
| `AGENTRQ_RATELIMIT_ENABLED` | No | `true` | Enable rate limiting |
| `AGENTRQ_RATELIMIT_MAX_PER_IP` | No | `1200` | Max requests per window per IP |
| `AGENTRQ_RATELIMIT_MAX_PER_USER` | No | `600` | Max requests per window per user |
| `AGENTRQ_RATELIMIT_WINDOW` | No | `60s` | Rate limit window duration |
| `AGENTRQ_TRUSTED_PROXIES` | No | *(empty)* | Proxies whose client-address header is believed, as comma-separated CIDRs or addresses. Empty believes none, and every client is the address that connected |
| `AGENTRQ_CLIENT_IP_HEADER` | No | `X-Real-IP` | The header a trusted proxy names the client in: `X-Real-IP`, `X-Forwarded-For` (read from the right) or `CF-Connecting-IP` |
