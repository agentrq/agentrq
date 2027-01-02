# Moving an account

> Read before changing `repository/base/account_move.go` or
> `controller/crud/account_move.go`, and when adding a table.

- **Three steps: hold, move, follow.** `account_moves` holds the account while
  its agents stop, one short transaction gives every small table to the other
  account, and the large ones follow in batches. In one transaction it held
  its locks for 20 s with 100,000 tasks.
- **A new table with an account id goes in one of the lists** (`accountRows`,
  `followingRows`, `stayingRows`, `ownRows`), or
  `TestMoveAccount_EveryTableHasItsPlace` fails. Only what is found by its task
  or workspace may follow: until it has, its `user_id` names the account it left.
- **Both accounts are locked lowest id first**, as every change of an account
  locks them, or two moves deadlock.
- **Nothing starts an agent without asking `stopping`** in its own
  transaction. Checked before it, an agent starts on a machine that is moving.
- **Deleting, emptying, exporting and importing ask too**, for the account
  all goes to as well, and the first two have the rest follow first, or the
  rows of one account go with the other.
- **Until all has followed, a row may name the account it left**: read a
  message by its task, never by `user_id` alone (`namesOf`).
- **An account's settings are its person's and stay; the browsers that are
  told name nobody**, so they go along only if the add-on says that one person
  has both accounts (`OnePerson`).
- **A Git Sync writes in folders named after its account.**
  `former_user_id` names the one that pushed last, whose folders the next push
  removes.
- **What follows is what names nothing the old account has**, never simply its
  rows: its person goes on working there.
- **An agent's machine that is away does not hold up the move.** Its session
  goes along marked to stop (`stop_asked`), and the machine is told so whenever
  it names it, which is also how one on another server is told.
- **A machine keeps its token, as that names no account.** Its old connection
  asks for it under the old account at each heartbeat, finds none and closes,
  on whichever server it is. `machines.former_user_id` lets an agentrqd connect
  that still names the account it was enrolled with.
- **No move starts beside a server that does not know of one**: it would start
  agents in a held account. Servers in cluster mode say so in
  `cluster_node_leases.moves_token`. Outside it nothing tells, so an update
  there is made with the other server stopped.
- **Errors a person reads are an `entity.MoveError`.** Any other is logged, and
  the person is told only that nothing moved.
- **Two workspaces of one name become one in the move's transaction**
  (`account_merge.go`). The one that moves keeps its id and settings, as agents
  and links name it. A new table that has something once in each workspace needs
  a line in `onceInWorkspace`, or the merge fails on its key.
- **The list of merges is made again inside the move** and compared with the
  one the person saw. Otherwise a rename in between merges two that nobody
  agreed to, and no merge can be undone.
- **Nothing but `merged_workspaces` knows where a merged id went.** Old links,
  files kept under it, and what an add-on wrote meanwhile are found by it, so
  its row goes only with the workspace it names.
- **What follows a merge asks for the workspace as it writes**: that one may be
  given a new id, or be deleted, before all has followed.
- **A memory or skill that gets another name gets it in all that is still to
  run** (`renames.inTasks`). Otherwise a schedule loads the other project's.
- **What waits in an archived workspace is paused when it is merged with one in
  use**, or a schedule nobody thinks of any more runs again.
- Rewrite account skill names on the moving side before merging, or both sides load the same skill.
- **The files of skills get the new names after the commit, never in it**
  (`moved_skills`, `controller/crud/account_move_skills.go`): read from storage
  there, they would hold both accounts, and one missing file would fail the move.
- **A file and the mark that it is done change in one transaction, and only if
  the file is still the one that was read.** Otherwise a restart does it twice,
  or somebody's edit is lost.
- **After an unsure commit no skill file is deleted**: the new one may be in use.
  Its key is made from the old one's, so the next try writes the same file.
- **A skill file that cannot be read or gets too long stays as it is**, with a
  line in the log. No move of either account starts before all are done, as
  skills renamed twice would mix their names.
