# Built-in diagrams: mermaid and math

- **The desktop app draws its own, in Rust** (agentrq/agentrq-desktop, `src/native/crates/content/src/diagram.rs`). Nothing below reaches it: a format or a fix added here has to be ported.
- **Drawn in a sandboxed frame (`allow-scripts`, never `allow-same-origin`), never in the page.** The page's origin holds the login cookie, so mermaid's or KaTeX's markup must not reach it.
- **The frame's origin is opaque, so everything it loads is cross-origin.** A drawer is a classic `<script src>` (a module would need a CORS header no server here sends), and KaTeX's fonts are inlined as `data:` URIs (a font fetch is CORS too).
- The `app:` in the frame's `script-src` is left from the desktop app that showed this web app from `app://`. No current app needs it.
- **The frame reports its height again whenever `#root` resizes, not only after drawing.** A wide diagram is scaled to the frame's width, so a column that widens later makes it taller, and a height measured once cuts its bottom off.
- **An HTML attachment is framed twice (`drawers/htmlPage.js`)**: a frame's policy does not stop it navigating itself, with data in the URL; its parent's does. Drop the outer frame and the file can send out what it holds. `html` is no entry of `BUILT_IN_DRAWERS`, or every ```` ```html ```` fence would be drawn.
- `frontend/drawers.vite.js` builds `drawers/` for the web, and for the screens agentrq-desktop compares its own with. It stays out of the PWA precache: mermaid alone is 3.4 MB.
- **A drawer's script is named for its content (`mermaid-<hash>.js`), its document not.** The server keeps such a name for a year (`namesHashedFile`, whose pattern `hashedScriptName` must match): a fixed script name would leave browsers on an old drawer after a release.
- **Mermaid stays on 11.x**: 12 depends on elkjs (EPL-2.0 or GPL-3.0), which the licence review refuses. Its own older KaTeX, which carries an advisory, is overridden to ours in `package.json`.
- **A rich block's Copy button is only `data-copy-text`; App.vue's delegated handler copies it.** That handler sits on the app root, so a dialog teleported to `<body>` (Expand) gets no Copy. Code and diagram blocks share the `.rich-*` classes in `style.css`, since markdown's are built in the DOM.
