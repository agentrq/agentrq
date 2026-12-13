# The webhook tool

The webhooks add-on's: a server without it has no such tool, and a workspace's own server never has it.

Where a workspace's events go: each webhook is an endpoint, sent the events it picks and signed as Standard Webhooks signs them, as on the workspace's Webhooks tab. Every action but `eventTypes` names the `workspaceId`.

- `eventTypes` — The events a webhook may be sent, such as `task.created`
- `list`, `get` — A workspace's webhooks, with how their last delivery went; secrets are never listed
- `create` — A webhook by `url` and `events`: types from `eventTypes`, `task.*` for every event of a kind, or `*` for all. Optional `description` and `enabled`. The endpoint is checked first: it must answer a `webhook.verification` event 2xx with its `data.challenge`, as the body or as `{"challenge": "…"}`, or nothing is saved. **The answer carries the signing secret this once**: hand it to whoever runs the endpoint. A person reveals or rotates it on the Webhooks tab
- `update` — Only the fields sent change; `enabled: true` turns on one the server turned off for failing; turning one on, or a new `url` while on, checks the endpoint again
- `delete` — A webhook, and its deliveries
- `test` — Sends a test event now; read `deliveries` after a moment
- `deliveries` — Newest first: `status` is the HTTP status answered, 0 not sent yet, -1 no answer. Page with `before`

Examples:

```json
{"action": "eventTypes"}
{"action": "create", "payload": {"workspaceId": "0mHaPeQ8ToS", "url": "https://hooks.example.com/agentrq", "events": ["task.created", "task.completed"]}}
{"action": "deliveries", "payload": {"workspaceId": "0mHaPeQ8ToS", "webhookId": "0nDf2x8KqLw", "limit": 10}}
```
