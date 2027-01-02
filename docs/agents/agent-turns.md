# A turn ends at the usage footer, not at a reply

> Read before changing the task composer, the native ACP turn handling (`controller/acpv1`), or anything that decides whether an agent is busy.

Native ACP gives a task one session and a session one turn at a time, and
chains a second delivery behind the first (`runTurn` in `controller/acpv1`).
A message posted while the agent is working is therefore queued there,
not read — so the composer does not post it. Mid-turn, Send holds the message
in the browser instead (`useQueuedMessages.js`, kept in `localStorage`), where
it stays editable, and Stop appears alongside Send rather than replacing it.

**The queue leaves one message per turn, head first.** Sending the rest
alongside it would chain them behind the turn it starts, and would take away
the point of queuing: a message still waiting is still editable.

**A message leaves the queue only once the server has it**, one sent at once
too, or a failed send loses it. An answer can be lost and browsers repeat a
POST, so never send a message again under another `clientKey` or answer a known
one with an error. Queued messages go in the order written.

**Each queued message has a `localStorage` key of its own**, never a list they
share: tabs see each other's writes late, so one that wrote a list back dropped
the message another tab had just added.

**A message counting down for the send delay is in the queue too, held**, or
closing its tab loses it. Opened again, the task shows it and waits for Send
Now: the person may have closed the tab to take it back. It keeps one key from
the start, so two tabs cannot send it twice.

Which makes "when does a turn end" load-bearing — it is also when the next
queued message is sent — and the obvious answer is wrong. **A reply does not
end a turn.** The server's own instructions tell agents to report progress with
`task.reply` every few steps, so a reply arriving is usually the agent talking while
it works; taking one as the end posts a queued message into the running turn,
which is the bug this exists to fix.

What ends a turn is the **usage footer**. The native engine posts it at the
end of every delivery (`markTurnEnd` in `controller/acpv1`), after the reply
and any note — a turn cancelled by Stop, or skipped by one, included — and
empty when the agent reports no usage, which draws no ring. **Every way a turn
ends must post it**: a turn with nothing to end it locked the composer (#1347)
and left the working banner on (#1350).

The server keeps one footer per task and revises it in place, so its place in
the list is where it was first written. Its `reportedAt` is what says a
revision came after the person's last message.

**A turn can start with no message from the person** — the task handed over,
a status check, a cut turn carried on — so the native engine also marks every
turn's start on the footer (`turnStartedAt`), and the turn's end clears it.
While the latest footer is marked, the agent is working whatever was said
last; without the mark the composer took such a turn for idle and posted into
it, and the message waited on the server, unseen by the agent, until the turn
ended. A message held for the send delay when such a turn starts goes into the
queue. The poller never offers a task a link already has a turn for: offered
again before it went ongoing, the agent ran it twice.

**Send Now on a queued message never posts it mid-turn.** It moves the message
to the head and stops the turn, and the turn's end sends it. Posted at once, the
engine chains it behind the cancelled turn, and that turn's end then sends the
next queued message into it. It asks `/end-turn`, so what already waits on the
server runs first: a flag on `/stop` is read as a Stop by an older server.

**Stop holds the queue before it asks the server** (`hold`), or the turn's end
it causes sends the head at once. A held message goes only by its own Send Now.
It is released only on a refusal (4xx): with the answer lost, the turn may well
have been stopped. It is marked `refused` too, for a tab of an earlier release.
Held by two Stops, a message is let go by neither, and the site tool's Stop
holds through the same `stopHoldingQueued`.

The classic gateway sends the footer only when the agent reported usage, and
ends an early stop with a note instead, so its notes end a turn too
(`STOP_REASON_NOTE`). For a task that has never seen a footer — and only then
— a plain reply is taken as the end. **Never where the workspace says
`agentEndsTurns`** (only native links attached): there a first turn's progress
reply released the composer, and the message sent then waited on the server
behind the turn until a Stop dropped it. `agent.agents` carries it and
`supportsStop` live: read at page load only, an agent arriving later left them
stale. The rule lives in `useAgentTurn.js`, with the cases as tests.

A queue also has no turn-end to wait for if the turn finished while the page
was closed, so the task view sends its head once after loading too; that send
starts a turn, and the rest follow it as usual.

Everything is gated on `agentSupportsStop`: Claude Code speaking MCP directly
does not chain turns and cannot be stopped, so there is nothing to queue
behind and Send posts immediately, as it always has.

