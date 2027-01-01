// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The manual Slack link form ends with its button on the right, as the other
 * settings actions do.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

// The page listens for changes made elsewhere; jsdom has no stream to open.
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {} }),
}))

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'w1' }, query: {} }),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
}))

const WORKSPACE = { id: 'w1', name: 'ops', slack: { enabled: true, installed: false, authUrl: '#read-with-the-page' } }
const getWorkspace = vi.hoisted(() => vi.fn())
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace,
  getWorkspaceToken: () => Promise.resolve({ token: 't' }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [WORKSPACE] }),
  fetchMachines: () => Promise.resolve({ machines: [] }),
}))

const { default: WorkspaceSettingsView } = await import('../src/views/WorkspaceSettingsView.vue')

const { toasts } = (await import('../src/composables/useToasts')).useToasts()

let app
beforeEach(() => {
  getWorkspace.mockReset().mockResolvedValue({ workspace: { ...WORKSPACE } })
})
afterEach(() => {
  app?.unmount()
  window.location.hash = ''
})

const settle = () => new Promise((r) => setTimeout(r, 30))

async function slackTab() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(WorkspaceSettingsView) })
  app.use(createPinia())
  app.component('RouterLink', { setup: (_, { slots }) => () => h('a', slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  ;[...el.querySelectorAll('nav button')].find((b) => b.textContent.trim() === 'Slack').click()
  await nextTick()
  return el
}

describe('Add to Slack', () => {
  it('leaves with a link read at the click', async () => {
    const el = await slackTab()
    getWorkspace.mockResolvedValue({ workspace: { ...WORKSPACE, slack: { ...WORKSPACE.slack, authUrl: '#read-at-the-click' } } })
    el.querySelector('[data-test="slack-connect"]').click()
    await settle()
    expect(window.location.hash).toBe('#read-at-the-click')
  })

  it('stays, and says so, when Slack was switched off meanwhile', async () => {
    for (const slack of [{ enabled: false }, undefined]) {
      const el = await slackTab()
      getWorkspace.mockResolvedValue({ workspace: { ...WORKSPACE, slack } })
      el.querySelector('[data-test="slack-connect"]').click()
      await settle()
      expect(window.location.href).not.toContain('undefined')
      expect(toasts.value.at(-1).message).toBe('Slack is not available on this server right now.')
      expect(el.querySelector('[data-test="slack-connect"]')).toBeNull()
      app.unmount()
      getWorkspace.mockResolvedValue({ workspace: { ...WORKSPACE } })
    }
  })

  it('stays, and says why, when no link can be read', async () => {
    const el = await slackTab()
    getWorkspace.mockRejectedValue(new Error('Failed to fetch workspace'))
    el.querySelector('[data-test="slack-connect"]').click()
    await settle()
    expect(window.location.hash).toBe('')
    expect(toasts.value.at(-1).message).toBe('Failed to fetch workspace')
  })
})

describe('Slack manual link', () => {
  it('puts the Link Slack Channel button on the right', async () => {
    const el = await slackTab()
    const button = (text) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === text)
    button('Advanced Option: Link Slack Channel Manually').click()
    await nextTick()

    const link = button('Link Slack Channel')
    expect(link.parentElement.classList).toContain('justify-end')
    expect(link.parentElement.classList).not.toContain('justify-start')
  })
})

describe('A connected workspace', () => {
  const authUrl = '#read-with-the-page?scope=chat%3Awrite%2Cfiles%3Aread'
  const connected = { ...WORKSPACE, slack: { ...WORKSPACE.slack, installed: true, channelId: 'C1', channelName: 'ops', authUrl } }

  it('can be added to Slack again without being disconnected', async () => {
    getWorkspace.mockResolvedValue({ workspace: connected })
    const el = await slackTab()
    const again = el.querySelector('[data-test="slack-connect-again"]')
    expect(again.textContent.trim()).toBe('Add to Slack again')
    getWorkspace.mockResolvedValue({ workspace: { ...connected, slack: { ...connected.slack, authUrl: '#read-at-the-click?scope=files%3Aread' } } })
    again.click()
    await settle()
    expect(window.location.hash).toBe('#read-at-the-click?scope=files%3Aread')
  })

  it('goes nowhere when the link read at the click does not ask to read files', async () => {
    getWorkspace.mockResolvedValue({ workspace: connected })
    const el = await slackTab()
    getWorkspace.mockResolvedValue({ workspace: { ...connected, slack: { ...connected.slack, authUrl: '#scope=chat%3Awrite' } } })
    el.querySelector('[data-test="slack-connect-again"]').click()
    await settle()
    expect(window.location.hash).toBe('')
    expect(toasts.value.at(-1).message).toContain('cannot ask Slack to read files')
  })

  it('is not offered it by a server that does not ask to read files', async () => {
    getWorkspace.mockResolvedValue({ workspace: { ...connected, slack: { ...connected.slack, authUrl: '#scope=chat%3Awrite' } } })
    const el = await slackTab()
    expect(el.querySelector('[data-test="slack-connect-again"]')).toBeNull()
  })

  it('is the only one offered that', async () => {
    const el = await slackTab()
    expect(el.querySelector('[data-test="slack-connect-again"]')).toBeNull()
  })
})
