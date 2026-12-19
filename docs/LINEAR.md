# Linear

Send a Linear issue to AgentRQ, and an agent gets a task with the issue's details. Once set up, you add the label `agent` to an issue assigned to you, or write `/agent` in a comment on it, and a task shows up in your workspace.

It works through the built-in `linear` [hook](HOOKS.md). It takes five steps, the first one once per server:

| Step | Who | Where |
|---|---|---|
| 1. Add the `linear` hook to the server | the server's operator | AgentRQ admin page |
| 2. Find your Linear user id | you | Linear |
| 3. Make an event, and a trigger that creates the task | you | AgentRQ, **Events** |
| 4. Register the hook | you | AgentRQ, **Events → Hooks** |
| 5. Make the webhook, and give AgentRQ its signing secret | a Linear workspace admin, then you | Linear, **Settings → Administration → API** |

## 1. Add the `linear` hook to the server

If **linear** is already listed when you choose **Events → Hooks → + New registration**, skip this step. Otherwise the server's operator adds it once:

1. Download `agentrq-hook-linear_<version>.wasm` from the server's release on GitHub.
2. Sign in at `<AGENTRQ_BASE_URL>/admin/login` with the root access token.
3. On the **Hooks** tab, upload the file.

[SETUP_PRODUCTION.md](SETUP_PRODUCTION.md#hooks) shows how to do the same from a script. Linear must be able to reach the server: `AGENTRQ_BASE_URL` has to be a public `https://` address, and a proxy in front must pass `POST /api/v1/hooks/in/` through.

## 2. Find your Linear user id

In Linear, open your profile, press `Cmd/Ctrl+K` and choose **Copy model UUID**. It copies your user id, such as `2f6e8a1c-4b3d-4e5f-9a7b-1c2d3e4f5a6b`. With a Linear API key, the GraphQL query `{ viewer { id } }` gives the same id.

The hook matches people by user id only. A name can be shared by two people and changed by anybody.

## 3. Make an event and its trigger

1. In AgentRQ, open **Events** and choose **+ New Event**. Name it, for example `linear-issue`.
2. Open the event and choose **+ Add trigger**:
   - **Target Workspace**: the workspace whose agent should do the work.
   - **Task Title**: `{{EVENT_SUBJECT}}` (the **+ Event subject** button puts it in). Each task is then named after its issue, for example `Linear issue ENG-123: Login fails`.
   - **Task Instructions**: what the agent should do, with `{{EVENT_PAYLOAD}}` where the issue goes. For example:

     ```
     Work on this Linear issue, then open a pull request.

     {{EVENT_PAYLOAD}}
     ```

## 4. Register the hook

1. Open **Events → Hooks** and choose **+ New registration**.
2. Pick **linear** and name the registration, for example `Linear ENG`.
3. Fill in its inputs:

   | Input | Value |
   |---|---|
   | **Signing secret** (required) | Linear makes it in step 5, once the webhook exists. Type any stand-in for now, such as `pending`: you replace it in step 5 |
   | **Assignees** (required) | your user id from step 2. The issue must be assigned to one of these people |
   | **Actors** (required) | your user id again. One of these people must be the one who made the change or wrote the comment, so a teammate's change to your issue starts nothing |
   | Team keys | optional, such as `ENG` |
   | Labels | optional; the issue must have one, such as `agent`, in any case. An update that changes only its labels must add one, so adding another label to an issue already labelled `agent` starts nothing |
   | Ignore | optional; user or app ids whose own changes and comments never start a task. Put the agent's Linear user or app here if it works in Linear, so its own comment does not start another task |
   | Changed fields | optional; an update must change one, such as `labels`, `status` or `assignee`, so a change to its title or estimate starts nothing |
   | Comment keywords | optional; a comment must contain one, such as `/agent`, in any case, so only a comment meant for the agent starts a task |

   Separate several ids with commas. For a team's shared workspace, list everybody's in both.

4. Route the events you want to the event from step 3: **linear.issue.updated** for the label recipe below, **linear.comment.created** for comments. Leave the others **Not routed**.
5. Choose **Create registration**, and copy the **Payload URL** the page now shows. It is shown in full only this once. If you lose it, **Rotate** makes a new one.

## 5. Make the webhook in Linear

A Linear workspace admin does this:

1. Open **Settings → Administration → API**, and choose **New webhook**.
2. Fill it in:

   | Field | Value |
   |---|---|
   | Label | `AgentRQ` |
   | URL | the Payload URL from step 4 |
   | Team | your team, rather than all public teams: every request Linear sends is stored and checked, even one the filters then leave out |
   | Data change events | **Issues**, and **Comments** if you route comments |

3. Save it, and copy the **Signing secret** the webhook's page shows.

Then, in AgentRQ, open the registration, choose **Edit registration**, paste the signing secret in place of the stand-in, and save. Until you do, every request Linear sends is rejected.

A webhook sends to one Payload URL, which belongs to one person's registration. Each person who wants their own tasks needs their own webhook.

## Try it

With **Labels** `agent` and **Changed fields** `labels` in the registration, and **linear.issue.updated** routed, add the label `agent` to an issue assigned to you. Within a few seconds, a task titled as in step 3 appears in the workspace. Adding another label, or a status change, on the same issue starts nothing; to start the agent when an issue moves to a status instead, set **Changed fields** to `status`.

For comments, route **linear.comment.created** and set **Comment keywords** to `/agent`: a comment of yours containing `/agent`, on an issue assigned to you, starts a task.

If no task appears, open the registration in **Events → Hooks** and look at its **Deliveries**:

| What you see | Why |
|---|---|
| No delivery at all | Linear did not reach the server: check the webhook in Linear, and that `AGENTRQ_BASE_URL` is reachable from the internet. Linear turns off a webhook whose URL keeps failing; turn it back on there. |
| `rejected` "Linear-Signature does not match the signing secret" | The registration still has the stand-in secret, or another webhook's. Paste the webhook's signing secret with **Edit registration**, then make the change in Linear again: a rejected delivery cannot be replayed. |
| `rejected` "the registration's assignees is empty…" (or actors) | Fill in **Assignees** and **Actors**. |
| `ignored` | The issue is not assigned to one of your **Assignees**, it was not one of your **Actors** who changed it, or another filter left it out. |
| `published`, but no task | The event has no trigger, or the hook's event is not routed to it. |

## What it sends

| Event | When |
|---|---|
| `linear.issue.created` | an issue was created |
| `linear.issue.updated` | an issue was changed; the payload lists what changed. A move on a board, which changes only the issue's order, sends nothing |
| `linear.issue.deleted` | an issue was deleted |
| `linear.comment.created` | a comment was added to an issue |
| `linear.comment.updated` | a comment's text was edited. Resolving its thread sends nothing |

Each payload has the issue's identifier, title, link, team, status, priority, project, parent, assignee and labels, the description or the comment, and for an update the fields it changed. A request that comes again for the same change, as Linear's retry does, fires nothing the second time.

- A comment's request names the comment's issue, but not that issue's labels, and not always its assignee. **Labels** does not apply to comments, and when the request does not say who the issue is assigned to, **Actors** alone decides: only your own comments start a task. Use **Comment keywords** to start one only for a comment meant for the agent.
- Route **linear.issue.deleted** to an event whose trigger tells the agent to stop, so it does not keep working on an issue that is gone.

## Reporting back to Linear

The hook only reads from Linear. For the agent to comment on the issue or move it when done, give the workspace access to Linear, such as Linear's MCP server, and say so in the trigger's **Task Instructions**. For example:

```
Work on this Linear issue, then open a pull request.

When you are done, use the Linear tools to comment on the issue with what you
did and the pull request's link, then move it to In Review.

{{EVENT_PAYLOAD}}
```

If the agent works in Linear under a user in **Actors**, put that user in **Ignore** too, or its own comment starts another task.
