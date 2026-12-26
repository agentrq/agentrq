# Root is account 1

> Read before adding a column that names an account, or changing how a token's
> account is read.

- **Root's account id is `rootaccount.ID`, 1, on every server.** Generated ids
  are far larger. A server whose root has another id is moved at its start by
  `base.MoveRootAccount`, under the migration lock and in one transaction.
- **Root may have no row in `users`** (`accounts.WithRoot`), when an add-on
  keeps the accounts. `root_accounts` then holds when it was made, copied from
  `users` at every start: its one row is what two first sign-ins at once cannot
  both make, or root would get two supervisor workspaces.
- **A column that names an account is `user_id` or ends in `_user_id`, and
  is an integer**: that is how the move finds it. Any other name fails
  `TestEveryAccountIDColumnIsKnown`, and a row it missed would be nobody's.
  An add-on moves its own in the `AccountIDReset` hook.
- **A key made from an account id is moved too, or its row is lost**: an agent
  note's id is a hash of it (`rekeyAgentNotes`).
- **Files are never moved.** Their rows hold the whole key, `u-<former id>/`
  included, and the public link names it. Never rebuild a key from the
  account's id to find a file; use the one on the row.
- **Tokens of the former id work until they expire, and are read as account 1
  in one place**, `readSubject` in `service/auth`, from the record in
  `account_id_resets`, before the deleted check. Read a subject any other way
  and root's agents are signed out. The record is never pruned.
- **agentrqd sends the id it was enrolled with**, so its header goes through
  `accountids` as well. The queue of Git Sync does too.
- **Outside the database a moved root goes by its former id** (`AccountName`):
  agentrqd deletes a profile's custom agents and keys when the id it is told
  changes, and Git Sync would leave its old folders on the branch for good.
- **A new server's root has no former id, and none is made up.** Being 1 on
  every server, it gets no browser cache (an empty `cacheKey`), or one
  server's root is shown another's tasks. A machine enrolled again with a
  server set up anew at the same address keeps its custom agents and keys:
  accepted, as it is the same operator's.
- **Root's account cannot be deleted**: its row would keep id 1, and root
  could never sign in again.
- **Only the root access token signs root in**: `FindOrCreateUser` refuses
  root's address without `Root`, as accounts are matched by email and a
  provider can say any.
- **An older instance left running loses root's rows**: it goes on writing the
  former id, and a later start does not move them. Upgrading a cluster past
  this, or a rolling deploy of one server, stops the older ones first; the
  setup guide says so.
- **The account the cluster proxy stamps is never mapped here.** An owned set
  must not overlap another's: with a former id read as 1, two instances would
  each claim account 1 from the other. The proxy maps it before it picks one.
