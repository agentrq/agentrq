// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Somebody who can work on more than one account is shown the name of the one
 * they are on, and told it once after a switch.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, effectScope, h, nextTick, ref } from 'vue'

const changeAccount = vi.hoisted(() => vi.fn(async (id) => ({ accountId: id })))
vi.mock('../src/api', async (importOriginal) => ({ ...(await importOriginal()), changeAccount }))
const switchedAccount = vi.hoisted(() => vi.fn(async () => {}))
vi.mock('../src/composables/useForgetPerson', () => ({ switchedAccount }))

const { useOrganizationName } = await import('../src/composables/useOrganizationName')
const { switchAccount } = await import('../src/composables/useAccountSwitch')
const { useToasts } = await import('../src/composables/useToasts')
const { clickOutside } = await import('../src/app')
const { default: OrganizationName } = await import('../src/components/OrganizationName.vue')
const { ARRIVED_KEY, ORGANIZATION_KEY } = await import('../src/utils/organizationKeys')

const own = { id: 'u1', name: 'Ada Lovelace' }
const other = { id: 'a2', name: 'Northwind Robotics', note: 'Member' }
const invitation = { id: 'invitation-1', name: 'Initech', to: '/invited' }
const said = () => useToasts().toasts.value.map((t) => t.message)

let scope
function named({ accounts = [own, other], known = true, current = 'a2' } = {}) {
  const list = ref(accounts), read = ref(known), at = ref(current)
  scope = effectScope()
  const { name, room } = scope.run(() => useOrganizationName(list, read, at))
  return { name, room, list, read, at }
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

  it('keeps room for the name while the page loads, so nothing moves', async () => {
    expect(named({ accounts: [], known: false, current: '' }).room.value).toBe(false)
    scope.stop()
    named()
    scope.stop()
    // Before the person is read, and after a switch before the list is: no
    // name yet, and the room for one all the same.
    const next = named({ accounts: [], known: false, current: '' })
    expect([next.name.value, next.room.value]).toEqual(['', true])
    next.at.value = 'u1'
    expect([next.name.value, next.room.value]).toEqual(['', true])
    next.list.value = [own]
    next.read.value = true
    await nextTick()
    expect(next.room.value).toBe(false)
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

describe('the name on screen', () => {
  let app, el
  const events = { open: vi.fn(), choose: vi.fn() }
  const button = () => el.querySelector('[data-test=organization-name]')
  const menu = () => el.querySelector('[data-test=organization-menu]')
  const press = async (target) => { target.click(); await nextTick() }

  function mount(props = {}) {
    el = document.body.appendChild(document.createElement('div'))
    app = createApp({ render: () => h(OrganizationName, { name: other.name, accounts: [own, other], current: 'a2', onOpen: events.open, onChoose: events.choose, ...props }) })
    app.directive('click-outside', clickOutside)
    app.mount(el)
  }
  beforeEach(() => { events.open.mockClear(); events.choose.mockClear() })
  afterEach(() => { app.unmount(); el.remove() })

  it('is read in full on hover and aloud, and opens the accounts', async () => {
    mount()
    expect(button().title).toBe('Northwind Robotics')
    expect(button().getAttribute('aria-label')).toBe('Northwind Robotics, switch account')
    expect(menu()).toBeNull()
    await press(button())
    expect(events.open).toHaveBeenCalledTimes(1)
    expect(button().getAttribute('aria-expanded')).toBe('true')
    expect([...menu().querySelectorAll('[role=menuitemradio]')].map((r) => r.title)).toEqual(['Ada Lovelace', 'Northwind Robotics'])
    expect(menu().classList).toContain('left-0')
    await press(button())
    expect(menu()).toBeNull()
    expect(events.open).toHaveBeenCalledTimes(1)
  })

  // Everything that covers the window stands at 50 or more: the closed name
  // is under all of it, and over the page's edge. Its open list is also over
  // the notice at the top of a page, at 60.
  it('stays under what covers the window, and over the page while open', async () => {
    mount()
    const root = button().parentElement
    expect([...root.classList]).toContain('z-10')
    await press(button())
    expect([...root.classList]).toContain('z-[70]')
    expect([...root.classList]).not.toContain('z-10')
  })

  it('says it is loading where the accounts are not read yet', async () => {
    mount({ accounts: [] })
    await press(button())
    expect(menu().querySelector('[data-test=organization-loading]').textContent.trim()).toBe('Loading…')
    app.unmount()
    el.remove()
    mount({ accounts: [], failed: true })
    await press(button())
    expect(menu().querySelector('[data-test=organization-loading]')).toBeNull()
  })

  it('closes on a choice, on Escape and on a click elsewhere', async () => {
    mount()
    await press(button())
    await press(menu().querySelector('[role=menuitemradio]'))
    expect(events.choose).toHaveBeenCalledWith(own)
    expect(menu()).toBeNull()
    await press(button())
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(menu()).toBeNull()
    await press(button())
    await press(document.body)
    expect(menu()).toBeNull()
  })

  it('opens leftwards at the end of a bar, and reads again where it failed', async () => {
    mount({ alignRight: true, failed: true })
    await press(button())
    expect(menu().classList).toContain('right-0')
    await press(menu().querySelector('[data-test=account-list-failed] button'))
    expect(events.open).toHaveBeenCalledTimes(2)
  })
})
