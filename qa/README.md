# QA: end-to-end sanity checks

Playwright tests that drive the real web app against a real backend, to check
the interactions between the two after a change. Nothing is stubbed. The suite
starts its own Go server, on an empty SQLite database, and its own vite dev
server, then signs in as the root user.

## Run it

```sh
cd qa
npm ci
npx playwright install chromium   # once
npm test
```

It takes about half a minute once Go has built the server; the first build is
slower. Go and Node must be on `PATH`. The frontend's dependencies must be
installed (`cd frontend && npm ci`).

The servers are started on ports **3911** (backend) and **5912** (frontend),
never 3000/5173, so a dev server you are already running is left alone. If
something is already listening on those ports, it is reused instead, except
under `CI`.

On Postgres 18, with docker: `./postgres.sh forks.spec.js` builds the
server and runs the specs named, or all of them, in a container beside a
Postgres one, on a fresh database each run.

Run some of the specs by naming them: `npx playwright test escape forks`.

## In CI

The **Browser tests** workflow (`.github/workflows/browser-tests.yml`) runs the
whole suite on SQLite and on Postgres, side by side, for a pull request or a
push to `main` that touches the web app, the server or these tests.

- A failed test is tried once more. One that passes only then is listed as
  **flaky**, and the run is still red: the second try starts in a new
  workspace, which can hide a real fault.
- A red run keeps `failed-sqlite` or `failed-postgres` for seven days, at the
  bottom of its page: each failed test's screenshot and trace, and the
  server's log. Open a trace with `npx playwright show-trace trace.zip`.
- Anyone may download those files, so `.github/scripts/qa_artifacts.py` takes
  the tokens out first. A trace has no film, and a test whose page got or
  showed a token no screenshot; the trace still shows the page at each step.
  The script knows a token by its name or its form: add a new kind of token
  there, with a test.
- The job's log hides only the tokens the run makes for itself. An error that
  prints a value may show another one; it opens nothing once the run is over.

## Add-ons' specs

An add-on's repository runs its specs with this rig: its Playwright config
imports `playwright.config.js` from here, points `testDir` and `testMatch` at
its own specs, and gives the backend its settings (`QA_BACKEND_CMD` is the
server built with the add-on in). The specs import `lib/` from here.

## What it covers

| Spec | Checks |
| --- | --- |
| `approvals.spec.js` | An agent asks to run something. The board, a workspace's list and the list of every workspace show the command beside Allow, hidden characters written out; one too long for them has a way to the task instead. The task page marks the agent's description as its own words. The agent hears each answer. |
| `escape.spec.js` | Escape closes the attachment preview, and the new task form even while typing in it. With the task finder open over the form, the first Escape closes only the finder. |
| `analytics.spec.js` | A workspace's stats and task latency answer for every range and aggregate, and the cards show the server's numbers. The account's Performance tab loads. |
| `forks.spec.js` | Fork a workspace from the sidebar menu. Merge is refused while a task is unfinished, both in the menu and by the server (409). Then the fork merges, and its task moves to the parent. |
| `sidebar-line.spec.js` | The arrow that folds the sidebar, the logo and the name are on one line with the title row of every page (title, status dot, way back, buttons), in a browser, zoomed, and with a chat beside the page; on the macOS desktop with a task's, where the page starts at one height with and without workspace tabs. A phone's titles stay where they were. |
| `workspaces.spec.js` | A workspace created, renamed and deleted through the API, and a fork made and merged that way (in `forks.spec.js`), change the open page's sidebar without a reload. |
| `queue-two-tabs.spec.js` | One tab queues 200 messages while another sends its own from the same queue: both tabs still have every one, in order. |
| `send-delay-reload.spec.js` | A message whose tab is reloaded or closed during the send delay is there when the task is opened again, and goes only by Send Now. With the task open in two tabs it is posted once, also when both send it at the same moment. |
| `tasks.spec.js` | Dragging a card into Done completes the task. Deleting from the task list removes the row. A delete the server refuses (the task was deleted elsewhere) is reported. |
| `admins.spec.js` | The superadmin sets the OIDC provider (a stand-in the test runs) and adds an admin, who signs in with it, sees the Admins page read-only and is refused adding one (403). Someone on no list is refused. Deleted, the admin is signed out at once and cannot sign in again. |
| `config-history.spec.js` | A config save goes through at once, with the reason written beside Save or without one, and on a phone that line covers no setting being typed in. The History tab shows the version it replaced, by whom and why, or that no reason was given; rolling back puts the old settings back as a new version, its reason marked `[ROLLBACK]`. |
| `admin-hooks.spec.js` | The operator adds the built-in hooks on the admin page, upgrades one, is refused a module that is another hook, turns one off and deletes one. |
| `hooks.spec.js` | A registration of the generic hook made on the Events page, routed to an event. A request to its URL with the right token and secret becomes a task, once: a resend is a duplicate. A wrong secret is taken and then rejected; no token, a wrong token or a deleted registration is 404. The delivery log shows each. |
| `linear-hook.spec.js` | The Linear hook set up as `docs/LINEAR.md` says: registered with a stand-in secret, Linear's signed requests are rejected until Edit registration takes the webhook's signing secret. Then an issue labelled `agent` becomes one task named after the issue, and a move on a board fires nothing. |
| `account-settings.spec.js` | The account menu opens Settings. A clock picked there (12h or 24h) is saved, kept after a reload, and used for the times on a task and in the schedule's time fields. An account preset added there is offered in a workspace's new task form. Connections shows GitHub because the run's GitHub App is set up; Profile shows the signed-in name and email, and Export my data downloads a .json.gz holding the workspace and its task; a third export in a day is refused (429) and the page says when the next is allowed. |
| `account-import-older.spec.js` | A file of v0.28.5 comes in with the advice to wait, and the updated server's file completes it. The files an import lists: which follow, which stay and why, the count once it is done, and Stop fetching, at a host that never answers. `QA_IMPORT_FILE_HOSTS` and `QA_IMPORT_FILE_LINK` name a real one, to see a file come. |
| `launch-shortcuts.spec.js` | The installed app's icon shortcuts: `?shortcut=find-task` opens the task finder and `?shortcut=new-task` asks which workspace, and both drop the query. |
| `app-badge.spec.js` | The installed app's icon badge counts the tasks waiting on the person, live: one more when a task is blocked, back again when it completes. |
| `waiting-message.spec.js` | Messages sent while the agent's connection is down say "Not with the agent yet" after ten seconds, without moving the page. Back on its stream, the agent gets them, and the line goes without a reload. A message sent while the task page still loads is shown without a reload. |
| `mcp-sessions.spec.js` | A workspace's MCP session id is a signed token holding only the handshake, and opens nothing without the bearer token. After the backend restarts, a call is 404 until the client reopens its push stream; then the session carries on: calls, the stream, and a task pushed to it. Forged, foreign and deleted ids are 404. The server speaks 2025-11-25 and 2025-06-18, and refuses 2026-07-28 with the versions to fall back to. |
| `diagrams.spec.js` | A message's ```` ```mermaid ```` diagram and ```` ```math ```` equation are drawn by the web app itself, in sandboxed frames, and a broken equation shows KaTeX's reason above its TeX. The Code switch shows the source, Copy carries it, and Expand opens the drawing wide in a dialog that Escape closes. |
| `html-preview.spec.js` | An HTML file on a task, or linked from a Pano doc, is shown in a sandboxed preview: it draws and its script runs, but the app, its storage and the network are out of its reach, even by navigating itself. Its in-page links scroll; a link out of it does nothing. It opens in full screen at every size, and one click closes it. A very long file name leaves the buttons on screen. |
| `text-preview.spec.js` | A markdown file on a task opens as a page to read: headings, tables, code and diagrams are drawn, and a script in it does not run. A switch shows it as it was written. It fits a phone and a desktop in both themes, scrolls with the keyboard, and Escape closes it. A CSV file opens as a table with the same switch, and a text file as it was written; one of 64 KB or more is only named. Code (YAML, Go) opens with its lines numbered and unwrapped, and JSON indented, each with a switch to the raw file. |
| `media-preview.spec.js` | An MP4 and an M4A on a task, sent without a type, play in the preview and skip ahead, and the server answers a part of the file as Safari asks for one. A format the browser cannot play is only named. The samples are in `media/`. |
| `settings-elsewhere.spec.js` | Two browsers on one workspace's settings. What one saves, the other shows without a reload, its Save puts nothing back, and a field changed in both is asked about before anything is written. |
| `skills.spec.js` | The skills tab lists the account's skills, with the workspace ticked for an import. An import the server refuses shows the server's own reason. The sidebar's Skills link opens the account's Skills page. |
| `license.spec.js` | An admin chooses the license before anything else, and a licensed edition needs a genuine key. A user sees the grace banner, then the locked page. On a server locked by a key naming another one, the admin pages stay open, signed in or not, and make no call to the users' API; a good key saved there unlocks it. |
| `pro-entries.spec.js` | On a server without Teams or Projects, core's Me \| Team switch shows Me, and its Team side opens a note on AgentRQ Pro with a mail link; a Projects row tagged Pro opens another. One that has Teams but turned off draws neither switch, and an older server that sends no `linkedAddons` no Pro entry. |
| `github-connect.spec.js` | With the server's GitHub App set up, the Skills tab offers Connect GitHub, linking to the app's install page with a state for the return. A return whose state was made for another account is refused (422), and the callback page says so. |

Every test also fails if the page made an API call that failed, or logged a
console error, other than the failures it causes on purpose.

## Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `QA_API_PORT` | `3911` | The backend's port. |
| `QA_WEB_PORT` | `5912` | The frontend's port. |
| `QA_ROOT_TOKEN` | a new random one | The root login token. Set it to your server's token when reusing a server you started yourself. |
| `QA_DATA_DIR` | a new temp folder | Where the backend keeps its database and files. |
| `AGENTRQ_AUTH_JWT_SECRET` | a new random one | What the server signs sessions with. A `QA_DATA_DIR` kept from an earlier run holds that run's, so set it for both. |
| `AGENTRQ_SECRETS_ENCRYPTION_KEY` | a new random one | What the server encrypts with. A `QA_DATA_DIR` kept from an earlier run holds that run's too; one from an earlier release doesn't open with it, so delete it. |
| `QA_SERVER_LOGS` | unset | Set it to show the servers' logs. |
| `QA_POSTGRES_HOST` | unset | Runs the server on the Postgres at this host instead of SQLite (user, password `postgres`, database `agentrq`). Set by `postgres.sh`. |
| `QA_BACKEND_CMD` | builds `backend/cmd/server` | The command that starts the server, such as a prebuilt binary. Set by `postgres.sh`. `lib/backend.mjs` runs it, so a test can restart it. |
| `QA_WASM_HOOKS_BUILT` | unset | The built-in hooks are already in `wasm-hooks/dist`, so the hook specs do not run `make wasm-hooks`. Set by `postgres.sh`, which builds them before its container starts. |
| `QA_BROWSER_LIBRARY_PATH` | unset | A folder of shared libraries for Chromium on a host without its system dependencies. It is given to the browser only. |

## Writing a test

- Import `test` and `expect` from `lib/fixtures.js`. The page starts signed in,
  and `workspace` is one workspace shared by the whole run.
- The server lets one user create two workspaces and ten tasks a minute. So
  seed through the helpers in `lib/app.js`, which wait out a 429, and reuse
  `workspace` rather than creating new ones.
- Wait for the request a click makes with `nextResponse`, and assert on its
  status as well as on the page.
- Give seeded rows `unique()` names: a reused server keeps its database.
- End with `traffic.expectClean()`.
