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
answer is tokens the agent pays for. The same seven tools are underneath this
CLI, and on a server with teams `issue` and `project` as well, but a command is
a line of shell and the answer is plain text.

It is also the difference between reading an attachment and *handling* one — see
below.

## Install

Nothing to install: `npx -y @agentrq/agentrq-ws@latest <command>` works
anywhere Node 20.6 or newer is. The first run downloads the `agentrq-ws` binary
for this machine, a single static file for Linux, macOS or Windows on x86-64 or
arm64, checks it against the release's signed manifest, and puts it in the cache
directory below. Every later run starts it from there, and it keeps itself
current.

To keep it on your `PATH`:

```bash
npm install -g @agentrq/agentrq-ws
agentrq-ws help
```

Or skip Node: download the build for your machine from
[the latest release](https://github.com/agentrq/agentrq/releases/latest)
(`agentrq-ws_<os>_<arch>`), make it executable, and put it on your `PATH`.

## Keeping up to date

At most once an hour, before a command, it reads the latest release's manifest
from GitHub and, when that names a newer version:

1. checks the manifest's ed25519 signature against the release key built into
   it, the key agentrqd's releases are signed with;
2. downloads the build for this platform over https and checks its sha256 and
   size against the signed manifest;
3. runs the new build once with `--version`, and swaps it in only when it
   answers with the version the release names;
4. renames it over itself, which is atomic, and runs the command again on it.

Anything that fails leaves the binary as it was: one line goes to stderr and
the command still runs. A failed check is not retried for an hour. `help`,
`--version` and `--help` never check, and `agentrq-ws update` checks
right away. The time of the last check is kept in the user's cache directory
(`$XDG_CACHE_HOME`, `~/Library/Caches` or `%LOCALAPPDATA%`, under
`agentrq-ws`).

## Commands

| Command | What it does |
| --- | --- |
| `workspace` | Show the workspace title and mission |
| `task get <taskId>` | Fetch a task, with `--conversation` for its history |
| `task next` | Take the next not-started task — **this dequeues the queue** |
| `task create <title>` | Create a task, with `--clear-context` to send `/clear` to the agent first |
| `task status <taskId> <status>` | Set a task's status |
| `task body <taskId> <text>` | Replace a task's body, its description: only while the task is not started |
| `task help [action]` | The server's help for its `task` tool: every action, or one action's payload |
| `reply <taskId> <text>` | Send a message to a task; `--ui @card.json` adds an A2UI v1.0 card, the text its fallback |
| `attachment get <id> --task <taskId>` | Download an attachment to a file |
| `memory load [name]` | Read a workspace memory (defaults to the index); its version goes to stderr |
| `memory save [name] --content … [--version N]` | Replace a workspace memory; `--version` is the one `memory load` printed, required to change one that exists. In a workspace shared with a team, name your index in full: `<workspaceId>/memory.md` |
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
| `event publish <name>` | Publish a named event |
| `ask <taskId> <message>` | Ask the human a question and wait; `--ui @card.json` asks with an A2UI v1.0 card whose Button answers |
| `site-tools [q]` | List the websites shared with this workspace from the Chrome extension, and their tools' names and descriptions; `q` ranks the tools, `--pattern` filters them by a regular expression, `--limit`/`--offset` page |
| `site-tool <site> <tool>` | Show one shared website's tool in full, with its input schema |
| `call-site-tool <site> <tool> --task <taskId>` | Run a shared website's tool in the human's Chrome, with `--args '{…}'` |
| `tools` | List the tools this workspace server offers |
| `tools help [tool\|tool.action]` | The server's help: every tool, one tool's actions, or one action's payload with an example |
| `call <tool> --args '{…}'` | Call any tool directly |
| `issue search [q]` | Find a team's issues by text, `--project`, `--milestone`, `--status`, `--priority`, `--assignee`, `--worked-by`, `--parent` or `--blocked`; `--limit`/`--cursor` page |
| `issue get <issueId>` | Read an issue, with its version |
| `issue create <title> --project ID` | Open an issue, with `--description`, `--status`, `--priority`, `--milestone`, `--parent`, `--assignee` and `--due` |
| `issue update <issueId> --version N` | Change an issue; only the fields given change |
| `issue help [action]` | The server's help for its `issue` tool |
| `project get <projectId>` | Read a project, with its milestones and version |
| `project create <name>` | Start a project, with `--summary`, `--description`, `--status`, `--priority`, `--lead`, `--start`, `--target`, `--team` and `--issue-key` |
| `project update <projectId> --version N` | Change a project; only the fields given change |
| `project add-milestone <projectId> <name>` | Add a milestone, with `--description` and `--target` |
| `project update-milestone <projectId> <milestoneId> --version N` | Change a milestone, `--sort-order` among them |
| `project help [action]` | The server's help for its `project` tool |
| `update` | Update this binary to the latest release now |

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
not a mistake in the command. The token in the server's URL is never printed: an
error that names the URL shows `?token=REDACTED`.

## Choosing a server

The nearest `.mcp.json` at or above the working directory is used. When it
defines several servers, `agentrq-workspace` is the one used. A supervisor's
folder also holds `agentrq`, the account's server: name it to reach it, as you
would any other.

```bash
agentrq-ws tools --server agentrq
agentrq-ws workspace --config ../other/.mcp.json
```

| Variable | Effect |
| --- | --- |
| `AGENTRQ_WS_URL` | Use this server URL and ignore `.mcp.json` entirely |
| `AGENTRQ_WS_SERVER` | Which server in `.mcp.json` to use |
| `AGENTRQ_WS_NO_UPDATE` | Set to `1` to never update itself |

## Development

The client is the Rust crate in [`rust/`](rust); this package is the launcher
that installs and runs its release build.

```bash
cd cli/agentrq-ws
npm run test:ci                    # the launcher, every line and branch covered

cd rust
cargo test                         # unit tests, then the binary end to end
cargo clippy --all-targets         # pedantic, and warnings fail CI
cargo llvm-cov --summary-only      # CI requires every line covered
```

The launcher's tests verify a manifest that `agentrqd-release` itself signed,
so the two cannot drift apart. The crate's unit tests drive every command
against an MCP server in memory, and `rust/tests/binary.rs` runs the built
binary against one on localhost. The update tests sign manifests with a key of
their own; a release build is stamped with `AGENTRQ_WS_VERSION` and
`AGENTRQ_WS_RELEASE_KEY`, and the published package carries the same key in
`package.json`.

## License

Apache-2.0
