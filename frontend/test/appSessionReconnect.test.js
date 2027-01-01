// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * "Resuming session…" lasts from a task's `agent.session` resuming to its
 * ready, both live only. A stream that drops may lose the ready, so the shell
 * forgets every resuming task when it reconnects.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const route = vi.hoisted(() => ({ params: {}, path: '/', fullPath: '/', query: {}, meta: {}, matched: [] }))
const router = vi.hoisted(() => ({ push: () => {}, replace: () => {}, afterEach: () => {}, beforeEach: () => {}, resolve: () => ({ meta: {} }), currentRoute: { value: route }, options: { history: { location: '/' } } }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => router,
  RouterView: { render: () => null },
  RouterLink: { render: () => null },
}))

const stream = vi.hoisted(() => ({ handler: null, isConnected: null }))
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return {
    useEventBus: () => ({
      connect() {},
      disconnect() {},
      isConnected: (stream.isConnected = ref(false)),
      events: ref([]),
      onEvent: (fn) => { stream.handler = fn },
    }),
  }
})

vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  return Object.fromEntries(
    Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value])
  )
})

const { default: App } = await import('../src/App.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

let app

afterEach(() => app?.unmount())

describe('the app shell and a task resuming its agent session', () => {
  it('forgets it when the stream reconnects, its ready maybe lost', async () => {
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
    stream.isConnected.value = true
    await nextTick()
    stream.handler({ type: 'agent.session', payload: { taskId: 't1', state: 'resuming' } })
    expect(store.isResuming('t1')).toBe(true)

    stream.isConnected.value = false
    await nextTick()
    expect(store.isResuming('t1')).toBe(true)
    stream.isConnected.value = true
    await nextTick()
    expect(store.isResuming('t1')).toBe(false)
  })
})
