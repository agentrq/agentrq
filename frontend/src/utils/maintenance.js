// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Maintenance mode, as the users' app meets it: every call is a 503 with this
 * reason, and the app shows its maintenance page over whatever is open, which
 * stays as it is beneath. It asks the server itself until it is over.
 */
import { ref } from 'vue'
import { spread } from './circuitBreaker'

const REASON = 'maintenance'

/** The live event that says it began or ended. */
export const MAINTENANCE_EVENT = 'server.maintenance'

/** While it lasts, { message, endsAt }; null otherwise. */
export const maintenance = ref(null)

/** How often a page asks, and up to twice that: they do not all come back at once. */
export const ASK_EVERY_MS = 10_000

export function noteMaintenance(said) {
  maintenance.value = { message: said?.message ?? '', endsAt: said?.endsAt ?? null }
}

/** Wraps a fetch so that a call refused for it is noted. */
export function watchForMaintenance(fetchImpl) {
  return async (input, init) => {
    const res = await fetchImpl(input, init)
    if (res.status === 503) {
      const body = await res.clone().json().catch(() => null)
      if (body?.error?.reason === REASON) noteMaintenance(body.maintenance)
    }
    return res
  }
}

/** Reads how it stands with `read`, and notes it. A read that fails says nothing. */
export async function askMaintenance(read) {
  const said = await read().catch(() => null)
  if (said?.active) noteMaintenance(said)
  else if (said) maintenance.value = null
}

/** Asks again and again until it is over. Returns how to stop. */
export function followMaintenance(read) {
  let timer = null
  let stopped = false
  const later = () => {
    timer = setTimeout(async () => {
      await askMaintenance(read)
      if (!stopped && maintenance.value) later()
    }, spread(ASK_EVERY_MS))
  }
  later()
  return () => { stopped = true; clearTimeout(timer) }
}
