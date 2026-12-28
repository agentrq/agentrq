// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The account this page was loaded for, where it is not the person's own.
 *
 * An add-on can let several people work in one account, and the session says
 * which one. A page keeps showing what it loaded, so it names that account on
 * every call and stream, and the server refuses it once the session is on
 * another. On one's own account nothing is added to any request.
 */
import { ref } from 'vue'
import { PAGE_ACCOUNT_HEADER, PAGE_ACCOUNT_PARAM, REFUSAL_HEADER } from './pageAccountNames'
import { onForgetPerson } from './personState'

export { PAGE_ACCOUNT_HEADER, PAGE_ACCOUNT_PARAM, REFUSAL_HEADER }
export const ANOTHER_ACCOUNT = 'another_account'
export const ACCOUNT_NOT_ALLOWED = 'account_not_allowed'
/** The account the browser last read its person on, '' or none for their own. */
export const ACCOUNT_KEY = 'agentrq:ownerAccount'
/** Set, in the tab, from leaving an account that is no longer theirs until it is said. */
export const LOST_ACCOUNT_KEY = 'agentrq:lostAccount'

/** Why the server no longer answers this page, '' while it does. */
export const refusal = ref('')

// null until the first user is read, then '' for their own account.
const account = ref(null)

/** The account to name, '' for one's own. */
export const pageAccount = () => account.value ?? ''

/** Said wherever a machine would be offered on another's account. */
export const ONLY_HOLDER_ADDS_MACHINES = 'Only the person whose account this is can add a machine.'

/** The account the page was read on, null before it is. */
export const pageAccountRead = () => account.value

/** This page's account, or before it has read one, the one last read here. */
export function accountShown(storage = globalThis.localStorage) {
  try {
    return account.value ?? storage.getItem(ACCOUNT_KEY) ?? ''
  } catch {
    return ''
  }
}

/**
 * The account `user` was read on. The first read sets the page's: a later one
 * that differs means the session moved under a page that still shows the other.
 */
export function notePageAccount(user) {
  const read = user?.accountId ?? ''
  if (account.value === null) account.value = read
  else if (account.value !== read) refusal.value = ANOTHER_ACCOUNT
}

/**
 * A sign-in on a page that shows nobody: it is `read`'s from here on, and a
 * refusal left on it was somebody else's session.
 */
export function startPageAccount(read) {
  account.value = read
  refusal.value = ''
}

onForgetPerson(() => startPageAccount(null))

/** The reason a response was refused for, about the account, or ''. */
export function refusalOf(res) {
  const reason = res?.headers?.get(REFUSAL_HEADER)
  if (res?.status === 409 && reason === ANOTHER_ACCOUNT) return reason
  if (res?.status === 403 && reason === ACCOUNT_NOT_ALLOWED) return reason
  return ''
}

/** Whether a renewal answered for the account this page shows. */
export async function renewedForThisPage(res) {
  const body = await res.clone?.().json().catch(() => null)
  // Nothing read yet, so nothing shown: the page is that account's.
  if (account.value === null && body) account.value = body.accountId ?? ''
  // A server that says nothing of it renewed the person's own.
  return (body?.accountId ?? '') === pageAccount()
}

/** `url` naming the page's account, for what cannot send a header. */
export function withPageAccountParam(url) {
  const named = account.value
  if (!named) return url
  return `${url}${url.includes('?') ? '&' : '?'}${PAGE_ACCOUNT_PARAM}=${encodeURIComponent(named)}`
}

/** Wraps a fetch so a call to the API, under `apiUrl`, names the page's account. */
export function namePageAccount(fetchImpl, apiUrl) {
  return (input, init) => {
    if (!account.value || !String(input).includes(`${apiUrl}/`)) return fetchImpl(input, init)
    const headers = new Headers(init?.headers)
    headers.set(PAGE_ACCOUNT_HEADER, account.value)
    return fetchImpl(input, { ...init, headers })
  }
}
