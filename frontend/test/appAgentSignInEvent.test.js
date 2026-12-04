// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The sign-in link a workspace's agent waits on arrives over the account's
 * event stream, which only the app shell reads: it puts the link on the
 * workspace, where the workspace and terminal pages show it.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const route = vi.hoisted(() => ({ params: {}, path: '/', fullPath: '/', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: () => {}, replace: () => {}, afterEach: () => {}, beforeEach: () => {}, currentRoute: { value: route } }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => router,
  RouterView: { render: () => null },
  RouterLink: { render: () => null },
}))

// The shell's stream: what it registers is the handler under test.
const stream = vi.hoisted(() => ({ handler: null }))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return {
    useEventBus: () => ({
      connect() {},
      disconnect() {},
      isConnected: ref(false),
      events: ref([]),
      onEvent: (fn) => { stream.handler = fn },
    }),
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

let app

afterEach(() => app?.unmount())

describe('the app shell and a sign-in link', () => {
  it('puts the link on its workspace, and takes it down when it is answered', async () => {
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

    const store = useWorkspaceStore()
    store.workspaces = [{ id: 'w1', name: 'Ops' }]
    const signIn = { requestId: 'r1', message: 'Enter code FAKE-1234', url: 'https://example.com/device', expiresAt: '2030-01-01T00:00:00Z' }

    stream.handler({ type: 'agent.signIn', payload: { workspaceId: 'w1', signIn } })
    expect(store.getWorkspace('w1').agentSignIn).toEqual(signIn)

    stream.handler({ type: 'agent.signIn', payload: { workspaceId: 'w1', signIn: null } })
    expect(store.getWorkspace('w1').agentSignIn).toBeUndefined()
  })
})
