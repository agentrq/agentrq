# Webhooks

> Read before changing webhooks, their events, deliveries or endpoint checks.

A workspace's **webhooks** are sent its events (`task.created`, `workspace.merged`
…) as Standard Webhooks signs them. These go *out*; [hooks](hooks.md) come *in*.

- **Webhooks are an add-on**: their tables are `addon_webhook_webhooks` and
  `addon_webhook_webhook_deliveries`. The plain `webhooks` and
  `webhook_deliveries` are v0.22.10's, and main's migration drops them.
- **Events come from the CRUD pubsub, never a call in each controller.** An
  operation that emits nothing sends no webhook: add the emit, then its entry
  in `events.go`. A test fails on an action mapped twice or a type misspelt.
- **`data` is the resource as the REST API returns it**, read after the event,
  through the API mappers. A snapshot never carries a secret, a task's whole
  conversation, or a Pano doc's markdown.
- **A fork's events go to its parent's webhooks**, as its other settings do,
  with `workspaceId` the parent's and `forkId` the fork's.
  A deleted workspace keeps its webhooks until the hourly sweep, or
  `workspace.deleted` would reach nobody.
- **The message lives only in its queue job, never in the database.** A
  delivery row is its status alone (the last HTTP code, 0 before an
  attempt, -1 for no answer), kept 3 days. So there is no redeliver, and
  a crash between a send and its status write can send twice: receivers
  drop a `webhook-id` they have seen.
- **An event code is stored, so it is never renumbered or reused.** A new
  event takes the next code; a test pins a few.
- **A webhook failing for a day is turned off once, and its owner emailed.**
  `failing_since` is set by the first failure and cleared by any success.
- **Turning a webhook on, or moving it while on, checks its endpoint**: a
  signed `webhook.verification` must come back with its challenge. Without
  the echo, any URL that answers 2xx — someone else's — could be flooded.
  Checks are rate limited per account and per workspace (a fork counts as
  its parent): each makes the server call a URL the account chose.
- **Every call goes through the guarded dialer**, which dials the address it
  checked. Resolving again in the transport lets a rebinding name reach the
  private network. Redirects are never followed, for the same reason.
- **Loopback is refused always**, `allowPrivateNetworks` or not: in the URL
  check by name (`localhost`, `*.localhost`, a loopback IP) and in the dialer
  by address, `0.0.0.0` included. Tests address their receivers as
  `receiver.test`, or serve on a private address.
- **The secret is sealed, never hashed:** the server needs it to sign. On
  rotation the old one keeps signing beside the new one for a day, so a
  receiver can switch without missing a message.
