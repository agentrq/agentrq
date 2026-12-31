// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A closed account in the web app: the real app, router, guard and API client,
 * against a server faked at `fetch` and `EventSource`, as one with an add-on
 * that closes accounts answers.
 */

import 'fake-indexeddb/auto'
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'

// An add-on with the page a closed account is sent to.
vi.mock('../addons/index.js', async () => {
  const { h } = await import('vue')
  const page = { render: () => h('div', { 'data-test': 'billing' }) }
  const invoices = { render: () => h('div', { 'data-test': 'invoices' }) }
  return { default: [{ name: 'rooms', pages: [{ path: '/billing', component: page }, { path: '/invoices', component: invoices }] }] }
})

const connectWebMCP = vi.hoisted(() => vi.fn())
vi.mock('../src/composables/useWebMCP', async (importOriginal) => ({ ...(await importOriginal()), connectWebMCP }))

const USER = { id: 'u1', name: 'Dev', email: 'user@example.com', addons: ['rooms'] }
const CLOSED = { message: 'This account is closed.', pages: ['/billing'] }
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

async function logOut() {
  el.querySelector('button[aria-expanded] span.leading-4').closest('button').click()
  await settle()
  ;[...el.querySelectorAll('button[role="menuitem"]')].find((b) => b.textContent.includes('Log out')).click()
  await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/login'), { timeout: 20_000 })
  await settle()
}

const refusal = () => Promise.resolve(new Response(
  JSON.stringify({ error: { code: 403, message: CLOSED.message, page: CLOSED.pages[0], reason: 'account_closed' } }),
  { status: 403, headers: { 'X-AgentRQ-Account-State': 'closed' } },
))

// What a closed account is refused.
const REFUSED = ['workspaces', 'machines', 'account/presets', 'acp-registry/agents']

function close() {
  server.user = { ...USER, closed: CLOSED }
  for (const name of REFUSED) server.override[name] = refusal
}

function reopen() {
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

describe('a closed account', () => {
  it('lands on the add-on\'s page, and loads nothing it is refused', async () => {
    close()
    await open('/machines')

    expect(path()).toBe('/billing')
    expect(find('billing')).not.toBeNull()
    expect(find('account-closed')).toBeNull()
    expect(openStreams()).toHaveLength(0)
    expect(server.log.filter((name) => REFUSED.includes(name) || name.includes('events'))).toEqual([])
    // Its clock is still its own.
    expect(count('account/settings')).toBe(1)
  })

  // The menu offers what opens: a closed account's pages are the add-on's and
  // its settings, so none of the rest.
  it('is offered no page that would only send it back', async () => {
    close()
    await open('/settings')
    const offered = () => [...el.querySelectorAll('nav a[href^="/"]')].map((a) => a.getAttribute('href'))

    expect(offered()).toEqual([])
    expect(el.querySelector('[data-test=pro-team-switch]')).toBeNull()
    expect(el.querySelector('[data-test=user-menu]')).not.toBeNull()
    expect(el.querySelector('[data-test=report-issue]')).not.toBeNull()

    reopen()
    const { noteAccount } = await import('../src/utils/closedAccount')
    noteAccount(null)
    await settle()
    expect(offered()).toEqual(expect.arrayContaining(['/workspaces/new', '/pano', '/events', '/workflows', '/machines']))
  })

  it('keeps its settings, without the presets, and is told why there', async () => {
    close()
    await open('/settings')

    expect(path()).toBe('/settings')
    expect(find('account-closed').textContent).toContain(CLOSED.message)
    expect(find('account-closed').querySelector('a').getAttribute('href')).toBe('/billing')
    expect(el.querySelector('#settings-tab-general')).not.toBeNull()
    expect(el.querySelector('#settings-tab-presets')).toBeNull()

    await goTo('/')
    expect(path()).toBe('/billing')
  })

  it('is moved there as soon as a call is refused', async () => {
    await open('/settings')
    expect(el.querySelector('#settings-tab-presets')).not.toBeNull()
    expect(openStreams()).toHaveLength(1)

    close()
    await goTo('/settings?tab=presets')

    await vi.waitFor(() => expect(find('account-closed')).not.toBeNull())
    expect(el.querySelector('#settings-tab-presets')).toBeNull()
    expect(openStreams()).toHaveLength(0)
  })

  it('is moved there when its live events are cut, with nobody touching the page', async () => {
    await open('/machines')
    expect(openStreams()).toHaveLength(1)

    close()
    openStreams()[0].onerror(new Event('error'))

    await vi.waitFor(() => expect(path()).toBe('/billing'), { timeout: 20_000 })
    await settle()
    expect(openStreams()).toHaveLength(0)
  })

  it('stays where it is when the check after a cut cannot be read', async () => {
    await open('/machines')

    server.override['auth/user'] = () => Promise.resolve(new Response('<html>', { status: 200 }))
    openStreams()[0].onerror(new Event('error'))
    await settle()

    expect(path()).toBe('/machines')
    const { closedAccount } = await import('../src/utils/closedAccount')
    expect(closedAccount.value).toBeNull()
  })

  it('has everything back once it is open again', async () => {
    close()
    await open('/')
    expect(path()).toBe('/billing')

    reopen()
    await goTo('/machines')

    expect(path()).toBe('/machines')
    expect(find('account-closed')).toBeNull()
    await vi.waitFor(() => expect(openStreams()).toHaveLength(1))
    expect(count('workspaces')).toBeGreaterThan(0)
  })

  it('is left on another of the add-on\'s pages when a call there is refused', async () => {
    await open('/invoices')
    close()
    server.user = { ...USER, closed: { ...CLOSED, pages: ['/billing', '/invoices'] } }

    const { fetchWorkspaces } = await import('../src/api')
    await fetchWorkspaces().catch(() => {})
    await settle()

    expect(path()).toBe('/invoices')
    expect(find('invoices')).not.toBeNull()
  })

  it('has everything back when something other than a page notes it is open', async () => {
    close()
    await open('/billing')
    reopen()

    // As the check after a cut stream does.
    const { noteAccount } = await import('../src/utils/closedAccount')
    noteAccount(null)
    await settle()
    await goTo('/machines')

    expect(path()).toBe('/machines')
    expect(count('workspaces')).toBeGreaterThan(0)
  })

  it('stays signed in while who is signed in cannot be read between pages', async () => {
    close()
    await open('/billing')

    for (const failing of [() => Promise.reject(new TypeError('offline')), () => Promise.resolve(json(500, {}))]) {
      server.override['auth/user'] = failing
      await goTo('/settings')
      expect(path()).toBe('/settings')
      // Still closed, as last heard: a page it cannot use leads to the add-on's.
      await goTo('/machines')
      expect(path()).toBe('/billing')
    }

    server.override['auth/user'] = () => Promise.resolve(json(401, {}))
    server.session = server.refreshable = false
    await goTo('/settings')
    expect(path()).toBe('/login')
  })

  it('is moved on though who is signed in cannot be read just then', async () => {
    await open('/machines')
    close()
    server.override['auth/user'] = () => {
      delete server.override['auth/user']
      return Promise.resolve(json(500, {}))
    }

    const { fetchWorkspaces } = await import('../src/api')
    await fetchWorkspaces().catch(() => {})

    await vi.waitFor(() => expect(path()).toBe('/billing'))
  })

  it('is moved on when it is noted as a page is already being opened', async () => {
    await open('/machines')
    close()
    const { noteAccount } = await import('../src/utils/closedAccount')
    // Past the guard that asks who is signed in.
    const drop = router.beforeEach(() => {
      drop()
      noteAccount(CLOSED)
    })

    await goTo('/workflows')

    await vi.waitFor(() => expect(path()).toBe('/billing'))
  })

  it('can sign out, and the next person is not closed', async () => {
    close()
    await open('/settings')

    await logOut()

    expect(path()).toBe('/login')
    const { closedAccount } = await import('../src/utils/closedAccount')
    expect(closedAccount.value).toBeNull()
  })

  it('is told so when it signs in over somebody else with no reload', async () => {
    await open('/settings')
    await goTo('/login')

    server.user = { ...USER, id: 'somebody-else', closed: CLOSED }
    await goTo('/settings')

    await vi.waitFor(() => expect(find('account-closed')).not.toBeNull())
  })

  it('is not taken for closed by a read begun before its person was forgotten', async () => {
    await open('/settings')
    await goTo('/login')
    let answerUser
    server.override['auth/user'] = () => new Promise((resolve) => { answerUser = resolve })
    const moving = router.push('/settings')
    await vi.waitFor(() => expect(answerUser).toBeTypeOf('function'))

    const { forgetPersonState } = await import('../src/utils/personState')
    const { closedAccount } = await import('../src/utils/closedAccount')
    forgetPersonState()
    delete server.override['auth/user']
    answerUser(json(200, { ...USER, closed: CLOSED }))
    await moving
    await settle()

    expect(closedAccount.value).toBeNull()
    expect(find('account-closed')).toBeNull()
  })

  it('does not reload over and over while a server has not heard of the closing', async () => {
    await open('/machines')
    const users = count('auth/user')
    const lists = count('workspaces')
    // Refused, while who is signed in is still read as open.
    for (const name of REFUSED) server.override[name] = refusal
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { fetchWorkspaces } = await import('../src/api')
    await fetchWorkspaces().catch(() => {})
    await settle()
    expect(path()).toBe('/billing')
    expect(count('auth/user') - users).toBeLessThan(4)
    expect(count('workspaces') - lists).toBeLessThan(5)

    // Asked again later, and open by then: everything is back.
    server.override = {}
    await vi.advanceTimersByTimeAsync(30_000)
    vi.useRealTimers()
    await settle()
    const { closedAccount } = await import('../src/utils/closedAccount')
    expect(closedAccount.value).toBeNull()
    await vi.waitFor(() => expect(openStreams()).toHaveLength(1))
  })

  it('stays closed when the later read fails too', async () => {
    await open('/machines')
    for (const name of REFUSED) server.override[name] = refusal
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { fetchWorkspaces } = await import('../src/api')
    await fetchWorkspaces().catch(() => {})
    await settle()
    server.override['auth/user'] = () => Promise.reject(new TypeError('offline'))
    await vi.advanceTimersByTimeAsync(30_000)
    vi.useRealTimers()
    await settle()

    const { closedAccount } = await import('../src/utils/closedAccount')
    expect(closedAccount.value).not.toBeNull()
    expect(path()).toBe('/billing')
  })

  it('has everything back though the read after the one that found it open fails', async () => {
    close()
    await open('/billing')
    reopen()
    server.override['auth/user'] = () => {
      server.override['auth/user'] = () => Promise.reject(new TypeError('offline'))
      return Promise.resolve(json(200, USER))
    }
    await goTo('/machines')

    expect(path()).toBe('/machines')
    await vi.waitFor(() => expect(openStreams()).toHaveLength(1))
    expect(count('workspaces')).toBeGreaterThan(0)
  })

  it('forgets the closing of a person who left while their read failed', async () => {
    close()
    await open('/billing')
    let fail
    server.override['auth/user'] = () => new Promise((_, reject) => { fail = reject })
    const moving = router.push('/settings')
    await vi.waitFor(() => expect(fail).toBeTypeOf('function'))

    const { forgetPersonState } = await import('../src/utils/personState')
    const { closedAccount } = await import('../src/utils/closedAccount')
    forgetPersonState()
    fail(new TypeError('offline'))
    await moving
    await settle()

    expect(closedAccount.value).toBeNull()
  })

  it('offers an agent in the browser nothing when it closes as the tools are registered', async () => {
    let registered
    const unregister = vi.fn()
    connectWebMCP.mockImplementationOnce(() => new Promise((resolve) => { registered = resolve }))
    await open('/machines')
    await vi.waitFor(() => expect(registered).toBeTypeOf('function'))

    close()
    openStreams()[0].onerror(new Event('error'))
    await vi.waitFor(() => expect(path()).toBe('/billing'), { timeout: 20_000 })
    registered({ unregister })
    await settle()

    expect(unregister).toHaveBeenCalled()
  })

  it('offers an agent in the browser nothing after a sign-out that failed', async () => {
    close()
    await open('/billing')
    server.override['POST auth/logout'] = () => Promise.resolve(json(500, {}))
    el.querySelector('button[aria-expanded] span.leading-4').closest('button').click()
    await settle()
    ;[...el.querySelectorAll('button[role="menuitem"]')].find((b) => b.textContent.includes('Log out')).click()
    await settle()

    expect(connectWebMCP).not.toHaveBeenCalled()
  })

  it('leaves the operator\'s pages alone', async () => {
    await open('/admin/login')
    const { noteAccount } = await import('../src/utils/closedAccount')
    noteAccount(CLOSED)
    await settle()
    expect(path()).toBe('/admin/login')
  })
})

describe('closedAccount', () => {
  let lib
  beforeEach(async () => {
    vi.resetModules()
    lib = await import('../src/utils/closedAccount')
  })

  it('tells the app once per closing, and forgets with the person', async () => {
    const target = new EventTarget()
    const heard = vi.fn()
    target.addEventListener(lib.CLOSED_EVENT, heard)
    lib.noteAccount(CLOSED, target)
    lib.noteAccount({ ...CLOSED }, target)
    lib.noteAccount({ ...CLOSED, message: 'Still closed.' }, target)
    expect(heard).toHaveBeenCalledTimes(1)
    expect(lib.closedAccount.value.message).toBe('Still closed.')

    const { forgetPersonState } = await import('../src/utils/personState')
    forgetPersonState()
    expect(lib.closedAccount.value).toBeNull()
  })

  it('knows the pages that stay open', () => {
    for (const open of ['/settings', '/billing', '/billing/invoices']) {
      expect(lib.openWhileClosed(open, ['/billing'])).toBe(true)
    }
    for (const shut of ['/', '/machines', '/billing-old', '/settings/x']) {
      expect(lib.openWhileClosed(shut, ['/billing'])).toBe(false)
    }
  })

  it('is not noted from an answer to the last person\'s call', async () => {
    const { closedAccount, watchForClosed, CLOSED_HEADER } = await import('../src/utils/closedAccount')
    const { forgetPersonState } = await import('../src/utils/personState')
    let answer
    const call = watchForClosed(() => new Promise((resolve) => { answer = resolve }))('/x')

    forgetPersonState()
    answer(new Response(JSON.stringify({ error: { message: 'closed', page: '/billing' } }), { status: 403, headers: { [CLOSED_HEADER]: 'closed' } }))
    await call

    expect(closedAccount.value).toBeNull()
  })

  it('is read from a marked answer, which still answers', async () => {
    const marked = (body) => new Response(body, { status: 403, headers: { 'X-AgentRQ-Account-State': 'closed' } })
    const read = async (res) => {
      const answer = await lib.watchForClosed(async () => res)('/api/v1/x')
      return answer.status
    }

    expect(await read(marked('not json'))).toBe(403)
    expect(await read(marked('{}'))).toBe(403)
    expect(await read(new Response('{}', { status: 403 }))).toBe(403)
    expect(lib.closedAccount.value).toBeNull()

    // A refusal names the first page only, and does not take the others away.
    await read(marked(JSON.stringify({ error: { message: 'Closed.', page: '/billing' } })))
    expect(lib.closedAccount.value).toEqual({ message: 'Closed.', pages: ['/billing'] })
    lib.noteAccount({ message: 'Closed.', pages: ['/billing', '/invoices'] })
    await read(marked(JSON.stringify({ error: { message: 'Closed.', page: '/billing' } })))
    expect(lib.closedAccount.value.pages).toEqual(['/billing', '/invoices'])
  })
})
