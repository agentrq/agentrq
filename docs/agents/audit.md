# Audit logs

> Read before writing to the database, logging a security event, or changing `backend/audit`.

- **A line answers one of four questions, or it is not written**: who is
  this (sign-ins, tokens, keys, a machine's connection, refusals); who may
  do what (teams and their members, machines, every terminal's start and
  stop whoever asks, and what an agent may run unattended: auto-allowed
  tools, `allow_all`); what the system will do on its own (settings,
  integrations, automations, hooks, skills); and what data left or was
  destroyed. Work is not audited: tasks, messages, plans, presets, Pano
  text, forks, schedules, runs, and a person's own choices (approvals,
  answers, models, modes, sharing a workspace or a doc with a team). A
  task's or a doc's deletion is, and so is memory, which every later run
  of the workspace's agents starts from. "Every write gets a line"
  buried the trail; `TestNoActionOutOfScope` lists what was taken out.
- **An admin's line names the admin**: `actor` is the role (`sys_superadmin` or
  `sys_admin`) and `user_id` its id, 1 for the superadmin. In an admin handler use
  `auditAdmin`; `ActorSysAdmin` alone says a role and nobody.
- **A signed-in person's line has `user_id` (the person) and `account_id`
  (whose things they work on).** They differ when an add-on lets several
  people work in one account.
  An app's line has `app_id` too: the person let it in, and did not do this.
- **An audited change gets a line of its own, never its row.** Write it in
  the **controller**, after the write succeeds, so REST, both MCP servers
  and add-ons share one line: `audit.SuccessFromContext(ctx, action)`.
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
  action is a constant in `actions.go` (security events in `audit.go`). An
  add-on's actions are its own constants, in its own repository, held to the
  same convention by its own test: every `team.` one and
  `workspace.team_skill.update` are the Teams add-on's, and never core's.
- **Names: `<domain>[.<part>...].<verb>`**, from the owner down:
  `workspace.task.delete`, `team.workspace.skill.give`, `account.hook.create`,
  `machine.terminal.start`. The domain is who owns what changed (auth, admin,
  account, workspace, team, machine, cluster, audit); a two-word noun keeps
  `_` (`git_sync`). The verb: `create`/`update`/`delete` a record's life,
  `save` a create-or-replace, `add`/`remove` a set's member that outlives it,
  `connect`/`disconnect` an outside account or a live connection,
  `expire`/`sweep` housekeeping, else one verb for the act. The constant is
  every word in CamelCase (`MachineTerminalStart`).
  `TestEveryActionFollowsTheConvention` checks it, and `TestNoActionOutOfScope`
  that a removed or renamed name stays gone.
- **A refusal with a client goes through `ClientFailure`**: past 30 a minute
  from one client (an IPv6 /64 is one) it writes one `audit.suppress` line
  and then nothing, so a flood cannot fill the log. A full table says so
  once a minute rather than going quiet, or rotating addresses would switch
  the log off. Tests that refuse often call `ResetRefusalLimits`.
- **A line names the ids that join it to the line before it.** A team's
  resource carries `team_id`; a hook's request and the runs it set off
  carry `delivery_id`. Without them a webhook cannot be followed to what it
  made by the log alone.
- **Built on zlog's global logger at each call**, never one copied at start:
  `svclog.Setup` replaces it after `init`, and tests swap it. It allocates
  nothing (`TestAnAuditLineAllocatesNothing`), nor does
  `monoflake.ID(x).String()`, so ids go in as base62, as the API shows them.
- **Ids only, never content**: no email, name, title, body, token, tool
  argument or client-sent text; `reason` is a fixed code. A config change
  logs settings before and after, `appconfig` masking secrets, addresses
  (domain kept) and user names.
- **Public, not `internal/`**, so agentrq-pro's add-ons log through it too.
- **An import's line is written where its job ends, an export's where its file
  is sent**, not after the write: a commit whose reply was lost is done all the
  same, and a file not taken whole is `broken_off`. A refusal quotes the file,
  so only its code is in the line, and the upload's key only as its `Mark`.
