// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { changeAccount } from '../api'
import { ARRIVED_KEY } from '../utils/organizationKeys'
import { switchedAccount } from './useForgetPerson'

/**
 * Work on the account `accountId`, or with '' on one's own again: what an
 * add-on's menu calls. The app is loaded again at its start, as the page and
 * all it shows are the last account's.
 */
export async function switchAccount(accountId, { env = { location: globalThis.location } } = {}) {
  await switchedAccount(await changeAccount(accountId))
  // For the page loaded next to say where they are now.
  try {
    globalThis.sessionStorage.setItem(ARRIVED_KEY, '')
  } catch {}
  env.location.assign(`${(window.__AGENTRQ_BASE_PATH__ || '').replace(/\/$/, '')}/`)
}
