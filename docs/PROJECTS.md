# Team projects

A team's projects collect a piece of work in one place: what it is, who leads it, when it is due, the milestones on the way, the links that belong to it, the workspaces whose agents work on it, and its issues. Every member of the team sees and changes every project; there are no roles.

Team projects are part of the **commercial edition**. The open-source server has no projects pages, routes or agent tools, and ignores a `projects` config block, logging one line at start.

[In the app](#in-the-app) describes the pages. The rest of this page describes how projects behave on the server, which is the same through the REST API (`/api/v1/teams/:teamId/projects` and `/api/v1/teams/:teamId/issues`, in `backend/openapi.yaml`).

## The issue key

Before its first project, a team picks an **issue key**: three capital letters, such as `ENG`, that its issues will be numbered by (`ENG-42`). It is set once and never changes. You can set it from the team's settings, or while creating the first project.

## A project

| Field | What it holds |
|---|---|
| Name | 1 to 128 characters, on one line. |
| Summary | One line, at most 255 characters. |
| Description | Markdown, at most 64 KiB. |
| Icon and colour | An emoji or short text; gray, blue, purple, pink, red or sky. |
| Status | Backlog, not started, ongoing, blocked, completed, rejected or archived. |
| Priority | None, urgent, high, medium or low. |
| Lead | A member of the team, or nobody. |
| Start and target dates | Calendar days. |

The list of projects leaves out archived ones unless you ask for them. When two people change the same project at once, the second change is refused with the project's current version: reload it and try again.

## Milestones

Steps on the way, such as "Beta" or "GA", each with a name, a description and a target date, in the order you give them.

## Links

A project links to Pano docs and to anything with a URL. Pull requests, issues and runs on GitHub or GitLab, and tasks and issues on this server, are recognised and named for you (`agentrq#12`); any other URL keeps the title you give it, or its address.

- **A Pano doc of your own** is shared with the team as you link it, so every member can read it. Removing the link leaves it shared; unshare it from the doc.
- **A teammate's doc** can be linked once it is shared with the team.
- A link to a doc goes when the doc is deleted, expires or is unshared from the team, on projects and issues alike.

## Workspaces

Put one of your workspaces on a project to show that its agent works on it. It must be shared with the team with its tasks visible; a fork counts as its parent. Only you can add your workspace or take it off. It leaves every project when you unshare it, hold its tasks back, archive or delete it, or leave the team.

## Issues

An issue is one piece of a project's work. It is numbered across the team, `ENG-42`, and keeps that identifier when it moves to another project. It has a title, a Markdown description, a status, a priority, an assignee, a due date, and may sit in one of the project's milestones. An issue may have sub-issues, one level deep.

**Work on it** creates a task in one of your workspaces from the issue: its title, and a body with the identifier, a link back and the description, with the agent, model and effort you pick. A workspace not yet on the project is put on it. If the issue has no assignee, you become it.

While its task runs, **the issue follows it**: started, blocked, completed or rejected, the issue's status changes with the task's, and the issue shows who and which agent worked on it. An issue has one open task at a time, and its status cannot be set by hand while that task is open. Take the task off the issue and the issue keeps its status.

**An event can create issues.** On an event's page, a trigger can name one of your teams' projects instead of a workspace: each time the event fires, an issue is created in that project, not started, with the trigger's title and description (`{{EVENT_SUBJECT}}`, `{{EVENT_PAYLOAD}}` and `{{EVENT_FAQ}}` filled in), and you as its creator. The event's Runs tab lists the issues it created. An archived project gets none until it is unarchived; deleting the project, or leaving the team, deletes the trigger.

**An issue can be blocked by other issues** of the same team, in any of its projects. It stays blocked by one until that one is completed or rejected; its own status never changes by itself. An issue shows what it is blocked by, open ones first, and what it blocks, and searches can keep only the issues blocked by an open one, or only those blocked by none. Blockers never go round in a loop: when `ENG-3` is already blocked by `ENG-9`, directly or through others, `ENG-9` cannot be blocked by `ENG-3`, and the refusal names the chain. Starting work on a blocked issue is allowed; you are told which issues it still waits on.

Every change is kept in the issue's history: who changed what, from what, to what.

**An issue collects its links.** When an agent's reply, a card or a message on a task working on the issue holds a link, such as a pull request, a run or a Pano doc, the issue shows it too, with the task and the agent it came from. So does the body of a task started from the issue. A Pano doc is shown only while it is shared with the team. You can add a link by hand or remove one; a removed link stays removed when it is mentioned again, until you add it back.

A project shows how many of its issues are done, and who is working on them now.

## Your supervisor can

Your supervisor agent works on every project of your teams, as you do on the page, through its `project` and `issue` tools:

- find projects and issues, by words of a name or title or by an identifier like `ENG-42`; archived projects and their issues are left out of its searches, though it can still open one by its id;
- create and update projects, their milestones and links, and file and update issues, sub-issues included; the assignee is a member, and the status is set by hand only while no task is open on the issue;
- start work on an issue in one of your workspaces shared with the team (`workOn`), as **Work on it in my workspace** does; the issue then follows that task;
- add and remove an issue's links;
- mark an issue blocked by another, or no longer blocked by it (`addBlocker`, `removeBlocker`), and find blocked issues; `workOn` names the open issues one is still blocked by;
- read an issue's history.

It cannot delete anything: projects, milestones and issues are deleted from the page. What it creates or changes is recorded as your supervisor workspace and its agent, and its creations count against the same limits as yours. When you are in more than one team it names the team; when two of your teams use the same key, it names the team with the identifier.

## A workspace's agent can

When the server has Projects on, an agent works on the projects its workspace is on, through its own `project` and `issue` tools, as the workspace's owner. `workspace get` lists those projects, with their milestones; a fork works on its parent's. Any other project, and its issues, is not found to it, even in the same team, and so is everything once the workspace is unshared from the team or holds its tasks back. The agent can:

- read a project, create one in the team the workspace is shared with (the workspace is put on it, and you are its lead unless the agent names another member), update it, and add and update its milestones;
- find issues by words of a title or an identifier, read one, file one or a sub-issue (in the project of the issue its task is on when it names none, or the workspace's only project), and update one; the status is set by hand only while no task is open on the issue, so an agent never sets its own issue's status.

It works on an issue through the task on it, files an issue for a finding outside its task only after searching for it, one per finding, and creates a project or milestone only when its task asks. It cannot delete anything, archive a project or change an archived one, move an issue to another project, change links or which workspaces are on a project, or start work on an issue. A workspace on no project is told how to get onto one: share it with a team, then create a project there or add it from a project's page. What it creates or changes is recorded as the workspace and its agent, and counts against the same limits as yours.

## When someone leaves

When a member leaves or is removed, their projects and issues stay. Projects they led have no lead, issues assigned to them have no assignee, their workspaces leave the team's projects, and links to the docs they shared go with the shares. When a task is deleted, or its workspace is deleted, archived, unshared or holds its tasks back, the task stops working on its issue. Deleting a project deletes its issues; deleting an issue makes its sub-issues top level, and it stops blocking, or being blocked by, any other. Deleting the team deletes its projects.

## Limits

The server's admin sets how many projects a team may have, how many of them may be active (not completed, rejected or archived), how many milestones, links, workspaces and issues one project may hold, how many links one issue may hold, removed ones included, and how many issues one issue may be blocked by (50 by default). Each account may create one project a second and ten a minute by default, and as many issues apart from them; issues an event creates do not count, but stop once the project holds its most. A change past a limit is refused, naming it. An admin can also turn projects off. The admin sets all of these on `/admin/config`, under **Projects**, or with the `AGENTRQ_PROJECTS_*` env vars: see [SETUP_PRODUCTION.md](SETUP_PRODUCTION.md#projects).

## In the app

Projects are on for every team unless the server's admin turns them off (the **Enabled** switch under **Projects** on `/admin/config`, or `AGENTRQ_PROJECTS_ENABLED=false`). When they are off, the team has no **Projects** entry, and nothing stored is deleted.

### The Projects page

Open a team (the **Me | Team** switch at the top of the sidebar), then choose **Projects** in the team's sidebar. Projects show only in a team; **Me** has none. Here, unlike the rest of a team's pages, the bar at the bottom does not say "(read-only)", because the projects are the members' to change.

The list groups the team's projects by status, the most active first: Ongoing, Blocked, Not started, Backlog, then Completed and Rejected. Each group shows how many projects it holds. Each row shows the project's icon and name, its status, priority, lead, its target date (red once the date has passed while the project is still open) and its progress.

- **Active | All | Archived** chooses which projects show. **Active** is the default and hides completed, rejected and archived projects. **All** adds completed and rejected ones. **Archived** shows only archived ones.
- **Search** filters by name as you type.

#### Keys

| Key | |
|---|---|
| `C` | New project |
| `/` | Search |
| `↑` `↓` | Move through the rows, from the search too |
| `Enter` | Open the row |
| `Esc` | Back to the search; from the search, clear it, then leave it |

`?` lists every key, these under "On a team's Projects".

### A new project

**New project** (or `C`) opens the dialog with the name selected. Only the name is required. You can also set a one-line summary, the status (Backlog unless you choose another), the priority, the lead (you, unless you choose someone else), and the start and target dates. `Enter` creates the project, and its page opens.

**The team's issue key.** Every issue of a team will be numbered with the team's key, such as `PLT-12`. A team without a key is asked for one at the top of its first project's dialog. The suggested key comes from the team's name ("Platform" gives `PLT`). A key is 3 capital letters and **can never be changed**, so that no issue's identifier ever changes. A team can also set its key in its settings, under the team's name, and the key shows there read-only after that.

**Limits.** By default a team can have at most 100 projects, archived ones included, and at most 20 active ones (Backlog, Not started, Ongoing or Blocked). When the team is at a limit, **New project** explains which limit it is and its number instead of showing the form. Delete a project, or complete or archive one, to make room, or ask the server's admin to raise the limit (`AGENTRQ_PROJECTS_MAX_PER_TEAM`, `AGENTRQ_PROJECTS_MAX_ACTIVE_PER_TEAM`). A project has at most 50 milestones, 100 links and 50 workspaces.

### A project's page

The header shows the project's name and, under it, its properties: status, priority, lead, start and target dates. Change any of them in place, and the change is saved right away. The pencil edits the name, summary, description (markdown), icon and colour. The other two buttons archive the project (or restore an archived one, as Not started) and delete it. **Delete** asks first, and offers **Archive instead**.

**Overview | Issues** switches between the two parts of the page. The address keeps the choice (`?tab=issues`), so a link or a reload opens the same part.

The Overview shows:

- **The summary and the description**, the description drawn as markdown.
- **Milestones**, each with its target date and progress. **Add a milestone** adds one. Click a milestone to rename it, change its date or description, or delete it.
- **Progress**: how many of the project's issues are completed, out of all of them but the rejected ones, which are counted apart ("2 rejected not counted"). Under it, who is working on the project now: the people with an open task on one of its issues, three faces and then +N. The Projects page shows both on each row.
- **Working on it**: the workspaces working on the project, one row per team workspace, with each owner. **Add my workspace** lists your workspaces that are shared with the team **with their tasks visible**. A fork is not listed, because its parent works for it. Only a workspace's owner takes it off a project.
- **Links**: Pano docs and web pages, grouped. **Add a link** chooses a Pano doc (yours, or one already shared with the team) or a URL with a name. **Linking a doc of yours shares it with the team**, and the dialog says so before you add it. Removing the link later leaves the doc shared.

### Issues

The Issues part lists the project's issues, grouped by status, or shows them on a board, one column per status: **List | Board** switches, and the app remembers the choice. Each row shows the issue's priority, identifier, status, title, milestone and sub-issue count, then who has it (the assignee, or the member and agent working on it now) and how long ago it changed. An issue waiting on another that is still open carries the blocked mark, a hexagon holding a pause, after its status (on the board, after its identifier); pointed at, it names them: "Blocked by PLT-3, PLT-7". Completed and Rejected start folded.

- **Anyone** chooses whose issues show: **Mine** (assigned to you), **Worked on by me** (one of your tasks is or was on it), **Unassigned**, or any member.
- **Any priority** and **Any milestone** narrow the list further. Under its line, the priority menu also offers **Blocked** (waiting on an open issue) and **Not blocked**, chosen apart from the priority; choosing it again clears it.
- **Search** matches the title, or the identifier: `plt-12` finds PLT-12.
- **New issue** (or `C`) opens the dialog.

With no issues yet, the part says what an issue is and offers **New issue**.

On the board, drag a card to another column to set its status. An issue whose task is open cannot be dragged, because its status follows the task: pointed at, its card shows a lock that says so.

#### Keys

| Key | |
|---|---|
| `C` | New issue, on the Issues part and on an issue's page |
| `/` | Search |
| `↓` | From the search, to the first row or card |
| `↑` `↓` | Move through the rows |
| `Enter` | Open the issue |
| `Esc` | Back to the search; from the search, clear it, then leave it |

### A new issue

Only the title is required. You can also write a description (markdown), and choose the project, milestone, parent, priority and assignee. It starts in the project, and under the issue, it was asked from. Choosing another project offers that project's milestones and issues. `Enter` in the title creates it, as does `Ctrl`+`Enter` (`⌘`+`Enter`) in the description.

### An issue's page

An issue opens at `/teams/<team>/issues/PLT-12`. The page shows the title and description, with the properties beside them: assignee, status, priority, milestone, project, parent, due date, and who created it and when ("Ada's event trigger" for an issue an event created, in its history too). Change any of them in place. The pencil edits the title and description, and the bin deletes the issue, asking first.

- **Blocked by**, among the properties under Parent: the issues this one waits on, any of the team's, the open ones first and the completed or rejected ones greyed. **Add** searches the team by title or identifier (`PLT-3`). **Blocks** below it lists the issues waiting on this one, and adds the same way. Each row's ✕ removes it. An issue can never end up waiting on itself, however long the chain: the refusal shows under Add and names the chain ("PLT-3 already waits on PLT-9 (through PLT-5), so PLT-9 can't wait on PLT-3"), each issue in it a link. Past the limit of blockers an issue may have, Add says so. While anything it waits on is open, a line under the title says "Waiting on PLT-3 and 1 more". Nothing changes its status by itself, and **Work on it** still starts a task, saying first what it waits on ("Waits on PLT-3 (Ongoing). You can still start.").
- **Sub-issues**, one level deep, with how many are completed. **Add a sub-issue** files one under this issue. A sub-issue's page shows its parent's list instead, itself marked "This issue", and adds to the parent.
- **Worked on by**: every task that worked on the issue, newest first, the open one on top, with its member, workspace, agent, status and date. A row opens its task in team mode. Any member can unlink a task from the issue, to free an issue whose task was abandoned: the task itself stays, and the issue keeps its status.
- **Work on it in my workspace** opens a dialog that creates the next task. It says who the assignee will be ("You'll be the assignee", or "Assigned to Bea; that stays"). Your workspaces already on the project come first; one of your others shared with the team adds it to the project, and the dialog says so. With one workspace to offer, it is named instead of asked. The task's title and instructions start from the issue and can be changed, and you choose the agent as in New Task. While a task is open the button is off, and the page says whose workspace has it.
- **Links**: what its tasks' replies mentioned and what members added, grouped as a task's Links panel (pull requests, issues, runs, Pano, tasks, external). A link found in a reply names its task beside it, and its agent and workspace on hover; one added by hand shows who added it. **Add a link** takes a Pano doc or an http or https URL; the ✕ removes one, and it stays removed when a task mentions it again. The section updates live as a task's agent replies. Past the issue's limit of links (removed ones count too) the dialog says so.
- **History**: each change, who made it, and when an agent made it, which agent in which workspace ("Claude Code in agentrq-code moved it to Ongoing").

**The status follows the task.** While a task is open the status cannot be set, and says "Follows Ada's open task". Once every task is closed you can set it by hand, and the page says "Its tasks are closed; set it by hand. The next change to a task sets it again."

#### Someone changed it meanwhile

Every change to a project, a milestone or an issue is checked against the version you are looking at. If a teammate changed it after your page read it, your change is refused, never applied over theirs, and the page says **"Changed by someone else: reload to see it"** with a **Reload** button. Pages reload on their own as teammates make changes, without losing your place, your focus or what you are typing, so this happens only when two people change the same thing at the same moment.

### On a phone

The list, the project page and an issue's page are one column. A project's or an issue's properties fold under its title, and its other parts follow one another. On the Issues part, the switch and the filters fold to icons; the board scrolls sideways a column at a time. Nothing is pinned to the bottom of the screen apart from the app's own Menu button. Dialogs open near the top of the screen, so the keyboard does not cover them.

### For agents

The web app's WebMCP catalogue has the same actions (see [WebMCP](WEBMCP.md)):

- `readTeamProjects`: `search` (by name and status, a page at a time) and `get` (a project with its milestones, links and workspaces).
- `manageTeamProjects`: `create`, `update`, `delete`, `addMilestone`, `updateMilestone`, `deleteMilestone`, `addLink`, `removeLink`, `addWorkspace`, `removeWorkspace`. A change to a project or a milestone sends the `version` it read.
- `manageTeam` `setIssueKey` sets the team's key, once.
- `readTeamIssues`: `search` (by project, milestone, status, priority, assignee, who worked on it, parent and words of the title or the identifier, a page at a time), `get` (an issue with its parent, sub-issues and tasks) and `history`.
- `manageTeamIssues`: `create`, `update`, `delete`, `workOn` (create its task in one of your workspaces), `unlinkTask`, `addLink` and `removeLink`. An update or a delete sends the `version` it read.
