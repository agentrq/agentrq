// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A page the server no longer answers for its account, among the other tabs.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { IDBFactory } from 'fake-indexeddb'
import { nextTick } from 'vue'

import { CLAIM_MS } from '../src/useEventBus'
import { createAuthedFetch } from '../src/composables/useAuthedFetch'
import { LOCK_WAIT_MS } from '../src/utils/sessionLock'
import { noteSignedIn, watchOtherTabs, forgetPerson, ACCOUNT_KEY } from '../src/composables/useForgetPerson'
import { notePageAccount, pageAccount, refusal } from '../src/utils/pageAccount'
import { forgetPersonState } from '../src/utils/personState'

import { ACCOUNT, FakeEventSource, FakeLocks, flush, tabHarness, ws } from './fakeTabs'

const tabs = tabHarness(vi)

beforeEach(() => {
  localStorage.clear()
  tabs.setup()
})
afterEach(async () => {
  await tabs.teardown()
  forgetPersonState()
})

const settle = async () => {
  await nextTick()
  await flush()
}

// A tab with its own copy of what a page holds.
async function openTab(options) {
  const tab = await tabs.openTab(options)
  tab.account = await import('../src/utils/pageAccount')
  return tab
}

describe('a refused page among the tabs', () => {
  it('gives up the lead and its streams, and takes them again once answered', async () => {
    const a = await openTab()
    const leaderBus = a.bus('w')
    await flush()
    const b = await openTab()
    const followerBus = b.bus('w')
    await flush()

    a.account.refusal.value = 'another_account'
    await settle()

    // The other tab leads now, and is told what the stream says.
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    FakeEventSource.live(ws('w'))[0].open()
    FakeEventSource.live(ws('w'))[0].send({ type: 'x' })
    await settle()
    expect(followerBus.events.value).toEqual([{ type: 'x' }])
    expect(leaderBus.events.value).toEqual([])
    expect(leaderBus.isConnected.value).toBe(false)

    // Nothing opens one again while it is refused.
    a.mod.reopenStreams()
    leaderBus.connect()
    const later = a.bus('later')
    await settle()
    expect(FakeEventSource.live(ws('later'))).toHaveLength(0)
    later.disconnect()

    a.account.refusal.value = ''
    await settle()
    FakeEventSource.live(ws('w'))[0].send({ type: 'y' })
    await settle()
    expect(leaderBus.events.value).toEqual([{ type: 'y' }])
    expect(leaderBus.isConnected.value).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
  })

  it('hears nothing as a follower, and the leader forgets its URLs', async () => {
    const a = await openTab()
    a.bus()
    await flush()
    const b = await openTab()
    const bus = b.bus('w')
    await flush()

    b.account.refusal.value = 'account_not_allowed'
    await settle()

    expect(FakeEventSource.live(ws('w'))).toHaveLength(0)
    expect(FakeEventSource.live(ACCOUNT)).toHaveLength(1)
    expect(bus.isConnected.value).toBe(false)
  })

  it.each([
    ['no Web Locks', { locks: false }],
    ['Web Locks it may not use', { refuse: true }],
  ])('leaves and returns where there are %s', async (_, options) => {
    const a = await openTab(options)
    const bus = a.bus('w')
    await vi.advanceTimersByTimeAsync(CLAIM_MS)
    await settle()
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)

    a.account.refusal.value = 'another_account'
    await settle()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(FakeEventSource.live()).toHaveLength(0)

    a.account.refusal.value = ''
    await settle()
    await vi.advanceTimersByTimeAsync(CLAIM_MS)
    await settle()
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    bus.disconnect()
  })

  it('takes a lead it was refused while still waiting for', async () => {
    const a = await openTab()
    a.bus('w')
    // Before any lock is granted.
    a.account.refusal.value = 'another_account'
    await settle()
    expect(FakeEventSource.live()).toHaveLength(0)

    const b = await openTab()
    b.bus('w')
    await settle()
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
  })

  // An abort comes too late for a lock already on its way.
  it('gives back a lead granted after it left', async () => {
    let grant
    const request = tabs.locks.request.bind(tabs.locks)
    tabs.locks.request = (owner, name, options, cb) => {
      if (name !== 'agentrq-events') return request(owner, name, options, cb)
      grant = cb
      return new Promise(() => {})
    }
    const a = await openTab()
    a.bus('w')
    await flush()

    a.account.refusal.value = 'another_account'
    await settle()

    expect(grant({ name: 'agentrq-events' })).toBeUndefined()
    expect(FakeEventSource.live()).toHaveLength(0)
  })

  it('closes its own streams where tabs cannot share', async () => {
    const mod = (await openTab()).mod
    vi.stubGlobal('BroadcastChannel', undefined)
    const account = await import('../src/utils/pageAccount')
    const bus = mod.useEventBus('w')
    bus.connect()
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)

    account.refusal.value = 'another_account'
    await settle()
    expect(FakeEventSource.live()).toHaveLength(0)

    account.refusal.value = ''
    await settle()
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    bus.disconnect()
  })

  // Another page switched and closed before it wrote the account down.
  it('joins the tabs of the account it is read on, not the one storage named', async () => {
    localStorage.setItem(ACCOUNT_KEY, 'a')
    const page = await openTab()
    const bus = page.bus('w')
    await settle()
    const names = () => [...tabs.channels].filter((c) => !c.closed).map((c) => c.name)
    expect(names()).toEqual(['agentrq-events:a'])

    page.account.notePageAccount({ id: 'p' })
    await settle()

    expect(names()).toEqual(['agentrq-events'])
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    FakeEventSource.live(ws('w'))[0].send({ type: 'x' })
    await settle()
    expect(bus.events.value).toEqual([{ type: 'x' }])
  })

  // The stream's own check of who is signed in, answered after they left.
  it('does not take the last person\'s account for the next', async () => {
    const page = await openTab()
    page.bus('w')
    await settle()
    let answer
    tabs.fetchMock.mockReturnValue(new Promise((resolve) => { answer = resolve }))
    FakeEventSource.live(ws('w'))[0].fail()
    await settle()

    page.state.forgetPersonState()
    answer({ status: 200, ok: true, headers: new Headers(), json: async () => ({ id: 'p', accountId: 'a' }) })
    await settle()

    expect(page.account.pageAccountRead()).toBe(null)
  })
})

describe('the account a tab is told of', () => {
  const env = () => ({ storage: localStorage, session: sessionStorage, factory: new IDBFactory() })
  const tab = () => {
    const win = new EventTarget()
    const stop = watchOtherTabs(vi.fn(), { win, env: env() })
    const wrote = (newValue) => win.dispatchEvent(Object.assign(new Event('storage'), { key: ACCOUNT_KEY, newValue }))
    return { wrote, stop }
  }

  // The fake database waits on real timers.
  beforeEach(() => vi.useRealTimers())
  afterEach(async () => {
    await forgetPerson({ signedOut: true, env: env() })
  })

  it('is answered again once another tab switches back', async () => {
    notePageAccount({ id: 'p' })
    await noteSignedIn({ id: 'p' }, { env: env() })
    const { wrote, stop } = tab()

    wrote('a')
    expect(refusal.value).toBe('another_account')
    wrote(null)
    expect(refusal.value).toBe('')

    // Removed from the account the browser was on, and back on their own.
    wrote('a')
    refusal.value = 'account_not_allowed'
    wrote(null)
    expect(refusal.value).toBe('')
    stop()
  })

  // Refused on the way in, then somebody signs in on the login page it landed on.
  it('starts anew where the tab has shown nobody', async () => {
    refusal.value = 'account_not_allowed'
    notePageAccount({ id: 'q' })

    await noteSignedIn({ id: 'q' }, { env: env() })

    expect([refusal.value, pageAccount()]).toEqual(['', ''])
    expect(localStorage.getItem('agentrq:owner')).toBe('q')
  })

  it.each([
    ['another tab says it switched', (wrote) => { localStorage.setItem(ACCOUNT_KEY, 'b'); wrote('b') }],
    ['another tab wrote it and has not said', () => localStorage.setItem(ACCOUNT_KEY, 'b')],
  ])('is not written over where %s while a page was opened', async (_, meanwhile) => {
    await noteSignedIn({ id: 'p', accountId: 'a' }, { env: env() })
    const { wrote, stop } = tab()
    const read = noteSignedIn({ id: 'p', accountId: 'a' }, { env: env() })
    meanwhile(wrote)
    await read

    expect(localStorage.getItem(ACCOUNT_KEY)).toBe('b')
    stop()
  })
})

describe('renewals and switches of two tabs', () => {
  const ok = (body = {}) => new Response(JSON.stringify(body))
  const expired = () => new Response('', { status: 401 })
  const held = () => {
    let answer
    const promise = new Promise((resolve) => { answer = resolve })
    return { promise, answer }
  }

  it('take turns, so a slow renewal cannot answer after a switch', async () => {
    const locks = new FakeLocks()
    const slow = held()
    const sent = []
    const other = createAuthedFetch({
      locks: locks.facade('other'),
      refreshUrl: '/refresh',
      fetchImpl: vi.fn(async (url) => (url === '/refresh' ? slow.promise : expired())),
    })
    const mine = createAuthedFetch({
      locks: locks.facade('mine'),
      refreshUrl: '/refresh',
      fetchImpl: vi.fn(async () => { sent.push('renew'); return ok() }),
    })

    const renewing = other('/x')
    await flush()
    const switching = mine.switching(async () => { sent.push('switch'); return 'a' })
    await flush()
    expect(sent).toEqual([])

    slow.answer(expired())
    await expect(switching).resolves.toBe('a')
    expect(sent).toEqual(['switch', 'renew'])
    await renewing
  })

  it('go ahead where the other tab\'s never ends', async () => {
    const locks = new FakeLocks()
    locks.request('stuck', 'agentrq:session', () => new Promise(() => {}))
    await flush()
    // The real one aborts after LOCK_WAIT_MS, which fake timers do not reach.
    const waits = []
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      expect(ms).toBe(LOCK_WAIT_MS)
      waits.push(new AbortController())
      return waits.at(-1).signal
    })
    const authed = createAuthedFetch({ locks: locks.facade('mine'), refreshUrl: '/refresh', fetchImpl: vi.fn(async () => ok()) })
    const switching = authed.switching(async () => 'a')
    // The switch, then the renewal after it.
    for (let i = 0; i < 2; i++) {
      await flush()
      waits[i].abort()
    }

    await expect(switching).resolves.toBe('a')
  })

  it('keep a switch\'s own failure', async () => {
    const authed = createAuthedFetch({ locks: new FakeLocks().facade('mine'), refreshUrl: '/refresh', fetchImpl: vi.fn(async () => ok()) })
    const change = vi.fn(async () => { throw new Error('no') })

    await expect(authed.switching(change)).rejects.toThrow('no')
    expect(change).toHaveBeenCalledTimes(1)
  })

  it('are not asked for again by a tab already refused', async () => {
    const refused = () => new Response('', { status: 409, headers: { 'X-AgentRQ-Refusal': 'another_account' } })
    const fetch = vi.fn(async (url) => (url === '/refresh' ? ok({ accountId: 'b' }) : refused()))
    notePageAccount({ id: 'p' })
    const authed = createAuthedFetch({ refreshUrl: '/refresh', fetchImpl: fetch })

    await authed('/x')
    await authed('/x')

    expect(fetch.mock.calls.map(([url]) => url)).toEqual(['/x', '/refresh', '/x'])
  })
})

// Pages take a 409 for a conflict over what they sent.
describe('a call refused for the page\'s account', () => {
  afterEach(() => vi.unstubAllGlobals())

  it.each([
    ['a card\'s answer', (api) => api.sendPermissionVerdict('w', 't', 'r', 'allow')],
    ['a saved note', (api) => api.updatePanoDoc('d', { text: 'x', version: 1 })],
    ['a workspace\'s new id', (api) => api.resetWorkspaceId('w')],
  ])('is no conflict over %s', async (_, call) => {
    const refused = () => new Response('{}', { status: 409, headers: { 'X-AgentRQ-Refusal': 'another_account' } })
    vi.stubGlobal('fetch', vi.fn(async (url) => (String(url).endsWith('/auth/refresh') ? new Response('{}', { status: 503 }) : refused())))
    vi.resetModules()
    const api = await import('../src/api')

    await expect(call(api)).rejects.toMatchObject({ status: 421 })
  })
})

describe('signing out where the databases cannot be listed', () => {
  it('deletes their own, the page\'s account\'s and the stored one by name', async () => {
    const deleted = []
    const factory = {
      deleteDatabase: (name) => {
        deleted.push(name)
        const request = {}
        queueMicrotask(() => request.onsuccess())
        return request
      },
    }
    localStorage.setItem(ACCOUNT_KEY, 'b')
    notePageAccount({ id: 'p', accountId: 'a' })

    await forgetPerson({ signedOut: true, userId: 'p', env: { storage: localStorage, session: sessionStorage, factory } })

    expect(deleted.sort()).toEqual(['agentrq-cache:p', 'agentrq-cache:p+a', 'agentrq-cache:p+b'])
  })
})
