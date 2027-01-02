# AgentRQ Production Deployment

> **For deploying AgentRQ in production with high availability and security.**

## Pre-Deployment Checklist

- [ ] Public domain registered and DNS configured
- [ ] PostgreSQL database (external or Docker Compose service)
- [ ] Backup strategy planned
- [ ] Ports 80 and 443 of the server reachable from the internet (it obtains its own certificate)

## Production Setup

### 1. Run Setup Script for Production

```bash
bash scripts/setup.sh production
```

Will prompt you for:
- Domain name
- Email for Let's Encrypt
- PostgreSQL connection details (optional)
- Slack integration (optional)

It also makes the root access token, which signs you in, and prints it.

### Where the settings live

The first time the server starts, it copies its settings from the yaml config
and env vars into its database, in the `_app_configurations` table, encrypted
with `AGENTRQ_SECRETS_ENCRYPTION_KEY`. From then on **the database wins**:
changing an env var does nothing, and settings are changed at `/admin/config`
(signed in with the root access token), taking effect at the next restart.
A setting added by a later release is copied in when that release first starts.

A change there can be given a reason, and the whole config as it was before is
kept, encrypted alike, in the `_app_configuration_histories` table: the last 25
versions, each with when, by which admin and, if they said, why it was replaced. The **History**
tab lists them and rolls one back, which is a new version itself and also takes
effect at the next restart. The page marks each saved setting the server does not
use yet, and `GET /admin/v1/configurations` names them in each block's
`waitsForRestart`. With several instances each answers for itself, so restart
every one. A script saves a block with `PUT /admin/v1/configurations/<block>` and
`{"value": {...}, "reason": "..."}`, where `reason` may be left out.
Add the block's `revision` from `GET /admin/v1/configurations` to have the save
refused if the block has changed since. Without it, a setting an add-on took
over can't change a client beside a secret sent back masked or left out. A
setting the server never had is ignored; a change to one a release dropped is
refused.

These stay in env vars and are never stored: the database (`AGENTRQ_POSTGRES_*`,
`AGENTRQ_SQLITE_*`), the node id (`AGENTRQ_NODE_ID`), the server's own region
(`AGENTRQ_REGION`, `AGENTRQ_REGION_HOME`), the root access token
(`AGENTRQ_AUTH_ROOT_ACCESS_TOKEN`) and the encryption key
(`AGENTRQ_SECRETS_ENCRYPTION_KEY`, 32 bytes). Replacing the encryption key
alone leaves the stored settings unreadable, and the server refuses to start:
[change it with `rekey`](ENCRYPTION_KEY.md). The node id is named
`MONOFLAKE_NODE` up to v0.28.2, and that name still works too.

### 2. Enable PostgreSQL (Recommended)

SQLite, the default, runs only on a single host: its database is a file on
that host's disk, in WAL mode, which can't be shared between machines or put on
a network volume. Use it for one instance only. To run more than one instance,
use PostgreSQL.

Edit `.env`:
```env
AGENTRQ_POSTGRES_ENABLED=true
AGENTRQ_SQLITE_ENABLED=false
AGENTRQ_POSTGRES_HOST=postgres  # or external host
AGENTRQ_POSTGRES_PORT=5432
AGENTRQ_POSTGRES_USER=postgres
AGENTRQ_POSTGRES_PASSWORD=<strong-password>
AGENTRQ_POSTGRES_DBNAME=agentrq
```

For a database reached over a network, connect only over TLS and check its
certificate. `AGENTRQ_POSTGRES_SSL_MODE` takes `disable` (the default),
`require`, `verify-ca` or `verify-full`; the CA file is optional, and empty
uses the system's CAs:
```env
AGENTRQ_POSTGRES_SSL_MODE=verify-full
AGENTRQ_POSTGRES_SSL_ROOT_CERT=/path/to/ca.pem  # e.g. your provider's CA bundle
```

To use the included PostgreSQL service:
```bash
docker compose --profile postgres up -d
```

#### Sizing the connection pool

Each server keeps its own pool of connections, set in env vars and read at every
start:

| Variable | Default | Meaning |
|---|---|---|
| `AGENTRQ_POSTGRES_MAX_OPEN_CONNS` | `100` | The most connections the pool opens. At least `1` |
| `AGENTRQ_POSTGRES_MAX_IDLE_CONNS` | `10`, or the open limit when that is smaller | How many it keeps open while idle |

A database accepts only so many connections (its `max_connections`), about 80 on
some small managed ones. That is less than one server's default of 100, so set
the pool for such a database, so that:

```
servers × 2 × (AGENTRQ_POSTGRES_MAX_OPEN_CONNS + connections outside the pool) + spare < max_connections
```

- **× 2**: during a rolling update the new servers run beside the old ones.
- **Outside the pool**: in cluster mode (`AGENTRQ_CLUSTER_ENABLED`), 5
  connections per server: 1 it listens for notifications on, 1 for its
  heartbeat, and up to 3 for the list of instances and its node lease, so that
  a busy pool never stops it. None without cluster mode: migrations, and the
  lock a start takes for them, use the pool.
- **Spare**: room for your own sessions and backups, and for the connections the
  database reserves (`superuser_reserved_connections`, `3` by default; managed
  services often reserve more).

For example, two servers in cluster mode on a database that accepts 80
connections: with `AGENTRQ_POSTGRES_MAX_OPEN_CONNS=10` they take at most
`2 × 2 × (10 + 5) = 60`, which leaves 20 spare.

A small pool is safe: the server never waits for a second connection while it
holds one. It only queues sooner, and in trials with 50 busy clients a pool of 5
kept 99 in 100 requests under half a second.

**When the pool is full**, a request waits for a connection to come free. The
server puts no time limit on that wait, so set one where you need it, at your
proxy or load balancer. `/readyz` gives up after 2 seconds and answers `503`.

**When the database moves**, as in a failover, open connections can be left with
nothing at the other end. On Linux the server drops one after 30 seconds without
an acknowledgement, and a request that was using it fails or takes another. A
long query is not cut: its database still acknowledges. Set `tcp_user_timeout`
(milliseconds, or with a unit) in the DSN to change the 30 seconds, or `0` for
the system's own. The database is sent the value too, so a pooler such as
PgBouncer has to be told to ignore it (`ignore_startup_parameters`).
The same limit bounds connecting, however long `connect_timeout` is. Off Linux
only `0` and a value under 30 seconds change what is waited.

**When Postgres refuses a connection** (`sorry, too many clients already`), a
request that needed a new one fails with `500`, and the server log names the
reason. `/readyz` answers `503` only if it needed a new one too: with an idle
connection in the pool it still answers `200`, so watch the log as well. The
server recovers by itself once there is room. A server that cannot connect
at its start tries 8 times over about a minute and a half, then exits.

### 3. Configure TLS/SSL

The server serves HTTP and HTTPS itself, and obtains and renews its own
certificate from Let's Encrypt. Nothing needs to run in front of it.

`scripts/setup.sh production` writes these to `.env`; check them:
```env
PORT=80
AGENTRQ_SSL_ENABLED=true
AGENTRQ_SSL_LETSENCRYPT_EMAIL=admin@your-domain.com
AGENTRQ_DOMAIN=your-domain.com
AGENTRQ_BASE_URL=https://app.your-domain.com
```

- **DNS.** Point `app.your-domain.com` and `mcp.your-domain.com` at this
  server. With [regions](#regions-optional), each region's own names instead.
  The certificate names exactly these hosts: no wildcard record or wildcard
  certificate is needed.
- **Ports 80 and 443**, both reachable from the internet. HTTPS is served on
  443. `PORT` serves plain HTTP: it answers Let's Encrypt, which checks each
  name over port 80 (HTTP-01) when the certificate is first obtained and at
  every renewal, and redirects everything else to HTTPS. With another `PORT`,
  forward public port 80 to it. The server does not start when it can't listen
  on `PORT` or on 443.
- **With Docker Compose, publish 443 too.** `docker-compose.yml` publishes only
  `PORT`, so add 443 to the `agentrq` service's `ports`:

  ```yaml
  ports:
    - "${PORT:-2026}:${PORT:-2026}"
    - "443:443"
  ```

  Keep Docker's default bridge network. With `network_mode: host`, the image's
  user may not bind ports below 1024, and the server does not start.
- No DNS provider token is needed: `AGENTRQ_SSL_CLOUDFLARE_API_TOKEN` is no
  longer used.

**Old workspace URLs.** Workspaces once had a host each, `<id>.mcp.<domain>`. Every workspace is now at `https://mcp.<domain>/mcp/workspace`. The built-in certificate does not name the old hosts, so an agent still on one fails at the TLS handshake. Behind a proxy that still answers TLS for them and passes the host on, it gets a 410 that names the new URL. Either way, start the agent again from its workspace's page to give it the new URL.

**Optional: share certificates through S3.** Set a private bucket of its own, separate from the `AGENTRQ_S3_*` one files are stored in, and a redeploy or another instance reuses the certificate instead of obtaining a new one. Every day, plus a random 1 to 5 minutes so instances do not check at once, the server serves the certificate on disk while it is valid for 30 more days and covers every domain; otherwise it takes the bucket's, if that one is; otherwise it obtains a new one and saves it to disk and to the bucket, at `certs/<domain>/combined.crt` and `combined.key`. Several instances behind one load balancer need the bucket: Let's Encrypt may reach any of them, so its challenges are shared through it too, at `certs/<domain>/acme-challenge/`, and removed once answered. The key is private: never allow public reads of this bucket. Its credentials need to read, write and delete objects; like `AGENTRQ_S3_*`, they may be left to an IAM role.

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_SSL_S3_ENABLED` | `false` | Share certificates through the bucket below. |
| `AGENTRQ_SSL_S3_ENDPOINT` | | An S3-compatible store's endpoint URL, addressed path-style. Empty: AWS S3 in the region. |
| `AGENTRQ_SSL_S3_ACCESS_KEY` | | Access key id. Set with the secret, or neither, for the AWS SDK's default credentials, such as an IAM role. |
| `AGENTRQ_SSL_S3_SECRET_ACCESS_KEY` | | Secret access key. |
| `AGENTRQ_SSL_S3_REGION` | `us-east-1` | Bucket region. |
| `AGENTRQ_SSL_S3_BUCKET` | | Bucket name, required when enabled. It must already exist. |

### 4. Start Services

```bash
# Create necessary directories
mkdir -p storage certs
# The database and the TLS key live here: the server's user (uid 65534) alone.
sudo chown 65534:65534 storage certs && sudo chmod 0700 storage certs

# Start with PostgreSQL
docker compose --profile postgres up -d

# Or without PostgreSQL (if using external)
docker compose up -d
```

### 5. Verify TLS Certificate

```bash
# Check certificate was created
ls -la certs/

# View logs
docker compose logs -f agentrq | grep -i ssl
```

## Regions (optional)

A region is a separate AgentRQ deployment: its own server or servers, its own
database, file storage, certificate and secrets. Nothing is shared or copied
between regions. A person chooses a region when they sign up, and their account
stays there: it can't move to another region later. Use regions to keep each
person's data in the place they chose. Without regions, skip this section:
nothing in it applies. Regions need a release of AgentRQ newer than v0.26.5.

Region ids are 2 to 20 lowercase letters, digits or `-`, start with a letter,
and don't end in `-` or `mcp`. `app`, `mcp`, `www`, `api` and `admin` are
taken. `us` and `eu` below are examples.

### Hosts

| | No regions | Region `us` of `example.com` |
|---|---|---|
| Web app | `https://app.example.com` | `https://us.app.example.com` |
| Agents' MCP (supervisor) | `https://mcp.example.com/mcp` | `https://us.mcp.example.com/mcp` |
| Agents' MCP (workspaces) | `https://mcp.example.com/mcp/workspace` | `https://us.mcp.example.com/mcp/workspace` |

One region is the **home region**. It also answers at `app.example.com` and
`mcp.example.com`, so links, machines, desktop apps and extensions set up
before the regions keep working there: a sign-in started at `app.example.com`
finishes there. Make exactly one region home: the others refuse those two
names. A server that ran before you added regions becomes the home
region.

A server asked for another region's host refuses, with a message that names
its own once the regions are listed (step 5). A token, too, works only in the region that issued it; used
elsewhere, it is refused with the URL to use instead.

### 1. DNS

For each region, point two names at that region's server, or its load balancer:

```
us.app.example.com   us.mcp.example.com    → the us servers
eu.app.example.com   eu.mcp.example.com    → the eu servers
app.example.com      mcp.example.com       → the home region's servers
```

### 2. Each region's `.env`

Each region is set up as its own server, as in the steps above, with three
differences:

```env
AGENTRQ_DOMAIN=example.com     # the same in every region
AGENTRQ_REGION=us              # this server's region
AGENTRQ_REGION_HOME=true       # in the home region only; false elsewhere
# AGENTRQ_BASE_URL: leave it unset, or set it to https://us.app.example.com
```

- **`AGENTRQ_DOMAIN` is the bare domain**, never a region's host. The server
  puts the region in front of `app` and `mcp` itself.
- **Leave `AGENTRQ_BASE_URL` unset**, and the server uses its region's app
  host. A base URL at another region's host, `app.example.com` in a region
  that is not home included, stops the server at start.
- **Behind a load balancer that ends TLS, set `AGENTRQ_COOKIE_SECURE=true`**, or the
  server hands out `http://` addresses. With `AGENTRQ_SSL_ENABLED=true` it
  already uses `https://`.
- **Give each region secrets of its own** (`AGENTRQ_AUTH_JWT_SECRET`,
  `AGENTRQ_SECRETS_ENCRYPTION_KEY`, `AGENTRQ_AUTH_ROOT_ACCESS_TOKEN`), its
  own database and its own storage. `scripts/setup.sh production` asks for the
  region, and generates fresh secrets on each run, keeping the encryption key an
  existing `.env` has.
- **`AGENTRQ_REGION` can't change once the region has accounts.** The server
  then refuses to start under another one. A server that ran with no region
  can be given one, and its accounts stay with it: make it the home region.
  Its base URL was stored at its first start and wins over the env var, so
  change it on `/admin/config`, **App** tab, to `https://us.app.example.com`
  after the restart.
- One license key covers every region: it names the domain.

### 3. Certificates

With built-in TLS (`AGENTRQ_SSL_ENABLED=true`), each region's server obtains a
certificate for its own names: `us.app.example.com` and `us.mcp.example.com`,
and in the home region `app.example.com` and `mcp.example.com` too. Port 80 of
each of those names must reach that region from the internet, as above. When
regions share one certificate bucket, each region keeps its certificate in a
folder of its own, so their renewals do not overwrite each other.

Behind a load balancer that ends TLS, its certificate must name the same hosts.

### 4. Ports

Each region's server answers on ports 80 and 443 for its own names, as in
[step 3 of the setup](#3-configure-tlsssl), and refuses another region's. With
a load balancer in front of a region, send that region's names to it, port 80
included, since Let's Encrypt checks it there.

### 5. List the regions, in every region

Start each region's server, then on each region sign in to its admin pages, at
`https://<region>.app.example.com/admin/login`, with that region's root access
token (`AGENTRQ_AUTH_ROOT_ACCESS_TOKEN`). The admin sign-in is allowed once
every 10 minutes per address, so keep that browser window open.

List every region, with an id and the name people see: on the setup's second
step, **Regions**, after the license, or later on `/admin/config`'s **Regions**
tab. Enter the same list in every region, its own included. A save takes
effect at the next restart, so restart each region's server.

Until the list is saved and the server restarted, the region's server already
answers at its own hosts, but it creates no account: only the root
administrator can sign in, and everyone else's sign-up is refused.

### 6. Check

In a private window:

1. Open `https://app.example.com/signup`. The page asks for a region, and
   offers each one in the list.
2. Choose a region that is not home. The browser moves to that region's
   `/signup`, with the region already chosen. Sign up there. **Settings**,
   **Profile**, shows the account's region.
3. Open `https://app.example.com/login` and sign in as the same person. The
   home region has no account for them: its sign-in page says so, and offers
   to create one there or to sign in to each other region.

In a region, a sign-in creates no account: only a sign-up that
chose this region does. The root administrator is the exception. A cookie,
`agentrq_region`, set on the whole domain and holding no secret, remembers the
region the person last signed up in, and the sign-up page starts on it.

### Trying regions on one machine

To try two regions before giving them public DNS, run both on one machine,
each serving TLS itself with a certificate of your own, and each on a loopback
address of its own, since both need port 443. `example.test` below stands for
any domain that is not on the internet.

1. Name the six hosts in `/etc/hosts`, the us region's (the home region's) at
   `127.0.0.2` and eu's at `127.0.0.3`:

   ```
   127.0.0.2 app.example.test mcp.example.test us.app.example.test us.mcp.example.test
   127.0.0.3 eu.app.example.test eu.mcp.example.test
   ```

   Linux answers on every `127.x.x.x` address. On macOS, add the two first:
   `sudo ifconfig lo0 alias 127.0.0.2 up` and the same for `127.0.0.3`.

2. In two directories of this checkout, `us` and `eu`, copy
   `docker-compose.yml` and run `bash ../scripts/setup.sh production` in each
   (it writes `.env` where it is run), with
   domain `example.test`: region `us`, home,
   in one, and `eu`, not home, in the other. It turns on the server's own TLS,
   with `PORT=80`.

3. Make one certificate for the six names, and put it in each directory's
   `certs/`, where the server looks for its certificate before it asks Let's
   Encrypt. It is used while it is valid for more than 30 days, so give it 90:

   ```bash
   openssl req -x509 -newkey rsa:2048 -nodes -days 90 -keyout key.pem -out cert.pem \
     -subj /CN=example.test -addext "subjectAltName=DNS:app.example.test,DNS:mcp.example.test,DNS:us.app.example.test,DNS:us.mcp.example.test,DNS:eu.app.example.test,DNS:eu.mcp.example.test"
   for r in us eu; do
     sudo mkdir -p $r/certs && sudo cp cert.pem $r/certs/combined.crt && sudo cp key.pem $r/certs/combined.key
     sudo chown -R 65534:65534 $r/certs && sudo chmod 0700 $r/certs && sudo chmod 0600 $r/certs/combined.*
   done
   ```

4. In each copy of `docker-compose.yml`, publish the ports on the region's own
   address, and in the eu copy rename the container, since Docker refuses a
   second container named `agentrq`:

   ```yaml
   container_name: agentrq-eu     # eu only
   ports:
     - "127.0.0.3:80:80"          # 127.0.0.2 in us
     - "127.0.0.3:443:443"
   ```

5. Start each region with `docker compose up -d` from its own directory, and
   follow steps 5 and 6 above. The browser warns about the certificate until
   you trust `cert.pem`.

### Integrations under regions

- **Slack.** A Slack app has one request URL, so create one Slack app per
  region, with that region's app host in every URL of
  [the Slack guide](SLACK.md), and set its credentials
  on that region's `/admin/config`.
- **Hooks** and **invitations** give out links at the region's app host:
  nothing to set.
- **The desktop app** connects to the person's region,
  `https://<region>.app.example.com`, or for the home region
  `app.example.com` too. On a server with regions its sign-in page shows the
  region, and **Change** moves the profile to another.
- **The Chrome extension**: Options, **Region**, lists the server's regions;
  choosing one saves that region's address.
- **Machines** enroll with the command their region's web app gives, which
  names the region's address.
- **Agents** are given their region's MCP URLs when they are started from a
  workspace's page.

## The root account's id

The root account has id 1. A server whose root has another id is moved at its
first start after the upgrade, with root's workspaces, agents, machines and
files, and the tokens they hold keep working. Stop every older instance on the
database before you start the first new one: what an older one still writes for
root would be lost. A rolling deploy starts the new one first, with a single
instance too, so do not use one for this upgrade.

The former id is in the server's log at the move, and in the `old_id` column
of the `account_id_resets` table.

If you go back to an older version after the move, do not delete root's account
there: the upgrade after that does not start. Restore a backup from before the
deletion. Without one:

1. On the older version, give `apiJwtSecret` and `mcpJwtSecret` of the `auth`
   block on `/admin/config` new values, so no session or agent of the deleted
   account is taken for the new root's. This signs everybody out, agents too.
2. Stop the server, and give account 1 another id in the `users` table and in
   every column named `user_id` or ending in `_user_id`.
3. Upgrade.

Root's machines stay connected; there is no need to enrol them again.

In cluster mode, the cluster proxy must read root's former id as 1 too. Until
it does, root's agents and pages may be served by different instances and miss
each other's updates.

## Security Hardening

### 1. Root Sign-in

A server without an add-on that signs people in always has root sign-in on, so
its token is what keeps it: make a long one of your own
(`openssl rand -hex 24`) and keep it secret.

With such an add-on (AgentRQ Pro's), turn root sign-in off once people sign in
through it. Before the first start, make sure in `.env`:
```env
AGENTRQ_AUTH_ROOT_LOGIN_ENABLED=false
```

After it the stored setting wins, so turn off **Root login enabled** at
`/admin/config`, under Auth, and restart. Before v0.31.0 the setting counts
without an add-on too: keep it on there unless people sign in another way.

While it is on, an address that sent a wrong token waits 10 minutes before it
may try again. The admin sign-in has the same wait, after a right token too.
Each keeps a count of its own, so using one leaves the other open. An IPv6
client counts by its /64 network. In cluster mode every instance counts for
itself. Behind a proxy, set `AGENTRQ_TRUSTED_PROXIES` (see
[Client addresses](#client-addresses)), or everyone shares one count.

### 2. Where a Sign-in May Return To

`/login?redirect_url=<address>` sends the person back to that address once they
have signed in. Addresses on this server always work. Other hosts must be
listed, comma separated, and must match exactly; any other address goes to the
app instead. A malformed entry (with `https://` or a path) stops startup.
```env
AGENTRQ_AUTH_ALLOWED_REDIRECT_DOMAINS=app.example.com,docs.example.com
```

### 3. Strong Secrets

Make every secret yourself. A value from a guide does not count as one of your
own: a new server does not start on such a `AGENTRQ_AUTH_JWT_SECRET` or
`AGENTRQ_SECRETS_ENCRYPTION_KEY`, or a blank one, and `/admin/config` does not
save such a JWT secret. A server that has run without an encryption key of its
own keeps running; [give it one with `rekey`](ENCRYPTION_KEY.md).
```bash
openssl rand -hex 32     # JWT secret
openssl rand -hex 16     # Token key (32 bytes)
openssl rand -hex 24     # Root access token, which the admin sign-in needs
```

#### Replace a secret

`AGENTRQ_AUTH_JWT_SECRET` sets two secrets at the first start and is not read
again:

- **API JWT secret** signs the sessions of people.
- **MCP JWT secret** signs what agents and MCP clients hold.

A server that has run before v0.29.0 on a secret that is blank or from a guide
makes a new one by itself at its first start on v0.29.0, and stores it. The log
and `/admin/config` say which; the table below says who does what then. A
secret of your own is left as it is. With several instances, restart every one:
one still running keeps the former secret until then. Going back to v0.28.8
keeps the new one.

To replace one yourself, or both at once (if the admin pages are closed, set
`AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` to a token of your own and restart first):

1. Open `/admin/config`, under Auth, and press **Generate** beside it.
2. Save.
3. Restart every instance of the server.

| | After a new API JWT secret | After a new MCP JWT secret |
|---|---|---|
| People, and root | Sign in again | Nothing to do |
| Admins | Nothing to do | Nothing to do |
| Machines (`agentrqd`) | Nothing to do | Nothing to do: they reconnect by themselves |
| Agents on a machine, the supervisor's too | Nothing to do | Nothing to do: each starts again by itself once its machine connects, as a new session with the model and settings it had. What it was in the middle of is cut off |
| Agents started by hand, without a machine | Nothing to do | Start each one again with the workspace's new setup |
| MCP clients that signed in | Nothing to do | Sign in again. If the client is refused with `invalid redirect_uri`, as hosted ones are, remove it there and add it again |
| MCP clients and scripts with a workspace token in their config | Nothing to do | Put a new token there, from the workspace |

One exception at the upgrade to this release: if the new secret was saved on
the earlier release, and the upgrade is the restart that applies it, the server
cannot know which agents hold the former one. Start those by hand.

If the machine drops again, the server keeps trying for an hour. An agent it
cannot start again, such as one whose workspace has no folder any more or one
over a limit, is named in the server's log by its workspace id with
`could not start an agent again after`: start it from its workspace. A
start lost on the way to the machine is not retried either. One that
was launched by an earlier release comes back with its model and effort, and
with the defaults for its mode and auto-compact window, which that release did
not keep.

A rollback of the config never brings back a secret that is blank or from a
guide: it keeps the one in use.

### 4. Backup Strategy

```bash
# Backup PostgreSQL
docker compose exec postgres pg_dump -U postgres agentrq > backup.sql

# Backup storage (attachments)
tar -czf storage-backup.tar.gz storage/

# Backup .env (securely)
cp .env .env.backup
```

### 5. Network Security

- The server ends TLS itself and needs nothing in front. A load balancer or CDN is optional, and then see [Behind a load balancer or proxy](#behind-a-load-balancer-or-proxy)
- Rate limiting is on by default: 1200 requests per minute per address, 600 per user and 600 per agent (see [Request limits](#request-limits))
- DDoS protection is on by default: more than 200 requests in a second blocks an address for a minute
- Behind a proxy, set `AGENTRQ_TRUSTED_PROXIES` (see [Client addresses](#client-addresses))
- Use firewall rules to restrict non-HTTP(S) traffic
- Where outbound traffic must go through an HTTP proxy, set `HTTPS_PROXY` (and `HTTP_PROXY`, or `ALL_PROXY` for both) to its URL, `http://user:password@proxy:3128` with credentials, and `NO_PROXY` to the hosts reached directly. Every outbound call the server makes (sign-in providers, S3, Slack, push, certificates, Sentry, skill imports) takes that proxy. These are environment variables only, never stored in the database or shown on `/admin/config`; a proxy URL that cannot be used stops the server at start, and its password is never logged. Mail (SMTP) is not HTTP and is not proxied. Web push and sign-in pictures go to public addresses only, and no setting allows a push service on a private one. A name of theirs that the server cannot resolve is left to the proxy, so the proxy must refuse internal addresses. On a cloud host that takes its credentials from the instance metadata service, add `169.254.169.254` (and `169.254.170.2` on ECS) to `NO_PROXY`, since a proxy cannot reach it.

### 6. Regular Updates

```bash
# Pull latest image
docker compose pull

# Restart services
docker compose up -d

# View changelog: https://github.com/agentrq/agentrq/releases
```

## Monitoring

### View Logs

```bash
# Real-time
docker compose logs -f agentrq

# Last 100 lines
docker compose logs --tail 100 agentrq

# Filter by level
docker compose logs agentrq | grep ERROR
```

### Audit Log

Security events are logged as JSON lines carrying `"audit":1`, so one filter splits them from the rest:

```bash
docker compose logs --no-log-prefix agentrq | grep '"audit":1'
```

Each line has:

- `action`, such as `auth.login`, `admin.config.update` or `team.member.remove` (the domain that owns what changed, each level below it, then the verb), and `outcome`: `success`, or `failure` with a `reason`
- `actor`: `user`, `sys_superadmin` (the admin session opened with the root access token), `sys_admin` (an admin signed in with OIDC), `agent` (an app or agent working for the user in `user_id`), `machine` (an agentrqd enrolling), `service` (an outside service calling a hook URL) or `system`
- `request_source`: `api`, `mcp` (a workspace's MCP server), `coremcp` (the supervisor's), `webhook` (a hook URL), `event` (an event firing a trigger), `workflow_step` (a workflow's step), `scheduler` (a scheduled task's run), `slack`, or `internal` for the server's own work
- `user_id`, the account's id as the app shows it, with the `ip` and `user_agent` of the request, and the ids of what was changed

Every line the server writes, audit or not, names it with OpenTelemetry's attributes, nested: `"service":{"name":"agentrq","version":"…"}` and `"deployment":{"environment":{"name":"…"}}`. CloudWatch Logs Insights and OpenSearch show them as `service.name` and so on, a CloudWatch filter selects them as `$.service.name`, and Loki's `| json` parser names them `service_name`. `service.version` says exactly what is running in one field: the agentrq-pro release when the server runs licensed under one, AgentRQ's version, and the AgentRQ commit it was built from, such as `v0.3.5-0.27.13-1a2b3c4` (or `v0.27.13-1a2b3c4` without agentrq-pro), each left out when there is none. `GET /api/v1/version` answers a signed-in client with the same value, as `{"version":"…"}`; a client asks at most once per hour. The reverse proxy, agentrq-rp, writes `"service":{"name":"agentrq-rp"}`.

Whichever way it came, a change is logged when it changes how the system behaves or protects users: sign-ins and sign-outs, admin sign-ins, apps allowed into a workspace and the tokens they are issued, who can reach a team, what agents may run unattended, workspace memory and skills, events, workflows and hooks, machines and their connections, integrations, admin configuration (each setting before and after, with secrets, addresses and user names shown only as set or by domain), deletions, deleted accounts, account exports and imports (approved, how each ended, and its uploaded file stored and deleted) and destroyed workspaces. A person's own work and choices are not: tasks, messages, plans and Pano text. Lines carry ids, never what was written: no emails, names, titles, tokens or secrets.

A client refused more than 30 times in a minute gets one `audit.suppress` line, and no more until the minute ends.

The server only writes these lines. Keeping them is the log pipeline's job: for an audit (SOC 2 Type II, for example), ship the `audit` lines to storage that cannot be edited and keep them for the whole audit period, a year or more.

### Health Probes

Every instance answers two unauthenticated probes on its own port, whatever
the `Host` header:

- `GET /healthz` — liveness: `200 ok` while the process serves HTTP. It checks
  nothing else, so a slow database never gets an instance restarted.
- `GET /readyz` — readiness: `200 ok` when the database answers a ping within
  2 seconds, `503` otherwise, `503 draining` from the moment shutdown starts, and
  in cluster mode `503 waiting for database` while the instance waits for its
  database (below).

When several instances sit behind a load balancer, set
`AGENTRQ_APP_DRAIN_DELAY` (e.g. `10s`, longer than the probe interval): on
SIGTERM the instance fails `/readyz` but keeps serving for that long, so the
balancer moves traffic away before the listener closes. Allow for it in the
orchestrator's termination grace period.

After the delay, live-update and agent event streams are ended, so their
clients reconnect to another instance at once. Other requests get up to 15
seconds to finish, then background work and queued events, such as emails, get
up to 15 more, before the process exits. Set the platform's stop limit (Docker's
`stop_grace_period`, ECS's `stopTimeout`, Kubernetes'
`terminationGracePeriodSeconds`) to at least the drain delay plus 30 seconds: a
process killed sooner leaves that work undone.

Both stay `200` in maintenance mode.

### Maintenance mode

To copy the database or move it to another server, switch maintenance on under
**/admin → Maintenance**: only admins are served, and nothing else is written.
See [Maintenance mode](MAINTENANCE.md).

### A database outage in cluster mode

An instance holds its node number in the database. After about 25 s without
renewing it, the instance stays up but takes nothing: requests get `503` with
"The server is waiting for its database and is not taking changes. Try again
shortly.", and `/healthz` stays `200`, so do not restart it. It goes on by itself
once it can renew. After 10 minutes without, it exits, and your orchestrator
must start it again; it exits at once if another instance holds its number.
`agentrq_cluster_node_lease_lapsed` is 1 meanwhile. A schedule whose minute
passes in that time is made up afterwards, as after a restart: a one-time one
runs if at most 24 hours late, a repeating one once, if its next run is more
than an hour away.

### Closed instances in cluster mode

An instance that may have been left out of the list of live instances, and
cannot read that list to check, answers `503` for its accounts until a read
works, for example after a database restart or a jump of its clock. `/readyz`
does not show it: watch for `agentrq_cluster_fenced` staying at 1. The log line
`[cluster] read the live list` says why the read fails. Fix that; if only one
instance is stuck, restart it, and if it stays closed, stop it: the others take
its accounts.

Two instances can serve one account for a few seconds when the database's
clock is set forward, or the machine of an instance is paused (a virtual
machine by its host, or any machine that does not run Linux), or the database
is too slow to commit. Let NTP slew the database's clock rather than step it,
and stop an instance before pausing its machine.

### Database Health

```bash
# PostgreSQL
docker compose exec postgres pg_isready -U postgres

# SQLite (if used)
sqlite3 storage/agentrq.db "SELECT COUNT(*) FROM tasks;"
```

### Storage Usage

```bash
# Check attachment storage
du -sh storage/

# Check database size (PostgreSQL)
docker compose exec postgres psql -U postgres -c "SELECT pg_size_pretty(pg_database_size('agentrq'));"
```

### Attachment Auto-Cleanup

AgentRQ automatically deletes attachment files older than a configurable retention period. The cleanup runs daily at midnight UTC and skips database files.

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_APP_ATTACHMENT_RETENTION` | `7d` | Retention period for attachment files. Accepts day values (`7d`, `30d`) or Go duration strings (`168h`). |

Set in `.env`:
```env
AGENTRQ_APP_ATTACHMENT_RETENTION=30d
```

### Attachment Size

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_STORAGE_ATTACHMENT_MAX_MB` | `4` | The most one file of a task, a message or a Pano doc may be, in MB, up to `16`. It counts for each file; the files of one message, or of one save of a doc, together may be little more. |

A larger file is refused with its name, its size and the limit, whether it comes from the web app, an agent or Slack.

A file is sent as base64 in one request, which is a third larger than the file. Requests over 4 MB are worked on one at a time, and wait for that in `uploads/` in the storage directory, not in memory. With the limit at `16`, an agent sending a 16 MB file took the server to about 280 MB of memory, and forty files at the same moment to between 450 and 800 MB. A load balancer or proxy in front must take such requests, see [Behind a Load Balancer or Proxy](#behind-a-load-balancer-or-proxy).

Skill files are not attachments: cleanup never deletes them.

### Skill and Attachment Storage

Skill files, attachments and the [Pano](PANO.md)'s files are kept under `AGENTRQ_STORAGE_DIR` by default (`/storage` in docker-compose, `./_storage` otherwise), in `skills/`, `artifacts/` (where attachments live) and `pano/`. Set `AGENTRQ_SKILLS_STORAGE=s3`, `AGENTRQ_ARTIFACTS_STORAGE=s3` or `AGENTRQ_PANO_STORAGE=s3` to keep any of them in an S3-compatible bucket instead (AWS S3, MinIO, Cloudflare R2…), under the same prefixes; the server refuses to start on any value other than `local` or `s3`.

Every file is kept at a key that names its workspace and task, or its account and skill, and ends in a fresh id:

- attachments: `artifacts/w-<workspace id>/<task id>/<id>`
- skill files: `skills/u-<account id>/skill-<skill id>/<id>`
- Pano docs' files: `pano/u-<account id>/pano-<doc id>/<id>` (the markdown itself is in the database)

**Each file has a public link, and the link is the only credential needed to read it.** Without knowing both the workspace id and the task id (or the account id and the skill id), a link is nearly impossible to guess. Ids are time-ordered, though, so someone who holds one link has both, and can work out the links of the other files on that task or skill: share a link only with someone who may see everything there. The web app's Download button, the agents' `task.getAttachment` (by default) and `agentrq-ws attachment get` all use it. In a private bucket it answers with a redirect, so a client fetching it must follow one (`curl -L`). The link is the server's, `<AGENTRQ_BASE_URL>/storage/artifacts/...`, `/storage/skills/...` or `/storage/pano/...`, and needs no sign-in. A local file is sent by the server; for a file in S3 the server answers with a redirect to a link to the object, signed for up to an hour (at least 15 minutes with an IAM role's credentials), so the bucket can stay private and the bytes never pass through the server. Links are signed per 15-minute slot, so the same file has the same link throughout one and a browser keeps it in its cache. Only with `AGENTRQ_S3_PUBLIC_URL` set do links point there instead, at `<AGENTRQ_S3_PUBLIC_URL>/artifacts/...`, `/skills/...` and `/pano/...`.

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_STORAGE_DIR` | `./_storage` | Writable directory for local files. Its root also holds the SQLite database and older attachments. |
| `AGENTRQ_SKILLS_STORAGE` | `local` | `local` or `s3`. |
| `AGENTRQ_ARTIFACTS_STORAGE` | `local` | `local` or `s3`, for attachments. |
| `AGENTRQ_PANO_STORAGE` | `local` | `local` or `s3`, for the files of the Pano's docs. |
| `AGENTRQ_PANO_DEFAULT_TTL_DAYS` | `0` | Days a new Pano doc lives after its last save when its writer does not say. At most `AGENTRQ_PANO_MAX_TTL_DAYS`; 0 means that maximum. |
| `AGENTRQ_PANO_MAX_TTL_DAYS` | `365` | Most days a Pano doc may live after its last save. A whole number; 0 means the default. |
| `AGENTRQ_S3_ENDPOINT` | | An S3-compatible store's endpoint URL (MinIO, Cloudflare R2…), addressed path-style. Empty: AWS S3 in `AGENTRQ_S3_REGION`. |
| `AGENTRQ_S3_ACCESS_KEY` | | Access key id. Set it with the secret, or leave both empty for the AWS SDK's default credentials: its `AWS_*` variables, or the IAM role of the ECS task, EKS pod or EC2 instance. One without the other stops the start. |
| `AGENTRQ_S3_SECRET_ACCESS_KEY` | | Secret access key. |
| `AGENTRQ_S3_REGION` | `us-east-1` | Bucket region. |
| `AGENTRQ_S3_BUCKET` | | Bucket name. It must already exist. |
| `AGENTRQ_S3_PUBLIC_URL` | | Base of public links to the bucket, e.g. a CDN in front of it. Empty: links are the server's, which redirect to signed ones, and the bucket stays private. |

**Serving files.** The server answers `/storage/...` only for a path of exactly the shape above — 11-character base62 ids, nothing else — and reads only from `skills/`, `artifacts/`, `pano/`, `avatars/` and `login-icons/`, never following a link out of them. Do not serve the storage directory any other way (a static file handler, a proxy `alias`): its root holds the database. A file that could run in a browser, such as HTML or SVG, is sent as a download.

**A private bucket.** Leave `AGENTRQ_S3_PUBLIC_URL` empty, block all public access to the bucket, and give the server's credentials `s3:GetObject`, `s3:PutObject` and `s3:DeleteObject` on `arn:aws:s3:::<bucket>/*`, plus the bucket key's `kms:GenerateDataKey` and `kms:Decrypt` if it is encrypted with KMS. A reader's browser fetches the file from the bucket, so a firewall must let it reach S3. Links saved before this version point at the bucket itself, at `<AGENTRQ_S3_ENDPOINT>/<bucket>/...` or one of AWS's addresses for it: the server hands out attachments', sign-in icons' and sign-in pictures' at its own address instead. Sign-in icons kept in the storage directory before the bucket was set are still read there. Serve the bucket from a host of its own, never under the app's own address: a file there is read without the app's sandbox headers. A bucket link someone pasted into text (a task, a message, a Pano doc or memory) is not moved: it stops loading once the bucket is private, and the file's own link in the task still works. Links saved under `AGENTRQ_S3_PUBLIC_URL` are not moved: with a CDN, keep it set and make the bucket private behind the CDN instead (on AWS, CloudFront with Origin Access Control), as clearing it leaves those links pointing at the CDN.

**Serving from S3 through a public base.** With `AGENTRQ_S3_PUBLIC_URL` set, links point there instead. No object ACL is set, since new AWS buckets and several S3-compatible stores refuse them, so allow anonymous reads of those prefixes, and nothing else, with a bucket policy (AWS example), or reads by the CDN only:

```json
{
  "Version": "2012-10-17",
  "Statement": [{
    "Effect": "Allow",
    "Principal": "*",
    "Action": "s3:GetObject",
    "Resource": ["arn:aws:s3:::<bucket>/artifacts/*", "arn:aws:s3:::<bucket>/skills/*", "arn:aws:s3:::<bucket>/pano/*", "arn:aws:s3:::<bucket>/avatars/*", "arn:aws:s3:::<bucket>/login-icons/*"]
  }]
}
```

**Profile pictures.** When `AGENTRQ_S3_BUCKET` is set, each sign-in through the Sign-in add-on copies the account's picture to `avatars/u-<account id>/<hash>.png` as a 32×32 PNG, and the app shows it from there, through `<AGENTRQ_BASE_URL>/storage/avatars/...` (or under `AGENTRQ_S3_PUBLIC_URL` when set), since a provider's link can stop working. If the copy fails, the sign-in goes ahead with the provider's link.

**Admins.** Whoever signs in to `/admin/login` with the root access token is the superadmin. To let others use the admin pages without that token, open `/admin/admins` as the superadmin, turn on **Sign in with a provider** with your identity provider's issuer URL, client ID and client secret, and add each person's email under **People**. Register `<AGENTRQ_BASE_URL>/auth/admin/oidc/callback` with the provider first (in a home region, also the same path at `app.<domain>`; the page lists every address to register). The issuer must publish an OpenID Connect discovery document with a userinfo endpoint, and its userinfo must say `email_verified`: an email it has not verified is refused. Microsoft Entra ID does not send that, so it cannot be used here directly. Only an email on the list can sign in, and deleting an admin signs them out at once and erases their email address, leaving a record with only their id and dates. An admin can do everything the superadmin can, except add or delete admins and change the provider. These settings take effect without a restart, and turning the provider off or replacing it signs out everyone it signed in. Keep the root access token set to a value of your own: it signs the admin sessions, so without one nobody can sign in, the admins who use your provider included. Every admin line of the audit log carries the admin's role (`actor`) and id (`user_id`); the superadmin's id is `00000000001`.

**Email to accounts.** With email set up, the SMTP tab of `/admin/config` can write to every account about changed terms, security or other changes a person must know. These are service messages: there is no unsubscribe, so use them for nothing else. It can also send **news about new features**, only to accounts that turned it on under Settings › Notifications (off until then; closed accounts and ones that cannot sign in get none). Each news email carries an unsubscribe link and the `List-Unsubscribe` headers for one click, built from the server's base URL: use https, and have your mail server DKIM-sign those two headers, or mail programs show no button of their own. Changing the API's JWT secret breaks the links in emails already sent. You write a subject and a plain text, in which `{{name}}` stands for the recipient's first name (an account with no clear first name gets the text without it: `Hi {{name}},` becomes `Hi,`), preview it, send it to yourself, and only then to everyone. It goes out at a steady rate you set (10 a minute by default) from whichever instances run, and carries on after a restart. No account gets one twice: where it is unclear whether an email went out, it is not sent again and the page counts it as unclear. An email the mail server refuses for a while is tried again; one refused for good counts as failed; a fault of the mail server itself fails nobody and is waited out (Stop ends it); a reply saying you have sent too much or may not relay is waited out for two days. Deleted accounts get nothing; a service message goes to every other account, closed ones and ones that cannot sign in too. The accounts are the ones your accounts add-on keeps; a server with only root has nobody to write to.

**Signing in with Google, GitHub and other providers** is part of [AgentRQ Pro](https://github.com/agentrq/agentrq-pro) from v0.31.0: without it, a server signs in with the root access token only, so set `AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` to a secret of your own before upgrading. Upgrading a server whose people signed in with a provider deletes nothing: their accounts and data stay, and their agents and tokens go on working. Until they can sign in again they get no email or push notifications, and root, an account of its own, does not see their work, even where you were the only person on the server. To sign them in again, run the agentrq-pro image, add a Pro license and set `AGENTRQ_AUTHN_ENABLED=true`. To do without it, stay on v0.30.0: a server already upgraded can go back to it. To get AgentRQ Pro, email [license@agentrq.com](mailto:license@agentrq.com). The admin sign-in's own provider is not affected. Tokens MCP clients already hold keep working; connecting a new one takes a sign-in, so for anyone but root it needs the add-on too.

An attachment's upload type is kept only when a browser cannot run it; anything else is stored as `application/octet-stream`.

**Uploaded data files.** A file somebody imports with [Import data](MOVING.md) waits under `imports/` until the server has imported it, a minute at most in most cases, and is deleted then. It is in the bucket whenever `AGENTRQ_S3_BUCKET` is set, and under `AGENTRQ_STORAGE_DIR` otherwise: several servers on one database need the bucket, or that directory shared by all, as any of them may import it. It is encrypted with a key that only the database has, no link reads it, and the bucket need not allow public reads there; the server's credentials need to read, write and delete under `imports/`.

**Retention.** The daily cleanup deletes local attachments, in `artifacts/` and flat in the storage directory where they were kept before, once they pass `AGENTRQ_APP_ATTACHMENT_RETENTION`. With S3, add a lifecycle rule that expires `artifacts/` after the same period. Pano docs need no rule: the server deletes each one, with its files, from either store within the hour after it expires.

**Switching** does not move files already saved. Attachments kept flat in the storage directory before this layout are still found there, whichever store is in use, but have no public link. Each is checked against its account, so leave them where they are: one copied into the bucket by hand is not read from it alone. Copy skills' `w-*` directories from `<storage dir>/skills/` to `skills/` in the bucket, or re-import them.

### Memory and Skill Limits

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_MEMORY_MAX_FILE_SIZE` | `16384` | Most bytes one workspace memory may hold; at most `131072`. |
| `AGENTRQ_SKILLS_MAX_FILE_SIZE` | `98304` | Most bytes a skill's `SKILL.md` may hold. Its other files are capped at 64 KiB. |
| `AGENTRQ_SKILLS_MAX_FILES` | `256` | Most files in one skill, `SKILL.md` included. |

Values are whole numbers. The server refuses to start on anything else, or on a memory size above `131072`.

### Hooks

Hooks turn requests from outside services, such as a failed CI run on GitHub, into the account's events. Built-in hooks are registered by the root user and every account can use them. [HOOKS.md](HOOKS.md) covers using and writing them.

A hook URL is `<AGENTRQ_BASE_URL>/api/v1/hooks/in/<id>`, taking `POST` with no sign-in, so `AGENTRQ_BASE_URL` must be an address the outside services can reach, and a proxy must pass that path through.

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_HOOKS_STORAGE` | `local` | `local` (`<AGENTRQ_STORAGE_DIR>/hooks`) or `s3` (the bucket, under `hooks/`), for the hooks' WebAssembly modules. Never public: no link reads them, and the bucket need not allow public reads under `hooks/`. |
| `AGENTRQ_HOOKS_ALLOW_USER_HOOKS` | `false` | Let every account upload its own hooks. Off, only built-in hooks can be registered, and an account's own hooks stop accepting requests. |
| `AGENTRQ_HOOKS_DELIVERY_RETENTION` | `7d` | How long a request to a hook is kept from its arrival: in its log, for replay when it failed, and to catch a provider's retry of it. Day values (`7d`) or Go durations (`36h`); at least `1d`. |
| `AGENTRQ_HOOKS_MAX_PAYLOAD_SIZE` | `65536` | Most bytes one event payload written by a hook may hold, from `1024` to `1048576`. |

The server refuses to start on a value outside these.

To add a built-in hook, sign in to `<AGENTRQ_BASE_URL>/admin/login` with the root access token and upload it on the admin page's **Hooks** tab, or send it from a script. The server's release attaches the built-in hooks as `agentrq-hook-<name>_<version>.wasm`. A module is sent gzipped, since one built with Go is larger than a request may be. Sign-in is allowed once every 10 minutes per address, and its token lasts 30 minutes:

```bash
TOKEN=$(curl -s -X POST "$AGENTRQ_BASE_URL/auth/admin/login" \
  -H 'Content-Type: application/json' -d "{\"rootToken\":\"$AGENTRQ_AUTH_ROOT_ACCESS_TOKEN\"}" | jq -r .token)
gzip -c agentrq-hook-github_1.0.0.wasm | curl -s "$AGENTRQ_BASE_URL/admin/v1/hooks" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/wasm' \
  -H 'Content-Encoding: gzip' --data-binary @-
```

`PUT /admin/v1/hooks/<id>` upgrades one with a new version of the same hook. That is refused when it would break a registration: an event someone routes is gone, an input becomes required, or an input changes type or stops being secret. `PATCH` with `{"enabled": false}` turns a hook off for every account, and `DELETE` removes one that nothing registers.

### License

The admin chooses the license the server runs under, on the first admin page after
signing in at `/admin`: until then every admin page opens that setup step, and the
server runs under the GNU AGPLv3. It can be changed later on the Config page's License
tab. A save takes effect at once on the instance that took it, and within a few seconds
on the others; add-ons keep the key they started with until a restart.

A licensed edition needs a key that holds. Once its key expires, every user sees a
banner for 7 days, and then the server locks: users see a locked page, the API and
agents' MCP calls are refused, and only the admin pages work. A key that is missing, not
genuine, or for another host locks at once. Your data is kept, and saving a key that
holds on the admin's License tab unlocks the server straight away.

A server with more people than its key allows, after a key for fewer is saved or when two
take the last place at once, warns everybody and removes nobody. The admin pages say how
many there are and how many the key allows; only new accounts are refused until a key for
more people is saved or accounts are removed.

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_LICENSE_EDITION` | *(empty)* | `agplv3`, `polyform-noncommercial` or `commercial`. Empty until an admin chooses. Seeds the stored config at the first start only. |
| `AGENTRQ_LICENSE_KEY` | *(empty)* | The key Contextual, Inc. issued for this server's host, required by the two licensed editions. It may limit the server's accounts, which refuses a new sign-up and an invitation to a new address once they are taken, counting open invitations, and the agents one account runs at once on all its machines. Add-ons with no key of their own use this one. For a key, email license@agentrq.com. |

### Machines

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_MACHINES_MAX_SESSIONS` | `20` | Most agents one account may run on one machine at once. A ceiling: a machine's own page can set a lower cap for it, never a higher one. `0` is no cap, and lets a machine's page set any. The server sends the limit that applies to each machine's agentrqd, which has none of its own. An older agentrqd may still hold a machine lower with its own settings until it is updated, and the machine's page says so. See [how many agents run on a machine](DAEMON.md#how-many-agents-run-here). |

### Accounts

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_ACCOUNT_MAX_EXPORTS_PER_DAY` | `2` | How many times one account may download all its data in any 24 hours. `0` is no cap. |
| `AGENTRQ_ACCOUNT_MAX_IMPORTS_PER_DAY` | `2` | How many such files one account may import in any 24 hours. `0` is no cap. |
| `AGENTRQ_ACCOUNT_IMPORT_MAX_MB` | `16` | The most such a file may be, in MB, up to `256`; unpacked it may be eight times that up to 128 MB, and four times beyond. An import takes about 270 MB of the server's memory at `16`, and up to 400 MB for a file that unpacks to 128 MB; about 400 MB at `32`, and 600 MB at `64`. A load balancer in front must take bodies of that size too. |
| `AGENTRQ_ACCOUNT_IMPORT_FILE_HOSTS` | | The hosts an import's attachments and Pano files are fetched from once it is done, comma-separated and in full: the old server's, and its bucket's when its links lead there. Empty, none is fetched. Only by `https` at its usual port, never from a private or internal address, and with one redirect at most, to a host of this list. |
| `AGENTRQ_ACCOUNT_IMPORT_MAX_FILES` | `20000` | How many of those files one import fetches, up to `100000`. The same file, imported again, fetches the next ones. |
| `AGENTRQ_ACCOUNT_IMPORT_FILES_MAX_MB` | `1024` | How many MB of them one account may get in any 24 hours. |
| `AGENTRQ_ACCOUNT_EXPORTS_OFF` | `false` | `true` lets nobody download an account's data. Imports go on. Whoever wants to move, or to have a copy of their data, then has to ask you. |
| `AGENTRQ_TEAM_EXPORTS_OFF` | `false` | `true` lets nobody export a team, and leaves teams out of an account's file, which says so. Needs the Teams add-on. |
| `AGENTRQ_PROJECT_EXPORTS_OFF` | `false` | The same for projects. Needs the Projects add-on. |
| `AGENTRQ_ACCOUNT_SIGN_UPS_OFF` | `false` | `true` makes no new accounts, however somebody signs in: see [Closing sign-ups](#closing-sign-ups). |
| `AGENTRQ_ACCOUNT_SIGN_UP_URL` | — | The https address people without an account are sent to while sign-ups are off. |

#### Closing sign-ups

Turn on `signUpsOff` under Account on the Config page of the admin pages, name in `signUpUrl` where people sign up instead, if anywhere, and restart every instance. The two variables above count at the first start of a release that has them; after that the Config page does.

- Nobody gets a new account, with any provider or on a region's sign-up page. The sign-in and sign-up pages say "This server takes no new accounts. Sign up at" and your address, and so does a refused sign-in, which leaves an audit line with the reason `sign_ups_off`.
- Whoever has an account signs in as before, also in a new browser or with another provider that has the same address. As always, an address written with other capital letters is another address: it would have been a new account before, and is refused now. Root and the admin pages are not affected.
- An invitation sent before the restart still lets the invited address make its account, until the invitation ends. One sent while the license had no room for another account does not, as it holds none. One sent later can be accepted only by somebody who has an account. Whoever invites gets the same answer for every address, so that nobody can find out who has an account.
- Each region has its own switch.

A person deletes their account in Settings › Danger Zone. They are signed out at once, and their workspaces, tasks, files, connections and everything else are deleted right after, from a queue in the storage directory that a restart does not lose. Their name, email address and picture are erased at once: the account's row stays with only its id, its dates and `<account id>@deleted` in place of the email. Backups and logs outside the server are yours to expire. The same address can sign up again, as a new account.

### Teams

Teams is part of [AgentRQ Pro](https://github.com/agentrq/agentrq-pro), and no longer of this server. A server that had Teams on keeps its teams' rows in its database, unused: running AgentRQ Pro on the same database brings them back as they were.

### MCP

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_MCP_OPENAI_APPS_CHALLENGE` | (empty) | The domain verification token OpenAI issues when you submit the MCP server as a plugin, served as plain text at `/.well-known/openai-apps-challenge` on every host. Empty answers 404. |
| `AGENTRQ_MCP_HOST` | (empty) | The MCP servers' host, in full. Empty keeps `mcp.<domain>`. See [One host for the app and MCP](#one-host-for-the-app-and-mcp). |

#### One host for the app and MCP

Set `AGENTRQ_MCP_HOST` to `AGENTRQ_BASE_URL`'s host, and that one host serves the web app and both MCP servers: with `AGENTRQ_BASE_URL=https://agentrq.example.com`, `AGENTRQ_DOMAIN=example.com` and `AGENTRQ_MCP_HOST=agentrq.example.com`, agents connect to `https://agentrq.example.com/mcp` and `https://agentrq.example.com/mcp/workspace`, OAuth sign-in included, and every other path is the web app. Only that host needs DNS and a certificate: there is no `app.example.com` or `mcp.example.com`. It can't be served under `AGENTRQ_BASE_PATH`, as MCP clients look for the sign-in at the host's root. Set it to another host instead, such as `agents.example.com`, and that host answers MCP at every path, as `mcp.<domain>` does; it and the web app's host must then be under `AGENTRQ_DOMAIN`, for the sign-in cookie to reach it. Either way regions are off: the server refuses to start with `AGENTRQ_REGION` set. Empty, the default, keeps `app.<domain>` and `mcp.<domain>` exactly as before. Unlike `AGENTRQ_DOMAIN`, it is never stored: the server reads it from its environment at every start, so change it there and restart. `/admin/config` shows it under MCP, but can't change it.

### Sentry

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_SENTRY_ENABLED` | `false` | Report server panics to Sentry; log lines, even at Error, are not sent. Each event's release is the server's version and its environment is `ENV`. Request bodies, cookies and auth headers are never sent. |
| `AGENTRQ_SENTRY_DSN` | (empty) | The Sentry project's DSN. The server refuses to start with Sentry enabled and no valid DSN. |
| `AGENTRQ_SENTRY_FRONTEND_ENABLED` | `false` | Report the web and desktop app's errors to Sentry. The app sends them to the server's `/api/v1/sentry`, which passes on only envelopes for this DSN; the route exists only while this is on. Each event's release is the app's version and its environment is `ENV`. |
| `AGENTRQ_SENTRY_FRONTEND_DSN` | (empty) | The Sentry project the app reports to, usually apart from the server's. The server refuses to start with frontend Sentry enabled and no valid DSN. |

### Prometheus

| Variable | Default | Description |
|---|---|---|
| `AGENTRQ_PROMETHEUS_ENABLED` | `false` | Serve HTTP request metrics, the Go runtime's and the process's, and every telemetry action as `agentrq_telemetry_actions_total{action="task_create",sub_action=""}` (`sub_action` names an MCP call's tool, resource or prompt, and a Git Sync push's outcome, `success` or `failed`, on `git_sync_push` and `team_git_sync_push`), at `/metrics`. Each carries `app_version`, the release running: `v0.28.0`, or `v0.4.2-0.28.0` (the agentrq-pro release, then AgentRQ's) when the server runs licensed under agentrq-pro. A request answered 404 is not logged: look for it in `http_requests_total{status_code="404"}`, by route, where one that matches no route has the path `/__unmatched__`. |
| `AGENTRQ_PROMETHEUS_TOKEN` | (empty) | The secret a scrape passes as `/metrics?prometheus_token=<token>`; without it `/metrics` answers 404. Exactly 32 characters; the server refuses to start enabled without one. `/admin/config` can generate it. |

The scrape token works without an admin session. Each target reports open workspace MCP agent streams (`agentrq_mcp_connections`) and connected machine daemons (`agentrq_machine_connections`) at scrape time, including zero. Neither gauge includes user IDs. In a cluster, scrape each instance once and use `sum(agentrq_mcp_connections)` and `sum(agentrq_machine_connections)` across those targets.

### Native ACP

The server always serves `/api/acp/v1`, the only way acp-gateway connects.

`/api/acp/v1` is a WebSocket, so a load balancer or proxy in front of the server must:

- pass `Upgrade` and `Connection` for `/api/acp/`.
- keep its read timeout above 25 seconds, since the server pings an idle socket every 25 seconds.
- with more than one instance, send a gateway back to the same instance. A dropped connection resumes without loss only on the instance that holds it. On another instance the gateway starts over with a fresh connection, and its agent restarts.

With more than one instance and no cluster mode, rejecting or completing a task, or archiving its workspace, on another instance than its agent's does not interrupt a command already running: the agent's turn ends at its next request.

## Behind a Load Balancer or Proxy

The server needs nothing in front of it: it serves HTTPS itself (see
[Configure TLS/SSL](#3-configure-tlsssl)). When you put a load balancer, CDN or
reverse proxy in front all the same, it must:

- pass the request's own `Host` on, `app.<domain>` or `mcp.<domain>`. The
  server answers only its own hosts.
- pass WebSockets (`Upgrade` and `Connection`), with a read timeout above 25
  seconds, as for [native ACP](#native-acp).
- take request bodies of up to 16 MB, the largest data import, or what
  `AGENTRQ_ACCOUNT_IMPORT_MAX_MB` says. Attachments need a third more than
  `AGENTRQ_STORAGE_ATTACHMENT_MAX_MB`, plus 1 MB: 7 MB at its default, 23 MB at `16`.
- with SSL off on the server, since the proxy ends TLS, set
  `AGENTRQ_COOKIE_SECURE=true`, or the server hands out `http://` addresses.
- on the same host, reaching the server over loopback (`localhost` or
  `127.0.0.1`), keep the client's `Host` header unchanged. The agents' MCP
  endpoints serve a request that reaches them over loopback only under
  `localhost` or the server's own names: the domain and its app and MCP hosts,
  with no port or the base URL's. Under any other host, an allowed host
  included, they answer `403 Forbidden: invalid Host header`. That stops a web
  page from reaching a server that only listens on localhost by DNS rebinding.
  With no domain set, only `localhost` is served over loopback.

### Request limits

Each instance counts the requests it receives itself, in windows of `AGENTRQ_RATELIMIT_WINDOW` (`60s`). Past a limit it answers `429` with a `Retry-After`, before it does any work.

| Variable | Default | What it limits |
|---|---|---|
| `AGENTRQ_RATELIMIT_MAX_PER_IP` | `1200` | One address. Requests with a valid agent token are left out, so the agents on one machine do not use it up. |
| `AGENTRQ_RATELIMIT_MAX_PER_USER` | `600` | One signed-in user's browsers. Their agents are left out. |
| `AGENTRQ_RATELIMIT_MAX_PER_AGENT` | `0` | One agent: one user's in one workspace. `0` is the limit per user. |
| `AGENTRQ_RATELIMIT_MAX_PER_USER_AGENTS` | `0` | All agents of one user together, however many workspaces they make. `0` is 5 times the limit per user, or the limit per agent if that is more. |
| `AGENTRQ_DDOS_MAX_REQ_PER_SEC` | `200` | One address in one second, which is then blocked for `AGENTRQ_DDOS_BLOCK_DURATION` (`1m`). While rate limiting is on, each agent with a valid token is counted, and blocked, on its own. |

A made-up or expired token, or one of another server, counts towards its address in both. So does any token on a URL that is not one of the agents' MCP or ACP endpoints.

The limits on agents are per user, so several users' agents at one address may together send several times as much as one user's. On a server where anybody may sign up, limit each address at a proxy or firewall in front if that is too much.

If you lowered `AGENTRQ_RATELIMIT_MAX_PER_USER` to protect a small server: one user's browser and agents together may now send up to 6 times that number. Set `AGENTRQ_RATELIMIT_MAX_PER_USER_AGENTS` to bring it down.

These settings are stored in the database at the first start. On a server that has run before, change them on `/admin/config`.

### Client addresses

The DDoS guard, the rate limiter and the limits on root sign-in and the admin sign-in count each client by address. The server believes a proxy's client-address header only from the proxies in `AGENTRQ_TRUSTED_PROXIES` (comma-separated CIDRs or addresses). It is empty by default: no header is believed, and each client is the address that connected. That is right when clients connect to the server directly, and a client can never choose its own address by sending a header.

Behind a proxy, list the address the proxy connects from, or every client behind it shares one limit. The server logs `no proxy is trusted` once when it sees that. A blocked client then blocks everybody.

| Proxy | `AGENTRQ_TRUSTED_PROXIES` | `AGENTRQ_CLIENT_IP_HEADER` |
|---|---|---|
| A proxy on the same host, server not in Docker | the address it connects from: `127.0.0.1,::1` over loopback, else the host's own | `X-Real-IP` or `X-Forwarded-For`, whichever it sets |
| A proxy on the Docker host, server in docker-compose | `172.16.0.0/12` (Docker's bridge networks) | `X-Real-IP` or `X-Forwarded-For`, whichever it sets |
| Cloudflare, proxied | [Cloudflare's ranges](https://www.cloudflare.com/ips/) | `CF-Connecting-IP` |
| AWS ALB, Caddy, Traefik | the proxy's subnet | `X-Forwarded-For` |

`X-Forwarded-For` is read from the right: the client is the first entry that is not a trusted proxy, since the client writes the leftmost entries itself.

With no proxy, the usual case, make sure the server sees the real client. Rootless Docker, `userland-proxy`, or `"iptables": false` show every client as Docker's gateway, so all of them share one limit. Use Docker with its default iptables rules, or put a load balancer in front. `network_mode: host` does not suit the server's own TLS, since the image's user may not bind ports 80 and 443 there.

## Troubleshooting

See [docs/SETUP_TROUBLESHOOTING.md](./SETUP_TROUBLESHOOTING.md)
