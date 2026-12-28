// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A page loaded on an account its person may no longer work on: the whole app's
// guard and calls, against a stand-in server.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

import { createAuthGuard } from '../src/app'
import { forgetUser } from '../src/api'
import { useToasts } from '../src/composables/useToasts'
import { LOST_ACCOUNT_KEY, LOST_ACCOUNT_NOTICE, sayLostAccount } from '../src/composables/useLostAccount'
import { ACCOUNT_KEY, OWNER_KEY, SIGNED_IN_KEY, noteSignedIn, PERSON_SESSION_KEYS } from '../src/composables/useForgetPerson'
import { notePageAccount, refusal, startPageAccount } from '../src/utils/pageAccount'
import { noteNoAccount } from '../src/utils/noAccount'

const answer = (status, body = {}, reason = '') => new Response(JSON.stringify(body), {
  status,
  headers: reason ? { 'X-AgentRQ-Refusal': reason } : {},
})
const refused = () => answer(403, { error: 'account_not_allowed' }, 'account_not_allowed')

/** `routes` maps a path's end to what it answers. */
function serve(routes) {
  const calls = []
  vi.stubGlobal('fetch', vi.fn(async (input, init) => {
    calls.push(`${init?.method ?? 'GET'} ${String(input).replace(/^.*\/api\/v1/, '')}`)
    const route = Object.entries(routes).find(([path]) => String(input).endsWith(path))
    return route ? route[1](init) : answer(404)
  }))
  return calls
}

/** Opens `path` as a page just loaded does. */
async function open(path = '/settings') {
  const view = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/settings', component: view },
      { path: '/no-account', component: view },
      { path: '/login', component: view, meta: { public: true } },
    ],
  })
  router.beforeEach(createAuthGuard())
  await router.push(path).catch(() => {})
  return router.currentRoute.value
}

/** Another load of the app: nothing held in memory, storage as it was left. */
function reload() {
  forgetUser()
  startPageAccount(null)
  noteNoAccount(null)
  useToasts().toasts.value = []
}

const said = () => useToasts().toasts.value.map((t) => t.message)

let assign

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  reload()
  localStorage.setItem(OWNER_KEY, 'p1')
  localStorage.setItem(SIGNED_IN_KEY, 'p1')
  localStorage.setItem(ACCOUNT_KEY, 'acme')
  assign = vi.fn()
  vi.stubGlobal('location', { assign })
})

afterEach(() => vi.unstubAllGlobals())

describe('a reload on an account the person may no longer work on', () => {
  it('goes to their own, and says so there once', async () => {
    const calls = serve({ '/auth/user': refused, '/auth/refresh/account': () => answer(200, { status: 'ok' }) })

    const at = await open()

    expect(at.path, 'not the sign-in page').not.toBe('/login')
    expect(calls).toContain('POST /auth/refresh/account')
    expect(assign).toHaveBeenCalledWith('/')
    expect(localStorage.getItem(ACCOUNT_KEY), 'nothing kept of that account').toBeNull()
    expect(said(), 'not on the page being left').toEqual([])

    reload()
    serve({ '/auth/user': () => answer(200, { id: 'p1' }) })
    await open()

    expect(said()).toEqual([LOST_ACCOUNT_NOTICE])
    expect(useToasts().toasts.value[0].persistent, 'until they dismiss it').toBe(true)

    reload()
    await open()

    expect(said(), 'once').toEqual([])
  })

  it('does so when the session had to be renewed first', async () => {
    serve({ '/auth/user': () => answer(401), '/auth/refresh': refused, '/auth/refresh/account': () => answer(200, {}) })

    await open()

    expect(assign).toHaveBeenCalledWith('/')
    expect(sessionStorage.getItem(LOST_ACCOUNT_KEY)).not.toBeNull()
  })

  it('says it on the page for somebody with no account of their own', async () => {
    serve({ '/auth/user': refused, '/auth/refresh/account': () => answer(200, {}) })
    await open()
    reload()
    serve({ '/auth/user': () => answer(200, { id: 'p1', noAccount: { pages: ['/no-account'] } }) })

    const at = await open()

    expect(at.path).toBe('/no-account')
    expect(said()).toEqual([LOST_ACCOUNT_NOTICE])
  })

  it('keeps the sign-in page when they cannot be moved, and tries again', async () => {
    const calls = serve({ '/auth/user': refused, '/auth/refresh/account': () => answer(503) })

    expect((await open()).path).toBe('/login')
    expect(assign).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(LOST_ACCOUNT_KEY)).toBeNull()

    reload()
    await open()
    expect(calls.filter((c) => c === 'POST /auth/refresh/account')).toHaveLength(2)
  })

  it('does not load over and over where the move did not take', async () => {
    const calls = serve({ '/auth/user': refused, '/auth/refresh/account': () => answer(200, {}) })
    await open()
    reload()

    expect((await open()).path).toBe('/login')
    expect(assign).toHaveBeenCalledTimes(1)
    expect(calls.filter((c) => c === 'POST /auth/refresh/account')).toHaveLength(1)
  })
})

describe('anybody else', () => {
  const ordinary = async () => {
    expect((await open()).path).toBe('/login')
    expect(assign).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(LOST_ACCOUNT_KEY)).toBeNull()
    expect(said()).toEqual([])
  }

  it('whose session ended sees today\'s sign-in page', async () => {
    serve({ '/auth/user': () => answer(401), '/auth/refresh': () => answer(401) })
    await ordinary()
  })

  it('refused for another reason does too', async () => {
    serve({ '/auth/user': () => answer(403, { error: 'forbidden' }) })
    await ordinary()
  })

  it('on a page that showed the account is left to read it there', async () => {
    notePageAccount({ accountId: 'acme' })
    refusal.value = 'account_not_allowed'
    serve({ '/auth/user': refused })

    await open()

    expect(assign).not.toHaveBeenCalled()
    expect(said()).toEqual([])
  })

  it('who signs in after is told nothing of it', async () => {
    expect(PERSON_SESSION_KEYS).toContain(LOST_ACCOUNT_KEY)
    sessionStorage.setItem(LOST_ACCOUNT_KEY, '1')

    await noteSignedIn({ id: 'p2' }, { env: { storage: localStorage, session: sessionStorage } })

    expect(sessionStorage.getItem(LOST_ACCOUNT_KEY)).toBeNull()
  })

  it('with a browser that refuses storage is told nothing', () => {
    sayLostAccount({ session: { getItem() { throw new Error('SecurityError') } } })

    expect(said()).toEqual([])
  })
})
