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
- A link to a doc goes when the doc is deleted, expires or is unshared from the team.

## Workspaces

Put one of your workspaces on a project to show that its agent works on it. It must be shared with the team with its tasks visible; a fork counts as its parent. Only you can add your workspace or take it off. It leaves every project when you unshare it, hold its tasks back, archive or delete it, or leave the team.

## Issues

An issue is one piece of a project's work. It is numbered across the team, `ENG-42`, and keeps that identifier when it moves to another project. It has a title, a Markdown description, a status, a priority, an assignee, a due date, and may sit in one of the project's milestones. An issue may have sub-issues, one level deep.

**Work on it** creates a task in one of your workspaces from the issue: its title, and a body with the identifier, a link back and the description, with the agent, model and effort you pick. A workspace not yet on the project is put on it. If the issue has no assignee, you become it.

While its task runs, **the issue follows it**: started, blocked, completed or rejected, the issue's status changes with the task's, and the issue shows who and which agent worked on it. An issue has one open task at a time, and its status cannot be set by hand while that task is open. Take the task off the issue and the issue keeps its status.

**An event can create issues.** On an event's page, a trigger can name one of your teams' projects instead of a workspace: each time the event fires, an issue is created in that project, not started, with the trigger's title and description (`{{EVENT_SUBJECT}}`, `{{EVENT_PAYLOAD}}` and `{{EVENT_FAQ}}` filled in), and you as its creator. The event's Runs tab lists the issues it created. An archived project gets none until it is unarchived; deleting the project, or leaving the team, deletes the trigger.

Every change is kept in the issue's history: who changed what, from what, to what.

A project shows how many of its issues are done, and who is working on them now.

## When someone leaves

When a member leaves or is removed, their projects and issues stay. Projects they led have no lead, issues assigned to them have no assignee, their workspaces leave the team's projects, and links to the docs they shared go with the shares. When a task is deleted, or its workspace is deleted, archived, unshared or holds its tasks back, the task stops working on its issue. Deleting a project deletes its issues; deleting an issue makes its sub-issues top level. Deleting the team deletes its projects.

## Limits

The server's admin sets how many projects a team may have, how many of them may be active (not completed, rejected or archived), and how many milestones, links, workspaces and issues one project may hold. Each account may create one issue a second and ten a minute; issues an event creates do not count, but stop once the project holds its most. A change past a limit is refused, naming it. An admin can also turn projects off. See [SETUP_PRODUCTION.md](SETUP_PRODUCTION.md#teams).
