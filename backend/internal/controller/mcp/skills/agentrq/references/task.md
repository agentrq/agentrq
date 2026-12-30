# task

Your way to the human. `taskId` is a task's `chat_id`. **Move files with `npx`**, via disk.

- `get`: a task, `includeConversation` its messages (`cursor`/`limit` page). No `taskId`: your next not started one.
```json
{"action": "get", "payload": {"taskId": "0kGogHmaqvZ"}}
```

- `updateStatus`: `ongoing` to start, `completed` when done, `blocked` for the human; `rejected`, `notstarted`.
```json
{"action": "updateStatus", "payload": {"taskId": "0kGogHmaqvZ", "status": "ongoing"}}
```

- **Only while not started:** `updateBody`, a new `body`; `updateBlockerTaskIds`, the tasks it waits for (or `removeTaskIds`).
```json
{"action": "updateBody", "payload": {"taskId": "0kGogHmaqvZ", "body": "Add the changelog."}}
{"action": "updateBlockerTaskIds", "payload": {"taskId": "0kGogHmaqvZ", "addTaskIds": ["0kGoh3Xr2Pa"]}}
```

- `reply`: `text` (markdown; ` ```math ` TeX draws), optional `attachments`, a `ui` card: [a2ui.md](a2ui.md).
```json
{"action": "reply", "payload": {"taskId": "0kGogHmaqvZ", "text": "```math\ny = \\frac{a}{b}\n```"}}
```
```sh
npx -y @agentrq/agentrq-ws@latest reply 0kGogHmaqvZ "Shot." --attach shot.png
```

- `elicit`: asks the human, waits: a form (`requestedSchema`), link (`url`) or card ([a2ui-buttons.md](a2ui-buttons.md)).
```json
{"action": "elicit", "payload": {"taskId": "0kGogHmaqvZ", "message": "Branch?", "mode": "form", "requestedSchema": {"type": "object", "properties": {"branch": {"type": "string"}}}}}
```

- `create`: `title`, `body`, `assignee` (`human`/`agent`); optional `cronSchedule`, `attachments`, `blockerTaskIds`, `eventId` (sent when done).
```json
{"action": "create", "payload": {"title": "Review", "body": "By Friday.", "assignee": "human"}}
```

- `getAttachment`: its public link, or content (`format`: `base64`, `textContent`).
```json
{"action": "getAttachment", "payload": {"taskId": "0kGogHmaqvZ", "attachmentId": "att_1"}}
```
```sh
npx -y @agentrq/agentrq-ws@latest attachment get att_1 --task 0kGogHmaqvZ --out .
```
