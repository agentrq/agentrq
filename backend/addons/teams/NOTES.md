# Teams: notes for maintainers

> Read before changing teams, invitations, shares, team mode, team skills or
> team memory. What admins and members see is in [README.md](README.md).

Teams is an add-on, registered from `teams.go` and using AgentRQ's public
`backend/addon` package; its web app code is `frontend/addons/teams`
([README](../../../frontend/addons/teams/README.md)). Its tables are
`addon_teams_*`.

## Teams (`team`, `teamrepo`)

- **A team, invitation or member the caller cannot see answers 404, never 403 or 409.** A 403 tells a stranger the id exists; so would a version conflict, which is why `changeTeam` reads the membership before it reports one.
- **Every member is equal: there are no roles.** Who may do what is decided outside AgentRQ, so no check here may grow one back. The last member leaving deletes the team.
- **Every team change starts with `changeTeam`** (`UPDATE teams SET version = version + 1 WHERE id = ? AND version = ?`), the version the client loaded. A mismatch is 409 `{conflict, version}`. The UPDATE also holds the row (Postgres's row lock, SQLite's write lock) until the transaction ends, so the membership and caps read after it see every change committed before. Accept and decline name no version (the invitee never loaded one) and use `bumpTeam`, which locks the same way.
- **Membership a write depends on is read in the repository, after the lock, never only in the controller.** `whileLocked` in `team_rules_test.go` proves each check sees a change committed while it waited.
- **Every change writes its `addon_teams_management_activities` row in the change's own transaction**, so a refused or rolled-back change leaves none. Rows outlive the team on purpose: they are the record an outside permission system audits.
- **Teams' audit actions are its own (`teamentity/audit.go`), named by the server's convention** ([docs/agents/audit.md](../../../docs/agents/audit.md)): `team.create`, `team.rename`, `team.delete`, `team.member.remove`, `team.leave`, `team.invitation.create`/`.revoke`/`.accept`/`.decline`/`.expire`, `team.workspace.update`, `team.workspace.skill.give`/`.import`/`.delete`, `team.workspace.skill.file.save`/`.delete`, `workspace.team_skill.update`, `team.workspace.git_sync.save`/`.delete`; each constant is `Audit` and every word in CamelCase. Sharing a workspace or a doc with a team, leaving a teammate's memory out and copying a teammate's task are a person's own choices: not audited. `teamentity/audit_test.go` holds the names and keeps the old ones and the dropped ones gone; core's `backend/audit` declares no team action.
- **An invitation is accepted only while its inviter is still in the team.** Checked at accept, so a removed inviter's invitations die without being revoked.
- **The daily cap counts every invitation created in the last 24 hours, revoked and declined ones included.** Otherwise revoking would reset it.
- **The per-account cap locks the inviter's `users` row too (`lockUser`, after `changeTeam`).** The team lock alone lets one account's parallel invites to two teams both pass it on Postgres.
- **The team cap (`teams.maxTeamsPerUser`) is checked only when an account creates or joins a team, counted under `lockUser`.** It never removes anyone: an account past a lowered cap keeps its teams.
- **Only the SHA-256 of an invitation token is stored.** The link carries the token in its `#fragment`, so it never reaches a server log. It is shown once, in the answer to the invite, whether or not a mail was sent.
- **Read access goes through `CanReadWorkspaceInTeam`, never through an owner check.** It sees a fork through its parent's share and hides archived workspaces. The existing owner checks must stay as they are.
- **Only a parent workspace is shared; a fork follows its parent's share** and shows under its parent's name.
- **A team workspace is a `addon_teams_workspaces` row, and a share belongs to it by `team_workspace_id`, never by name.** A new share joins the one whose `name_key` (`teamview.WorkspaceKey`, computed in Go: SQLite's `LOWER` folds ASCII only) matches its name, or creates it under the team lock, so a rename later moves nothing. The row outlives its last share, so what it owns survives; it goes with the team.
- **A workspace takes its agent's mission and self-learning note from one team at most** (`oneTeamText`, under a lock on the workspace row). A new share into a second team starts on its own text (`own_*`, stored negated: opt-in by default), and turning it on there is refused. The agent reads them only through `workspaceTexts` in `app`, so MCP clients need no new tool.

## Team mode (`teamview`, `teamapi/routes_team_view.go`)

- **A read of one row passes `CanReadWorkspaceInTeam` on the row's own workspace; a read across the team takes its workspaces from `ListTeamWorkspaces` and nothing else.** Never select by a workspace id the client sent. `TeamWorkspaceInfo` after the check filters nothing on purpose: a second filter would hide a broken check from the mutation tests.
- **After the check, read as the owner through the owner's own crud method** (`GetTask`, `GetMemory`, `GetAttachment`…). That is how a fork, an archive or storage behaves as it does for the owner. The `System*` crud methods check nothing: call them only with ids a check allowed.
- **A teammate sees only the Pano docs shared with the team** (`addon_teams_pano_doc_shares`), never through a task: `GetTask` drops `panoDocs`. A shared doc is read as its owner after `PanoDocOwnerInTeam`, without comments, tasks or writing workspaces, which name the owner's workspaces; its files go on the team's route, like a task's.
- **A team's skills are the ones its team workspaces own; teammates' own skills are never listed to the team** (links and their listing were retired). There is no list across the team: team mode reaches them from a team workspace's task list. See [Team skills](#team-skills).
- **A team has no memory of its own.** In a workspace shared with a team, the workspace MCP's `memory.md` is an index built at each load (`controller/agentworkspace/memory.go`), and `<workspaceId>/<name>` reads a member's memory, read-only, after `CanReadWorkspaceInTeam`. Never store the index: it must follow every share and removal. It loads at `mcp.BuiltMemoryVersion`, offering no version, and a plain `memory.md` save there is refused with the agent's own `<id>/memory.md`: else a version-0 save conflicts and "load it again" shows the index again.
- **Each owner chooses whose memory their own workspace's index lists (`addon_teams_memory_exclusions`, no row = included).** `teamview.MemoryPeers` is the one filter, for the index and for `<workspaceId>/<name>` alike, given to the memory tool and Git Sync as the Teams add-on's parts' `WorkspaceMemory` (`addons/teams/teamparts`); a row never touches the teammate's side. A row outlives an unshare, but leaving, a removal and a team's deletion drop every row between two people who no longer share a team (`dropStaleExclusions`), so a teammate who comes back starts included.
- **A person reads a teammate's memory from their own workspace (`teammateWorkspace`): its `TeamPeers`, then `CanReadWorkspaceInTeam`, then the owner's own `ListMemories`/`GetMemory`.** Not `MemoryPeers`: a row in `addon_teams_memory_exclusions` is what your agent reads, never what you may.
- **A share can hold its tasks or memory back (`hide_*`, stored negated so an old row shares both; a `default:true` would drop a false on INSERT).** Tasks: `CanReadTasksInTeam`, `ListTeamReaders` and the task list; memory: `ListTeamPeerWorkspaces`, which keeps the workspace itself. `CanReadWorkspaceInTeam` ignores them, since the memory read uses it. `hide_skills` is no longer set: only the startup link conversion reads it, so a share change leaves it as it was.
- **A file's link in team mode is the team's route** (`/api/v1/teams/:teamId/tasks/:taskId/attachments/:id`), in every response and event. The public `/storage` link has no session, so a teammate would keep the file after the share ends.
- **Team task events go on the account stream as `team.<type>` with `teamId`.** The plain type would land in the Me pages, which list and cache the account's own tasks. Readers are queried at every event, never cached, so an unshare, a removal or an archive stops them at once. They are the readers of the task's current workspace: an event for a task that has moved since goes to no team.
- **A team workspace's skills write activity only for create, delete, give and opt changes**: each writes a management activity and a `team.skill.*` event; a file save writes neither, or an agent's edits flood both. See [Team skills](#team-skills).
- **The team REST routes are the add-on's (`addons/teams/teamapi`, `teamapi.Routes`), added on the signed-in `/api/v1` router after every core route, as an add-on's `Parts.Routes` are.** Core's handler has no team route: `TestNoCoreRouteTakesATeamRoute` (`internal/app`, which builds the server with Teams) fails when a core route would answer a team route's method and path first. A team error is answered by `teamErrorBody` with the status and body core answered it with when the routes were its own (`teamapi/errors_test.go` pins them); core's error mapping no longer knows team errors.
- **Every change that ends shares goes through `keeping` in `addons/teams/team`** with the copies `teamskill`'s `KeepTeamSkills` planned; a new path that ends a share without it drops the person's team skills. The team's own skills are deleted with the team, blobs purged after the commit.

## Team skills

`teamskill`, and `teamparts/skills.go` for what the skills tool says. Core's
account skills are in [AgentRQ's notes on skills](../../../docs/agents/skills.md).

- **A team skill's file is replaced only on the version its writer read.** `UpsertTeamSkillFile` updates `WHERE version = ?`, so a race is a conflict, not a lost write; without a version it may only create.
- **A team workspace owns skills of its own**, in the Teams add-on's tables (`addon_teams_skills`, `addon_teams_skill_files`) and its own file store (kept like skills: `<storage.dir>/addon-files/teams/` on disk, `addon-teams` on S3; keys `t-<team workspace>/skill-<id>/<blob>`, never served publicly): they belong to no member, so they outlive any of them. Team skills that are still in core's `skills` table (rows with a `team_workspace_id`) are moved into those tables, ids and versions kept, by the migration step `handOverTeamSkills` (`internal/app/team_skill_handover.go`), which lists their files' keys in `team_skill_file_moves`; at start, `moveTeamSkillFiles` copies each from the skill store to the add-on's under the same key, then deletes it from the skill store. A key leaves the list only once moved or when the skill store answers `fs.ErrNotExist` (`addon.Files`' not-found, S3's `NoSuchKey` too); any other read error keeps it for the next start, or a store down for a moment loses the file for good. A deleted team's files are purged from the add-on's store (`PurgeTeamSkillBlobs`); a kept copy's, which are the account's, from the skill store (`PurgeSkillBlobs`). Giving a skill to a team moves it the same way: the account's skill is deleted through `addon.AccountSkills.Delete` in the same transaction. A shared workspace is opted in to all of them while its share's `auto_opt_in_skills` is on; a `TeamSkillChoice` row records an opt-out (or an opt-in that wins a name clash), and an update never clears it. `skillStore` merges them into search with the own skill winning a clash, and opted in means readable *and* writable by the agent. They reach it as the Teams add-on's parts' `WorkspaceSkills` (`addons/teams/teamparts/skills.go`), which also places a new skill (`team`/`teamWorkspace`, added to `skills save` as `SaveFields`) and words every team sentence the tool says; `skillStore` and `controller/mcp/skill.go` name no team.
- **An agent's new skill in a shared workspace goes to the team workspace** unless `team:false`; with two, `teamWorkspace` is required and the refusal lists them. An agent's delete opts its workspace out; the skill goes when no workspace is opted in. Over `teams.maxSkillsPerWorkspace` the agent is told to improve an existing skill, not to make room itself.
- **Losing a team workspace (leaving, removal, unshare, the team deleted) copies what the workspace was opted into to its owner's account**, on in that workspace: their own skill of the name when its files are the same, else a copy, renamed `<name>-<team workspace>` on a clash. The blobs are written before the change and the plan is checked again under the team's lock (`ErrTeamSkillsChanged` → plan again); without that check a file saved meanwhile is lost from the copy.

## Another add-on on Teams (`api.go`, `hooks.go`)

- **Another add-on reads and writes Teams' rows through `api.go` only, in its own transaction**: `Member`, `LockTeam` (the team's row, version unmoved), `SharePanoDoc`, and the queries `Members`, `Teams`, `WorkspaceShares`, `TeamWorkspaces` and `PanoDocShares`, each selecting the columns it names. Its SQL names none of the `addon_teams_*` tables, so a change to them changes these and nothing of the other add-on's. Name nothing of that add-on's here.
- **Teams' changes run the hooks other add-ons add with `AddHooks`** (from their init), where they ran the server's `addon.Hooks` team fields before: team deleting, a member leaving, a workspace unshared or its tasks held back, a Pano doc unshared, in the change's transaction, in the order added. Then, until a later release removes them, the server's four `addon.Hooks` fields of the same names (`Host.Hooks`, every registered add-on's), so an add-on not yet moved to `AddHooks` is still heard; a deleted Pano doc is the server's `PanoDocDeleted`.
- **`Built` is whether Teams was built in this start.** An add-on that needs Teams answers `addon.ErrDependencyOff` from its Build when it is not, and the server starts without it.

## The REST API's description

`openapi.yaml` here describes the add-on's routes: a fragment of the server's
`backend/openapi.yaml`, of the same OpenAPI version, whose `$ref`s name either
document's components. `internal/apispec` merges it into the server's for the
tests that check the document against the server (`internal/app`): a route
the add-on adds must be described here, and a path or component the server's
document already has is refused. The server's document describes no team
route, and stands on its own.

## End-to-end checks

The browser specs in `qa/` run with AgentRQ's own (`qa/README.md` at the
repository's root), against its servers with Teams on, importing its
`qa/lib` by relative path.

| Spec | Checks |
| --- | --- |
| `teams.spec.js` | Two people: the owner creates a team and invites; the invitee accepts by the link and reads the shared workspace's tasks, live, with files from the team's route only (an SVG is a download). Clone, team memory from two tabs, unsharing, removal. The invitation cap answers 429. |
| `teams-roles.spec.js` | Someone not in the team gets 404 from every team route and sees nothing of it. Settings offer owners, admins and members only what their role allows, and the server refuses the rest (403). Leaving unshares the leaver's workspaces; deleting sends everyone back to Me. A fork is seen through its parent and never shared alone; an archived workspace leaves the team. A teammate's skill is added to your own, once. |
| `team-skills.spec.js` | Two people in one team workspace: an agent's new skill there is the team's; the other's agent reads it and improves it on the version it read, and she reads that on the team's Skills page. A workspace opted out of it from its Skills tab no longer sees it; one of the owner's own skills is given to the team; with auto opt-in off, what the agent saw stays and a later skill is not on; a member deletes the first for everyone; she leaves and keeps the rest, on in her workspace. |
| `team-pano.spec.js` | The owner shares one Pano doc with a team from its page; a teammate finds it on the team's Pano from the team sidebar and reads it, and its picture, on the team's route, never the owner's other docs or shares. Switched off, the doc and its file answer 404. |
| `team-switch.spec.js` | The Me \| Team switch keeps Kanban, Pano and a workspace shared under its name, either way, and the team bar's Back to Me does too; with no such page it returns to the last page seen on that side in this tab. |
| `team-analytics.spec.js` | A team's analytics: the Analytics button on the team's tasks opens the panels a workspace has, summed over every member's workspace in the team workspace on screen, or over the whole team. |
