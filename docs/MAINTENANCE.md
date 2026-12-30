# Maintenance mode

In maintenance mode only admins are served, and only their changes are saved.
Everybody else sees a maintenance page or gets a `503`, and the server's own
jobs wait. The database stays as it is, so you can copy it or move it to
another server without losing a write.

Nobody is signed out, and nothing restarts.

## Switch it on and off

Open **/admin → Maintenance**. You can add a text and an expected end; both are
shown to everybody who is waiting. **Switch maintenance on** asks once. Every
server on the database follows within a few seconds.

Without the web page, run the command in the server's own environment:

```sh
docker exec agentrq /agentrq maintenance status
docker exec agentrq /agentrq maintenance on --message "Back soon." --until 2026-01-02T15:00:00Z
docker exec agentrq /agentrq maintenance off
```

It works with the servers running or stopped. `on` returns once the database
is quiet.

An admin can always sign in at `/admin/login`, change settings and switch it
off. The expected end is only shown: nothing switches it off by itself.

## When the copy can begin

Wait until the page says **On, and the database is quiet: a copy can begin.**

- First every server finishes what it is doing, for 30 seconds at most.
- Then every table gets a guard: a trigger in the database that refuses each
  write but an admin's. A server that did not finish in time, or that nobody
  knew of, is refused there too. On Postgres the page names the table while a
  write to it is still open.
- If a table has no guard, the page names it and does not say "quiet".

Four tables stay writable: `cluster_instances`, `cluster_node_leases`,
`cluster_member_lists` and `cluster_notices`. The servers of a cluster keep each
other alive by them, and a new server fills its own. What an admin changes is
written too, so change nothing while you copy.

A database user who removes the triggers, or changes tables by hand as a
superuser with triggers switched off, is not stopped.

## Move the database

1. Switch maintenance on, and wait for "quiet".
2. Copy the database. On Postgres the guards come along with an ordinary
   `pg_dump`, also when it is restored under another user name. Restore the
   whole dump. With SQLite, copy the file with `sqlite3 agentrq.db ".backup copy.db"`.
   Files are not in the database: copy the storage folder too, unless it is S3.
3. Start the new server on the copy, with the **same release and add-ons** and
   the same `AGENTRQ_SECRETS_ENCRYPTION_KEY`. The copy is in maintenance as
   well, so the new server starts in it.

   Another release refuses to start while maintenance is on, since it could
   change the tables. Start the same one, or end it on the copy first with
   `agentrq maintenance off`.
4. Look around at `/admin` on the new server, point your domain at it, and
   switch maintenance off **there**.
5. Leave the old server in maintenance, or stop it. If you switch it off there,
   its agents and schedules go on twice.

To go back before step 4, switch it off on the old server: nothing was changed.

## What everybody else gets

| Who | What happens | Afterwards |
| --- | --- | --- |
| A browser | The maintenance page, over the open page or in place of the login page | Goes on by itself within about 10 seconds. What was typed is still there |
| The API | `503`, `Retry-After`, and `"reason": "maintenance"` | Send it again |
| An agent, over MCP | A tool call fails, and the error tells the agent to wait and send it again. Its event stream is kept open | Its session goes on, and it is told of new tasks. An agent that ended its turn on the error starts again with the next message or task |
| `agentrqd` | Its agents keep running. It tries again, at most a minute apart | Connects by itself |
| `agentrq-ws`, `agentrq-core` | The command fails and shows the reason | Run it again |
| Slack | Requests get `503` | Slack tries an event again a few times only, over some minutes. Send later ones again |
| Scheduled tasks | Nothing starts | A run that was missed is made up once, as after a restart: a one-time one if it is at most 24 hours late, a repeating one if its next run is more than an hour away |
| Emails, push messages, hook deliveries already received | They wait | They are sent |

An agent that was started, or lost its connection altogether, during maintenance
may have to be restarted: some clients try to connect only once.

## Hooks: who sends again

A hook URL answers `503` as well, and what the sender does is up to it. Check
these after maintenance:

| Sender | After a `503` |
| --- | --- |
| GitHub | [Does not send again](https://docs.github.com/webhooks/using-webhooks/handling-failed-webhook-deliveries). Redeliver by hand or by its API, within 3 days |
| GitLab | Do not count on it. After several failures it [switches a webhook off for a while](https://about.gitlab.com/blog/2024/11/14/gitlab-webhooks-get-smarter-with-self-healing-capabilities) |
| Jira webhooks | Jira Cloud [sends up to five times](https://developer.atlassian.com/cloud/jira/platform/webhooks/) |
| Jira automation, "Send web request" | Not documented: take it as lost |
| Linear | Reported to try three times, the last one hours later |
| Your own scripts | Only if you wrote it: wait for `Retry-After` and send again |

## Health probes

`GET /healthz` and `GET /readyz` both stay `200`, so no load balancer or
container platform restarts a server or takes it out. `/readyz` still answers
`503` when the database is away or the server stops.

## Audit log

`admin.maintenance.start`, `admin.maintenance.update` and
`admin.maintenance.stop` say who switched it on, changed its text and switched
it off. The command writes them with the actor `system`.
