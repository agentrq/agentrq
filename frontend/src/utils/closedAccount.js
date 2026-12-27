// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A server with an add-on that closes accounts refuses a closed one every call
 * but its person's own and the add-on's, with a header that marks it; the
 * signed-in user carries the same in `closed`. The app then sends them to the
 * add-on's page.
 */
import { shallowRef } from 'vue'
import { onForgetPerson } from './personState'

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

/** Whether a closed account can use the page at `path`: its settings, and the add-on's. */
export function openWhileClosed(path, pages) {
  return path === '/settings' || pages.some((page) => path === page || path.startsWith(`${page}/`))
}

/** Wraps a fetch so a closed account is noted, mid-session too. */
export function watchForClosed(fetchImpl) {
  return async (input, init) => {
    const res = await fetchImpl(input, init)
    if (res?.headers?.get(CLOSED_HEADER) !== 'closed') return res
    const body = await res.clone().json().catch(() => null)
    // The signed-in user names every page; a refusal only the first.
    if (body?.closed) noteAccount(body.closed)
    else if (body?.error?.page && !closedAccount.value) noteAccount({ message: body.error.message, pages: [body.error.page] })
    return res
  }
}
