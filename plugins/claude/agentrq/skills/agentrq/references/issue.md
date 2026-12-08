# The issue tool

Commercial edition only: the open-source server has no such tool.

A team's issues, named by id or identifier (`ENG-42`). An identifier finds its team by key; refused when two of the person's teams use that key: send `teamId` too.

- `search` — By `q` (title words or an identifier), `projectId`, `milestoneId`, `status`, `priority`, `assignee` (`me`, `unassigned`, a member), `workedBy`, `parentId` (`none`: top level), `blocked` (`true`/`false`). Rows' `blockedByOpen` counts open blockers; `openBlockers` names the first 3. Archived projects' issues are never listed
- `get` — An issue with its parent, sub-issues, the tasks that worked on it, `blockedBy` and `blocks`
- `create` — In a `projectId`, with a `title`; `parentId` makes it a sub-issue (one level). 10 a minute at most
- `update` — Only the fields sent change, with the `version` you read. `assigneeUserId` is a team member. `status` is refused while a task is open on it: it follows that task
- `workOn` — Start a task on it in one of the person's workspaces (`workspaceId` from `workspace.list`, shared with the team with tasks visible; put on the project if it is not). The issue follows that task from then on. Refused while another is open. `openBlockers` names open issues it still waits on: you decide
- `addLink`, `removeLink` — A `url` or Pano `docId` by hand (its tasks' links arrive alone); a removed link stays removed
- `addBlocker`, `removeBlocker` — `issueId` waits on `blockerId` (same team) until that is completed or rejected; one closing a loop is refused, naming it
- `history` — Who changed what, with which agent

To dispatch: `search`, then `workOn`, then follow the task with `task.changes`.

Examples:

```json
{"action": "search", "payload": {"q": "login", "assignee": "unassigned"}}
{"action": "create", "payload": {"projectId": "0nCjb0R908y", "title": "Fix login", "parentId": "0nDT2iTEWWq"}}
{"action": "workOn", "payload": {"issueId": "ENG-42", "workspaceId": "0ZzhYQG2qtl"}}
```
