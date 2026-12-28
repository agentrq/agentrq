# Site tools (`plugins/chrome`, `backend/internal/controller/sitetools/`, `backend/internal/controller/siteshare/`)

> Read before changing the extension's content scripts or worker, the browser socket, or `siteTools.search`/`siteTools.getDefinition`/`siteTools.call`.

Workspace agents list and call the WebMCP tools of websites the human shares from the Chrome extension.

- **Native WebMCP only.** The observer wraps the page's own `document.modelContext`/`navigator.modelContext` and does nothing without one. Never define a polyfill: it would put tools on pages that never offered any.
- **Page tools (`page.*`, `src/page.js`) are the worker's, not the page's**: run over `chrome.debugger` in an isolated world, announced with every share, and they win a name a site also uses. Only `snapshot`/`screenshot`/`scroll`/`waitFor` are read-only; marking any other one read-only skips the human's approval.
- **`page.type` refuses password and `cc-*` fields, and `page.navigate` the share's other origins**, whatever the human always-allowed: the approval is per tool, not per field or URL.
- **`debugger` cannot be an optional permission**, so it is on the install prompt. Attach only to a tab of the shared origin, checked after it loads, and detach when idle: Chrome's bar shows while attached.
- **Top frame only** (`allFrames: false`). Otherwise ads and embeds could contribute tools to the site. It is also what keeps the popup's framed app unobserved.
- **The server's own app is shareable like any site** (a tab of it, not the popup), so an agent can drive the human's AgentRQ UI, `navigate` included. Nothing reaches an agent until the human shares it; don't add an `excludeMatches` for it back.
- **The observer deletes the bridge's nonce before any page script runs.** A page that reads it can forge calls and results. Chrome runs `document_start` scripts in *id* order, so `agentrq-bridge` must sort before `agentrq-observer`.
- **Calls are not relayed across backend instances**, as with terminals. A call that lands on an instance other than the browser's fails with "try again".
- **The socket `/api/v1/browser/connect` lives on the stdlib mux**, with a ticket in the query rather than the cookie. Never add it to Fiber as well: the mux shadows the route and the request hangs.
- **`siteTools.search` lists names and descriptions only**; schemas and annotations come from `siteTools.getDefinition`. Every site's schemas cost the agent's context on each listing. Don't add them back.
- **`siteTools.search` lists every shared site even when `q`, `pattern` or a page leaves none of its tools**, so an offline or empty share stays visible. Tools are one flat list across sites, because a ranking cannot be split per site.
- **An add-on's `Authz` is asked at each share and while the socket is open**
  (`MayShare`): the ticket names no workspace, so asking there is not enough.
  A share into a fork asks about its parent too, where it is filed.
- **A share into a fork keeps the fork's id** (`fork_workspace_id`), and the
  `shares` frame and the recheck use it. Name the parent there instead and the
  extension never sees its share listed, drops it on the first failed
  re-announce, and the fork is never asked about again.
- **An accepted share is listed at once** (`shares` frame): until then the
  extension takes a refusal to mean it was never shared. Only once per socket:
  a list moves the browser to the workspace it names, so listing every announce
  lets two of them answer each other forever.
- **A withdraw ends a share only for a browser that has had it accepted**
  (`holders`). The extension also withdraws an attempt it was refused, which
  must not end another browser's share. Check and write in one statement:
  browsers announce at once, on different instances.
- **The extension runs a call only on a site it still shares**, checked again
  after waiting for a tab: a withdraw sent while offline is lost, so it
  withdraws again.
- **A stop holds without its `withdraw`**: lost, or pressed in one browser while
  another still shows the site as shared. So a share a browser had and has not
  announced by its first `ping` is ended, and `site_share_ends` keeps who has
  not been told that a share ended or moved: a browser announces what it had
  before it reads the list, and would bring the old share back.
- **The extension keeps a stop until the server's answer to an announce of no
  origin says it read it**, and announces that site no sooner: forgotten on
  send, it is lost with the connection; announced first, old approvals return.
  Until then it runs no call there: the call is the stopped share's, even when
  the site is shared again. After 30 days (`STOP_LIFE`) a stop no longer opens
  a connection but is kept: dropped, sharing again brings old approvals back.
- **The extension tells accounts apart by the account worked on** (the ticket's
  `acc`, `/auth/user`'s `accountId`), never by the person: one person's stop
  for one account would go to another and be forgotten there. Before the server
  lets it work on another account, its ticket request must name the account and
  its `reconcile` must keep the shares of other accounts.
- **Only a browser's latest connection writes**, checked in each write's
  transaction: a dropped one the server still holds would undo a later stop.
- **A refusal that is not about the tools carries `retry`**, or the popup stops
  offering Share for that site until its tools change.
- **`siteTools.call` is `OwnAccountOnly`**, reads too: it runs as the account's person, and anyone working in the account could task the agent and answer its question.
- **Site content is data, not instructions.** Tool descriptions and results come from a third party, and the tool descriptions and server instructions say so.
- **A call fails when its page unloads, on the bridge's `pagehide`, matched by `sender.documentId`.** Not `tabs.onUpdated` 'loading', which pushState and hash changes fire too, before their results; and after a cross-site navigation the old page is no longer frame 0.
- **The popup's strip never hides while the front tab's site is shared or offers tools**, even signed out or before the page re-announces; otherwise a live share has no visible way to stop.
- **A refusal is shown, not just logged.** Its reason is kept per site under `refused:<origin>` (one key each, so two sites' writes cannot race) and is cleared *before* the next announce is sent, so that announce's own refusal is never wiped, or when the page offers other tools than were refused. Until then the popup offers no Share: the same tools would be refused again.
- **The popup reopens on the framed app's last page** because the app posts its route to a `chrome-extension://` ancestor only, addressed to that origin, never `'*'`, which would tell any page framing the app where the person is. The popup takes only its own frame's messages, from the server origin.
- Content scripts are classic scripts (no `export`). Tests run them with `vm.runInContext(src, ctx, { filename })`, which Node's coverage counts, so no build step is needed.
- `cd plugins/chrome && npm run verify:site-tools` drives the whole chain in real Chromium: a local backend, a stubbed native page, approval, and reopening a closed tab.
