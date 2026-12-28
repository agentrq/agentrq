# AgentRQ Docker Image

AgentRQ is a task manager and orchestrator for AI agents, built on the Model Context Protocol (MCP). This image runs the full stack — Go backend API + Vue.js frontend — in a single, minimal container.

## Quick Start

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

Open **http://localhost:2026** in your browser.

## Tags

| Tag | Description |
|---|---|
| `latest` | Most recent build from `main` |
| `<git-sha>` | Immutable build pinned to a specific commit |

## Environment Variables

### Required

| Variable | Description |
|---|---|
| `AGENTRQ_BASE_URL` | Full public URL (e.g. `http://localhost:2026` or `https://app.your-domain.com`) |
| `AGENTRQ_DOMAIN` | Domain without protocol (e.g. `localhost` or `your-domain.com`) |
| `AGENTRQ_BASE_PATH` | Base path prefix when behind a reverse proxy (e.g., `/abc/def`) |
| `AGENTRQ_PROXY_DOMAIN` | Public domain name of the reverse proxy (e.g., `example.com`) |
| `AGENTRQ_APP_ALLOWED_HOSTS` | Optional. Other hosts the web app is served at, comma separated (e.g., `192.168.1.5,*.example.com`) |
| `AGENTRQ_APP_TERMS_URL` | Optional. The https address of your terms of service. The sign-in and sign-up pages then say that whoever goes on agrees to them |
| `AGENTRQ_APP_PRIVACY_URL` | Optional. The https address of your privacy policy, named together with the terms |
| `AGENTRQ_COOKIE_SECURE` | Force cookie Secure flag for TLS-terminating proxies (`true`/`false`) |
| `AGENTRQ_MCP_HOST` | Optional. The MCP servers' host in full. `AGENTRQ_BASE_URL`'s host serves the app and MCP on one host (`/mcp`, `/mcp/workspace`); another host answers MCP at every path. Regions are off with it; empty keeps `mcp.<domain>`. See [One host for the app and MCP](https://github.com/agentrq/agentrq/blob/main/docs/SETUP_PRODUCTION.md#one-host-for-the-app-and-mcp) |
| `AGENTRQ_REGION` | Optional. This server's region, such as `us`: it is then served at `us.app.<domain>` and `us.mcp.<domain>`; leave `AGENTRQ_BASE_URL` unset. See [Regions](https://github.com/agentrq/agentrq/blob/main/docs/SETUP_PRODUCTION.md#regions-optional) |
| `AGENTRQ_REGION_HOME` | Optional. `true` in the one region that also answers at `app.<domain>` and `mcp.<domain>` |
| `AGENTRQ_AUTH_JWT_SECRET` | Signs people's sessions and what agents and MCP clients hold. Make one of your own with `openssl rand -hex 32`: a new server does not start without one |
| `AGENTRQ_SECRETS_ENCRYPTION_KEY` | AES-256-GCM key for the secrets the server stores — must be **exactly 32 bytes**, from `openssl rand -hex 16`: a new server does not start without one; [change it with `rekey`](https://github.com/agentrq/agentrq/blob/main/docs/ENCRYPTION_KEY.md) |

> **Signing in with Google, GitHub and other providers** is part of [AgentRQ Pro](https://github.com/agentrq/agentrq-pro) from v0.31.0: without it, a server signs in with the root access token only, so set `AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` to a secret of your own before upgrading. Upgrading a server whose people signed in with a provider deletes nothing: their accounts and data stay, and their agents and tokens go on working. Until they can sign in again they get no email or push notifications, and root, an account of its own, does not see their work, even where you were the only person on the server. To sign them in again, run the agentrq-pro image, add a Pro license and set `AGENTRQ_AUTHN_ENABLED=true`. To do without it, stay on v0.30.0: a server already upgraded can go back to it. To get AgentRQ Pro, email [license@agentrq.com](mailto:license@agentrq.com). The admin sign-in's own provider is not affected. Tokens MCP clients already hold keep working; connecting a new one takes a sign-in, so for anyone but root it needs the add-on too.

### Optional — TLS (built-in Let's Encrypt)

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_SSL_ENABLED` | `false` | Enable built-in TLS. `app.<domain>` and `mcp.<domain>` must reach port 80 from the internet |
| `AGENTRQ_SSL_LETSENCRYPT_EMAIL` | — | Email for certificate registration |
| `AGENTRQ_SSL_CACHE_DIR` | `/_certs` | Directory for TLS certificate cache |
| `AGENTRQ_SSL_S3_ENABLED` | `false` | Share certificates through a private bucket of their own (see docs/SETUP_PRODUCTION.md) |
| `AGENTRQ_SSL_S3_ENDPOINT` | — | Certificate bucket's S3 endpoint |
| `AGENTRQ_SSL_S3_ACCESS_KEY` | — | Certificate bucket's access key id |
| `AGENTRQ_SSL_S3_SECRET_ACCESS_KEY` | — | Certificate bucket's secret access key |
| `AGENTRQ_SSL_S3_REGION` | `us-east-1` | Certificate bucket's region |
| `AGENTRQ_SSL_S3_BUCKET` | — | Certificate bucket's name, required when enabled |

### Optional — Database

SQLite is used by default (zero config). Switch to PostgreSQL for production workloads.

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_SQLITE_ENABLED` | `true` | Use SQLite |
| `AGENTRQ_SQLITE_DSN` | `./_storage/agentrq.db` | SQLite file path |
| `AGENTRQ_POSTGRES_ENABLED` | `false` | Use PostgreSQL. If it does not answer, startup retries for about 1.5 minutes, then fails; it never falls back to SQLite |
| `AGENTRQ_POSTGRES_HOST` | — | PostgreSQL host |
| `AGENTRQ_POSTGRES_PORT` | `5432` | PostgreSQL port |
| `AGENTRQ_POSTGRES_USER` | — | PostgreSQL user |
| `AGENTRQ_POSTGRES_PASSWORD` | — | PostgreSQL password |
| `AGENTRQ_POSTGRES_DBNAME` | `agentrq` | PostgreSQL database name |
| `AGENTRQ_POSTGRES_SSL_MODE` | `disable` | TLS to PostgreSQL: `disable`, `require` (TLS, any certificate), `verify-ca` or `verify-full` (TLS, and the certificate checked; `verify-full` also checks the host name). A bad value stops startup |
| `AGENTRQ_POSTGRES_SSL_ROOT_CERT` | — | CA file to check the server's certificate with; empty uses the system's CAs |
| `AGENTRQ_POSTGRES_MAX_OPEN_CONNS` | `100` | The most connections one server's pool opens, at least `1`. [Sizing it](docs/SETUP_PRODUCTION.md#sizing-the-connection-pool) |
| `AGENTRQ_POSTGRES_MAX_IDLE_CONNS` | `10` | How many the pool keeps open while idle: never more than the open limit, and unset it follows a smaller one. A wrong value of either stops startup |

### Optional — SMTP

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_SMTP_ENABLED` | `false` | Enable email notifications |
| `AGENTRQ_SMTP_HOST` | — | SMTP host |
| `AGENTRQ_SMTP_PORT` | `587` | SMTP port |
| `AGENTRQ_SMTP_USERNAME` | — | SMTP username |
| `AGENTRQ_SMTP_PASSWORD` | — | SMTP password |
| `AGENTRQ_SMTP_FROM` | — | From address |

### Optional — Web Push Notifications (PWA)

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_WEBPUSH_VAPID_PUBLIC_KEY` | — | VAPID public key — enables push when set |
| `AGENTRQ_WEBPUSH_VAPID_PRIVATE_KEY` | — | VAPID private key (keep secret) |
| `AGENTRQ_WEBPUSH_SUBSCRIBER` | `mailto:hi@example.com` | Contact URI required by VAPID spec |

Generate VAPID keys with: `npx web-push generate-vapid-keys`

### Optional — Slack

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_SLACK_ENABLED` | `false` | Enable Slack integration |
| `AGENTRQ_SLACK_CLIENT_ID` | — | Slack app Client ID |
| `AGENTRQ_SLACK_CLIENT_SECRET` | — | Slack app Client Secret |
| `AGENTRQ_SLACK_SIGNING_SECRET` | — | Slack app Signing Secret |
| `AGENTRQ_SLACK_APP_ID` | — | Slack App ID |

## Volumes

| Path | Description |
|---|---|
| `/_storage` | SQLite database and file attachments — **always back this up** |
| `/_certs` | TLS certificate cache (only needed when `AGENTRQ_SSL_ENABLED=true`) |

## Ports

| Port | Description |
|---|---|
| `80` | HTTP (production with TLS) |
| `443` | HTTPS (production with TLS) |
| `2026` | HTTP (local dev default) |
| `3000` | HTTP (internal default, override with `PORT`) |

## Example `.env`

```env
ENV=production
PORT=2026
AGENTRQ_BASE_URL=http://localhost:2026
AGENTRQ_DOMAIN=localhost

AGENTRQ_SSL_ENABLED=false

AGENTRQ_SQLITE_ENABLED=true
AGENTRQ_SQLITE_DSN=./_storage/agentrq.db

# Make one of your own: openssl rand -hex 32
AGENTRQ_AUTH_JWT_SECRET=
# Make one: openssl rand -hex 16. A new server does not start without one
AGENTRQ_SECRETS_ENCRYPTION_KEY=
# Root sign-in. Images before v0.31.0 leave it off unless this is true; newer ones
# have it on anyway unless an add-on signs people in. Read once.
AGENTRQ_AUTH_ROOT_LOGIN_ENABLED=true
# Signs in as root and to /admin/login. Make one of your own: openssl rand -hex 24
AGENTRQ_AUTH_ROOT_ACCESS_TOKEN=
```

## Production (with TLS)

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

Set `AGENTRQ_SSL_ENABLED=true`, `AGENTRQ_DOMAIN=your-domain.com`, `AGENTRQ_BASE_URL=https://app.your-domain.com`, and `AGENTRQ_SSL_LETSENCRYPT_EMAIL=you@example.com` in your `.env`.

## Reverse Proxy (Path constraint & TLS termination)

If deploying behind a reverse proxy that enforces a path constraint (e.g. `https://example.com/abc/def/`):

1. Set `AGENTRQ_BASE_PATH=/abc/def` in your `.env`.
2. Set `AGENTRQ_BASE_URL=https://example.com/abc/def` in your `.env`.
3. Set `AGENTRQ_PROXY_DOMAIN=example.com` in your `.env` (this allows requests matching the proxy host to pass through validation).
4. If the proxy terminates SSL (AgentRQ runs on HTTP but proxy handles TLS), set `AGENTRQ_COOKIE_SECURE=true` to keep cookies secure.
5. Simply run the standard pre-built image (e.g. `agentrq/agentrq:latest`) — base path injection and relative asset paths are resolved dynamically at runtime!

## Full Setup Guide

See [SETUP.md](https://github.com/agentrq/agentrq/blob/main/SETUP.md) for the complete self-hosting guide including production configuration and MCP client connection instructions.

## Source

[github.com/agentrq/agentrq](https://github.com/agentrq/agentrq) — AGPL-3.0-only
