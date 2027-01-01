// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Somebody with no account of their own to work in, on a server whose add-on
 * says so: every call but what is theirs alone is refused, and the signed-in
 * user carries the add-on's pages for them in `noAccount`.
 */
import { shallowRef } from 'vue'
import { REFUSAL_HEADER } from './pageAccountNames'
import { onForgetPerson, personEpoch } from './personState'

export const NO_ACCOUNT = 'no_account'
export const NO_ACCOUNT_EVENT = 'agentrq:no-account'

/** The pages they can use, `{ pages }`; null for anyone with an account. */
export const noAccount = shallowRef(null)

onForgetPerson(() => { noAccount.value = null })

/** Records what the signed-in user was last read as. */
export function noteNoAccount(now) {
  if (JSON.stringify(now ?? null) !== JSON.stringify(noAccount.value)) noAccount.value = now ?? null
}

/** Whether they can use the page at `path`. */
export function openWithNoAccount(path, pages) {
  return pages.some((page) => path === page || path.startsWith(`${page}/`))
}

/** Has the app read the signed-in user again, unless it knows. */
export function tellNoAccount(target = window) {
  if (!noAccount.value) target.dispatchEvent(new CustomEvent(NO_ACCOUNT_EVENT))
}

/** Wraps a fetch so the app is told of a refusal for it, mid-session too. */
export function watchForNoAccount(fetchImpl) {
  return async (input, init) => {
    const since = personEpoch()
    const res = await fetchImpl(input, init)
    if (res?.headers?.get(REFUSAL_HEADER) === NO_ACCOUNT && since === personEpoch()) tellNoAccount()
    return res
  }
}
