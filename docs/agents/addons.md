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
- **It declares `Sealed`, empty when it encrypts nothing**: `rekey` changes
  only the columns named there, and refuses an add-on that says nothing.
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
- **The config page sends no mask under an entry whose `id` changed**
  (`utils/configEntries.js`), nested lists too: the server pairs by `id`, so one
  renamed to a removed entry's would take that entry's secrets.
- **Build runs only when it is on**, at start: the config is read once, so
  turning one on or off takes a restart, like any other block. **Start runs
  last in `New`**: an earlier failure would leave its work running unstopped.
- **`EnabledEnv` is laid over every config made (`overlay`), never stored**:
  stored, it outlives the variable; skipped, a save passes an add-on that
  looks off.
- **An add-on turned off at the last start is held off if its `Check` refuses
  once its variable turns it on** (`settled`); one that was on, built or not,
  stops the start, or a sign-in check goes quietly. Instances share that record (`ranKey`), so their
  variables must match.
- **Its routes are added after every core route.** Fiber matches in order, so
  an add-on's path or `Use` registered earlier takes a core route over.
- **`PublicRoutes` go under `/api/v1/public/addons/<name>`, before the sign-in
  middleware**, and the 404 for the rest of `/public` stays between them: a
  core route under `/public` would be open to anybody.
- **A public route's `Authorization` is dropped by how it is written**
  (a bearer or a schemeless credential, anywhere in its list), never by what it
  holds: comparing it with a token shows a right guess apart from a wrong one.
- **A public route's body is bounded in net/http** (`PublicDeadline`,
  `PublicBody`): Fiber reads it whole, and for ever, before any route runs.
  The deadline wraps every gate that may refuse one; neither touches an MCP
  host, where every path is MCP's.
- **`AdminRoutes` go under `/admin/v1/addons/<name>`, never on `/admin/v1`
  itself**: a `Use` there runs on core's admin routes, config among them.
- **The admin pages read which add-ons are on from `/admin/v1/session`**, not
  `/auth/user`: an admin has no account, so that one answers 401. An add-on's
  page asks at each visit (`beforeEnter`), never in `whileOn`: the router keeps
  a lazy component, so one opened while off stays blank once it is on.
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
- **A new way to make a top-level object goes through `r.create` or
  `objectCreated`** (`repository/base/hooks.go`), or an add-on never hears of
  it. A new type goes in `addon.ObjectTypes()`, which a test compares.
- **The add-on that keeps the accounts has moved them by the end of its
  Build**: the server reads who was deleted only after it, and refuses to start
  while `users` is still there.
- **`AgentStarting` never runs for an agent started again**: refused then, a
  person's running agent would be gone after a secret was replaced.
- **A task's workspace changes in two places**, `UpdateTask` and
  `MergeForkIntoParent`: both run `TaskMoved`.
- **`Host` answers core's refusals as `*addon.Refusal`**, through
  `FromErrorToStatus`, the REST API's own mapping: an add-on cannot read
  core's error types, and would answer a limit with a 500.
- **`DeleteFinishedTasks` reads each task again once its row is held**
  (`heldFinishedTask`): a message never touches its task's row, so a task
  listed as untouched may have one by then. It compares the times in Go, as
  SQLite compares them as text.
  On Postgres it takes each row it will delete at once or leaves the task
  (`NOWAIT`): an answered card takes the message first, a workspace's id reset
  the task first and a person's deletion the task last, so waiting in any
  order deadlocks with one of them.
- **A finished task with a link to a Pano doc is never deleted as old**: the
  doc ticks its item by the task's status, and would untick finished work.
  Nor is one that any account's doc, or a comment on it, links to anywhere in
  its text or shows a file of by its address: either would lead nowhere. A new
  page a task opens on goes in `taskAddress` too. `shownFiles` reads a doc once
  a version, so a write to `markdown` that leaves `version` alone is missed.
  The deletion compares the docs' stamp again once it holds its rows: a doc
  saved while it waited would lose its file.
- **Nor is one with a task under it**: a schedule's runs link its files. A
  person's deletion of a schedule still breaks those links.
- **An edit in place of a message is written on its task only when the task
  last changed over an hour ago** (`messageEdited`): on every edit, a moving card
  would reorder the lists and wake the supervisor.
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
- **`LicensedBy` is asked at every read of the config, never kept**, as a saved
  license counts at once. While it says yes and no key is saved there, the page
  hides `LicenseField`, still sends it, and shows it once a refused save may be
  about it. A saved key is shown, to be changed or removed.
- **A `textLinks` link is a relative path marked `data-app-link`, which
  `App.vue` hands to the router.** An absolute URL breaks the desktop app,
  and any other relative link is drawn as dead text on purpose.
- **A `linkPaths` entry's `mark` names a key of `LINK_MARKS`**, never a
  path of its own: the panel draws only the marks core holds.
- **A `linkPaths` entry's `name` reads reactive state**: the panel calls it in
  a computed, so a title fetched into a plain object never appears.
- **An add-on with an account id in any column needs an `AccountIDReset`
  hook**, which runs once, at start, before Build; one not linked then moves
  its rows by `Host.AccountIDResets`, and what it keeps in `Files` always.
- **An add-on with a `user_id` column needs an `AccountDeleted` hook, and one
  with an email address an `AccountDeleting` hook**: core deletes only its own
  tables, the person was told all their data goes, and by `AccountDeleted` the
  address is erased and matches nothing. One that keeps what an account owns
  needs `AccountEmptied` too.
- **`addon/servertest` starts the released server in a test**, not one put
  together for it: what it changes goes through `app.Config.InTest` and is
  only what paces people (write limits, the Git Sync wait, how soon an add-on is asked
  again about an open connection) and the logger.
  Never add a way to skip a check there: a test would pass on what no server
  does.
- **`servertest` sets the process's logger and default transport once**, and
  they ask for the running server: a stopped server's leftover goroutines
  still read both, so swapping them per test is a race under `-race`, which
  add-on repositories run. `FailDB`'s callbacks go in before `app.New` for
  the same reason: the server's start-up backfills are already querying.
- **A session is read through one `auth.Authenticator`**, never
  `ValidateSessionToken`, or the people an add-on refuses are let in there; a
  test fails on a new caller. The server checks the token first, so an add-on
  can only refuse or add an organization.
- **Root is let in before the add-on is asked, and `/auth`'s own routes are
  registered before the add-on's**: either the other way round, and a broken
  add-on locks everyone out, or takes the root token.
- **Root sign-in is on whenever no add-on signs people in** (absent, off, or
  not running), whatever `rootLoginEnabled` says (`handler/api` `New`), or a
  server with nothing else locks everyone out.
- **The server signs in root alone**: with no sign-in add-on every other
  session is refused (`NewRootAuthenticator`). One on but not running answers
  503 and not 401, which would end sessions for good over a lapsed license
  (`addOnAuthn`).
- **`/auth/logout` is public**, or a person whose access token has expired, or
  whom a sign-in add-on refuses, leaves their session in the browser.
- **A refresh and `/auth/logout` leave the cookies alone for another
  site's request that carries none** (`anotherSitesForm`), a form it would sign
  the person out with. Not in `clearSession`: an add-on's `End` may run on the
  way back from another site, and must always remove them. Never refuse
  `/auth/refresh` over its headers: a browser that sends others than expected
  would sign people out.
- **The rate limiter asks the server's own check, never the add-on**: it runs on
  every request, static files too, and a slow add-on would hold up the app.
- **A connection that stays open is watched (`Authenticator.Watch`)**, apart
  from its own loop, which a slow add-on would stall. Only
  `addon.ErrNotSignedIn` ends it or a session; the add-on failing is
  `auth.ErrUnavailable`, a 503, since the web app takes a 401 for signed out.
  `access.KeptOut` answers a person not found so too, ahead of a server's next
  read of the deletions; another read error ends nothing.
- **`Host.SignIn.Account` and `Start` refuse root's address**: a session with
  it is root's, whoever's id it carries.
- **Core's own tests name no add-on**: what an add-on gives is a stand-in's
  (`groupSkills` in `internal/app`). The team tables' moves are core's for
  good, since a server may be upgraded from one that had Teams, and tested on
  the old tables written out, with no add-on linked.
- **A closed account (`ClosedAccounts`) is refused by default**: what stays
  open is listed in `controller/closedaccounts`, so a new route needs nothing.
  A new way into an account outside REST and MCP, or work that runs by itself,
  must ask `closed.Closed`, or it goes on for a closed account.
- **Ask before a connection is opened, not only watch it after**: watching
  ends it too late, once something was attached, stored or sent. And a wait
  timed against closure takes the notice (`Watch`), since a look every so
  often misses a close and reopen in between.
- **An allow reaches no agent of a closed account, on any way out**: it is
  checked where MCP delivers one, and again where a native agent is answered,
  resumed or taken over.
- **A release that knows no closed accounts closes nobody**: during a rolling
  upgrade its instances still run what a new one holds, a hook's too.
- **Closing fails open**: a list not read for 5 minutes closes nobody, since a
  broken add-on must not lock everyone out.
- **A signed-in route is named by its scope**, or an add-on's `Authz` is never
  asked about it. A new door a session opens outside Fiber asks
  `service/authz` itself; a new write says in `namedInRequest` what else its
  request names. **A route with a second id holds it to the path's first**, in
  its query or in `access.PathThere` (the handler's `pathChild` names it):
  only the first is asked about.
- **An object `Authz` refuses is answered byte for byte as one that is not
  there**, at every door, and so is an add-on that fails: ask first, look it up
  after. A new door goes in
  `TestARefusedObjectIsAnsweredAsOneThatIsNotThere`.
- **A yes of `Authz` only narrows**: the queries still hold each person to their
  own, which is why one that does not run asks nothing.

## Working on another account

- **A session on another account than its person's is asked of `Authn.WorksOn`
  at every request and on every open connection.** No answer is a 503, never a
  turn to the person's own account. Root never switches.
- **`Authn.StartsIn` is asked only at a sign-in**, of a browser that keeps no
  choice or one that no longer holds, and of somebody `NoAccount.Is` says yes
  to. A renewal that asked about others would move them mid-use. No answer
  refuses, never their own instead.
- **Somebody with no account of their own (`Authn.NoAccount`) is refused by
  default**: `Authenticate` answers `auth.ErrNoAccount`, an error at every door,
  and only the REST middleware opens `personsRoutes` and the add-on's `Open`. A
  new door needs nothing; never read the identity that comes with the error. It
  is asked each time and kept in no token, so an older session is covered.
- **It asks about the person, never an account**: an account's agents and
  notifications go on, whoever is asked about (`access.AccountKeptOut`). It is
  asked after `Authenticate`, which an add-on may rely on.
- **What a ticket opens asks `access.StillAdmitted`'s question first**, one's own
  account included: the ticket may be from before.
- **Going back to a release without this is not safe once somebody has
  switched**: it renews their session as their own account, under a page that
  still shows the other.
- **Its tokens have an audience of their own** (`audienceFor`), so a server that
  does not know `acc` refuses them instead of serving the person's own.
- **A page names the account it was loaded for** (`X-AgentRQ-Page-Account`, or
  `pageAccount`), and another account's session answers no request without it,
  bar `/auth/user` and files (`_file:read`, `_attachment:read` routes). A new
  door outside REST checks `Identity.ShowsAccount`.
- **Nothing that keeps working after the person has left is made on another
  account** (`onAnotherAccount`): no credential of the account alone (enrolment
  code, browser ticket, hook URL), no program or agent sign-in a machine keeps
  and no hook module (clearing or removing one is allowed), and no way out of
  it that they choose (Slack, GitHub, GitLab, Git sync). A new one refuses too,
  until it names the person. **An add-on's route that keeps either** (a
  webhook, a share link) refuses where `Host.PersonID` differs from
  `Host.AccountID`, and its tool's action says `OwnAccountOnly`.
- **A page sends none of those there on its own** (`pageAccount()`): Machines
  asks for no code, and no page offers a machine or sends anybody to add one.
  Asked anyway, the refusal reads as a broken page to somebody new.
- **While `Authn.Shared` says so, the account's own agents have a member's
  rights too** (a member can task them): mark such an action `OwnAccountOnly`,
  or ask `ToolCall.OwnAccount`; a `MemberOf` check alone lets the own token through.
- **An agent token made by a member names them and is signed with its own key**,
  so a server without this refuses it, and only `ValidateAgentToken` takes it,
  asking `WorksOn` each time, not `Authz`, which is asked when it is made. A
  door that should admit members calls that and wraps what stays open in
  `auth.WhileMember`; `ValidateToken` turns them away. A token is minted for who
  asks (`auth.Member`): left empty it is the account's own, and outlives the
  membership.
- **What the refusals do not cover**: whoever can open a terminal on the
  account's machine can keep something, and a launched agent's token is on that
  machine for up to a year. Event triggers, workflow steps and allow-all
  settings written there go on acting on the account's machines; the owner sees
  them.
- **Whoever lets somebody in calls `Host.MemberAdded` in the same transaction**,
  or the work of somebody who came back keeps being paused. `Authn.Admin` says
  who may start paused work again.
- **A renewal writes the device cookie again only once it is 30 days old**: at
  each, one answered after a switch would put the old choice back.
- **A renewal keeps the account** the device cookie names, and asks again; it
  never turns to the person's own by itself. A sign-in takes it up too, or where
  they may no longer, starts again as with no choice.
- **A switch chooses** (with `StartsIn`, so does a sign-in), by writing that
  cookie: `POST /api/v1/auth/refresh/account`
  with `{accountId}`, `""` for one's own, which is what an add-on's menu calls.
  It is under the refresh cookie's path, so it works with the access token
  expired and the account refused.
- **`Host.MemberRemoved` names the person, pauses their work and raises the
  account's number** (`access.Numbers`), which
  refuses every launched agent's token made before and restarts the agents; a
  person's own tokens say `ByHand`. A new door for agents reads tokens through
  `AgentClaimsUnasked`, or a copied one stays good there. Where the
  membership goes in a write of its own, call `MemberRemovedIn` in that write,
  `AccountDeleting` included: a call after the commit is lost with a server
  that stops between. Never from `AccountDeleted`, which runs again.
- **A page loaded on an account no longer theirs goes to their own**
  (`useLostAccount.js`), or a reload ends on the sign-in page with nothing
  said. Only before the page has read a user: one that has keeps its banner.
- **Upgrade every instance before anything issues such a session**: an older one
  beside a newer renews it as the person's own account, under a page that still
  shows the other.

## Who did it

- **The person on a row comes from the request's context** (`attribution.Person`,
  set by `newContext`): a handler that writes with `c.Context()` stores nobody.
  Slack, CoreMCP and agents never set one.
- **An answer to a card carries its person with `entity.WithAnswer`**: it may be
  written later, on the agent's own connection, which names nobody.
- **Core keeps only the id.** Names are read from the accounts, and only for ids
  a task itself holds, so nobody is looked up by an id of their choosing.
