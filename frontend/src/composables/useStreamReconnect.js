// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { watch } from 'vue'

/**
 * Call `reread` each time the stream opens again after its first open.
 *
 * Nothing replays what was sent while the stream was down (a drop, a restart,
 * the app back from the background), so a view that keeps what it read up to
 * date from the stream must read it again, or what changed meanwhile stays
 * missing until the page is left. The first open is skipped: it follows the
 * load that just read it.
 *
 * @param {import('vue').Ref<boolean>} isConnected  the `isConnected` of a `useEventBus`
 * @param {() => unknown} reread
 */
export function useStreamReconnect(isConnected, reread) {
  let opened = false
  watch(isConnected, (now) => {
    if (!now) return
    if (opened) reread()
    opened = true
  })
}

/**
 * Reads that a live event can overtake.
 *
 * An answer holds what the server had when the read was sent, so an event
 * applied while it was in flight is newer, and writing the answer over it
 * would roll the view back. Call `changed()` for each event the view applies;
 * `read(fetch)` fetches again until no event came in meanwhile, which costs
 * at most one request per event.
 */
export function freshReads() {
  let changes = 0
  return {
    changed() {
      changes += 1
    },
    async read(fetch) {
      for (;;) {
        const seen = changes
        const answer = await fetch()
        if (seen === changes) return answer
      }
    },
  }
}
