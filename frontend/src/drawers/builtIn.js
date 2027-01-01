// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The formats AgentRQ draws itself, and the document each one is drawn in.
 *
 * Read by the build (`drawers.vite.js`), which writes one document and one
 * script per format into `drawers/`, and by the app, which frames them.
 *
 * The frame is sandboxed with no `allow-same-origin`, so its origin is opaque
 * and every request it makes is cross-origin. That is why the drawer is a
 * classic `<script src>` rather than a module (a module needs a CORS header no
 * server here sends), and why fonts travel inside the script as `data:` URIs.
 */
/** The fence languages that are drawn. */
export const BUILT_IN_DRAWERS = Object.freeze(['mermaid', 'math']);

export function isBuiltInDrawer(format) {
  return BUILT_IN_DRAWERS.includes(String(format ?? '').toLowerCase());
}

/** How many characters are worth drawing: the drawer parses them while the message is read. */
export const MAX_SOURCE = 20000;

/** How long a mermaid diagram may be: its parser runs while the message is read. */
export const MAX_MERMAID_LINES = 400;

/** `%%{init: …}%%`, which could set mermaid's own security level from the source. */
const INIT_DIRECTIVE = /%%\s*\{\s*init\s*:/i;

/**
 * What `DiagramBlock` draws for a fence, or null to leave it a code block:
 * empty, too long, or asking to reconfigure mermaid. The text is what somebody
 * needs to see what is wrong, so a refusal is never an error.
 */
export function builtInBlock(language, source) {
  const format = String(language ?? '').toLowerCase();
  const text = String(source ?? '');
  if (!isBuiltInDrawer(format) || !text.trim() || text.length > MAX_SOURCE) return null;
  if (format === 'mermaid' && (INIT_DIRECTIVE.test(text) || text.split('\n').length > MAX_MERMAID_LINES)) return null;
  return { format, source: text };
}

/**
 * Nothing but the drawer's own script, inline styles and inlined images.
 * In an opaque-origin frame `'self'` matches an http(s) document URL, but in
 * WebKit not the desktop app's `app://` one: **`app:` is what lets the drawer
 * run on macOS and Linux desktop**, and it matches nothing on the web.
 * No network: what the frame was handed cannot be sent anywhere.
 */
export const FRAME_CSP = [
  "default-src 'none'",
  "script-src 'self' app:",
  "style-src 'unsafe-inline'",
  'img-src data: blob:',
  'font-src data:',
  "connect-src 'none'",
  "form-action 'none'",
  "base-uri 'none'",
].join('; ');

/**
 * The document a built-in format is drawn in, loading `./<script>`: the build
 * names the script for its content (`drawers.vite.js`), so the server lets
 * browsers keep it; dev serves `<format>.js`.
 */
export function frameDocument(format, script = `${String(format).toLowerCase()}.js`) {
  if (!isBuiltInDrawer(format)) throw new Error(`No built-in drawer for "${format}".`);
  return `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="${FRAME_CSP}">
<style>
  *, *::before, *::after { box-sizing: border-box; }
  html, body { margin: 0; padding: 0; background: transparent; }
  body { font-family: system-ui, -apple-system, sans-serif; font-size: 13px; line-height: 1.5; overflow: hidden; }
  #root { display: inline-block; min-width: 100%; }
  #root svg, #root img { max-width: 100%; height: auto; }
</style>
</head>
<body><div id="root"></div><script src="./${script}"></script></body>
</html>
`;
}
