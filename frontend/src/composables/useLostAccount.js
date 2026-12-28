// Copyright 2026 Contextual, Inc. https://agentrq.com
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
import { ACCOUNT_NOT_ALLOWED, pageAccountRead, refusal } from '../utils/pageAccount'

/** Set from leaving the account until it is said, in this tab. */
export const LOST_ACCOUNT_KEY = 'agentrq:lostAccount'
export const LOST_ACCOUNT_NOTICE = 'You can no longer work in that account.'

/**
 * Goes to their own account, from which the server takes somebody with none
 * where they belong. Answers whether the page is being left.
 */
export async function leaveLostAccount({ session = globalThis.sessionStorage, location = globalThis.location } = {}) {
  if (refusal.value !== ACCOUNT_NOT_ALLOWED || pageAccountRead() !== null) return false
  try {
    // Moved once and refused still: not a round of loads.
    if (session.getItem(LOST_ACCOUNT_KEY)) return false
    // Noted as the page is left: switching drops what this tab kept.
    await switchAccount('', { env: { location: { assign: (to) => {
      session.setItem(LOST_ACCOUNT_KEY, '1')
      location.assign(to)
    } } } })
    return true
  } catch {
    // Not moved: the sign-in page, and another try at the next load.
    return false
  }
}

/** Says it, on the first page read after. */
export function sayLostAccount({ session = globalThis.sessionStorage } = {}) {
  try {
    if (!session.getItem(LOST_ACCOUNT_KEY)) return
    session.removeItem(LOST_ACCOUNT_KEY)
  } catch {
    return
  }
  useToasts().addToast(LOST_ACCOUNT_NOTICE, 'info', null, 0)
}
