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
- **A licensed edition whose key does not hold locks the server**, in
  `licenselock`, outside Fiber so MCP is refused too. Never AGPL fallback: the
  human chose the lock. An expired key gets `Grace` first; a missing, forged or
  other-server key has no date to count from and locks at once. `/admin`,
  `/api/v1/auth/` and the web app stay open, or no one could save a new key.
  Every path on CoreMCP's own host (`hosts.CoreMCPHosts`) is locked: it serves MCP
  at `/`, which the path checks alone let through. `/mcp/workspace` is locked
  on every host, as a workspace's own host is. Paths are compared in
  lower case, since Fiber routes `/API/` as `/api/`, and `/slack/` is locked
  too: users work there.
- **In a region a key may name the domain instead of the app's host**, so one
  key covers every region, or any of the server's own hosts: one from before
  the regions names `app.{domain}` (`licenseNames`).
- **An expired key gets its grace only if it held**: edition and server are
  checked first, and a key not begun yet locks, whatever its end.
- **The root administrator is never kept out by the account limit**
  (`FindOrCreateUserRequest.Root`).
- **A launch in flight holds an agent seat** (`holdSeat`) until its session
  row is written, or parallel launches in an account's workspaces all pass.
