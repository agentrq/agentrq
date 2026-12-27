// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onMounted, onUnmounted } from 'vue'

/**
 * Calls fn when somebody comes back to the page: its tab is shown again, its
 * window is entered, or the network is back. For what may have changed
 * meanwhile on a page no event stream keeps up to date.
 */
export function useLookAgain(fn) {
  const shown = () => { if (document.visibilityState !== 'hidden') fn() }
  onMounted(() => {
    document.addEventListener('visibilitychange', shown)
    window.addEventListener('focus', shown)
    window.addEventListener('online', shown)
  })
  onUnmounted(() => {
    document.removeEventListener('visibilitychange', shown)
    window.removeEventListener('focus', shown)
    window.removeEventListener('online', shown)
  })
}
