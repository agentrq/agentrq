// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on the server has on adds its tab to the account's settings, after
 * the built-in tab it names or the last of them, never below the Danger Zone,
 * and draws it; one that is off adds nothing.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, defineComponent, h, reactive } from 'vue'
import { createPinia } from 'pinia'

const route = reactive({ path: '/settings', query: {} })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn(), replace: (to) => { route.query = to.query } }) }))

const fetchUser = vi.fn()
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchUser: () => fetchUser(),
  getGitHubConnection: () => Promise.resolve({ enabled: false }),
  getGitLabConnection: () => Promise.resolve({ enabled: false }),
}))

const panel = (name) => defineComponent({ render: () => h('p', { 'data-test': 'panel' }, name) })
const tab = (name, after) => ({ id: 'main', label: name, icon: 'M0 0', after, component: panel(name) })
vi.mock('../addons/index.js', () => ({ default: [] }))
const { setRegisteredAddOns } = await import('../src/addOnRegistry')
const { default: AccountSettingsView } = await import('../src/views/AccountSettingsView.vue')

const BUILT_IN = ['General', 'Notifications', 'Presets', 'Profile']
const settle = () => new Promise((r) => setTimeout(r, 10))
let app

async function mount(asked) {
  route.query = asked ? { tab: asked } : {}
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(AccountSettingsView) })
  app.use(createPinia())
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  const all = (q) => [...el.querySelectorAll(q)].map((n) => n.textContent.trim())
  return { el, tabs: () => all('[role=tab]'), drawn: () => all('[data-test=panel]'), picked: () => all('[role=tab][aria-selected=true]') }
}

beforeEach(() => {
  document.body.innerHTML = ''
  setRegisteredAddOns([
    { name: 'notes', accountSettingsTabs: [tab('Notes')] },
    { name: 'pins', accountSettingsTabs: [tab('Pins', 'presets')] },
    { name: 'links', accountSettingsTabs: [tab('Links', 'connections')] },
    { name: 'last', accountSettingsTabs: [tab('Last', 'danger')] },
    { name: 'off', accountSettingsTabs: [tab('Off')] },
  ])
  fetchUser.mockReset().mockResolvedValue({ id: 'u1', addons: ['notes', 'pins', 'links', 'last'] })
})
afterEach(() => app?.unmount())

describe('an add-on\'s account settings tab', () => {
  it('follows the built-in tab it names, offered or not, or the last one, above the Danger Zone', async () => {
    const page = await mount()
    expect(page.tabs()).toEqual(['General', 'Notifications', 'Presets', 'Pins', 'Links', 'Profile', 'Notes', 'Last', 'Danger Zone'])
    expect(page.drawn()).toEqual([])
  })

  it('draws the panel of the one picked, alone', async () => {
    const page = await mount('addon-pins-main')
    expect([page.picked(), page.drawn()]).toEqual([['Pins'], ['Pins']])
    page.el.querySelector('[data-test=settings-tab-addon-notes-main]').click()
    await settle()
    expect([page.picked(), page.drawn(), route.query]).toEqual([['Notes'], ['Notes'], { tab: 'addon-notes-main' }])
    page.el.querySelector('[data-test=settings-tab-danger]').click()
    await settle()
    expect(page.drawn()).toEqual([])
    expect(page.el.querySelector('[data-test=settings-danger]')).not.toBeNull()
  })

  it('is not offered while the server has the add-on off, or cannot say', async () => {
    let page = await mount('addon-off-main')
    expect(page.tabs()).not.toContain('Off')
    expect([page.picked(), page.drawn()]).toEqual([['General'], []])
    app.unmount()
    fetchUser.mockRejectedValue(new Error('down'))
    page = await mount('addon-notes-main')
    expect(page.tabs()).toEqual([...BUILT_IN, 'Danger Zone'])
    expect(page.picked()).toEqual(['General'])
  })

  it('draws nothing, neither General nor the Danger Zone, until the server says', async () => {
    let answer
    fetchUser.mockReturnValue(new Promise((r) => { answer = r }))
    const page = await mount('addon-notes-main')
    expect(page.picked()).toEqual([])
    expect(page.el.querySelector('[role=tabpanel]').textContent.trim()).toBe('')
    answer({ id: 'u1', addons: ['notes'] })
    await settle()
    expect([page.picked(), page.drawn()]).toEqual([['Notes'], ['Notes']])
  })

  it('adds to Notifications, after the email switch, while it is on', async () => {
    setRegisteredAddOns([{ name: 'notes', notificationSettings: panel('Notes by email') }, { name: 'off', notificationSettings: panel('Off') }, { name: 'plain' }])
    fetchUser.mockResolvedValue({ id: 'u1', addons: ['notes', 'plain'] })
    const page = await mount('notifications')
    expect(page.drawn()).toEqual(['Notes by email'])
    const order = [...page.el.querySelectorAll('[data-test=news-email], [data-test=panel], [data-test=toast-silence]')].map((n) => n.dataset.test)
    expect(order.slice(0, 2)).toEqual(['news-email', 'panel'])
    page.el.querySelector('[data-test=settings-tab-general]').click()
    await settle()
    expect(page.drawn()).toEqual([])
  })

  it('says what the add-ons that are on keep when the account is deleted, and then no "only"', async () => {
    const said = async () => {
      const page = await mount('danger')
      page.el.querySelector('[data-test=delete-account]').click()
      await settle()
      const text = document.querySelector('[data-test=delete-account-kept]').textContent.trim()
      app.unmount()
      document.body.innerHTML = ''
      return text
    }
    const erased = 'Your name, email address and picture are erased too. '
    setRegisteredAddOns([
      { name: 'notes', keptAtDeletion: 'What you sent is kept for a year.' },
      { name: 'pins', keptAtDeletion: 'Pins are kept for a day.' },
      { name: 'off', keptAtDeletion: 'Nothing of this one.' },
    ])
    expect(await said()).toBe(`${erased}An anonymous record that an account was deleted stays. What you sent is kept for a year. Pins are kept for a day.`)
    fetchUser.mockResolvedValue({ id: 'u1', addons: [] })
    expect(await said()).toBe(`${erased}An anonymous record that an account was deleted stays.`)
    await mount()
  })

  it('has an add-on that is on draw the dialog that confirms the deletion', async () => {
    const drawn = (name) => ({
      props: ['show', 'title', 'confirmText', 'confirmLabel'],
      emits: ['close', 'confirm'],
      template: `<div v-if="show" data-test="${name}">{{ title }}|{{ confirmText }}|{{ confirmLabel }}|<slot /><button data-test="keep" @click="$emit('close')" /></div>`,
    })
    const open = async () => {
      const page = await mount('danger')
      page.el.querySelector('[data-test=delete-account]').click()
      await settle()
    }
    const one = (name) => document.querySelector(`[data-test=${name}]`)
    setRegisteredAddOns([{ name: 'off', deletionDialog: drawn('off') }, { name: 'notes', deletionDialog: drawn('first') }, { name: 'pins', deletionDialog: drawn('second') }])
    await open()
    expect(one('first').textContent).toMatch(/^Delete your account\?\|DELETE ALL MY DATA\|Delete my account\|Your workspaces, .* An anonymous record that an account was deleted stays\.$/)
    expect([one('off'), one('second'), one('confirm-text')]).toEqual([null, null, null])
    one('keep').click()
    await settle()
    expect(one('first')).toBeNull()
    app.unmount()
    document.body.innerHTML = ''
    // Without one it is the usual dialog.
    fetchUser.mockResolvedValue({ id: 'u1', addons: [] })
    await open()
    expect(one('confirm-text')).not.toBeNull()
  })

  it('has the add-on draw it also where the server was away as the page opened', async () => {
    setRegisteredAddOns([{ name: 'notes', deletionDialog: { template: '<div data-test="first" />' } }])
    fetchUser.mockReset()
    fetchUser.mockRejectedValueOnce(Object.assign(new Error('away'), { status: 503 })).mockResolvedValue({ id: 'u1', addons: ['notes'] })
    const page = await mount('danger')
    const button = page.el.querySelector('[data-test=delete-account]')
    expect(button.disabled).toBe(true)
    await vi.waitFor(() => expect(button.disabled).toBe(false), { timeout: 3000 })
    expect(document.querySelector('[data-test=first]')).not.toBeNull()
  })
})
