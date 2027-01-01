// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A server that has lost its database still answers: a 503 with this reason.
 * It goes beneath the breaker, whose own 503s say nothing of the server.
 */
import { ref } from 'vue'

const REASON = 'databaseAway'
// A server of a cluster says it here, its body being for the cluster's proxy.
const HEADER = 'X-AgentRQ-Reason'

/** The event that tells a page nobody uses to look for itself. */
export const DATABASE_AWAY_EVENT = 'server.databaseAway'

/** What the task page says for as long as it lasts. */
export const DATABASE_AWAY = 'The server has no connection to its database. Your messages are kept.'

/**
 * Whether the server said so last. An answer that is fine does not end it, as
 * some are given without the database: whoever reads what needs it does.
 */
export const databaseAway = ref(false)

/** Wraps a fetch so that a lost database is noted, and a server lost since. */
export function watchForDatabase(fetchImpl) {
  return async (input, init) => {
    let res
    try {
      res = await fetchImpl(input, init)
    } catch (err) {
      if (err?.name !== 'AbortError') databaseAway.value = false
      throw err
    }
    if (res.status === 503) {
      const body = await res.clone().json().catch(() => null)
      databaseAway.value = (res.headers.get(HEADER) ?? body?.error?.reason) === REASON
    } else if (res.status === 502 || res.status === 504) {
      databaseAway.value = false
    }
    return res
  }
}
