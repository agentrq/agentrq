# Audit logs

> Read before writing to the database, logging a security event, or changing `backend/audit`.

- **Audit what changes how the system behaves, and what protects users**
  (sign-ins and sign-outs, tokens, refusals). Never a user's personal
  decision: answering a tool call's approval, an agent's question or its
  card writes no line, nor does an agent asking. A change to what an agent
  may do unattended is the system's behaviour, so it is audited: the
  auto-allowed tools, and `allow_all` on a task, workspace or trigger (a
  create always carries it, an update only when it changed).
- **Such a change is audited by a line of its own, never by its row.** The
  trail must hold up without the database. Write it in the **controller**,
  after the write succeeds, so REST, both MCP servers and add-ons share one
  line: `audit.SuccessFromContext(ctx, action)`.
- **The entry point puts the client in ctx; nothing below it names one.**
  REST (`authMiddleware`, `adminMiddleware`), the workspace MCP, CoreMCP,
  Slack, the scheduler, the event consumer (`event` / `workflow_step`) each
  call `audit.ContextWithClient`. A ctx with none writes as `system` /
  `internal`: add the owner's `user_id` yourself there. A new entry point
  that forgets it files every change it causes under the server. A Fiber
  handler passes `c.Context()` or `newContext(c)`, never `c.RequestCtx()`,
  which has no client.
- **Every line starts at `audit`'s helpers**, which write `"audit":1`,
  `action`, `outcome`, `actor` and `request_source`; never a plain zlog line
  with a label of its own (`TestNoHandWrittenAuditLines` fails on one). A new
  action is a constant in `actions.go` (security events in `audit.go`),
  named `resource.verb`.
- **A refusal with a client goes through `ClientFailure`**: past 30 a minute
  from one client (an IPv6 /64 is one) it writes one `audit.suppressed` line
  and then nothing, so a flood cannot fill the log. A full table says so
  once a minute rather than going quiet, or rotating addresses would switch
  the log off. Tests that refuse often call `ResetRefusalLimits`.
- **A line names the ids that join it to the line before it.** A team's
  resource carries `team_id`; what a hook set off carries `delivery_id`, and
  an add-on's trigger-made row its `event_trigger_id`. Without them a
  webhook cannot be followed to what it made by the log alone.
- **Built on zlog's global logger at each call**, never one copied at start:
  `svclog.Setup` replaces it after `init`, and tests swap it. It allocates
  nothing (`TestAnAuditLineAllocatesNothing`), nor does
  `monoflake.ID(x).String()`, so ids go in as base62, as the API shows them.
- **Ids only, never content**: no email, name, title, body, token, tool
  argument or client-sent text; `reason` is a fixed code. A config change
  logs settings before and after, `appconfig` masking secrets, addresses
  (domain kept) and user names.
- **Public, not `internal/`**, so agentrq-pro's add-ons log through it too.
