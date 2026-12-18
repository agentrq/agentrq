// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Each page is a file of its own, fetched the first time it is opened. Once the
 * app is idle, this fetches the pages opened most ahead of that first click.
 *
 * Not when a service worker controls the page, as it already holds every file,
 * nor when the browser asks to save data. Safari has no `requestIdleCallback`,
 * so there it waits a fixed `delayMs` instead.
 *
 * A failed fetch is left silent: opening that page fetches it again, and
 * reports it then.
 *
 * @param {Array<() => Promise<unknown>>} loaders the pages' lazy imports
 * @returns {boolean} whether the fetch was scheduled
 */
export function prefetchPages(loaders, { win = window, delayMs = 2000 } = {}) {
  const nav = win.navigator
  if (nav.serviceWorker?.controller || nav.connection?.saveData) return false
  const fetchAll = () => {
    for (const load of loaders) load().catch(() => {})
  }
  if (win.requestIdleCallback) win.requestIdleCallback(fetchAll, { timeout: delayMs })
  else win.setTimeout(fetchAll, delayMs)
  return true
}
