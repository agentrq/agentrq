# The task tool

Every action but `listAll` and `changes` takes `workspaceId`. Following up (`changes`, `list`, `listAll`, `messages`): `task-follow-up.md`. `body` and reply `text` are markdown; a ` ```math ` block's TeX draws ([examples.md](examples.md), 3).

- `create` with `title`, `body`, `assignee` (`human`/`agent`), optional `cronSchedule`, `parentId`, `blockerTaskIds` and `allowAllCommands` (set here, not after); the supervisor is its `createdByWorkspaceId`. In a supervisor workspace or its fork only the person turns allow-all on.
- `get`: the whole task; tool calls with `includeToolCalls: true`; `messagesSince` (RFC3339) keeps newer ones.
- `reply` posts to a task; an agent ignores them once finished. `followUp` (`text`) asks it for more instead of a new task: it reopens and the agent reads that first (now, if still `ongoing`). Not on a human's.
- `respond`: `allow` or `allow_all` sets a task ongoing, `reject` rejects it, `text` posts; its agent is not told. It never answers a permission request: the person does, on its card. Until then `allow` and `allow_all` are refused.
- `updateStatus` (`notstarted`, `ongoing`, `blocked`, `completed`, `rejected`; not `cron` or `paused`), `updateAssignee`, `updateSortingOrder`, `updateAllowAll` and `updateSchedule` (title, body or cron).
- **Only while not started:** `updateBody` (`body`); `updateBlockerTaskIds`, what it waits for, in any workspace:
```json
{"action": "updateBlockerTaskIds", "payload": {"workspaceId": "0ZzhYQG2qtl", "taskId": "0kGogHmaqvZ", "addTaskIds": ["0kGoh3Xr2Pa"], "removeTaskIds": []}}
```
- `create`, `reply`, `respond` and the updates answer only the task's `id`, `workspaceId`, `title`, `status`, `assignee`, `updatedAt` (`reply` and `followUp` add `messageId`); `verbose: true`: the whole task.
- `delete` is for good; `rejected` stops a schedule, keeping its history.
- Files: `create` and `reply` take `attachments`, `getAttachment` reads one; best from the shell: [attachments.md](attachments.md).
