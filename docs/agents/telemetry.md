# Telemetry

> Read before adding a telemetry action — it is four places, or it reads as zero.

Most actions are emitted by the backend right after it does the work, which
makes them self-evidently true. A few happen entirely in the browser and are
*reported* by it instead — the local-AI features, and interface usage
(shortcuts, search, copies, the trajectory view).

- **`telemetry.database` and `telemetry.prometheus` are separate toggles**, read
  once at start. With the database off, `enqueue` still counts on Prometheus
  and writes nothing (no `telemetries` or `mcp_clients` row), so the controller
  and `POST /api/v1/telemetry` keep running: stopping either would silence
  Prometheus too.
- **`notStored` in `controller/telemetry` lists the actions counted on
  Prometheus only**, never written to the database: `hook_receive`, one per
  provider request. Add one there, not a counter of its own. A CRUD action's
  `sub_action` comes only from `crudSubActions` (a hook request's outcome, an
  import's, a Git Sync push's `success`/`failed`), each primed at 0; any other value
  counts as `unknown`. A `crudSubAction` key there skips storage for that
  outcome alone: a failed push is never stored, so a stored push happened.
- **An add-on's actions are one stored action, `addon`**, with which one only
  on Prometheus: its `sub_action` is `<add-on>.<action>` from the add-on's
  `Telemetry`, added to `crudSubActions` per controller. Never a new action
  per add-on: the IDs are core's, append only. A call of an add-on's tool is
  `mcp_tool_call` labelled `<add-on>.<tool>`, stored as
  `SubActionIDMCPAddOnTool`, primed from the add-ons that are on: so the
  controller starts after they are built.
- **A hook action's `hook` label comes from memory, never a query** on the
  emit path: a built-in's own name, `custom` for an account's own hook (its
  owner picks the name, which would grow the label set), `unknown` for a
  registration this instance hasn't read since it started.
- **With Prometheus on, every recorded action is also counted** as
  `agentrq_telemetry_actions_total`, labelled by the action's *name*, never its
  stored ID. A stored action without a `String()` name reads `unknown` there,
  and `prometheus_test.go` fails on it. `sub_action` is only ever a name from
  `subActionIDByToolName`, so a caller cannot grow the label set.
- **Every series is created at 0 when the controller starts** (`primeActions`),
  from the same lookups recording uses. A series born at 1 hides its first
  event from `increase()`/`rate()`, so after a deploy a rare action reads as
  zero. A name these lookups can't produce is never primed, and loses that
  first event.
- **Every metric on `/metrics` carries `app_version`** (`v0.18.4`, or
  `v0.4.2-0.28.0` licensed under agentrq-pro: `config.Running`, which the logs'
  `service.version` starts with; never a sha), and `agentrq_build_info{app_version} 1` names the build for deploy
  annotations. It comes from registering through the `Registerer` that
  `metricsRegistry` returns, never the `*prometheus.Registry` itself: a metric
  registered on the registry has no version, and `prometheus_test.go` fails on
  it. Not `version`, which `go_info` already uses.
- **A 404 is never logged, only counted**, in `http_requests_total`: a scanner
  would fill the log. One that matches no route goes under the single path
  `/__unmatched__`, never its own, or a scanner grows the label set.
- The allowlist in `entity.ClientReportableAction` is the security boundary for
  `POST /api/v1/telemetry`: only names in it may be reported, and the controller
  additionally checks the caller owns the workspace.
- Adding one means four places, or it reads as zero: the `Action` constant and
  its `String()`, the allowlist, the `model.ActionID*` constant (**append only**
  — the value is stored), and the mapping in `controller/telemetry`.
- `frontend/src/composables/useUiTelemetry.js` resolves the workspace from the
  route and **drops the report when there is none**, rather than guessing one.
  Interface counts are therefore actions-with-a-workspace-in-context.
- **Not every action has a workspace, and the machine ones deliberately do
  not.** A machine belongs to an account and runs agents for many workspaces at
  once, so `machine_add`, `machine_remove`, `machine_disable`, `machine_enable`
  and `machine_enrol_code_create` store workspace `0` — they will never appear
  in a *workspace's* stats, only in an account's. The session and terminal
  actions do carry one, because a session knows which workspace it is working
  in. Do not "fix" a zero there by attributing it to whichever workspace
  happens to be open.
- All of the machine actions are **backend-emitted and none is in
  `ClientReportableAction`**, which `telemetry_test.go` enforces by name: the
  server observes every enrolment, delete, session and terminal attach itself,
  so a browser claiming one could invent machines and agent runs that never
  happened.
- The route is rate limited per user. It was raised to 60/minute when interface
  usage was added; ordinary use passes the old ceiling of 10 easily, and being
  short there loses reports silently and starves the local-AI metrics that share
  the bucket.
- **MCP tool/resource/prompt calls are a separate, backend-only path** —
  `mcp.Action`/`MCPEvent` on `PubSubTopicMCP`, not the CRUD path above — shared
  by *both* the per-workspace MCP server and CoreMCP (the account-wide
  supervisor server). A tool call is `ActionMCPToolCall`; a resource read or
  prompt get is `ActionMCPMethodCall`, so a supervisor pulling a guide resource
  doesn't inflate the same count as it calling a tool. Neither server
  distinguishes *itself* in the stored row — a `getTask` call looks the same
  whether it came from the workspace server or CoreMCP — but *which* tool,
  resource or prompt it was is in `Telemetry.SubActionID`
  (`model.SubActionIDMCP*`, its own append-only enumeration, meaningful only
  alongside `ActionIDMCPToolCall`/`ActionIDMCPMethodCall`). Adding a tool,
  resource or prompt to either server means adding its name to
  `subActionIDByToolName` in `controller/telemetry/telemetry.go` — skip it and
  `sub_action_test.go` fails, because it lists what the live servers actually
  registered rather than trusting this doc. CoreMCP calls that aren't scoped to
  one workspace (`listWorkspaces`, `createEnrolmentCode`, `listMachines`, defining an
  event/workflow) store workspace `0`, same convention as the machine actions
  above.
- **Three MCP session events, kept apart:** `mcp_connect` is a workspace's
  agent coming online (its first push stream), `mcp_initialize` each new
  session, `mcp_reconnect` a session rebuilt from its signed id after a
  restart. Folding one into another loses what the others count.
- **A failed tool call is a second row, `mcp_tool_call_error`**, under the
  name the call was counted as: `ToolErrorsMiddleware` reads it from the
  `NoteToolCall` that each server's `emitTelemetry` makes. Keep the middleware
  outermost on both servers, or the refusals of the ones outside it go
  uncounted. The agent's own tools are `agent_tool_call_fail`, never named,
  because those names are the agent's and would grow the label set.
- **Skills used from the interface** (`skill_import`/`_view`/`_search`/`_enable`/`_disable`) share
  controller methods with the MCP skill tools, so MCP callers mark their ctx
  `OriginMCP` and the controller skips it; drop the mark and every agent read
  counts twice.
- **A fork's events are stored as its parent's** (`countForParents`, once a
  batch, just before it is written). Do it at the event instead and every one
  costs a query; cache the answer and a workspace whose id was reset is missed.
- **Rollups live in three separate tables** (`internal/service/telemetryaggregator`):
  hourly sums the raw `telemetries` table, daily sums hourly, monthly sums
  daily — never the raw table twice. Monthly re-runs **every day**, not once
  at month end, so the current month's row stays current; its upsert key is
  therefore the day it ran, not the month, or the daily-shaped key would
  collide with daily's own claim row. It sums **the month yesterday was in**:
  taking today's month sums nothing on the 1st and loses every month's last
  day. A `telemetry_aggregations` row is claimed (`ON CONFLICT DO NOTHING`)
  before each run so two backend instances polling the same schedule don't
  double-count a period — skip the claim and a duplicate run doubles every
  number downstream of it silently.
- **Task latency** (`service/latencyaggregator`, `service/tasklatency`) rolls up
  the same way, from `task_latencies` — one row per closed task, written in
  `recordTaskStateTransition` so no path can close a task without it. A read
  takes rollups up to the newest claim and the task rows after it; reading only
  the rollups loses today, and reading both past the claim counts a task twice.
  Older tasks are backfilled once, in a goroutine at boot, behind the claim
  `latency_backfill`/`v1`. Keep the claim even when the run fails, or every
  restart redoes it; `backend/sql/backfill` is the manual fallback.
- **`team_invite_expire` comes from an hourly sweep**, since an expiry happens
  to no request. Each invitation's `expiry_counted_at` is set by a conditional
  UPDATE, which is what stops instances sweeping together counting one twice;
  a time-window query instead would double-count or miss on overlap.
