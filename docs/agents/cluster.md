# Cluster mode (agentrq-rp)

Several instances behind agentrq-rp, which pins each account to one instance.
The protocol is `docs/CLUSTER.md`; this note is how the backend side is wired.

- **Off, nothing of it runs.** Every piece is built inside
  `if cfg.Cluster.Enabled` in `app.New` (`app/cluster.go`): no listener, no
  route, no middleware, no goroutine. Keep a new slice behind the same `if`,
  and test its off path.
- **The `cluster` block is env-only** (`envOnlyBlocks`): the instance id and
  internal address differ per instance, and the stored config is shared, so a
  row would give every instance the same ones. A new requirement goes in
  `checkCluster`, which runs in `New` and in `checkConfig`, so an admin save
  (say, skills back to local) cannot stop the next start.
- **`/internal/v1/*` is served only on the internal listener**, a second Fiber
  app on `cluster.internalAddr`, never on the public router. The verify
  middleware in `handler/internalapi` runs before every route there. A later
  slice adds its route to the group `internalapi.New` returns.
- **The signature covers the raw target**: verify `c.OriginalURL()` and
  `c.BodyRaw()`, never a parsed path, decoded query or decompressed body.
  `service/clusterauth/testdata/hmac_vectors.json` is copied by agentrq-rp:
  changing it, or the signing, is a protocol change.
- **The owned set records `X-AgentRQ-Account` from a trusted proxy's own
  address**, so its middleware wraps *outside* `clientip`, which rewrites
  `RemoteAddr` to the client. It wraps the whole router, so the mux routes
  (SSE, WebSockets) are recorded as well as Fiber's.
- **Calls to the proxy** go through `service/clusterclient`, which never
  uses `HTTPS_PROXY` and never follows a redirect: either would carry a
  signed internal call somewhere else.

- **Once per account, not once per instance.** Off, the git sync retries
  every failed account at start; on, it retries none, and an account's
  failed sync is queued when it joins the owned set (`GitSyncJoined`, one
  indexed read), so only its owner pushes it. A job that runs "for every
  account" at start belongs in the owned set's onJoin, not in `New`.
- **A cache filled where a row is read misses on N-1 instances.** Hook
  labels read the registration and its hook on a miss, in cluster mode only
  (`hook.Params.OnLabelRead`); off, a miss stays `unknown` and reads nothing.
- **A daemon connect without `X-AgentRQ-User-Id` is 401**, before the
  handler, as the proxy answers it: served here, the machine would register
  on an instance its owner's pages never reach. Off, it is served as before.
- **Metrics** are `agentrq_cluster_*`, built in `newClusterMetrics`, which
  `New` calls only in cluster mode: a nil `*clusterMetrics` is how a piece
  built before the node knows cluster mode is off.

Where the next slices plug in: A1 (release) adds
`POST /internal/v1/accounts/{id}/release` and calls `owned.Release`; A2 and
A3 forward through `clusterNode.proxy` only for accounts `owned.Owns` is false
for; A4 re-sends Slack calls through it; A5 re-reads `/pub/stats` in cluster
mode.
