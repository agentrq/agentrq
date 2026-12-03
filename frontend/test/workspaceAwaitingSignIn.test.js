// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A workspace whose agent waits on the sign-in card says so, rather than that
 * it is offline: the agent is running, and a second one would be refused.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'ws1' }, path: '/workspaces/ws1', query: {} }),
  useRouter: () => ({ push: vi.fn() }),
  RouterView: { render: () => null },
}))

vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, events: ref([]), isConnected: ref(true) }) }
})

const workspace = vi.hoisted(() => ({ current: null }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: workspace.current }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
}))

const stub = { render: () => null }
vi.mock('../src/components/TaskFeed.vue', () => ({ default: stub }))
vi.mock('../src/components/StartAgentPanel.vue', () => ({
  default: { render: () => h('div', { 'data-test': 'start-agent-panel' }) },
}))

const { default: WorkspaceDetailView } = await import('../src/views/WorkspaceDetailView.vue')

const signIn = (expiresAt) => ({
  requestId: 'r1',
  message: 'Enter code FAKE-1234 at the link to sign in.',
  url: 'https://example.com/device',
  expiresAt,
})
const soon = () => new Date(Date.now() + 60_000).toISOString()

let app
let el

afterEach(() => {
  app?.unmount()
  el?.remove()
})

async function mount(ws) {
  workspace.current = { id: 'ws1', name: 'Ops', ...ws }
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(WorkspaceDetailView) })
  app.use(createPinia())
  app.component('RouterLink', { render() { return h('a', this.$slots.default?.()) } })
  app.component('RouterView', stub)
  app.directive('click-outside', {})
  app.mount(el)
  await new Promise((r) => setTimeout(r, 30))
}

const q = (s) => el.querySelector(s)

describe('a workspace waiting for its agent to be signed in', () => {
  it('says it waits for the sign-in, and offers no second agent', async () => {
    await mount({ agentConnected: false, agentSignIn: signIn(soon()) })
    expect(q('[data-test="agent-sign-in-card"]')).not.toBeNull()
    expect(q('[data-test="awaiting-sign-in"]')).not.toBeNull()
    expect(el.textContent).toContain('Waiting for you to sign in')
    expect(el.textContent).toContain('The agent has started, and goes on once you sign in at the link above.')
    expect(el.textContent).not.toContain('Agent is Offline')
    expect(q('[data-test="start-agent-panel"]')).toBeNull()
  })

  it('is offline again once the link has expired', async () => {
    await mount({ agentConnected: false, agentSignIn: signIn(new Date(Date.now() - 1000).toISOString()) })
    expect(q('[data-test="awaiting-sign-in"]')).toBeNull()
    expect(q('[data-test="start-agent-panel"]')).not.toBeNull()
  })

  it('is not waiting while an agent is connected', async () => {
    await mount({ agentConnected: true, agentSignIn: signIn(soon()) })
    expect(q('[data-test="awaiting-sign-in"]')).toBeNull()
    expect(q('[data-test="start-agent-panel"]')).toBeNull()
  })
})
