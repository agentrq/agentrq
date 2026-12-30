# Moving your account to another server

You can bring what your account holds from one AgentRQ server to another, such
as from the hosted app to a server of your own.

Wait until the old server is updated, then export and import once: see
[A file from an older version](#a-file-from-an-older-version). An account may
export twice and import twice in 24 hours, unless its server says otherwise, so
read this page first.

1. On the old server, do what [Before you leave](#before-you-leave-the-old-server)
   lists.
2. Open **Settings → Profile → Your Data** and choose **Export my data**. It
   downloads a `.json.gz` file. An export of v0.28.5 or later can be imported.
   If the page says that the admin has switched exports off, ask them.
3. On the new server, open the same page and choose **Import data**. The server
   checks the file and says what it would bring in and leave out. Nothing is
   written until you approve that. Open each trigger, workflow step and
   scheduled task it lists, and each text your agents can read by themselves:
   missions and self-learning notes of workspaces, memories, skills, presets,
   Pano docs, events and workflows. Import only what you know. Tasks and their
   messages are not listed one by one, and your agents can look them up: import
   only a file that you, or somebody you trust, exported.
   **If you have a team, bring it in first**: see
   [Teams and projects](#teams-and-projects).
4. Do what [Set up again](#set-up-again-on-the-new-server) lists.
5. Stop your scheduled tasks on the old server, or they run on both: once the
   import is done, open each there and **delete** it. The new server has them
   by then. There is no pause, and archiving a workspace does not stop its
   schedules.

Work that was still open comes in **blocked**, so that no agent takes it up by
itself. You can import again later: a later file brings in what was made after
the last one was exported. An account setting you changed here meanwhile stays,
and the page names it.

A server that restarts while it imports starts the import again by itself. After
a crash that can take five minutes, and until then the page says that the import
is under way. You need not do anything.

## A file from an older version

An export of v0.35.1 or before has no events, triggers, workflows and skills,
does not say what a task starts when it is done, has no notifications, clear
context and send delay of your workspaces, and no webhooks. Nor can such a
server export a team.
**Better wait until the old server is updated, then export and import once.**
The page says so before you approve such a file.

If you have imported one already, export again after the update and import that
file too. It brings in the events, triggers, workflows and skills, and, this one
time, completes what the older file left short:

- An open or scheduled task that came in before gets the event or workflow it
  starts when it is done, if you have not changed the task here since.
- A workspace gets its notifications, clear context and send delay, each where
  you have not set your own here.

The page lists each of them before you approve, and names those that stay as
they are, with the reason. Nothing else of a task that came in before changes:
messages, edits and a new status from the old server do not come along, and a
finished task does not get what it had started.

## The same file in a second account

Tasks and Pano docs can be in only one account on a server. If you imported them
into one account and then want them in another on the same server:

1. **Delete the first account**, if it is yours.
2. Import the file into the second one. While the first is still being deleted,
   which takes a few minutes, the page says so: try again then.

If you have imported the file into the second account already, everything but
those tasks and docs came in. Import the same file again once the first account
is gone: it brings in only what was missing, into the workspaces of the first
time. If you imported more than one file, take the latest that has what is
missing: the page names it when you pick an older one. The page says before you
approve how many tasks and docs stay out for this reason. A task that came in
and that you deleted does not come back.

## What comes along

Workspaces and their settings (archived ones and forks too), tasks with their
messages, schedules and what they wait for, memories, presets, Pano docs with
their links to tasks, account settings, events with their triggers and
workflows, and your skills with all their files, on in the workspaces they were
on in. What a task publishes when it is done comes along too. An add-on may
bring its own part.

**Teams and projects are not in this file.** Where a server has them, a team and
its projects have a file of their own: export it on the team's page of the old
server, and import it on that of the new one. One person does it for all, in
the order that [Teams and projects](#teams-and-projects) gives.

An event, a workflow or a skill whose name the new account already has stays as
it is there, and the page says so. In workspaces that come in new, such a skill
is on where the file has it on. A skill comes in as if you had written it by
hand: to update one from its repository again, import it from there and replace
it.

A Pano doc keeps its color and how long it lives, counted from the day of the
import. A file of v0.36.0 or before does not say them, nor which tasks a doc is
linked to and what a task waits for: its docs come in yellow and with the new
server's usual lifetime, and a later file does not change that.

## Teams and projects

Export your account and each team on the old server. Then import on the new one,
in this order:

1. **The team.** Its projects come in with it.
2. **Your account.** Triggers of yours that work in the team's projects find
   them there. With the account first they are left out, and importing the
   account's file again does not bring them in.
3. **The same team file once more.** It adds what needed your account, such as
   the workspaces you share with the team.

## Attachments and files

The new server fetches the attachments of tasks and messages, and the files of
Pano docs, once the import is done. Two things are needed:

1. **The old server is newer than v0.37.2 when you export.** Up to that version,
   only a server with public links to its bucket (`AGENTRQ_S3_PUBLIC_URL`) put
   links in the file, and v0.36.0 or before none.
2. **Whoever runs the new server allows the old one's host**, in the admin's
   Settings › Account or as `AGENTRQ_ACCOUNT_IMPORT_FILE_HOSTS`: such as
   `agentrq.example.com`, and also the bucket's host if the links lead there.
   The hosts are listed when you choose the file, before you import it.

Settings › Profile › Your Data then says how many files are in, and you get an
email at the end. It may take hours: a file that does not come is tried again,
five times within a day. You can stop it there, too.

**You imported already, or some files are missing?** Import the same file once
more. Only the files that are missing come in. This also works for an import you
made before this version, if its file has the links.

An account gets up to 1 GB of files a day and 20,000 for one import, unless the
new server sets other limits. For the rest, import the same file again the next
day.

## Before you leave the old server

- **Custom agents of your machines.** Open each machine's page and write down
  the id, name and command of every custom agent, and the ACP gateway if you
  set one. Have your agents' keys at hand. They are kept on the machine and
  never on the server, and enrolling the machine on another server **removes
  them**, unless it is enrolled under another `--profile`. The custom agents are
  also in `~/.config/agentrqd/agents/<profile>.json`
  (`%AppData%\agentrqd\agents\` on Windows), which you can copy first.
- **Attachments and files of Pano docs** are not in the file, which has a link
  to each. The new server fetches them from the old one after the import, so
  keep the old server running until it says that it is done. Whoever has the
  file can open those links, so keep it private. See
  [Attachments and files](#attachments-and-files).
- **Teams.** Export each on its own page.

## Set up again on the new server

- **Machines are not imported.** Connect each machine to the new server by hand
  and add its custom agents, then choose machine and agent for each workspace
  again. No workspace or task from the file points to a machine.
- **Hooks.** Add them again and enter their inputs. Each gets a new URL and
  token, so change the address in the service that calls it. The file never has
  the token or the inputs.
- **Connections.** GitHub, GitLab, Slack, shared websites and browser
  notifications, and then Git Sync.
- **Allowed tools and Allow all commands**, of workspaces, tasks, triggers and
  workflow steps. A file never turns them on, as anybody can write one. The page
  names the workspaces, triggers and steps that had them.

## What stays behind

Tool calls, plans and cards in messages, comments on Pano docs, and statistics.
Also which person wrote a message, and the order you gave tasks by hand. A link
in a text that names a workspace of the old server still does, but for a Pano
doc's links to tasks.

## Limits

A file may be 16 MB and unpack to 128 MB, unless the admin of the new server has
raised it (`AGENTRQ_ACCOUNT_IMPORT_MAX_MB`, up to 256), with 500,000 messages and 100,000
other records, among them 10,000 files of skills. One section of an add-on may
be 64 MB; a larger one is left out and the rest comes in. An import takes up to
1,000 triggers, 1,000 workflow steps and 1,000 scheduled tasks, with 2 MB of
text together, as you can read all of it before you approve. The export says at
once when an import would not take all of it, or when a skill could not be read:
save that skill again and export once more before you import.

**Is your file too large?** The export says which limit it needs. Write to the
people who run the new server: they can raise it, up to 256 MB, and
[SETUP_PRODUCTION.md](SETUP_PRODUCTION.md) says how much memory that takes. Or
delete old tasks on the old server and export again.

## A server on SQLite

SQLite takes one change at a time. While an import is written, all other
changes on that server wait: a few seconds for most files, up to half a minute
for the largest. A change that waits longer than 5 seconds fails and has to be
made again. Import when nobody else, and no agent, is busy there. A server on
Postgres goes on as usual.
