# Team projects and issues (`backend/commercial/internal/`: `project`, `issue`, `issuelink`, `projectrepo`)

**Commercial edition only.** Everything here builds with `-tags commercial` and reaches core through the registry in `internal/extension` (`projects.Edition`); core never imports it. The open-source server migrates no project table, answers the routes 404, offers no `project` or `issue` tool, logs one line for a `projects` config block, and treats a task's `issue_id` as a plain column; `internal/app/edition_test.go`, `repository/base/hooks_empty_test.go` and the workspace MCP golden file hold that with an empty registry. Columns on core tables (`tasks.issue_id`, `teams.issue_key`, triggers' `project_id`) and action numbers stay in core.

A team's projects, their milestones, links and the workspaces working on them, and the issues in them.

## Rules

- **A project belongs to a team, and every member may do everything to it.** As in [teams.md](teams.md), a team or project the caller cannot see answers 404, never 403 or 409.
- **Every write names the version it read**: a project's or milestone's `version`, or the team's `teamVersion` when a create sets the issue key. A mismatch answers 409 `{conflict, version}`, the message naming what changed. Membership is read inside the write's own transaction, never only in the controller.
- **The team's issue key is exactly `[A-Z]{3}`, set once through `changeTeam` with an activity row, and never changed.** Sending the key it has again changes nothing, its version included. No project can be created until it is set. It is `varchar(3)`, not `char(3)`: Postgres pads `char` with spaces.
- **Enums are `uint8` in entity and model, `smallint` in SQL, mapped by `switch`, appended and never renumbered.** A stored number is the only record of what a value meant.
- **Each cap is counted under a row lock, taken team first, then project.** Projects and active projects count under the team row (`lockTeam`, which takes the lock without changing the version). Milestones, links and workspaces count under the project row (`lockProject`). A reached cap answers 429 naming it. Every setting is in the `projects` config block (`projectconfig`): `projects.enabled` off makes every route answer 403 and teams report `projectsEnabled: false`; every cap's 0 is no cap, never "off".
- **Reopening a project (setting an active status) or setting a lead takes the team lock first.** Otherwise two reopenings could pass the active cap together, or a lead could be set while their removal commits.
- **Linking a Pano doc locks the team and the doc's row; adding a workspace locks the team and the workspace's row.** An unshare, archive or delete running at the same time then either waits or makes the add fail. That is also why `DeletePanoDoc`, `deleteWorkspaceRows` and a team's delete (`deleteTeamProjects`) delete the parts *after* the row an add waits on: a milestone or link holds only its project's row.
- **Linking a Pano doc you own shares it with the team in the same transaction**, through a lock-only share (not `changeTeam`, so the client sends no team version). Someone else's doc must already be shared with the team. Removing the link leaves the doc shared.
- **A URL pointing to one of this server's Pano docs is stored as a doc link.** Every other URL is classified by `service/linkclass`, which mirrors `classifyLink` in `frontend/src/composables/useTaskLinks.js`; both are tested against `linkclass/testdata/classify.json`, so change both together. Only http and https URLs of at most 2048 characters are accepted. `key_hash` (xxhash of the link's key) keeps `/pull/12` and `/pull/12/files` from being two links.
- **Only a workspace's owner puts it on a project or takes it off, and only for one shared with the team with its tasks visible.** A fork stands for its parent.
- **A part goes in the same transaction as what it rests on.** That means team delete; a member leaving or removed (their lead, their workspaces, links to their docs); an unshare, or `SetWorkspaceShare` holding tasks back; workspace delete and archive; Pano doc delete (also the expiry sweep) and unshare. A new path that ends one of these must clear the parts too. `TestProjectPartsGoWithWhatTheyRestOn` lists them.
- **An event trigger into a project is one of its parts** ([events note](events.md)): project delete, team delete and the owner leaving delete it in the same transaction; archiving keeps it.
- **Events go on the account stream as `team.project.created`, `team.project.deleted` or `team.project.updated`, with payload `{id, action}`.** Every change to a milestone, link or workspace is `updated`. Members are read at each event.
- **A clean-up path sends `team.project.updated` with no `id`, and every open project page of the team reads again.** It sends no project event of its own: the team controller sends `ActionProjectPartsDrop` (never counted by telemetry) after a leave, removal, unshare, tasks held back or doc unshare, and the stream sends a workspace update or delete, or a Pano doc delete, to all of its owner's teams, since the shares that named them may be gone. Without it a teammate's open page keeps showing the removed lead, workspace or link.
- **The repository's tests run on Postgres in CI only when their names match the `-run` filter** in `.github/workflows/backend.yml`, run on `commercial/internal/projectrepo`. Name a new one `TestProject…` (or `…Issue…`).

## Issues

- **An issue is numbered in its team, never its project.** Create locks the project (and a parent issue), counts against `maxIssuesPerProject` (429), then upserts `team_issue_counters` with `RETURNING`. The identifier (`ENG-42`) stays when the issue moves; `number` is unique per team.
- **Lock order is task rows, then the project row, then issue rows in id order, then the team's `team_issue_counters` row**, on every path, leave and team delete included. Anything else deadlocks against the task follower or an issue move. `TestIssueChangesWaitForTheirLocks` and `TestIssueLockOrderUnderConcurrency` hold each lock on Postgres.
- **Work on it takes the team row, the workspace row, the project row and the workspace's row on the project before the issue's**, as adding a project workspace does. Leave, unshare, hidden tasks, archive, project delete and taking the workspace off then wait for it; a task linked from a workspace the team cannot read is the bug. It refuses (409) an issue moved meanwhile.
- **A change worked out from rows read before its lock checks them again under it**: an issue move or delete refuses sub-issues added meanwhile (409), and a project delete unlinks tasks started on its issues while it waited.
- **The issue follows its task inside `recordTaskStateTransition`, in the task's own transaction.** A task with `issue_id` 0 costs no extra statement; `TestIssueTaskWithoutAnIssueCostsNoStatement` counts them. A partial index serves `issue_id`, so a query on it must say `issue_id <> 0` (likewise `parent_id`, `milestone_id`) or the planner scans.
- **One open task per issue, checked under the issue's row lock.** While one is open the status is not set by hand (409). Unlinking the last task keeps status, worker and agent. A cron task is never linked, and `CloneTask` never copies `issue_id`.
- **Work on it creates the task through crud's `CreateTask`**, so every task rule holds, and maps the workspace onto the project in the same transaction.
- **Every clean-up that ends a task, workspace, share or membership clears its issue parts in its own transaction** (task delete and move, workspace delete and archive, unshare and hidden tasks, leave, team delete) and reports them through `base.WithTouchedIssues`. The controller emits one `ActionIssueSync` per issue, which telemetry does not count. A new path that unlinks tasks must do both.
- **Events are `team.issue.created`, `team.issue.deleted` and `team.issue.updated`, `{id, action}`, to every member.** A task's event also sends `team.issue.updated` for its issue.
- **Writes take the issue's id; only reads accept the identifier.** A write names the row and the version it read, as everywhere here; a link someone pastes is a read.

## Issue links

- **A task on an issue copies the links in its messages and its body onto the issue, from the controllers that save them** (`issuelink.Copier`, called with the task row they already hold). A repository message write knows no `issue_id`, and reading it there would cost every task a statement. A task on no issue returns before any statement; `TestATaskOnNoIssueSendsNoStatement` counts them. A new path that saves a message must call `FromMessage` too.
- **The copy runs after the message commits and is best effort.** A failure is logged and never fails the message.
- **A card updated in place copies only the card the update brings, and only from a message of that task**: `SystemGetMessage` reads any task's message, and the update reaching no row still returns nil, so without the check a task's issue gets another task's links.
- **A relative link is resolved against the server's origin** (`msglinks.Resolved`), as the Links panel resolves it, so `[spec](/pano/…)` reaches the issue too.
- **A removed link keeps its row with `removed_at` set, so the next mention does nothing** (`ON CONFLICT DO NOTHING` on `(issue_id, key_hash)`). Adding it back by hand clears `removed_at`. The cap counts removed rows too, under the issue's lock.
- **A Pano doc is copied only while it is shared with the team,** read after the team's lock and the doc's row lock, as a project link reads it. A link to the issue's own page is skipped.
- **Adding or removing a link changes no version**, so it never makes someone's edit conflict. It writes a `linkAdded` or `linkRemoved` history row and sends `team.issue.updated`.
- **A link goes with what it rests on, in the same transaction**: the issue, its project, the team, the doc (deleted or unshared), a leaving member's docs, and a linked task (deleted, alone or with its workspace). `TestIssueLinksGoWithWhatTheyRestOn` lists them.

## Blockers

- **No edge closes a loop, checked under the team's `team_issue_counters` row lock**, taken after both issues' rows. Otherwise two adds on disjoint issue rows that close a loop together (with A→B and C→D in place, B→C and D→A) both pass; `TestIssueBlockersConcurrentOppositeAddsExactlyOneWins` fails without it. The walk is a recursive CTE with `UNION`, so it visits each issue once.
- **A refused loop answers 422 `{"error":{"message","code":"cycle","path":[…]}}`**, the path from the blocker to the issue, shortest first.
- **`maxBlockersPerIssue` (default 50, 0 = none) is counted under the same locks**; 429.
- **An edge goes in the same transaction as either of its issues** (issue, project and team delete), deleted after the issues so an add holding a row commits first. The other issue is reported through `WithTouchedIssues`; no history row is written on it.
- **Adding or removing an edge changes no version.** It writes a history row on both issues and sends `team.issue.updated` for both. The waiting issue's own status never changes by itself.
- **`blockedByOpen` and `openBlockers` on a page of rows are one window query** (`CountOpenBlockers`), never one per row; `TestIssueOpenBlockersOfAPageInOneStatement` counts it, and `TestIssueBlockerQueryPlans` holds its index on Postgres.

## Agent tools (`commercial/internal/projectmcp` for CoreMCP; `workspacetools` for a workspace)

- **Both servers' `project` and `issue` tools call the same controllers as REST**, so every rule, cap and limit holds; there are no deletes. Their payload fields, the payload-to-entity mapping and the shared refusals live in `commercial/internal/teamtools`, embedded by each server's payloads: change a field there and both change. `payloadFields` flattens an embedded struct; never name an embedded type after one of its fields (the type's name shadows it).
- **CoreMCP reaches every project of the person's teams.** `teamId` is required once the account is in two teams; an identifier picks its team by key, and is refused, naming both, when two of the caller's teams share the key. Writes go through `asSupervisor` (supervisor workspace, client's name as the agent, `OriginMCP`); a `workOn` from an agent creates the task `BySupervisor`, so its rows name the workspace.
- **A workspace's agent reaches only the projects the workspace is on** (`project_workspaces`, a fork's parent's row), read again on every call by `WorkspaceProjects`, which also asks `CanReadTasksInTeam` per team: an unshare or hidden tasks hides them at once even if a mapping row is late to go. Anything else is `ErrNotFound`, as for someone outside the team. An issue is found by trying each mapped team, then its project must be mapped. It writes as the owner, with `WithAgentWorkspace` and the calling agent (`withTaskAgent`).
- **A workspace's `project create` puts the workspace on the project in the same transaction** (`CreateProjectWithWorkspace` runs `addProjectWorkspace` after `createProject`), so the share check and the workspaces cap hold and the project is never left out of the agent's reach. It refuses `archived`, moves and `sortOrder`; archiving, links, workspaces, `workOn` and history stay with people and the supervisor.
- **With Projects off (`projects.enabled` false) the workspace server lists no `project` or `issue`**, and neither `workspace get` nor its description mentions projects: the edition's `Build` hands `app.go` a `Workspace` part, which adds both tools through `WorkspaceServer.Extend`, only with Projects on. The workspace golden file is the open-source edition's; `workspacetools` tests the tools' texts.
- **Issue search with no `projectId` is held to the workspace's open projects through `ProjectIDs`**; without it the repository would read every project of the team. A workspace whose projects are in two teams names the project.
- **Blockers are written only by the supervisor** (`addBlocker`, `removeBlocker`). The workspace's `issue` reads `blockedBy`, `blocks`, `blockedByOpen` and `openBlockers` through the same mappers, and filters on `blocked` through `teamtools.IssueFilter`.
- **Search never lists archived projects or their issues.** The repository shows an archived project's issues when the search names it, so both tools refuse that search themselves (`teamtools.Searchable`).

## REST (`/api/v1/teams/:teamId/projects`)

Dates are calendar days (`"2027-01-15"`; `""` for none). Ids are base62. A request field left out is kept, or takes its default on a create. A DELETE takes `?version=`. Every refusal is `{"error":{"message","code"}}`; a 409 version conflict adds `"conflict":true,"version":N`.

### Team

`GET /teams/:teamId` and the team list carry `"issueKey":"ENG"` (`""` until set) and `"projectsEnabled":true`.

`PATCH /teams/:teamId` `{"issueKey":"ENG","version":3}` sets the key, alone or with `"name"`; a malformed key, or another than the team's, is refused before the rename. Answers the team at its new version; 409 if a different key is already set.

### Search: `GET /teams/:teamId/projects?q=&status=&limit=&cursor=`

`status` is `all` (the default: everything but archived), `active` (backlog, notstarted, ongoing, blocked), `archived`, or a comma-separated list. `limit` defaults to 20 and is cut to 50. Rows leave out `description`.

```json
{"projects":[{"id":"…","teamId":"…","name":"Launch","summary":"","icon":"🚀","color":"blue",
  "status":"ongoing","priority":"high","lead":{"userId":"…","name":"Bob","picture":""},
  "startDate":"2027-01-04","targetDate":"2027-02-01","sortOrder":1,
  "createdBy":{"userId":"…","name":"Alice","picture":""},"createdByWorkspaceId":"…",
  "version":2,"counts":{"ongoing":2,"completed":3},"progress":{"completed":3,"total":5,"rejected":0},
  "working":{"people":[{"userId":"…","name":"Bob","picture":""}],"total":1},"createdAt":"…","updatedAt":"…"}],
 "nextCursor":"",
 "caps":{"maxProjects":100,"maxActiveProjects":20,"projectCount":1,"activeProjectCount":1}}
```

`color` is gray, blue, purple, pink, red or sky. `status` is backlog, notstarted, ongoing, blocked, archived, completed or rejected. `priority` is none, urgent, high, medium or low. `counts` is empty until issues exist. `progress` is completed issues of all but the rejected ones, which it counts apart. `working` is up to three members with an open task on one of its issues, the latest active first, and how many there are. `createdByWorkspaceId` is absent when a person created the project.

### Create: `POST /teams/:teamId/projects` → 201

```json
{"name":"Launch","summary":"","description":"# Plan","icon":"🚀","color":"blue","status":"backlog",
 "priority":"high","leadUserId":"…","startDate":"2027-01-04","targetDate":"2027-02-01",
 "issueKey":"ENG","teamVersion":1}
```

`name` is required. `issueKey` and `teamVersion` are needed only when the team has no key yet. Status defaults to backlog, priority to none. Limited to `projects.maxCreatesPerMinute` (10) a minute and 1 a second per account (429); 0 is no limit.

Answers the detail:

```json
{"project":{…},"milestones":[],"links":[],"workspaces":[],
 "caps":{"maxMilestones":50,"maxLinks":100,"maxWorkspaces":50,"maxIssues":2000,"maxLinksPerIssue":500,"maxBlockersPerIssue":50},
 "teamVersion":2}
```

`teamVersion` is present only when the create set the key.

### One project

- `GET /teams/:teamId/projects/:projectId` → the detail above, with `description`.
- `PATCH /teams/:teamId/projects/:projectId` `{"version":2,"status":"completed","leadUserId":""}` → the project at its new version. `leadUserId` or a date sent as `""` is cleared.
- `DELETE /teams/:teamId/projects/:projectId?version=3` → 204, with its milestones, links and workspaces.

### Milestones

- `POST …/:projectId/milestones` `{"name":"Beta","description":"","targetDate":"2027-01-20"}` → 201 `{"id","projectId","name","description","targetDate","sortOrder","version","createdAt","updatedAt"}`.
- `PATCH …/milestones/:milestoneId` `{"version":1,"name":"Beta 1","sortOrder":2.5}` → the milestone.
- `DELETE …/milestones/:milestoneId?version=2` → 204.

### Links

- `POST …/:projectId/links` with exactly one of `{"url":"https://github.com/o/r/pull/12","title":""}` and `{"docId":"…"}` → 201:

  ```json
  {"id":"…","projectId":"…","kind":"pullRequest","provider":"github",
   "url":"https://github.com/o/r/pull/12","title":"r#12",
   "addedBy":{"userId":"…","name":"Bob","picture":""},"byWorkspaceId":"…","createdAt":"…"}
  ```

  `kind` is task, pullRequest, issue, run, pano or external. `provider` is agentrq, github, gitlab or other. A doc link has `docId` and the doc's current title, and no `url`. 409 when the project already has the link.
- `DELETE …/links/:linkId` → 204.

### Workspaces

- `POST …/:projectId/workspaces` `{"workspaceId":"…"}` (one of yours) → 201 `{"projectId","workspaceId","name","teamWorkspaceId","sharedName","owner","createdAt"}`. Adding one already on the project answers it as it is.
- `DELETE …/workspaces/:workspaceId` → 204; its owner only. 409 while a task in it works on one of the project's issues.

## REST (`/api/v1/teams/:teamId/issues`)

Reads take an id or the identifier (`ENG-42`, any case); writes take the id. Limits, refusals and dates are as for projects.

### Search: `GET /teams/:teamId/issues?q=&project=&milestone=&status=&priority=&assignee=&workedBy=&parent=&blocked=&limit=&cursor=`

`q` is words of a title or an identifier; text shaped like one (`fix-2`) finds that issue and titles holding it. `status` and `priority` are comma-separated lists. `assignee` is `me`, `unassigned` or a user id; `workedBy` is `me` or a user id; `parent` is an issue id, or `none` for top-level issues. `blocked` is `true` (blocked by an open issue) or `false` (by none). `blockedByOpen` counts a row's open blockers (backlog, notstarted, ongoing or blocked), and `openBlockers` names the first three by number (`[]` when none). An archived project's issues show only when `project` names it. Rows leave out `description`.

```json
{"issues":[{"id":"…","teamId":"…","number":42,"identifier":"ENG-42","projectId":"…","projectName":"Launch",
  "milestoneId":"…","milestoneName":"Beta","title":"Fix login","status":"ongoing","priority":"high","sortOrder":1,
  "createdBy":{"userId":"…","name":"Alice","picture":""},"taskId":"…","taskStatus":"ongoing",
  "workspace":{"workspaceId":"…","teamWorkspaceId":"…","name":"backend"},
  "assignee":{"userId":"…","name":"Bob","picture":""},"worker":{"userId":"…","name":"Bob","picture":""},
  "agent":"claude","dueDate":"","startedAt":"…","completedAt":null,"subIssues":2,"subIssuesCompleted":1,
  "version":4,"createdAt":"…","updatedAt":"…"}],
 "nextCursor":""}
```

`status` is backlog, notstarted, ongoing, blocked, completed or rejected; `priority` as for projects. `triggerId`, present when an event trigger created the issue, is that event's id; `createdBy` is then the trigger's owner.

### Create: `POST /teams/:teamId/issues` → 201

```json
{"projectId":"…","title":"Fix login","description":"…","status":"backlog","priority":"high",
 "milestoneId":"…","parentId":"…","assigneeUserId":"…","dueDate":"2027-01-15"}
```

`projectId` and `title` are required; the project is not archived. A parent is a top-level issue of the same project. Limited to `projects.maxCreatesPerMinute` (10) a minute and 1 a second per account (429), a budget apart from projects'; 0 is no limit; issues an event creates are not counted.

Answers the detail: `{"issue":{…},"parent":null,"subIssues":[],"tasks":[]}`, each sub-issue row carrying its own `blockedByOpen` and `openBlockers` from the same grouped query a search runs, where a task is `{"taskId","title","status","owner","workspace","agent","createdAt","updatedAt"}`, newest first.

### One issue

- `GET /teams/:teamId/issues/:issueId` → the detail.
- `PATCH /teams/:teamId/issues/:issueId` `{"version":4,"status":"completed","assigneeUserId":""}` → the issue at its new version. `""` clears an id or the due date. A new `projectId` moves its sub-issues too and clears a milestone of the old project; 409 while one of their tasks is in a workspace not on the new project.
- `DELETE /teams/:teamId/issues/:issueId?version=4` → 204; its tasks stop working on it, its sub-issues become top level.
- `DELETE /teams/:teamId/issues/:issueId/tasks/:taskId` → 204.
- `GET /teams/:teamId/issues/:issueId/history?limit=&cursor=` → oldest first:

  ```json
  {"activities":[{"id":"…","issueId":"…","action":"statusChanged","actor":{…},"agent":"claude",
    "from":"backlog","to":"ongoing","createdAt":"…"}],"nextCursor":""}
  ```

  `action` is created, statusChanged, assigneeChanged, taskLinked, taskUnlinked, priorityChanged, projectChanged, milestoneChanged, parentChanged, edited, linkAdded, linkRemoved, blockedByAdded, blockedByRemoved, blocksAdded or blocksRemoved. `fromId`/`toId` are present for a member, project, milestone, parent or the other issue of an edge; `taskId` and `workspace` for a linked or unlinked task, and `taskTitle` only while that task still works on the issue: once unlinked (its share ended or hid its tasks, its owner left) the title is its owner's again.

### Links

The detail's `links` are oldest first, without removed links or expired docs:

```json
{"id":"…","issueId":"…","kind":"pullRequest","provider":"github","url":"https://github.com/o/r/pull/12","title":"r#12",
 "source":"auto","fromTaskId":"…","fromTaskTitle":"Fix login","addedBy":{"userId":"…","name":"Bob","picture":""},
 "byWorkspaceId":"…","agent":"claude","workspace":"Backend","createdAt":"…"}
```

`source` is manual or auto. `fromTaskTitle` is set while that task still works on the issue. A doc link has `docId` and no `url`; a task link has `taskId` too.

- `POST …/:issueId/links` with exactly one of `{"url":"…","title":""}` and `{"docId":"…"}` → 201, the link. 409 when the issue shows it already; 422 for the issue's own page.
- `DELETE …/:issueId/links/:linkId` → 204.
- The history's `linkAdded` and `linkRemoved` carry `linkId`, `linkKind`, `linkTitle` and `linkUrl`.

### Blockers

The detail's `blockedBy` (what it waits on) and `blocks` (what waits on it) are `{"id","identifier","title","status","projectId"}`, open ones first, each group by number.

- `POST …/:issueId/blockers` `{"blockerId":"…"}`, an id or an identifier of the same team → 201, the detail. 409 when it already waits on it; 422 for itself, another team's issue, or a loop (`code: cycle`, `path`); 429 at the cap.
- `DELETE …/:issueId/blockers/:blockerId` → 200, the detail; 404 when there is no such edge.

### Work on it: `POST /teams/:teamId/issues/:issueId/work` → 201

```json
{"workspaceId":"…","assignee":"agent","allowAllCommands":false,"clearContext":false,
 "chosenAgent":"…","chosenModel":"…","chosenEffort":"…"}
```

Answers `{"issue":{…detail},"task":{…team task},"workspace":{…team workspace},"mappedWorkspaceId":"…"}`. The task's title is the issue's; its body is the identifier, a link to the issue and its description. `mappedWorkspaceId` is present when the workspace was put on the project. `openBlockers`, present when there are some, lists the open issues it still waits on; the work starts all the same. 409 while another task is open on the issue, naming it.

