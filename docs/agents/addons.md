# Add-ons

> Read before changing `backend/addon` or `frontend/src/addons.js`.

An **add-on** is a feature an admin turns on: its config block's `enabled`,
on `/admin/config`. None is in this repository: Teams, Projects and Webhooks
are in agentrq-pro.

- **The registration API is public (`backend/addon`), never `internal/`.** Go
  refuses an import of `internal/` from another module, and an add-on lives
  in another repository. Its exported types name nothing from `internal/`.
- **An add-on registers itself from `init`**, so a server links exactly the
  add-ons it imports, in the untracked
  `backend/cmd/server/addons_external.go`. The frontend
  mirrors it: `frontend/addons/index.js` is empty, and the untracked
  `frontend/addons/external.js` lists them, found by `import.meta.glob` so its absence is
  no error and no vite alias is needed (the desktop build has none).
- **Its tables are migrated whether it is on or not**, so turning it on needs
  no migration, and are named `addon_<name>_<plural>`: `Register` refuses any
  other, at start.
- **What it `Adopts` is its own only once a server listened with it built**
  (`recordAddOnsOn`), not when `enabled` is saved: an unlicensed add-on, or a
  start that failed, left sign-in on the old settings, which must still count.
- **An adopted value the add-on's `Check` refuses is skipped, not stored**
  (`adoptAll`): stored, it stops every start, and the admin page with it. That
  `Check` runs in `Load`'s transaction, so it must never read the database.
- **Adopted settings move by group, never one by one** (`unit`): half a client
  taken over leaves its id beside another client's secret.
- **The login page's `signIn` slot never asks which add-ons are on**: that
  list is the signed-in user's. `offered` reads `/auth/config` instead.
- **Build runs only when it is on**, at start: the config is read once, so
  turning one on or off takes a restart, like any other block. **Start runs
  last in `New`**: an earlier failure would leave its work running unstopped.
- **`EnabledEnv` turns an add-on on in the config the server makes, never in
  the row** (`appconfig.overlay`): stored, it would outlive the variable, which
  is why `Defaults` may not hold it either. Every config goes through `overlay`,
  or a save is checked against an add-on that looks off.
- **An add-on its variable turns on, off when the server last ran, is held off
  when its `Check` refuses its block**, or another add-on's does with it on
  (`settled`): what was stored while it was off, unchecked, would stop every
  start and the admin page. One that was on stops the start instead: a sign-in
  or permission check must never go quietly. That it ran is a record of its own
  (`ranKey`): what it owns does not tell. The last instance to start writes it
  for all, so every instance must have the same variables.
- **Its routes are added after every core route.** Fiber matches in order, so
  an add-on's path or `Use` registered earlier takes a core route over.
- **Its routes are described in its own `openapi.yaml`, never in
  `backend/openapi.yaml`.** `addon/apitest` merges an add-on's fragment
  into the server's document for the add-on's tests that compare the two with
  the server, and refuses a path or component both name: a fragment adds,
  never changes. Core's document must stay valid
  alone (`TestOpenAPIDocumentIsValidOnItsOwn`): it describes a server
  without the add-on.
- **Its block is seeded from its `Defaults` under the config**
  (`config.Defaults`), so yaml and the stored row still win, and the block is
  listed on the admin page. Refused: a block core or a service
  (`serviceBlocks`) reads, which the add-on's `enabled` would write into, and
  `Defaults` that turn it on, which only an admin does.
- **An add-on its license does not cover answers `addon.ErrNotLicensed`**
  from Build: the server starts without it. Any other Build error stops the
  start, which an unlicensed add-on must never do.
- **An add-on that needs another one, off in this start, answers
  `addon.ErrDependencyOff`** from Build, wrapped with which: the server starts
  without it and logs why. Its `Check` must not refuse that case, since a
  refusal at start stops the server.
- **`checkAddOns` runs at start as well as on every save.** A stored config
  was never checked against an add-on linked after it was saved.
- **Build the server package, never `main.go` alone** (`go build ./cmd/server`):
  the files beside it register the add-ons.
- **An add-on's route checks a workspace id with `Host.CanOpenWorkspace`**,
  core's own check. The signed-in middleware says only who the user is.
- **`Host.Origins` and `Host.Domain` come from the one `hosts.Deployment`.** An
  add-on that licenses by `Origin`'s host turns off when its region changes it.
- **The server says which are on** in `GET /auth/user`'s `addons`, and the app
  shows only those: a bundle may hold an add-on the server does not run.
- **`Host.Events` is the CRUD bus under public names, never the bus itself.**
  `addOnEvents` maps actions to `addon.EventTypes()`, and a test fails when
  the two differ; a name, once listed, keeps its meaning, since an add-on may
  store it. The bus's reader never queries: the Pano lookup runs after the
  buffer, or a slow database drops other readers' events.
- **An add-on's telemetry is one `addon` action**, its label from the
  add-on's `Telemetry` list, primed at start; another counts as `unknown`.
- **`Hooks` are on `AddOn`, not `Parts`, and run while it is off**: its
  tables are migrated while off, so its rows must follow core's then too.
- **Hooks run inside the change's transaction**, which `base.change` opens
  in `addon.WithAfterCommit`: a hook tells of its change only through
  `AfterCommit`, or a rollback leaves a page told of what never happened.
  A new transaction that changes what a hook watches goes through `change`.
  One inside another keeps its own queue, so a savepoint rolled back drops
  only its own work.
- **A task's workspace changes in two places**, `UpdateTask` and
  `MergeForkIntoParent`: both run `TaskMoved`.
- **`Host` answers core's refusals as `*addon.Refusal`**, through
  `FromErrorToStatus`, the REST API's own mapping: an add-on cannot read
  core's error types, and would answer a limit with a 500.
- **The add-ons are built before the crud controller**, which runs their
  parts; `addOnServices` reads the controller lazily for the host.
- **An add-on's tool name, and a trigger target's kind, is checked at start**
  (`checkAddOnParts`): a core tool's name, a retired one's, or another
  add-on's would take a tool over. A tool name is checked against both
  servers': telemetry knows a call by its name alone.
- **`ActionToolsMiddleware` takes `isActionTool`**, the core names and the
  add-ons': a flat call to an add-on's tool is folded into a payload too.
- **A plugin docs test reads the tool names from source**, so the workspace
  tool stays `mcp.AddTool(mcpSrv, &mcp.Tool{Name: "workspace"`.
- **`targetKind`/`targetId` are on `events` only when an add-on has a
  target** (the two Params types), and the trigger listing hides a target
  no add-on that is on has. The orphan sweep deletes only rows with no
  `target_kind`: the add-on deletes its own.
- **`LicenseURL` must be https**: the admin page puts it in an `href`. So
  does a `mailto:` of `LicenseEmail` and `LicenseSubject`, which is why the
  email must be a bare address and the subject one line.
- **A `textLinks` link is a relative path marked `data-app-link`, which
  `App.vue` hands to the router.** An absolute URL breaks the desktop app,
  and any other relative link is drawn as dead text on purpose.
- **A `linkPaths` entry's `mark` names a key of `LINK_MARKS`**, never a
  path of its own: the panel draws only the marks core holds.
- **An add-on with a `user_id` column needs an `AccountDeleted` hook, and one
  with an email address an `AccountDeleting` hook**: core deletes only its own
  tables, the person was told all their data goes, and by `AccountDeleted` the
  address is erased and matches nothing.
- **`addon/servertest` starts the released server in a test**, not one put
  together for it: what it changes goes through `app.Config.InTest` and is
  only what paces people (write limits, the Git Sync wait) and the logger.
  Never add a way to skip a check there: a test would pass on what no server
  does.
- **`servertest` sets the process's logger and default transport once**, and
  they ask for the running server: a stopped server's leftover goroutines
  still read both, so swapping them per test is a race under `-race`, which
  add-on repositories run. `FailDB`'s callbacks go in before `app.New` for
  the same reason: the server's start-up backfills are already querying.
- **Core's own tests name no add-on**: what an add-on gives is a stand-in's
  (`groupSkills` in `internal/app`). The team tables' moves are core's for
  good, since a server may be upgraded from one that had Teams, and tested on
  the old tables written out, with no add-on linked.
