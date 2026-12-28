# The server's config, stored in the database

- **After the first start the database wins over yaml and env vars.** `app.Load`
  seeds each block of base.yaml into `_app_configurations` (encrypted with
  `auth.secretsEncryptionKey`) only when its row is missing, then lays the rows
  over yaml. A new env var default does nothing on a server already running;
  a new *field* is added to the stored row with its yaml value at the next
  start. A field removed from yaml is copied to the `_setAside` row, for an
  add-on that `Adopts` it: moving a setting without one loses it.
- **A field yaml no longer has stays in its row, and `stored` hides it.** An
  older release run again fills one it misses from env vars, which would then
  replace what an admin saved. So write a block only through `withDropped` or
  `blockRow`, and never give a dropped field's name a new meaning.
- **`_setAside` and `_adopted` are rows but no blocks**: `stored` leaves them
  out, or they would be laid over the config.
- **The config page saves a block with its `revision`**, its row's nonce: a
  start can change an add-on's block under an open page, whose masked secret
  would then stand for another client's.
- **A config rollback puts `_adopted` back too** (`rollBackAdoptions`), or an
  add-on's older copy looks like an admin's edit and stops following. `own`
  stays: it says what a server did, not what the config was. Where yaml has
  dropped the source, it is left alone, or the source undoes the rollback.
- **`Load` runs in `appconfigs.Change`, under one lock**: row locks alone miss
  the rows another instance is adding, and it would adopt from half a move. On
  SQLite its first statement writes: an operator's own `_pragma` DSN has no
  `_txlock=immediate`, and a read first ends in "database is locked".
- **A renamed env var keeps its old name working** (`config.renamedEnv`), and
  two different values stop the start. A renamed *stored* field also needs its
  rows rewritten before `reconcile`, which leaves the old field out.
- **`AGENTRQ_SECRETS_ENCRYPTION_KEY` holds two keys while it changes**, told
  apart only in `config.splitSecretsKey`, by length: a comma can be part of a
  key, and a wrong split writes what nobody can read. The second key is no
  setting. No guide names the variable's old name.
- **A new server refuses a published or blank encryption key**; one that has
  run starts as before. An unset or empty key is filled in code
  (`orBuiltInKey`), never yaml, which keeps an empty env var and would leave
  nothing able to open what it stored.
- **A new server refuses an example or blank JWT secret; one that has run makes
  itself a new one** (`renewSecrets`), by the stored value, never a mark that it
  was done: a backup put back holds the example again. New means no config
  row, account or workspace: before v0.16.0 no config was stored. It is asked
  before `Change` writes anything, or a second start would pass. A blank stored
  one takes the env var's (`fillUnsetSecrets`): older releases stored it, then
  refused to start for good. A secret
  shown in a guide or script joins `publishedJWTSecrets`.
- **What waits for a restart is this process's own answer**: `Load` keeps the
  blocks it gave the server, and `List` names the settings stored since that
  differ, never their values. A setting that takes effect at a save must say so
  through `Params.Saved`, or the page asks for a restart nobody needs. The
  license says so only on a server without add-ons, which keep the one they
  were built with. Another
  instance is not told of a save: it reads the license again every few seconds
  (`Follow`), and for any other block goes on saying that it waits.
- **A new block or setting needs no admin page work**: it is seeded and shows
  on `/admin/config`, whose forms are built from the stored JSON. A new
  startup check goes in `checkStart`, which `Load` also asks before it stores
  anything: a refused env value, once stored, wins over the mended one. What
  only a save should refuse, as the server starts with it, goes in
  `checkConfig`. `checkStart` runs in `Load`'s transaction: it reads no database.
- **A secret is masked by its setting's name, never by its value's type**: an
  env var of digits reads as a number. `keepsText` keeps one yaml would change
  (`0012345` reads as 5349) as text.
- **Every write to `_app_configurations` but `Load`'s goes through
  `appconfigs.Replace`**, which keeps the config it replaces in
  `_app_configuration_histories`: a write beside it loses a version. `Check`
  runs before that transaction, never in it, as it reads the database itself
  and would wait forever for a server's only connection.
- **The history's `val` is the rows as stored**, encrypted already. The key
  changes only through `agentrq rekey` (docs/ENCRYPTION_KEY.md), which
  encrypts the config, its versions and every other sealed column again.
  **A new sealed column joins `rekey.CoreColumns`, and a save never writes
  back the encrypted text it read.**
- **A rollback reconciles like a start**, so a version from an older release
  never drops the settings added since.
- Env-only, never stored: `postgres`, `sqlite`, `idgen` (`envOnlyBlocks`) and
  `auth.rootAccessToken`, `auth.secretsEncryptionKey`, `mcp.host`,
  `regions.current`, `regions.home` (`envOnlyFields`). The admin pages show the last three.
  `mcp.host` is env-only because the cluster proxy hands it to every
  instance: a stored value would outlive a change there.
- **A server with accounts can't change its region** (`controller/region`):
  `_server_regions` keeps the one it last ran as, and both a start and a save
  compare with it. It is recorded once the
  server listens, never by a save or a failed start, or a typo is permanent.
- **In a region, `app.baseUrl` left at its default is the region's own app
  address** (`newDeployment`). The one `hosts.Deployment` it builds goes to
  everything that names a host or a URL: never build another, or it misses the
  region. A base URL at another region's host stops the start.
- **`mcp.host` set to BaseURL's host serves MCP by path only**: `CoreMCPHosts`
  stays empty there, or every web app page would answer as MCP. A separate
  MCP host must be under the domain with the app's, or its consent page never
  sees the `.domain` session cookie. Empty keeps today's hosts exactly.
- **`AGENTRQ_REGION` alone puts the server at its region's hosts**, list or no
  list: the list is entered in the web app, which must answer there first.
- **Self-hosters set regions up from `docs/SETUP_PRODUCTION.md#regions-optional`
  alone**, and `scripts/setup.sh` asks for one: a change to a region's env
  vars, hosts, callbacks or sign-up changes them in the same PR.
- **In a region the session cookie is the app host's alone**, or every region
  would be sent the others' sessions. So the MCP hosts never see it, and
  `server.authorizeOnApp` sends an OAuth authorize there on to the app's host.
- **In a region, a sign-in never makes an account**: only a sign-up that chose
  this region does, as an account can't move. `FindOrCreateUser` checks it, and
  the choice travels in the provider's signed `state`, never in the callback's
  query. A callback without a state of ours signs nobody in: login CSRF. `agentrq_region` is a hint anyone can write: it only preselects.
- The outbound proxy (`HTTPS_PROXY`, `HTTP_PROXY`, `ALL_PROXY`, `NO_PROXY`) is
  the environment's, not config: no `AGENTRQ_` name, no row. The SDKs read
  those names themselves, and net/http only once per process, so
  `egress.Start` must stay the first thing `main` does.
- **Every email goes through `controller/maildelivery`** (`app.go`), never the
  smtp service: it keeps the last failure the SMTP tab shows, and takes
  addresses out of an error before it is logged.
- **A send is retried only after a 4xx reply or a failed dial**, and counts as
  sent once the server took the message, or an email goes out twice.
