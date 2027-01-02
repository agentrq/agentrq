# Desktop app (`desktop/`)

> Read before changing anything under `desktop/`, a screen or an API response. The app itself is in [agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop), with its own notes; user-facing docs are [`docs/DESKTOP.md`](../DESKTOP.md).

Since v1.2.0 the app is native Rust (GPUI). **It runs none of this repository's
Vue code**: only attachment previews and the side panel browser are webviews.

- **A screen changed here does not change there.** agentrq-desktop pins each
  release, and one that changed `frontend/` or `desktop/` waits there for a
  review until somebody ports it to Rust. Say in the pull request what needs it.
- **The app is a second client of the REST API, with types of its own.** A
  response field renamed or removed breaks the copies people have installed,
  which no deploy here updates. Add a field instead.
- **CI here cannot see the app break.** It compares its routes with
  `frontend/src/app.js`, its requests with `frontend/src/api.js` and its features
  with `desktop/src/contract.js`, so a change to one of those fails there when
  the pin moves.
- **Its build reads icons out of source here**: paths by name from
  `frontend/src/utils/toolbarIcons.js` and `icons.js`, the Slack tab's in
  `WorkspaceSettingsView.vue`, and the files in `frontend/src/assets/agent-icons/`.
  Renaming or reformatting one stops the app from compiling.
- **`window.agentrq`, `usePlatformStore().isDesktop` and `frontend/src/desktop/`
  run in no current app.** They are what the app is compared with. Do not build a
  new desktop feature on them, and remove them only together with agentrq-desktop.
  Run `npm run test:coverage` in `desktop/` after a change there: no workflow does.

## Rules the shared code depends on

- **Never introduce an absolute API URL in frontend code.** One server answers at
  several addresses (a region's, a sub-path, a proxy's), and a request to another
  origin than the page's carries no `at` cookie.
- **Never relax backend CORS to accommodate the desktop app.** It calls the API
  from Rust, where CORS does not apply, and doing so widens the attack surface of
  every deployment.
- **Never make a `file:` URL followable.** Message bodies are agent-written.
  Rendered markdown strips the href and parks the URL in `data-file-url`
  (`frontend/src/utils/markdown.js`); clicking it copies the path. The app only
  shows such a file in its folder.
- **A provider sign-in is bound to the cookie jar that started it** (the
  `agentrq_signin` cookie), so one that starts in the app and finishes in the real
  browser fails, on purpose: it is what stops login CSRF. The app signs in
  inside its side panel for that reason. It also finishes at the address it
  started from (`hosts.SignInOrigin`).
- **`agentrq-tauri` stays**: the command, the bundle id
  `com.agentrq.desktop.tauri`, and the link scheme `agentrq-tauri://` beside
  `agentrq://`, which is the one to write. Links, scripts and updates of installed
  apps depend on them.

## In the frontend

- **Tailwind scans from the build root**, so a build rooted outside `frontend/`
  silently drops a class used only there. `frontend/src/style.css` declares
  `@source './'` for that reason: keep it.
- **A page names the account it was loaded for** (`utils/pageAccount.js`): on
  another account than one's own every API call carries it, so a new call goes
  through `apiFetch` (a test lists the few that need not), a stream takes
  `withPageAccountParam`, and whatever is cached is keyed by it.
  `switchAccount` (`composables/useAccountSwitch.js`) is the one way to change
  account: the server's call alone would leave the last account's copies.
