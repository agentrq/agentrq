# Workspace forks

A fork is a second workspace made from an existing one, so that a second agent can work on some of its tasks in parallel. The fork has its own task queue and its own agent. Its agent is never given the parent's tasks, and the parent's agent is never given the fork's, but each can [read them by ID](#reading-each-others-tasks). When the fork's work is done, you merge it back and its tasks return to the parent.

A fork is a **workspace fork**, not a git fork. It forks the AgentRQ workspace. What happens to your files is described in [The fork's folder](#the-forks-folder) below.

## Forking a workspace

There are three ways to make a fork:

- **Fork workspace**: right-click a workspace in the sidebar, or use its **⋯** button, and choose **Fork workspace**. Give the fork a name, or keep the one suggested, the next number after the forks you have: `<parent>-fork001`, then `<parent>-fork002`, and so on. A fork made by an agent with no name is still `<parent>-fork`. Fork names are kebab-case, like workspace names.
- **New task**: in the new task form, the fork icon beside **Agent / Human** says which of the workspace's agents takes the task, with what each is on. Choose **New fork** there, and the fork is made as you send the task.
- **Spin up**: on a task row or a kanban card, choose **Spin up**, next to **Edit**. In one step it makes a fork named after the task, moves the task into it and launches an agent there. If one of those steps fails, it tells you which. It is not offered on a task an agent has already started.

Forks appear under their parent in the sidebar, each named by the task it is on, else by its next task not started, else by the last one it completed, or by its own name when it has none of these. The parent says how many of its agents are working, and its arrow folds the forks away. Workspaces with an agent online, their own or a fork's, come above the offline ones, and so do the forks under each; both parts are in order of name, and the supervisor stays first. The parent's page and board list the forks' tasks with its own, each with its fork's name; a fork has no list of its own. In the desktop app on macOS, the title bar also shows the open workspace and its forks as tabs, each with its status dot; click a tab to switch to it. To give a fork more work, move tasks into it with **Move**, one or several at a time. The Move dialog lists forks under their parent. To write a new one for it, open the fork's **⋯** menu in the sidebar and choose **New task**: the new task form opens with that fork already picked. **Open terminal** in the same menu opens the terminal of the fork's agent, whether or not it is on a task. While the agent is offline, **Start agent** is there instead, and opens the page that starts it. An agent you started outside AgentRQ has no terminal to open, so the item is greyed out.

You can fork any active workspace, with two exceptions: a fork cannot be forked again, and neither can an archived workspace.

## What a fork shares with its parent

| | |
|---|---|
| Memory (`memory.md` and the rest) | Shared. Whatever either agent saves, both read |
| Skills turned on in the parent | Shared: the fork uses the parent's switches |
| Websites shared from the Chrome extension | Shared |
| Attachments | Shared storage, so an attachment still opens after its task moves between the two |
| Notifications, auto-allowed tools, allow-all-commands, clear-context default, self-learning note, message send delay | Inherited. Change them on the parent, and every fork follows. A fork's settings page shows them read-only |
| Analytics | The parent's: what happens in a fork counts for its parent, and a fork has no numbers of its own |
| Name, icon, description | The fork's own |
| Tasks, queue, agent, MCP token | The fork's own |

### Reading each other's tasks

An agent in a fork can read a task of the parent, or of any of the parent's other forks, when it has the task's ID, and the parent's agent can read its forks' tasks the same way. Put the ID in a task's description or a message, and the agent gets that task's description, conversation and attachments. It is read only: the agent cannot reply to the task, change it or start it, and the answer names the workspace the task is in.

### Forking the supervisor

A fork of the `supervisor` workspace is a supervisor too: its agent works across every workspace on the account, as the supervisor's does. What it does is recorded as the fork's, and the tasks it creates in other workspaces are its own to follow up. A fork of any other workspace is not a supervisor, whatever you name it.

The fork's agent has a token of its own for the account-wide server. It stops working when the fork is merged, and the tasks the fork created in other workspaces become the supervisor's to follow up. A fork's agent cannot merge its own fork, because the merge stops it.

## The fork's folder

A fork's agent runs in a folder of its own, which `agentrqd` makes the first time the fork is launched:

- If the parent's folder is inside a git repository, the fork gets a **git worktree** on a new branch, `agentrq/fork-<fork id>`.
- Otherwise the fork gets a **copy** of the parent's folder.

Either way, the fork's folder also gets the parent's `.mcp.json` and `.claude` folder, which a worktree would otherwise leave behind when they are not committed. The AgentRQ servers that hold the parent's token are taken out of the copied `.mcp.json`, so the fork's agent connects only as the fork; the rest of the servers are kept. Files the worktree already has are not overwritten, `.claude/worktrees` is not copied, and neither is your home folder's `~/.claude`.

The folder is at `~/.agentrq/forks/<fork id>` on that machine (`agentrqd serve --forks-dir <path>` puts forks elsewhere, such as on another drive), and the fork's settings page shows its path. The fork's terminal opens with how the folder was made (the `git worktree add` command, the copy, or that an existing folder was reused) and then the command its agent was started with. The parent must have a working directory set, because that is where the fork's folder is made from.

Cursor and Gemini work only in folders you have trusted, and a fork's folder is a new one to them. If you have trusted the parent's folder, `agentrqd` trusts the fork's too each time it starts the fork, and says so in the fork's terminal. If you have not, open the agent once in the parent's folder, choose to trust it, and start the fork again. A fork whose folder was made while the parent had another folder is not trusted this way: remove the fork's folder so it is made again, or open the agent once in it and trust it.

Claude Code asks whether you trust a folder in its terminal. In a fork's folder `agentrqd` answers yes for you, as it does with the development-channels warning, and it approves the servers in the fork's `.mcp.json` by name, so the agent starts without waiting for anybody. An MCP server you turned off in Claude Code stays off. When the fork is a git worktree, Claude Code's yes is for the whole repository, so the parent's folder counts as trusted too. In any folder that is not a fork's, the question is still yours.

To run a fork, the machine needs `agentrqd` 0.9.3 or newer, the first release that makes fork folders. On an older one, the launch is refused with "update agentrqd on this machine to run a fork (it needs 0.9.3 or newer)". If the parent's repository commits its own `.mcp.json` with an AgentRQ workspace entry, a worktree would inherit that entry and point the fork's agent at the parent, so that launch is refused too, with a message naming the file.

## Writing in a finished or blocked task while the agent is busy

An agent works on one task at a time. When you write in a completed, rejected or blocked task while its agent is on another one, AgentRQ gives the task a fork of its own: it forks the workspace, starts the same agent there, on the same machine and with the same model and settings, and moves the task into the fork. The agent gets the task, with your message, as soon as it connects. The task that was already under way carries on. An open task page follows the task into the fork. The same goes for a button on a card and a reply from Slack.

The fork is named after the task. If the task is in a fork already, the new one is made from the same parent. Nothing is forked while the task's own agent is free, for example in a workspace that runs several.

When a fork cannot run, none is made, and the task waits its turn as **not started** in the workspace it is in. That is so when the agent was started outside AgentRQ, its machine is offline or runs an `agentrqd` older than 0.9.3, the workspace has no working directory, or a limit on new workspaces or running agents is reached.

## Merging a fork back

Right-click the fork and choose **Merge into `<parent>`**. A merge:

1. stops the fork's agent, if it is running, and waits until its machine says it has stopped;
2. moves every task in the fork to the parent, with its whole thread and attachments;
3. removes the fork.

A merge is refused while any task in the fork is unfinished, that is, in any status other than `completed` or `rejected`. The menu item is disabled and says how many tasks are unfinished. A scheduled (`cron`) task does not hold a merge up: it moves back to the parent and keeps its schedule. A merge is also refused if the fork's agent is on a machine that is offline, because the agent cannot be stopped from here.

A merge leaves the fork's files alone unless you ask otherwise. The worktree or copy stays where it is, and the merge dialog shows its path, so you can merge its branch, copy files out of it, or delete it yourself.

To have the merge delete the folder too, tick **Delete the fork's folder on the machine** in the merge dialog. `agentrqd` removes the worktree or the copy and keeps the git branch, so the fork's commits are not lost. Uncommitted changes in the folder go with it. The merge is refused, before anything moves, if a machine that ran the fork is offline or runs an `agentrqd` that cannot delete the folder yet; merge without the box ticked, or bring the machine back. A fork last launched before AgentRQ kept a record of its machines is refused too, because nothing says where its folder is; merge it without the box ticked and delete the folder by hand.

To merge several at once, open the parent's **⋯** menu in the sidebar and choose **Merge forks**. It merges every inactive fork: one whose agent is offline and whose tasks are all `completed` or `rejected`. The dialog lists them first, and the other forks are left alone; with no inactive fork the item is greyed out. Tick **Delete the forks' folders on the machine** to have their folders deleted too. Here a folder that cannot be deleted does not hold the merge up: that fork is merged, its folder stays in `~/.agentrq/forks` on its machine for you to delete, and you are told how many were kept. A fork that cannot be merged is named, and the rest are still merged.

A fork cannot be deleted or archived. Merging is the only way to remove it, so its tasks are never lost with it. For the same reason, a workspace that has forks cannot be deleted or archived until they are merged.

## From an agent

The account-wide supervisor server has two tools for forks:

| Tool | What it does |
|---|---|
| `workspace.fork` | `{workspaceId, name?}`. Makes a fork and returns it, with its `forkOfId` |
| `workspace.mergeFork` | `{workspaceId, deleteFolder?}`. Merges a fork back, stopping its agent first, and returns `{parentId, movedTasks}`. `deleteFolder` also deletes the fork's folder on its machine |

`workspace.list` and `workspace.get` show a fork's `forkOfId`. A browser agent driving the web app has the same two tools over [WebMCP](WEBMCP.md).
