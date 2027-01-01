// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Whether a workspace's agent has a question waiting in its terminal arrives
 * over the account's event stream, which only the app shell reads: it keeps it
 * on the workspace, whose terminal icon and dots turn yellow for it.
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

describe('the app shell and a question waiting in a terminal', () => {
  it('keeps it on its workspace, and lets it go once answered', async () => {
    mountShell()

    const store = useWorkspaceStore()
    store.workspaces = [{ id: 'w1', name: 'Ops' }]

    stream.handler({ type: 'agent.asking', payload: { workspaceId: 'w1', asking: true } })
    expect(store.getWorkspace('w1').agentAsking).toBe(true)

    stream.handler({ type: 'agent.asking', payload: { workspaceId: 'w1', asking: false } })
    expect(store.getWorkspace('w1').agentAsking).toBe(false)
  })

  // The event that said so is never sent again, and a reconnect reads the
  // list again: the list has to say it, or the dots go back to normal.
  it('keeps it across a reconnect, from the list the server reads', async () => {
    mountShell()
    const store = useWorkspaceStore()
    stream.handler({ type: 'agent.asking', payload: { workspaceId: 'w1', asking: true } })
    api.fetchWorkspaces.mockResolvedValueOnce({ workspaces: [{ id: 'w1', name: 'Ops', agentAsking: true }, { id: 'w2', name: 'Web' }] })

    stream.connected.value = true
    await vi.waitFor(() => expect(store.workspaces).toHaveLength(2))
    expect(store.getWorkspace('w1').agentAsking).toBe(true)
    expect(store.getWorkspace('w2').agentAsking).toBeUndefined()
  })
})

describe('the app shell and an agent that does not answer', () => {
  it('keeps since when on its workspace, and lets it go once it answers', () => {
    mountShell()
    const store = useWorkspaceStore()
    store.workspaces = [{ id: 'w1', name: 'Ops' }]

    const quiet = { workspaceId: 'w1', noAnswerSince: '2026-01-01T10:00:00Z', noAnswerSessionId: 's1', noAnswerTaskIds: ['t1'] }
    stream.handler({ type: 'agent.noAnswer', payload: quiet })
    expect(store.getWorkspace('w1').noAnswerSince).toBe('2026-01-01T10:00:00Z')
    expect(store.getWorkspace('w1').noAnswerSessionId).toBe('s1')

    // Its agent gone, what was said of it goes too.
    store.updateAgentStatus('w1', false)
    store.updateAgentStatus('w1', true)
    expect(store.getWorkspace('w1').noAnswerSince).toBeUndefined()
    expect(store.getWorkspace('w1').noAnswerSessionId).toBeUndefined()
    stream.handler({ type: 'agent.noAnswer', payload: quiet })

    stream.handler({ type: 'agent.noAnswer', payload: { workspaceId: 'w1', noAnswerSince: null } })
    expect(store.getWorkspace('w1').noAnswerSince).toBeUndefined()

    // One that asks in its terminal waits for a person.
    stream.handler({ type: 'agent.noAnswer', payload: quiet })
    stream.handler({ type: 'agent.asking', payload: { workspaceId: 'w1', asking: false } })
    expect(store.getWorkspace('w1').noAnswerTaskIds).toEqual(['t1'])
    stream.handler({ type: 'agent.asking', payload: { workspaceId: 'w1', asking: true } })
    expect(store.getWorkspace('w1').noAnswerSince).toBeUndefined()

    // A workspace the store does not hold is left alone.
    stream.handler({ type: 'agent.noAnswer', payload: { workspaceId: 'w9', noAnswerSince: 'x' } })
    expect(store.getWorkspace('w9')).toBeUndefined()
  })
})

// A reloaded admin page has no route until its code has loaded, and the
// stream's 401 may come first: the auth guard decides then, not the stream.
describe('the app shell and a signed-out stream', () => {
  it('leaves for the login only from a loaded page that needs a user', () => {
    mountShell()
    expect(stream.isPublicPage()).toBe(true)
    route.matched = [{ path: '/tasks' }]
    expect(stream.isPublicPage()).toBe(false)
    app.unmount()
    route.meta = { public: true }
    mountShell()
    expect(stream.isPublicPage()).toBe(true)
    route.matched = []
    route.meta = {}
  })
})
