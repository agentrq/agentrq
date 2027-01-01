// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The "Agent Needs You" event trigger on a workspace's notifications tab:
 * it shows what the workspace has saved, and saves what it is set to.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

// The page listens for changes made elsewhere; jsdom has no stream to open.
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {} }),
}))

const route = { params: { id: 'w1' }, query: { tab: 'notifications' } }
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))

const WORKSPACE = { id: 'w1', name: 'ops', notificationSettings: { agentNeedsInput: true, channels: ['email'] } }
let loaded = WORKSPACE
const updateWorkspace = vi.fn((_id, ws) => Promise.resolve({ workspace: { ...loaded, ...ws } }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: { ...loaded } }),
  getWorkspaceToken: () => Promise.resolve({ token: 't' }),
  updateWorkspace: (...a) => updateWorkspace(...a),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [loaded] }),
  fetchMachines: () => Promise.resolve({ machines: [] }),
}))

const { default: WorkspaceSettingsView } = await import('../src/views/WorkspaceSettingsView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

const settle = () => new Promise((r) => setTimeout(r, 30))
const text = (n) => (n?.textContent ?? '').replace(/\s+/g, ' ').trim()
let app

async function mount(workspace) {
  loaded = workspace
  const el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  app = createApp({ render: () => h(WorkspaceSettingsView) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = [{ ...workspace }]
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: String(p.to) }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  const toggle = [...el.querySelectorAll('[data-test=event-triggers] label')].find((l) => text(l) === 'Agent Needs You')
  return { el, toggle }
}

async function save(el) {
  const button = [...el.querySelectorAll('button')].find((b) => text(b) === 'Update Workspace')
  button.closest('form').dispatchEvent(new Event('submit', { cancelable: true }))
  await settle()
  return updateWorkspace.mock.calls.at(-1)[1].notificationSettings
}

beforeEach(() => {
  document.body.innerHTML = ''
  localStorage.clear()
  vi.clearAllMocks()
})
afterEach(() => app?.unmount())

describe('the Agent Needs You trigger', () => {
  it('shows the saved setting and turns it off', async () => {
    const { el, toggle } = await mount(WORKSPACE)
    expect(toggle).toBeTruthy()
    const sw = toggle.querySelector('[role=switch]')
    expect(sw.getAttribute('aria-checked')).toBe('true')
    sw.click()
    await settle()
    expect((await save(el)).agentNeedsInput).toBe(false)
  })

  it('is off for a workspace that never set it, and turns on', async () => {
    const { el, toggle } = await mount({ id: 'w1', name: 'ops' })
    const sw = toggle.querySelector('[role=switch]')
    expect(sw.getAttribute('aria-checked')).toBe('false')
    sw.click()
    await settle()
    expect((await save(el)).agentNeedsInput).toBe(true)
  })
})
