# AgentRQ Codebase Notes

This file is loaded into the context of every agent working in this repository,
on every task, whatever it touches. It is kept short on purpose, and it is an
index: the detail lives in `docs/agents/`, one note per subsystem.

> **Open the note for the area you are about to change, before you change it.**
>
> The notes are not background reading, and they are not a summary of the code —
> the code is already there to read. Each one records the decisions that are
> *invisible* in the source: the change that looks like an obvious improvement
> and is a regression, usually on a platform nobody is running right now. They
> exist because somebody already made that mistake here.
>
> **Keep them short — a line or two.** State the rule and what goes wrong
> without it, then stop. Evidence, measurements and rejected alternatives
> belong in the pull request, which is read once; a note is read every time
> somebody opens the area. The same goes for code comments.

## Project layout

- `backend/` — Go backend (Fiber HTTP, GORM, MCP server)
- `backend/addon` — the public API of **add-ons**, features an admin turns on, each in a repository of its own (Teams, Projects and Webhooks: [agentrq/agentrq-pro](https://github.com/agentrq/agentrq-pro)) and registered here and in `frontend/src/addons.js` (see [the note](docs/agents/addons.md))
- `frontend/` — Vue3 frontend, and the single source of UI for **both** the web and desktop builds
- `desktop/` — the code the desktop app (agentrq/agentrq-desktop, Tauri) builds from here: its renderer entry and the `window.agentrq` bridge contract
- `daemon/` — `agentrqd`, which runs agents on somebody's machine. A **separate Go module**, wired in with a `replace` directive, and **Apache-2.0**: it must never import the AGPL `backend/`
- `wasm-hooks/` — the built-in event hooks (WebAssembly, built for `wasip1`) and the Go SDK for writing one. A **separate Go module** and **Apache-2.0**, like `daemon/`. Not `hooks/`: a root folder by that name would ship inside the Gemini extension
- `installers/` — the desktop and `agentrqd` install scripts (Apache-2.0); agentrq.com serves agentrq-landing's copy of each
- The command-line clients live in **[agentrq/agentrq-cli](https://github.com/agentrq/agentrq-cli)** (Apache-2.0): `agentrq-ws`, over every workspace MCP tool, and `agentrq-core`, over every CoreMCP action. Each is a Rust binary that replaces itself with the latest signed release, with an npm launcher (`@agentrq/agentrq-ws`, `@agentrq/agentrq-core`). A tool added or renamed here is a change there too. Each release here still carries a copy of agentrq-cli's latest signed `agentrq-ws.json`, which the 0.27.x builds read from this repository
- `plugins/` — harness plugins published from this repo (`plugins/claude` and `plugins/cursor`, whose marketplaces must be the root `.claude-plugin/` and `.cursor-plugin/`; `plugins/deepseek-harness` → the `@agentrq/dsh-plugin-agentrq` bundle for DeepSeek Harness; `plugins/gemini`, the Gemini CLI extension, whose manifest must be the root `gemini-extension.json` — so a root `skills/`, `agents/`, `commands/`, `hooks/` or `policies/` folder would ship inside it), and `plugins/chrome`, the Chrome extension: a toolbar popup framing the server's own web app. It frames the hosted app rather than bundling `frontend/`, because on the extension's origin the `at` cookie never arrives, and the frame gets it only with host access to the server
- `qa/` — Playwright end-to-end sanity checks: the real web app against a real backend it starts itself, on ports 3911/5912 (see `qa/README.md`)
- `docs/agents/` — the notes below. The rest of `docs/` is user-facing documentation

## The notes

Each line says what the note will stop you getting wrong.

- **[Desktop app](docs/agents/desktop.md)** — `desktop/`, and *any* frontend
  change, since the desktop app renders the same Vue app. Why a cross-origin
  API call can never carry the auth cookie, why `window.agentrq` is one file
  member for member, and two traps that leave no trace in source — Tailwind's
  scan root and the macOS title bar.
- **The desktop app lives in
  [agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop)**, with
  its notes. It pins this repository and builds `frontend/`,
  `desktop/src/renderer` and `desktop/src/contract.js` as they are, so a change
  there can break it; CI here cannot tell you.
- **[Machines and the daemon](docs/agents/machines-and-daemon.md)** — `daemon/`,
  the machines pages, terminals. Why a reconnect must not kill the agents and a
  shutdown must; why the browser names no session; why the terminal socket
  carries a ticket rather than the cookie every other call uses; why the
  terminal must never size itself; and the self-update rules, which are the one
  place here where getting it wrong cannot be undone.
- **[The MCP server, and tasks](docs/agents/mcp-and-tasks.md)** — adding or
  renaming a tool on the server is a change in four other places, and only one
  of them is guarded by a test that really compares the two. Every tool
  takes an action and its payload, and retired tool names must keep answering.
  Also cron granularity, valid task statuses, how workspace memory is keyed,
  why OAuth authorize must always show the consent page, and why a session
  id is a signed record and never a credential.
- **[CoreMCP, and the supervisor workspace](docs/agents/coremcp-and-supervisor.md)**
  — `backend/internal/handler/coremcp/`, the account-wide server every account's
  auto-created "supervisor" workspace talks to. A new tool there is a change in
  four places, all of them tested; a new resource or prompt is invisible
  to all of them and needs its own test instead.
- **[WebMCP](docs/agents/webmcp.md)** — the tool catalogue mirrors
  `frontend/src/api.js` function for function, and a test fails when it stops
  doing so. Read it before adding an API function.
- **[A turn ends at the usage footer](docs/agents/agent-turns.md)** — a reply
  does **not** end an agent's turn, and the turn's end is when the next of the
  composer's held messages is sent. Taking a reply for it posts one into the
  running turn, which is the bug the rule exists to fix.
- **[Native ACP](docs/agents/acp-native.md)** — `controller/acpv1`, where
  AgentRQ is the ACP client and the gateway moves bytes, writing in only its
  own cwd. Why version packages never share code, why a native connection is
  an agent link inside the workspace server, why it never touches the MCP
  layer, and the turn barrier.
- **[Site tools](docs/agents/site-tools.md)** — agents calling a shared
  website's WebMCP tools through the Chrome extension. Why it is native WebMCP
  and top frame only, why the nonce must be gone before page scripts run, and
  why calls never cross backend instances.
- **[Workspace forks](docs/agents/forks.md)** — a fork copies the parent's
  settings but reads its memory, skills and files from the parent. REST and
  CoreMCP share one merge, which stops the fork's agent first. A fork never
  starts on an agentrqd without the `fork` capability, or older than 0.9.3.
- **[Add-ons](docs/agents/addons.md)** — `backend/addon`,
  `frontend/src/addons.js`. Why the registration API is public, why an add-on's
  tables are migrated while it is off, and how another repository's add-on
  is built in.
- **[Built-in diagrams](docs/agents/diagrams.md)** — ```` ```mermaid ```` and
  ```` ```math ```` drawn on every platform. Why they draw in a sandboxed frame
  and not the page, and why that makes them classic scripts with inlined fonts.
- **[A2UI cards](docs/agents/a2ui.md)** — the `ui` an agent's reply may
  carry. Why `text` is still required, why media is only an attached file,
  and why there is no `@a2ui` package.
- **[Hooks](docs/agents/hooks.md)** — requests from outside services firing
  events through WebAssembly hooks. Why a hook URL's id is no credential, why
  the token is never cached, why a request is answered before its hook runs,
  and why the server never learns a provider's signature format.
- **[The server's config](docs/agents/app-config.md)** — after the first
  start the database wins over yaml and env vars; what stays in env vars, and
  why a new startup check also goes in `checkConfig`.
- **[Cluster mode](docs/agents/cluster.md)** — several instances behind
  the cluster proxy. Why nothing of it runs when off, why its block is env-only,
  why the internal routes have a listener of their own and verify the raw
  target, why the owned-accounts recorder wraps outside `clientip`, why
  only the live list's lock session writes it and every time is the database's,
  and why an instance that loses its node lease exits.
- **[Maintenance mode](docs/agents/maintenance.md)** — read before adding a job
  or a write outside a request. Why the database itself refuses writes, how a
  job waits it out, and why an agent's stream is held and not refused.
- **[Audit logs](docs/agents/audit.md)** — read before adding *any* write:
  each one gets a zlog line labelled `"audit":1`, from its controller, never
  left to its row. Why the entry point, not the controller, names the
  client, and what must never be in a line.
- **[Admins](docs/agents/admins.md)** — the superadmin, the admins and their
  OIDC sign-in. Why only the superadmin picks the provider, why an admin is
  looked up at every request, and why a deleted one keeps its row.
- **[Deleting an account](docs/agents/account-deletion.md)** — what stays and
  why, why a new table must be cleared with its account, why the server never
  makes or drops an earlier release's `users` table, and what stops a deleted
  account's tokens.
- **[Moving an account](docs/agents/account-move.md)** — everything of one
  account given to another. Why it is three steps, which list a new table
  goes in, and why nothing may start an agent without asking it.
- **[Importing an account's data](docs/agents/account-import.md)** — read
  before changing the export's shape too. Why the file is never believed, why
  its body never reaches Fiber, what holds an import within a small server's
  memory, and why a file of v0.28.5 must keep importing.
- **[Root is account 1](docs/agents/root-account.md)** — read before adding a
  column that names an account: its name is how the move of an older server's
  root finds it. Why files are never moved, and where a former id is read.
- **[Email to accounts](docs/agents/mailings.md)** — `controller/mailing`.
  Why a claimed email is never claimed again, why a mail server's fault fails
  nobody, and why no address is stored or logged.
- **[Telemetry](docs/agents/telemetry.md)** — a new action is four places or it
  reads as zero, and the machine actions carry no workspace on purpose.
- **[Events](docs/agents/events.md)** — experimental. Named signals that let one
  workspace trigger tasks in another; publishing is agent-driven, not automatic.
- **[The Pano](docs/agents/pano.md)** — the account's shared markdown docs.
  Why a file must be linked to be stored, why agents have no search, and
  what workspace 0 means.
- **[The server's license](docs/agents/license.md)** — the edition an admin
  chooses, and the key whose limits gate sign-ups, invitations and agent
  launches. Why the public key is agentrq-pro's, why an expired key still
  passes the config check, and what a lock must leave open.
- **[Storage and public links](docs/agents/storage.md)** — every attachment and
  skill file has a public link that is its only credential, predictable by
  design. Why the three checks on the unauthenticated `/storage/` route must
  stay, and why the storage dir is never served any other way.
- **[Slack](docs/agents/slack.md)** — why nothing from Slack is looked up by its
  channel alone, and what an organisation-wide install or a shared channel
  sends instead of the team.
- **[Skills](docs/agents/skills.md)** — why content is never in the database and
  the blob is written first, why an oversized file is refused rather than cut,
  why the importer builds its own GitHub URLs and keeps only referenced files,
  why the UI never lists a skill's other files, and why every skill or
  memory write must tell Git Sync.

## Rules that hold everywhere

These are here rather than in a note because you can break them from outside the
area they belong to — while adding a route, or a single API call.

- **API naming**: All JSON fields in API requests and responses MUST use `camelCase` (e.g., `workspaceId`, `createdAt`). Never use `snake_case` in the API surface.
- **Backend layers**: Follow view-entity-model separation; only `view` structs define the API schema. Avoid using repository directly from handlers; use controller methods instead.
- **A handler reads the signed-in id from `service/signedin`**: `PersonID` for
  what is the person's own and who did something, `AccountID` for everything
  else. Both are the same today, so a wrong one shows only in
  `TestEveryRouteWorksByThePersonOrTheAccount`, where a new route needs a case. A door beside REST asks `auth.Identity.PersonID`
  or `AccountID()` the same way, and a ticket it takes carries both.
- **An add-on's tables are named `addon_<add-on>_<table, plural>`**, set by
  the model's `TableName`; `addon.Register` refuses any other, so an add-on
  never collides with a core table or another add-on's.
- **A change writes only the columns it changed, and only to a row still
  there.** Never `Save` a row read earlier: it puts back a switch turned off
  since, and inserts a deleted row again.
- **No statement a running server makes answers `*`.** A column a newer release adds then fails an
  older one's cached Postgres statements. GORM names a model's columns
  (`QueryFields`); `clause.Returning{}`, a `.Scan` without `Select` and
  `table.*` do not.
- **Hold one database connection at a time.** In a transaction or under open
  rows, query only through them: a second connection from a small pool is
  waited for forever.
- **SQL text is constant; values go through `?`.** Never paste request input
  into a query, an ORDER BY, a column or a table name. A test in the
  repository fails on SQL built at run time outside a short reviewed list.
- **Paths are read the same way everywhere**: `service/server` refuses one
  with "." or ".." segments or a "#", and any CONNECT, before any check or
  route. A new public listener needs the same, or its checks and its router can
  disagree.
- **Host names are built and matched only in `service/hosts`**: the app's, the
  MCP servers', and the certificate's. A copy elsewhere is missed when the
  names change, and its requests are refused or sent to the wrong server.
- **A log holds only the request headers `service/log` lists**, and a session
  id or a file link only as its `Mark`. Ranging over `r.Header` into a line
  writes every header a proxy or client thought to add.
- **A goroutine or timer recovers** (`recovery.Go`, or `defer recovery.Log`),
  or a panic in it ends the server; `service/recovery`'s test lists the few
  that are left to, and why. Recovering must leave no lock held.
- **A job ends when told, and `Shutdown` waits for it**: its start answers a
  channel closed once it has, appended to `jobs` in `app.New`, and a reader of
  events calls `Done`. Otherwise it runs on after the database is closed. A
  reader that publishes while it handles sets `Tells`, or those events drop.
- **A check of a right that failed is not a no.** Answer it with `notChecked`
  (outside Fiber, `mapper.FromErrorToStatus`), never `err != nil || !ok` as one
  403: with the database away a person is told they may not, and an agent's
  client stops trying.
- **REST routes go on Fiber**, under `/api/v1`. The stdlib `mux` in `app.go` is
  only for SSE and the WebSockets (daemon, terminal, browser,
  native ACP), and it **takes precedence for
  exact path matches** — so registering a Fiber route there as well does not
  duplicate it, it silently shadows the handler and hangs the request.
- **The live stream is subscribed to only through `useEventBus`**, where one
  tab holds every tab's streams, elected by a Web Lock or, at a plain-HTTP
  address that has none, over a BroadcastChannel. An `EventSource` opened
  anywhere else keeps one of HTTP/1.1's six connections to the host for good,
  and on a plain-HTTP server three tabs then never send another request.
- **Signing out reloads nothing.** State kept for the signed-in person at
  module level, in a store or the shell registers `onForgetPerson`, and a new
  storage key goes in `useForgetPerson.js` as the person's or the browser's —
  or the next person sees it.
- **The shell asks for nothing until a user is read, or one was read in this
  browser within a day (`signedInLately`).** A load of its own goes in
  `loadShell`, its end in `stopShell` (`App.vue`): one started on mount also
  runs on the login page. `test/shellRequests.test.js` counts the requests.
- **A form left open sends only what was changed in it**, never the whole of
  what it loaded, or Save puts back what changed elsewhere
  (`useChangedElsewhere` does this for a form). A workspace setting
  goes in `settingsForm` and, as a pointer, in `view.WorkspaceChanges`; a
  server that sends no `updatesKeepOmitted` empties what it is not sent.
- **Never introduce an absolute API URL in the frontend.** It addresses the API
  with same-origin relative URLs and authenticates with the `at` cookie; an
  absolute URL works in the browser and breaks the desktop app, where it becomes
  a cross-origin request with no cookie. `terminalSocketUrl` and `serverOrigin`
  are the only exceptions, for a reason given in
  [the daemon note](docs/agents/machines-and-daemon.md).
- **A new dependency starts at its latest release**, and its range floor is
  that release (`^x.y.z`, not an older one). An older pin arrives with its
  advisories already open, and the floor lets a lockfile fall back to them.
- **Never read a cookie by its name alone.** A server on a parent domain sets
  cookies of the same names for every host below it, and the older one comes
  first: read them all and pick with `auth.OwnCookie`, or this server's users
  are refused.
- **A request to an address a person or another service chose goes through
  `egress.GuardedClient`**, redirects included, never a plain client.
- **Count a client by its peer address, never by a header.** Only
  `middleware/clientip` reads `X-Real-IP`/`X-Forwarded-For`, and only from
  `AGENTRQ_TRUSTED_PROXIES`; it puts the client in `RemoteAddr`. A header read
  anywhere else is one the client writes, and spoofing it escapes the throttle.
- **A button that answers a card sits in a `v-settled="<card id>"` row**
  (`useSettledAnswer.js`), or a double click also answers the card that moves
  under it. A scroll the app makes itself goes through `scrollByApp`.
- **Every time shown goes through `withClock`** (`useTimeFormat.js`), and a
  time is picked with `ClockInput`/`DateTimeInput`. `hour12`, or a native
  time or datetime-local input, shows the browser's clock, not the account's.
- **A page's first read goes through `useServerWait`.** Read once, a page opened
  while the server restarts stays on its error until somebody reloads it.
- **Never relax backend CORS to accommodate the desktop app.** It does not need
  it — see [the desktop note](docs/agents/desktop.md) — and doing so widens the
  attack surface of every deployment.

## Running tests

```bash
cd backend && go test ./internal/...
```

Mock packages are **generated** (gitignored). Run `make mocks` before testing if they are missing. `mockgen` lives at `~/go/bin/mockgen`.

## Commit and pull request convention

Include `Task: <taskID>` in the commit body for traceability.

A pull request description carries the same five points, in this order:

- **What changed** — plain English, one or two sentences at most. Describe the
  behaviour, not the files; a reader who has never opened this repo should
  understand it.
- **Why changed** — the reason, concisely.
- **Test coverage report** — coverage of the lines this PR introduces, and the
  effect on the total.
- **Other reports** — optional, anything else worth recording.
- `Generated with [AgentRQ](https://agentrq.com) for TaskID: <taskID>`
