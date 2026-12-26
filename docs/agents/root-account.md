# Root is account 1

> Read before adding a column that names an account, or changing how a token's
> account is read.

- **Root's account id is `rootaccount.ID`, 1, on every server.** Generated ids
  are far larger. A server whose root has another id is moved at its start by
  `base.MoveRootAccount`, under the migration lock and in one transaction.
- **With an add-on keeping the accounts, root has no row in `users`**
  (`accounts.WithRoot`), only one in `root_accounts`, or two first sign-ins at
  once make it twice.
- **A column that names an account is `user_id` or ends in `_user_id`, and
  is an integer**: that is how the move finds it. Any other name fails
  `TestEveryAccountIDColumnIsKnown`, and a row it missed would be nobody's.
  An add-on moves its own in the `AccountIDReset` hook.
- **A unique key with an account id needs its rule in `takenKeys`**: after an
  older release ran in between, both of root's ids have rows, and the start
  fails on every try.
- **A key made from an account id is moved too, or its row is lost**: an agent
  note's id is a hash of it (`rekeyAgentNotes`).
- **Files are never moved**, so find one by the key on its row, not one built
  from the account's id.
- **A former id's token is read as account 1 by `readSubject`** (`service/auth`).
  Read a subject any other way and root's agents are signed out.
- **agentrqd sends the id it was enrolled with**, so its header goes through
  `accountids` as well. The queue of Git Sync does too.
- **Outside the database a moved root goes by its former id** (`AccountName`),
  or agentrqd deletes its profiles' custom agents and keys.
- **A new server's root gets no browser cache** (an empty `cacheKey`): every
  server's is 1, so one server's would show another's tasks.
- **Root's account cannot be deleted**: its row would keep id 1, and root
  could never sign in again.
- **Only the root access token signs root in**: `FindOrCreateUser` refuses
  root's address without `Root`, as accounts are matched by email and a
  provider can say any.
- **Stop older instances before upgrading past this**: what they go on writing
  for the former id is lost.
- **The account the cluster proxy stamps is never mapped here**, or two
  instances each claim account 1; the proxy maps it.
