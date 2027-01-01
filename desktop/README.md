# desktop/

The AgentRQ desktop app is a native Rust app, drawn with GPUI, in
[agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop). Nothing in
this folder runs in it. Up to v0.38.0 the app showed this repository's web app in
a webview, and this folder holds what it took for that, which the native app is
still checked against:

| Path | What it is for now |
|---|---|
| `src/contract.js` | The list of what the page could ask of the desktop shell (`window.agentrq`). The native app's tests compare its own features with it, member for member |
| `src/renderer/` | The page that started the web app in the desktop shell. The native app's visual comparisons build from it |
| `src/copyright.js`, `scripts/copyright.mjs` | The repository-wide copyright check (`Copyright` workflow) |
| `src/version.js`, `scripts/check-versions.mjs` | The check that desktop, frontend and backend versions agree |

agentrq-desktop pins this repository as a submodule. A release here that changes
this folder or `frontend/` waits there for somebody to port what is needed. No
workflow here runs these tests, so run them before pushing a change to this
folder. See [`docs/agents/desktop.md`](../docs/agents/desktop.md).

```bash
cd desktop && npm install
npm run test:coverage           # keep it at 100%
npm run check:versions          # desktop, frontend and backend must agree
```
