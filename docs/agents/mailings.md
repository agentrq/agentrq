# Email to accounts

> Read before changing `controller/mailing`, `repository/mailings`, the
> unsubscribe link or how `service/smtp` reports a failure.

- **Two sorts, never mixed.** A service message (terms, security, changes) has no
  unsubscribe, so nothing optional goes that way. News goes only to an account
  whose `email_settings.news` is `on`, off until its owner turns it on.
- **News is asked about again as each email goes out**, so a no counts at once;
  a closed account and one that cannot sign in (`access.SentNothing`) get none.
  Either way the row is dropped, not failed.
- **The unsubscribe link takes no session and never expires**: its token is the
  account id signed with a key made from the API's JWT secret, and can do
  nothing else. A `GET` only asks, as mail scanners open links; a `POST`
  unsubscribes, the page's button or a mail program's (RFC 8058). The licence
  lock lets it through. It writes no row where none said yes.
- **Every account but a deleted one gets a service email**, a closed one and one that cannot
  sign in too: what it says binds them. So it asks neither `closed.Closed` nor
  `access.SentNothing`, as other email does. An emptied account keeps its rows.
- **A claimed row is never claimed again.** Sent twice is worse than not known:
  a row left `sending` counts as unclear. It goes back to `open` only where the
  mail server surely did not take it (`smtp.OutcomeOf`).
- **A fault before a recipient is named is the server's** (unreachable, sign-in,
  MAIL refused): the row waits, nobody is failed, and the pace pauses.
- **A later reply about the sender is read from words** (`ofTheSender`): a quota
  or relaying. It is waited out for days (`_heldDelays`), not for ever, as a
  reply read wrongly would be. Addresses are taken out before the words are
  looked for, and a refusal for good is the recipient's unless it says
  otherwise. A connection lost once the recipient was named is counted.
- **A mailing with nothing left to send is marked done** and not asked again.
- **An instance with no mail server takes nothing.**
- **One row paces every instance**, by the database's time. Every instance
  sends, cluster mode or not: the claim is what keeps it to once.
- **A row holds no address.** It is read from the account as the email goes out,
  so a deleted account gets nothing. Errors pass `maildelivery`, which blanks
  addresses, before they are logged or shown.
- **The test is the permission to send**: a draft exists only once its test
  went out, a changed text needs a new one, and only its admin can start it.
