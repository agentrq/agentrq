// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the app asks the server for, counted: the real app, router, guard and
 * API client, against a server faked at `fetch` and `EventSource`.
 */

import 'fake-indexeddb/auto'
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'

// An add-on's shell part with a public page a sign-in happens on, as an
// invitation's is.
const rooms = vi.hoisted(() => ({ signedIn: vi.fn(), forgetPerson: vi.fn() }))
vi.mock('../addons/index.js', () => ({
  default: [{
    name: 'rooms',
    pages: [{ path: '/join', component: { render: () => null }, meta: { public: true } }],
    shell: { signInPaths: ['/join'], ...rooms },
  }],
}))

const USER = { id: 'u1', name: 'Dev', email: 'user@example.com', addons: ['rooms'] }
const ANSWERS = {
  'auth/config': { rootLoginEnabled: true, googleLoginEnabled: false },
  workspaces: { workspaces: [] },
  'acp-registry/agents': { agents: [] },
  machines: { machines: [{ id: 'm1', name: 'box' }] },
  'account/settings': { settings: {} },
  sentry: null,
}

let server
let streams

const json = (status, body) => new Response(status === 204 ? null : JSON.stringify(body), { status })

/** As over a network, no answer comes within the tick that asked. */
function fakeFetch(input, init) {
  const url = new URL(String(input), 'http://localhost')
  const path = url.pathname.replace('/api/v1/', '')
  const name = `${init?.method && init.method !== 'GET' ? `${init.method} ` : ''}${path}`
  server.log.push(name)
  return new Promise((done) => setTimeout(done)).then(() => answer(name, path))
}

function answer(name, path) {
  if (server.override[name]) return server.override[name]()
  if (path.startsWith('/admin/v1/')) return Promise.resolve(json(401, {}))
  if (path === 'auth/config' || path === '/auth/admin/config') return Promise.resolve(json(200, ANSWERS['auth/config']))
  if (path === 'auth/refresh') {
    server.session = server.refreshable
    return Promise.resolve(json(server.session ? 200 : 401, {}))
  }
  if (path === 'auth/root/login') {
    server.session = server.refreshable = true
    return Promise.resolve(json(200, {}))
  }
  if (path === 'auth/logout') {
    server.session = server.refreshable = false
    return Promise.resolve(json(204))
  }
  if (!server.session) return Promise.resolve(json(401, {}))
  return Promise.resolve(json(200, path === 'auth/user' ? server.user : (path in ANSWERS ? ANSWERS[path] : {})))
}

class FakeEventSource {
  constructor(url) {
    this.url = url
    this.closed = false
    server.log.push(url.replace('/api/v1/', ''))
    streams.push(this)
    setTimeout(() => {
      if (this.closed) return
      if (server.session) this.onopen?.()
      else this.onerror?.(new Event('error'))
    })
  }
  addEventListener() {}
  close() { this.closed = true }
}

let app
let router
let el

/** Waits until nothing more has been asked for a while: a busy machine is slow. */
async function settle() {
  let seen
  do {
    seen = server.log.length
    await new Promise((r) => setTimeout(r, 100))
  } while (server.log.length !== seen)
}
const openStreams = () => streams.filter((s) => !s.closed)
const count = (name) => server.log.filter((entry) => entry === name).length
async function open(path, { platform = 'web' } = {}) {
  vi.resetModules()
  const { createAgentRQApp } = await import('../src/app')
  const { createMemoryHistory } = await import('vue-router')
  const history = createMemoryHistory()
  history.replace(path)
  ;({ app, router } = createAgentRQApp({ history, platform }))
  el = document.body.appendChild(document.createElement('div'))
  app.mount(el)
  await vi.waitFor(() => expect(router.currentRoute.value.matched.length).toBeGreaterThan(0), { timeout: 20_000 })
  await settle()
}

/** Signs in at /login's root token form, as a person would, with no reload. */
async function signIn() {
  const field = await vi.waitFor(() => {
    const input = el.querySelector('input[type="password"]')
    expect(input).not.toBeNull()
    return input
  })
  field.value = 'root-token'
  field.dispatchEvent(new Event('input'))
  field.closest('form').dispatchEvent(new Event('submit'))
  await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/tasks/active'), { timeout: 20_000 })
  await settle()
}

async function logOut() {
  el.querySelector('button[aria-expanded] span.leading-4').closest('button').click()
  await settle()
  ;[...el.querySelectorAll('button[role="menuitem"]')].find((b) => b.textContent.includes('Log out')).click()
  await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/login'), { timeout: 20_000 })
  await settle()
}

beforeEach(() => {
  server = { session: false, refreshable: false, user: USER, log: [], override: {} }
  streams = []
  rooms.signedIn.mockClear()
  rooms.forgetPerson.mockClear()
  localStorage.clear()
  vi.stubGlobal('fetch', vi.fn(fakeFetch))
  vi.stubGlobal('EventSource', FakeEventSource)
  // One tab: with no channel to others it leads its own streams at once.
  vi.stubGlobal('BroadcastChannel', undefined)
  vi.stubGlobal('matchMedia', (query) => ({ matches: false, media: query, addEventListener() {}, removeEventListener() {} }))
  vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(console, 'warn').mockImplementation(() => {})
})

afterEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
  delete window.agentrq
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('signed out, a public page asks only for what it needs', () => {
  it.each([
    ['/login', ['auth/config']],
    ['/login?error=signInFailed', ['auth/config']],
    ['/signup', ['auth/config']],
    ['/license-locked', []],
    ['/join', []],
    ['/admin/login', ['/auth/admin/config', 'auth/config']],
  ])('%s', async (path, asked) => {
    await open(path)

    expect([...server.log].sort()).toEqual(asked)
    expect(rooms.signedIn).not.toHaveBeenCalled()
  })

  // Their own reads tell them nobody is signed in, and send them to /admin/login.
  it.each(['/admin/hooks', '/admin/config', '/admin/admins', '/admin/setup'])('%s asks only the operator\'s API', async (path) => {
    await open(path)

    const users = server.log.filter((entry) => !/^(\w+ )?\/(auth\/)?admin\//.test(entry) && entry !== 'auth/config')
    expect(users).toEqual([])
  })

  it('in the desktop app too', async () => {
    window.agentrq = { connection: { get: async () => ({ locked: false }) } }

    await open('/login', { platform: 'desktop' })

    expect(server.log).toEqual(['auth/config'])
  })

  // How a returning person is let in without signing in again: one read of the
  // user, one renewal, and only then the login page.
  it.each(['/', '/settings', '/no/such/page'])('opening %s reads the user once and renews once', async (path) => {
    await open(path)

    expect(router.currentRoute.value.path).toBe('/login')
    expect(server.log).toEqual(['auth/user', 'POST auth/refresh', 'auth/config'])
    expect(rooms.signedIn).not.toHaveBeenCalled()
  })
})

describe('signed in', () => {
  beforeEach(() => {
    server.session = server.refreshable = true
  })

  it.each(['/settings', '/no/such/page'])('%s loads the shell and opens one stream', async (path) => {
    if (path === '/no/such/page') {
      vi.resetModules()
      const { createAgentRQApp } = await import('../src/app')
      const { createMemoryHistory } = await import('vue-router')
      const history = createMemoryHistory()
      history.replace(path)
      ;({ app, router } = createAgentRQApp({ history }))
      app.mount(document.body.appendChild(document.createElement('div')))
      await settle()
      await settle()
    } else {
      await open(path)
    }

    expect(count('auth/user')).toBe(1)
    expect(count('POST auth/refresh')).toBe(0)
    expect(count('acp-registry/agents')).toBe(1)
    expect(count('events/stream')).toBe(1)
    expect(count('workspaces')).toBeGreaterThan(0)
    expect(openStreams()).toHaveLength(1)
    expect(rooms.signedIn).toHaveBeenCalled()
  })

  it('asks for nothing else until the server says who is signed in', async () => {
    server.override['auth/user'] = () => new Promise(() => {})

    vi.resetModules()
    const { createAgentRQApp } = await import('../src/app')
    const { createMemoryHistory } = await import('vue-router')
    const history = createMemoryHistory()
    history.replace('/settings')
    ;({ app } = createAgentRQApp({ history }))
    app.mount(document.body.appendChild(document.createElement('div')))
    await settle()

    expect(server.log).toEqual(['auth/user'])
  })

  it('starts the loads side by side, none waiting on another, nor on the page', async () => {
    const never = () => new Promise(() => {})
    server.override.workspaces = never
    server.override['acp-registry/agents'] = never
    // On the home page, its machines are asked for before it opens.
    server.override.machines = never

    vi.resetModules()
    const { createAgentRQApp } = await import('../src/app')
    const { createMemoryHistory } = await import('vue-router')
    const history = createMemoryHistory()
    ;({ app, router } = createAgentRQApp({ history }))
    app.mount(document.body.appendChild(document.createElement('div')))
    await settle()

    expect(router.currentRoute.value.matched).toHaveLength(0)
    expect(server.log).toEqual(expect.arrayContaining(['workspaces', 'acp-registry/agents', 'events/stream']))
    expect(count('auth/user')).toBe(1)
  })

  it('with an expired access token, renews once and then loads each once', async () => {
    server.session = false

    await open('/settings')

    expect(server.log.slice(0, 3)).toEqual(['auth/user', 'POST auth/refresh', 'auth/user'])
    expect(count('POST auth/refresh')).toBe(1)
    expect(count('acp-registry/agents')).toBe(1)
    expect(count('events/stream')).toBe(1)
  })

  it('on a public page, loads nothing', async () => {
    await open('/login')

    expect(server.log).toEqual(['auth/config'])
  })

  it('asks for nothing but the user where the license is locked', async () => {
    server.user = { ...USER, license: { locked: true, message: 'locked' } }

    await open('/settings')

    expect(router.currentRoute.value.path).toBe('/license-locked')
    expect(server.log).toEqual(['auth/user'])
    expect(rooms.signedIn).not.toHaveBeenCalled()
  })

  it.each([
    ['cannot tell who is signed in', async () => json(503, {})],
    ['is not there', () => Promise.reject(new TypeError('offline'))],
  ])('loads nothing where the server %s', async (_, failing) => {
    server.override['auth/user'] = failing

    await open('/settings')

    expect(router.currentRoute.value.path).toBe('/login')
    expect(server.log).toEqual(['auth/user', 'auth/config'])
  })

  it('stops it all when the session ends, and asks for nothing more', async () => {
    const stopTimer = vi.spyOn(globalThis, 'clearInterval')
    const startTimer = vi.spyOn(globalThis, 'setInterval')
    await open('/settings')
    const { ACP_REGISTRY_REFRESH_MS } = await import('../src/composables/useAcpRegistry')
    const hourly = startTimer.mock.results[startTimer.mock.calls.findIndex(([, ms]) => ms === ACP_REGISTRY_REFRESH_MS)].value
    server.session = server.refreshable = false
    server.log.length = 0

    streams.at(-1).onerror(new Event('error'))
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/login'))
    await settle()

    expect(server.log).toEqual(['auth/user', 'POST auth/refresh', 'auth/config'])
    expect(openStreams()).toEqual([])
    expect(stopTimer).toHaveBeenCalledWith(hourly)
    expect(rooms.forgetPerson).toHaveBeenCalled()
  })
})

describe('signing in and out with no reload', () => {
  it('loads the shell on signing in, and stops it on signing out', async () => {
    await open('/login')
    expect(server.log).toEqual(['auth/config'])

    await signIn()

    expect(count('auth/user')).toBe(1)
    for (const load of ['acp-registry/agents', 'events/stream', 'account/settings']) expect(count(load), load).toBe(1)
    expect(count('workspaces')).toBeGreaterThan(0)
    expect(openStreams()).toHaveLength(1)
    server.log.length = 0

    await logOut()

    expect(server.log).toEqual(['POST auth/logout', 'auth/config'])
    expect(openStreams()).toEqual([])
  })

  it('loads it all again for whoever signs in next', async () => {
    await open('/login')
    await signIn()
    await logOut()
    server.log.length = 0

    await signIn()

    for (const load of ['auth/user', 'acp-registry/agents', 'events/stream', 'account/settings']) expect(count(load), load).toBe(1)
    expect(count('POST auth/refresh')).toBe(0)
    expect(openStreams()).toHaveLength(1)
  })

  it('loads the shell after a sign-in that started from a private page', async () => {
    await open('/settings')
    server.log.length = 0

    await signIn()

    expect(count('events/stream')).toBe(1)
    expect(count('acp-registry/agents')).toBe(1)
  })
})

// What the browser records of the last person read as signed in.
function readAsSignedIn(msAgo = 0) {
  localStorage.setItem('agentrq:signedIn', USER.id)
  localStorage.setItem('agentrq:owner', USER.id)
  localStorage.setItem('agentrq:signedInAt', String(Date.now() - msAgo))
}
const DAY = 24 * 60 * 60 * 1000

/** Mounts at `path` without waiting for the first page, which a read may hold. */
async function mountAt(path) {
  vi.resetModules()
  const { createAgentRQApp } = await import('../src/app')
  const { createMemoryHistory } = await import('vue-router')
  const history = createMemoryHistory()
  history.replace(path)
  ;({ app, router } = createAgentRQApp({ history }))
  app.mount(document.body.appendChild(document.createElement('div')))
  await settle()
}

describe('somebody read as signed in here within a day', () => {
  beforeEach(() => {
    server.session = server.refreshable = true
    readAsSignedIn()
  })

  it('is loaded for beside the read of who they are', async () => {
    server.override['auth/user'] = () => new Promise(() => {})

    await mountAt('/settings')

    expect(server.log).toEqual(expect.arrayContaining(['auth/user', 'workspaces', 'acp-registry/agents', 'events/stream']))
  })

  it('is loaded for once', async () => {
    await open('/settings')

    for (const load of ['auth/user', 'acp-registry/agents', 'events/stream']) expect(count(load), load).toBe(1)
    expect(openStreams()).toHaveLength(1)
    expect(rooms.signedIn).toHaveBeenCalled()
  })

  it('is waited for after more than a day', async () => {
    readAsSignedIn(DAY + 1000)
    server.override['auth/user'] = () => new Promise(() => {})

    await mountAt('/settings')

    expect(server.log).toEqual(['auth/user'])
  })

  it('has the time of the read recorded, and forgotten on signing out', async () => {
    readAsSignedIn(DAY + 1000)
    await open('/settings')
    expect(Date.now() - Number(localStorage.getItem('agentrq:signedInAt'))).toBeLessThan(DAY)

    await logOut()

    expect(localStorage.getItem('agentrq:signedInAt')).toBeNull()
    expect(openStreams()).toEqual([])
  })

  it('is not loaded for on a public page, which reads only who they are', async () => {
    await open('/login')

    expect([...server.log].sort()).toEqual(['auth/config', 'auth/user'])
    expect(openStreams()).toEqual([])
  })

  it('is not asked about on the operator\'s pages', async () => {
    await open('/admin/login')

    expect(server.log).not.toContain('auth/user')
  })

  it('stops the loads where the session has ended all the same', async () => {
    server.session = server.refreshable = false

    await open('/settings')

    expect(router.currentRoute.value.path).toBe('/login')
    expect(count('POST auth/refresh')).toBe(1)
    expect(openStreams()).toEqual([])
    expect(localStorage.getItem('agentrq:signedInAt')).toBeNull()
  })

  it.each([
    ['cannot tell who is signed in', async () => json(503, {})],
    ['is locked', async () => json(200, { ...USER, license: { locked: true, message: 'locked' } })],
  ])('stops the loads where the server %s', async (_, answering) => {
    server.override['auth/user'] = answering

    await open('/settings')

    expect(openStreams()).toEqual([])
  })
})

describe('a session that ran out with no tab open', () => {
  it.each(['/login', '/signup'])('is cleared by %s, which asks only that once', async (path) => {
    readAsSignedIn(3 * DAY)

    await open(path)

    expect([...server.log].sort()).toEqual(['POST auth/refresh', 'auth/config', 'auth/user'])
    expect(localStorage.getItem('agentrq:signedIn')).toBeNull()
    expect(openStreams()).toEqual([])

    app.unmount()
    server.log.length = 0
    await open(path)

    expect(server.log).toEqual(['auth/config'])
  })

  it('is kept for later where the server is not there', async () => {
    readAsSignedIn(3 * DAY)
    server.override['auth/user'] = () => Promise.reject(new TypeError('offline'))

    await open('/login')

    expect(localStorage.getItem('agentrq:signedIn')).toBe(USER.id)
  })
})

// Signed in over somebody else with no sign-out, as a provider's sign-in in a
// second tab does: a stream held since then is still the first person's.
describe('a browser that was somebody else\'s', () => {
  beforeEach(() => { server.session = server.refreshable = true })

  it('has its streams reopened once who is signed in is read', async () => {
    readAsSignedIn()
    localStorage.setItem('agentrq:owner', 'u0')
    localStorage.setItem('agentrq:signedIn', 'u0')

    await open('/settings')

    expect(streams.filter((s) => s.url.endsWith('events/stream'))).toHaveLength(2)
    expect(openStreams()).toHaveLength(1)
  })

  it('has them left alone for the same person', async () => {
    readAsSignedIn()

    await open('/settings')

    expect(streams.filter((s) => s.url.endsWith('events/stream'))).toHaveLength(1)
  })
})


// Refused their account, they are moved to their own on a reload
// (lostAccount.test.js). Where that fails they land here, offered it.
describe('somebody refused the account they worked on', () => {
  it('is told on the login page where they cannot be moved', async () => {
    server.override['auth/user'] = () => Promise.resolve(new Response('{}', { status: 403, headers: { 'X-AgentRQ-Refusal': 'account_not_allowed' } }))
    server.override['POST auth/refresh/account'] = () => Promise.resolve(json(503, {}))
    server.override['POST auth/refresh'] = () => Promise.resolve(json(503, {}))
    await open('/')

    expect(router.currentRoute.value.path).toBe('/login')
    expect(el.textContent).toContain('You can no longer work in this account.')
    expect(el.textContent).toContain('Go to your own account')
  })
})
