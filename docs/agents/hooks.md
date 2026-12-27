# Hooks

> Read before changing hooks, their registrations or deliveries.

A request from an outside service fires one of the account's events. A **hook**
is a WebAssembly module that validates the request and writes the events; a
**registration** is one use of a hook in an account, with its own id and URL.
Built-in hooks (`user_id` 0) are the root user's; an account's own hooks run
only while `hooks.allowUserHooks` is on.

- **The URL's id is a monoflake, so it is guessable.** The credentials are the
  registration's `agentrq_hook_token` and the hook's own check of a secret
  input, which every hook must declare. Never let a hook without one register.
- **A request to no live registration is still bcrypt-compared, with a dummy
  hash.** Without it a 404 comes back ~1000× sooner for an unknown id, which
  tells a guesser which ids are live.
- **The token is stored only as its bcrypt hash**, and shown once, on create
  and on rotation. A lost token is rotated; never add a way to read it back.
- **The token is checked against a fresh read of the registration, never a
  cache.** A rotated token has to stop working on every instance at once.
- **A request is saved and answered 202 before any hook runs.** The provider
  never learns that a signature was wrong; the delivery log says so.
- **A queued row's `next_attempt_at` is also its lease.** A claim moves it to the
  lease's end, so a crashed worker's row is claimed again by the same query.
  A slow one's lease can be taken too, so a delivery's outcome is written only
  while `claims` is still the one claimed; without that, both route it. Never
  fence on `attempts`: a routed claim doesn't count one and a replay resets it,
  so a stalled worker's value comes round again.
- **A delivery with nothing to fire is deleted, not stored.** A provider
  sends far more requests than a registration routes; a row for each would
  fill the table. Its only trace is `hook_receive{sub_action="ignored"}` on
  Prometheus.
- **The raw request is cleared once a delivery is processed**, except a failed
  one, which keeps it until the retention passes so it can be replayed. Replay
  relies on that, not on the column: a nil `[]byte` is stored as an empty blob,
  so `request IS NULL` finds nothing.
- **The worker checks `Enabled` again, not just `Receive`.** A registration
  turned off (say, its URL leaked) fails its queued and retrying deliveries,
  and refuses replay; otherwise they fire for up to the 2h backoff.
- **A routed delivery's tasks are stored in the transaction that marks it
  published.** Handed over in memory instead, a stop loses a
  task or makes it twice. An add-on's target cannot join that transaction, so
  each is noted in `pending` once made.
- **A routed or published row is never written back.** A commit whose reply was
  lost looks failed to its own worker: writing over `routed` or `published`
  loses the tasks or makes them twice.
- **A stop releases what it cuts short**, or it waits out the lease.
- **A held delivery is kept by `held_until`, never by its error**, and its
  registration's dedup keys with it: processing clears the error before it
  publishes, and two copies of one request may both be held.
- **The workers start after the listeners and the add-ons**, or a waiting
  delivery is published with nobody told.
- **A hook has at most half the workers**, and a worker takes the next due
  delivery as it ends; a batch waited on lets one slow hook hold up all.
- **A run's 250 ms is CPU time** (Linux). Wall time fails a harmless hook on a
  busy machine.
- **An update checks only the fields it sends.** A route's event may be
  deleted since, and an upgrade may drop an input; re-checking the stored ones
  would refuse even a toggle. A hook is given only the inputs it declares.
- **A built-in hook's dedup key comes from the signed body**, never only from
  a delivery-id header: the signature does not cover it, so whoever holds the
  URL could resend a signed body under a new one and fire it again.
- **The validation lives in the hook, not the server.** A new signing scheme is
  a new hook; never teach the server a provider's format.
- **A hook runs in a fresh instance for every request**, with no filesystem,
  network or environment; only its compiled form is cached, by digest. Reusing
  an instance would let one request, or one account, read another's.
- **An `*OutputError` or `*InvalidModuleError` is final, any other run error
  is retried.** A hook is deterministic, so a wrong answer, a module that does
  not compile or one that is not its digest would come back the same; a
  timeout, a trap or unreadable storage may not.
- **A module is kept in the `hooks` store, never a public one.** Skills,
  attachments and Pano files are public by link; a hook may be an account's
  own code, with its secrets' checks in it.
- **A module is uploaded gzipped and unpacked by the handler with a cap.** A Go
  hook is over the 4 MB body limit; don't raise it, and don't let Fiber decode
  the body: it has no cap.
- **A hook's icon is shown only in an `<img>`, never inlined.** It is a hook
  author's SVG; in the page it could run script, in an `<img>` it cannot.
