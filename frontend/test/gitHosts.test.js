// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The hosts a git sync can push to, read once from the server, and a
 * workspace's Git Sync tab, offered only when an admin set up one of them.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'w1' }, query: { tab: 'git' } }),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
}))

const WORKSPACE = { id: 'w1', name: 'ops' }
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: { ...WORKSPACE } }),
  getWorkspaceToken: () => Promise.resolve({ token: 't' }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [WORKSPACE] }),
  fetchMachines: () => Promise.resolve({ machines: [] }),
  getGitSync: vi.fn(() => Promise.resolve({ enabled: false })),
  getGitHubConnection: vi.fn(),
  getGitLabConnection: vi.fn(),
}))

const api = await import('../src/api')
const { gitHosts, resetGitHosts } = await import('../src/composables/useGitHosts')
const { default: WorkspaceSettingsView } = await import('../src/views/WorkspaceSettingsView.vue')

beforeEach(() => {
  vi.clearAllMocks()
  resetGitHosts()
})

describe('the git hosts', () => {
  it('says which hosts an admin turned on, read once', async () => {
    api.getGitHubConnection.mockResolvedValue({ enabled: true })
    api.getGitLabConnection.mockResolvedValue({ enabled: false })
    expect(await gitHosts()).toEqual({ github: true, gitlab: false })
    expect(await gitHosts()).toEqual({ github: true, gitlab: false })
    expect(api.getGitHubConnection).toHaveBeenCalledTimes(1)
  })

  it('reads them again after a failed read, taking a failure for no host', async () => {
    api.getGitHubConnection.mockRejectedValueOnce(new Error('down'))
    api.getGitLabConnection.mockResolvedValue({ enabled: true })
    expect(await gitHosts()).toEqual({ github: false, gitlab: true })
    api.getGitHubConnection.mockResolvedValue({ enabled: true })
    expect(await gitHosts()).toEqual({ github: true, gitlab: true })
    expect(api.getGitHubConnection).toHaveBeenCalledTimes(2)
  })
})

describe('a workspace\'s Git Sync tab', () => {
  let app
  afterEach(() => app?.unmount())

  async function mount() {
    const el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({ render: () => h(WorkspaceSettingsView) })
    app.use(createPinia())
    app.component('RouterLink', { setup: (_, { slots }) => () => h('a', slots.default?.()) })
    app.directive('click-outside', {})
    app.mount(el)
    await new Promise((r) => setTimeout(r, 30))
    const tab = [...el.querySelectorAll('nav button')].find((b) => b.textContent.trim() === 'Git Sync')
    return { tab, form: el.querySelector('[data-test=git-sync-form]') }
  }

  it('is not offered when no host is set up', async () => {
    api.getGitHubConnection.mockResolvedValue({ enabled: false })
    api.getGitLabConnection.mockResolvedValue({ enabled: false })
    const { tab, form } = await mount()
    expect(tab).toBeUndefined()
    expect(form).toBeNull()
    expect(api.getGitSync).not.toHaveBeenCalled()
  })

  it('is offered once GitLab alone is set up', async () => {
    api.getGitHubConnection.mockResolvedValue({ enabled: false })
    api.getGitLabConnection.mockResolvedValue({ enabled: true })
    const { tab } = await mount()
    expect(tab).toBeDefined()
    expect(api.getGitSync).toHaveBeenCalledWith('w1')
  })
})
