# Add-ons

An add-on is a feature that plugs into AgentRQ: its own tables, config, REST
routes, background work and screens. An admin turns it on from the admin
config page (its block's `enabled`), and the server starts it at the next
start. A server links only the add-ons it was built with.

## Writing one

The server side registers itself through the public `addon` package:

```go
package notes

import "github.com/agentrq/agentrq/backend/addon"

type Note struct {
	ID   int64 `gorm:"primaryKey"`
	Text string
}

func (Note) TableName() string { return "addon_notes_notes" }

func init() {
	addon.Register(addon.AddOn{
		Name:     "notes",
		Block:    "notes",
		Defaults: []byte("enabled: false\nmaxPerWorkspace: 100\n"),
		Models:   []any{&Note{}},
		Build: func(h addon.Host) (addon.Parts, error) {
			return addon.Parts{Routes: routes(h)}, nil
		},
	})
}
```

- `Name` is lower case letters and digits. Every table is
  `addon_<name>_<plural>`; the server refuses to start otherwise.
- `Block` is the add-on's config block, seeded from `Defaults` and listed on
  the admin config page. It may not be a block the server already reads, and
  `Defaults` may not set `enabled: true`: only an admin turns an add-on on. `Check` may refuse a config, so an admin cannot save
  one that would stop the next start.
- `Defaults` may hold `${VAR:default}` placeholders, filled in from the
  environment as in the server's own yaml. The admin config page shows every
  field in clear except one whose name contains `secret`, `password`,
  `token`, `privateKey` or `apiKey`, whatever its type: name a secret field
  that way, and never a limit or a switch, whose value the page could not show.
  A group is no field: each setting in it goes by its own name.
- `EnabledEnv` names an env var that turns the add-on on, such as
  `AGENTRQ_NOTES_ENABLED`. True when the server starts, the add-on is on
  whatever an admin saved, and the saved value stays as it is; unset, empty or
  false, the saved value decides, so an admin can still turn it on and off. A
  value that is neither true nor false is logged and ignored. While the variable
  turns it on, the config the add-on and its `Check` read says `enabled: true`,
  and the admin config page shows the switch on, names the variable, and refuses
  to change it. `Defaults` must then leave `enabled` false, with no placeholder:
  stored, the variable's value would outlive it. When `Check` refuses the block
  of an add-on with `Adopts` that was off when the server last ran, the server
  starts without it, on the settings it has used so far, and the admin config
  page shows why until it is mended. In any other add-on the refusal stops the
  start, as it does when an admin turned it on. Set the variable alike on every
  instance: what the last one to start ran with counts for all.
  Without `EnabledEnv`, a placeholder in `Defaults` only fills `enabled` in the
  first time the block is stored.
- `Adopts` lists the settings the add-on takes over from another block, each
  `{Block: "auth", Path: "google", To: "google"}`: a setting or a whole group,
  to one `Defaults` has. The server copies it at every start, the add-on on or
  off, so turning the add-on on uses what was in use last. A setting an admin
  changed in the add-on's block is kept. Once the server has run with the
  add-on on, the block is the add-on's own and is never copied over again,
  even while it is off. A setting a release drops is set aside, encrypted, and
  is adopted from there too: by a server that skipped the releases in between,
  or that links the add-on later. A value `Check` refuses is not taken over,
  and the log says so: the add-on keeps the one it has, the server starts, and
  the value is tried again at each start, once the add-on has been on only
  where it had nothing.
  Where the old setting was never filled in, or has only yaml's defaults and
  not the client the add-on has, the add-on keeps its `Defaults`.
  Of a group only the settings `Defaults` names are taken over; the log names
  any other that has a value. Settings of one group listed one by one must go
  into one group, so a client id is never parted from its secret.
  Settings of one group are taken over, refused or kept together, as a client
  id and its secret are one client: an admin's change to one keeps them all.
  Add `Adopts` in the release that
  adds the setting: later, one filled in from an env var that has changed since
  can't be told from an admin's, and is kept, as the log says too.
  A setting dropped also stays in the database for an older
  release: going back to one signs in with what an admin saved, and a change
  made there is adopted at the next upgrade, until the add-on has been on. Only
  a release from before the setting existed drops it: a later one then fills it
  from env vars again.
- `Build` runs only when the add-on is on. `Parts` adds routes under the
  signed-in `/api/v1`, after the server's own, so a path the server already
  serves stays the server's; and work started and stopped with the server.
  `Build` answering `addon.ErrNotLicensed`, or `addon.ErrDependencyOff` when
  an add-on it needs is not on, wrapped with why, leaves the add-on off and
  the server starting, and the admin config page shows that error on the
  add-on's block; any other error stops the start.
- `addon.Round(ctx)` begins one round of an add-on's own work: a look of a
  timer, an item of a queue. In [maintenance mode](MAINTENANCE.md) it waits
  until that is over. Call it before reading what the round will write, call
  the `end` it answers when done, and stop when `ok` is false. A
  `Build` runs in maintenance too, on a server that starts in it: it may only
  repeat what an earlier start of the same release wrote, so that nothing
  changes. `Start` runs once maintenance is over, before anybody is served.
- `addon.Budget(ctx, d)` limits a read that answers with what it has once `d`
  is up, such as a count for a preview. A query it stops is logged as a warning;
  every other that times out is an error, and reported to Sentry when that is on.
- `Host` gives:
  - `Config`, `DB` and `NextID` (ids unique across instances). `Config` reads
    the server's blocks too: the operator's terms are at `app.termsUrl` and
    `app.privacyUrl`, so an add-on needs no setting of its own for them. A
    page of an add-on's that signs people in shows core's `TermsLine.vue`
    under its buttons, given the answer of `GET /auth/config`.
  - `Origin`, the web app's address: start the add-on's links with it.
  - `Origins`, the origins of this server's web app, `Origin`'s first.
    Recognize a link to this server by them, not by `Origin` alone: in the
    home region the app answers with and without the region in its host. A
    link is the server's when its origin is one of them and its path starts
    with `Origin`'s path. Another region's origin is never among them, and
    neither are the extra hosts in `app.allowedHosts`.
  - `Domain`, the server's domain, the same in every region; empty on a local
    server.
  - `LicenseNames`: a license key's `serverName` must equal one of these.
    They are the names the server checks its own key against: the web app's
    host and, in a region, the region's hosts and `Domain`, so one key covers
    every region and a key for the app's own host still holds. Each is
    lowercase, with no port; compare the key's lowercased.
  - `Events`, the server's events under their public names (`task.created`,
    `message.created`, …; `addon.EventTypes()` lists them), each with its
    workspace, a fork's own. Read the channel without pause: an event the
    add-on is too slow to take is dropped.
  - `Snapshot`, the resource an event is about, as the REST API returns it,
    without secrets, a task's conversation or a Pano doc's markdown.
  - `Workspace`, any workspace's owner, name and fork parent.
  - `Tasks`, `Task`, `TaskPlan`, `Attachment` and `TaskStats`, a
    workspace's tasks read as its owner reads them, each the body the REST
    API answers (`ErrNotFound` for what is not there). They check no access:
    read only what the add-on's own check allowed.
  - `Memories` and `Memory`, a workspace's memories read the same way: the
    list without content, and one with it.
  - `PanoDoc` and `PanoFile`, an account's Pano doc as its doc route answers
    it (comments, files and attachments), and one of its files.
  - `Email`, a plain text email to an account, when the server sends email.
  - `Mail`, a plain text email to any address, which says whether it went
    (`ErrMailOff` when the server sends none); `MailOn` says whether it does.
  - `SendMail`, such an email with more to it: a footer, an address that
    answers go to, and an unsubscribe link with the headers for one click.
    With `DeliverTo` it is a copy: it goes there, and still names `To`.
    `MailPage` is how it looks, for a preview. After `ErrMailUnclear` it may
    have gone out all the same. `MailText` fills in `{{name}}` with a first
    name, as the server's own emails do, and refuses any other placeholder.
  - `NewsRefused`, the accounts whose person said no to the admin's news, and
    `RefuseNews`, which says so for one: see [Who gets news](#who-gets-news).
  - `Users` and `UserByEmail` (ignoring case), accounts' names, addresses and
    pictures (a picture an add-on reads from a table of accounts itself is passed through
    `storedlink.Read`, `backend/storedlink`, before it is answered); `LockUser`, an account's row held until a transaction ends;
    `Seats`, the license's user limit and the accounts taken, with none free
    while the admin takes no new accounts. They answer from
    wherever the accounts are kept: read them there, never from the `users`
    table, and once the server runs, not in `Build`, when the add-on that keeps
    them may not be built yet.
  - `LockAccounts`, every account held as it is until a transaction ends, on
    all instances, older releases and those still migrating included, for an
    add-on that moves them (`Parts.Accounts`).
  - `addon.AccountsDeletedAt(tx, ids)`, when each of those accounts that is
    deleted was deleted, in a hook's transaction or outside one. It is a
    function, not a `Host` call, so hooks have it with the add-on off too.
  - `Hooks`, every registered add-on's hooks, each kind running theirs in
    turn until one fails, as the server's own changes run them: an add-on's
    change the others must hear of, such as a team it deletes, runs the hook
    in its own transaction.
  - `Seal` and `Open`, for a secret the add-on must read back: the key stays
    in the server. Name every column that keeps what `Seal` answers in
    `AddOn.Sealed`, so that [a change of the key](ENCRYPTION_KEY.md) encrypts
    it again; an add-on that seals nothing says `&addon.Sealed{}`. While one
    says neither, `rekey` refuses to run, as it does when it finds a sealed
    value in a column not named there. A migration drops no column, so empty
    one you stop using, or keep it in the model and in `Sealed`. Never write
    back a sealed value you read: seal it again, or leave the column out of the
    save.
  - `HTTPClient`, for URLs an account chose: it never reaches the server's own
    machine (loopback or its own addresses), link-local or a cloud's metadata
    service, nor a private network unless allowed, and follows no redirect.
    Make one and reuse it.
  - `DataDir`, a folder of the add-on's own that outlives a restart.
  - `Files`, a file store of the add-on's own when its `FilesLike` names one of
    the server's kinds of files (`artifacts`, `skills`, `pano` or `hooks`). It
    is kept where that kind is: on S3 under the `addon-<name>` namespace, or
    on disk under `<storage.dir>/addon-files/<name>/`, apart from `DataDir`.
    It has no setting of its own, so the cluster check that wants that kind on
    S3 covers it, and it is never served publicly or swept by the server's
    cleanup. Keys are slash-separated paths of letters, digits, `-`, `_` and
    `.`. A name that is not one of those kinds refuses to start.
  - `Skills`, the server's rules for a skill: its name, its files' paths,
    sizes and count under `skills.maxFileSize` and `skills.maxFiles`, and what
    its `SKILL.md` must declare, with renaming and `skill://` URIs. A skill an
    add-on keeps is held to them, so it never holds what an account's could
    not.
  - `ImportSkills`, the skills a GitHub or GitLab link names, read as an
    account's own import reads them: under its rate limit, through its GitHub
    App or GitLab connection for a private repository, each skill held to
    `Skills`. It stores nothing; a refusal for the person is a `*Refusal`
    with the status the skill routes answer it with.
  - `AccountSkills`, accounts' own skills for an add-on that moves skills in
    and out of them. `Get` reads one with its files; `Write` writes a new
    one's files outside any lock. Then, in the add-on's own transaction,
    `Create`, `TurnOn` or `Delete` writes the rows; `Sums` and `FileSums` let
    it check that what it planned from has not changed. When the transaction
    fails, it purges what `Write` wrote; after it commits, the keys `Delete`
    answered, with `Purge`. Keeping team skills on leaving goes through the
    same functions. `On` names an account's skills on in one of its
    workspaces, which its agent sees.
  - `GitSyncChanged`, after the add-on changed what an account's syncs push:
    the server pushes again, soon, the synced workspaces and the add-ons' own
    syncs the account reaches, those whose content changed.
  - `GitTarget`, a sync target checked as a workspace's is (GitHub or
    GitLab, the repository's path, a branch a push can make, the server's
    default when empty), answered as the server keeps it or refused with a
    `*Refusal`; `GitRepositories`, the repositories an account's own
    connections can push to, which a sync's page offers.
  - `WorkspaceIDResets`, the workspace id resets since a time, which the
    server logs, and the merges of an account's move, whose `NewID` may have
    rows of yours already: an add-on that was not there for a reset, so whose
    `WorkspaceIDReset` hook did not run, moves its rows by them.
  - `Count`, one of the add-on's `Telemetry` actions, counted as the server's
    `addon` action under `<name>.<action>`, and stored under the id the
    registry gives `addon.<name>.<action>`: every linked add-on's actions are
    registered at start, on or off, and an id is never given again. A count
    may carry an `Outcome`, one of its action's `Outcomes`, counted under
    `<name>.<action>.<outcome>` and stored as the action; one marked
    `NotStored` is counted on Prometheus only, as a failed push is.
  - `Caller`, who makes the change a context carries: its origin (`api`,
    `mcp`, …), and the workspace and agent when an agent makes it.
  - `CreateTask`, a task made as the new task form makes one, the add-on's
    rows saved by `store` in the same transaction; its events follow once it
    commits. What the server refuses for a reason a person should read (a
    limit, an assignee that is not valid) is an `*addon.Refusal`, with the
    status and message its own REST API answers: answer it with those.
    `NewTask.Attachments` are files the task stores as its own, each typed as
    one a browser cannot run: a copy of those on a task the add-on read with
    `Attachment`.
  - `PostTask`, a task made as a person makes one with the REST API's
    create route, for an add-on's route a person calls to make one (a
    copy, say): offered to the workspace's agent at once when assigned to it
    and the agent has room, and answered with the create route's body, for
    the add-on's route to answer with 201. It refuses as `CreateTask` does.
  - `CountFinishedTasks` and `DeleteFinishedTasks`, the tasks of an account
    that are completed or rejected and that nobody has touched since a time,
    a day ago or longer. A task a Pano doc links to or shows a file of, itself
    or in a comment, stays as long as the doc does, and one that other tasks sit under, a former schedule with its
    runs or a task with sub-tasks, until they are gone. Such a task is counted
    only then, so the first count can be smaller than what goes in the end:
    delete again in a later round. They are deleted as a person deletes one,
    with their messages, files and rows, and nothing else is. Count first, and
    ask for a few at a time.
  - `EmptyAccount`, which deletes everything an account owns, with its files,
    and stops its agents, but keeps the account: its sign-in, picture and
    settings. What other people made in its workspaces belongs to the account
    and goes too. It deletes all or nothing, may be called again, and cannot
    be undone. You give it a check, run inside the same transaction before
    anything goes: lock the row that says the account is still to be emptied
    (`SELECT ... FOR UPDATE`, or write it) and return an error if it no longer
    is. An account deleted or not there is `addon.ErrNotFound`, root's an
    `*addon.Refusal`. On SQLite nothing else is written while it runs, and a
    write that waits more than 5 seconds fails: empty large accounts when
    the server is quiet.
  - `MoveWorkspace`, which gives a workspace and its forks to another
    account, for an add-on in which one person works on several. Its ids
    stay, and so do its tasks with their messages and files, its memory,
    presets and statistics. What it was joined to in the account it leaves
    does not come along: machines, skills, Pano docs, event triggers and
    workflow steps, its Slack channel, Git Sync, shared websites, and the
    browsers it notifies, where each person turns that on again. A task an
    agent was at is not started any more, its questions are closed, and it
    publishes no event once done. The
    server does not ask whether the person may: you do, in the check you give
    it, which runs inside the same transaction before anything moves. Hold the
    rows that say so there. A fork alone, the supervisor, a workspace whose
    agent still runs and one with an open task that waits on another
    workspace's, or holds one back, are refused with an `*addon.Refusal`.
  - `MoveAccount`, which gives everything of an account to another: its
    workspaces, archived ones, forks and the supervisor too, its machines,
    skills, Pano docs, events, workflows, hooks, presets, Git Sync, Slack
    channels and shared websites. The ids stay, and the account it leaves
    stays too, empty. It answers once nothing keeps the move from going on;
    then the server stops the account's agents, starts none meanwhile, and
    moves all or, when an agent does not stop, nothing. `AccountMove` says
    how far it is. No agent is started again: tell the person so. Of two
    things with one name both are kept, one under another name. You give it
    the same kind of check as `MoveWorkspace`; it runs twice, before the
    agents are stopped and with the move. Root's account, one that is moving
    and one with an import or export running are an `*addon.Refusal`.
  - `AccountMerges`, which workspaces `MoveAccount` would merge. Two of one
    name, one in each account, become one: the one that moves keeps its id and
    its settings, and takes in the other's tasks, schedules, triggers,
    memories, skills and forks. Show the list before the person says yes, with
    those whose `AllowsAll` is set (the one that stays runs commands without
    asking that the other asks for), and that it cannot be undone. Then pass it
    on as `AccountMove.Merges`. It is made again with the move, and if it
    differs nothing moves: `AccountMove` says so, and you show the new one.
    `AccountMove.Apart`, for both calls, names those to leave as two, such as
    a workspace shared with a team, whose members would see the other's tasks.
  - `AccountContents`, what `EmptyAccount` would delete now, counted by table
    name, with `files`. It changes nothing, and counts nothing an add-on
    keeps.
  - `AgentNames`, the names of the agents changes are put down to, as the
    server names them: one that just connected too, before its row is
    written.
  - `Emit`, a change the add-on made told as the server tells of its own:
    to event triggers, hooks and every add-on's `Events`. Only
    `addon.EmittableEventTypes` (`workspace.shared`), with the resource,
    actor and origin named as `Events` names them.
  - `Live`, a change told to a user's open pages, its `Scope` the group a
    page shows it in, such as a team (pages read it as `teamId`);
    `Listening` and `AnyListening` say whether anyone would hear it.
    `LiveTask` is the change of a task an `Events` event stands for, as the
    owner's pages are told of it: an add-on that tells other users' pages
    reads it there, after its own queue of events. The Teams add-on tells
    teammates' pages this way.
- `License` and `LicenseURL` name the add-on's license when it is not the
  server's: the admin config page warns of it on the add-on's block.
  `LicenseEmail`, a bare address, and `LicenseSubject` say whom to ask for
  another license, and the warning offers them as a mail link; an add-on
  that names a license must name its email too.
- `Hooks` run inside the transaction of the server's own change (a task's
  status, a task moved to another workspace, a deleted task, workspace or
  Pano doc, an agent's start, …). A hook's error rolls the change back.
  `TaskChanged` follows a change of status only, with the task as that
  change left it; `TaskMoved` follows a task moved by a person or by its fork
  merging into the parent, with the workspace it came from. They are set on
  `AddOn`, not built, and run whether the add-on is on or not: its tables are
  there either way, so its rows follow the server's while it is off. To tell of what a hook changed,
  use `addon.AfterCommit(tx, f)`: `f` runs once the change commits, never if
  it rolls back. With the add-on off, `Build` has not run: `f` has no
  `Host` to tell through then, and should do nothing.
  `PanoDocDeleted` follows a deleted Pano doc, after its row is gone.
  `AccountDeleting` runs as a person deletes their account, with its email
  address: erase the address there from every row that holds it, such as an
  invitation, as it is erased from the account with the same change and no
  later hook can give it.
  `AccountDeleted` follows in the background, once everything core keeps on
  the account is gone, and runs again for a week after and then monthly, for
  what was written meanwhile. Delete every row the add-on has on the account
  there: the person was told that an anonymous record stays. What an
  add-on has to keep, its web add-on says in one sentence, `keptAtDeletion`,
  shown before the deletion is confirmed. One with a gentler way out to offer
  first draws that dialog itself, `deletionDialog`.
  `AccountEmptied` follows `Host.EmptyAccount`, inside its change: delete
  what the add-on keeps that the account owns, and keep who the person is
  and what they belong to. `AccountDeleted` does not run then, so an add-on
  with rows of an account's needs both.
  `WorkspaceMoved` follows `Host.MoveWorkspace`, inside its change, for the
  workspace and then each fork: give the add-on's rows of it to the new
  account, and delete those that join it to something that stays.
  `AccountMoved` follows `Host.MoveAccount`, inside its change: give the
  add-on's rows the account owns to the other one, delete those that join
  them to what other people keep, and leave who the person is and what they
  belong to. `WorkspaceMoved` does not run then, so an add-on with rows on a
  workspace needs both.
  `WorkspaceMerged` follows it for each two workspaces that became one: give
  the add-on's rows of the other one to the one that stays. The server merges
  nothing while an add-on follows a workspace by `WorkspaceIDReset`,
  `WorkspaceMoved`, `WorkspaceArchived`, `WorkspaceDeleting` or
  `WorkspaceDeleted` and has no `WorkspaceMerged`: one that keeps no rows on
  workspaces sets one that does nothing.
  `AccountCreated` follows a sign-up, with the new account.
  `ObjectCreated` follows a new workspace (a fork too), machine, Pano doc,
  skill, event, workflow, hook or hook registration, with its type, id and
  owner, however it was made; `addon.ObjectTypes()` lists the types. What is
  inside one, such as a task, runs none, and neither does a built-in hook,
  which is no one account's. An add-on that was not linked when some were
  made reads those from the server's tables when it starts.
  `AgentStarting` follows the session of an agent about to be started on a
  machine, before the machine is asked. An agent that is restarted, or
  started again after it ended, runs none, since it has its place already,
  and neither does an agent's sign-in; one waiting to start
  again keeps its session with `restart_at` set, so a hook that counts agents
  counts it too.
  A hook holds its change's transaction open, on SQLite with the database's
  one write lock: answer from `tx`, and never wait on something outside. On
  Postgres two changes can run it at once, so a hook that counts locks a row
  first.
  A hook that refuses a change answers an `*addon.Refusal`: its status and
  message are the answer of the server's REST API and of its MCP tools, and
  so what the person or the agent reads. The REST API answers any other error
  as an internal one, without its text.
  Each add-on's hooks run in the order the add-ons registered.
  An add-on others build on gives them a Go API of its own: Teams'
  (agentrq-pro's `teams` package) has the hooks its changes run and reads and
  writes its rows in the caller's transaction, and one that needs it answers
  `addon.ErrDependencyOff` from `Build` while it is off. An id reset an
  add-on missed, on a server that ran without it linked, is in the reset log
  it reads at its next start (`Host.WorkspaceIDResets`).
- A panic in a hook, route or tool the server calls fails that request or run
  alone. Background work the add-on starts itself is out of reach: a panic in
  its own goroutine or timer ends the server, so each one recovers.
- `Parts` may also add:
  - `Accounts`, the server's accounts kept in the add-on's own table: rows to
    read and write, as `addon.Accounts` describes each method. `IDs` lists them
    page by page: an email to every account reaches exactly what it answers.
    Sign-up's rules
    (seats, region, picture, first workspace, events, emails), deletion and
    every hook stay the server's. Root's account is `addon.RootAccountID` on
    every server and is never in the add-on's table: the server answers for it.
    One add-on's alone; two refuse to start.
    To take over the accounts a server has, `Build` opens a transaction, calls
    `Host.LockAccounts` in it first (on Postgres it gives up, with an error,
    when another session keeps the accounts for a minute), reads and writes accounts on that
    transaction alone (another connection would wait for the lock, and the
    start never end), copies `addon.AccountsTable` with every id
    as it is, the deleted accounts too and root's row left out, then drops that
    table. When the table is not there, they are moved already, or there were
    none: the server no longer makes it. The server refuses to start while an
    add-on keeps the accounts and that table is still there. With the add-on
    off, only root has an account. In a cluster, stop the other instances
    before the start that moves them: one still running reads the table that
    is gone, and fails until it restarts. An add-on that can put the accounts
    back writes root's row too, made when `root_accounts` says, or the next
    root sign-in makes root a second time.
  - `Messages`, each message saved on a task: a reply, an edit, or a card
    updated in place, which carries only the card.
  - `WorkspaceTools` and `SupervisorTools`, MCP tools on every workspace's
    server and on the account's supervisor server. Make each action with
    `addon.NewToolAction`; the server counts the call and runs it as the
    agent calling, and an error is the tool's answer. A tool's `Reference`
    is served beside the built-in skill as `references/<name>.md`. A name is
    lower case letters, and no tool's of either server, nor another
    add-on's; a call is counted as `<add-on>.<tool>`.
  - `WorkspaceGet`, a line of the workspace tool's `get`.
    `SupervisorInstructions`, a line of the supervisor's instructions.
  - `Triggers`, a target an event trigger may name in place of a workspace,
    as `targetKind` (the target's `Kind`, lower case letters, one add-on's
    alone) and `targetId`. `Check` refuses a trigger before it is saved,
    `Fire` makes the work when its event fires, and `Made` lists what it
    made under `Key` in the event's task listing (`made`). An add-on deletes
    the triggers into a target it deletes, from `addon.TriggersTable`.
  - `Authn`, how people sign in: see [Signing people in](#signing-people-in).
  - `ReservedSeats`, the addresses holding one of the license's seats with no
    account yet, such as an open invitation's, so a stranger's sign-up does
    not take it. Sign-up counts each address once, across add-ons, and none
    with an account or signing up. While the admin takes no new accounts only
    these addresses can sign up: reserve none that `Seats` had no room for.
  - `ConsentLabels`, the names the OAuth consent page writes beside an
    account's workspaces (`Labels`, by workspace id), the word shown for one
    that could mislead (`Unnamed`), and what they name for its search
    (`Find`: "team" reads "Find a workspace or team").
  - `WorkspaceTexts`, missions and self-learning notes a workspace's agent
    may read in place of the workspace's own, such as its team workspace's,
    each named by where it comes from. The workspace page shows them all;
    the agent reads the last one in use of each.
  - `PanoAccess`, the owner of a Pano doc an account may read without
    owning it, such as one shared with its team, or `ErrNotFound`. Both MCP
    servers' pano tools then read it as that owner, without its comments,
    tasks, the workspaces that wrote it, or its file links.
  - `WorkspaceMemory`, other workspaces' memory a workspace's agent reads
    beside its own, as a team workspace's members do: its `Peers`, an `Index`
    that memory.md loads as, `Readable` for `<workspaceId>/<name>`, the
    refusals, and what the memory tool's help adds. Git Sync pushes each
    peer's memory too. One add-on's alone: the first registered that gives one.
  - `WorkspaceSkills`, skills a workspace's agent reaches besides the
    account's, each in a group, as a team workspace's skills are its members'.
    The skills tool's search lists them with the account's skills, and an
    account skill of the same name wins. Load, save and delete go to the
    add-on, and so does a new skill when its `Home` says so, from the
    `SaveFields` it adds to `skills save`. Its `Texts` are what the tool says
    of a skill in a group. One add-on's alone: the first registered that
    gives some.
  - `GitSync`, the add-on's part in Git Sync. `Workspaces` are the synced
    workspaces an account's change reaches besides its own; `Skills` are
    skills a workspace's push writes besides its owner's, each under
    `.agentrq/skills/<Folder>/<Name>`, read only when its `ID`, `UpdatedAt`,
    `FileCount` or `TotalBytes` changed (without `Files`, from the server's
    skill store). `Targets`, `Snapshot`, `Record` and `Pushed` are syncs of
    its own, such as a team workspace's, which `Failed` and `HasFailed` let
    a start or a cluster join push again. A push's claim lists what the
    add-on gave under its name; while the add-on is off, a workspace's push
    keeps what it gave last, files and all. Every add-on's that gives one
    counts.
  - `DataFiles`, the add-on's own kinds of files that a person exports and
    imports; see [A file of your own](#a-file-of-your-own-export-and-import)
  - `AccountData`, the add-on's section of an account's data export, and how
    an import brings it back: see
    [An account's data](#an-accounts-data-export-and-import). Every add-on's
    that gives one counts.
- A route that takes a workspace id checks it first:
  `h.CanOpenWorkspace(ctx, h.AccountID(c), id)` makes the server's own check
  (the account owns it; a fork is its forker's own workspace), and a route
  answers its error as not found.
- A request names two ids: `h.PersonID(c)`, who is signed in, and
  `h.AccountID(c)`, the account whose things they work on. One person may have
  several accounts. Read and write by
  `AccountID`, except what is the person's own and who did something.
- A route runs as the server's own do:
  - `h.Request(c)` is the context to work in: the request's deadline, the
    signed-in caller (so `Caller` reads it) and its audit client. Cancel it
    when the route returns.
  - `h.Audit(c, action)` starts the server's audit line of what the person
    did, with the request's address, user agent and user;
    `h.AuditRefused(c, action, reason)` the line of what they were refused,
    with a fixed reason code, nil (which takes fields and writes nothing)
    past the client's limit of refusal lines. Actions are `audit.Action`s.
  - `h.SendFile(c, file)` answers a file as a task's attachment is answered:
    a type a page could run is downloaded, and what is shown inline is
    sandboxed.

### Requests from outside

A route that takes a request from outside, with no one signed in, goes in
`Parts.PublicRoutes`, on a router at `/api/v1/public/addons/<name>`:

```go
PublicRoutes: func(r fiber.Router) { // under /api/v1/public/addons/notes
	r.Post("/events", func(c fiber.Ctx) error {
		body := c.BodyRaw()
		if !signed(c.Get("X-Signature"), body) {
			return c.SendStatus(fiber.StatusUnauthorized)
		}
		return take(h, c, body)
	})
},
```

- **Anybody can call it.** Check the sender's proof, such as a signature over
  `c.BodyRaw()`, before the route does anything, and expect a request twice.
- Nothing of a session reaches it: cookies are removed, `h.PersonID(c)` and
  `h.AccountID(c)` are empty, and no scope or name is asked of the route. An `Authorization` that holds
  `Bearer …`, or a value with no scheme, alone or in a list, is removed,
  whatever it says: a sender proves itself in a header of its own, or under
  another scheme.
- Its answer starts no session: any `Set-Cookie` is removed.
- A body over 1 MiB is refused with 413, and one with a `Content-Encoding`
  with 415. A sender has 30 s to send the body (408). The server's rate limits
  count the request as any other, and a server with a locked license refuses it.
- A panic is answered with 500, and only its type is logged, as its text may
  quote the request. Go's own errors, such as an index out of range, are kept.
  An error the route returns is answered and logged as written: keep the
  request out of it.
- `h.Audit(c, action)` names an outside service, and no user, and so does an
  audit line written from `c.Context()`.
- With the add-on off, its paths are not found (404).
- In cluster mode any instance may answer, whichever account the request is
  about: keep nothing in memory that only one instance would know, and make a
  task with `CreateTask`, not `PostTask`, which offers it to the agent from the
  instance it runs on. A signed-in route under `/public` stops the start.
- Describe it in the add-on's `openapi.yaml` with `security: []`.

### The config page

The admin config page draws an add-on's block as a form from the stored JSON.
The web app part's `adminConfig` says the rest, each entry by its setting path
(`notes.feeds`, and `notes.feeds.host` for a field of each entry):

```js
adminConfig: {
  titles: { notes: 'Meeting notes' }, // the block's name, else its key's words
  order: { notes: ['feeds', 'maxNotes'] }, // its settings in this order, any other after them; else by name
  help: { 'notes.feeds': 'The feeds notes are read from.', 'notes.feeds.host': 'Its host name.' },
  lists: {
    'notes.feeds': {
      noun: 'feed', // "Add feed", "New feed"
      label: 'Note feeds', // the heading, else the key's words
      title: 'name', // the field that names an entry, 'name' unless said
      secrets: ['clientSecret'],
      // A new entry: every setting of one, in the order shown, a stored one's too.
      fields: { id: '', name: '', host: '', clientSecret: '', tags: ['inbox'], iconUrl: '' },
    },
  },
  callbacks: {
    // At the top of each entry of a list, or of a group.
    'notes.feeds': [{ path: '/api/v1/notes/feeds/{id}/events', hint: 'Set this as the webhook URL at the feed.' }],
  },
}
```

- A list `lists` does not name is one field, comma separated. A field is a
  text, a number for a number, a switch for a boolean, and a list of texts
  comma separated; `iconUrl` also takes an upload.
- **A secret is one by its name**: the server masks a setting whose name
  contains `secret`, `password`, `token`, `privateKey`, `apiKey` or
  `licenseKey`, or is `key` (but not one ending in `Url`), and `secrets` does
  not change that. Name the field so, and list it in `secrets`; the browser
  console says when a listed name is not.
- **The server keeps an entry's secret by its `id`**, so a list with a secret
  has an `id` field. Sent back masked, the secret stays, wherever the entry now
  is. Under another id the page shows it unset, to be typed again. Entries
  saved through the API are paired the same way: send a mask only for the entry
  whose secret it is.
- A callback's `path` is a path of this server's web app, a `{field}` in it
  filled from the entry or the group; the copy button waits until it is. A
  secret is never filled in, so name none. With
  `signIn: true`, for one a sign-in finishes at, it is shown at every address
  the server signs people in at, as `Callback URL`; else once, under `label`
  (`Callback URL` unless said).

### A page among the admin's

An add-on may have a page of its own in the admin pages, beside Hooks, Config
and Admins, for what a config block cannot hold, such as a table of rows. The
server part gives the routes, the web app part the page:

```go
AdminRoutes: func(r fiber.Router) { // under /admin/v1/addons/notes
	r.Get("/templates", listTemplates(h))
	r.Put("/templates/:id", saveTemplate(h))
},
```

```js
adminPage: { // at /admin/notes, the add-on's name
  label: 'Notes', // in the menu, after the server's own
  icon: 'M4 6h16M4 12h16M4 18h16', // the path of a 24 px outline drawing
  component: () => import('./NotesAdminView.vue'),
}
```

- Only a signed-in admin reaches the routes, the superadmin or another. A
  person signed in to the app, root too, is answered 401.
- **An admin is no account.** `h.PersonID(c)` is the admin's id there, for a
  record of who changed what: never read or write an account's rows by it.
  `h.AccountID(c)` is empty.
  `h.Request`, `h.Audit` and `h.AuditRefused` work as on any route, and name
  the admin.
- The page draws itself in `components/AdminLayout.vue`, as the server's own
  do. Its calls are relative ones; at a 401 it goes to `/admin/login`.
- It is in the web app only, and only while the add-on is on: while it is off
  it is not in the menu, its address goes to the first admin page, and its
  routes are not there.

### Signing people in

The server itself signs in root alone, and without a running add-on of this
kind a session that is not root's is refused everywhere. An add-on with
`Parts.Authn` signs everyone else in, through routes of its own. One add-on may
do this, and says so with `AddOn.SignsIn`, so an admin cannot turn on a second.
The server keeps no account but root's, so their accounts need an add-on with
`Parts.Accounts`, this one or another: without it nobody else gets one.

```go
Authn: &addon.Authn{
	Routes: func(r fiber.Router) { // public, under /api/v1/auth
		r.Get("/google/login", login)
		r.Get("/google/callback", callback)
	},
	Authenticate: func(ctx context.Context, token string) (addon.Identity, error) {
		who, err := h.SignIn.Authenticate(ctx, token)
		if err != nil {
			return addon.Identity{}, err
		}
		who.OrganizationID, err = organizationOf(ctx, who.UserID)
		return who, err
	},
	LoginPage: func(ctx context.Context) addon.LoginPage {
		return addon.LoginPage{Google: true}
	},
},
```

`Host.SignIn` is what the server keeps of a sign-in: the session's cookies and
signing key, the state that binds a sign-in to the browser that began it, and
the check of where a person goes next. A provider's callback uses it like this:

```go
func callback(c fiber.Ctx) error {
	started, err := h.SignIn.Finish(c, "google") // login called Begin(c, "google")
	if err != nil {
		return h.SignIn.Refuse(c, addon.SignInRefusal{Method: "google", Reason: "state_expired", Code: "signInExpired"})
	}
	person, err := exchange(c.Query("code"), h.SignIn.CallbackURL(c, "/google/callback"))
	// ... refuse an address the provider did not verify
	user, err := h.SignIn.Account(c.Context(), addon.Person{Email: person.Email, SignUpRegion: started.SignUpRegion})
	// ... refuse ErrLicenseUserLimit, ErrSignUpsOff, ErrNoAccountInRegion and ErrRootAccount
	if err := h.SignIn.Start(c, addon.NewSession{User: user, Method: "google"}); err != nil {
		return err
	}
	return c.Redirect().Status(fiber.StatusFound).To(started.RedirectURL)
}
```

- `Authenticate` is asked about every session, wherever one is read, once the
  server has checked its token. It may refuse the session or supply
  the selected account's `OrganizationID` and `OrganizationName`. Read the
  selection from `h.SignIn.Authenticate`'s `AccountID` (zero for the default). The OAuth
  consent page shows that name and requires it for a second account.
- `addon.ErrNotSignedIn` from `Authenticate` keeps a person out: their session
  is not renewed, and what they have open (event streams, terminals, the
  Chrome extension) closes within a minute, and their workspaces send them no
  push or email notifications. Any other error, and no answer
  within 10 seconds, refuses only that request, with a 503: an add-on whose
  database is down signs nobody out.
- `WorksOn` must confirm that the selected account belongs to the person.
  The server checks each request and rechecks open connections.
- `LoginPage` has 5 seconds: root signs in on the same page.
- MCP and agent tokens are not sessions, and neither is a linked Slack channel,
  so the add-on is not asked about them: an MCP client a person connected, and
  Slack in a workspace of theirs, go on working after the person is kept out,
  until they are disconnected.
- While the add-on is on but does not run, without its license or an add-on it
  needs, only root can sign in, and the login page and the start log say why.
  Everyone else gets a 503, and their session works again once it runs.
  Workspaces still send their owners push notifications, but email only root:
  the others' addresses are with the add-on that keeps them. Turned off, the add-on leaves only root
  able to sign in, and notified.
- `/auth/config`, `/auth/root/login`, `/auth/refresh`, `/auth/user` and
  `/auth/logout` stay the server's. So does root: it signs in with its token
  while `auth.rootLoginEnabled` is on, and always while no add-on is signing
  people in. Its session is never asked about.
- `h.SignIn.End(c)` signs a person out from a route of the add-on's. It does so
  for any request, another site's too, so check first that the person asked.

#### Letting other apps in

`Authn.Apps` lets other apps use the REST API as a person, with OAuth, to do
only what that person ticks, in only the workspaces they choose. The server has
the protocol and the consent page; the add-on keeps what was allowed, and makes
and checks the codes and tokens. `backend/addon/apps.go` says what each
function answers.

- **It needs an add-on with `Parts.Authz` too**, which holds an app to what it
  was allowed: `AuthzRequest.App` has its scopes and workspaces. Without one no
  app gets in. That check must refuse every route an app was not allowed by
  name, and a route that names no object unless what it answers is safe to show:
  the server narrows `GET /workspaces` to the app's workspaces and their forks,
  and no other list.
- **An app is asked about on every route**, `auth_user:read` too. Root lets none
  in.
- An access token is an `addon.NewAppToken` and is sent as
  `Authorization: Bearer`. It names the account, by which a proxy in front of
  several instances sends the request to the one that holds it. Any other such header is not read. A cookie sent
  beside one does not count.
- **Each `Allow` is a connection of its own**: one client can be on several
  devices or sites of a person's, so a new one does not end another.
- An app registers itself at `/api/v1/oauth2/register` and must use PKCE. Its
  metadata is at `/.well-known/oauth-protected-resource/api/v1` and
  `/.well-known/oauth-authorization-server/api/v1`.
- `Authenticate` runs on every request of an app, so access that ended is over
  at the next one. The person is then asked about as for a session: an app is
  out with them.
- The live event streams take a session only, no app's token.
- Turning on a task's "allow all commands" is asked about as
  `task_allow_all:update`, in a new task or a schedule too, and moving a task
  as `task:move` in both workspaces. Answering an agent with "always allow" is
  asked about as `workspace:update`, since the workspace keeps that rule.
- An app cannot link a task to another task, an event, a workflow or a doc, as
  those may be outside its workspaces.

The web app side is an object, `{ name, ...slots }`, `name` the server
add-on's. Its slots are listed in `frontend/src/addons.js`: a workspace
settings tab (`workspaceSettingsTabs`, each `{ id, label, icon, component }`,
the component given `workspaceId` and `isFork`, and its address in `?tab=`
`addon-<name>-<id>`, or `id` itself with `keepId`), an account settings tab
(`accountSettingsTabs`, each `{ id, label, icon, component, after? }`, drawn
after the built-in tab `after` names, or else after every one of them but the
Danger Zone, and `addon-<name>-<id>` in `?tab=`), pages, parts of the app's
shell, page modes, its REST calls and the WebMCP tools that mirror them, and
more. The app shows an add-on only when the server has it on: while it is
off, a page of it shows what an unknown path does, and none of its parts are
drawn.

`signIn`, `{ offered, component }`, is its place on the login and sign-up
pages, after the login page's own buttons; the root token form and the admins'
page stay the server's. Nobody is signed in there, so the app cannot tell
which add-ons are on: `offered(config)` says whether the add-on has a way in,
from the server's public answer to `GET /api/v1/auth/config`. An add-on can't
add to that answer yet, nor serve a route to someone signed out, so for now a
button can only follow what the server says of itself. `component` is
given that `config`, `redirect` (where to go after, already checked, or null),
`region` (the id of the region signed up in, if any) and `signUp`.

`signUpNote` is a component drawn under those buttons and the terms, where
going on may create an account: a quiet line about what signing up means. It is
no way to sign in. It is drawn whether the add-on is on or off, so it asks a
route of the add-on's `PublicRoutes`, and draws nothing unless that says so.

The signed-in user (`/auth/user`) carries both lists: `addons`, the add-ons
the server has on, and `linkedAddons`, every add-on it has, on or off. The
web bundle cannot tell which a server has (the desktop app bundles every
add-on and connects to any server), so the app asks `linkedAddons`. Core reads
it in one place, `frontend/src/proEntries.js`, the one place it names two
add-ons: on a server that lacks `teams`, it draws the Me | Team switch itself,
its Team side locked and opening a note on AgentRQ Pro; on one that lacks
`projects`, a Projects row in the sidebar, tagged Pro, opening another. Neither
adds a page.
A server that has the add-on draws neither: on, the add-on's own UI takes the
place; off, nothing shows, as for any feature turned off. An older server,
which sends no `linkedAddons`, gets neither.

An add-on may keep a registry of its own that other add-ons fill, under a key
of its name in theirs. Teams does: another add-on's part of a team, its team
pages, sidebar sections, settings parts and WebMCP additions, goes in its
`teams` key, described in agentrq-pro's `teams/frontend/README.md`.

### Deciding what a person may do

An add-on with `Parts.Authz` answers whether a signed-in person may do what
they ask. One add-on may, and says so with `AddOn.Authorizes`. Without one,
every answer is yes.

```go
Authz: &addon.Authz{
	Check: func(ctx context.Context, r addon.AuthzRequest) (bool, error) {
		return allowed(ctx, r.UserID, r.OrganizationID, r.Scope, r.ObjectType, r.ObjectID)
	},
},
```

The check only ever narrows what the server's own queries allow: they still
hold each person to what is theirs, so a yes opens nothing they refuse.

- **The scope** is the route's name, such as `workspace:read` or
  `task:create`. The server's are listed in
  `backend/internal/handler/api/scope_test.go`.
- **The object** is the one the route's path names: the parameter after
  `/workspaces`, `/machines`, `/pano`, `/skills`, `/events`, `/workflows`,
  `/hooks` or `/hooks/registrations`. A task, a message and a file are asked as
  their workspace, and a session as its workspace, then its machine. A path that
  names none, such as a list or a team's route, is asked once, about no object:
  a list, and the account's event stream, still hold what belongs to an object
  the check refuses.
- **A no about an object** is answered exactly as an object that does not
  exist: a 404 with the same body, so nobody learns which ids are taken. The
  audit log has the no. A no that names no object is a 403. No answer within 10
  seconds, or an error, is a 503, for an object that is there or not.
- **The check is also asked about ids nobody has**, and about somebody else's.
  Whatever it answers, the person gets that 404; a skill or a session that is
  not there is asked about as id 0. An add-on's own route under a prefix above
  answers for itself: a 404 with `{"error":{"message":"not found","code":404}}`
  for one that is not there.
- **Root is never asked about**, nor is reading who is signed in or signing out.
- **Beside the REST API**, the check is asked about the event streams
  (`stream:read`, `workspace_stream:read`), a terminal
  (`session_terminal:attach`), a website shared into a workspace from the
  Chrome extension (`workspace_site:share`), and allowing an app into a
  workspace (`workspace_token:read`) or the account (`supervisor_token:create`).
  An open stream or terminal is asked about again, with the organization the
  person is in by then, and closes within a minute of a no; a share is removed
  the same way. An error leaves them as they are.
- MCP and agent tokens, machine enrolment, public webhooks, the public links of
  files and the admins' pages are not asked about.
- Push messages and emails about a workspace are not asked about: a person it
  is refused to still gets them.
- While the add-on is on but does not run, without its license or an add-on it
  needs, nothing is asked: everyone can do what they could without it.
- **An add-on names each of its signed-in routes by its scope**, with Fiber's
  `Name`, as in `r.Get("/notes", list).Name("note:list")`, whether or not any
  add-on decides. The server does not start with one unnamed, with a mounted
  `*fiber.App`, or with one that names a route of the server's again. A route
  under a prefix above is asked about that object, so its parameter must be a
  whole segment. Middleware added with `Use` that answers a request itself is
  not asked about.
- A route whose request names several objects asks about the rest itself, with
  `h.Authorize(ctx, addon.AuthzRequest{...})`.

#### Not asked yet

These routes name an object outside the path the check reads. The check is
asked about the path's object, if any, and not about these; the server's own
queries hold them to their owner. That is enough while everyone is alone in
their organization, and stops being enough once organizations have several
people.

| Route | Its request also names |
| --- | --- |
| `POST /telemetry` | a workspace |
| `GET /push/subscription` | a workspace |
| `POST /push/subscribe` | a workspace |
| `DELETE /push/subscription` | a workspace |
| `POST /workspaces/:id/merge` | the workspace it forked from |
| `GET /workspaces/:id/skills/:name` | a skill |
| `PATCH /workspaces/:id/skills/:name` | a skill |
| `GET /workspaces/:id/skills/:name/files/*` | a skill |
| `POST /workspaces/:id/agent` | a machine |
| `GET /workspaces/:id/acp-models` | a machine |
| `POST /workspaces/:id/agent/sign-in` | a machine |
| `POST /workspaces/:id/tasks` | an event, a workflow, a Pano doc |
| `PATCH /workspaces/:id/tasks/:taskID/workspace` | the workspace the task moves to |
| `POST /pano` | the tasks it links to |
| `PUT /pano/:id` | the tasks it links to |
| `POST /skills/import` | workspaces |
| `POST /events/:id/triggers` | a workspace or an add-on's target, an event to emit |
| `PATCH /events/:id/triggers/:triggerID` | a workspace or an add-on's target, an event to emit |
| `POST /workflows` | its start event |
| `PATCH /workflows/:id` | its start event |
| `PUT /workflows/:id/text` | events and workspaces |
| `POST /workflows/:id/steps` | events, a workspace |
| `PATCH /workflows/:id/steps/:stepID` | an event to emit, a workspace |
| `POST /data/:kind/import` | what the file is of, which its add-on checks |
| `POST /hooks/registrations` | a hook, events |
| `PATCH /hooks/registrations/:id` | a hook, events |

A fork is asked about as itself; what it reads from the workspace it forked
from (memory, skills, files) is not asked about that workspace. A website
shared into a fork is filed under that workspace, so sharing it, and the later
questions, ask about both.

### An account's data: export and import

A person downloads an account's data as one file, and brings such a file into
another account, on another server too. An add-on's part of it is a **section**,
named after the add-on:

```go
addon.Parts{AccountData: &addon.AccountData{
	Version: 1,
	Export:  data.Export, // the account's section, or nil for none
	Check:   data.Check,  // what Write would do; writes nothing
	Write:   data.Write,  // brings it in, on the import's transaction
}}
```

The file has it as `"sections": {"teams": {"version": 1, "data": {…}}}`. A
file with no `sections`, from an older server, imports as any other.

- **Never put a secret in a section**, sealed or not, nor a token, a hook's
  address or an invitation link. Say in `Skipped` what has to be set up again.
- **An error of `Export` fails the whole export**, so no file looks whole that
  is not.
- **`addon.ExportWithout(ctx)` names the add-ons whose data the server's admin
  lets into no file.** Leave out what of theirs `Export` holds. Core leaves out
  their own section, notes and triggers.
- **Keep a section under 64 MB of JSON.** An import leaves a larger one out and
  brings in the rest; the export tells the person so. Read `Data` once in each
  of `Check` and `Write`, and keep nothing of it after: the server has about
  400 MB for the whole import.
- **Believe nothing in the file.** Anybody can write one. It names no account
  and no person: `AccountID` and `PersonID` come from the session, and an email
  address in the file is text, never a member. Hold what comes in to the rules
  your own routes do, limits and lengths among them.
- **`Workspaces` maps the file's workspace ids to the account's.** One that is
  missing was left out: leave out what needs it, and say so. Two may map to
  one: a fork of the supervisor comes into the supervisor. A task keeps its
  id, and `HasTask` says whether the account has it, now or once the import is
  done. For the ids of an earlier section, `NewID("teams", id)`: sections come
  in the order the add-ons registered, and each names its own in `IDs`.
  A task that another account of the server has stays out, and may come in later
  from the same file: your section is not asked then, so what you keep about
  such a task stays out for good.
- **`Events` maps the file's event ids to the account's**, those the account
  had by that name among them. One that is missing was left out.
- **Triggers into your target come from the server**, in `in.Triggers`. Keep them
  out of your section, and write none. Answer in `Triggers` where each goes, by
  its id: the account's target, with the name the person knows it by. The server
  shows them before the approval, writes them, and says which are left out.
  `Write` has to name the same triggers and target names as `Check`, or the
  import is refused; in `Check` the target's `ID` may be 0. Name your targets in
  `IDs` too, a new one by an id from `NextID`: a target that comes in later than
  its triggers did not have them, and the server then tells the person.
- **`Check` runs twice**: before the person approves, on a transaction that is
  rolled back, and again before the sections are written. What the workspaces
  map to differs between the two. All sections are checked before any is
  written. `tx` has the import's workspaces and docs in it, but at the first
  check not its tasks.
- **`Write` runs on the import's transaction**: write only on `tx`, send
  nothing, and queue what is to happen later with `addon.AfterCommit`. When it
  fails, nothing of the import stays, and it may run again.
- **To refuse the file, answer an `*addon.Refusal`** with `Reasons`, sentences
  for the person. Any other error, or a panic, is the server's failure: the
  import is tried again, and the person is told it is not their file.
- **`Counts` are what the person approves**, such as `Teams: 2`; `Skipped`, a
  sentence for each thing left out; `Unchanged`, how many were there already.
- **An account may import again, from a later file.** `Cutoff` is the export
  time of the last file whose section of this name came in: leave out what is
  no newer, or it comes in twice.
- **Raise `Version` when a field changes meaning or goes.** An import hands
  over older versions, so keep reading them, and leaves out a newer one. A
  section no add-on here has is left out too, and the person is told; neither
  is an error.

### A file of your own: export and import

What belongs to no single account, such as a team, gets a file of its own: an
`addon.DataFile`. The server writes, sends, takes, checks and keeps the file,
counts it and runs its import in the background, as it does an account's; the
add-on says who may, and reads and writes its rows.

```go
addon.Parts{DataFiles: []addon.DataFile{{
	Kind: "team", Version: 1,
	Name: "a team's export", Where: "in the settings of a team",
	PerDay:    10,
	MayExport: files.MayExport, Export: files.Export, Exported: files.Exported,
	MayImport: files.MayImport, Check: files.Check, Write: files.Write,
}}}
```

The file is `{"kind":"team","version":1,"exportedAt":"…","data":{…}}`, gzipped,
and its routes are:

- `GET /api/v1/data/{kind}/export?of={id}`: the file, with notes for the person
  in `X-Agentrq-Export-Notes`, a JSON list of `{text, link, linkText}`.
- `POST /api/v1/data/{kind}/import?of={id}`: as `POST /api/v1/account/import`,
  checked, then queued with `confirm=true` and the `approval` the check answered.
- `GET /api/v1/data/{kind}/import?of={id}`: the newest import.

`of` is the id of the thing. An import that makes a new one leaves it out.

- **Write in portions.** `Export` gets a writer: read a page of rows, `Add` them
  to their list, and keep nothing. One list ends when the next name begins, so
  write each at one go. An error fails the export, and nobody gets half a file.
- **Leave out what `addon.ExportWithout(ctx)` names**, and say so in a note: a
  team's file has no projects when the admin has switched their exports off.
- **The rules of a section hold here too**: no secret in the file, believe
  nothing in it, `data` under 64 MB, and what is said of `Check`, `Write`,
  refusals and versions above.
- **`MayExport` and `MayImport` are the only check of the person's right.** They
  run before the file is read or counted, and `MayImport` again before it is
  written. Answer `addon.ErrNotFound` for what the person is not to know of.
- **The person approves everything `Check` answers**: counts, what is left out,
  the lists in `Shown`, such as who comes in, and `Texts`, which agents may read.
  The import is refused when any of it differs by the time it is written, so
  answer the same for the same rows, in the same order.
- **The server keeps no export time of the last file.** Whether a file came in
  already is `Check`'s to tell.
- **Files go into the store before the transaction**: `Store` puts them there
  and its answer is `Stored` of `Write`; `Drop` deletes them when this run did
  not write them.
- **`Exported`, `Imported` and `SHA256`** are for the add-on's audit lines. Log
  `Imported`'s `Reason`, not its `Err`, which may have text of the file. The
  server's own lines are `account.data_file.export.start` and
  `account.data_file.export`, `account.data_file.import.approve` and
  `account.data_file.import`, and `account.import.file.store` and `.delete` for
  the upload.

### Who gets news

An admin's email about what is new goes only to who turned it on in their
settings. An add-on that writes to the same people has them choose once for
both, with `Parts.News`. One add-on may.

- `Everybody` turns the default around: news goes to everybody who has not said
  no, and the settings say so. Whoever turned it off before, there or with the
  link of a news email, stays out: the server keeps that apart from never
  having chosen.
- `Sender` ends each news email, such as a company and its postal address.
  `Everybody` needs it.
- `Lacks` says why no news may be started yet, such as which setting is missing.
  The admin reads it where they write the email; one that is under way goes on.
- `Refused` are those of up to 500 people who said no to the add-on. It is asked
  as the emails are counted, listed and sent, and decides beside the setting,
  also with `Everybody` off.
- `Chose` hears a choice made in the settings or with the link of a news email,
  before it is saved.

An add-on that writes to people whose account is closed adds
`account_settings:update` to `ClosedAccounts.Open`. With `Everybody` they see the
switch too, and without that route they could not use it.

Call `Host.RefuseNews` when somebody says no to the add-on itself, so that it
holds while the add-on is off too, and read `Host.NewsRefused` before the add-on
writes to anybody.

### Closing an account

An add-on with `Parts.ClosedAccounts` says which accounts are closed. One
add-on may.

```go
ClosedAccounts: &addon.ClosedAccounts{
	List:    closedAccountIDs,                       // the accounts closed now
	Pages:   []string{"/billing"},                   // what such a person can use
	Message: "This account is closed. Open Billing.", // what every refusal says
	Welcome: "Your account opens once you finish setting it up.", // in the welcome email
	Open:    []string{"billing:read"},               // the routes those pages call
},
```

A closed account's person can sign in and out, read their account settings, use
the pages `Pages` names, export their data and delete their account. Admins and
root are never closed.

- **REST**: every other signed-in route, a new one included, answers 403 with
  `{"error":{"code":403,"message":…,"page":…,"reason":"account_closed"}}` and
  the header `X-AgentRQ-Account-State: closed`. `/auth/user` adds
  `"closed":{"message":…,"pages":[…]}`, and the web app goes to the first page.
- **Agents and apps**: a tool call answers the message as a tool error, and so
  does any other request but the few an MCP client needs to stay connected. No
  app can be allowed in. A permission an agent is waiting for is neither given
  nor refused: the time it may wait starts anew once the account is open.
- **What runs by itself stops**: the live events, the terminal, the Chrome
  extension, schedules, events, workflows, hooks and Slack. All of it starts
  again once the account is open. A one-time schedule that fell due meanwhile
  runs if that was less than a day before. A repeating one makes one run in all
  for those it missed, unless its next run is an hour away or less. A push of
  Git Sync waits, and is made then. What a
  Slack channel would have been told meanwhile is posted then, a message a
  second and at most the first 500, unless the server restarted in between.
  That an agent has a question in its terminal is not kept: it is of its
  moment.

The server holds the list in memory and reads it every 30 seconds, giving
`List` 2 seconds. One call of `List` runs at a time, so it has to return when
its context ends: until it does, no other is made. Call `Host.ClosedAccountsChanged` after opening an account:
every instance then reads the list within seconds. While `List` fails or does
not answer, the last list holds for 5 minutes, and then nobody is closed: an
account is never closed by a failure. A list holds from when it was asked for.

Where new accounts are closed until their owner has done something, give
`Welcome`: one paragraph of plain text that the welcome email says in place of
"Your account is ready". The email then leaves out its "create a task" line
too. Root's email keeps both.

`Pages` are paths of the web app, without a query. A route `Open` names is open
to closed accounts, so name only what the pages need.

## Testing one

These are for an add-on's tests:

- `backend/addon/addontest` makes the server's own tables in a test database,
  for a test of the add-on's queries. The test makes the add-on's, and those
  of an add-on it reads. `addontest.CheckAccounts` fails a test where a
  `Parts.Accounts` is not what `addon.Accounts` says, and
  `addontest.AccountsAddOn` is an add-on that keeps the accounts. Without one
  there is only root, so turn it on in a `servertest` server that makes any
  other account.
- `backend/addon/servertest` starts the whole server in the test, with the
  add-ons it names on, for a test of what the server answers:

  ```go
  s := servertest.Start(t, servertest.Options{AddOns: []addon.AddOn{notes.AddOn}})
  s.AddUser(alice, "Alice")
  s.AddWorkspace(api, alice, "api")

  status, body := s.Call(alice, "GET", "/notes", "")      // a signed-in person
  status, body = s.CallAdmin("GET", "/addons/notes/templates", "") // the superadmin
  text, refused := s.Agent(alice, api).Tool("skills", "save", payload) // an agent
  h := s.Host("notes")                                    // what core gave the add-on
  s.GitHub.Commit("acme/skills", "main", files)           // a GitHub in memory
  ```

  `Options.Config` sets config blocks, and `Options.Postgres` runs the server
  on a new database of the Postgres `AGENTRQ_TEST_POSTGRES_DSN` names,
  skipping the test when it names none. `FailDB` makes a statement fail, by
  its table, its kind or its SQL, and `Log` is what the server logged. A call
  to any other host fails the test. Such tests cannot run in parallel.

  An add-on that signs people in is tested with a pretend provider, given in
  `Options.Hosts`, and `Browser`, an `http.Client` that keeps cookies and
  follows redirects between the provider and the server:

  ```go
  s := servertest.Start(t, servertest.Options{
  	AddOns: []addon.AddOn{sso.AddOn},
  	Hosts:  map[string]http.Handler{"id.example.com": provider},
  })
  b := s.Browser()
  b.Get(servertest.Origin + "/api/v1/auth/google/login")
  res, err := b.Get(servertest.Origin + "/api/v1/auth/user") // signed in
  ```

- `backend/addon/apitest` holds what the server answers to an OpenAPI
  document. An add-on describes its routes in an `openapi.yaml` of its own, a
  fragment of `backend/openapi.yaml`: of the same OpenAPI version, adding
  paths, tags and components and refusing any the server's document has; its
  `$ref`s to `#/components/...` name either document's:

  ```go
  c := apitest.New(t, s, func(r *http.Request) { s.SignIn(r, alice) }, "agentrq/backend/openapi.yaml", "openapi.yaml")
  c.Expect(http.StatusOK, "GET", "/notes", nil)
  ```

- `frontend/test` has helpers for the web app's side: `addOnFixture.js`, an
  add-on that fills every slot; `buttonRow.js` and `formRules.js`, the look
  every form shares; and `webmcpRules.js`, what every WebMCP tool keeps.
- `qa/playwright.config.js` is the browser rig: a config of the add-on's
  imports it and names its own specs (see `qa/README.md`).

## Building it in

An add-on lives in a repository of its own. Build AgentRQ with it imported:

1. `backend/cmd/server/addons_external.go`, which git ignores:

   ```go
   package main

   import _ "example.com/agentrq-notes/backend"
   ```

   then `cd backend && go get example.com/agentrq-notes/backend`.

2. `frontend/addons/external.js`, also ignored:

   ```js
   import notes from '@example/agentrq-notes'
   export default [notes]
   ```

   then `npm install @example/agentrq-notes` in `frontend/`. Tailwind scans
   `frontend/addons`, not `node_modules`: a package with its own classes adds
   `@source` for itself to `frontend/src/style.css` in your build.

3. Build as usual. Each add-on's files stay under their own license, which
   the admin config page names on its block; AgentRQ's stay under AgentRQ's.
