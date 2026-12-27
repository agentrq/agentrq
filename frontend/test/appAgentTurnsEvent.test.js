// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Whether Stop reaches a workspace's agents, and whether every one ends its
 * turns with the usage footer, change as agents arrive and leave. The agents
 * event carries both, and the shell keeps them on the workspace, where the
 * composer reads them to decide whether to hold a message.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const route = vi.hoisted(() => ({ params: {}, path: '/', fullPath: '/', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: () => {}, replace: () => {}, afterEach: () => {}, beforeEach: () => {}, resolve: () => ({ meta: {} }), currentRoute: { value: route }, options: { history: { location: '/' } } }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => router,
  RouterView: { render: () => null },
  RouterLink: { render: () => null },
}))

// The shell's stream: what it registers is the handler under test, and
// whether it is connected, which a reconnect turns back on.
const stream = vi.hoisted(() => ({ handler: null, connected: null, isPublicPage: null }))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  stream.connected = ref(false)
  return {
    useEventBus: (_path, { isPublicPage } = {}) => {
      stream.isPublicPage = isPublicPage
      return {
        connect() {},
        disconnect() {},
        isConnected: stream.connected,
        events: ref([]),
        onEvent: (fn) => { stream.handler = fn },
      }
    },
  }
})

vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  const quiet = Object.fromEntries(
    Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value])
  )
  return quiet
})

const { default: App } = await import('../src/App.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const api = await import('../src/api')

let app

afterEach(() => {
  app?.unmount()
  stream.connected.value = false
})

function mountShell() {
  const pinia = createPinia()
  setActivePinia(pinia)
  app = createApp({ render: () => h(App) })
  app.use(pinia)
  app.component('RouterView', { render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = route
  app.config.globalProperties.$router = router
  app.mount(document.createElement('div'))
}

describe('the app shell and how agents end their turns', () => {
  it('keeps the answers each agents event brings on its workspace', () => {
    mountShell()
    const store = useWorkspaceStore()
    store.workspaces = [{ id: 'w1', name: 'Ops', agentSupportsStop: false, agentEndsTurns: false }]

    stream.handler({ type: 'agent.agents', payload: { workspaceId: 'w1', agents: [], supportsStop: true, endsTurns: true } })
    expect(store.getWorkspace('w1')).toMatchObject({ agentSupportsStop: true, agentEndsTurns: true })

    stream.handler({ type: 'agent.agents', payload: { workspaceId: 'w1', agents: [], supportsStop: true, endsTurns: false } })
    expect(store.getWorkspace('w1')).toMatchObject({ agentSupportsStop: true, agentEndsTurns: false })
  })

  it('leaves them alone on the other agent events, which do not carry them', () => {
    mountShell()
    const store = useWorkspaceStore()
    store.workspaces = [{ id: 'w1', name: 'Ops', agentSupportsStop: true, agentEndsTurns: true }]

    stream.handler({ type: 'agent.commands', payload: { workspaceId: 'w1', commands: [], agents: [] } })
    expect(store.getWorkspace('w1')).toMatchObject({ agentSupportsStop: true, agentEndsTurns: true })
  })
})
