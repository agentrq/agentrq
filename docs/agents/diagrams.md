# Built-in drawers: math

- **Drawn in a sandboxed frame (`allow-scripts`, never `allow-same-origin`), never in the page.** On the web the page's origin holds the login cookie and on the desktop the bridge, so KaTeX's markup must not reach it.
- **The frame's origin is opaque, so everything it loads is cross-origin.** A drawer is a classic `<script src>` (a module would need a CORS header no server here sends), and KaTeX's fonts are inlined as `data:` URIs (a font fetch is CORS too).
- `frontend/drawers.vite.js` builds `drawers/` for both the web and the desktop renderer config. It stays out of the PWA precache: a drawer is fetched only when a block needs it.
