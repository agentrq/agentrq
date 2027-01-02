# Cluster mode

Several instances behind the cluster proxy, which sends each account's
requests to one instance. This note covers only the instance's side: what it
serves, and the signed calls it accepts.

- **Off, nothing of it runs.** Every piece is built inside
  `if cfg.Cluster.Enabled` in `app.New` (`app/cluster.go`): no listener, no
  route, no middleware, no goroutine. Keep new cluster code behind the same
  `if`, and test its off path.
- **`app` only wires cluster mode**: config, `checkCluster`, building,
  starting and stopping. SQL lives in `repository/clustermembers` and
  `clusternotices`; the rules in `controller/clustermembers` (beats, lock,
  fencing), `clusternotify` (offer, owner-only apply, join fence) and
  `clusteraccounts` (release, claim, fence sweep); `service/pglisten`,
  `clusteraddr` and `clustermetrics` have types of their own. A controller
  never imports another: it declares the small port it needs (`Owned`,
  `Fencer`, `Metrics`), and `app` wires it.
  `backend/.golangci.yml` enforces the layers and bans `errors.New` there:
  an error is a `const ErrX err`, and keeps its text, which operators read.
  Start and stop order is in `clusterNode.serve`/`shutdown`: fencing depends
  on it.
- **The `cluster` block is env-only** (`envOnlyBlocks`): the instance id and
  internal address differ per instance, and the stored config is shared, so a
  row would give every instance the same ones. A new requirement goes in
  `checkCluster`, which runs in `New` and in `checkConfig`, so an admin save
  (say, skills back to local) cannot stop the next start.
- **The admin's view is read-only, and only in cluster mode**:
  `GET /admin/v1/cluster` (`controller/clusterstatus`) is registered inside
  the same `if`; off, it is a 404 and the config page hides its tab. Only
  whether each secret is set goes into the controller, so no value, length
  or mask can reach the view.
- **`/internal/v1/*` is served only on the internal listener**, a second Fiber
  app on `cluster.internalAddr`, never on the public router. The verify
  middleware in `handler/internalapi` runs before every route there. A new
  route goes on the group `internalapi.New` returns.
- **Every internal call is signed, both ways** (`service/clusterauth`). It
  carries `X-AgentRQ-Cluster-Protocol` (`1` or `2`), `X-AgentRQ-From-Instance`,
  `X-AgentRQ-Account` (empty on a call about no one account),
  `X-AgentRQ-Cluster-Time` (unix seconds) and `X-AgentRQ-Cluster-Signature`:
  `v1=` and the hex HMAC-SHA256, under the shared secret, of `Canonical`, in
  both protocols. **An instance accepts a new protocol a release before the
  cluster proxy sends it**, or every call is refused. The signature does not
  cover the version, so never branch on it beyond ping's echo. A call in another
  protocol is `400` `{"error":"cluster_protocol_unsupported"}`;
  a missing header, a time that is not unix seconds or is more than 60 s off,
  or a signature no secret (`secret`, then `secretPrevious`) makes is a bare
  `401`. Every refusal is counted by reason in
  `agentrq_cluster_internal_refusals_total`.
- **The signature covers the raw target**: verify `c.OriginalURL()` and
  `c.BodyRaw()`, never a parsed path, decoded query or decompressed body.
  `hmac_vectors.json` and `hmac_vectors_v2.json` in
  `service/clusterauth/testdata` pin the signing: changing one, or the
  signing, is a protocol change, and a new protocol gets a file of its own.
- **The owned set records `X-AgentRQ-Account` from a trusted proxy's own
  address**, so its middleware wraps *outside* `clientip`, which rewrites
  `RemoteAddr` to the client. It wraps the whole router, so the mux routes
  (SSE, WebSockets) are recorded as well as Fiber's.
- **An instance dials only Postgres and S3**: never another instance, never
  the cluster proxy, which alone calls instances. What crosses instances goes
  through the database (below). `TestAClusterInstanceDialsOnlyPostgresAndS3`
  records every connection the process opens while the cluster paths run: a
  new outgoing call fails it, so put it behind the database instead.
  `AGENTRQ_CLUSTER_PROXY_URL` is no longer read: an instance that still sets
  it starts as if it were unset.
- **`ssl.enabled` is refused in cluster mode**: TLS is terminated in front of
  the instances. Each would otherwise renew the same certificate on its own,
  with no shared lock, and overwrite the others' copy in S3. With it off,
  the internal address must avoid only `app.port`. `ssl` is a stored block:
  once a server has started with it on, turn it off on `/admin/config`, since
  the env var no longer wins. With `app.cookieSecure` unset, the auth cookie
  is Secure in cluster mode, as it is with `ssl` on.
- **An address may be a port alone** (`:8080`). Instances run with host
  networking on private hosts, in no DNS, so at startup the host is the
  source address the kernel picks to reach Postgres (`clusterAddrDetector`:
  a UDP connect, which sends nothing). It checks every address the driver
  may fall over to, in its order and with its own lookup (PGHOST and PGPORT
  included), and they must all leave from one address: the driver may dial
  any of them. Loopback, link-local or unspecified, a unix socket, or a name
  that does not resolve stops the start: set the full host:port, as when
  Postgres is on the instance's own host. A full host:port is never
  touched, and the internal listener binds exactly what is advertised,
  never every interface (`newClusterNode` refuses a port alone). Detection
  runs in `New` only: `checkCluster`, run on an admin save too, must not do
  DNS. Never wrap the DSN parser's error: it may quote the password.
- **The instance id defaults to `node-<node>`** (`processInstanceID`), the
  node held in the database (node leases, below), so unique among live
  instances and kept by a host across restarts. The cluster, paired
  machines and site tools all read that one id; with cluster mode off it is
  `instanceID`'s, as before. Every beat takes the row only when it holds
  this instance's addresses or is stale, in one statement: a first beat
  that changes no row stops the start, as another live instance has the
  id, and a later one fences this instance, so two never flap. A separate
  read before the first beat would let twins starting together both pass.
- **Ping** (`GET /internal/v1/ping`) answers `{"instanceId","protocol"}`, the protocol
  being the call's own.
- **Membership** (`controller/clustermembers`), on Postgres only: a database
  handed to `New` that is not Postgres, in tests, runs without it.
  - **It and the node lease have pools of their own** (`repopg.Aside`,
    `openClusterPools`). On the server's pool, requests that hold every
    connection fence the instance after 3 s and lapse its lease after 25 s;
    the beat's connection is its alone, or slow reads fence it too. A beat
    that fails on it goes over the others: a full database refuses a redial.
  - Every second each instance upserts its row in the UNLOGGED
    `cluster_instances` (`cluster.upstreamAddr`, `internalAddr`, `last_seen`
    = `now()`). Shutdown sets `draining` first, and waits, before anything
    else stops, until the list without it is in force and it has fenced (up
    to two leads: a list may be waiting already). With no other live instance
    to take over, it does not wait: a list is never published empty. It asks
    every tick, or servers stopped together wait for each other. A failed beat is counted,
    never fatal. Postgres 14 or later, for `idle_session_timeout`: an older
    server stops the start.
  - One instance holds `pg_try_advisory_lock(membersLockKey)` on a session of
    its own, which gets, with the lock only, `idle_session_timeout`,
    `idle_in_transaction_session_timeout` and `tcp_user_timeout` of three
    ticks: a holder cut off mid-transaction must not keep the lock for hours.
    A session that misses the lock goes back to the pool untouched. It reads the live set (a beat within 3 s, not draining) and
    inserts a list into the logged `cluster_member_lists`, both **on that
    session**: a session that lost the lock is dead, so it can never write.
    A list gets `epoch` n+1 and `effective_at` = `now()` + 5 s. It is never
    updated, never empty, and never published while another waits for its
    time, so there is at most one `next`. Any error closes the session, which
    drops the lock. A commit answered too late is such an error, and its list
    stands: never publish from memory, read the newest. Every 60 s the holder deletes beats older than a minute
    and lists older than the one in force.
  - **Every time is the database's.** Never compare a row's time with
    `time.Now()`: only durations are measured locally.
  - `GET /internal/v1/members` answers `{"now","current","next"}`, each list
    `{"epoch","effectiveAt","members":[{"id","upstreamAddr","internalAddr"}]}`,
    or `null`. A failed read is `503` `{"error":"cluster_members_unavailable"}`.
    `"formerAccounts":[{"former","account"}]` names the instance's moved
    accounts to the cluster proxy, in decimal; left out when there are none.
  - **Fencing.** An instance starts fenced. It is unfenced once a list in
    force names it, at its own addresses: back under its id at a new
    address, it waits for the list that sends traffic there. Timers armed from the `next` it read switch it at that
    list's `effectiveAt`: a fence never late (less the read's time), an
    unfence never early, so an old owner stops before a new one starts. It
    also fences 3 s after its last beat landed, which disarms an unfence and
    refuses any until a beat lands.
    Failing reads alone never fence it: still listed, it would answer 503
    for accounts nobody else takes. **They do once a list may have left it
    out** (`doubt.go`): a beat's answer tells that its row was gone or 3 s
    old, or it is draining. Then it fences by the earliest time that list
    could be in force, and only a read opens it again: after any wait, a
    publisher that cannot use the lists either has left that list in force.
    While in doubt it also reads with a longer limit, or a slow database
    would fence it. **Time since a beat is measured on two clocks**: Go's,
    and every timer, stands still while a machine is suspended; the one
    since boot does not. Never the wall clock: setting it would close a
    healthy instance.
    **Two can still serve an account for a few seconds** when the database's
    clock jumps forward while a list waits, no clock shows a suspend (a VM
    paused by its host, or not Linux), or a list's commit takes over a tick
    and the reads then fail. The price: an instance in doubt whose reads go on
    failing answers `503` until one works
    ([what an operator does](../SETUP_PRODUCTION.md#closed-instances-in-cluster-mode)).
    **Every call of the fencer is under
    `mu`**, the tick's repeated one too: one that lands after an unfence
    closes the instance for good. **A read sent before a switch never
    undoes it**, nor does one in the moment an early fence came ahead of the
    list; one set aside is read again at once. Every other read is judged: a
    database clock that steps back must be followed by every instance, or a
    new one serves beside an old one, so never tell a stale read by the
    database's time alone. A list is known by its time, never its number
    alone: after a failover that lost one, the next takes that number.
    Fenced, it empties the owned set, refuses `Record`, lets go of every
    ACP link and MCP server here, again on each tick while fenced, as a
    request in flight at the fence may have made one, refuses a public request the proxy
    stamped with an account, and answers every internal route but ping,
    members, the Slack lookup and release, with `503`
    `{"error":"cluster_fenced"}`. The proxy matches that body byte for byte:
    say anything more in a header. **New owner-only work, an event consumer
    included, must check `clusteraccounts.Controller.Fenced`, and whatever a release
    forgets per account, a fence must forget too.**
- **A Slack request runs on its account's owner only, and no instance
  re-sends one.** Slack's requests carry no AgentRQ credential, so the
  cluster proxy first asks an instance `POST /internal/v1/slack/account`
  (`{"path","contentType","timestamp","signature","body"}`, the body Slack's
  raw bytes in standard base64). It verifies Slack's signature over the raw
  body first (a bare `401`), then finds the account with
  `handlerslack.Account`, the same reading the public handlers and
  `slackctrl.Accounts` do: `200 {"account":"<decimal>"}`, or `""` for a
  request that touches no account (`url_verification`, an unknown thread or
  command, a channel the command's Slack team has not linked). An unreadable body is `400 cluster_slack_invalid`; a
  failed or late lookup (500 ms) is a bare `503`, **never `""`**, which
  would send it to any instance.
- **An app's request goes by the account its token names**
  (`addon.AppTokenAccount`), never by a cookie beside it: `sessionHome` answers
  one stamped otherwise, or not at all, with a `503`.
- **On the public `/slack/events`, `/commands`, `/interactions`**,
  `handlerslack.Owner` (cluster mode's `Params.Wrap`) runs a request only if
  its account is the `X-AgentRQ-Account` a *trusted* proxy stamped, read
  from the request's context (`clusteraccount.Stamped`: by then `clientip`
  has rewritten the peer), or if it acts for none. Another account's stamp
  or none, or its own lookup failing or passing 500 ms, is a bare `503`
  before the handler, so nothing runs. Slack retries an event, but never a
  command or a button press: those show Slack's error. Off, `Wrap` is nil and the handlers are registered as they are.
  `/slack/oauth/callback` only sends the person's browser on to the web app,
  so any instance answers it, and it is never wrapped.
  Both steps count in `agentrq_cluster_slack_requests_total{path, step,
  result}`.
- **Release** (`POST /internal/v1/accounts/{id}/release`, `{id}` equal to the
  signed `X-AgentRQ-Account`) ends the account's ACP links with
  `errAccountReleased`: teardown then blocks no idle task, and a cut turn gets
  its footer but no connection-lost note, since the new owner carries it on; one
  the new owner can take over (acp-native.md) gets neither. A
  dropped socket would block them after the grace window. A goodbye's grace
  timer armed before the release blocks nothing either (`Hub.releasesOf`).
  `CloseAccount` waits, up to `releaseWait`, for the links' teardown, so what
  it says is said while the account is still owned here. Release then removes
  the MCP servers of the workspaces the account owns, and drops it from the
  owned set. Idempotent: a link admitted after a first call is in its grace
  window when a second comes, and release still ends it. Off, the route does
  not exist.
  - The body is empty. An `{id}` that is not an account key answers `400`
    `{"error":"cluster_account_invalid"}`; one that is not the signed
    `X-AgentRQ-Account` answers `400` `{"error":"cluster_account_mismatch"}`,
    so a signature for one account never releases another. Success is `200`
    `{"account":"<key>","acpLinks":<n>,"mcpServers":<n>}`, both `0` for an
    account that held nothing, sent once the links have torn down (within
    `releaseWait`, 10 s): a caller's timeout must be longer.
  - MCP servers are matched by their workspace's owner, and that is every
    server: each `Manager.Get` follows an owner-only `CheckWorkspaceAccess`,
    so a server's user is always its workspace's owner.
- **Once per account, not once per instance.** Off, the git sync retries
  every failed account at start; on, it retries none, and an account's
  failed sync is queued when it joins the owned set (`GitSyncJoined`, one
  indexed read), so only its owner pushes it, and, like the boot retry, once
  a process: a re-join after a release is not checked again. A job that
  runs "for every account" at start belongs in the owned set's onJoin, not
  in `New`.
  - Known gaps: a failed push is retried at the account's next request, not
    at start, so an idle account waits. A push queued before a release
    still runs on the old instance, and a team workspace's row is pushed by
    whichever member's push reaches it, so two instances can push one
    branch at once; the next push, which compares digests, settles it.
- **A cache filled where a row is read misses on N-1 instances.** Hook
  labels read the registration and its hook on a miss, in cluster mode only
  (`hook.Params.OnLabelRead`); off, a miss stays `unknown` and reads nothing.
- **A daemon connect without `X-AgentRQ-User-Id` is 401**, before the
  handler, as the proxy answers it: served here, the machine would register
  on an instance its owner's pages never reach. Off, it is served as before.
- **A moved machine names its old account until agentrqd has stored the new
  one**, so the proxy may bring it to the old account's instance. To a proxy
  that sends `X-AgentRQ-Cluster-Follows-Moves: 1`, that instance answers `421`
  with the machine's account, decimal, in `X-AgentRQ-Cluster-Moved-To`, before
  the upgrade, and the proxy takes the connect there. It compares the trusted
  stamp, never `X-AgentRQ-User-Id`: that still names the old account where the
  proxy brought it on. Without such a proxy, the instance takes the connect.
  Unless the machine's account is in its owned set too, it sends
  `accountMoved` after the hello and ends the connection, without the machine
  ever showing as online there: nobody could start an agent on it. An agentrqd
  older than that message tries again, after up to a minute each time, until
  it is updated.
- **Node leases** (`controller/nodelease` on `repository/nodelease`; `app`
  only claims before `idgen.New`, starts, and releases at shutdown), on
  Postgres only: every host runs the same config, so `idgen.node`
  (`AGENTRQ_NODE_ID`) is optional.
  - Unset, the instance leases a number from the logged
    `cluster_node_leases` before `idgen.New`; set, it registers exactly that
    one, `pinned`, and is refused while another holder has it live or in
    quarantine. Leasing never picks a pinned number, so a hand-set host and
    a leased one never collide.
  - **A number is always 1-1023, checked three times**: the pick reads only
    `generate_series(1, 1023)`, the column has a `CHECK`, and
    `nodelease.CheckNode` refuses anything else before `idgen.New`. Never let
    0 or 1024+ through: monoflake keeps 10 bits, so 1025 mints node 1's ids.
    All 1023 held stops the start; nothing wraps or is reused early.
  - Claims run in one transaction under `pg_advisory_xact_lock(lockKey)`,
    and the claim's `ON CONFLICT … WHERE` refuses a live row and another
    holder's row until `expires_at` + 10 min (database clock). The holder is
    `cluster.instanceId`, else the host name: a restart gets its number back
    (a clean stop sets `released_at`, which frees it at once for its own
    holder only); after a kill -9 it waits up to TTL + margin for its old
    lease to lapse, and a row still renewed after that is a live sibling on
    the same host, so it takes a fresh number.
  - TTL 30 s, renewed every 3 s by token; released last in `Shutdown`.
    **25 s without a renewal lapses the lease**: only the same token ends it.
    Never switch numbers in a running process: `node-<N>` names it elsewhere.
  - **Lapsed, `NextID` panics and GORM refuses every statement.** A background
    job must recover and mint no id it needs not; a write through `db.DB()`
    is not refused, so make none.
- **Metrics** are `agentrq_cluster_*` (membership: `heartbeats_total`,
  `members_lock_held`, `member_lists_published_total`, `fences_total`,
  `fenced`; the lease: `node`, `node_lease_renewals_failed_total`,
  `node_lease_lapsed`), built in `newClusterMetrics`, which
  `New` calls only in cluster mode: a nil `*clustermetrics.Metrics` is how a piece
  built before the node knows cluster mode is off.
- **Connection gauges count this instance only.** Sum across Prometheus targets for cluster totals. Publishing cluster-wide totals on each instance would multiply the result.
- **Events for an account owned elsewhere go through Postgres LISTEN/NOTIFY,
  never through an internal call**, and exactly one instance applies each:
  the account's owner (`controller/clusternotify`). Cluster mode therefore needs
  Postgres; `checkCluster` refuses SQLite. Two kinds share one channel,
  `agentrq_cluster`:
  - `event`: `Bus.publish` hands the notifier (`Bus.Forward`) an event for a
    user with no account stream here. An owned account's is dropped, as off,
    since it has no stream anywhere; a transient one is never sent.
  - `crud`: the notifier reads the CRUD topic (`homeCRUD`), and takes each
    task or message event whose `userId` is outside the owned set. The owner
    runs only the consumers that hold state in its memory: the supervisor's
    task listens and allow-all. **Machine disable and removal reach every
    instance**, even behind a fence. A former owner may still hold the socket.
- **Sending never waits on the database.** Four workers, each with a queue of
  256, picked by the account hash, so an account's events keep their order. A
  full queue drops and counts. A worker runs `SELECT pg_notify` on the pool,
  in no caller's transaction, within 3 s; a failure is dropped and counted,
  never retried. The payload is `{"id","origin","account":"<decimal>","kind",…}`,
  the event's own fields after (`workspaceId`, `event`; or `action`,
  `resourceType`, `resourceId`). Past 7,900 bytes, the whole notice goes into
  the UNLOGGED `cluster_notices` table, and the notification carries only
  the header and `"row"`.
- **Receiving, in this order:** drop its own `origin` (it ran here); ignore an
  account not in the owned set; drop it behind the fence (below); drop an `id` already applied (a bounded set
  of the last 4,096); take an oversize body (`DELETE … RETURNING`, so only the
  owner reads it); then `Bus.Deliver`, or the in-memory consumers. **A
  received event is never published again**: not on the bus's forwarding,
  not on the CRUD topic. Otherwise push, email, Slack, telemetry, add-on and
  named events would run twice, and the event would bounce. The `id` is
  random for another reason too: Postgres folds identical payloads notified
  in one transaction.
- **A new owner is fenced.** Owned sets never overlap, but each instance
  checks ownership when its own listener receives a notice. A new owner whose
  listener is behind could apply one its old owner already applied. So, on
  joining (onJoin), the instance notifies itself a `fence` and drops the
  account's notices until a fence comes back (every listener receives in
  commit order). A release forgets the account, so it is fenced again on
  rejoining. A notice for an account with no fence back for 5 s sends
  another, and any fence since the join admits. Never apply a notice by
  ownership alone. Another instance's fence for an admitted account is a
  claim, as the proxy may skip a release: the listener drops the account
  before its next notice, then lets go as a release does (`claimedAway`,
  `agentrq_cluster_accounts_claimed_away_total`, zero when nothing skips).
  **Whatever a release forgets, a claim forgets too.** A fence no longer
  awaited (admitted, released or claimed since) is never sent, or it would
  claim for an instance that let go.
- **At most once, never twice.** The listener has a pgx connection of its
  own, not the pool. It creates the table if missing, then `LISTEN`s, and
  reconnects with backoff (250 ms doubling to 15 s). After 30 s with no
  notification it pings, within 3 s: a failover can leave a dead socket
  that sends no error for minutes. What is sent while it
  is away is lost: nothing replays. Every instance sweeps notices older than
  5 minutes each minute.
- **Counted** in `agentrq_cluster_notify_total{kind,result}`, the result being
  `published`, `applied`, `ignored_not_owner`, `dropped_self`,
  `dropped_fenced`, `dropped_duplicate`, `dropped_overflow`, `dropped_failed` or `oversize`. The
  listener is counted in `agentrq_cluster_notify_listening` and
  `agentrq_cluster_notify_listener_connects_total{result}`, the sweep in
  `agentrq_cluster_notify_swept_total`.
- **Gate an event on `Bus.Listening`/`AnyListening`, never
  `UserSubscribed`**: in cluster mode they are true for an account owned
  elsewhere, and always, respectively. A check of pages open here alone
  skips the event the notifier would have sent, as team task and skill
  events and add-ons' `Live` once did.
- **An account's queue comes from a hash of its id**, never `id % n`: an
  id's low bits are the node that made it, so one node's accounts would
  share one worker.
