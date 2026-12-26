// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the page holds in memory for the person signed in.
 *
 * Signing out does not reload the page, so anything kept at module level, in a
 * store or in the shell is still there for the next person unless it says here
 * how to forget it.
 */

/** Whose data this browser holds. Kept when a session expires. */
export const OWNER_KEY = 'agentrq:owner'

/**
 * Who this tab showed last, their session's end included, and whether storage
 * took their name as the owner: gone from it since, they signed out elsewhere.
 */
export const lastShown = { person: null, ownerKept: false }

/**
 * Whether the browser is still `writer`'s, asked before what they wrote is
 * stored or sent: another tab may have signed them out, or somebody else in.
 */
export function stillTheirs(writer, storage) {
  if (writer === null) return true
  if (writer !== lastShown.person) return false
  const owner = browserOwner(storage)
  // Another tab may have stored it since this one could not.
  if (owner === writer) lastShown.ownerKept = true
  return owner === writer || owner === undefined || (owner === null && !lastShown.ownerKept)
}

/** Whose browser this is as every tab sees it: null is nobody's, undefined where storage is refused. */
export function browserOwner(storage = globalThis.localStorage) {
  try {
    return storage.getItem(OWNER_KEY)
  } catch {
    return undefined
  }
}

const resets = new Set()
let epoch = 0

/**
 * Call `reset` whenever the person signed in is forgotten, with `{ gone }`: see
 * forgetPersonState.
 */
export function onForgetPerson(reset) {
  resets.add(reset)
  return () => resets.delete(reset)
}

/**
 * Which person's session this is, as a count. A read begun for one must not be
 * kept for the next: compare it either side of the wait.
 */
export const personEpoch = () => epoch

/**
 * @param {object} [options]
 * @param {boolean} [options.gone]  they signed out here, or somebody else did
 *   sign in: false where only their session ended, or another tab says so
 */
export function forgetPersonState({ gone = false } = {}) {
  epoch += 1
  for (const reset of resets) {
    try {
      reset({ gone })
    } catch (err) {
      console.error('Failed to forget a part of the last session', err)
    }
  }
}

let ended = () => {}

/** Has `handler` run when the server ends the session. */
export function onSessionEnded(handler) {
  ended = handler
}

export function sessionEnded() {
  ended()
}
