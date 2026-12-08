# issue

Commercial edition only: the open-source server has no such tool.

The issues of this workspace's projects, named by id or identifier (`ENG-42`). An issue of any other project is not found. Links in your task's messages reach its issue without a call.

Work on an issue happens through the task on it: report there, and its status follows the task. Use `create` for a finding outside your task, after a `search` finds none like it: one issue per finding.

- `search`: `q` (title words or an identifier), `projectId`, `milestoneId`, `status`, `priority`, `assignee` (me, unassigned, a user id), `workedBy`, `parentId` (an issue, or none), `blocked` (true or false), `limit`, `cursor`. Never archived projects. Rows' `blockedByOpen` counts open blockers; `openBlockers` names the first 3.
Examples:
```json
{ "action": "search", "payload": { "q": "login", "status": "backlog,notstarted" } }
```

- `get`: `issueId`; sub-issues, the tasks that worked on it, links, `blockedBy`, `blocks`, `version`.
Examples:
```json
{ "action": "get", "payload": { "issueId": "ENG-42" } }
```

- `create`: `title`, and optional `description`, `priority`, `milestoneId`, `parentId` (a sub-issue), `assigneeUserId`, `dueDate`. Without `projectId` it goes in the project of the issue your task is on, else the workspace's only project.
Examples:
```json
{ "action": "create", "payload": { "title": "Fix the login redirect", "priority": "high" } }
```

- `update`: `issueId` and the `version` you read, then only the fields to change. `status` is refused while a task is open on the issue, yours included: it follows that task. An issue stays in its project.
Examples:
```json
{ "action": "update", "payload": { "issueId": "ENG-42", "version": 3, "assigneeUserId": "0ZzhYQG2qtl" } }
```
