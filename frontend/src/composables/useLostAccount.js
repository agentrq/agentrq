// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A page loaded on an account its person may no longer work on, taken off it
 * between two loads. One that already showed the account says so itself
 * (PageAccountBanner); a reload would otherwise end on the sign-in page.
 *
 * Nothing names the account: all that is known is that the server refused the
 * one the session is on.
 */
import { switchAccount } from './useAccountSwitch'
import { useToasts } from './useToasts'
import { ACCOUNT_NOT_ALLOWED, LOST_ACCOUNT_KEY, pageAccountRead, refusal } from '../utils/pageAccount'
import { browserOwner } from '../utils/personState'

export const LOST_ACCOUNT_NOTICE = 'You can no longer work in that account.'

/**
 * Goes to their own account, from which the server takes somebody with none
 * where they belong. Answers whether the page is being left.
 */
export async function leaveLostAccount({ session, location = globalThis.location } = {}) {
  if (refusal.value !== ACCOUNT_NOT_ALLOWED || pageAccountRead() !== null) return false
  try {
    // Inside the try: a browser may throw at the mention of its storage.
    const tab = session ?? globalThis.sessionStorage
    // Moved once and refused still: not a round of loads.
    if (tab.getItem(LOST_ACCOUNT_KEY) !== null) return false
    // Noted as the page is left: switching drops what this tab kept.
    await switchAccount('', { env: { location: { assign: (to) => {
      // Whose it is, for another may sign in before it is said. With no room
      // to note it the page is left all the same: the session has moved.
      try {
        tab.setItem(LOST_ACCOUNT_KEY, browserOwner() ?? '')
      } catch {}
      location.assign(to)
    } } } })
    return true
  } catch {
    // Not moved: the sign-in page, whose banner offers the move, and another
    // try when a page of the app is next loaded.
    return false
  }
}

/** Says it, on the first page read after. */
export function sayLostAccount({ session } = {}) {
  try {
    const tab = session ?? globalThis.sessionStorage
    const moved = tab.getItem(LOST_ACCOUNT_KEY)
    if (moved === null) return
    tab.removeItem(LOST_ACCOUNT_KEY)
    if (moved && moved !== browserOwner()) return
  } catch {
    return
  }
  useToasts().addToast(LOST_ACCOUNT_NOTICE, 'info', null, 0)
}
