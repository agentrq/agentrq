// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Running a diagram's drawer without letting it near this origin.
 *
 * What a drawer makes comes from a message an agent wrote, and this page holds
 * the session cookie and, in the desktop app, the bridge. So a drawer runs in a
 * frame with `sandbox="allow-scripts"` and **no** `allow-same-origin`. That
 * gives the document an opaque origin: it cannot read this page, has no bridge,
 * no cookies and no storage. It is handed source over `postMessage`, draws into
 * its own document, and posts back a height. Nothing it produces ever enters
 * this page.
 *
 * ## The one line that must never change
 *
 * Adding `allow-same-origin` makes the frame same-origin with the app and the
 * entire argument above collapses. `FRAME_SANDBOX` is asserted by a test for
 * exactly that reason.
 *
 * ## What the host keeps
 *
 * Only the drawing goes inside. The border, the format label, the Preview/Code
 * switch and the error state stay in `DiagramBlock`.
 */

/**
 * Scripts, and nothing else. **Never add `allow-same-origin`** — see above.
 */
export const FRAME_SANDBOX = 'allow-scripts';

/** How long a drawer gets before the block gives up and shows the source. */
export const DRAW_TIMEOUT_MS = 10000;

/** Messages the frame may send back. Anything else is ignored. */
export const FRAME_MESSAGES = Object.freeze(['drawn', 'failed']);

/**
 * Where a format is drawn: a document of its own in the
 * app's build (`drawers.vite.js`), same-origin and relative like every other
 * request, so the web app under a base path and the desktop app both find it.
 */
export function builtInFrameUrl(format) {
  const base = String(globalThis.window?.__AGENTRQ_BASE_PATH__ ?? '').replace(/\/$/, '');
  return `${base}/drawers/${encodeURIComponent(String(format ?? '').toLowerCase())}.html`;
}

/**
 * Reads a message from the frame, or answers null for one worth ignoring.
 *
 * The frame is sandboxed and its origin is opaque, so `event.origin` is "null"
 * and cannot identify it — the *source* is what does. Every message is checked
 * against the window that was actually created, which is why this takes it.
 */
export function readFrameMessage(event, frameWindow) {
  if (!frameWindow || event?.source !== frameWindow) return null;

  const data = event.data;
  if (!data || typeof data !== 'object') return null;
  if (data.type === 'ready') return { type: 'ready' };
  if (!FRAME_MESSAGES.includes(data.type)) return null;

  if (data.type === 'drawn') {
    const height = Number(data.height);
    return Number.isFinite(height) && height > 0 ? { type: 'drawn', height: Math.min(height, 20000) } : null;
  }

  return { type: 'failed', reason: String(data.reason ?? '').slice(0, 300) || 'This could not be drawn.' };
}
