// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The page's event streams are shared by every view, and a stream carries the
 * session it was opened with. Signing out, or in without a reload, must
 * reopen them, or the next person's views join the last one's stream.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, inject, nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const nav = vi.hoisted(() => ({ route: null, push: null, location: '/' }))
vi.mock('vue-router', async () => {
  const { reactive } = await import('vue')
  nav.route = reactive({ params: {}, path: '/', fullPath: '/', query: {}, meta: {}, matched: [{ path: '/' }] })
  nav.push = vi.fn()
  const router = { push: (...a) => nav.push(...a), replace: () => {}, afterEach: () => {}, beforeEach: () => {}, currentRoute: { value: nav.route }, options: { history: { get location() { return nav.location } } } }
  return {
    useRoute: () => nav.route,
    useRouter: () => router,
    RouterView: { render: () => null },
    RouterLink: { render: () => null },
  }
})

// An add-on's own page a sign-in happens on, such as an invitation's.
vi.mock('../addons/index.js', () => ({ default: [{ name: 'rooms', shell: { signInPaths: ['/join'] } }] }))

const reopenStreams = vi.hoisted(() => vi.fn())
const connect = vi.hoisted(() => vi.fn())
vi.mock('../src/useEventBus', async () => {
  const { ref } = await import('vue')
  return {
    reopenStreams,
    useEventBus: () => ({ connect, disconnect() {}, isConnected: ref(false), events: ref([]), onEvent: () => () => {} }),
  }
})

vi.mock('../src/api', async (importOriginal) => {
  const real = await importOriginal()
  return {
    ...Object.fromEntries(
      Object.entries(real).map(([name, value]) => [name, typeof value === 'function' ? vi.fn(async () => null) : value])
    ),
    fetchUser: vi.fn(async () => ({ id: 'u1', name: 'Dev', email: 'user@example.com' })),
  }
})

// Each sign-in's cache is a database of its own, swept on its own.
const sweepIfDue = vi.hoisted(() => vi.fn())
vi.mock('../src/composables/useCachedTasks', async (importOriginal) => ({
  ...(await importOriginal()),
  connectCache: vi.fn(async (user) => ({ user })),
}))
vi.mock('../src/composables/useCacheRetention', async (importOriginal) => ({
  ...(await importOriginal()),
  sweepIfDue,
  whenIdle: (task) => task(),
}))

const { default: App } = await import('../src/App.vue')

let app
let el
// What the shell hands the pages inside it.
const shell = {}

beforeEach(() => {
  reopenStreams.mockClear()
  connect.mockClear()
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 200 })))
  nav.route.meta = {}
  nav.route.path = '/'
  nav.route.matched = [{ path: '/' }]
  nav.location = '/'
})

afterEach(() => {
  app?.unmount()
  vi.unstubAllGlobals()
})

async function mount() {
  const pinia = createPinia()
  setActivePinia(pinia)
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(App) })
  app.use(pinia)
  app.component('RouterView', { setup() { shell.signOut = inject('signOut') }, render: () => null })
  app.component('RouterLink', { render: () => null })
  app.directive('click-outside', {})
  app.config.globalProperties.$route = nav.route
  app.config.globalProperties.$router = { push: nav.push }
  app.mount(el)
  await new Promise((r) => setTimeout(r, 30))
}

describe('the shell\'s streams and the session', () => {
  it('reopens every stream on sign-out, before going to the login page', async () => {
    await mount()
    el.querySelector('button[aria-expanded]').click()
    await nextTick()
    const logOut = [...el.querySelectorAll('button[role="menuitem"]')].find((b) => b.textContent.includes('Log out'))

    logOut.click()
    await new Promise((r) => setTimeout(r, 30))

    expect(reopenStreams).toHaveBeenCalledOnce()
    expect(nav.push).toHaveBeenCalledWith('/login')
  })

  it('signs out the same way for a page that asks, as after deleting the account', async () => {
    await mount()
    await shell.signOut()
    expect(reopenStreams).toHaveBeenCalledOnce()
    expect(nav.push).toHaveBeenCalledWith('/login')
  })

  it('sweeps the cache of whoever signed in last, not of the one before', async () => {
    const { fetchUser } = await import('../src/api')
    const { SWEEP_INTERVAL_MS } = await import('../src/composables/useCacheRetention')
    const every = vi.spyOn(globalThis, 'setInterval')
    const stop = vi.spyOn(globalThis, 'clearInterval')
    await mount()
    const timers = () => every.mock.calls.flatMap((call, i) => (call[1] === SWEEP_INTERVAL_MS ? [{ run: call[0], id: every.mock.results[i].value }] : []))
    const [first] = timers()

    fetchUser.mockResolvedValueOnce({ id: 'u2', name: 'Eve', email: 'eve@example.com' })
    nav.route.meta = { public: true }
    await nextTick()
    sweepIfDue.mockClear()
    nav.route.meta = {}
    await new Promise((r) => setTimeout(r, 30))

    const [, second] = timers()
    expect(stop).toHaveBeenCalledWith(first.id)
    second.run()
    const swept = sweepIfDue.mock.calls.map(([db]) => db.user)
    expect(swept).toHaveLength(2)
    expect(new Set(swept).size, `swept ${swept}`).toBe(1)
    expect(swept[0]).toContain('u2')
    every.mockRestore()
    stop.mockRestore()
  })

  it.each(['/login', '/signup', '/join', '/admin/login'])('reopens every stream when a sign-in leaves %s', async (path) => {
    nav.route.path = path
    nav.route.meta = { public: true }
    await mount()
    expect(reopenStreams).not.toHaveBeenCalled()

    nav.route.path = '/tasks'
    nav.route.meta = {}
    await nextTick()

    expect(reopenStreams).toHaveBeenCalledOnce()
  })

  it('leaves them alone on the way back from an admin page, which signs nobody in', async () => {
    nav.route.path = '/admin/config'
    nav.route.meta = { public: true }
    await mount()
    const { fetchUser } = await import('../src/api')
    fetchUser.mockClear()

    nav.route.path = '/tasks'
    nav.route.meta = {}
    await nextTick()
    await new Promise((r) => setTimeout(r, 0))

    expect(reopenStreams).not.toHaveBeenCalled()
    expect(fetchUser).toHaveBeenCalled()
  })

  // A locked server refuses each of these, which would move the page to the lock.
  it('makes no user call while it opens on an admin page, and all of them on leaving it', async () => {
    const api = await import('../src/api')
    const calls = [api.fetchWorkspaces, api.fetchAcpRegistryAgents, connect]
    calls.forEach((c) => c.mockClear())
    // Its page not loaded yet: the router knows no route, only the address.
    nav.route.matched = []
    nav.location = '/admin/config'
    await mount()
    nav.route.matched = [{ path: '/admin/config' }]
    nav.route.path = '/admin/config'
    nav.route.meta = { public: true }
    await new Promise((r) => setTimeout(r, 0))
    expect(calls.map((c) => c.mock.calls.length), 'workspaces, agent registry, stream').toEqual([0, 0, 0])

    nav.route.path = '/tasks'
    nav.route.meta = {}
    await new Promise((r) => setTimeout(r, 0))
    calls.forEach((c) => expect(c).toHaveBeenCalled())
  })

  it('leaves them alone moving between public pages', async () => {
    nav.route.path = '/login'
    nav.route.meta = { public: true }
    await mount()

    nav.route.path = '/signup'
    await nextTick()

    expect(reopenStreams).not.toHaveBeenCalled()
  })

  it('leaves them alone on the way to the login page', async () => {
    await mount()

    nav.route.meta = { public: true }
    await nextTick()

    expect(reopenStreams).not.toHaveBeenCalled()
  })
})
