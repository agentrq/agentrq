// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Workspace settings have no Setup tab: a machine is set up on the machines
 * page, for every workspace at once, and an agent starts on the workspace's
 * own page. An old link to the tab lands there.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

// The page listens for changes made elsewhere; jsdom has no stream to open.
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {} }),
}))

const route = { params: { id: 'w1' }, query: {} }
const replace = vi.fn()
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn(), replace }) }))

const WORKSPACE = { id: 'w1', name: 'ops', workingDirectory: '/srv/ops', agentConnected: false }
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: { ...WORKSPACE } }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [WORKSPACE] }),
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
  app.component('RouterLink', {
    props: ['to'],
    setup: (p, { slots }) => () => h('a', { href: String(p.to) }, slots.default?.()),
  })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  document.body.innerHTML = ''
  localStorage.clear()
  replace.mockClear()
})
afterEach(() => app?.unmount())

describe('workspace settings without a Setup tab', () => {
  it('lists no Setup tab, and nothing for connecting an agent by hand', async () => {
    const el = await mount()
    const tabs = [...el.querySelectorAll('button')].map((b) => text(b))
    expect(tabs).toContain('General')
    expect(tabs).not.toContain('Setup')
    expect(text(el)).not.toMatch(/\.mcp\.json|settings\.local\.json|acp-gateway|Copy Config/)
  })

  it('sends an old link to the Setup tab to the workspace page', async () => {
    await mount({ tab: 'setup' })
    expect(replace).toHaveBeenCalledWith('/workspaces/w1')
  })

  it('opens any other tab a link names', async () => {
    await mount({ tab: 'danger' })
    expect(replace).not.toHaveBeenCalled()
  })
})
