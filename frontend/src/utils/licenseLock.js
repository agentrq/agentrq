// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A server whose license is locked refuses every call but sign-in with a 403
 * this header marks, and the app then shows its locked page in place of any
 * other. The admin pages stay open, for a new key.
 */
import { ref } from 'vue'

export const LOCK_HEADER = 'X-AgentRQ-License'
export const LOCKED_EVENT = 'agentrq:license-locked'
export const LOCKED_PATH = '/license-locked'

const FALLBACK = "This server's license is not valid. Ask the server's admin."

/** What the locked page says: the server's own words when it gave them. */
export const lockMessage = ref(FALLBACK)

/** The lock's refusal, rather than any other 403. */
export function isLockRefusal(res) {
  return res?.status === 403 && res.headers?.get(LOCK_HEADER) === 'locked'
}

/** Records the lock and tells the app, which moves to the locked page. */
export function noteLock(message, target = window) {
  lockMessage.value = message || FALLBACK
  target.dispatchEvent(new CustomEvent(LOCKED_EVENT))
}

/** Wraps a fetch so a lock refusal met mid-session is noted. */
export function watchForLock(fetchImpl) {
  return async (input, init) => {
    const res = await fetchImpl(input, init)
    if (isLockRefusal(res)) {
      const body = await res.clone().json().catch(() => null)
      noteLock(body?.error?.message)
    }
    return res
  }
}
