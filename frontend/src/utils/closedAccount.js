// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A server with an add-on that closes accounts refuses a closed one every call
 * but its person's own and the add-on's, with a header that marks it; the
 * signed-in user carries the same in `closed`. The app then sends them to the
 * add-on's page.
 */
import { shallowRef } from 'vue'
import { onForgetPerson, personEpoch } from './personState'

export const CLOSED_HEADER = 'X-AgentRQ-Account-State'
export const CLOSED_EVENT = 'agentrq:account-closed'

/** What a closed account is told, `{ message, pages }`; null while it is open. */
export const closedAccount = shallowRef(null)

onForgetPerson(() => { closedAccount.value = null })

/** Records what was last heard, and tells the app of an account newly closed. */
export function noteAccount(closed, target = window) {
  const next = closed || null
  const was = closedAccount.value
  if (JSON.stringify(next) === JSON.stringify(was)) return
  closedAccount.value = next
  if (next && !was) target.dispatchEvent(new CustomEvent(CLOSED_EVENT, { detail: next }))
}

/**
 * noteAccount for a read begun now: dropped if its person is forgotten before
 * it answers, or the next one would be taken for closed.
 */
export function accountNoter() {
  const since = personEpoch()
  return (closed) => {
    if (since !== personEpoch()) return false
    noteAccount(closed)
    return true
  }
}

/** Whether a closed account can use the page at `path`: its settings, and the add-on's. */
export function openWhileClosed(path, pages) {
  return path === '/settings' || pages.some((page) => path === page || path.startsWith(`${page}/`))
}

/** Wraps a fetch so a closed account is noted, mid-session too. */
export function watchForClosed(fetchImpl) {
  return async (input, init) => {
    const note = accountNoter()
    const res = await fetchImpl(input, init)
    if (res?.headers?.get(CLOSED_HEADER) !== 'closed') return res
    const body = await res.clone().json().catch(() => null)
    // A refusal names the first page only; the app reads the signed-in user for the rest.
    if (body?.error?.page && !closedAccount.value) note({ message: body.error.message, pages: [body.error.page] })
    return res
  }
}
