# Deleting an account

> Read before changing `repository/base/account_deletion.go`,
> `controller/deletedaccounts` or the `users` table, and when adding a table.

- **Only the row in `users` stays**, soft deleted, with the email as
  `deleted_<base62 id>_<email>` and neither name nor picture. Every other row
  is deleted for good, and the person was told so: a new core table fails
  `TestDeleteAccount_DeletesFromEveryTableButItsOwnRow` until it is cleared or
  listed there with why it stays. An add-on's goes in its `AccountDeleted` hook.
- **The request only marks the row; a worker deletes the rest**, from a disk
  queue (`crud.Queues`). Nothing may count on the rows being gone when it
  answers: refuse a deleted account by its token, not by a missing row.
- **`users` is never written with `Save`**: finding no row it inserts one, so a
  sign-in under way would bring a deleted account back.
- **Tokens name an account, and nothing is stored for them**, so
  `TokenConfig.AccountDeleted` is what stops them, from a list each instance
  holds in memory: at once here, within 30 seconds on another instance. The
  row is what the list is read from, so `account.deletedRetention` is never
  under a launch token's 30 days.
- **The queue forgets an account once it is taken**, so `users.cleared_at` is
  what says its data is gone: the daily job, which also runs soon after a
  start, clears whoever has none, whatever their age. It clears everyone again
  for a week, as telemetry is written in batches and another instance may not
  have heard yet, and once more before the row is purged.
- **A file's key goes in `deleted_files` in the same transaction**, and leaves
  it only once the file is gone. Deleted straight from memory, a restart or a
  failing bucket would leave the file at its public link with nothing naming it.
- **A moved task's files stay under its old workspace's key**, so both keys are
  removed, and a task is found by its account, not by its workspace.
- **Agents are told to stop, then the machine's socket closes, both after its
  row is gone**: agentrqd keeps agents running through a lost connection, and
  would be let back in by its token while the row is there. So an account
  queued before a restart waits until the machines are back.
- **On Postgres the deletion reads one snapshot, locks the tasks in its first
  statement, and retries what a write under way refuses.** Without the
  snapshot a task written meanwhile is deleted with its file never listed;
  without the lock and the retry an agent's message fails the whole deletion.
- **The purge checks `deleted_at IS NOT NULL` in the DELETE itself**, not only
  in the list before it. It runs on every instance; one removes each row.
