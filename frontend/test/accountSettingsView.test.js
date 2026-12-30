// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The account settings page, mounted: its tabs follow ?tab=, the clock is
 * picked and saved at once (and put back when refused), Notifications
 * silences toasts on this device, the Presets tab
 * keeps the account's own presets, Connections is there only when the admin
 * set up GitHub or GitLab, and Profile shows who the account is, downloads
 * its data and deletes it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive } from 'vue'
import { createPinia } from 'pinia'

const route = reactive({ path: '/settings', query: {} })
const replace = vi.fn((to) => { route.query = to.query })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace, push: vi.fn() }) }))

const fetchAccountSettings = vi.fn()
const updateAccountSettings = vi.fn()
const listAccountPresets = vi.fn()
const createAccountPreset = vi.fn()
const getGitHubConnection = vi.fn()
const getGitLabConnection = vi.fn()
const fetchUser = vi.fn()
const exportAccountData = vi.fn()
const deleteAccount = vi.fn()
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchAccountSettings: (...a) => fetchAccountSettings(...a),
  updateAccountSettings: (...a) => updateAccountSettings(...a),
  listAccountPresets: (...a) => listAccountPresets(...a),
  createAccountPreset: (...a) => createAccountPreset(...a),
  getGitHubConnection: (...a) => getGitHubConnection(...a),
  getGitLabConnection: (...a) => getGitLabConnection(...a),
  fetchUser: (...a) => fetchUser(...a),
  exportAccountData: (...a) => exportAccountData(...a),
  deleteAccount: (...a) => deleteAccount(...a),
  listWorkspacePresets: () => { throw new Error('the account page asked for a workspace\'s presets') },
}))

const { default: AccountSettingsView } = await import('../src/views/AccountSettingsView.vue')
const { timeFormat } = await import('../src/composables/useTimeFormat')
const { notifyWebMCPChange } = await import('../src/composables/useWebMCPChanges')
const { useToasts } = await import('../src/composables/useToasts')
const { useAccountList } = await import('../src/composables/useAccountList')

const settle = () => new Promise((r) => setTimeout(r, 30))
let app

async function mount({ signOut } = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(AccountSettingsView) })
  app.use(createPinia())
  app.directive('click-outside', {})
  if (signOut) app.provide('signOut', signOut)
  app.mount(el)
  await settle()
  const q = (t) => el.querySelector(`[data-test=${t}]`)
  return { el, q }
}

const pick = async (q, format) => {
  const input = q(`time-format-${format}`).querySelector('input')
  input.checked = true
  input.dispatchEvent(new Event('change'))
  await settle()
}

beforeEach(() => {
  document.body.innerHTML = ''
  localStorage.clear()
  vi.clearAllMocks()
  route.query = {}
  // As read at sign-in.
  timeFormat.value = '24h'
  fetchAccountSettings.mockResolvedValue({ settings: { display: { timeFormat: '24h' } } })
  updateAccountSettings.mockImplementation((s) => Promise.resolve({ settings: s }))
  listAccountPresets.mockResolvedValue({ presets: [{ name: 'standup', body: 'post the standup' }] })
  createAccountPreset.mockImplementation((name, body) => Promise.resolve({ preset: { name, body } }))
  getGitHubConnection.mockResolvedValue({ enabled: false, installations: [] })
  getGitLabConnection.mockResolvedValue({ enabled: false, host: 'gitlab.com' })
  fetchUser.mockResolvedValue({ id: 'u1', name: 'Ada Lovelace', email: 'ada@example.com' })
  exportAccountData.mockResolvedValue({ blob: new Blob(['{}'], { type: 'application/gzip' }), filename: 'agentrq-export-2026-11-28.json.gz' })
})
afterEach(() => {
  app?.unmount()
  timeFormat.value = 'browser'
})

describe('the account settings page', () => {
  it('opens on General with the account\'s clock picked and shown, reading nothing again', async () => {
    const { q } = await mount()
    expect(fetchAccountSettings).not.toHaveBeenCalled()
    expect(q('settings-tab-general').getAttribute('aria-selected')).toBe('true')
    expect(q('time-format-24h').querySelector('input').checked).toBe(true)
    expect(q('time-format-example').textContent).toMatch(/^\d\d:\d\d$/)
  })

  it('saves a pick at once, in the display group, and the example follows it', async () => {
    const { q } = await mount()
    await pick(q, '12h')
    expect(updateAccountSettings).toHaveBeenCalledWith({ display: { timeFormat: '12h' } })
    expect(timeFormat.value).toBe('12h')
    expect(q('time-format-example').textContent).toMatch(/^\d\d:\d\d [AP]M$/)
  })

  it('puts the last clock back and says why when the server refuses', async () => {
    updateAccountSettings.mockRejectedValue(new Error('database unavailable'))
    const { q } = await mount()
    await pick(q, 'browser')
    expect(timeFormat.value).toBe('24h')
    expect(useToasts().toasts.value.at(-1).message).toBe('database unavailable')
    updateAccountSettings.mockRejectedValue(null)
    await pick(q, '12h')
    expect(useToasts().toasts.value.at(-1).message).toBe('Failed to save account settings')
  })

  it('reads the clock again after a browser agent changes it', async () => {
    await mount()
    fetchAccountSettings.mockResolvedValue({ settings: { display: { timeFormat: '12h' } } })
    notifyWebMCPChange()
    await settle()
    expect(timeFormat.value).toBe('12h')
  })

  it('moves between tabs through ?tab=, and keeps the account\'s own presets', async () => {
    const { el, q } = await mount()
    q('settings-tab-presets').click()
    await settle()
    expect(replace).toHaveBeenCalledWith({ path: '/settings', query: { tab: 'presets' } })
    expect(q('settings-tab-presets').getAttribute('aria-selected')).toBe('true')
    expect(el.querySelectorAll('[data-test=preset-row]').length).toBe(1)
    expect(q('presets-account-note')).not.toBeNull()

    q('preset-name').value = 'retro'
    q('preset-name').dispatchEvent(new Event('input'))
    q('preset-body').value = 'run the retro'
    q('preset-body').dispatchEvent(new Event('input'))
    await settle()
    q('preset-add').click()
    await settle()
    expect(createAccountPreset).toHaveBeenCalledWith('retro', 'run the retro')
    expect(el.querySelectorAll('[data-test=preset-row]').length).toBe(2)
  })

  it('silences toasts in every workspace on this device from the Notifications tab', async () => {
    const { isToastSilenced } = await import('../src/composables/useToastSilence')
    const { q } = await mount()
    q('settings-tab-notifications').click()
    await settle()
    expect(replace).toHaveBeenCalledWith({ path: '/settings', query: { tab: 'notifications' } })
    expect(q('settings-notifications')).not.toBeNull()
    expect(q('news-email')).not.toBeNull()
    q('toast-silence-start').click()
    await settle()
    expect(q('toast-silence-until')).not.toBeNull()
    expect(isToastSilenced({ kind: 'reply', workspaceId: 'any' })).toBe(true)
  })

  it('opens General for a tab it does not have', async () => {
    route.query = { tab: 'nonsense' }
    const { q } = await mount()
    expect(q('settings-tab-general').getAttribute('aria-selected')).toBe('true')
  })

  it('has no Connections tab when the admin set up neither GitHub nor GitLab', async () => {
    route.query = { tab: 'connections' }
    const { q } = await mount()
    expect(q('settings-tab-connections')).toBeNull()
    expect(q('settings-tab-general').getAttribute('aria-selected')).toBe('true')
  })

  it('counts a connection that fails to read as not offered', async () => {
    getGitHubConnection.mockRejectedValue(new Error('down'))
    getGitLabConnection.mockRejectedValue(new Error('down'))
    const { q } = await mount()
    expect(q('settings-tab-connections')).toBeNull()
  })

  it.each([
    ['GitHub', () => getGitHubConnection.mockResolvedValue({ enabled: true, installUrl: 'https://github.com/apps/x', installations: [] }), 'github-connection', 'gitlab-connection'],
    ['GitLab', () => getGitLabConnection.mockResolvedValue({ enabled: true, host: 'gitlab.com', authorizeUrl: 'https://gitlab.com/oauth' }), 'gitlab-connection', 'github-connection'],
  ])('shows Connections with only %s when only it is set up', async (_, offer, shown, hidden) => {
    offer()
    route.query = { tab: 'connections' }
    const { q } = await mount()
    expect(q('settings-tab-connections').getAttribute('aria-selected')).toBe('true')
    expect(q('settings-connections')).not.toBeNull()
    expect(q(shown)).not.toBeNull()
    expect(q(hidden)).toBeNull()
  })

  it('keeps ?tab=connections while the connections are still being read', async () => {
    let answer
    getGitHubConnection.mockReturnValue(new Promise((r) => { answer = r }))
    route.query = { tab: 'connections' }
    const el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({ render: () => h(AccountSettingsView) })
    app.use(createPinia())
    app.mount(el)
    await settle()
    expect(el.querySelector('[data-test=settings-connections]')).not.toBeNull()
    expect(el.querySelector('[data-test=settings-tab-general]').getAttribute('aria-selected')).toBe('false')
    answer({ enabled: false, installations: [] })
    await settle()
    expect(el.querySelector('[data-test=settings-tab-general]').getAttribute('aria-selected')).toBe('true')
  })

  it('shows the name and email, read-only, on Profile', async () => {
    route.query = { tab: 'profile' }
    const { q } = await mount()
    expect(q('settings-tab-profile').getAttribute('aria-selected')).toBe('true')
    expect(q('profile-name').value).toBe('Ada Lovelace')
    expect(q('profile-email').value).toBe('ada@example.com')
    expect(q('profile-name').readOnly).toBe(true)
    expect(q('profile-email').readOnly).toBe(true)
  })

  it('shows the account\'s region on Profile, and no trace of one without regions', async () => {
    route.query = { tab: 'profile' }
    let { q } = await mount()
    expect(q('profile-region')).toBeNull()
    app.unmount()
    fetchUser.mockResolvedValue({ id: 'u1', name: 'Ada', email: 'ada@example.com', region: { id: 'eu', name: 'Europe', appUrl: 'https://eu.app.example.com' } })
    ;({ q } = await mount())
    expect(q('profile-region').value).toBe('Europe')
    expect(q('profile-region').readOnly).toBe(true)
    expect(document.getElementById(q('profile-region').getAttribute('aria-describedby')).textContent).toMatch(/stay in this region/)
  })

  it('shows empty fields when who is signed in cannot be read', async () => {
    fetchUser.mockRejectedValue(new Error('down'))
    route.query = { tab: 'profile' }
    const { q } = await mount()
    expect(q('profile-name').value).toBe('')
    expect(q('profile-email').value).toBe('')
  })

  it('says which organization the export is of, where the server names one', async () => {
    route.query = { tab: 'profile' }
    let page = await mount()
    expect(page.q('export-organization')).toBeNull()
    app.unmount()
    document.body.innerHTML = ''

    fetchUser.mockResolvedValue({ id: 'u1', accountId: 'a2', organizationName: 'Engine Works', name: 'Ada', email: 'ada@example.com' })
    page = await mount()
    expect(page.q('export-organization').textContent.replace(/\s+/g, ' ').trim()).toBe('It is of Engine Works, the organization you are working in.')
  })

  it('warns, before the account is deleted, that the export is of the account worked on alone', async () => {
    route.query = { tab: 'danger' }
    let page = await mount()
    expect(page.q('danger-export-other')).toBeNull()
    app.unmount()
    document.body.innerHTML = ''

    fetchUser.mockResolvedValue({ id: 'u1', accountId: 'a2', name: 'Ada', email: 'ada@example.com' })
    page = await mount()
    expect(page.q('danger-export-other').textContent).toContain('switch to your own account to export that one too')
  })

  it('downloads the account\'s data under the server\'s filename', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout'], shouldAdvanceTime: true })
    const createObjectURL = vi.fn(() => 'blob:export')
    const revokeObjectURL = vi.fn()
    Object.assign(URL, { createObjectURL, revokeObjectURL })
    const clicked = []
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function () { clicked.push({ href: this.href, download: this.download }) })
    try {
      route.query = { tab: 'profile' }
      const { q } = await mount()
      q('export-data').click()
      await settle()
      expect(exportAccountData).toHaveBeenCalledTimes(1)
      expect(clicked).toEqual([{ href: 'blob:export', download: 'agentrq-export-2026-11-28.json.gz' }])
      expect(useToasts().toasts.value.at(-1).message).toBe('Your data is downloading')
      expect(q('export-data').disabled).toBe(false)
      vi.advanceTimersByTime(40_000)
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:export')
    } finally {
      click.mockRestore()
      vi.useRealTimers()
    }
  })

  it('offers no export the admin switched off, nor before a deletion', async () => {
    fetchUser.mockResolvedValue({ id: 'u1', name: 'Ada', email: 'ada@example.com', exportsOff: ['account'] })
    route.query = { tab: 'profile' }
    expect((await mount()).q('export-data')).toBeNull()
    route.query = { tab: 'danger' }
    expect((await mount()).q('danger-export')).toBeNull()
  })

  it('says what does not come along, before the machines are enrolled elsewhere', async () => {
    route.query = { tab: 'profile' }
    const { q } = await mount()
    const text = q('left-behind').textContent
    for (const part of ['Before you leave the old server', 'write down the id, name and command of every custom agent', 'Attachments', 'connect each machine to the new server by hand', 'choose machine and agent for each workspace again', 'Hooks', 'Allow all commands', 'the import names the workspaces that had them', 'which tasks a doc was linked to']) expect(text).toContain(part)
  })

  it('says what an import would not take of the file, until the next one', async () => {
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: () => 'blob:export', revokeObjectURL: () => {} }))
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    try {
      route.query = { tab: 'profile' }
      exportAccountData.mockResolvedValueOnce({ blob: new Blob(['{}']), filename: 'e.json.gz', notes: [{ text: 'An import would leave out the projects of this file' }] })
      const { q } = await mount()
      expect(q('export-notes')).toBeNull()
      q('export-data').click()
      await settle()
      expect(q('export-notes').textContent.trim()).toBe('An import would leave out the projects of this file')
      q('export-data').click()
      await settle()
      expect(q('export-notes')).toBeNull()
    } finally {
      click.mockRestore()
    }
  })

  it('says why when the export fails, and offers it again', async () => {
    route.query = { tab: 'profile' }
    exportAccountData.mockRejectedValue(new Error('database unavailable'))
    const { q } = await mount()
    q('export-data').click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toBe('database unavailable')
    expect(q('export-data').disabled).toBe(false)
    exportAccountData.mockRejectedValue(null)
    q('export-data').click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toBe('Failed to export your data')
  })

  it('shows Preparing while the export is read', async () => {
    let finish
    exportAccountData.mockReturnValue(new Promise((_, reject) => { finish = reject }))
    route.query = { tab: 'profile' }
    const { q } = await mount()
    q('export-data').click()
    await settle()
    expect(q('export-data').disabled).toBe(true)
    expect(q('export-data').textContent).toContain('Preparing')
    finish(new Error('x'))
    await settle()
  })

  it('says when the next export is allowed, past the daily cap, on the account\'s clock', async () => {
    route.query = { tab: 'profile' }
    exportAccountData.mockRejectedValue(Object.assign(new Error('Your data can be exported 2 times a day'), { retryAt: new Date(2026, 10, 29, 14, 5) }))
    const { q } = await mount()
    q('export-data').click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toBe('Your data can be exported 2 times a day. Try again after Sun 14:05.')
  })
})

describe('deleting the account', () => {
  const dialog = () => document.querySelector('[role=dialog]')
  const confirm = () => [...dialog().querySelectorAll('button')].find((b) => b.textContent.includes('Delete my account'))
  const type = async (text) => {
    const input = dialog().querySelector('[data-test=confirm-text]')
    input.value = text
    input.dispatchEvent(new Event('input'))
    await settle()
  }
  const open = async (opts) => {
    route.query = { tab: 'danger' }
    const page = await mount(opts)
    page.q('delete-account').click()
    await settle()
    return page
  }

  it('says the account is deleted even where the sign-in page does not open', async () => {
    useToasts().toasts.value = []
    vi.spyOn(console, 'error').mockImplementationOnce(() => {})
    const signOut = vi.fn(() => Promise.reject(new Error('no such chunk')))
    deleteAccount.mockResolvedValue()
    await open({ signOut })
    await type('DELETE ALL MY DATA')
    confirm().click()
    await settle()
    expect(useToasts().toasts.value.map((t) => t.message)).toEqual(['Your account is deleted'])
  })

  // Who also works in another's account loses only their own.
  describe('for who also works on another account', () => {
    const { read } = useAccountList()
    const listing = (...others) => read([{ accounts: async () => [{ id: 'u1', name: 'Ada Lovelace' }, ...others] }])
    const said = () => document.querySelector('[role=dialog]').textContent.replace(/\s+/g, ' ')
    afterEach(() => read([]))

    it('says only their own is deleted, and that what they did there stays', async () => {
      await listing({ id: 'a2', name: 'Northwind Robotics' })
      await open()
      expect(said()).toContain('Your own workspaces, tasks, messages, files, memories, skills, Pano docs, machines and connections are deleted for good.')
      expect(said()).toContain('What you wrote or made in Northwind Robotics stays there.')
      // So the record is not all that stays.
      expect(said()).not.toContain('Only')
    })

    it('names each, and no invitation still to be answered', async () => {
      await listing({ id: 'a2', name: 'Northwind' }, { id: 'a3', name: 'Acme' }, { id: 'invitation-1', name: 'Initech', to: '/invited' })
      await open()
      expect(said()).toContain('What you wrote or made in Northwind and Acme stays there.')
      expect(said()).not.toContain('Initech')
    })

    it('says nothing of another where there is none', async () => {
      await listing({ id: 'invitation-1', name: 'Initech', to: '/invited' })
      await open()
      expect(said()).toContain('Your workspaces, tasks,')
      expect(said()).not.toContain('stays there')
    })
  })

  it('says what goes and what is kept, and waits for the sentence', async () => {
    // Signing out clears the messages on screen.
    const signOut = vi.fn(() => { useToasts().toasts.value = [] })
    const { q } = await open({ signOut })
    expect(document.querySelector('[data-test=delete-account-kept]').textContent.replace(/\s+/g, ' ')).toContain(
      'Your name, email address and picture are erased too. An anonymous record that an account was deleted stays.')
    expect(document.querySelector('[role=dialog]').textContent).not.toContain('@deleted')
    expect(confirm().disabled).toBe(true)
    await type('delete all my data')
    expect(confirm().disabled).toBe(true)
    await type('DELETE ALL MY DATA')
    let finish
    deleteAccount.mockReturnValue(new Promise((resolve) => { finish = resolve }))
    confirm().click()
    await settle()
    expect(dialog()).toBeNull()
    expect(q('delete-account').disabled).toBe(true)
    expect(q('delete-account').textContent).toContain('Deleting')
    expect(signOut).not.toHaveBeenCalled()
    finish()
    await settle()
    expect(deleteAccount).toHaveBeenCalledExactlyOnceWith('DELETE ALL MY DATA')
    expect(signOut).toHaveBeenCalledExactlyOnceWith({ accountGone: true })
    expect(useToasts().toasts.value.at(-1).message).toBe('Your account is deleted')
  })

  it('deletes nothing when cancelled', async () => {
    await open()
    dialog().querySelector('[data-test=modal-close]').click()
    await settle()
    expect(dialog()).toBeNull()
    expect(deleteAccount).not.toHaveBeenCalled()
  })

  it('says why when it fails, and leaves the person signed in', async () => {
    const signOut = vi.fn()
    deleteAccount.mockRejectedValue(new Error('database unavailable'))
    const { q } = await open({ signOut })
    await type('DELETE ALL MY DATA')
    confirm().click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toBe('database unavailable')
    expect(signOut).not.toHaveBeenCalled()
    expect(q('delete-account').disabled).toBe(false)
  })

  it('has a Danger Zone of its own, last, which points to the export in Profile', async () => {
    route.query = { tab: 'profile' }
    const { q, el } = await mount()
    expect(q('delete-account')).toBeNull()
    const tabs = [...el.querySelectorAll('[role=tab]')]
    expect(tabs.at(-1).textContent).toContain('Danger Zone')
    tabs.at(-1).click()
    await settle()
    expect(replace).toHaveBeenLastCalledWith({ path: '/settings', query: { tab: 'danger' } })
    expect(q('delete-account')).not.toBeNull()
    q('danger-export').click()
    await settle()
    expect(q('export-data')).not.toBeNull()
  })

  it('is not offered before the page knows whose account it is', async () => {
    fetchUser.mockResolvedValue(null)
    route.query = { tab: 'danger' }
    const { q } = await mount()
    expect(q('delete-account').disabled).toBe(true)
  })

  it('works on a page with no shell around it', async () => {
    deleteAccount.mockResolvedValue()
    await open()
    await type('DELETE ALL MY DATA')
    confirm().click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toBe('Your account is deleted')
  })
})
