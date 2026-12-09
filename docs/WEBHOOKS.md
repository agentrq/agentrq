# Webhooks

A webhook sends a workspace's events to a URL of yours as they happen: a task created or completed, a message posted, a fork merged, a Pano doc updated. Each event is an HTTP `POST` with a JSON body, signed to the [Standard Webhooks](https://www.standardwebhooks.com) spec, so a receiver can check it came from AgentRQ with any Standard Webhooks library.

Webhooks go **out**. To have an outside service start something in AgentRQ, use [hooks](HOOKS.md) instead.

## Adding a webhook

Open the workspace's settings and choose the **Webhooks** tab, then **Add webhook**. Give it:

- **URL**: where to send events, a full `https://` (or `http://`) URL. Leave out any user name, password and `#fragment`: the signature is how a receiver knows the request is genuine.
- **Description**: optional, to tell your webhooks apart.
- **Events**: every event, a whole group such as all `task.*` events, or single events. A group or **All events** also takes events added to AgentRQ later.

A workspace holds up to 10 webhooks. A fork's events go to its parent's webhooks, and a fork's settings page shows them read-only. An event from a fork carries the parent's id as `data.workspaceId`, and the fork's as `data.forkId`; the parent's own events have no `forkId`.

### The endpoint check

Before a webhook is saved, AgentRQ checks your endpoint. It sends a signed `webhook.verification` event carrying a random `challenge`, and waits up to 10 seconds. Your endpoint must answer with a 2xx status and send the challenge back, either as the whole body or as `{"challenge": "…"}`. If it doesn't, nothing is saved and the form shows what the endpoint answered.

The same check runs when you turn a webhook back on and when you change the URL of one that's on. Checks are rate limited, because each one makes the server call a URL you chose: a few a minute per account and 20 an hour per workspace. Over the limit, wait a minute and try again.

The Webhooks tab shows a receiver you can copy, which verifies the signature and answers the check.

## What a delivery looks like

```http
POST /agentrq HTTP/1.1
Content-Type: application/json
webhook-id: msg_2bX9…
webhook-timestamp: 1765263929
webhook-signature: v1,K3Xh…

{"type":"task.completed","timestamp":"2026-12-09T07:05:29Z","data":{…}}
```

- `type` is the event's name.
- `data` is the resource as the REST API returns it, with who made the change and where it came from. It never carries a secret, a task's whole conversation or a Pano doc's markdown.
- A delivery carries what happened when the event fired, so a retry sends the same body, not the resource as it is now.
- `webhook-id` stays the same across retries, so a receiver can drop duplicates.

## Checking the signature

Each webhook has its own **signing secret** (`whsec_…`). **Reveal** shows it on the webhook's page. Give it to your receiver and verify every request with a Standard Webhooks library, or by hand: compute an HMAC-SHA256 of `<webhook-id>.<webhook-timestamp>.<body>` with the base64-decoded part of the secret after `whsec_`, and compare it with each `v1,` entry in `webhook-signature`. Refuse a timestamp more than five minutes off.

**Rotate** makes a new secret. For the next day the old one signs every delivery beside the new one, so you can switch your receiver over without missing an event.

## Retries, and a webhook that keeps failing

A delivery succeeds when your endpoint answers 2xx within 15 seconds. AgentRQ never follows a redirect. A failed delivery is retried after 5 seconds, 5 minutes, 30 minutes, 2 hours, 5 hours and 10 hours, about 18 hours in all.

If every delivery to a webhook fails for a whole day, AgentRQ turns the webhook off and emails the workspace's owner. Any successful delivery resets that clock. Turn it back on from its page once the endpoint is fixed, and its endpoint is checked again.

## The delivery log

A webhook's page lists the last 3 days of deliveries, one line each: the event, whether it's pending, succeeded or failed, the HTTP status your endpoint last answered (or *no answer*, for a timeout or a network error), and when it fired. AgentRQ doesn't store payloads or your endpoint's responses. A payload is kept only until its last attempt, so a delivery can't be sent again by hand. **Send test event** sends a `webhook.tested` event, to try a receiver without waiting for real work.

## Events

| Group | Events |
|---|---|
| Tasks | `task.created`, `task.updated`, `task.titleUpdated`, `task.completed`, `task.approved`, `task.rejected`, `task.deleted`, `task.forked`, `task.scheduledRunCreated`, `task.allowAllCommandsToggled` |
| Messages | `message.created`, `message.updated` |
| Workspace | `workspace.updated`, `workspace.deleted`, `workspace.idReset`, `workspace.forked`, `workspace.merged`, `workspace.shared`, `workspace.siteShared`, `workspace.siteUnshared`, `workspace.gitSyncUpdated`, `workspace.gitSyncPushed` |
| Pano | `pano.created`, `pano.updated`, `pano.deleted`, `pano.commented`, `pano.linked`, `pano.fileAttached` |
| Skills | `skill.enabled`, `skill.disabled` |
| Presets | `preset.created`, `preset.updated`, `preset.deleted` |
| Agent sessions | `session.created`, `session.started`, `session.resumed`, `session.inputRequested`, `session.refused`, `session.ended`, `session.killed` |

The Webhooks tab lists each event with a line on when it fires. The full list is also at `GET /api/v1/webhooks/eventTypes`.

## Where a webhook may send

A webhook can never point at `localhost` or any other loopback address. That's the server's own machine, so it's refused when you save the webhook and again for every delivery, whatever the name resolves to. To try a receiver running on your laptop, expose it with a tunnel and use the tunnel's public URL.

A self-hosted server also refuses private networks (`10.0.0.0/8`, `192.168.0.0/16` and the like), so a webhook can't be used to reach machines behind the server. To send to a receiver on your own network, set `webhooks.allowPrivateNetworks: true` in the server's config (`AGENTRQ_WEBHOOKS_ALLOW_PRIVATE_NETWORKS`).
