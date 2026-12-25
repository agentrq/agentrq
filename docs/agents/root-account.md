# Root is account 1

> Read before adding a column that names an account, or changing how a token's
> account is read.

- **Root's account id is `rootaccount.ID`, 1, on every server.** Generated ids
  are far larger. A server whose root has another id is moved at its start by
  `base.MoveRootAccount`, under the migration lock and in one transaction.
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
- **An enrolment answers root's former id, never 1, on a moved server**
  (`firstAccountID`): agentrqd deletes a profile's custom agents and keys when
  the id differs from the one it saved.
- **Git Sync's folders and the browser's cache never name root 1**
  (`AccountName`, the user's `cacheKey`): every new server's root is 1, so two
  would share them. The former id, or when root was made, names them; the new
  id would also leave the last push's copies on the branch for good.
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
