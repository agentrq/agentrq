# Slack

- **A channel id alone never names a workspace.** Two Slack teams can share a
  channel (Slack Connect), so a command, a mention and a button all count only
  for a link whose `TeamID` the signed request names (`controller/slack/teams.go`).
  A new way in from Slack must pass its teams too.
- **Only the connected side answers and approves** (`ownSide`), on proof of the
  person's own workspace (`user.team_id` or `user_team`, never `team`): a new
  way to act from Slack goes through it. Never judge by how the channel looks
  when asked: it may have been disconnected since. Slack names no `user_team`
  in an ordinary channel, so there the signed event's own shared flag counts.
- **A link connected before `files:read` has no file access**: ask `files.info`
  only when a file fails, say so once a thread, and keep everything else working.
- **Connecting again never costs a working link**: refuse whatever the new bot
  cannot be shown to see, and end no token on refusal (one bot per team).
  Save only over the link as read (`ReplaceSlackWorkspaceLink`): a plain save
  brings back one disconnected while Slack answered.
- **A notice Slack may have keeps its claim**: released on a refusal alone
  (`IsRefusal`), or a lost answer posts it twice.
- **An organisation-wide install has no team**: its link stores the
  organisation's id as `TeamID`, and requests carry both ids. Matching the
  team alone locks these installs out.
- **A moved task leaves its Slack thread behind**, so a mention also counts
  through any link its account still has on the thread's channel
  (`mentionLink`). No link there means disconnected: the mention is ignored.
- **An event names only one of the installs that see it**, so a mention in a
  channel shared with another organisation, or between teams of one, may name
  the other team. There the link's own bot in the text decides.
- **`EnterpriseID` nil is not known, empty is none**: links saved before the
  column was kept have nil until Slack is connected again or it is learnt.
  Never write one for the other: beside an organisation-wide install, not known
  counts as taken, until the link's own token says which it is (`claimChannel`).
- **A link with no `TeamID` is an old organisation-wide install** and takes no
  command: the first one in its channel asks Slack which team the link's own
  token is of and keeps the answer (`learnTeams`).
- **Save a channel with `ClaimSlackWorkspaceLink`**, never a check and then a
  save, or `ClaimSlackWorkspaceChannel` when no new token comes with it: a token
  read and written back undoes `agentrq rekey`. The channel a link already has
  is saved without it: older links may share one, and must keep working.
- **Two accounts on one channel in one team: `/t` makes no task**, and says so,
  unless the channel was made for one of them (`AutoCreated`), whose it stays
  while that workspace is archived. Nothing else says which one is meant.
- **A permission button names its card**, in the place a request id had until
  v0.31, and its value (`card`) tells the two apart: posted buttons outlive an
  update. An old one's request id may hold colons, so the fields before it are
  read from the left and the answer from the right. Keep the `task_permission:`
  prefix and the workspace after it: the cluster proxy routes a click by them.
- **Allow stands only beside the whole input** (`service/toolinput`, and
  `useToolInput.js` for the app's lists, with one set of cases). Too long, cut by
  its agent, or not sent: a link to the task instead. The description is the
  agent's words and is never shown unmarked, in push and email too.
  An Allow counts only from a row of buttons called `input_shown`: older messages
  live on and never showed the input. The row says it and not the button's value,
  which an older server beside this one would take for a request id.
- **What an agent sent goes to Slack as plain or preformatted text**, never
  mrkdwn: there it could draw links, mentions and code of its own.
- **A card that still waits keeps its buttons** when a click is refused: an
  agent that asks again, after a restart or on another server, reuses its card
  and no new buttons are posted.
- **A task's buttons go only for a task that is closed or deleted**: any other
  refusal may pass, and Slack posts them once.
- **A press is answered by its `response_url` when the token cannot be read**,
  only at `hooks.slack.com`: the URL comes from the request.
- **A press names another task only in the linked channel**: its card stays
  in the old one after the workspace is linked elsewhere.
- **Never post an error's own text**: others read the channel. A sentence
  written for the person is an `entity.AnswerRefusal` or listed in
  `taskRefusals`; anything else is told as `answerNotSaved`, and logged.
- **`OnMessageUpdated` writes Slack answers too**: a held answer is delivered
  after its click left the message saying that it had not been.
- **A moved task's messages are changed through the account's link on their
  channel** (`messageLink`): its new workspace may have no channel, or another.
- **A message waits for its task's thread** (`threads`): an agent may ask while
  the thread is still being posted, and its buttons would go nowhere.
- **Who pressed a permission button goes with the verdict**, which writes it on
  the card. Written from here, a click that is refused leaves its name there.
- **`slackctrl.Accounts` and the controller pick a command's link with the same
  `commandLink`**, or a cluster runs it on the wrong owner.
- **End a token (`controller/slacklinks`) before a link that holds it is
  deleted**, and only where no link left may use its bot: `auth.revoke` takes
  the bot out of its team's channels, for every workspace linked there.
- **Drop a link as dead only on `token_revoked` or `account_inactive`, asked
  again with its token**: an uninstall event can arrive after a reinstall, and
  `invalid_auth` may be only an IP allowlist.
- **`channel_not_found` deletes the link only when it is the link's own
  channel** (`DeleteSlackWorkspaceLinkTo`): a moved task still posts to its old
  thread, which the new workspace's team may not have.
- **A connect is bound to the signed-in account, not to a browser's cookie.**
  The desktop app opens Slack in the real browser, which has another cookie
  jar: a cookie would stop everybody who starts there. So `/slack/oauth/callback`
  only goes on to the web app's `/slack/callback`, which posts with the session
  and can sign the person in first (`meta.resume`).
- **Check a connect's state before spending it**: its account and workspace
  first, then `RedeemOAuthCode`, then Slack. Spent first, a stranger opening
  the link would use up the person's own.
- **A Slack file is fetched only from `files.slack.com`**, redirects too, by the
  Slack service (`DownloadFile`): the request carries the bot token. A remote
  file's address is whoever added it's, so it is named in the message, never
  fetched.
