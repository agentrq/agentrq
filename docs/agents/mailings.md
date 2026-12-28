# Email to all accounts

> Read before changing `controller/mailing`, `repository/mailings` or how
> `service/smtp` reports a failure.

- **Service messages only.** No unsubscribe, so nothing optional goes this way.
- **Every account but a deleted one gets it**, a closed one and one that cannot
  sign in too: what it says binds them. So it asks neither `closed.Closed` nor
  `access.SentNothing`, as other email does. An emptied account keeps its rows.
- **A claimed row is never claimed again.** Sent twice is worse than not known:
  a row left `sending` counts as unclear. It goes back to `open` only where the
  mail server surely did not take it (`smtp.OutcomeOf`).
- **A fault before a recipient is named is the server's** (unreachable, sign-in,
  MAIL refused), and so is a later reply about the sender, a quota or relaying
  (`ofTheSender`): the row waits, nobody is failed, and the pace pauses.
  A connection lost after that may be the address's doing, so it is counted.
- **An instance with no mail server takes nothing.**
- **One row paces every instance**, by the database's time. Every instance
  sends, cluster mode or not: the claim is what keeps it to once.
- **A row holds no address.** It is read from the account as the email goes out,
  so a deleted account gets nothing. Errors pass `maildelivery`, which blanks
  addresses, before they are logged or shown.
- **The test is the permission to send**: a draft exists only once its test
  went out, a changed text needs a new one, and only its admin can start it.
