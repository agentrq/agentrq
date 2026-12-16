// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Showing an HTML file somebody else wrote, without letting it near this origin.
 *
 * Two frames, both `sandbox="allow-scripts"` and never `allow-same-origin`. The
 * outer is this document, served with a policy of its own (`drawers.vite.js`);
 * the inner is the file, as its `srcdoc`, which inherits that policy. The outer
 * one is what stops the file sending anything out by navigating itself: a
 * frame's own policy does not govern where it goes, its parent's does.
 */

/** Inline only, and no network: what the file reads cannot be sent anywhere. */
export const HTML_PAGE_CSP = [
  "default-src 'none'",
  "script-src 'unsafe-inline'",
  "style-src 'unsafe-inline'",
  'img-src data: blob:',
  'font-src data:',
  'media-src data: blob:',
  "form-action 'none'",
  "base-uri 'none'",
].join('; ');

/** The outer document: asks for the file with `ready`, and frames what it is sent. */
export function htmlPageDocument() {
  return `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="${HTML_PAGE_CSP}">
<style>html, body, iframe { display: block; margin: 0; border: 0; width: 100%; height: 100%; }</style>
</head>
<body><script>
addEventListener('message', function (event) {
  if (event.source !== parent || !event.data || event.data.type !== 'draw') return;
  var page = document.createElement('iframe');
  page.setAttribute('sandbox', 'allow-scripts');
  page.srcdoc = event.data.html;
  document.body.replaceChildren(page);
});
parent.postMessage({ type: 'ready' }, '*');
</script></body>
</html>
`;
}

/**
 * A click on a link in the file: one within the page scrolls there, which a
 * `srcdoc` does not do by itself, and any other does nothing, since following
 * it would leave the browser's "blocked" page in place of the file.
 *
 * Runs inside the file, from its source text: it may use nothing outside itself.
 */
export function followInPage(event) {
  const link = event.target.closest?.('a[href], area[href]');
  if (!link) return;
  event.preventDefault();
  const href = link.getAttribute('href');
  if (href.startsWith('#')) document.getElementById(decodeURIComponent(href.slice(1)))?.scrollIntoView();
}

/** The file as it is framed. The handler goes last: before a doctype, it would mean quirks mode. */
export function framedHtml(html) {
  return `${html}<script>addEventListener('click', ${followInPage}, true)</script>`;
}
