// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Where somebody lands after signing in while their account has no machine.
 *
 * A machine is the one way to run an agent, so an account without one can do
 * nothing yet: it lands on Machines, which opens on the install steps, rather
 * than on a page of workspaces none of which can start.
 *
 * Only on arrival: the home page as the first page the app opens, or straight
 * from the sign-in or sign-up page. Going there later is a choice and is left alone,
 * and so is a shortcut of the installed app's icon: it opens what it names. A
 * failed read is not "no machines", so it keeps the page that was asked for.
 * Somebody on another's account stays too: they cannot add a machine to it.
 */

import * as api from '../api'
import { pageAccount } from '../utils/pageAccount'

export async function firstMachineLanding(to, from, fetchMachines = api.fetchMachines) {
  if (to.path !== '/' || to.query?.shortcut) return undefined
  if (from.matched.length > 0 && from.path !== '/login' && from.path !== '/signup') return undefined
  if (pageAccount()) return undefined
  try {
    const machines = (await fetchMachines())?.machines ?? []
    return machines.length === 0 ? '/machines' : undefined
  } catch {
    return undefined
  }
}
