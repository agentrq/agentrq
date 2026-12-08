# The project tool

Commercial edition only: the open-source server has no such tool.

A team's projects, each with milestones, links and the workspaces working on it. Every member, and you for them, may change any project of the person's teams. Send `teamId` when the account is in more than one team; the refusal names them.

- `search` — The team's projects by `q` (name words) and `status`, with progress. Archived projects are never listed
- `get` — One project: description, milestones, links, workspaces and caps
- `create` — A project (`name`, optional summary, status, priority, `leadUserId`, dates). 10 a minute at most. A team with no issue key yet needs `issueKey` (3 capital letters, set for good) and `teamVersion`
- `update` — Only the fields sent change; send the `version` you read, and read again when refused
- `addMilestone`, `updateMilestone` — A milestone by `name`; an update sends its `version`
- `addLink`, `removeLink` — A `url` (a pull request, a page) or a Pano `docId`; one of the account's docs is shared with the team

Nothing is deleted here: a person deletes from the page. Issues are in [issue.md](issue.md).

Examples:

```json
{"action": "search", "payload": {"q": "launch", "status": "active"}}
{"action": "create", "payload": {"name": "Launch", "targetDate": "2027-02-01"}}
{"action": "addMilestone", "payload": {"projectId": "0nCjb0R908y", "name": "Beta"}}
```
