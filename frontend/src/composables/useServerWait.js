// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed, getCurrentInstance, onUnmounted, ref } from 'vue'
import { apiBreaker } from '../utils/circuitBreaker'

const BASE_MS = 1000
const MAX_MS = 30000

/** What a page says in place of its loading line while it waits. */
export const SERVER_AWAY = 'The server is not available right now. Trying again…'

/**
 * Whether a read failed because the server cannot answer for now: it is down,
 * restarting or overloaded, or the network is. Any other status is an answer,
 * a 500 too, such as a workspace that is gone or a session that has ended.
 */
export function serverIsAway(err) {
  if (err?.status === undefined) return err instanceof TypeError
  return err.status > 500 || err.status === 429
}

/** How long to wait before try `attempt`, spread so that pages do not all ask at once. */
export function retryDelay(attempt, random = Math.random) {
  const base = Math.min(BASE_MS * 2 ** (attempt - 1), MAX_MS)
  return Math.round(base / 2 + (base * random()) / 2)
}

/**
 * Reads a page cannot do without: `read(fetch)` keeps trying while the server
 * is away, and settles once it answers, with what it said. `waiting` is true
 * meanwhile. `abandon()` drops every read under way, for a page that now
 * shows something else: those never settle, so nothing of theirs is written,
 * and nothing that must happen may be put behind one.
 *
 * The API's breaker sets the pace: a try while it is open would be refused
 * without reaching the server, and its recovery wakes every read at once. In a
 * hidden tab the next try waits until somebody looks at it.
 */
export function useServerWait({ breaker = apiBreaker } = {}) {
  const waits = ref(0)
  const sleepers = new Set()
  let generation = 0
  let left = false

  function pause(ms) {
    return new Promise((resolve) => {
      const wake = () => {
        clearTimeout(timer)
        sleepers.delete(wake)
        stopListening()
        resolve()
      }
      const timer = setTimeout(wake, ms)
      const stopListening = breaker.onRecover(wake)
      sleepers.add(wake)
    })
  }

  function shown() {
    if (document.visibilityState !== 'hidden') return undefined
    return new Promise((resolve) => {
      const look = () => {
        if (document.visibilityState !== 'hidden') wake()
      }
      const wake = () => {
        document.removeEventListener('visibilitychange', look)
        sleepers.delete(wake)
        resolve()
      }
      document.addEventListener('visibilitychange', look)
      sleepers.add(wake)
    })
  }

  async function read(fetch) {
    // Its page is gone: nobody waits, and nothing would stop it.
    if (left) return fetch()
    const mine = generation
    const abandoned = () => mine !== generation
    const never = () => new Promise(() => {})
    let waited = false
    const done = () => {
      if (waited) waits.value -= 1
    }
    for (let attempt = 1; ; attempt += 1) {
      try {
        const answer = await fetch()
        if (abandoned()) return never()
        done()
        return answer
      } catch (err) {
        if (abandoned()) return never()
        if (!serverIsAway(err)) {
          done()
          throw err
        }
      }
      if (!waited) {
        waited = true
        waits.value += 1
      }
      await pause(Math.max(retryDelay(attempt), breaker.retryIn()))
      if (!abandoned()) await shown()
      if (abandoned()) return never()
    }
  }

  function abandon() {
    generation += 1
    waits.value = 0
    for (const wake of [...sleepers]) wake()
  }

  if (getCurrentInstance()) {
    onUnmounted(() => {
      left = true
      abandon()
    })
  }

  return { read, abandon, waiting: computed(() => waits.value > 0) }
}
