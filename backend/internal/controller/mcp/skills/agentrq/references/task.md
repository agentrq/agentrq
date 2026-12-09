# task

Tasks: your way to the human. `taskId` is a task's `chat_id`. **Move files with `npx`**, via disk.

- `get`: a task, `includeConversation` its messages (`cursor`/`limit` page). No `taskId`: your next not started one.
Examples:
```json
{ "action": "get", "payload": { "taskId": "0kGogHmaqvZ", "includeConversation": true } }
```

- `updateStatus`: `ongoing` to start, `completed` when done, `blocked` for the human; or `rejected`, `notstarted`.
Examples:
```json
{ "action": "updateStatus", "payload": { "taskId": "0kGogHmaqvZ", "status": "ongoing" } }
```

- `updateBody`: a new `body` (description), **only while not started**.
Examples:
```json
{ "action": "updateBody", "payload": { "taskId": "0kGogHmaqvZ", "body": "Add the changelog." } }
```

- `reply`: `text` (markdown; ` ```math ` TeX draws), optional `attachments`, a `ui` card: [a2ui.md](a2ui.md).
Examples:
```json
{ "action": "reply", "payload": { "taskId": "0kGogHmaqvZ", "text": "```math\ny = \\frac{a}{b}\n```" } }
```
```sh
npx -y @agentrq/agentrq-ws@latest reply 0kGogHmaqvZ "Screenshot." --attach shot.png
```

- `elicit`: asks the human, waits: a form (`requestedSchema`), link (`url`) or card ([a2ui-buttons.md](a2ui-buttons.md)).
Examples:
```json
{ "action": "elicit", "payload": { "taskId": "0kGogHmaqvZ", "message": "Branch?", "mode": "form", "requestedSchema": { "type": "object", "properties": { "branch": { "type": "string" } } } } }
```

- `create`: `title`, `body`, `assignee`: `agent` (default: you) or `human`; optional `cronSchedule`, `attachments`, `eventId` (published when done).
Examples:
```json
{ "action": "create", "payload": { "title": "Review the notes", "body": "By Friday.", "assignee": "human" } }
```

- `getAttachment`: its public link, or content (`format`: `base64`, `textContent`).
Examples:
```json
{ "action": "getAttachment", "payload": { "taskId": "0kGogHmaqvZ", "attachmentId": "att_1" } }
```
```sh
npx -y @agentrq/agentrq-ws@latest attachment get att_1 --task 0kGogHmaqvZ --out .
```
