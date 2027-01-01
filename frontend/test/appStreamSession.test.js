// Copyright 2027 Contextual, Inc. https://agentrq.com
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
  const router = { push: (...a) => nav.push(...a), replace: () => {}, afterEach: () => {}, beforeEach: () => {}, resolve: () => ({ meta: {} }), currentRoute: { value: nav.route }, options: { history: { get location() { return nav.location } } } }
  return {
    useRoute: () => nav.route,
    useRouter: () => router,
    RouterView: { render: () => null },
    RouterLink: { render: () => null },
  }
})

// An add-on's own page a sign-in happens on, such as an invitation's.
vi.mock('../addons/index.js', () => ({ default: [{ name: 'rooms', shell: { signInPaths: ['/join'] } }] }))

const unregister = vi.hoisted(() => vi.fn())
const connectWebMCP = vi.hoisted(() => vi.fn())
vi.mock('../src/composables/useWebMCP', async (importOriginal) => ({ ...(await importOriginal()), connectWebMCP }))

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
  connectWebMCP.mockReset()
  connectWebMCP.mockResolvedValue({ unregister })
  unregister.mockClear()
  reopenStreams.mockClear()
  connect.mockClear()
  nav.push.mockClear()
  localStorage.clear()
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
  // Not before: a page's stream would be opened again for nobody.
  it('reopens every stream on sign-out, once the pages have left', async () => {
    await mount()
    el.querySelector('[data-test=user-menu]').click()
    await nextTick()
    const logOut = [...el.querySelectorAll('button[role="menuitem"]')].find((b) => b.textContent.includes('Log out'))

    logOut.click()
    await new Promise((r) => setTimeout(r, 30))

    expect(reopenStreams).toHaveBeenCalledOnce()
    expect(nav.push).toHaveBeenCalledWith('/login')
    expect(nav.push.mock.invocationCallOrder[0]).toBeLessThan(reopenStreams.mock.invocationCallOrder[0])
  })

  // The page is not reloaded: what it holds for the person goes by hand.
  it('forgets the person on sign-out, in storage and in the shell', async () => {
    localStorage.setItem('auto_title_w1', 'off')
    localStorage.setItem('theme', 'dark')
    await mount()
    const avatar = () => el.querySelector('[data-test=user-menu] div').textContent.trim()
    expect(avatar()).toBe('D')
    const { useToasts } = await import('../src/composables/useToasts')
    const { addToast, toasts } = useToasts()
    addToast('a message of theirs')

    await shell.signOut()
    await nextTick()

    expect(avatar()).toBe('?')
    expect(toasts.value).toEqual([])
    expect(localStorage.getItem('auto_title_w1')).toBeNull()
    expect(localStorage.getItem('theme')).toBe('dark')
  })

  it('offers the browser agent its tools again after a log out that failed', async () => {
    await mount()
    connectWebMCP.mockClear()
    unregister.mockClear()
    fetch.mockImplementation(async () => new Response('{}', { status: 500 }))

    await shell.signOut()

    expect(unregister).toHaveBeenCalledOnce()
    expect(connectWebMCP).toHaveBeenCalledOnce()
  })

  it('offers them to nobody when the session ended while the log out failed', async () => {
    const { forgetPersonState } = await import('../src/utils/personState')
    await mount()
    connectWebMCP.mockClear()
    fetch.mockImplementation(async () => { forgetPersonState(); return new Response('{}', { status: 500 }) })

    await shell.signOut()

    expect(connectWebMCP).not.toHaveBeenCalled()
  })

  // Nobody is left to be signed in.
  it('forgets the person of a deleted account whatever the server answers', async () => {
    localStorage.setItem('agentrq:queued:w1:t1', '[{"id":1}]')
    await mount()
    fetch.mockImplementation(() => Promise.reject(new TypeError('offline')))

    await shell.signOut({ accountGone: true })

    expect(nav.push).toHaveBeenCalledWith('/login')
    expect(localStorage.getItem('agentrq:queued:w1:t1')).toBeNull()
  })

  it('forgets what the shell holds even where the login page cannot be opened', async () => {
    await mount()
    const avatar = () => el.querySelector('[data-test=user-menu] div').textContent.trim()
    nav.push.mockRejectedValueOnce(new Error('no such chunk'))

    await expect(shell.signOut()).rejects.toThrow('no such chunk')
    await nextTick()

    expect(avatar()).toBe('?')
  })

  it('does not register them twice when a log out fails while they are registering', async () => {
    connectWebMCP.mockImplementationOnce(() => new Promise(() => {}))
    await mount()
    fetch.mockImplementation(async () => new Response('{}', { status: 500 }))

    await shell.signOut()

    expect(connectWebMCP).toHaveBeenCalledOnce()
  })

  it('keeps no tools that were still registering when the person went', async () => {
    let registered
    connectWebMCP.mockImplementationOnce(() => new Promise((r) => { registered = r }))
    await mount()
    await shell.signOut()
    unregister.mockClear()

    registered({ unregister })
    await new Promise((r) => setTimeout(r, 0))

    expect(unregister).toHaveBeenCalledOnce()
  })

  // Failed calls open the breaker, which would answer for the server.
  it('asks the server to log out while the app is backing off it', async () => {
    const { apiBreaker } = await import('../src/utils/circuitBreaker')
    await mount()
    const busy = apiBreaker.wrap(async () => new Response('', { status: 429, headers: { 'Retry-After': '60' } }))
    await busy('/x')
    expect(apiBreaker.retryIn()).toBeGreaterThan(0)
    fetch.mockClear()

    await shell.signOut()

    expect(fetch.mock.calls.map(([url]) => url)).toContain('/api/v1/auth/logout')
    expect(nav.push).toHaveBeenCalledWith('/login')
  })

  it('keeps what was open over the page from the next person', async () => {
    await mount()
    window.dispatchEvent(new CustomEvent('open-command-palette'))
    await nextTick()
    const palette = () => document.body.querySelector('[role="dialog"]')
    expect(palette()).not.toBeNull()

    nav.route.meta = { public: true }
    await nextTick()

    expect(palette()).toBeNull()
  })

  it.each([
    ['is unreachable', () => Promise.reject(new TypeError('offline'))],
    ['refuses it', () => Promise.resolve(new Response('{}', { status: 500 }))],
  ])('says they are still signed in when the server %s', async (_, answer) => {
    await mount()
    fetch.mockImplementation(answer)
    localStorage.setItem('agentrq:queued:w1:t1', '[{"id":1}]')
    const { useToasts } = await import('../src/composables/useToasts')

    await shell.signOut()

    expect(nav.push).not.toHaveBeenCalledWith('/login')
    expect(reopenStreams).not.toHaveBeenCalled()
    expect(useToasts().toasts.value.at(-1).message).toContain('still signed in')
    expect(localStorage.getItem('agentrq:queued:w1:t1')).not.toBeNull()
  })

  const inBody = (text) => [...document.body.querySelectorAll('button')].find((b) => b.textContent.trim() === text)
  const chooseLogOut = async () => {
    await mount()
    document.body.querySelector('button[aria-expanded] span.leading-4').closest('button').click()
    await nextTick()
    inBody('Log out').click()
    await settle()
  }
  const settle = () => new Promise((r) => setTimeout(r, 0))

  it('logs out at once with nothing queued', async () => {
    await chooseLogOut()
    expect(nav.push).toHaveBeenCalledWith('/login')
  })

  it.each([
    ['[{"id":1}]', '1 unsent message still'],
    ['[{"id":1},{"id":2}]', '2 unsent messages still'],
  ])('asks before logging out deletes %s', async (queue, words) => {
    localStorage.setItem('agentrq:queued:w1:t1', queue)
    await chooseLogOut()
    expect(document.body.querySelector('[role="dialog"]').textContent).toContain(words)
    expect(nav.push).not.toHaveBeenCalledWith('/login')

    inBody('Cancel').click()
    await nextTick()
    expect(localStorage.getItem('agentrq:queued:w1:t1')).not.toBeNull()

    document.body.querySelector('button[aria-expanded] span.leading-4').closest('button').click()
    await nextTick()
    inBody('Log out').click()
    await nextTick()
    ;[...document.body.querySelector('[role="dialog"]').querySelectorAll('button')].at(-1).click()
    await settle()

    expect(nav.push).toHaveBeenCalledWith('/login')
    expect(localStorage.getItem('agentrq:queued:w1:t1')).toBeNull()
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
