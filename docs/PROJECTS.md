# Team projects

A team's projects collect a piece of work in one place: what it is, who leads it, when it is due, the milestones on the way, the links that belong to it, the workspaces whose agents work on it, and its issues. Every member of the team sees and changes every project; there are no roles.

> The projects pages arrive in the app in a later release. This page describes how projects behave on the server, through the REST API (`/api/v1/teams/:teamId/projects` and `/api/v1/teams/:teamId/issues`, in `backend/openapi.yaml`).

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

Every change is kept in the issue's history: who changed what, from what, to what.

**An issue collects its links.** When an agent's reply, a card or a message on a task working on the issue holds a link, such as a pull request, a run or a Pano doc, the issue shows it too, with the task and the agent it came from. So does the body of a task started from the issue. A Pano doc is shown only while it is shared with the team. You can add a link by hand or remove one; a removed link stays removed when it is mentioned again, until you add it back.

A project shows how many of its issues are done, and who is working on them now.

## Your supervisor can

Your supervisor agent works on every project of your teams, as you do on the page, through its `project` and `issue` tools:

- find projects and issues, by words of a name or title or by an identifier like `ENG-42`; archived projects and their issues are left out of its searches, though it can still open one by its id;
- create and update projects, their milestones and links, and file and update issues, sub-issues included; the assignee is a member, and the status is set by hand only while no task is open on the issue;
- start work on an issue in one of your workspaces shared with the team (`workOn`), as **Work on it in my workspace** does; the issue then follows that task;
- add and remove an issue's links;
- read an issue's history.

It cannot delete anything: projects, milestones and issues are deleted from the page. What it creates or changes is recorded as your supervisor workspace and its agent, and its creations count against the same limits as yours. When you are in more than one team it names the team; when two of your teams use the same key, it names the team with the identifier.

## When someone leaves

When a member leaves or is removed, their projects and issues stay. Projects they led have no lead, issues assigned to them have no assignee, their workspaces leave the team's projects, and links to the docs they shared go with the shares. When a task is deleted, or its workspace is deleted, archived, unshared or holds its tasks back, the task stops working on its issue. Deleting a project deletes its issues; deleting an issue makes its sub-issues top level. Deleting the team deletes its projects.

## Limits

The server's admin sets how many projects a team may have, how many of them may be active (not completed, rejected or archived), how many milestones, links, workspaces and issues one project may hold, and how many links one issue may hold, removed ones included. Each account may create one issue a second and ten a minute. A change past a limit is refused, naming it. An admin can also turn projects off. See [SETUP_PRODUCTION.md](SETUP_PRODUCTION.md#teams).
