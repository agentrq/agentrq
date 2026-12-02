# desktop/

The AgentRQ desktop app is built in
[agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop), on Tauri.
It pins this repository as a submodule and builds from it. This folder holds the
parts it takes from here:

| Path | What the app does with it |
|---|---|
| `src/renderer/` | The renderer entry: the same `createAgentRQApp` from `frontend/src/app.js` that the browser runs |
| `src/preload/index.js` | The `window.agentrq` bridge contract. The app's bridge is tested against it member for member |
| `src/main/extensions/`, `src/main/side-panel/` | The extension host and the side panel's bridge, run by the app's extension host |
| `src/main/auth.js`, `src/main/links.js` | Sign-in and link rules the extension host and side panel share |
| `test/examples/` | Tests of the example extensions in `../examples/extensions/` |
| `src/copyright.js`, `scripts/copyright.mjs` | The repository-wide copyright check (`Copyright` workflow) |
| `src/version.js`, `scripts/check-versions.mjs` | The check that desktop, frontend and backend versions agree |

A change here reaches the app when agentrq-desktop next moves its pin; CI in
this repository cannot see it break the app, and no workflow here runs these
tests, so run them before pushing a change to this folder. See
[`docs/agents/desktop.md`](../docs/agents/desktop.md).

```bash
cd frontend && npm install      # some tests import from frontend/src
cd ../desktop && npm install
npm run test:coverage           # keep it at 100%
npm run check:versions          # desktop, frontend and backend must agree
```

Earlier releases shipped an Electron app from this folder; its last version is
v0.19.25.
