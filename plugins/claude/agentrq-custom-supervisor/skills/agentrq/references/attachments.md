# Files on tasks

Use the shell for files wherever `npx` runs: `npx -y @agentrq/agentrq-core@latest` reads and writes them on disk, so no base64 passes through you, and it checks sizes before sending.

- A new task with files: `agentrq-core task create <workspaceId> "<title>" --body @brief.md --attach a.png --attach run.log`
- A reply with files: `agentrq-core reply <workspaceId> <taskId> "<text>" --attach a.png`
- Save one to disk: `agentrq-core attachment get <attachmentId> --workspace <workspaceId> --task <taskId> --out DIR`

Without a shell, `create` and `reply` take `attachments`: `[{"filename": "a.png", "mimeType": "image/png", "data": "<base64>"}]`, or `textContent` instead of `data` for a text file. The server gives each file its own id. A file may be 4 MB unless the server is set otherwise, and all files of one call together little more. A larger one is refused with its size and the limit.

`getAttachment` answers a file's public link (`format`: `url`, the default), its `base64`, or a text file's text (`textContent`).
