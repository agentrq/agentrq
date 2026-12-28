# Desktop app (`desktop/`)

> Read before changing anything under `desktop/` — or any frontend code, since the desktop app renders all of it. The app itself is in [agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop), with its own notes; user-facing docs are [`docs/DESKTOP.md`](../DESKTOP.md).

The desktop app (Tauri) lives in agentrq-desktop, which pins this repository and
builds from it: `frontend/`, the renderer entry in `desktop/src/renderer`, the
bridge contract in `desktop/src/contract.js`, and the extension host in
`desktop/src/main/extensions` and `desktop/src/main/side-panel`. **CI here cannot
see it break**: a change to any of those reaches the app when agentrq-desktop
moves its pin, which it does by itself on each release here, and fails there.
A release that changes `desktop/` code waits there for a review, since it may
need porting to Tauri. No workflow here runs `desktop/`'s tests
either: run `npm run test:coverage` there (and agentrq-desktop's core
`cargo test`, which reads files from here) before pushing a change to it.

The app renders the *same* Vue application as the browser. Both call
`createAgentRQApp({ history, platform })` from `frontend/src/app.js`, so there is
exactly one route table — **never add a route anywhere else**, or the two builds
drift apart silently.

## Rules the shared code depends on

- **Never introduce an absolute API URL in frontend code.** The app serves the
  renderer from its own origin and proxies `/api`, `/mcp` and `/.well-known`
  to the server, where its cookie jar holds the `at` cookie. An absolute URL
  works in the browser and becomes a cross-origin request with no cookie in
  the app.
- **Never relax backend CORS to accommodate the desktop app.** It does not need
  it, and doing so widens the attack surface of every deployment.
- **`img-src` allows any `https:` host, on purpose.** A profile picture is the
  server's bucket or any operator-added OAuth2 provider; a host list broke
  every avatar in v0.16.0.
- **`window.agentrq` is `desktop/src/contract.js`, member for member.**
  The app's bridge is tested against that list, so a member, a command or a
  payload key added or renamed there is a change in agentrq-desktop too. Components branch on
  `usePlatformStore()`, never on user-agent sniffing or probing for
  `window.agentrq`.
- **Links leave for the real browser; the AgentRQ sign-in may not.**
  The app's `core::links` keeps auth URLs on the configured server in-app,
  because the `at` cookie has to land in the app's jar.
- **Never make a `file:` URL followable.** Message bodies are agent-written.
  Rendered markdown strips the href and parks the URL in `data-file-url`
  (`frontend/src/utils/markdown.js`); clicking it is a bridge request.
- **Another region is another server: move the profile, never leave.** The
  sign-in page moves to a region with `connection.save(appUrl)`; a link to its
  address would open the browser, where the app's session is not. The home
  region's address with no region is the home region, not another: a sign-in
  finishes where it started (`hosts.SignInOrigin`), so never move a profile off it.
  A provider sign-in is also bound to the cookie jar that started it (the
  `agentrq_signin` cookie), so one that starts in the app and finishes in the
  real browser fails, on purpose: it is what stops login CSRF.
- **Copying goes through the shell on desktop.** `navigator.clipboard.writeText`
  throws in a window that is not frontmost, so `writeClipboard` prefers
  `window.agentrq.clipboard`.

## Two traps that are invisible in source

- **Tailwind scans from the build root.** The app's renderer build is rooted
  outside `frontend/`, so a class used only in a file outside it is silently
  dropped from the stylesheet. `frontend/src/style.css` declares `@source './'`,
  and desktop-only *views* live in `frontend/src/desktop/` for that reason.
- **macOS hides the title bar, so the page owns the window.** A window with no
  title bar cannot be dragged until the page marks a region with
  `data-tauri-drag-region="deep"`, and the traffic lights are drawn over the
  page's top-left. Both are gated on `platformStore.isMacDesktop`. The strip is
  `DesktopTitleBar.vue`; anything clickable in it needs
  `data-tauri-drag-region="false"`, or the drag region swallows the click. CSS
  `app-region` does nothing there: WKWebView ignores it.

- **A page names the account it was loaded for** (`utils/pageAccount.js`): on
  another account than one's own every API call carries it, so a new call goes
  through `apiFetch` (a test lists the few that need not), a stream takes
  `withPageAccountParam`, and whatever is cached is keyed by it.
  `switchAccount` (`composables/useAccountSwitch.js`) is the one way to change
  account: the server's call alone would leave the last account's copies.
