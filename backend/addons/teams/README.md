# Teams

A team is a group of accounts on one server that share their work: each member
shares workspaces with the team, and the other members read their tasks, live,
with their files, and their memory, unless the share holds those back; team
workspaces own skills of their own, which the members' agents read and
improve; and Pano docs are shared with the team one by one. Every member is
equal: there are no roles.

Teams are an AgentRQ add-on, linked into every server built from this
repository and under AgentRQ's own license. They need no license key.

## Turning teams on

The admin config page lists the **teams** block under **Add-ons**. Turn on
**enabled** and restart the server, or set `AGENTRQ_TEAMS_ENABLED=true`
before the block is first created (after the first start the stored config
wins over env vars).

Off, which is the default, the server serves none of Teams: no team pages,
routes or invitations, and nothing is shared through a team, so a member's
agents and pages see only their own account's work. Nothing is deleted: the
teams, members, shares, team skills and team memory choices made stay, and
are all back when Teams is turned on again. While Teams is off, its rows
still follow the rest of the server: a workspace or Pano doc deleted
meanwhile leaves its teams just as it would with Teams on.

### Invitations

Members join by invitation. An invitation goes by email when the server sends
email (`AGENTRQ_SMTP_HOST`) and **emailInvites** is on; either way the inviter
is given the link to share, which is the only way in without email. A link is
`<AGENTRQ_BASE_URL>/invite#<token>` and works once, for the invited address,
for 7 days. On a server whose license limits its accounts, an open invitation
to a new address holds one of them.

### Limits

The teams block sets every limit; the env vars set them before the block is
first created. The server refuses to start on a negative value.

| Setting | Env var | Default |
|---|---|---|
| **maxInvitesPerDay**: invitations one team may create in any 24 hours, revoked and declined ones included. `0` turns invitations off. | `AGENTRQ_TEAMS_MAX_INVITES_PER_DAY` | 10 |
| **maxInvitesPerUserPerDay**: invitations one account may create in any 24 hours across all its teams, revoked and declined ones included, so creating more teams sends no more. `0` is no per-account cap. Both caps apply: the first one reached answers 429, saying which. | `AGENTRQ_TEAMS_MAX_INVITES_PER_USER_PER_DAY` | 20 |
| **maxTeamsPerUser**: teams one account may be in. Past it, creating a team or accepting an invitation answers 403; an account already past it, after the cap is lowered, keeps its teams. `0` is no cap. | `AGENTRQ_TEAMS_MAX_TEAMS_PER_USER` | 0 |
| **emailInvites**: email each invitation when the server sends email. Off, none is sent and the inviter shares the link by hand. Other emails are unaffected. | `AGENTRQ_TEAMS_EMAIL_INVITES` | true |
| **maxSkillsPerWorkspace**: skills one team workspace may hold. An agent saving a new team skill over it is told to improve an existing skill or ask the human; a member importing is refused the same way. `0` is the default. | `AGENTRQ_TEAMS_MAX_SKILLS_PER_WORKSPACE` | 100 |

## Team skills

A team workspace has its own settings page: the cog beside it in the team
sidebar, or **Team settings → Workspaces**. **General** holds its mission and
self-learning strategy, **Skills** the skills it owns, and **Git Sync** pushes
those skills as a workspace's Git Sync does ([Skills](../../../docs/SKILLS.md#git-sync)).
Any member can start, change or stop it, and the push goes through that
member's own GitHub App installation or GitLab connection, to
`.agentrq/skills/<teamWorkspaceId>/<name>/`, so team workspaces whose skills
share a name keep a folder each. If that member leaves the team, the push
fails until another member saves the sync again with their own connection.

A workspace's **Settings → Skills** lists the skills of the team workspaces
it is shared into, under **Team skills**, each with this workspace's switch:
turning one off keeps it out of this workspace's agents' reach. When one of
your own skills of the same name is on there, yours wins; **Use the team's
instead** turns yours off in that workspace. A team's skills are changed on
the team's **Skills** page. An agent's new skill in a workspace shared with a
team goes to the team workspace.

An import into a team workspace reads a private repository through the
importing member's own GitHub or GitLab connection, so each member imports
only what they have connected themselves.

Because several people write a team skill, `skills.load` shows each file's
version and `skills.save` must send it to replace the file. A save made on an
older version is refused with the version there is now, to read and merge
first. Adding a new file needs no version.

## More

- What a teammate reads of a shared workspace, team mode and its pages, and
  sharing a Pano doc: [Pano](../../../docs/PANO.md) and the app's own pages.
- For developers: [NOTES.md](NOTES.md), the REST API's team routes in
  [openapi.yaml](openapi.yaml) (a fragment of the server's
  [`backend/openapi.yaml`](../../openapi.yaml)), the browser specs in
  [`qa/`](qa), and the web app's part in
  [`frontend/addons/teams`](../../../frontend/addons/teams/README.md).
