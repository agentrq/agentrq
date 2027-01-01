// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// One lock for every tab and the service worker, so no renewal answers after a
// switch of account that went out later and puts the old one back.
const SESSION_LOCK = 'agentrq:session'
/** How long another tab's hung renewal is waited for. */
export const LOCK_WAIT_MS = 10000

/** Runs `run`, a renewal or a switch, after any other of this browser's. */
export async function inTurn(locks, run) {
  if (!locks) return run()
  let ran = false
  try {
    return await locks.request(SESSION_LOCK, { signal: AbortSignal.timeout(LOCK_WAIT_MS) }, () => {
      ran = true
      return run()
    })
  } catch (err) {
    // Not granted: a page that may not use them, or one waited too long for.
    if (ran) throw err
    return run()
  }
}
