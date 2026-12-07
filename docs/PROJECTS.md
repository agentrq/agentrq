# Team projects

A team's projects collect a piece of work in one place: what it is, who leads it, when it is due, the milestones on the way, the links that belong to it, and the workspaces whose agents work on it. Every member of the team sees and changes every project; there are no roles.

> The projects pages arrive in the app in a later release. This page describes how projects behave on the server, through the REST API (`/api/v1/teams/:teamId/projects`, in `backend/openapi.yaml`).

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

## When someone leaves

When a member leaves or is removed, their projects stay. Projects they led have no lead, their workspaces leave the team's projects, and links to the docs they shared go with the shares. Deleting the team deletes its projects.

## Limits

The server's admin sets how many projects a team may have, how many of them may be active (not completed, rejected or archived), and how many milestones, links and workspaces one project may hold. A change past a limit is refused, naming it. An admin can also turn projects off. See [SETUP_PRODUCTION.md](SETUP_PRODUCTION.md#teams).
