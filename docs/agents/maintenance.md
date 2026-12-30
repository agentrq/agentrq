# Maintenance mode

> Read before adding a job, a table, a middleware, a write outside a request,
> or a client-facing 503.

- **The database refuses, the server only explains.** Triggers on every table
  (`repository/maintenance`) are what makes "nothing is written" true; the gate
  (`middleware/maintenancegate`) and `dbconn.Guard` are there to say it well.
  Never drop a guard because the gate already refuses.
- **A write is told apart by its context** (`data/writepass`): an admin's passes,
  a request's is refused, one with no mark is a job's and waits. A handler for
  admins marks its context; a request that starts work on a fresh context
  copies the mark, or that work hangs until maintenance is over.
- **A job begins each round with `writepass.Begin`** (`addon.Round` in an
  add-on), before it reads what it will write or takes an item off a queue, and
  ends it before it waits. Without it the job waits at its first write with old
  data in hand. Never nest rounds: the inner one waits for the outer to end.
- **A start may not write in maintenance.** Run such a step through
  `afterMaintenance`, or the server hangs before it listens and no admin can
  switch it off. An add-on's `Build` is let through (`Controller.Build`): it only
  repeats what it wrote before. The server refuses everybody until the add-ons
  have started (`UntilStarted`), or they miss the first events.
- **Only the release that switched it on starts in it**, add-on tables
  included: another would migrate a database being copied.
- **"No such table" alone means off.** Any other failed read of the state is an
  error, or a server that starts as the database blinks begins to write.
- **An agent's push stream is held, not refused**, and its answers to pings
  pass. Claude Code gives up on a refused stream after 2 s and is deaf from
  then on; an unanswered ping closes its session.
- **MCP is answered with a 503 that carries a JSON-RPC error**: Claude Code and
  the TypeScript SDK both show its text to the model, for a call and for a new
  connection. A 200 loses `Retry-After`.
- **`/healthz` and `/readyz` stay 200**, or the platform restarts the servers.
- The four open tables are `Open` in `repository/maintenance`. Another there is
  another table a copy may miss a write of.
- `TestMaintenanceKeepsEveryTableAsItIs` runs whole servers under traffic; give
  it `AGENTRQ_TEST_QUIET_FOR=3m` after a change here.
