# Importing an account's data

> Read before changing the export's shape, the import, its limits or its job.

The file Export my data downloads is brought into the account the person works
on: `POST /api/v1/account/import`, `controller/accountimport` (upload, check,
job, emails), `controller/crud/account_import*.go` (what comes in), one
transaction in `repository/base`.

- **The file is untrusted.** The account and the person are the session's, and
  nothing in the file names either. An id in it is believed only if a server
  could have made it before the export, and nobody else holds it. Nor may its
  shape cost anything: no walk per task, no icon decoded before its size is
  read, no second supervisor by a name or a fork.
- **An ordinary file has odd ends, and is never refused for one**: runs of a
  deleted schedule, what was made while it was written, a one-time schedule
  that ran since, a memory or preset of a workspace deleted long ago. Leave that
  part out and say so. Not a task of a workspace the file lacks: its workspace
  was made during the export, and no later file would bring the task in.
- **The export only grows.** A file of v0.28.5 imports, with no `sections` and
  without what came after it, and its check says to wait for a newer one. A new
  field is optional at import; a field never changes its meaning.
- **A task keeps its id, a workspace gets a new one.** So a task comes in once
  on a server, and links to old workspace ids in text are not rewritten.
- **The body never reaches Fiber.** Its limit is 4 MB for every route, so
  `Uploads` stands in front and holds the body back, to be read only once the
  request may import. Only the three task and three Pano routes that take
  files do the same (`takesFiles`), up to `AttachmentRequestMaxBytes`; give no other route a larger limit.
- **16 MB, 128 MB unpacked, 500,000 messages, 100,000 of everything else, and
  one file at a time on a server** are what keeps an import within 400 MB on a
  1 GB server. Short messages pack five times, so four times the upload would
  refuse files that are small enough: hence eight, up to 128 MB. The counts
  matter as much as the bytes: many empty records cost more memory than a few
  large ones. Measure before raising one. An operator raises the bytes alone (`account.importMaxMb`), at the memory
  SETUP_PRODUCTION.md names: a default that is raised costs every server.
- **An export holds a part at a time, and takes the import's turn**
  (`bigwork`): whole, two of a large account ended a 1 GB server. Its parts
  come in the file's order, and only the gzipped file is held, as its answer
  begins with what an import would not take.
- **Whoever stops reading, or leaves, gives up the export's place.** A file
  waits in memory for its download and only three fit: without the deadline in
  `Uploads.download` three stalled ones end everybody's exports. Too busy is a
  409: a 503 has the web app stop all its calls.
- **An add-on's section may be 64 MB, any other record 16 MB.** A larger section
  is read to nowhere, so it never costs the rest of the file. The export says
  what an import would not take (`TooLargeToImport`): a new limit goes there too.
- **Events, triggers and workflows never refuse a file**, and have a cutoff of
  their own (`core.events`): an account that imported an older file still gets
  them from a later one. A name taken here stays as it is, and what names it in
  the file uses the account's. No trigger or step comes in with allow-all.
- **The person can read all that would run before approving**: every trigger,
  step (a schedule can start a workflow by itself) and schedule, paused ones
  too, as somebody may start them by title alone. The text is plain, with
  invisible characters written out and the guidelines of the event the work
  publishes, as an agent reads those too. What is past the limits is left out,
  never switched on unseen, a workflow with all its steps. The approval names
  what was shown (`Approval`), and an import that would run anything else is
  refused, as time passes between the two.
- **Every text agents may read by themselves is named, and part of the
  approval** (`agentTexts`): a new kind of text in the file goes there too, and an
  add-on's section says its own in `Texts`. Tasks have one sentence. One
  too long for the answer is read from the file sent again, as nothing is kept.
- **A skill's files are stored before the transaction**, which a slow bucket
  would hold for minutes, and dropped after it unless the skill came in. After
  an `ErrCommit` they stay: the skill may be there. A check reads the skills
  before its transaction too, or SQLite's one writer waits for their YAML.
- **A skill says nothing of the repository it came from**: a file could make
  that up.
- **What an older file left short is completed once**, by the next file with
  events (`completes`), and never after: from then on an empty link or a setting
  that is off is what a person wants. "Changed here since" is measured from the
  import that had the task (`core.older:` in the sections), not the last one. Only a task unchanged since its import, or
  a setting still at its default, and shown by its name here, not the file's. A
  field added to the export has the same gap: complete it here, or name it.
  Links, and the looks of docs, are named before the older file is approved
  (`HasLinks`).
- **A link comes in only with what it starts from**: a task that comes in waits
  on what is here, one that was here waits on nothing new, or a later file puts
  back what a person took away. So a loop can be among new tasks alone.
  Links have a limit of their own, past which they are dropped, never the file.
- **A doc's paths to tasks follow the tasks to their workspaces here**, or its
  items lose their assignees (see [the Pano](pano.md)). The approval covers the
  file's own text: a check's workspaces have other ids than the import's.
- **An admin's switch keeps teams or projects out of every file**, not only
  their own: core leaves the add-on's section, notes and triggers out of an account's,
  and tells the other add-ons through `addon.ExportWithout`. Core cannot check
  that an add-on heeds it.
- **A setting set otherwise here refuses only a first import.** After one it
  stays and is named: refusing would block every later file of whoever changed
  what an import brought.
- **What the file turns off is said in one line each, last** (`skipUnasked`):
  a line for each workspace pushes out what is really lost, as only the first
  50 are shown.
- **The lists of files are read one by one, up to 200,000 of
  all together** (`fileList`): a file could make one any length and fill the
  memory. The rest are counted, and refuse nothing.
- **A file's link is a key to it**: never in a log, an error, an audit line or an
  answer, only its host. Its row drops the link once the file ended. Go's
  `url.Error` has it, so `linkedfile` takes it out.
- **Files are fetched only by `linkedfile`**: from hosts an admin named in full,
  one redirect, no header of ours, each connection's address checked. The file
  chooses every link, so any looser way makes the server ask what it says.
- **A file is added, never replaced, and only to what the account has**
  (`account_import_files`, `controller/importfiles`). Its row stays once it is in,
  or the next export brings it again. The same file may be imported again for
  the files missing here alone (`planFilesHere`): that is how somebody who
  imported before gets them.
- **A run's file follows its schedule's** (`follows_task_id`): it is one stored
  file, as here. Fetched for each run, a year of a daily schedule is 366 copies.
- **A message's id is given in the file's order**, for all of a task's messages:
  agents read a conversation by id.
- **A stop gives up what waits, and one being fetched right then**
  (`StopAccountImportFiles`): its claim is over, so it is not added. It ends the
  jobs too, or they email about what the person stopped.
- **Why a file did not come is a word in the database and a sentence in the
  answer** (`importfiles.why`), one for the page and the email.
- **A stored file is in `deleted_files` until its row is written**, each try under
  a new id, so a server that ends in between leaves none behind.
- **A record holds no list of the file's length**: a million empty ones are a
  few MB of file and a GB of memory. Workflow steps are records of their own,
  read and counted one by one, and a workspace's channels are switches.
- **What does not come along is in three places**: `LeftBehind.vue`,
  [MOVING.md](../MOVING.md) and the email. Keep them in step.
- **An approved file waits in the file store** (`accountimport/file.go`), so any
  server can run the job: in the bucket whenever `s3` names one, else on disk
  under `imports/`. It is sealed with a key only its job's row has, as a bucket
  with a public address serves whatever it holds. Its `deleted_files` row is
  written first, and goes with the job's insert: whatever ends in between
  leaves a file the clean-up deletes. A worker compares its SHA-256.
- **It is held in memory, never in a temp file**: the image has no `/tmp`.
- **Nothing is kept before the person approves**, so the file is sent twice,
  and checked again the second time and when it is imported.
- **The job's id names the run.** The transaction stores it with the account's
  cutoff, so an attempt after one that committed writes nothing and answers
  that one's counts.
- **A job is claimed once more than it is tried**, to end it: each try may have
  killed its server, so that claim never unpacks the file.
- **Every write that ends a run names its attempt**: a server whose claim was
  taken over ends nothing and emails nobody.
- **A refusal says when to come back in `retryAt`, never in a `Retry-After`**:
  on a 429 with one the web app stops all its calls until then.
- **The daily cleanup counts an imported task from the day of the import**,
  while its dates stay the old ones.
- **An add-on's own kind of file is a second user of all this**
  (`addon.DataFile`, a team's): the same doors, limits, jobs and page, with a
  `kind` and the thing's id. Its approval covers everything its check answers,
  so nothing that changes with time alone may be in there. A thing has one
  import at a time, whoever asks. The kind stands first in the file, so the
  wrong page can say where the file belongs.
- **`addon_*` tables are never read here.** An add-on's part is a section of
  its own (`addon.AccountData`, [ADDONS.md](../ADDONS.md)).
- **What another account has is owed, not lost**: `account_imports.held` keeps
  its ids, by the latest file that had them, and where the files' workspaces
  landed, so a file no later than the last may come again (`again`) for those
  alone: it must bring in, compare or move nothing else, as the account changed
  since. An older file is refused, or it brings a task in as it was, for good.
  Lowering the cutoff instead would bring back what the person deleted.
  Whatever gives a workspace another id calls `moveImportPlace`. The page never
  says whose account it is.
