// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { firstMachineLanding } from '../src/composables/useFirstMachine.js'
import { startPageAccount } from '../src/utils/pageAccount.js'

const HOME = { path: '/' }
const OPENING = { path: '/', matched: [] }
const SIGN_IN = { path: '/login', matched: [{}] }
const INSIDE = { path: '/kanban', matched: [{}] }
const none = () => vi.fn().mockResolvedValue({ machines: [] })
const one = () => vi.fn().mockResolvedValue({ machines: [{ id: 'm1' }] })

describe('firstMachineLanding', () => {
  afterEach(() => startPageAccount(null))

  // Only the account's own person can add a machine to it, so somebody working
  // on another's has nothing to do on Machines.
  it('leaves somebody on another account on the page they asked for', async () => {
    startPageAccount('ada')
    const fetchMachines = none()
    expect(await firstMachineLanding(HOME, OPENING, fetchMachines)).toBeUndefined()
    expect(fetchMachines).not.toHaveBeenCalled()
  })

  // An account with no machine can start no agent: it arrives on Machines.
  it('sends an arrival with no machine to Machines', async () => {
    expect(await firstMachineLanding(HOME, OPENING, none())).toBe('/machines')
    expect(await firstMachineLanding(HOME, SIGN_IN, none())).toBe('/machines')
    expect(await firstMachineLanding(HOME, SIGN_IN, vi.fn().mockResolvedValue(null))).toBe('/machines')
    expect(await firstMachineLanding(HOME, { path: '/signup', matched: [{}] }, none())).toBe('/machines')
  })

  it('leaves an account with a machine on the page it asked for', async () => {
    expect(await firstMachineLanding(HOME, OPENING, one())).toBeUndefined()
  })

  // Going to Workspaces later is a choice; only arriving is redirected, and
  // only at the home page, so a link to a task still opens the task.
  it('reads nothing for any other navigation', async () => {
    const fetchMachines = none()
    expect(await firstMachineLanding(HOME, INSIDE, fetchMachines)).toBeUndefined()
    expect(await firstMachineLanding({ path: '/workspaces/ws1' }, OPENING, fetchMachines)).toBeUndefined()
    expect(fetchMachines).not.toHaveBeenCalled()
  })

  // Its query opens New task or Find task, and would be lost on Machines.
  it('leaves a shortcut of the installed app\'s icon to open what it names', async () => {
    const fetchMachines = none()
    expect(await firstMachineLanding({ path: '/', query: { shortcut: 'new-task' } }, OPENING, fetchMachines)).toBeUndefined()
    expect(fetchMachines).not.toHaveBeenCalled()
    expect(await firstMachineLanding({ path: '/', query: {} }, OPENING, fetchMachines)).toBe('/machines')
  })

  // A failed read is not "no machines".
  it('keeps the page when the machines cannot be read', async () => {
    expect(await firstMachineLanding(HOME, OPENING, vi.fn().mockRejectedValue(new Error('down')))).toBeUndefined()
  })

  it('reads the real API by default', async () => {
    expect(await firstMachineLanding(HOME, INSIDE)).toBeUndefined()
  })
})
