# project

The projects add-on's: a server without it has no such tool.

The team projects this workspace works on: `workspace.get` lists them, with their milestones. Any other project is not found. Nothing is deleted or archived here, and an archived project is only read: people do that on the project's page. Create a project or a milestone only when your task asks for one.

- `get`: `projectId`; the project with its milestones, links, workspaces and `version`.
Examples:
```json
{ "action": "get", "payload": { "projectId": "0nCjb0R908y" } }
```

- `create`: `name`, and optional `summary`, `description`, `status`, `priority`, `leadUserId`, `startDate`, `targetDate`. It goes in the team this workspace is shared with (`teamId` when more than one), with this workspace on it; the lead is the workspace's owner unless you name one. A team's first project may ask for `issueKey`, 3 capital letters set once for good: send it as the refusal says.
Examples:
```json
{ "action": "create", "payload": { "name": "Launch", "status": "notstarted", "targetDate": "2027-02-01" } }
```

- `update`: `projectId` and the `version` you read, then only the fields to change. Refused with the version now if someone changed it since: get it again.
Examples:
```json
{ "action": "update", "payload": { "projectId": "0nCjb0R908y", "version": 2, "status": "ongoing" } }
```

- `addMilestone`: `projectId`, `name`, optional `description`, `targetDate`. `updateMilestone`: `projectId`, `milestoneId`, its `version`, then the fields.
Examples:
```json
{ "action": "addMilestone", "payload": { "projectId": "0nCjb0R908y", "name": "Beta", "targetDate": "2027-01-20" } }
{ "action": "updateMilestone", "payload": { "projectId": "0nCjb0R908y", "milestoneId": "0nCmX7TfquC", "version": 1, "name": "Beta 1" } }
```
