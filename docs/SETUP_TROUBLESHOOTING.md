# AgentRQ Troubleshooting Guide

## Common Issues

### Port Already in Use

```bash
# Error: bind: address already in use

# Find process using port 2026
lsof -i :2026

# Kill it or change port in .env
PORT=3000
docker compose up -d
```

### Google OAuth Not Working

**Problem**: "Redirect URI mismatch" error

**Solution**:
1. Go to [Google Cloud Console](https://console.cloud.google.com/apis/credentials)
2. Select your OAuth 2.0 Client ID
3. Add your redirect URI:
   - Local: `http://localhost:2026/api/v1/auth/google/callback`
   - Production: `https://app.your-domain.com/api/v1/auth/google/callback`
   - With regions, each region's own: `https://<region>.app.your-domain.com/api/v1/auth/google/callback`, and the home region's second one at `https://app.your-domain.com/api/v1/auth/google/callback`. The Auth tab of each region's `/admin/config` shows them.
4. Save and update `.env` with credentials
5. Restart: `docker compose restart agentrq`

### Container Won't Start

```bash
# Check logs
docker compose logs agentrq

# Common causes:
# - Missing .env file
# - Invalid secrets (token key not 32 bytes)
# - Port already in use
# - Database connection error
```

### Database Connection Error

**SQLite Error**:
```bash
# Make sure storage directory exists
mkdir -p storage
sudo chown 65534:65534 storage && sudo chmod 0700 storage
docker compose up -d
```

**PostgreSQL Error**:
```bash
# Check PostgreSQL is running
docker compose ps postgres

# View PostgreSQL logs
docker compose logs postgres

# Test connection
docker compose exec postgres psql -U postgres -c "SELECT 1;"
```

### SSL/TLS Certificate Issues

**Certificate not generating**:
```bash
# Check Let's Encrypt logs
docker compose logs agentrq | grep -iE "certificate|acme"

# Verify ports 80 and 443 are open
sudo netstat -tlnp | grep -E ':80|:443'

# Ensure DNS points both names to your server
nslookup app.your-domain.com
nslookup mcp.your-domain.com

# Port 80 must answer from outside your network: 404 is right here
curl -i http://app.your-domain.com/.well-known/acme-challenge/test
```

A failed attempt is repeated an hour later. Restart the server to try again at once.

### High Memory Usage

```bash
# Monitor container stats
docker stats agentrq

# If too high, restart
docker compose restart agentrq

# Check for memory leaks in logs
docker compose logs agentrq | grep -i "memory\|OOM"
```

### Slow Performance

1. **Check logs for errors**:
   ```bash
   docker compose logs agentrq | grep ERROR
   ```

2. **Check database performance**:
   ```bash
   # SQLite
   sqlite3 storage/agentrq.db ".schema tasks" | head -20
   
   # PostgreSQL
   docker compose exec postgres psql -U postgres -c "SELECT * FROM pg_stat_statements LIMIT 10;"
   ```

3. **Check disk space**:
   ```bash
   df -h
   du -sh storage/
   ```

4. **Restart services**:
   ```bash
   docker compose restart
   ```

## Environment Variable Issues

### The JWT Secret Is Not Your Own

**Error**: a new server stops at its first start with
`AGENTRQ_AUTH_JWT_SECRET must be set to a value of your own`

**Cause**: it is blank, or an example from a guide

**Solution**: make one with `openssl rand -hex 32`, set it in `.env`, and run
`docker compose up -d`. `docker restart` and `docker compose restart` do not read
`.env` again

### The Encryption Key Is Not Your Own

**Error**: a new server does not start, saying
`AGENTRQ_SECRETS_ENCRYPTION_KEY must be set to a key of your own`.

**Solution**: make one with `openssl rand -hex 16`, set it in `.env`, and keep
a copy apart from the database. A server that has already stored data is never
refused this way: one that says so is looking at an empty database.

### Everybody Is Signed Out, or Every Agent Stopped

**Cause**: the Api jwt secret, for people, or the Mcp jwt secret, for agents,
was replaced: at `/admin/config`, or by the server at its first start on
v0.29.0, if it was blank or an example from a guide. The log line then says
`the server made and stored a new`

**Solution**: [who does what after that](SETUP_PRODUCTION.md#replace-a-secret)

### Wrong Encryption Key

**Error**: the server stops at start with one of

- `auth.secretsEncryptionKey: the config is encrypted with it, so it must be 32 bytes`
- `cannot decrypt it with auth.secretsEncryptionKey`
- `an env var is set to different values under its new and old names`

**Cause**: `AGENTRQ_SECRETS_ENCRYPTION_KEY` (`AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY`
up to v0.28.2) is not exactly 32 bytes, or is not the key the database was
first started with.

**Solution**: put the original key back in `.env`, under the new name only, and
run `docker compose up -d`. If none was set before, empty the variable again. A new key alone can't read what is stored. To move
to a new one, see [Change the encryption key](ENCRYPTION_KEY.md).

### Admin Pages or Root Sign-in Are Closed

**Error**: `/admin/login`, or `/login`, shows a sentence about
`AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` in place of the form, and the start log says
the same. With no other way to sign in, it says "Nobody can sign in".

**Cause**: `AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` is not set, or is an example from a
guide. Everything else works: agents, MCP and people's own sign-in.

**Solution**: make a token with `openssl rand -hex 24` and set it as
`AGENTRQ_AUTH_ROOT_ACCESS_TOKEN`. Then start the server again:

- Docker Compose: put it in `.env`, then `docker compose up -d` (a `restart`
  does not read `.env` again). The service must pass the variable on, as this
  repository's `docker-compose.yml` does.
- `docker run`: put it in the file given to `--env-file`, or in `-e`, then
  `docker rm -f agentrq` and your `docker run` command again. The data stays in
  the mounted `_storage` folder.
- The server's binary: set it in the environment the server starts with, such
  as its systemd unit's `EnvironmentFile`, and restart it.

Sign in at `/admin/login` with the new token. Every admin signs in once more,
those who use your own sign-in provider included.

If others could reach the server while it had an example value, also give
`apiJwtSecret` and `mcpJwtSecret` of the `auth` block on `/admin/config` new
values and restart, which signs everybody out, agents too. Then check Admin
Users, OIDC Config and the config history.

## File System Issues

### Permission Denied on Storage

```bash
# The server runs as uid 65534, and only it may read them: storage holds
# the database, certs the TLS key.
sudo chown -R 65534:65534 storage certs
sudo chmod 0700 storage certs
```

### Disk Space Full

```bash
# Check disk usage
df -h

# Clean Docker artifacts
docker system prune -a

# Backup and cleanup old attachments
tar -czf storage-old-$(date +%s).tar.gz storage/
```

## Database Issues

### SQLite Database Locked

```bash
# Restart container
docker compose restart agentrq

# If persistent, migrate to PostgreSQL (recommended)
```

### PostgreSQL Connection Pool Exhausted

```bash
# Check active connections
docker compose exec postgres psql -U postgres -c "SELECT * FROM pg_stat_activity;"

# Restart PostgreSQL
docker compose restart postgres
```

## Network Issues

### Cannot Reach AgentRQ from Another Machine

1. Check firewall:
   ```bash
   sudo ufw allow 2026/tcp  # Linux
   ```

2. Check binding:
   ```bash
   docker compose logs agentrq | grep -i "listen\|bind"
   ```

3. Use correct hostname/IP:
   - Local: `localhost:2026`
   - Network: `<your-ip>:2026`
   - Domain: `your-domain.com`

### Agents Get `403 Forbidden: invalid Host header`

A request that reached the server over loopback (`localhost` or `127.0.0.1`),
as from a proxy on the same host, is served by the MCP endpoints only under
`localhost` or the server's own names: the domain and its app and MCP hosts.
Set the domain (`AGENTRQ_DOMAIN`), have the proxy pass the client's `Host`
header on unchanged, without a port, and point agents at the MCP host rather
than an allowed host. See
[Behind a load balancer or proxy](SETUP_PRODUCTION.md#behind-a-load-balancer-or-proxy).

### Regions

- **The server stops at start, naming `app.baseUrl`**: the base URL is another
  region's host, `app.<domain>` included in a region that is not home. Leave
  `AGENTRQ_BASE_URL` unset, or set it to the region's own app host. The value
  is stored at the first start, and a stored value wins over the env var, so
  once it is stored, delete the stored `app` settings and start again: they
  are copied from the env vars once more.

  ```sql
  DELETE FROM _app_configurations WHERE config_key = 'app';
  ```
- **A host answers that it belongs to another region**: DNS or the proxy sends
  that name to the wrong region's server. See
  [Regions](SETUP_PRODUCTION.md#regions-optional).
- **A token is refused as "from another region"**: the agent, machine or
  desktop app uses another region's address. Use the one the message names.
- **The sign-in page offers no region, and signing up is refused**: the list
  is not saved, or the server has not restarted since. Until then a region
  creates no account but the root administrator's.

## Getting Help

1. **Collect debug info**:
   ```bash
   docker compose logs agentrq > logs.txt
   docker compose ps > status.txt
   docker compose version > version.txt
   ```

2. **Open GitHub issue**: https://github.com/agentrq/agentrq/issues

3. **Join Discord**: https://discord.gg/xFSMaEA2b2

4. **View docs**: https://agentrq.com/docs
