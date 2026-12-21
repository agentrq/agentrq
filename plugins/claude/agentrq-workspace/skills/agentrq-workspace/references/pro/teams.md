# teams

The teams add-on's: a server without it, or with it off, has none of this. It adds no tool; it changes `memory` and `skills` in a workspace shared with a team, and `help` says so there.

- `memory`: `memory.md` is the team's index, built at each load, listing each member's memory as `<workspaceId>/memory.md`; saving `memory.md` is refused. Load and save yours as `<workspaceId>/memory.md`, the one the index marks as yours, with the version it shows; a teammate's `<workspaceId>/<name>` is read only.
Examples:
```json
{ "action": "load", "payload": { "name": "0nCjb0R908y/memory.md" } }
{ "action": "save", "payload": { "name": "0nCjb0R908y/memory.md", "content": "# Memory\n\n- [How we ship](memory://deploys.md): tag main first", "version": 4 } }
```

- `skills`: the team workspace's skills this workspace is on for are found and loaded with the account's; an account skill of the same name wins. A file of a team skill is replaced only with the `version` `load` showed. A new skill is the team workspace's, for every teammate's agent: `team: false` keeps it the account's, and `teamWorkspace`, by name, picks one when the workspace is shared into more than one. `delete` of a team skill takes it out of this workspace, and deletes it only once no workspace has it on.
Examples:
```json
{ "action": "save", "payload": { "uri": "skill://release-notes/SKILL.md", "content": "---\ndescription: Write release notes from merged PRs.\n---\n# Release notes\n...", "teamWorkspace": "Platform" } }
{ "action": "save", "payload": { "uri": "skill://scratch/SKILL.md", "content": "---\ndescription: My own notes.\n---\n# Scratch\n...", "team": false } }
```
