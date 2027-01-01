# Email to accounts

> Read before changing `controller/mailing`, `repository/mailings`,
> `service/mailhtml`, the unsubscribe link or how `service/smtp` reports a failure.

- **News goes only to a saved yes**, asked again as each email goes out, and
  never to a closed or kept-out account. A service email has no unsubscribe.
  With an add-on's `News.Everybody` it goes to all but a saved no.
- **A setting never saved is no "no"**: nothing may write `"news":"off"` for
  somebody who did not choose it, or they are out for good.
- **Opening an unsubscribe link only asks**, as mail scanners open links.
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
- **A row holds no address and no name.** They are read from the account as the email goes out,
  so a deleted account gets nothing. Errors pass `maildelivery`, which blanks
  addresses, before they are logged or shown.
- **The test is the permission to send**: a draft exists only once its test
  went out, a changed text needs a new one, and only its admin can start it.
- **The layout loads nothing from a server** (`service/mailhtml`): no remote
  image, font or script, as each tells its server who opened the email. The one
  image, the icon, goes inside the email and is shown by `cid:`: Gmail drops SVG
  and `data:`. It stands in the HTML's `multipart/related`, or it would show as
  an attachment, and only the admin's preview has it as `data:` (`InPage`). Styles are inline; the style
  element holds only what an app may drop: dark colours and phone margins.
- **A colour stands beside its background**, or an app that turns colours
  around by itself turns one of the two.
- **The button's padding is said twice**: Outlook reads only `mso-padding-alt`
  on its cell. The template drops comments, so Outlook's go through `outlook`.
- **Text and HTML come from one reading** (`read` in `render.go`), and a mark it
  does not know stays as written in both.
- **`{{name}}` is filled in after the reading** (`filled`), span by span: put in
  before it, a name is read as markdown and may be a link or a button.
- **`firstName` returns "" in any doubt**: a family name in a greeting is worse
  than no name. One word alone, or a family name of a family-name-first
  language, is doubt. The name comes with the address, in the one read.
- **A placeholder it does not know is refused in `checked`**, so no draft has one.
- **Every other email is text, and gets its HTML in `maildelivery.Send`**
  (`mailhtml.OfText`), so an add-on's looks alike with no change to it. Its
  words may be an agent's: they are never read as markdown, and the only button
  is the last line that is nothing but `Label: <the app's own address>`.
- **The inbox's preview line** (`preview`) leaves out a greeting and what the
  subject beside it says already, or every notification starts alike there.
