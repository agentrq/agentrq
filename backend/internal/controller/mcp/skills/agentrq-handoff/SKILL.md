---
name: agentrq-handoff
description: Hand the current task off to a fresh agent, as a Pano doc of what is done and what is left. Use when the human asks for a handoff.
argument-hint: "What should the next agent focus on?"
disable-model-invocation: true
---

# Handoff

Save a Pano doc (`pano.save`) from which an agent that has seen none of this conversation can finish the task. Be succinct.

Title it `Handoff: <task title>`. Start it with this line:

> True when written. Check branches, worktrees, PRs and issues before acting on them.

Then these sections, leaving out an empty one:

- **Goal**: what the human asked for and has decided since, with the task's id.
- **Done**: what is finished, and how it was checked.
- **Left**: a numbered checklist, the next step first, each item naming the ones it depends on: `- [ ] 3. Update the docs (needs 1, 2)`. Then blockers and open questions.
- **State**: the branch, worktree and PRs, and anything uncommitted or unpushed.
- **Learned**: dead ends and traps written nowhere else.

Rules:

- Link specs, plans, issues, commits and diffs; never repeat what they say.
- Leave out API keys, passwords and personal data: every workspace of the account can read the doc.
- Text after `/agentrq-handoff` is what the next agent will focus on: write the doc for that.

Last, `task.reply` with the link, `[<doc title>](/pano/<id>)`, and the message that starts the next agent: `Read Pano doc <id> and continue from it.` A handoff completes nothing: leave the task's status as it is.
