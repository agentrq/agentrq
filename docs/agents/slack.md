# Slack

- **A channel id alone never names a workspace.** Two Slack teams can share a
  channel (Slack Connect), so a command, a mention and a button all count only
  for a link whose `TeamID` the signed request names (`controller/slack/teams.go`).
  A new way in from Slack must pass its teams too.
- **An organisation-wide install has no team**: its link stores the
  organisation's id as `TeamID`, and requests carry both ids. Matching the
  team alone locks these installs out.
- **A moved task leaves its Slack thread behind**, so a mention also counts
  through any link its account still has on the thread's channel
  (`mentionLink`). No link there means disconnected: the mention is ignored.
- **An event names only one of the installs that see it**, so a mention in a
  shared channel may name the other side's team. There the link's own bot in
  the text decides.
- **Save a channel with `ClaimSlackWorkspaceLink`**, never a check and then a
  save, or `ClaimSlackWorkspaceChannel` when no new token comes with it: a token
  read and written back undoes `agentrq rekey`. The channel a link already has is saved without it: links from before
  the rule may share one, and must keep working.
- **Two accounts on one channel in one team: `/t` makes no task**, and says so,
  unless the channel was made for one of them (`AutoCreated`). Picking either
  would hand one account's task to the other.
- **`slackctrl.Accounts` and the controller pick a command's link with the same
  `commandLink`**, or a cluster runs it on the wrong owner.
- **`channel_not_found` deletes the link only when it is the link's own
  channel** (`DeleteSlackWorkspaceLinkTo`): a moved task still posts to its old
  thread, which the new workspace's team may not have.
