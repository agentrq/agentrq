// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An add-on the server has on adds its tab to a workspace's settings, after
 * the built-in ones, and draws it; one that is off adds nothing.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, defineComponent, h } from 'vue'
import { createPinia } from 'pinia'

const route = { params: { id: 'w1' }, query: {} }
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn(), replace: vi.fn() }) }))

const WORKSPACE = { id: 'w1', name: 'ops', workingDirectory: '/srv/ops', agentConnected: false }
let user = { addons: ['notes'] }
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: { ...WORKSPACE } }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [WORKSPACE] }),
  fetchUser: () => Promise.resolve(user),
}))

const NotesPanel = defineComponent({
  props: { workspaceId: String, isFork: Boolean },
  setup: (p) => () => h('p', { 'data-test': 'notes-panel' }, `notes of ${p.workspaceId}, fork ${p.isFork}`),
})
vi.mock('../addons/index.js', () => ({
  default: [{ name: 'notes', workspaceSettingsTabs: [{ id: 'main', label: 'Notes', icon: 'M0 0', component: NotesPanel }] }],
}))

const { default: WorkspaceSettingsView } = await import('../src/views/WorkspaceSettingsView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

const settle = () => new Promise((r) => setTimeout(r, 30))
const text = (n) => (n?.textContent ?? '').replace(/\s+/g, ' ').trim()
let app

async function mount(query = {}) {
  route.query = query
  const el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  app = createApp({ render: () => h(WorkspaceSettingsView) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = [{ ...WORKSPACE }]
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: String(p.to) }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  document.body.innerHTML = ''
  localStorage.clear()
  user = { addons: ['notes'] }
})
afterEach(() => app?.unmount())

describe('an add-on\'s workspace settings tab', () => {
  it('follows the built-in tabs and draws the add-on\'s panel', async () => {
    const el = await mount({ tab: 'addon-notes-main' })
    const tabs = [...el.querySelectorAll('[role=tab], button')].map(text)
    expect(tabs.indexOf('Notes')).toBeGreaterThan(tabs.indexOf('Local Storage'))
    expect(text(el.querySelector('[data-test=notes-panel]'))).toBe('notes of w1, fork false')
  })

  it('is not drawn on another tab', async () => {
    const el = await mount()
    expect(el.querySelector('[data-test=notes-panel]')).toBeNull()
  })

  it('is not offered when the server has the add-on off', async () => {
    user = { addons: [] }
    const el = await mount({ tab: 'addon-notes-main' })
    expect([...el.querySelectorAll('button')].map(text)).not.toContain('Notes')
    expect(el.querySelector('[data-test=notes-panel]')).toBeNull()
  })
})
