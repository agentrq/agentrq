// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Says where a download went once the desktop app has saved it.
 *
 * A browser shows its own downloads; the desktop webview shows nothing, so
 * without this a saved file left no trace on screen. The shell reports each
 * download as it ends, and this turns that into a toast whose link reveals
 * the file. Only the shell's own id goes back, never the path.
 */

/** Long enough to read the path and reach "Show in folder". */
export const SAVED_DURATION = 10_000

/** The last part of a path, whichever separator the OS uses. */
export const fileName = (path) => String(path || '').split(/[\\/]/).filter(Boolean).at(-1) || ''

/**
 * @param {object} downloads  `window.agentrq.downloads`
 * @param {object} toasts     `useToasts()`
 * @returns {() => void} unsubscribe; a no-op without the bridge
 */
export function watchDesktopDownloads(downloads, { addToast, notifyError }) {
  if (!downloads?.onFinished) return () => {}
  return downloads.onFinished(({ id, path, ok }) => {
    const name = fileName(path)
    if (!ok) {
      notifyError(name ? `Could not save ${name}.` : 'The download did not finish.', 'Download failed')
      return
    }
    // Without a path there is nothing to name or reveal, but it did finish.
    if (!name) {
      addToast('The download finished.', 'success', 'Downloaded')
      return
    }
    const reveal = async () => {
      const shown = await downloads.reveal(id).catch(() => false)
      if (!shown) notifyError(`${name} has been moved or deleted.`, 'Could not show it')
    }
    addToast(path, 'success', `Downloaded ${name}`, SAVED_DURATION, { label: 'Show in folder', run: reveal })
  })
}
