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
- **The daily job clears an account again for two days**: telemetry is written
  in batches, and another instance may not have heard yet.
- **The purge checks `deleted_at IS NOT NULL` in the DELETE itself**, not only
  in the list before it. It runs on every instance; one removes each row.
