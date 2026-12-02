// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The page inside the desktop side panel, behind one interface.
 *
 * `SidePanel.vue` never touches a guest directly: the shell decides what the
 * guest is. The desktop app (agentrq/agentrq-desktop) supplies a native child
 * webview through {@link registerPanelGuest}.
 *
 * Which one is chosen by the shell's own declaration, `window.agentrq.sidePanel
 * .guest` — never by probing for what the runtime supports, which says what it
 * can do and not what the shell has set up around it.
 *
 * A guest answers:
 *   mount(host, url)  loadURL(url)  goBack()  goForward()  reload()  stop()
 *   canGoBack()  canGoForward()  focus()
 *   findInPage(text, { forward, findNext })  stopFindInPage(action)
 *   setVisible(bool)  setDragging(bool)  destroy()
 *   on(event, listener) → unsubscribe, for:
 *     loading   (boolean)
 *     navigate  ({ url, inPage })            — the main frame's only
 *     found     ({ active, total })
 *     fail      ({ code, description })   — the main frame's only, and never
 *                                            a navigation replaced by another
 */

const implementations = new Map();

/** Let a shell supply its guest, by the name it declares. */
export function registerPanelGuest(kind, factory) {
  implementations.set(kind, factory);
}

/**
 * The guest the shell declared.
 *
 * @param {object} [options]
 * @param {{ guest?: string }} [options.bridge]  `window.agentrq.sidePanel`
 * @param {object} [options.options]  handed to the implementation
 */
export function usePanelGuest({ bridge = globalThis.window?.agentrq?.sidePanel, options } = {}) {
  const kind = bridge?.guest;
  if (!kind) throw new Error('The shell names no side panel guest');
  const factory = implementations.get(kind);
  if (!factory) throw new Error(`Unknown side panel guest: ${kind}`);
  return factory(options);
}
