# skills

The account's playbooks for kinds of task, the same format as Claude Code skills. When you improve one this workspace uses, save it so the next agent gets the better one.

- `search`: `q` matches a skill's name or description as one piece, not as keywords, so a paraphrase finds nothing; each result has its `SKILL.md`'s `skill://` URI. Call it when the task description or the user's message includes `/<name-of-the-skill>`, with `q` set to that name; load the `SKILL.md` it returns and follow it to the end, and the rest of the message is what to do with it. For `/release-notes v1.2`:
```json
{ "action": "search", "payload": { "q": "release-notes" } }
```

- `load`: one file by `uri` (`skill://<name>/<path>`; `skill://<name>` alone reads its `SKILL.md`). Load a matching skill's `SKILL.md` and follow it; its other files only when it points you to them.
Examples:
```json
{ "action": "load", "payload": { "uri": "skill://release-notes" } }
```

- `save`: `uri` and `content`; replaces the file whole. Writing `SKILL.md` creates or updates the skill: it starts with YAML frontmatter holding a `description`. A skill shared with a team needs the `version` `load` showed.
Examples:
```json
{ "action": "save", "payload": { "uri": "skill://release-notes/SKILL.md", "content": "---\ndescription: Write release notes from merged PRs.\n---\n# Release notes\n..." } }
```

- `delete`: a file, or the whole skill from this workspace.
Examples:
```json
{ "action": "delete", "payload": { "uri": "skill://release-notes/references/old.md" } }
```
