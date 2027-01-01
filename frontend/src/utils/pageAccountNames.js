// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// What a request names the page's account with. Apart from pageAccount.js, for
// the service worker, which takes nothing of the app's with it.

export const PAGE_ACCOUNT_HEADER = 'X-AgentRQ-Page-Account'
export const PAGE_ACCOUNT_PARAM = 'pageAccount'
/** Marks a refusal about the account, with its reason. */
export const REFUSAL_HEADER = 'X-AgentRQ-Refusal'

/**
 * The key a read is cached under: the answer of one account must never be
 * given to a page of another. One's own keeps its address.
 */
export function accountCacheKey(request) {
  const account = request.headers.get(PAGE_ACCOUNT_HEADER)
  if (!account) return request
  const url = new URL(request.url)
  url.searchParams.set(PAGE_ACCOUNT_PARAM, account)
  return url.href
}
