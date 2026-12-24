# Deleting an account

> Read before changing `repository/base/account_deletion.go`,
> `controller/deletedaccounts` or the `users` table, and when adding a table.

- **Only the row in `users` stays**, soft deleted, with the email as
  `deleted_<base62 id>_<email>` and neither name nor picture. Every other row
  is deleted for good, and the person was told so: a new core table fails
  `TestDeleteAccount_DeletesFromEveryTableButItsOwnRow` until it is cleared or
  listed there with why it stays. An add-on's goes in its `AccountDeleted` hook.
- **`users` is never written with `Save`**: finding no row it inserts one, so a
  sign-in under way would bring a deleted account back.
- **Tokens name an account, and nothing is stored for them**, so
  `TokenConfig.AccountDeleted` is what stops them, from a list each instance
  holds in memory: at once here, within 30 seconds on another instance. The
  row is what the list is read from, so `account.deletedRetention` is never
  under a launch token's 30 days.
- **The job clears an account again for a week**: telemetry is written in
  batches, and another instance may not have heard yet. It also runs soon after
  a start: a server that is off every night has no other time.
- **A file's key goes in `deleted_files` in the same transaction**, and leaves
  it only once the file is gone. Deleted straight from memory, a restart or a
  failing bucket would leave the file at its public link with nothing naming it.
- **A moved task's files stay under its old workspace's key**, so both keys are
  removed, and a task is found by its account, not by its workspace.
- **Agents are told to stop before the machine's socket closes**: agentrqd keeps
  them running through a lost connection.
- **The account's tasks are locked first, and a foreign key failure retried**:
  an agent writing a message meanwhile would fail the whole deletion.
- **The purge checks `deleted_at IS NOT NULL` in the DELETE itself**, not only
  in the list before it. It runs on every instance; one removes each row.
