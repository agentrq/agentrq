# The task tool

Every action but `listAll` and `changes` takes `workspaceId`. Following tasks up (`changes`, `list`, `listAll`, `messages`) is in `task-follow-up.md`. `body` and reply `text` are markdown; a ` ```math ` block's TeX draws with KaTeX ([examples.md](examples.md), 3).

- `create` with `title`, `body`, `assignee` (`human`/`agent`), optional `cronSchedule`, `parentId` and `allowAllCommands` (set it here, not after); the supervisor is its `createdByWorkspaceId`.
- `get`: the whole task, too big to poll with; tool calls with `includeToolCalls: true`; `messagesSince` (RFC3339) keeps newer ones.
- `reply` posts to a task; an agent ignores replies on a task it finished. `followUp` (`text`) asks it for more instead of a new task: the task reopens and the agent reads the follow-up first (now, if still `ongoing`). Not on a human's task.
- `respond`: `allow` or `allow_all` sets a task ongoing, `reject` rejects it, `text` posts. Its agent is not told: `followUp` does. It never answers a permission request: the person does, on its card.
- `updateStatus` (`notstarted`, `ongoing`, `blocked`, `completed`, `rejected`; `cron` is the server's), `updateAssignee`, `updateSortingOrder`, `updateAllowAll` and `updateSchedule` (a scheduled task's title, body or cron).
- `updateBody` replaces a task's `body`, its description, **only while the task is not started**; refused once it starts. Example:
```json
{ "action": "updateBody", "payload": { "workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "body": "Also update the changelog." } }
```
- `create`, `reply`, `respond` and the updates answer only the task's `id`, `workspaceId`, `title`, `status`, `assignee`, `updatedAt` (`reply` and `followUp` add `messageId`); `verbose: true`: the whole task.
- `delete` removes a task and all it holds, for good; `rejected` stops a schedule, keeping its history.
- Files: `create` and `reply` take `attachments`, `getAttachment` reads one; best from the shell: [attachments.md](attachments.md).
