# The MCP server, and tasks

> The workspace MCP server (`backend/internal/controller/mcp/`) and the task rules it shares with the REST API. Read before changing a tool, cron validation, or task status.

- `server.go` — all tool handlers (`handleCreateTask`, `handleReply`, etc.) and the `WorkspaceServer` struct
- Cron validation: `validateCronGranularity` enforces hourly-minimum granularity. Minute field must be a single fixed integer (0-59); wildcards/steps/ranges/comma-lists are rejected.
- Creating a task with `cron_schedule` sets `status="cron"` on the model.

## A task that waits on another is handed to no agent

`SendChannelNotification` and the queue's `Ready` list hold a not started task
until each task it waits on is `completed`. Hand a task out any other way and
it starts too soon: go through `SendChannelNotification`, or ask `IsHeld`.
An agent adds only tasks of its own workspace (`CheckBlockers`' `from`), and is
told the ids of others, never their titles. `waitingOn` left out means not
looked up, not 0; only `task_blockers` knows.

## A tool on the server is a tool in four other places

The `mcp.AddTool(mcpSrv, …)` block in `server.go` is the source of truth for
what a workspace offers — 7 tools as of 2026-10-13 (CoreMCP has 9). Every other list of them
is a copy, and the copies are what go stale.

**agentrq-ws is the one that is easiest to forget**, because it lives in
another repository, [agentrq/agentrq-cli](https://github.com/agentrq/agentrq-cli),
and nothing here mentions it. It has a command per action, so **adding, renaming
or removing a tool or action here is a change there too**. A renamed one is
worse than a missing one: the command stays and fails at the server. Its test
keeps the tool names as a literal and never reads the Go, so it stays green.

The one test here that really compares a copy with the server is `plugin_docs_test.go`: it fails
when `plugins/{claude,cursor}/agentrq-workspace/README.md` or its `SKILL.md` lacks
a row for a tool. The server also serves that `SKILL.md` over the MCP Skills
extension as `skill://agentrq` (the name its frontmatter gives), from a copy in
`controller/mcp/skills/agentrq`: edit the plugin's folder and copy it over, or
the same test fails. `skills load` reads it too when the account has no file at that URI, since `help` and the guide send agents there with it. Like the supervisor skill, every file stays within 2000
characters: a short `SKILL.md` and `references/`. `skills/agentrq-handoff` beside it
is served the same way but has no plugin copy. `skills search` lists neither, so an
agent takes up a handoff only when told to.

The remaining copies are documentation and fail silently: `README.md` (the
"Available MCP Tools" list), `README.zh-CN.md` (the
same list, translated), and `plugins/deepseek-harness/README.md`, whose table
spells the count out — worth knowing because the plugin filters nothing, so
every server tool reaches the model whatever that table says. Its `src/prompt.ts`
names tools in the prompt it gives the model, so a rename is a change there too.

## Action tools: two inputs, and old names still answer

Every tool on both servers takes only `action` and `payload`, and each server has
a `help` tool. An action's payload is the struct its handler takes, and `help`
prints that struct (with the action's example), so it cannot drift from what is
accepted. A retired tool name is answered, unlisted, by `ActionToolsMiddleware`
from `legacyTools` in each server's `tools.go`: never drop an entry while a
gateway, CLI or extension installed before the merge may still call it.

Payloads are strict: a wrong field name is refused, and the refusal ends with the action's fields and its example. The one alias, skills.search `query` for `q`, was a human decision (sent with `q`, refused); add no other without one.

## A limit is said before it refuses

A name or value limit a tool enforces is in its description or the field's help,
or agents meet it first as a refusal. The text repeats the number, so add the
pair to `limits_description_test.go`; a limit an admin sets is read as the tool
is added, never a constant.

## What an agent reports leaves with its link

Models, commands and the usage ring come only from native ACP
links (the gateway's MCP channel notifications are gone; the MCP allowlist keeps
only Claude Code's `permission_request`). They are cached per link and pushed to
the page only as events. When a link detaches, `agentSessionEnded`
re-announces them and marks its usage message `sessionEnded`; **a new kind of
report must be added there**, or switching from acp-gateway to Claude Code
leaves the gateway's on screen.

## This server is stateful, so it cannot serve 2026-07-28

Never set `StreamableHTTPOptions.Stateless = true` here to "add" protocol
revision 2026-07-28: stateless 405s the GET/SSE stream, and that stream is how
`SendChannelNotification` and `SendPermissionVerdict` reach a connected agent.
We advertise `2025-11-25` and `2025-06-18` and refuse the newer revision with
a JSON-RPC `-32022` naming those versions, so clients renegotiate down.

## A session id is a signed record, not a credential

The workspace server's `Mcp-Session-Id` is a JWT holding only the handshake:
never put anything that grants access in it. Only a GET (the client reopening
its push stream) rebuilds a session the process does not hold; a POST stays
404, or Claude Code, whose push stream gives up after about 2.5 s, carries on
deaf after a long deploy instead of starting over. A permission request on a
session not held is asked and then told 404 too: told OK, its agent waits on a
closed session. Claude Code never asks again on the new session but takes the
answer there, so what waits moves with it (`session_restart.go`). Nothing it
sends says that it is the same agent: only what was asked with the same token
moves, never by the session id, and only if one session of that token started
within `restartWithin` of the 404, or another agent gets the answer. Not at
once: Claude Code opens its stream before it listens for answers, and drops one
that comes in between (`restartSettle`). A permission request on a session
not held waits for its client to reopen it before the 404 (`Reopened`): after a
deploy it may come before the push stream. What moved is still judged by the
task the lost session was on (`wasOn`).

The minute ping closes a session it cannot reach, except one whose client
never opened a push stream: a ping cannot reach that client at all, and a
client that only POSTs (Antigravity) took the 404 as final. Such a session
goes after 24 h with no request, the longest idle first past 100 a workspace.
It closes with `CloseUnlessBack`, never a look and then `Close`: a client that
is back waits for the same ping, and gets its new stream just as that fails.

**A permission answer belongs to a card, never to a request id**: agents use an
id again. Each request is a `permissionCall` with a lock of its own; asking,
answering and closing all hold it, so an agent that comes back meanwhile waits
and gets the answer. Do not look a call up by its id alone, nor wait for its
lock while holding `callsMu` or `takingMu`. Its card is written before the call
is forgotten: what the server does not know, it reads from the card. A card another
server answered or closed wins over what a call still holds (`settleFromCard`).
A card a restart left with no call is closed, `cancelled` and `expired`, once
the agent asks something new (`closeLeftCards`), or, in cluster mode only
(`SetRouted`), once an answer to it comes: pending, it would hold `respond` for
good. A server alone never closes on an answer, nor keeps one, a question's too
(`ErrNotHeld`): another server on the database may hold the request. Its tool call row is cancelled with it: the app
drops an answered card from the chat, and the row is what stays. `expired` is not
a status of its own, so that whatever reads the card reads `cancelled`.
A permission request lost with its server (`lost.go`): "ask again", then a no,
never a no first or a held Allow. The next server says it at its first stream,
of an answer stored but never handed over (`heldForAgent`) too;
one with the database away holds its streams instead, as Claude Code gives up on
one in seconds. Never say it as an account moves: the proxy cuts the stream.
A stream that drops takes nothing more, even while `streamOpened` still runs
(`serveGET` releases it at once), and its wait ends.
A second GET on a session gets the stream only once the first's client left a
ping unanswered for 3 s: always refused, Claude Code, back after a network cut,
gives up and stays deaf; always given, two clients on one id take it in turns.
**A push that was written is not one that was read**: a write into a dead
connection succeeds. So a person's message is stored with `waits_for_agent`,
which only a sign of the agent clears: a ping answered after the push on the same
stream, a native turn started with it, or a read of it. What still waits is
handed over when an agent is back. A new path that pushes a person's message
names it with `agentlink.WithMessages`, or it is given twice; one that pushes
nothing, as the supervisor's own reply, must not store the mark. A client that
never answered a ping has what was written, or it is given it for ever.
It waits for the agent its task names (`awaitsItsAgent`): after a restart
another may be back first, and a push would give it the task. A permission
answer is written again likewise (`unheardVerdict`), never once its request id is
asked again: an old allow would run a new command. It is written on its card
before it goes out (`sayAnswer`), and `CheckClosedCard` refuses that under the
card's lock once the task closed it: told first and written after, the agent and
the card can say different things. The card is `heldForAgent` until the agent has
the answer, so closing the task refuses it as any other; after that, or a Stop,
the agent is told no (`answerNow`), or it waits at its prompt.
Free that lock by a `defer`. A request a panic cuts short waits on its card;
with none shown it is denied, and the task and the agent are told the server
denied it, never a person (`askCut`).

**A request nobody can be asked about is refused at once** (`unasked.go`), never
dropped, and nothing of it is kept to be asked or allowed later: a kept one was
answered for the wrong task or after a Stop. Its task is only marked, and the
poller tells the agent to ask again. A ping's answer must still pass while the
database is away, or the stream is closed.

**Nothing that waits is dropped.** A Stop marks it `not_delivered`: it stays in
the thread, is handed over by nothing, and goes when somebody sends it. Send Now
stops the running turn alone (`EndTurn`), so what waits goes next; cancelling
the task's queued deliveries there lost messages the task then ended without.
Sending a held one only makes it wait again: the hand-over gives it, reading
each again before it goes, so a Stop holds a copy already read. Pushed by the request too, it outran a later Stop, or went twice. No
prompt holds a held one, a follow-up included.

**A completed or rejected task is not approved or rejected again.** The
repository refuses that under the row lock (`DecideTask`, so approve through
`RespondToTask`, never a status write) and closes the waiting permission cards
in the same write (`taskClosed` on the card); their requests are refused. An
allow kept for the agent can still be written after that: read `closedByTask`,
not the status, before handing one out. An answer for a deleted
task is refused, one deleted by another server included (`settleFromCard`).

**A task a person (or the supervisor) rejected or completed, or whose workspace
they archived, is taken from its agent** (`takenBy`: who closed it, never the
status alone). Its turn ends as at Stop and a later request gets no card; other
tasks are untouched, and writing in it wakes the agent. Without cluster mode an
agent on another server stops only at its next request. After its **own**
completion requests are still asked: agents go on working. A close on another
server finds nothing to close there: a rule, allow-all, a card and a question
each read `takenBy` again after they write, and an answer once more, and
allow nothing if it fails. What the close holds back (not delivered, as at Stop) or refuses is settled in the
write itself (an agent's status write, the waiting messages), and only a tool
offered here, never a native agent's, is still asked for.

**An archived workspace is read-only for its agent too**: ask `ps.writable`
before writing a question, a permission card, a memory or an approval, and
before any auto-allow. Refusing a permission request writes nothing and says no
person denied it; a person may still deny or dismiss what was waiting. An
answer goes by `UnarchivedAt`, so it is stamped as it arrives and the card keeps
the time, or a valid allow is refused; an unsaved one stays in `tried`, or the
card goes on saying an allow nobody has.

**Waiting questions close the same way**, as `cancel` with `taskClosed`, and the
waiting `elicit` is answered then, with a `reason`: without one an agent takes it
for a person who did not answer, and reopens the task. The card's write refuses
an answer after that (`CheckClosedQuestion`); never decide it by a read, which
can fail. A site tool's approval is such a question, so a late "allow" would run
the tool.
A question also ends when this instance lets go of the account
(`streamsEnded`), with word to ask again: answers go to another server by then,
and the agent would wait for good.
A deleted workspace goes through
`Manager.Delete`, not `Remove`, which would leave its agent waiting.

**A move cancels what waits, in its write** (`stopWaiting`): permission cards,
questions and pending tool call rows, `taskClosed: "moved"`. The agent asked
works in the workspace the task leaves and is told no, so a task not found there
is never allowed, nor handed an answer (`ErrTaskGone`).

**A move takes it from that agent too** (`requestTask`), but for this server's
own tools: refused, or asked on the moved task, it could take up no other. A
session on a task its agent had completed is on none, not refused.

**A bare rejection over REST tells the agent nothing** (`respondToTask`): a
stale board's Deny would otherwise start a native agent on the rejected task.
Not so for a person's task: the agent that gave it waits for the answer.

A POST whose call is still unanswered sends an SSE comment every 25 s. Keep
it: `elicit` waits up to an hour, and a silent connection is dropped by Bun's
fetch (Claude Code) at five minutes and by proxies sooner. A call that named a
`progressToken` gets a `notifications/progress` instead: Claude Code also
aborts a call with no response or progress for five minutes, and a comment is
neither.

Each 64 KiB written to a stream has a minute (`streamWriteTimeout`), or a client
that stops reading holds every later message to it. Over HTTP/2 the same minute
then goes for the connection (`stallConn`), as a stuck socket holds the stream's
reset too: it is closed once nothing gets out, never for being slow, and one
that carries no agent's stream has no limit, so a paused download goes on. A
`ResponseWriter` wrapper must pass on `SetWriteDeadline` and `FlushError`.

coremcp is stateless and does serve 2026-07-28 — it pushes nothing, so it has
no stream to lose. The two servers differ on purpose; see
[coremcp-and-supervisor.md](coremcp-and-supervisor.md).

## Annotations, and why `Name:` stays first

Every tool on both servers declares annotations, built by
`internal/service/mcphint` so the hints cannot disagree tool to tool. A client
decides from them whether to run something without asking, so `readOnlyHint` on
a tool that writes is worse than no hint at all.

**Keep `Name:` the first field of every `&mcp.Tool{…}` literal.** Three tests
regex the Go source for it — the frontend allow-list parity test and two plugin
doc checks — and all three stop seeing a tool if anything precedes its name.

## The server instructions must stay under 1024 characters

Claude Code keeps only the first 2048 characters of a server's instructions and
cuts the rest without warning; the skills rule once fell past that point. The
instruction test holds the text to 1024, so a new rule still fits: shorten an
old one rather than raise the cap. It cuts each tool description at 2048 bytes
too, and `TestToolDescriptionsFitClaudeCode` holds both servers' tools to that;
pano, with its CLI hint, is the one nearest it.

## A workspace token reaches that workspace and nothing else

A token also works only in the region that minted it (`rgn`; none is the home
region's): regions may share keys, and their ids can collide. Read every new
kind through `tokenService.validate`, and answer `auth.ErrOtherRegion` with its
own text, which names the right URL, not with a challenge. A region with no
known URL is `ErrUnknownRegion`, which is challenged like any bad token.

The workspace MCP endpoint takes only `[<workspace>, access]` tokens, because
every token shares one signing secret and only the audience scopes it. A task ID
comes from the agent, and the database checks only that the task exists, so
every agent write to a task goes through `Controller.task` (`controller/agenttask`) first. Without
it, any workspace's token could post into any task.

A token names its workspace twice, in `wid` and in the audience, and one where
they disagree is refused while it is parsed. Keep both: an instance still on
older code during a rolling deploy reads only the audience. Read it with
`auth.WorkspaceOf`, which also takes tokens minted before `wid`; it answers for
a supervisor launch token too, so still check the token's type.

## An agent's requests are counted by its token, not its address

`middleware/callingagent` reads the token before both throttles: many agents
share one address, with their person's browser. It takes only a token with an
agent's audience, as an OAuth client id is signed with the same key and anybody
may register one. It reads no database and asks no add-on, since it runs before
the flood guard can block. It runs only with the rate limiter on, or nothing
would limit all agents of one person, and only on the routes that read an agent's token: on any
other URL an added `?token=` would lift its address's limit. A new agent
endpoint joins its list. CoreMCP answers every free path of its own hosts, so
it asks the mux rather than compare paths. An agent is keyed by person and workspace: by workspace
alone, teammates' agents there would share what each had.

## `/mcp/workspace` is one URL for every workspace

The token alone names the workspace (`handler/mcp/static.go`).

- **Never read a workspace's id from the path or the host**: "workspace" itself
  reads as base62. Workspaces had URLs of their own once; `/mcp/{id}` and
  `{id}.mcp.{domain}` answer 410 naming the new one, so an agent still on one
  says why it stopped. Left to a catch-all or an `allowedHosts` wildcard, they
  would reach the supervisor instead.
- **It is registered on the `mcp.` host by name too**, as are the 410 and
  `/api/acp/v1`, which acp-gateway dials at its MCP URL's origin. A pattern with
  a host beats one without, so CoreMCP's catch-all there would take them.
- **A supervisor token gets a 403 naming `/mcp`, not the 401 challenge**, which
  would send the client to sign in again for the wrong URL. A token whose
  workspace is gone does get the challenge: a bare 403 would leave the client
  stuck, never offered the picker again.
- **A browser gets a page, by `mcppage.Wants`, the same rule as `/mcp`'s**: a
  GET or HEAD with no token that asks for neither JSON nor an event stream. MCP
  clients send both, so they keep the 401 challenge; change the rule in one place.
- The trailing slash is `/{$}`: a subtree pattern conflicts with
  `/mcp/{workspaceID}/{rest...}` and panics at start.

## A tool's error answer is made by `toolError`, from the error itself

The database's own words name the server's insides; `toolError` keeps them to
the log (`dberr.Public`). Hand it the error, wrapped with `%w`, never `%v` or
`err.Error()`, or it cannot tell.

## Workspace memory

`memory.load` / `memory.save` (`memory.go`) give agents notes that outlive a task.

- Stored in `memories`, keyed per **(workspace owner, workspace, name)** — it is
  the *workspace's* memory, so every agent working there shares it. Keying it to
  the connecting client would make it per-agent memory wearing a workspace's
  name.
- **A save carries the version its agent loaded**, and no version only creates.
  Agents sharing a workspace read, edit and save the same `memory.md`; letting a
  save without a version overwrite would bring back the lost-learnings race.
- **A save writes its workspace's row, unchanged, before the memory.** An agent
  outlives its workspace, and without it a late save leaves a memory nobody can
  see or delete. A lock alone is missed by the emptying of an account.
- **Every start deletes the memories whose workspace has no row**, but those
  under an id `workspace_id_resets` names. A change of a workspace's id must move
  them and be recorded there in one transaction, or they are lost.
- `memory.md` is the default for both tools and is meant to stay an index of the
  other named memories, linking them as `memory://<name>`. The server
  instructions tell connecting agents to load it first.
- **Names are canonicalised at the tool boundary**: trimmed, lowercased, and
  then required to match `^[a-z0-9]+(-[a-z0-9]+)*\.md$`. So `MEMORY.md`,
  `Memory.md` and `memory.md` are one memory rather than three. Folding here
  rather than in a query is deliberate — `=` is case-sensitive by default on
  both SQLite and Postgres and a `NOCASE` collation does not port between them,
  so one stored spelling is what makes the unique key behave the same on either.
  The strict shape is also what lets `memory://<name>` be parsed as a URL at
  all: a name with a space in it is not one.
- **Limits are enforced at the tool boundary**: `memory.maxFileSize` bytes of UTF-8
  per memory (16 KiB by default) and 32 characters per name, both refused rather
  than truncated — an agent told its memory is too large can split it, while one
  silently cut in half cannot know to. The repository also refuses anything over
  128 KiB, so no setting can grow a memory past that, and the server will not start
  with one above it.
- A `memory.load` miss is **not** an error: every agent's first call on a fresh
  workspace misses, and answering with an error teaches agents to stop asking.

## A scheduled run is made once, however many instances tick

Every backend instance runs the scheduler. A recurring run is created at its
scheduled minute, not the clock's, so `idx_tasks_cron_run` (parent_id,
created_at) admits one. A one-time run is the template itself, started only
while it is still `cron` on the schedule it was read with, so a new time given
meanwhile stays. Undo either and every instance spawns the run.

**One-time means one minute of one date** (`schedule.OneTime`, mirrored in
`useCron.js`): a looser test takes `0 9 1 */3 *` for one-time and runs it once.

**`cron_due_at` is how a missed minute is known**, so only the scheduler and a
schedule change write it, without moving `updated_at`: a repeating schedule
written since it was due is not made up.

## CRUD task controller (`backend/internal/controller/crud/task.go`)

- Cron validation also lives here for the REST API path (same rules).
- **Only `schedule.Parse` calls the cron library**, which panics on a time zone
  with no fields (`TZ=`): a second caller ends a request, or the scheduler's
  whole minute. Every refusal is a `schedule.ErrInvalid`, a 400 with its text.
- `agenttask.CheckStatusChange` is the one status rule, the web's and the
  agent's: only `notstarted`, `ongoing`, `completed`, `rejected`, `cron` and
  `blocked`, in any case, and a scheduled task stays `cron`. It returns the
  status to store: compare that, never what was sent.
- **`paused` is a status of its own, not a column beside `cron`**, since an
  older server starts what says `cron` or `notstarted`. `updateTask` refuses to
  move one; only `StartPausedTasks` does. The REST lists and counts answer it
  under `cron` or `notstarted` (`TaskFilter.WithPaused`), or an older app would
  lose it.
- **Whose work a task is (`made_for_user_id`, `changed_for_user_id`) is not who
  created it** (`created_by_user_id`, empty for an agent). It comes from the
  context: the person of the request, or those of the task the calling agent is
  on; a trigger or step brings its own. A new door calls `entity.WithPerson` or,
  for an agent, `entity.WithTokensPerson` and `entity.WithAgentAt`, or its tasks
  are nobody's and never pause. Whoever is still there and changes what somebody
  gone made takes it over, or all that comes of it stays paused.
- **A blank title becomes `Untitled` here**, for the web form, whose browser then
  names it. Every other caller — both MCP servers, WebMCP, Slack — must refuse a
  blank title itself before calling `CreateTask`, or agents get `Untitled` tasks.

## `StartPoller` is not the only thing that pushes a task's first message

`createTask` and `updateTaskAssignee` in `handler/api/task.go` push a new or
reassigned task immediately when nothing else is running, rather than waiting
for `StartPoller`'s next tick. Both must call `PrepareTerminalForTask` before
`SendChannelNotification`, exactly like the poller does — clear after, and the
clear wipes the task text the agent was just handed.

**Mark a connect offer and a creation push with `WithTaskOffer`**: a native link
holding one drops the next that asks the same, which would run as a second turn
after a Stop. One that asks something else is taken.

**A pending task must never be able to hide the ones behind it.** The handler
holds a push back only when the agent is already running a task — an agent
works on one task at a time — never because another task is merely queued,
and the poller moves on to a different pending task each tick instead of
always offering the oldest. With both rules reversed, one task the agent ignored blocked every task
created after it, permanently and silently: the handler skipped them and the
poller re-offered the stuck one forever, which acp-gateway then dropped as a
repeat.

**A task assigned to the human is pushed to no agent**: `SendChannelNotification`
drops it, since every reply path (web, `/reply`, cards, Slack, follow-ups) ends
there; checking in each caller left most of them pushing. **Nor does a
message change its status**, whoever posts it: only a person does, by hand
(`resumedByMessage`, and the agent's reply in `agenttask`).

**Whether a message resumes a blocked task is decided by the row as the write
holds it** (`ResumeIfBlocked`), or one blocked meanwhile stays blocked.

**A task that names its agent (`Task.AgentID`) goes to that agent alone**, a
link or MCP client matching by the id it was started as or the name it gave
(`runsAgent`); the poller passes over it while that agent is absent rather
than hand it to another. Taking up a task that names none names the agent that
took it (`nameTaskAgent`), so its follow-ups go back there, by the id it was
started as (`launchName`): the page starts a stopped task agent by that name,
and a self-reported name is nothing a launch can start. An *ongoing* agent task whose
agent is no longer attached, and that no link or session still holds (a
reconnect), is renamed to one that is as a message is pushed (`takeOverTask`):
the human switched agents, and a reply to the one that left reached nobody.
The push then follows what the task names, read back. A not started task still
waits for its agent.

**Each agent is a lane of its own, and the poller, REST create and fork ask
one rule** (`roomFor`, `HasRoomFor`): an agent is busy while a task naming it
is ongoing, and an ongoing task naming none is held against every agent. With
several agents attached, a task naming none is named to one free agent as it
is pushed (`claimUnnamed`); offered to all, two would start it. Only a not
started task is claimed: an ongoing one is some agent's, even unnamed, and a
claimed follow-up would rename it for good. Only agent tasks hold a lane, as
the poller counts them; a fork asks for its source's agent (`HasRoomForFork`).
With one agent the workspace is one lane, as before.

**Creating or closing another task never moves an MCP session off its open one**
(`session_tasks.go`): permission requests name no task, and would show up where
nobody works. A reply in another open task of its agent does move it.

**Where a request is shown may be a guess; what allow-all answers is not**
(`allowsAll`), or one task's setting approves another's commands. Never let it
answer for a task assigned to the human, nor, once given back, for a card from
before that (`GivenBackAt`).

**A command that names no task is allowed only if every task it may be for
allows it** (`eachAllows`), read from the tasks' rows and the clock, never from
who was on what: each ongoing one of the agent's or naming none, and what it
left within `leftoverFor` of the question: blocked, closed, handed on, moved.
With nothing ongoing its blocked ones always count.

**What no row tells is in `handNotes`, written by `noteHands` alone**: the not
started tasks given to any session here (for a while after a start each one that
may have been counts), and when a task that does not allow all was deleted or
moved away. `TaskGoing` notes that before the write, or what waits because of the
task is allowed in between. A task read by its id may only be looked at: that
gives it a say, never takes another's (`taskRead`). Accepted gaps: a command left running longer than
`leftoverFor`, and a restart just after a delete or a move.

**A reply records its writer's agent, model and level as IDs, from the
context** (`withTaskAgent`, `CreateMessage`); only the task read and the
reply's own events name them (`MessageWriters`). The page keeps a reply's
names when a payload has none (`keepWriters`), so a publisher that skips the
lookup blanks nothing.
A call from agentrq-ws (`cliClientName`) is the task's own agent's, never
"agentrq-ws": the agent runs it to act for itself.

**A handoff makes the task new to the next agent** (`HandOffTask`): it names
the agent, puts the task back to `notstarted` and forgets the kept session,
and the old link its live one (`ReleaseTask`), so the agent gets the ordinary
not started hand-off and reads the thread with `task get`. Never resume or pass a transcript: another agent cannot take the
session up, and the one handed back to starts afresh. On the page, another
agent picked on the task's chip is only staged (`staged`); Send hands off
(`sendHandoff`), never queued behind the old agent's turn, which it stops.

**Ask the database the question you actually have.** Both push paths used to
list the workspace unfiltered to look at one or two statuses, which fetches a
hundred whole tasks — bodies, responses, a JSON unmarshal of every attachment —
and, worse, takes the hundred *most recent*, so an older ongoing or pending
task falls outside the window and is simply not seen.

**The push repeats and the clear does not.** A pending task is offered again on
every tick until the agent moves it to `ongoing`, because a push is the only
thing that starts an idle agent (a gateway asks for work itself only when a
task finishes) and a push made while nothing was
attached reaches nobody, silently. Recording the push instead — which is what
`MarkTaskPushed` used to do — turned a task created at that moment into one
that never arrived at all. The `/clear` is the half that must not repeat, and
`prepareTerminalFor` remembers it per task, only once it has actually gone out.
A task naming Claude Code's model or level gets `/model` and `/effort` typed
there too, after the clear: Claude Code in a terminal is one session for every
task, so this is the only way a task's choice reaches it.
It goes out only with a task going to Claude Code (`goesToClaudeCode`), the
one agent it reaches: typed for another agent's task, it wipes whatever
Claude Code is doing.


## An agent rewrites a body only before the task starts

`task.updateBody`, on both servers (`agenttask.UpdateBody`,
`crud.UpdateTaskBody`), is refused unless the task is `notstarted`
(`entity.ErrTaskStarted`): once taken up, the body is the brief its agent
works from.

## Waiting for a person

A task waits while it is open and holds a pending approval, or a pending
question within its deadline, **however many messages came after**: asking only
the newest message hid it as soon as anybody wrote. One rule in three places:
`data/card` (Go), `pending_card.go` (SQL: Pending on Me, counts, lists,
`awaitingReply`) and `useWaiting.js` (web). The SQL starts with
`idx_messages_pending`'s condition word for word, or every message is read.

Postgres builds that index `CONCURRENTLY`, after the migration lock: inside it,
the build and a second starting server wait for each other, and a plain
`CREATE INDEX` stops an older server's writes. No event says a deadline passed:
the web app's `expiries` reruns the lists and fetches the counts again.

## Status history is written by the repository

`task_state_transitions` gets a row from `CreateTask`, `CreateTaskWithMessages`
and `UpdateTask`, in the same transaction as the task — so change a status only
through those, never with a column `Update`, or the change leaves no history.
`needsinput` (code 7) is a state of the history only, synced from pending
questions in `CreateMessage`/`UpdateMessageMetadata`; never make it a task
status, since the poller and every count read the status.

**A status email or push goes out only for a task update whose event carries
`StatusChanged`**, copied from the row the write returned: a new status write
that leaves it off tells nobody.

**What tells people of an event reads through `noticerepo`** (email, push,
Slack, add-on events), with `noticerepo.Event`'s context: it is told once, so a
read lost with its connection is a notice nobody gets. Never that context for a
request: Slack repeats one it waits 3 s for.

**A question nobody waits for must not stay pending**, or its buttons can only
fail and the task needs input for good. `askHuman` closes it however the wait
ends: also when the caller's connection drops (`mcp.CallerGone`, since a call's
context outlives its POST) and when the server shuts down (`CloseQuestions`).
A new wait on the human must watch both. An answer that finds no waiter closes it only past its `expiresAt`, since
until then the agent may be waiting on another instance.


## Only a person's session opens the REST API

Every token is signed with one secret, so its audience is the only thing that
scopes it. REST and every other `at` cookie check use `ValidateSessionToken`,
which takes only `actor:human`. Never let someone in with bare `ValidateToken`:
an agent's workspace token sent as the cookie would open the whole account.

## OAuth: being signed in is not consent

Both servers' `/oauth2/authorize` issue a code only from `oauthconsent.Serve`,
after Allow, and `Serve` re-checks the redirect_uri itself rather than trust
its caller. The page is backend-rendered so no WebMCP tool can press Allow,
and every value on it is validated first (`auth.ValidateDisplayName`, ASCII
hosts), not cleaned at display. A workspace's name is cut to fit and loses
its invisible joiners before that, so an ordinary name is not refused.

On `/mcp/workspace` the person picks the workspace on the page
(`handler/mcp/static_oauth.go`). It offers only what `CheckWorkspaceAccess`
allows: a team share lets teammates read, never act as the agent. The pick is
checked against the list, then for access again, and none is preselected
unless there is one. The token endpoint mints only for the workspace in the
code or refresh token (`auth.WorkspaceOf`, which also refuses a supervisor's),
never one the request names.

The workspace server has one scope, `mcp`, and grants it whatever was asked
for: refusing an unknown scope breaks clients that send `openid` or
`offline_access` unasked. The supervisor's has two, `supervisor-mcp` and
`supervisor-mcp:read`, chosen by the person on the page; a scope asked for only
sets the choice the page opens with, and is never refused either.

PKCE is S256 only and optional: a code issued without a challenge is redeemed
without a verifier, so clients that never sent PKCE keep signing in.

A code is redeemed once, on any instance: `RedeemOAuthCode` writes its `jti` to
a shared table, after every other check, so a refused request does not spend it.

A signed-out person goes to the app's `/login` (`oauthconsent.LoginURL`), never
a provider's login route: that one provider would be their only way in, which
locks out GitHub and root-token accounts.

The REST API's OAuth (`handler/mcp/api_oauth.go`) is there only with an add-on's
`Authn.Apps` and one that decides. Its clients must register and must send
PKCE: unlike the two servers above it has no older clients to keep. A new field
of a task that names something else goes in `refuseAppLink`'s check, or an app
reaches outside the workspaces it was let into.

`/auth.md` (`handler/authmd`) describes both servers' OAuth for agents; change
it with any endpoint, grant or scope. It has no `agent_auth` block, and the
metadata has none either, until agents can really self-register: advertising
a flow we don't serve sends every agent that trusts it to a 404.
It and `robots.txt` are public on the `mcp.` host too, which answers every
other path but `/mcp/…` and `/api/acp/v1` with the supervisor endpoint, so a new
public file there needs its own route.

## A task reaches the agent without its title

A title may be `Untitled` or written by a browser's local model, so every
message that hands a task to an agent names it by ID and body only; a new
delivery path must too, or the agent takes a guessed title for the brief.

## An agent reads a message's metadata as stored

`task get` passes each message's metadata on byte for byte, from the entity's
`MetadataJSON`. Encoding `Metadata` again reorders its keys, which agents see.

## A follow-up goes before the body, on every hand-off

The supervisor's `task.followUp` is a human message marked `{"followUp":true}`
(never a `type`, which drops it from the conversation). The poller's push and
`task get` put every follow-up after the task's ID, before its body; a new
delivery path must too, through `Brief`, or a reopened task is redone from its
body alone, and one handed to another agent without the note written with it.

So do the person's messages since the agent's last word (`newMessagesIn`), when a
task is to be started again: without them in the first hand-over the agent does
the finished task again before they arrive. They go by the conversation, not only
by what waits: one sent to a queued task never waits, and an offer is repeated
after the first has been confirmed.

**A message to a task not started is never pushed alone** (`offers.go`, from
`SendChannelNotification`, so for every path). Its agent would know nothing else
of the task, and get the rest in the middle of its work. The whole task is offered
in its place, at once if the agent is free; only once the agent has that offer
does a message follow it by itself. A push of a whole task carries no
`WithMessages`, or `offering` beside it, or it is taken for such a message.

## A not started task comes with the steps to start it

Every hand-off of a not started task (the pushes, the reassign push, Slack and
`task get` with no ID) puts `taskinstruction.Start` after its ID: the exact
`updateStatus` and `get` calls, with the real ID, both ways to fetch an
attachment (`getAttachment` answers base64 on local storage; `agentrq-ws`
needs npx), then
`workspace` get and `memory` load, the `updateStatus` call that completes
it, and a real `help` call to use instead of guessing a tool's inputs. Without them agents started late and never read the task's messages; a
new delivery path must add it too.

## The workspace's notes go with the task, never in it

A workspace's `selfLearningLoopNote` is appended to a task's body only when the
agent is handed it (`AgentTaskBody`: every push, the reassign push included,
and `task get` while the task is `notstarted`) and is never stored in it.
Stored, it was repeated in every read of every task, by supervisors and agents
alike. `AgentTaskBody` also records which note was sent (`agent_notes`, one row
per account per text; `Task.AgentNoteID`), and only the single-task read returns
it, as `agentNote`, for the task page. A new delivery path must go through
`AgentTaskBody` (Slack does, via the manager), or its agent never sees the note
and the page never learns it was sent.
