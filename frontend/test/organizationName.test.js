// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Somebody who can work on more than one account is shown the name of the one
 * they are on, and told it once after a switch.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'

const changeAccount = vi.hoisted(() => vi.fn(async (id) => ({ accountId: id })))
vi.mock('../src/api', async (importOriginal) => ({ ...(await importOriginal()), changeAccount }))
const switchedAccount = vi.hoisted(() => vi.fn(async () => {}))
vi.mock('../src/composables/useForgetPerson', () => ({ switchedAccount }))

const { useOrganizationName } = await import('../src/composables/useOrganizationName')
const { switchAccount } = await import('../src/composables/useAccountSwitch')
const { useToasts } = await import('../src/composables/useToasts')
const { ARRIVED_KEY, ORGANIZATION_KEY } = await import('../src/utils/organizationKeys')

const own = { id: 'u1', name: 'Ada Lovelace' }
const other = { id: 'a2', name: 'Northwind Robotics', note: 'Member' }
const invitation = { id: 'invitation-1', name: 'Initech', to: '/invited' }
const said = () => useToasts().toasts.value.map((t) => t.message)

let scope
function named({ accounts = [own, other], known = true, current = 'a2' } = {}) {
  const list = ref(accounts), read = ref(known), at = ref(current)
  scope = effectScope()
  const name = scope.run(() => useOrganizationName(list, read, at))
  return { name, list, read, at }
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  useToasts().toasts.value = []
})
afterEach(() => {
  scope?.stop()
  vi.restoreAllMocks()
})

describe('useOrganizationName', () => {
  it('names the account worked on where there is another to work on', () => {
    expect(named().name.value).toBe('Northwind Robotics')
    scope.stop()
    expect(named({ current: 'u1' }).name.value).toBe('Ada Lovelace')
  })

  it('names nothing for one account, however many invitations wait', () => {
    expect(named({ accounts: [own, invitation], current: 'u1' }).name.value).toBe('')
  })

  it('names nothing before the person is known, nor an account not listed', () => {
    expect(named({ current: '' }).name.value).toBe('')
    scope.stop()
    expect(named({ current: 'gone' }).name.value).toBe('')
  })

  it('keeps the name for the next load, until the list says otherwise', async () => {
    named()
    scope.stop()
    const next = named({ accounts: [], known: false })
    expect(next.name.value).toBe('Northwind Robotics')
    // Not another account's.
    next.at.value = 'u1'
    expect(next.name.value).toBe('')
    next.at.value = 'a2'
    next.list.value = [own]
    next.read.value = true
    await nextTick()
    expect(next.name.value).toBe('')
    expect(localStorage.getItem(ORGANIZATION_KEY)).toBeNull()
  })

  it('says once where a switch arrived, when the list is read', async () => {
    sessionStorage.setItem(ARRIVED_KEY, '')
    const { list, read } = named({ accounts: [], known: false })
    expect(said()).toEqual([])
    list.value = [own, other]
    read.value = true
    await nextTick()
    expect(said()).toEqual(['You are now in Northwind Robotics.'])
    list.value = [own, other]
    await nextTick()
    scope.stop()
    named()
    expect(said()).toEqual(['You are now in Northwind Robotics.'])
  })

  it('says nothing after a switch that leaves one account', () => {
    sessionStorage.setItem(ARRIVED_KEY, '')
    named({ accounts: [own], current: 'u1' })
    expect(said()).toEqual([])
    expect(sessionStorage.getItem(ARRIVED_KEY)).toBeNull()
  })

  it('does without storage the browser refuses', () => {
    for (const method of ['getItem', 'setItem', 'removeItem']) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => { throw new Error('refused') })
    }
    expect(named().name.value).toBe('Northwind Robotics')
    scope.stop()
    expect(named({ known: false }).name.value).toBe('')
    expect(said()).toEqual([])
  })
})

describe('switchAccount', () => {
  const location = { assign: vi.fn() }

  it('notes the arrival, after what it drops, for the page it loads', async () => {
    switchedAccount.mockImplementationOnce(async () => sessionStorage.clear())
    await switchAccount('a2', { env: { location } })
    expect(sessionStorage.getItem(ARRIVED_KEY)).toBe('')
    expect(location.assign).toHaveBeenCalledWith('/')
  })

  it('switches where the browser refuses storage', async () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('refused') })
    location.assign.mockClear()
    await switchAccount('a2', { env: { location } })
    expect(location.assign).toHaveBeenCalledWith('/')
  })
})
