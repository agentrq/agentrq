// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The profile menu lists the accounts an add-on lets its person work on, a
 * tick at the current one, and choosing another switches to it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const route = vi.hoisted(() => ({ params: {}, path: '/', fullPath: '/', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: () => {}, replace: () => {}, afterEach: () => {}, beforeEach: () => {}, resolve: () => ({ meta: {} }), currentRoute: { value: route }, options: { history: { location: '/' } } }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => router,
  RouterView: { render: () => null },
  RouterLink: { render: () => null },
}))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent() {} }) }
})
const signedIn = vi.hoisted(() => ({ user: null }))
vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  const mocked = Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
  mocked.fetchUser = vi.fn(async () => signedIn.user)
  return mocked
})
vi.mock('../src/composables/useCachedTasks', async (importOriginal) => ({
  ...(await importOriginal()),
  connectCache: vi.fn(async () => null),
}))
vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))
vi.mock('../src/composables/useWebMCP', async (importOriginal) => ({ ...(await importOriginal()), connectWebMCP: vi.fn(async () => ({ unregister() {} })) }))
const switchAccount = vi.hoisted(() => vi.fn(async () => {}))
vi.mock('../src/composables/useAccountSwitch', () => ({ switchAccount }))

const { default: App } = await import('../src/App.vue')
const { boards, boardAccounts } = await import('./addOnFixture.js')
const { forgetPersonState } = await import('../src/utils/personState')
const { useToasts } = await import('../src/composables/useToasts')
const { usePlatformStore } = await import('../src/stores/platformStore')
const { ANOTHER_ACCOUNT, refusal } = await import('../src/utils/pageAccount')

const own = { id: 'u1', name: 'Ada Lovelace', note: 'Admin' }
const other = { id: 'u2', name: 'Grace Hopper', note: 'Member' }

let app, el
function mount(pinia = createPinia()) {
  setActivePinia(createPinia())
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(App) })
  app.use(pinia)
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = route
  app.config.globalProperties.$router = router
  app.mount(el)
}

beforeEach(() => {
  signedIn.user = { id: 'u1', name: 'Ada Lovelace', addons: ['boards'] }
  boardAccounts.splice(0, boardAccounts.length, own, other)
  switchAccount.mockReset()
  switchAccount.mockResolvedValue()
})
afterEach(() => {
  forgetPersonState({ gone: true })
  app?.unmount()
  el?.remove()
  vi.restoreAllMocks()
})

const menuButton = () => el.querySelector('[data-test="user-menu"]')
const list = () => el.querySelector('[data-test="account-list"]')
const rows = () => [...el.querySelectorAll('[data-test="account-list"] [role="menuitemradio"]')]
const ticked = () => rows().filter((r) => r.getAttribute('aria-checked') === 'true').map((r) => r.textContent)

async function openMenu() {
  await vi.waitFor(() => expect(menuButton()).toBeTruthy())
  menuButton().click()
  await nextTick()
}
const settled = () => new Promise((resolve) => setTimeout(resolve, 0))

describe('the accounts in the profile menu', () => {
  it('lists them with their notes, a tick at your own', async () => {
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    expect(rows().map((r) => [...r.querySelectorAll('span')].map((s) => s.textContent.trim()).filter(Boolean))).toEqual([['Ada Lovelace', 'Admin'], ['Grace Hopper', 'Member']])
    expect(ticked()).toEqual([expect.stringContaining('Ada Lovelace')])
    // A name cut short is read in full on hover.
    expect(rows()[1].title).toBe('Grace Hopper')
  })

  it('ticks the account worked on when it is not your own', async () => {
    signedIn.user = { ...signedIn.user, accountId: 'u2' }
    mount()
    await openMenu()
    await vi.waitFor(() => expect(ticked()).toEqual([expect.stringContaining('Grace Hopper')]))
  })

  it('switches to another when chosen, once', async () => {
    let done
    switchAccount.mockReturnValue(new Promise((resolve) => { done = resolve }))
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    rows()[1].click()
    await nextTick()
    expect(rows().every((r) => r.disabled)).toBe(true)
    rows()[1].click()
    expect(switchAccount.mock.calls).toEqual([['u2']])
    // Where the page does not leave, as when they stay for a save still going,
    // they can choose again.
    done()
    await vi.waitFor(() => expect(rows().every((r) => !r.disabled)).toBe(true))
  })

  it('only closes the menu at the current one', async () => {
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    rows()[0].click()
    await nextTick()
    expect(switchAccount).not.toHaveBeenCalled()
    expect(menuButton().getAttribute('aria-expanded')).toBe('false')
  })

  // The tab did not leave, as when a save held it: what it ticks is no longer
  // the session's.
  it('switches back to the ticked account after a switch the page stayed through', async () => {
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    rows()[1].click()
    await settled()
    rows()[0].click()
    expect(switchAccount.mock.calls).toEqual([['u2'], ['u1']])
  })

  // The server refuses the read of such a tab.
  it('keeps the list it has on a tab left on another account, and reads no more', async () => {
    const read = vi.spyOn(boards, 'accounts')
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    menuButton().click()
    await nextTick()
    refusal.value = ANOTHER_ACCOUNT
    read.mockClear()
    read.mockRejectedValue(new Error('refused'))
    await openMenu()
    await settled()
    expect(read).not.toHaveBeenCalled()
    expect(rows()).toHaveLength(2)
    expect(el.querySelector('[data-test="account-list-failed"]')).toBeNull()
  })

  // Such as an invitation still to be accepted: there is nothing to switch to yet.
  it('opens the page of an entry that has one, and switches nothing', async () => {
    boardAccounts.splice(1, 1, { id: 'invitation-7', name: 'Acme', note: 'Invited', to: '/invitation' })
    const push = vi.spyOn(router, 'push')
    mount()
    await openMenu()
    await vi.waitFor(() => expect(list()).toBeTruthy())
    const link = list().querySelector('[role="menuitem"]')
    expect(link.textContent).toContain('Acme')
    expect(link.textContent).toContain('Invited')
    expect(link.hasAttribute('aria-checked')).toBe(false)
    link.click()
    await nextTick()
    expect(push.mock.calls).toEqual([['/invitation']])
    expect(switchAccount).not.toHaveBeenCalled()
    expect(menuButton().getAttribute('aria-expanded')).toBe('false')
  })

  // Another tab switched: this one shows an account the session has left.
  it('switches back to the account a left-behind tab still shows', async () => {
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    refusal.value = ANOTHER_ACCOUNT
    rows()[0].click()
    expect(switchAccount.mock.calls).toEqual([['u1']])
  })

  it('says when a switch failed, and can be tried again', async () => {
    switchAccount.mockImplementationOnce(async () => {
      // Refused: the add-on lists it no longer.
      boardAccounts.push({ id: 'u3', name: 'Alan Turing' })
      boardAccounts.splice(1, 1)
      throw new Error('try later')
    })
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    rows()[1].click()
    await vi.waitFor(() => expect(rows().map((r) => r.title)).toEqual(['Ada Lovelace', 'Alan Turing']))
    expect(rows().every((r) => !r.disabled)).toBe(true)
    expect(useToasts().toasts.value.map((t) => t.message)).toContain('Could not switch account. Please try again.')
  })

  it('shows nothing where there is no other account to work on', async () => {
    boardAccounts.splice(1)
    const asked = vi.spyOn(boards, 'accounts')
    mount()
    await openMenu()
    await vi.waitFor(() => expect(asked).toHaveBeenCalled())
    await settled()
    expect(list()).toBeNull()
  })

  it('offers the way back when the one worked on is no longer listed', async () => {
    signedIn.user = { ...signedIn.user, accountId: 'u9' }
    boardAccounts.splice(1)
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(1))
    expect(ticked()).toEqual([])
  })

  it('shows nothing, and asks nothing, with no add-on that is on', async () => {
    signedIn.user = { ...signedIn.user, addons: [] }
    const asked = vi.spyOn(boards, 'accounts')
    mount()
    await openMenu()
    await settled()
    expect(list()).toBeNull()
    expect(asked).not.toHaveBeenCalled()
  })

  // A closed account refuses the shell's reads, and is left all the same.
  it('lists them while the account worked on is closed', async () => {
    signedIn.user = { ...signedIn.user, accountId: 'u2', closed: { message: 'Closed.' } }
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
  })

  it('reads them again each time the menu opens, keeping what it showed', async () => {
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    menuButton().click()
    await nextTick()
    boardAccounts.push({ id: 'u3', name: 'Alan Turing' })
    menuButton().click()
    await nextTick()
    expect(rows().length).toBeGreaterThanOrEqual(2)
    await vi.waitFor(() => expect(rows()).toHaveLength(3))
  })

  it('says when they could not be read, with a way to try again', async () => {
    const asked = vi.spyOn(boards, 'accounts').mockRejectedValue(new Error('away'))
    mount()
    await openMenu()
    await vi.waitFor(() => expect(el.querySelector('[data-test="account-list-failed"]')).toBeTruthy())
    asked.mockRestore()
    el.querySelector('[data-test="account-list-failed"] button').click()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    expect(el.querySelector('[data-test="account-list-failed"]')).toBeNull()
    // The click was inside the menu, which stays open.
    expect(menuButton().getAttribute('aria-expanded')).toBe('true')
  })

  it('forgets them with the person', async () => {
    mount()
    await openMenu()
    await vi.waitFor(() => expect(rows()).toHaveLength(2))
    forgetPersonState({ gone: true })
    await nextTick()
    expect(list()).toBeNull()
  })
})

describe('the name of the account worked on', () => {
  const above = () => el.querySelector('[data-test="organization-name"]')
  const inMenuButton = () => el.querySelector('[data-test="menu-organization"]')

  beforeEach(() => { signedIn.user = { ...signedIn.user, accountId: 'u2' } })

  it('is above the page and in the phone\'s Menu button, the page starting lower', async () => {
    mount()
    await vi.waitFor(() => expect(above()).toBeTruthy())
    expect(above().title).toBe('Grace Hopper')
    expect(inMenuButton().textContent.trim()).toBe('Grace Hopper')
    expect(el.querySelector('#app').style.getPropertyValue('--page-top')).toBe('2.25rem')
  })

  it('has its room before the accounts are read, so the page does not move', async () => {
    localStorage.setItem('agentrq:organizationName', JSON.stringify({ account: 'u2', name: 'Grace Hopper' }))
    vi.spyOn(boards, 'accounts').mockReturnValue(new Promise(() => {}))
    mount()
    expect(el.querySelector('#app').style.getPropertyValue('--page-top')).toBe('2.25rem')
    await vi.waitFor(() => expect(above()).toBeTruthy())
    expect(above().title).toBe('Grace Hopper')
  })

  it('switches from there', async () => {
    mount()
    await vi.waitFor(() => expect(above()).toBeTruthy())
    above().click()
    await nextTick()
    el.querySelector('[data-test="organization-menu"] [role="menuitemradio"]').click()
    expect(switchAccount).toHaveBeenCalledWith('u1')
  })

  it('is in the title bar on the macOS desktop, the page where it was', async () => {
    const pinia = createPinia()
    mount(pinia)
    usePlatformStore(pinia).platform = 'desktop'
    usePlatformStore(pinia).os = 'darwin'
    await vi.waitFor(() => expect(above()).toBeTruthy())
    expect(el.querySelectorAll('[data-test="organization-name"]')).toHaveLength(1)
    expect(above().closest('[data-tauri-drag-region="false"]')).toBeTruthy()
    expect(el.querySelector('#app').style.getPropertyValue('--page-top')).toBe('')
  })

  it('is nowhere for one account', async () => {
    boardAccounts.splice(1)
    signedIn.user = { ...signedIn.user, accountId: undefined }
    mount()
    await openMenu()
    await settled()
    await settled()
    expect(above()).toBeNull()
    expect(inMenuButton()).toBeNull()
    expect(el.querySelector('#app').style.getPropertyValue('--page-top')).toBe('')
  })
})
