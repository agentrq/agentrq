// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Somebody with no account of their own in the web app: the real app, router,
 * guard and API client, against a server faked at `fetch` and `EventSource`.
 */

import 'fake-indexeddb/auto'
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'

// An add-on with the pages somebody with no account is sent to.
vi.mock('../addons/index.js', async () => {
  const { h } = await import('vue')
  const page = { render: () => h('div', { 'data-test': 'nowhere' }) }
  const invoices = { render: () => h('div', { 'data-test': 'invited' }) }
  return { default: [{ name: 'rooms', pages: [{ path: '/nowhere', component: page }, { path: '/invited', component: invoices }] }] }
})

const connectWebMCP = vi.hoisted(() => vi.fn())
vi.mock('../src/composables/useWebMCP', async (importOriginal) => ({ ...(await importOriginal()), connectWebMCP }))

const USER = { id: 'u1', name: 'Dev', email: 'user@example.com', addons: ['rooms'] }
const NONE = { pages: ['/nowhere', '/invited'] }
const ANSWERS = {
  'auth/config': { rootLoginEnabled: true },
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

const refusal = () => Promise.resolve(new Response(
  JSON.stringify({ error: 'no_account' }), { status: 403, headers: { 'X-AgentRQ-Refusal': 'no_account' } },
))

// What they are refused: all but the user.
const REFUSED = ['workspaces', 'machines', 'account/presets', 'account/settings', 'acp-registry/agents']

function lose() {
  server.user = { ...USER, noAccount: NONE }
  for (const name of REFUSED) server.override[name] = refusal
}

function regain() {
  server.user = USER
  server.override = {}
}

const path = () => router.currentRoute.value.path
const find = (name) => el.querySelector(`[data-test=${name}]`)
const goTo = async (to) => {
  await router.push(to)
  await settle()
}

// What each app listens for on the window: taken away with it, or one test's
// app would answer another's events.
let listening = []

beforeEach(() => {
  const listen = window.addEventListener.bind(window)
  vi.spyOn(window, 'addEventListener').mockImplementation((...args) => {
    listening.push(args)
    listen(...args)
  })
  server = { session: true, refreshable: true, user: USER, log: [], override: {} }
  connectWebMCP.mockReset().mockImplementation(async () => ({ unregister() {} }))
  streams = []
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
  for (const args of listening.splice(0)) window.removeEventListener(...args)
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const asked = () => server.log.filter((name) => REFUSED.includes(name) || name.includes('events'))
const shell = () => el.querySelector('nav')

describe('somebody with no account of their own', () => {
  it('lands on the add-on\'s page, with nothing around it and nothing else asked for', async () => {
    lose()
    await open('/machines')

    expect(path()).toBe('/nowhere')
    expect(find('nowhere')).not.toBeNull()
    expect(shell()).toBeNull()
    expect(openStreams()).toHaveLength(0)
    expect(asked()).toEqual([])
    expect(connectWebMCP).not.toHaveBeenCalled()
  })

  it('can use the other pages the add-on names, and no other, settings included', async () => {
    lose()
    await open('/invited')
    expect(find('invited')).not.toBeNull()

    for (const to of ['/settings', '/', '/invitedto']) {
      await goTo(to)
      expect(path()).toBe('/nowhere')
    }
    expect(asked()).toEqual([])
  })

  it('stops what was loaded before they were read, and shows no error', async () => {
    lose()
    localStorage.setItem('agentrq:signedIn', USER.id)
    localStorage.setItem('agentrq:owner', USER.id)
    localStorage.setItem('agentrq:signedInAt', String(Date.now()))
    await open('/machines')
    // Asked for beside the read, and refused.
    expect(asked()).toContain('workspaces')
    expect(path()).toBe('/nowhere')
    expect(openStreams()).toHaveLength(0)
    expect(el.textContent).not.toContain('Failed')
  })

  it('is moved there by a call refused while a page is open', async () => {
    await open('/')
    expect(shell()).not.toBeNull()
    expect(openStreams()).toHaveLength(1)

    lose()
    await goTo('/machines')
    await vi.waitFor(() => expect(path()).toBe('/nowhere'), { timeout: 20_000 })
    await settle()
    expect(shell()).toBeNull()
    expect(openStreams()).toHaveLength(0)
  })

  it('is moved there when the live events are cut, with nobody touching the page', async () => {
    await open('/machines')
    lose()
    openStreams()[0].onerror(new Event('error'))
    await vi.waitFor(() => expect(path()).toBe('/nowhere'), { timeout: 20_000 })
    await settle()
    expect(openStreams()).toHaveLength(0)
  })

  it('is moved off a page that was still opening when a call was refused', async () => {
    await open('/')
    let let_
    const held = new Promise((r) => { let_ = r })
    router.beforeEach(async (to) => { if (to.path === '/machines') await held })
    const going = router.push('/machines')
    await settle()
    lose()
    const { apiFetch } = await import('../src/api')
    await apiFetch('/api/v1/workspaces')
    await settle()
    let_()
    await going
    await vi.waitFor(() => expect(path()).toBe('/nowhere'), { timeout: 20_000 })
  })

  it('reads the user once for many refusals, and stays on a page of theirs', async () => {
    await open('/invited')
    lose()
    const before = count('auth/user')
    const { apiFetch } = await import('../src/api')
    await Promise.all([1, 2, 3].map(() => apiFetch('/api/v1/workspaces')))
    await settle()
    expect(count('auth/user')).toBe(before + 1)
    expect(path()).toBe('/invited')
    expect(shell()).toBeNull()
  })

  it('is not moved on a refusal while the user cannot be read, or by a public page', async () => {
    await open('/machines')
    lose()
    server.override['auth/user'] = () => Promise.resolve(json(500, {}))
    const { apiFetch } = await import('../src/api')
    await apiFetch('/api/v1/workspaces')
    await settle()
    expect(path()).toBe('/machines')

    delete server.override['auth/user']
    await goTo('/login')
    await apiFetch('/api/v1/workspaces')
    await settle()
    expect(path()).toBe('/login')
  })

  it('stays there while the server cannot be read', async () => {
    lose()
    await open('/')
    server.override['auth/user'] = () => Promise.resolve(json(503, {}))
    await goTo('/machines')
    expect(path()).toBe('/nowhere')
  })

  it('has the app back once they have an account', async () => {
    lose()
    await open('/')
    regain()
    await goTo('/machines')
    expect(path()).toBe('/machines')
    expect(shell()).not.toBeNull()
    expect(count('workspaces')).toBeGreaterThan(0)
    expect(openStreams()).toHaveLength(1)
  })

  it('is not sent to and fro when their account was closed before', async () => {
    server.user = { ...USER, closed: { message: 'Closed.', pages: ['/invited'] } }
    await open('/')
    expect(path()).toBe('/invited')
    server.user = { ...USER, noAccount: { pages: ['/nowhere'] } }
    const before = count('auth/user')
    router.push('/machines')
    await new Promise((r) => setTimeout(r, 1000))
    expect(path()).toBe('/nowhere')
    expect(count('auth/user') - before).toBeLessThan(5)
    expect(openStreams()).toHaveLength(0)
  })

  it('keeps the app when the next read says they have one after all', async () => {
    await open('/machines')
    const before = count('workspaces')
    let reads = 0
    server.override = {
      workspaces: () => { delete server.override.workspaces; return refusal() },
      'auth/user': () => Promise.resolve(json(200, reads++ ? USER : { ...USER, noAccount: NONE })),
    }
    const { apiFetch } = await import('../src/api')
    await apiFetch('/api/v1/workspaces')
    await vi.waitFor(() => expect(reads).toBeGreaterThan(1), { timeout: 20_000 })
    await settle()
    expect(shell()).not.toBeNull()
    expect(openStreams()).toHaveLength(1)
    expect(count('workspaces')).toBeGreaterThan(before + 1)
  })

  it('is not said of whoever signs in while the last person was read', async () => {
    await open('/')
    let answerIt
    server.override['auth/user'] = () => new Promise((r) => { answerIt = () => r(json(200, { ...USER, noAccount: NONE })) })
    const { forgetPersonState } = await import('../src/utils/personState')
    const { forgetUser } = await import('../src/api')
    const { noAccount } = await import('../src/utils/noAccount')
    forgetUser()
    const going = router.push('/machines')
    await vi.waitFor(() => expect(answerIt).toBeTruthy())
    forgetPersonState()
    delete server.override['auth/user']
    answerIt()
    await going
    await settle()
    expect(noAccount.value).toBeNull()
    expect(path()).toBe('/machines')
  })

  it('is not taken for the next person', async () => {
    lose()
    await open('/')
    const { forgetPersonState } = await import('../src/utils/personState')
    const { noAccount } = await import('../src/utils/noAccount')
    expect(noAccount.value).toEqual(NONE)
    forgetPersonState()
    expect(noAccount.value).toBeNull()
  })
})
