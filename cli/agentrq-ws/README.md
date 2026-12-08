# @agentrq/agentrq-ws

The AgentRQ workspace client: everything an agent can do in a workspace, from a
shell, without spending an agent's tokens to do it.

```bash
npx -y @agentrq/agentrq-ws@latest help
```

It reads the `.mcp.json` in the current directory — the same file the agent
working there uses — so inside a workspace checkout there is nothing to
configure.

```bash
cd ~/code/my-workspace
npx -y @agentrq/agentrq-ws@latest workspace
```

## Why it exists

An agent talks to its workspace over MCP, which is the right shape for an agent
and the wrong shape for a person: every call is a JSON envelope, and every
answer is tokens the agent pays for. The same nine tools are underneath this
CLI, but a command is a line of shell and the answer is plain text.

It is also the difference between reading an attachment and *handling* one — see
below.

## Install

Nothing to install: `npx -y @agentrq/agentrq-ws@latest <command>` fetches it on
demand, and it has no runtime dependencies. To keep it around:

```bash
npm install -g @agentrq/agentrq-ws
agentrq-ws help
```

Node 20.6 or newer.

## Commands

| Command | What it does |
| --- | --- |
| `workspace` | Show the workspace title and mission, and the team projects it works on |
| `task get <taskId>` | Fetch a task, with `--conversation` for its history |
| `task next` | Take the next not-started task — **this dequeues the queue** |
| `task create <title>` | Create a task, with `--clear-context` to send `/clear` to the agent first |
| `task status <taskId> <status>` | Set a task's status |
| `task body <taskId> <text>` | Replace a task's body, its description: only while the task is not started |
| `task help [action]` | The server's help for its `task` tool: every action, or one action's payload |
| `reply <taskId> <text>` | Send a message to a task; `--ui @card.json` adds an A2UI v1.0 card, the text its fallback |
| `attachment get <id> --task <taskId>` | Download an attachment to a file |
| `memory load [name]` | Read a workspace memory (defaults to the index); its version goes to stderr |
| `memory save [name] --content … [--version N]` | Replace a workspace memory; `--version` is the one `memory load` printed, required to change one that exists |
| `memory delete [name]` | Delete a workspace memory |
| `skill search [q]` | Find the skills this workspace can use, by name or description; `--limit`/`--offset` page |
| `skill load <uri>` | Read a skill file (`skill://<name>` reads its `SKILL.md`) |
| `skill save <uri> --content … [--version N] [--team \| --no-team] [--team-workspace NAME]` | Replace a file of one of this workspace's skills; a skill shared with your team needs the version `skill load` printed. In a workspace shared into a team workspace, a new skill goes to the team's: `--no-team` keeps it yours, `--team-workspace` picks one of several |
| `skill delete <uri>` | Take a skill out of this workspace (`skill://<name>`), deleting it when no other workspace uses it, or delete one of its files |
| `pano save [id --version N] --title … --markdown …` | Create a Pano doc, or replace one, and print its id and version; replacing needs the `--version` you read and is refused if the doc changed since; `--file` sends a file the markdown links, `--ttl-days` and `--color` set its life and post-it |
| `pano edit <id> --version N …` | Change part of a doc without resending it: `--replace TEXT --with TEXT` (the text must occur once), `--append TEXT`, or `--ops` as a JSON array; the ops apply all or none. Prints the id and new version |
| `pano read <id>` | Read a Pano doc (its `version` included), `--comments`/`--attachments` adding those; `--out DIR` writes its markdown and downloads its files instead, printing its version and their paths |
| `pano comment <id> <text>` | Comment on a Pano doc |
| `pano attach <id> --file PATH…` | Attach files to a Pano doc; they need no link |
| `pano delete <id>` | Delete a Pano doc |
| `pano help [action]` | The server's help for its `pano` tool: every action, or one action's payload |
| `project get <projectId>` | Read one of the team projects this workspace works on, with its milestones and `version` |
| `project create <name>` | Create a project in the team this workspace is shared with (`--team` when more than one), with this workspace on it; `--summary`, `--description`, `--status`, `--priority`, `--lead`, `--start`, `--target`, and `--issue-key` with `--team-version` for a team's first project |
| `project update <projectId> --version N` | Change only the fields given (`--name`, `--status`, `--target`, …); refused if the project changed since you read it. Archiving is left to people |
| `project milestone add <projectId> <name>` | Add a milestone, with `--description` and `--target` |
| `project milestone update <projectId> <milestoneId> --version N` | Change a milestone: `--name`, `--description`, `--target`, `--sort-order` |
| `project help [action]` | The server's help for its `project` tool |
| `issue search [q]` | Find issues of this workspace's projects by title words or identifier (`ENG-42`); `--project`, `--milestone`, `--status`, `--priority`, `--assignee`, `--worked-by`, `--parent`, `--limit`, `--cursor` |
| `issue get <issueId>` | Read an issue by id or identifier, with its sub-issues, tasks, links and `version` |
| `issue create <title>` | File an issue: in `--project`, else the project of your task's issue, else the workspace's only one; `--parent` makes a sub-issue |
| `issue update <issueId> --version N` | Change only the fields given (`--title`, `--status`, `--assignee`, …); the status is refused while a task is open on the issue |
| `issue help [action]` | The server's help for its `issue` tool |
| `event publish <name>` | Publish a named event |
| `ask <taskId> <message>` | Ask the human a question and wait; `--ui @card.json` asks with an A2UI v1.0 card whose Button answers; `--secret-name NAME` has them save a secret on an AgentRQ page and answers with its name only |
| `site-tools [q]` | List the websites shared with this workspace from the Chrome extension, and their tools' names and descriptions; `q` ranks the tools, `--pattern` filters them by a regular expression, `--limit`/`--offset` page |
| `site-tool <site> <tool>` | Show one shared website's tool in full, with its input schema |
| `call-site-tool <site> <tool> --task <taskId>` | Run a shared website's tool in the human's Chrome, with `--args '{…}'` |
| `tools` | List the tools this workspace server offers |
| `tools help [tool\|tool.action]` | The server's help: every tool, one tool's actions, or one action's payload with an example |
| `call <tool> --args '{…}'` | Call any tool directly |

Every command takes `--help`, and so does every family:

```bash
agentrq-ws task --help          # lists task get / next / create / status / body / help
agentrq-ws attachment get -h    # the one command, its options and defaults
```

`task next` is a separate verb rather than a bare `task get` on purpose: it
claims work, and a command that mutates the queue should say so in its name.

## Attachments never become your problem

The underlying tools speak base64 in both directions. This CLI does not.

**Uploading** takes a path. The filename, media type and encoding are worked out
for you:

```bash
agentrq-ws reply 0isnjTCkpW5 "Build is green — log attached" --attach ./run.log
agentrq-ws task create "Review the design" --body @brief.md --attach ./mock.png
```

The server takes at most 4 MiB per request, and base64 adds a third, so a file
over about 3 MiB is refused before anything is sent: gzip it first. Files that
fit only on their own go one `reply` each.

A card goes with `--ui`, A2UI v1.0 messages as a JSON array; its images name
files attached to the same reply as `attachment:<filename>`, so they must fit
one request together:

```bash
agentrq-ws reply 0isnjTCkpW5 "PR opened, coverage chart attached" --ui @card.json --attach ./chart.png
```

**Downloading** writes a file and prints where it went. With no `--out` it lands
in the OS temp directory:

```bash
$ agentrq-ws attachment get 0isp9dJxr85 --task 0isnjTCkpW5
/tmp/agentrq-ws-help.txt
```

`--out` takes a directory (keeping the attachment's own name) or a full path
(renaming it):

```bash
agentrq-ws attachment get 0isp9dJxr85 --task 0isnjTCkpW5 --out ~/Downloads
agentrq-ws attachment get 0isp9dJxr85 --task 0isnjTCkpW5 --out ./report.pdf
```

The `--task` is needed because an attachment belongs to a task. The CLI asks
for the attachment's public link, downloads it, and saves the file under the
name a human gave it; an older attachment with no link arrives the same way,
from its content.

## Long text

Anywhere prose is expected — `--body`, `--content`, `--payload`, and a reply's
text — `@path` reads a file and `-` reads stdin:

```bash
agentrq-ws task create "Post-mortem" --body @notes.md
git log --oneline -20 | agentrq-ws reply 0isnjTCkpW5 -
agentrq-ws memory save release-notes.md --content @CHANGELOG.md
```

## Asking the human something

```bash
# a form
agentrq-ws ask 0isnjTCkpW5 "Which branch should I release from?" \
  --field branch:string:"Branch name" --field sign:boolean:"Sign the tag?"

# or a link to go and do something
agentrq-ws ask 0isnjTCkpW5 "Approve the deploy, then confirm" --url https://example.com/approve
```

Both block until the human answers or the timeout elapses (`--timeout`, one hour
by default and at most).

## Output

Commands print the server's text. `--json` prints the raw result instead, for
piping into `jq`:

```bash
agentrq-ws tools --json | jq -r '.[].name'
```

Failures print one line and exit non-zero. A stack trace means a bug in the CLI,
not a mistake in the command.

## Choosing a server

The nearest `.mcp.json` at or above the working directory is used. When it
defines several servers, name one:

```bash
agentrq-ws workspace --server agentrq-workspace
agentrq-ws workspace --config ../other/.mcp.json
```

| Variable | Effect |
| --- | --- |
| `AGENTRQ_WS_URL` | Use this server URL and ignore `.mcp.json` entirely |
| `AGENTRQ_WS_SERVER` | Which server in `.mcp.json` to use |

## Development

```bash
cd cli/agentrq-ws
npm test                  # 147 tests, no network
npm run test:coverage
```

The tests drive the whole path — argv, config loading, the MCP handshake, SSE
framing, files on disk — with only the socket replaced.

## License

Apache-2.0
