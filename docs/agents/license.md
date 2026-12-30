# The server's license

> Read before changing `service/license`, the `license` config block, or the
> sign-up, invitation or agent-launch gates.

- **The public key is agentrq-pro's** (`publicKey`): one key licenses the server
  and its add-ons, and `Host.LicenseKey` gives add-ons with no key of their own
  the server's. Change it in both repositories or neither.
- **`-tags agentrq_qa` swaps the public key for a QA one** (`qakey.go`), whose
  private half agentrq-pro's end-to-end checks publish. Never build a release
  with it.
- **`Check` passes a genuine key that has expired.** It runs at every start, and
  refusing there would keep the server from starting. Which server a key names is
  checked at run time only, for the same reason.
- **An empty edition is "not chosen yet"**: it is what makes the admin pages open
  the setup step, so never default it in base.yaml.
- **A save takes effect at once** (`appconfig.Params.Saved`), unlike every other
  block; the setup step must not wait for a restart.
- **An invitation to an address with no account takes a seat**: refusing only at
  sign-up would fail an invitation already sent. So sign-up counts invited
  seats too, apart from the address's own (`LicenseSeats`), or a stranger
  takes the seat an invitation holds.
- **With `account.signUpsOff` a reserved seat is the only way to a new
  account**, so `Host.Seats` answers full: an invitation made then holds no
  seat, or anybody could let anybody in by inviting them. Never refuse it for
  having no account: the inviter would learn who has one.
- **A licensed edition whose key does not hold locks the server**, in
  `licenselock`, outside Fiber so MCP is refused too. Never AGPL fallback: the
  human chose the lock. An expired key gets `Grace` first; a missing, forged or
  other-server key has no date to count from and locks at once. `/admin`,
  `/api/v1/auth/` and the web app stay open, or no one could save a new key.
  The web app keeps to that too: a refusal never moves an admin page to the
  locked page, and the shell makes no user calls there (`onAdminPage`).
  Every path on CoreMCP's own host (`hosts.CoreMCPHosts`) is locked: it serves MCP
  at `/`, which the path checks alone let through. `/mcp/workspace` is locked
  on every host. Paths are compared in
  lower case, since Fiber routes `/API/` as `/api/`, and `/slack/` is locked
  too: users work there. Not `/slack/callback`, a page of the web app, which
  leads to the locked page.
- **A key may name the domain instead of the app's host** (`licenseNames`), so
  one key covers agentrq-rp, which takes only the domain, and every server
  behind it. With no region, only while the app's host is the domain or under
  it: a web app elsewhere is not the domain's. In a region always, and also any
  of the server's own hosts: a key from before the regions names `app.{domain}`.
- **An expired key gets its grace only if it held**: edition and server are
  checked first, and a key not begun yet locks, whatever its end.
- **The root administrator is never kept out by the account limit**
  (`FindOrCreateUserRequest.Root`).
- **A launch in flight holds an agent seat** (`holdSeat`) until its session
  row is written, or parallel launches in an account's workspaces all pass.
- **More accounts than the key allows only warns.** It happens when a key for
  fewer is saved, or two take the last seat at once. Count as sign-up does
  (`CountUsers`: not root, not a deleted account), without invitations. An
  ended key is said first, in the one notice.
- **The count is kept 5 s** (`headcount`), or each page load is a query; a
  write here forgets it, and the admin's pages count afresh. One count runs at
  a time, for 2 s at most, or a slow database holds every page load.
- **A server reads the stored license again every 5 s** (`followLicense`), so a
  key saved on another instance counts here: without it that one goes on
  warning, or locked, until a restart.
