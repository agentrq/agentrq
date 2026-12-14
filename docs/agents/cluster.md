# Cluster mode

Several instances behind the cluster proxy, which sends each account's
requests to one instance. This note covers only the instance's side: what it
serves, and the signed calls it accepts and makes.

- **Off, nothing of it runs.** Every piece is built inside
  `if cfg.Cluster.Enabled` in `app.New` (`app/cluster.go`): no listener, no
  route, no middleware, no goroutine. Keep new cluster code behind the same
  `if`, and test its off path.
- **The `cluster` block is env-only** (`envOnlyBlocks`): the instance id and
  internal address differ per instance, and the stored config is shared, so a
  row would give every instance the same ones. A new requirement goes in
  `checkCluster`, which runs in `New` and in `checkConfig`, so an admin save
  (say, skills back to local) cannot stop the next start.
- **`/internal/v1/*` is served only on the internal listener**, a second Fiber
  app on `cluster.internalAddr`, never on the public router. The verify
  middleware in `handler/internalapi` runs before every route there. A new
  route goes on the group `internalapi.New` returns.
- **Every internal call is signed, both ways** (`service/clusterauth`). It
  carries `X-AgentRQ-Cluster-Protocol: 1`, `X-AgentRQ-From-Instance`,
  `X-AgentRQ-Account` (empty on a call about no one account),
  `X-AgentRQ-Cluster-Time` (unix seconds) and `X-AgentRQ-Cluster-Signature`:
  `v1=` and the hex HMAC-SHA256, under the shared secret, of `Canonical`. A
  call in another protocol is `400` `{"error":"cluster_protocol_unsupported"}`;
  a missing header, a time that is not unix seconds or is more than 60 s off,
  or a signature no secret (`secret`, then `secretPrevious`) makes is a bare
  `401`. Every refusal is counted by reason in
  `agentrq_cluster_internal_refusals_total`.
- **The signature covers the raw target**: verify `c.OriginalURL()` and
  `c.BodyRaw()`, never a parsed path, decoded query or decompressed body.
  `service/clusterauth/testdata/hmac_vectors.json` pins the signing:
  changing it, or the signing, is a protocol change.
- **The owned set records `X-AgentRQ-Account` from a trusted proxy's own
  address**, so its middleware wraps *outside* `clientip`, which rewrites
  `RemoteAddr` to the client. It wraps the whole router, so the mux routes
  (SSE, WebSockets) are recorded as well as Fiber's.
- **Calls to another instance** go through `service/clusterclient`, signed and
  sent to the cluster proxy's `cluster.proxyUrl`, which hands each to the
  account's owner. It never uses `HTTPS_PROXY` and never follows a redirect:
  either would carry a signed internal call somewhere else.
- **Ping** (`GET /internal/v1/ping`) answers `{"instanceId","protocol"}`.
- **Membership** (`app/cluster_members.go`), on Postgres only: a database
  handed to `New` that is not Postgres, in tests, runs without it.
  - Every second each instance upserts its row in the UNLOGGED
    `cluster_instances` (`cluster.upstreamAddr`, `internalAddr`, `last_seen`
    = `now()`). Shutdown sets `draining` first: with `app.drainDelay` over
    6 s the list without it is in force before it stops serving. A failed
    beat is counted, never fatal.
  - One instance holds `pg_try_advisory_lock(membersLockKey)` on a session of
    its own. It reads the live set (a beat within 3 s, not draining) and
    inserts a list into the logged `cluster_member_lists`, both **on that
    session**: a session that lost the lock is dead, so it can never write.
    A list gets `epoch` n+1 and `effective_at` = `now()` + 5 s. It is never
    updated, never empty, and never published while another waits for its
    time, so there is at most one `next`. Any error closes the session, which
    drops the lock. Every 60 s the holder deletes beats older than a minute
    and lists older than the one in force.
  - **Every time is the database's.** Never compare a row's time with
    `time.Now()`: only durations are measured locally.
  - `GET /internal/v1/members` answers `{"now","current","next"}`, each list
    `{"epoch","effectiveAt","members":[{"id","upstreamAddr","internalAddr"}]}`,
    or `null`. A failed read is `503` `{"error":"cluster_members_unavailable"}`.
  - **Fencing.** An instance starts fenced. It is unfenced once a list in
    force names it. It fences when the list in force leaves it out, at that
    list's `effectiveAt` (a timer armed from the `next` it read, never late),
    or 3 s after its last beat landed. Fenced, it empties the owned set,
    refuses `Record`, lets go of its accounts' ACP links and MCP servers, and
    answers every internal route but ping, connections, members and release
    with `503` `{"error":"cluster_fenced"}`. **New owner-only work, an event
    consumer included, must check `clusterNode.fenced`.**
- **Slack runs on the account's owner**: its requests carry no AgentRQ
  credential, so in cluster mode `slackctrl.Home` finds the account before
  anything touches `MCPManager` or spends a cap, and re-sends a call owned
  elsewhere to `/internal/v1/slack/*`, which runs the *unwrapped* controller,
  so nothing is re-sent twice. Slack's signature is checked where Slack's
  request lands, before any re-send; the owner trusts the signed cluster
  call, but finds the call's account again and refuses one that is not the
  signed `X-AgentRQ-Account` (`400 cluster_account_mismatch`). A slash
  command waits at most 2.5 s for the owner, lookups included, inside Slack's
  3 s; past it the owner may still create the task, so the reply never says
  to try again.
  The routes are `POST /internal/v1/slack/` + `events` (Slack's event
  payload), `commands` (`{"channelId","text"}`, answered `200` with Slack's
  reply `{"text","ephemeral","error"?}`), `approvals` and `permissions` (a
  button press, `{"actionId","channelId","messageTs","userId","userName"}`).
  All but `commands` answer `202` at once; a bad body is `400`. Each call is
  counted in `agentrq_cluster_slack_calls_total{path, where}`, `where` being
  `local`, `forwarded`, `received` or `refused`.
- **Release** (`POST /internal/v1/accounts/{id}/release`, `{id}` equal to the
  signed `X-AgentRQ-Account`) ends the account's ACP links with
  `errAccountReleased`: teardown then blocks no idle task, and a cut turn gets
  its footer but no connection-lost note, since the new owner carries it on. A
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
  - Known gap: MCP servers are matched by their workspace's owner, so a
    teammate's server for a team workspace is not released with the teammate.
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
- **Metrics** are `agentrq_cluster_*` (membership: `heartbeats_total`,
  `members_lock_held`, `member_lists_published_total`, `fences_total`,
  `fenced`), built in `newClusterMetrics`, which
  `New` calls only in cluster mode: a nil `*clusterMetrics` is how a piece
  built before the node knows cluster mode is off.
- **Counts across instances never fail.** `/pub/stats` re-reads its totals
  every 30 s in cluster mode with telemetry stored, since every instance
  writes them; a read only raises a total, as the database lags this
  instance by its unflushed telemetry. The internal
  listener serves `GET /internal/v1/connections`, signed and with no account:
  `{"instance":"<AGENTRQ_INSTANCE_ID>","byAccount":{"<account key>":<streams>}}`.
  Admin stats read the cluster proxy's `GET /internal/v1/fanout/connections`
  (`controller/clusterconnections`), which answers
  `{"byAccount":{...},"instances":[...],"missing":[...]}`, the streams of the
  instances that answered summed by account. A proxy failure, or a missing
  instance, still shows what was counted, with `cluster.partial` set; the
  `cluster` object is absent off cluster mode, so the existing fields keep
  their shape. Fan-outs are counted in `agentrq_cluster_fanout_call_seconds`
  by result.
- **Account keys are decimal on the wire, base62 in `ConnectionsByUser`**:
  the mapper converts both ways; a raw user id on the wire names no account.
- **Events for an account owned elsewhere**: `Bus.publish` hands an event
  for a user with no account stream here to the forwarder `Bus.Forward`
  set; one for an account in the owned set is dropped, as off, since it has
  no stream anywhere. Transient events are never forwarded. The rest are queued and
  sent as a signed call through the cluster proxy to the owner's
  `POST /internal/v1/deliver`, with `X-AgentRQ-Account`.
  - **Publish never waits on the network.** Four workers, each with a queue
    of 256; an account always goes to the same one, so its events keep their
    order. A full queue drops the event and counts it. A call has 3 s, and a
    failure is dropped and counted, never retried: an owner that is down
    costs one call per event. All of it is counted in
    `agentrq_cluster_events_total{result}`.
  - The body is
    `{"account":"<decimal>","workspaceId":"<decimal, omitted for none>","event":<the event's JSON>}`.
    An account other than the signed `X-AgentRQ-Account` answers `400`
    `{"error":"cluster_account_mismatch"}`, a body it cannot read `400`
    `{"error":"cluster_event_invalid"}`. Success is `204`, after
    `Bus.Deliver`, which **never forwards again**, or two instances without a
    page open would bounce an event forever.
- **CRUD events for an account owned elsewhere** run their in-memory
  consumers on the owner: the supervisor's task listens and allow-all, which
  hold state only where the account's MCP sessions are. In cluster mode the
  node subscribes to the CRUD topic itself (`homeCRUD`), and queues each task
  or message event whose `userId` is outside the owned set; every other
  consumer still runs once, here. As for live events, 4 workers, each with a
  queue of 256 picked by the same account hash, send them in order per
  account, through the cluster proxy, to the owner's `POST /internal/v1/crud`,
  with `X-AgentRQ-Account`; a 3 s call, and a drop, counted, when a queue is
  full or a call failed.
  - The body is
    `{"account":"<decimal>","origin":"<instance id>","action":<n>,"workspaceId":"<decimal, omitted for none>","resourceType":<n>,"resourceId":"<decimal>"}`,
    `action` and `resourceType` being the event's own codes. An account
    other than the signed `X-AgentRQ-Account` answers `400`
    `{"error":"cluster_account_mismatch"}`, a body it cannot read `400`
    `{"error":"cluster_event_invalid"}`. Success is `204`, and the consumers
    run after it.
  - **A received event never enters the CRUD topic**: push, email, Slack,
    telemetry, add-on events and named events would run twice, and it would
    be forwarded again. A copy whose `origin` is this instance already ran
    here, and is dropped.
  - Counted in `agentrq_cluster_crud_events_total{result}`: `forwarded`,
    `applied`, `dropped_self`, `dropped_overflow`, `dropped_failed`.
- **Gate an event on `Bus.Listening`/`AnyListening`, never
  `UserSubscribed`**: in cluster mode they are true for an account owned
  elsewhere, and always, respectively. A check of pages open here alone
  skips the event the proxy would have carried, as team task and skill
  events and add-ons' `Live` once did.
- **An account's queue comes from a hash of its id**, never `id % n`: an
  id's low bits are the node that made it, so one node's accounts would
  share one worker.
