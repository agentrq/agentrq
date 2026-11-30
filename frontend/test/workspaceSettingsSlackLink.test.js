// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The manual Slack link form ends with its button on the right, as the other
 * settings actions do.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'w1' }, query: {} }),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
}))

const WORKSPACE = { id: 'w1', name: 'ops', slack: { enabled: true, installed: false } }
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: { ...WORKSPACE } }),
  getWorkspaceToken: () => Promise.resolve({ token: 't' }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [WORKSPACE] }),
  fetchMachines: () => Promise.resolve({ machines: [] }),
}))

const { default: WorkspaceSettingsView } = await import('../src/views/WorkspaceSettingsView.vue')

let app
afterEach(() => app?.unmount())

describe('Slack manual link', () => {
  it('puts the Link Slack Channel button on the right', async () => {
    const el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({ render: () => h(WorkspaceSettingsView) })
    app.use(createPinia())
    app.component('RouterLink', { setup: (_, { slots }) => () => h('a', slots.default?.()) })
    app.directive('click-outside', {})
    app.mount(el)
    await new Promise((r) => setTimeout(r, 30))

    const button = (text) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === text)
    ;[...el.querySelectorAll('nav button')].find((b) => b.textContent.trim() === 'Slack').click()
    await nextTick()
    button('Advanced Option: Link Slack Channel Manually').click()
    await nextTick()

    const link = button('Link Slack Channel')
    expect(link.parentElement.classList).toContain('justify-end')
    expect(link.parentElement.classList).not.toContain('justify-start')
  })
})
