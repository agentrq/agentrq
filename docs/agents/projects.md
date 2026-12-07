# Team projects (`controller/project`, `repository/base/project.go`)

A team's projects, their milestones, links and the workspaces working on them. Issues (Part 2) build on these tables.

## Rules

- **A project belongs to a team, and every member may do everything to it.** As in [teams.md](teams.md), a team or project the caller cannot see answers 404, never 403 or 409.
- **Every write names the version it read**: a project's or milestone's `version`, or the team's `teamVersion` when a create sets the issue key. A mismatch answers 409 `{conflict, version}`, the message naming what changed. Membership is read inside the write's own transaction, never only in the controller.
- **The team's issue key is exactly `[A-Z]{3}`, set once through `changeTeam` with an activity row, and never changed.** Sending the key it has again changes nothing, its version included. No project can be created until it is set. It is `varchar(3)`, not `char(3)`: Postgres pads `char` with spaces.
- **Enums are `uint8` in entity and model, `smallint` in SQL, mapped by `switch`, appended and never renumbered.** A stored number is the only record of what a value meant.
- **Each cap is counted under a row lock, taken team first, then project.** Projects and active projects count under the team row (`lockTeam`, which takes the lock without changing the version). Milestones, links and workspaces count under the project row (`lockProject`). A reached cap answers 429 naming it. `maxProjectsPerTeam` 0 turns projects off: every route answers 403 and teams report `projectsEnabled: false`. Every other 0 means no cap.
- **Reopening a project (setting an active status) or setting a lead takes the team lock first.** Otherwise two reopenings could pass the active cap together, or a lead could be set while their removal commits.
- **Linking a Pano doc locks the team and the doc's row; adding a workspace locks the team and the workspace's row.** An unshare, archive or delete running at the same time then either waits or makes the add fail. That is also why `DeletePanoDoc`, `deleteWorkspaceRows` and a team's delete (`deleteTeamProjects`) delete the parts *after* the row an add waits on: a milestone or link holds only its project's row.
- **Linking a Pano doc you own shares it with the team in the same transaction**, through a lock-only share (not `changeTeam`, so the client sends no team version). Someone else's doc must already be shared with the team. Removing the link leaves the doc shared.
- **A URL pointing to one of this server's Pano docs is stored as a doc link.** Every other URL is classified by `service/linkclass`, which mirrors `classifyLink` in `frontend/src/composables/useTaskLinks.js`; both are tested against `linkclass/testdata/classify.json`, so change both together. Only http and https URLs of at most 2048 characters are accepted. `key_hash` (xxhash of the link's key) keeps `/pull/12` and `/pull/12/files` from being two links.
- **Only a workspace's owner puts it on a project or takes it off, and only for one shared with the team with its tasks visible.** A fork stands for its parent.
- **A part goes in the same transaction as what it rests on.** That means team delete; a member leaving or removed (their lead, their workspaces, links to their docs); an unshare, or `SetWorkspaceShare` holding tasks back; workspace delete and archive; Pano doc delete (also the expiry sweep) and unshare. A new path that ends one of these must clear the parts too. `TestProjectPartsGoWithWhatTheyRestOn` lists them.
- **Events go on the account stream as `team.project.created`, `team.project.deleted` or `team.project.updated`, with payload `{id, action}`.** Every change to a milestone, link or workspace is `updated`. Members are read at each event.
- **A clean-up path sends `team.project.updated` with no `id`, and every open project page of the team reads again.** It sends no project event of its own: the team controller sends `ActionProjectPartsDrop` (never counted by telemetry) after a leave, removal, unshare, tasks held back or doc unshare, and the stream sends a workspace update or delete, or a Pano doc delete, to all of its owner's teams, since the shares that named them may be gone. Without it a teammate's open page keeps showing the removed lead, workspace or link.
- **The repository's tests run on Postgres in CI only when their names match the `-run` filter** in `.github/workflows/backend.yml`. Name a new one `TestProject…` (or `…Issue…`).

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
  "version":2,"counts":{},"createdAt":"…","updatedAt":"…"}],
 "nextCursor":"",
 "caps":{"maxProjects":100,"maxActiveProjects":20,"projectCount":1,"activeProjectCount":1}}
```

`color` is gray, blue, purple, pink, red or sky. `status` is backlog, notstarted, ongoing, blocked, archived, completed or rejected. `priority` is none, urgent, high, medium or low. `counts` is empty until issues exist. `createdByWorkspaceId` is absent when a person created the project.

### Create: `POST /teams/:teamId/projects` → 201

```json
{"name":"Launch","summary":"","description":"# Plan","icon":"🚀","color":"blue","status":"backlog",
 "priority":"high","leadUserId":"…","startDate":"2027-01-04","targetDate":"2027-02-01",
 "issueKey":"ENG","teamVersion":1}
```

`name` is required. `issueKey` and `teamVersion` are needed only when the team has no key yet. Status defaults to backlog, priority to none. Limited to 10 a minute and 1 a second per account (429).

Answers the detail:

```json
{"project":{…},"milestones":[],"links":[],"workspaces":[],
 "caps":{"maxMilestones":50,"maxLinks":100,"maxWorkspaces":50,"maxIssues":2000,"maxLinksPerIssue":500},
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
- `DELETE …/workspaces/:workspaceId` → 204; its owner only.
