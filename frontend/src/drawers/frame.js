// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What runs inside a built-in drawer's frame: receive, draw, measure, report.
 *
 * The same messages as an extension's drawer frame (`ready`, then `draw` in and
 * `drawn` or `failed` out), so `DrawerFrame.vue` hosts either one unchanged.
 * Only the page that framed this document is listened to.
 */
export function serveDrawer(draw, { win = window, doc = document } = {}) {
  const root = doc.getElementById('root');
  const post = (message) => win.parent.postMessage(message, '*');

  // Whether a drawing is on screen, and the height last reported for it.
  let shown = false;
  let reported = 0;

  const measure = () => {
    reported = Math.max(Math.ceil(root.getBoundingClientRect().height), 1);
    post({ type: 'drawn', height: reported });
  };

  // A drawing scaled to the frame's width grows taller when the frame widens
  // after it was measured: measured once, its bottom would be cut off.
  new win.ResizeObserver(() => {
    if (shown && Math.max(Math.ceil(root.getBoundingClientRect().height), 1) !== reported) measure();
  }).observe(root);

  win.addEventListener('message', async (event) => {
    const request = event.data;
    if (event.source !== win.parent || request?.type !== 'draw') return;

    shown = false;
    try {
      root.replaceChildren();
      if (request.colour) doc.body.style.color = request.colour;
      // For what the drawer adds around the drawing, such as zoom buttons.
      doc.documentElement.dataset.theme = request.theme === 'dark' ? 'dark' : 'light';
      // `wide`: drawn in the dialog that opens it to read, so drawn larger.
      await draw(root, request.source, { theme: request.theme, wide: request.wide === true });
      // Now, and again on the next frame if one ever comes: a window that is
      // not painting never runs the callback, and the block would wait forever.
      shown = true;
      measure();
      win.requestAnimationFrame(measure);
    } catch (error) {
      root.replaceChildren();
      post({ type: 'failed', reason: String(error?.message ?? error).split('\n')[0] });
    }
  });

  post({ type: 'ready' });
}
