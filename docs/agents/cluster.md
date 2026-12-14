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
- **Slack runs on the account's owner**: its requests carry no AgentRQ
  credential, so in cluster mode `slackctrl.Home` finds the account before
  anything touches `MCPManager` or spends a cap, and re-sends a call owned
  elsewhere to `/internal/v1/slack/*`, which runs the *unwrapped* controller,
  so nothing is re-sent twice. Slack's signature is checked where Slack's
  request lands, before any re-send; the owner trusts the signed cluster
  call. A slash command waits at most 2.5 s for the owner, inside Slack's 3 s.
  The routes are `POST /internal/v1/slack/` + `events` (Slack's event
  payload), `commands` (`{"channelId","text"}`, answered `200` with Slack's
  reply `{"text","ephemeral","error"?}`), `approvals` and `permissions` (a
  button press, `{"actionId","channelId","messageTs","userId","userName"}`).
  All but `commands` answer `202` at once; a bad body is `400`. Each call is
  counted in `agentrq_cluster_slack_calls_total{path, where}`, `where` being
  `local`, `forwarded` or `received`.

Where the next slices plug in: A1 (release) adds
`POST /internal/v1/accounts/{id}/release` and calls `owned.Release`; A2 and
A3 forward through `clusterNode.proxy` only for accounts `owned.Owns` is false
for; A4 re-sends Slack calls through it; A5 re-reads `/pub/stats` in cluster
mode.
