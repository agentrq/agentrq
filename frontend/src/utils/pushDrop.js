// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { PUSH_DROP_CACHE, PUSH_LAPSED_CACHE } from './personCaches'

/** How long anybody waits on the push service. */
export const PUSH_DROP_LIMIT_MS = 3000

/** Whether a push subscription still waits to be dropped. */
export const pushDropMarked = async (caches) => {
  try {
    return !!await caches?.has(PUSH_DROP_CACHE)
  } catch {
    return false
  }
}

async function drop({ registration, caches, unmarked }) {
  // Looked at again once it is this one's turn: another tab may have dropped it
  // and made the next person's own since.
  if (!unmarked && !await pushDropMarked(caches)) return true
  const { pushManager } = registration ?? {}
  // `false` is also what one already dropped answers.
  if (await (await pushManager?.getSubscription())?.unsubscribe() === false && await pushManager.getSubscription()) return false
  await caches?.delete(PUSH_LAPSED_CACHE)
  await caches?.delete(PUSH_DROP_CACHE)
  return true
}

/**
 * Drop the subscription that waits to be dropped, one tab at a time. The marks
 * stay until the push service has let it go.
 *
 * @param {object} deps
 * @param {ServiceWorkerRegistration} [deps.registration]
 * @param {CacheStorage} [deps.caches]
 * @param {LockManager} [deps.locks]
 * @param {boolean} [deps.unmarked]  the mark could not be written: drop it all the same
 * @returns {Promise<boolean>} whether none is left waiting; false too where the
 *   push service has not answered in time
 */
export async function finishPushDrop({ registration, caches, locks = globalThis.navigator?.locks, unmarked = false }) {
  if (!unmarked && !await pushDropMarked(caches)) return true
  // The limit is on the work itself: a push service that never answers would
  // keep the lock, and with it every later try.
  const run = async () => {
    let timer
    const late = new Promise((resolve) => { timer = setTimeout(resolve, PUSH_DROP_LIMIT_MS, false) })
    try {
      return await Promise.race([drop({ registration, caches, unmarked }), late])
    } finally {
      clearTimeout(timer)
    }
  }
  try {
    return await (locks ? locks.request(PUSH_DROP_CACHE, run) : run())
  } catch {
    return false
  }
}
