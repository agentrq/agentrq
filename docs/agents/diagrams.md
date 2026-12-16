# Built-in diagrams: mermaid and math

- **Drawn in a sandboxed frame (`allow-scripts`, never `allow-same-origin`), never in the page.** On the web the page's origin holds the login cookie and on the desktop the bridge, so mermaid's or KaTeX's markup must not reach it.
- **The frame's origin is opaque, so everything it loads is cross-origin.** A drawer is a classic `<script src>` (a module would need a CORS header no server here sends), and KaTeX's fonts are inlined as `data:` URIs (a font fetch is CORS too).
- **The frame's `script-src` is `'self' app:`, never `'self'` alone.** In a sandboxed frame WebKit's `'self'` matches no `app://` URL, so nothing draws in the desktop app on macOS or Linux, while the web and Windows still work.
- **The frame reports its height again whenever `#root` resizes, not only after drawing.** A wide diagram is scaled to the frame's width, so a column that widens later makes it taller, and a height measured once cuts its bottom off.
- **An HTML attachment is framed twice (`drawers/htmlPage.js`)**: a frame's policy does not stop it navigating itself, with data in the URL; its parent's does. Drop the outer frame and the file can send out what it holds. `html` is no entry of `BUILT_IN_DRAWERS`, or every ```` ```html ```` fence would be drawn.
- `frontend/drawers.vite.js` builds `drawers/` for both the web and the desktop renderer config. It stays out of the PWA precache: mermaid alone is 3.4 MB.
- **Mermaid stays on 11.x**: 12 depends on elkjs (EPL-2.0 or GPL-3.0), which the licence review refuses. Its own older KaTeX, which carries an advisory, is overridden to ours in `package.json`.
- **A rich block's Copy button is only `data-copy-text`; App.vue's delegated handler copies it.** That handler sits on the app root, so a dialog teleported to `<body>` (Expand) gets no Copy. Code and diagram blocks share the `.rich-*` classes in `style.css`, since markdown's are built in the DOM.
