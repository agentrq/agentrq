# Team projects

A project gathers a team's work towards one goal: its milestones, the docs and pages it links to, and the members' workspaces working on it, with its progress on one page. Projects belong to a team. Any member can create, change, archive or delete one. Every member sees each change as it is made, with no reload.

Projects are on for every team unless the server's admin turns them off with `AGENTRQ_TEAMS_MAX_PROJECTS_PER_TEAM=0`. When they are off, the team has no **Projects** entry.

## The Projects page

Open a team (the **Me | Team** switch at the top of the sidebar), then choose **Projects** in the team's sidebar. Projects show only in a team; **Me** has none. Here, unlike the rest of a team's pages, the bar at the bottom does not say "(read-only)", because the projects are the members' to change.

The list groups the team's projects by status, the most active first: Ongoing, Blocked, Not started, Backlog, then Completed and Rejected. Each group shows how many projects it holds. Each row shows the project's icon and name, its status, priority, lead, its target date (red once the date has passed while the project is still open) and its progress.

- **Active | All | Archived** chooses which projects show. **Active** is the default and hides completed, rejected and archived projects. **All** adds completed and rejected ones. **Archived** shows only archived ones.
- **Search** filters by name as you type.

### Keys

| Key | |
|---|---|
| `C` | New project |
| `/` | Search |
| `↑` `↓` | Move through the rows, from the search too |
| `Enter` | Open the row |
| `Esc` | Back to the search; from the search, clear it, then leave it |

`?` lists every key, these under "On a team's Projects".

## A new project

**New project** (or `C`) opens the dialog with the name selected. Only the name is required. You can also set a one-line summary, the status (Backlog unless you choose another), the priority, the lead (you, unless you choose someone else), and the start and target dates. `Enter` creates the project, and its page opens.

**The team's issue key.** Every issue of a team will be numbered with the team's key, such as `PLT-12`. A team without a key is asked for one at the top of its first project's dialog. The suggested key comes from the team's name ("Platform" gives `PLT`). A key is 3 capital letters and **can never be changed**, so that no issue's identifier ever changes. A team can also set its key in its settings, under the team's name, and the key shows there read-only after that.

**Limits.** A team can have at most 100 projects, archived ones included, and at most 20 active ones (Backlog, Not started, Ongoing or Blocked). When the team is at a limit, **New project** explains which limit it is and its number instead of showing the form. Delete a project, or complete or archive one, to make room, or ask the server's admin to raise the limit (`AGENTRQ_TEAMS_MAX_PROJECTS_PER_TEAM`, `AGENTRQ_TEAMS_MAX_ACTIVE_PROJECTS_PER_TEAM`). A project has at most 50 milestones, 100 links and 50 workspaces.

## A project's page

The header shows the project's name and, under it, its properties: status, priority, lead, start and target dates. Change any of them in place, and the change is saved right away. The pencil edits the name, summary, description (markdown), icon and colour. The other two buttons archive the project (or restore an archived one, as Not started) and delete it. **Delete** asks first, and offers **Archive instead**.

**Overview | Issues** switches between the two parts of the page. **Issues** is not open yet: issues come in the next part.

The Overview shows:

- **The summary and the description**, the description drawn as markdown.
- **Milestones**, each with its target date and progress. **Add a milestone** adds one. Click a milestone to rename it, change its date or description, or delete it.
- **Progress**, from the project's issues by status. Until issues arrive it reads 0%.
- **Working on it**: the workspaces working on the project, one row per team workspace, with each owner. **Add my workspace** lists your workspaces that are shared with the team **with their tasks visible**. A fork is not listed, because its parent works for it. Only a workspace's owner takes it off a project.
- **Links**: Pano docs and web pages, grouped. **Add a link** chooses a Pano doc (yours, or one already shared with the team) or a URL with a name. **Linking a doc of yours shares it with the team**, and the dialog says so before you add it. Removing the link later leaves the doc shared.

### Someone changed it meanwhile

Every change to a project or a milestone is checked against the version you are looking at. If a teammate changed it after your page read it, your change is refused, never applied over theirs, and the page says **"Changed by someone else: reload to see it"** with a **Reload** button. The page normally reloads on its own as teammates make changes, so this happens only when two people change the same thing at the same moment.

## On a phone

The list and the project page are one column. A project's properties fold under its title, and its milestones, progress, workspaces and links follow one another. Nothing is pinned to the bottom of the screen apart from the app's own Menu button. Dialogs open near the top of the screen, so the keyboard does not cover them.

## For agents

The web app's WebMCP catalogue has the same actions (see [WebMCP](WEBMCP.md)):

- `readTeamProjects`: `search` (by name and status, a page at a time) and `get` (a project with its milestones, links and workspaces).
- `manageTeamProjects`: `create`, `update`, `delete`, `addMilestone`, `updateMilestone`, `deleteMilestone`, `addLink`, `removeLink`, `addWorkspace`, `removeWorkspace`. A change to a project or a milestone sends the `version` it read.
- `manageTeam` `setIssueKey` sets the team's key, once.
