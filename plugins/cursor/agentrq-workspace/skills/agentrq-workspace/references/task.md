# task

`taskId` is a task's `chat_id`. **Move files with `npx`**.

- `get`: a task, `includeConversation` its messages (`cursor`/`limit` page). No `taskId`: your next to start.
Examples:
```json
{ "action": "get", "payload": { "taskId": "0kGogHmaqvZ" } }
```

- `updateStatus`: `ongoing` to start, `completed` when done, `blocked` for the human; `rejected`, `notstarted`.
Examples:
```json
{ "action": "updateStatus", "payload": { "taskId": "0kGogHmaqvZ", "status": "ongoing" } }
```

- **Only while not started:** `updateBody`, a new `body`; `updateBlockerTaskIds`, what it waits for.
Examples:
```json
{ "action": "updateBody", "payload": { "taskId": "0kGogHmaqvZ", "body": "Add it." } }
{ "action": "updateBlockerTaskIds", "payload": { "taskId": "0kGogHmaqvZ", "addTaskIds": ["0kGoh3Xr2Pa"] } }
```

- `reply`: `text` (markdown; ` ```math ` TeX draws), `attachments`, a `ui` card: [a2ui.md](a2ui.md).
Examples:
```json
{ "action": "reply", "payload": { "taskId": "0kGogHmaqvZ", "text": "```math\nx^2\n```" } }
```
```sh
npx -y @agentrq/agentrq-ws@latest reply 0kGogHmaqvZ "Shot." --attach shot.png
```

- `elicit`: asks and waits: a form (`requestedSchema`), link (`url`) or card ([a2ui-buttons.md](a2ui-buttons.md)).
Examples:
```json
{ "action": "elicit", "payload": { "taskId": "0kGogHmaqvZ", "message": "Branch?", "mode": "form", "requestedSchema": { "type": "object", "properties": { "branch": { "type": "string" } } } } }
```

- `create`: `title`, `body`, `assignee` (`human`/`agent`); optional `cronSchedule`, `attachments`, `blockerTaskIds`, `eventId` (sent when done).
Examples:
```json
{ "action": "create", "payload": { "title": "Review", "body": "Today.", "assignee": "human" } }
```

- `getAttachment`: its public link, or content (`format`: `base64`, `textContent`).
Examples:
```json
{ "action": "getAttachment", "payload": { "taskId": "0kGogHmaqvZ", "attachmentId": "att_1" } }
```
```sh
npx -y @agentrq/agentrq-ws@latest attachment get att_1 --task 0kGogHmaqvZ --out .
```
