# Deleting an account

> Read before changing `repository/base/account_deletion.go`,
> `repository/accounts`, `controller/deletedaccounts` or the `users` table, and
> when adding a table.

- **The server keeps no account but root** (`accounts.RootOnly`); any other is
  in the table of the add-on that keeps them. Read them through
  `addon.Accounts`.
- **An earlier release's `users` table is named only in
  `repository/accounts/upgrade.go` and `lock.go`**, or
  `TestOnlyTheUpgradeNamesUsers` fails. The server never makes it and never
  drops it: made anew it stops an add-on's start, and dropped it takes the
  accounts from whoever turns the add-on on or goes back a version.
- **Every change to an account takes `accounts.Share` before it touches the
  store**, so none lands while an add-on moves them. After it, on Postgres, it
  would deadlock with the mover.
- **`account_deletions` holds who was deleted beside the store's own row**, or
  with the add-on off their tokens work again and their data is never deleted.
- **Only the account's row stays, with nothing of the person in it**: soft
  deleted, its email `<base62 id>@deleted`, neither name nor picture. An
  erasure request (GDPR, CCPA) covers the address, so no part of it is kept,
  masked or not. Every other row is deleted for good, and the person was told so: a new core table fails
  `TestDeleteAccount_DeletesFromEveryTableButItsOwnRow` until it is cleared or
  listed there with why it stays. An add-on's goes in its `AccountDeleted` hook.
- **The request only marks the row; a worker deletes the rest**, from a disk
  queue (`crud.Queues`). Nothing may count on the rows being gone when it
  answers: refuse a deleted account by its token, not by a missing row.
- **An account is never written with `Save`**: finding no row it inserts one, so a
  sign-in under way would bring a deleted account back.
- **Tokens name an account, and nothing is stored for them**, so
  `TokenConfig.AccountDeleted` is what stops them, from a list each instance
  holds in memory: at once here, within 30 seconds on another instance. The
  row is what the list is read from, so it is never removed: with it gone, a
  launch token would work again for its 30 days.
- **A token is checked only when a connection opens, so `closeAccount` ends
  them.** An event stream, terminal or browser socket is held by the person and
  the account, and ends with either; a new one must be too. Streams end first,
  and no close waits on a socket's write: a stalled one would hold the rest.
- **The queue forgets an account once it is taken**, so its row's `cleared_at` is
  what says its data is gone: the daily job, which also runs soon after a
  start, clears whoever has none, whatever their age. It clears everyone again
  for a week, as telemetry is written in batches and another instance may not
  have heard yet, and monthly after that: an add-on linked later, or one that
  gains its hook, still holds the rows of people who are gone.
- **A file's key goes in `deleted_files` in the same transaction**, and leaves
  it only once the file is gone. Deleted straight from memory, a restart or a
  failing bucket would leave the file at its public link with nothing naming it.
- **A store may refuse one key for good**, so failures in a row end a run only
  when removing a key with no file fails too: otherwise those files hold up
  every one after them.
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
