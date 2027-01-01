// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Once signed in, the app hands WebMCP core's calls and those of the add-ons
 * that are on, with the add-ons themselves, whose tools make those calls.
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
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return { useEventBus: () => ({ connect() {}, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent() {} }) }
})
vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  const mocked = Object.fromEntries(Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value]))
  mocked.fetchUser = vi.fn(async () => ({ id: 'u1', name: 'Ada', addons: ['boards'] }))
  return mocked
})
vi.mock('../src/composables/useCachedTasks', async (importOriginal) => ({
  ...(await importOriginal()),
  connectCache: vi.fn(async () => null),
}))
vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))
const connectWebMCP = vi.hoisted(() => vi.fn(async () => ({})))
vi.mock('../src/composables/useWebMCP', async (importOriginal) => ({ ...(await importOriginal()), connectWebMCP }))

const { default: App } = await import('../src/App.vue')
const { setTextLinks } = await import('../src/utils/textLinks')
const { renderMarkdown } = await import('../src/utils/markdown')
const api = await import('../src/api')
const { boards } = await import('./addOnFixture.js')

let app, el
afterEach(() => {
  app?.unmount()
  el?.remove()
  setTextLinks([])
})

describe('WebMCP, once signed in', () => {
  it("gets core's calls, and the calls and tools of the add-ons that are on", async () => {
    setActivePinia(createPinia())
    el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({ render: () => h(App) })
    app.use(createPinia())
    app.component('RouterView', { render: () => null })
    app.component('RouterLink', { render: () => null })
    app.directive('click-outside', {})
    app.config.globalProperties.$route = route
    app.config.globalProperties.$router = router
    app.mount(el)

    await vi.waitFor(() => expect(connectWebMCP).toHaveBeenCalledTimes(1))
    const given = connectWebMCP.mock.calls[0][0]
    expect(given.router).toBe(router)
    expect(given.api.fetchUser).toBe(api.fetchUser)
    expect(given.api.listBoards).toBe(boards.api.listBoards)
    expect(given.addOns).toEqual([boards])
    // Bare text the add-ons that are on recognise links to its page.
    expect(renderMarkdown('B-7')).toContain('href="/teams/t1/boards/B-7"')
  })
})
