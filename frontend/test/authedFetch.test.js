// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it, vi } from 'vitest'

import { createAuthedFetch } from '../src/composables/useAuthedFetch'
import { lastShown } from '../src/utils/personState'

const REFRESH = '/api/v1/auth/refresh'
const res = (status) => ({ status, ok: status >= 200 && status < 300 })

const build = (fetchImpl) => createAuthedFetch({ fetchImpl, refreshUrl: REFRESH })

describe('createAuthedFetch', () => {
  it('passes a successful response straight through', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(res(200))

    expect(await build(fetchImpl)('/api/v1/workspaces')).toEqual(res(200))
    expect(fetchImpl).toHaveBeenCalledOnce()
  })

  it('does not touch a failure that is not about the session', async () => {
    // A 500 or a 404 has nothing to do with the token.
    for (const status of [400, 403, 404, 500]) {
      const fetchImpl = vi.fn().mockResolvedValue(res(status))

      expect(await build(fetchImpl)('/api/v1/workspaces')).toEqual(res(status))
      expect(fetchImpl).toHaveBeenCalledOnce()
    }
  })

  it('renews an expired session and replays the request', async () => {
    const fetchImpl = vi.fn()
      .mockResolvedValueOnce(res(401))  // the original
      .mockResolvedValueOnce(res(200))  // the refresh
      .mockResolvedValueOnce(res(200))  // the replay

    expect(await build(fetchImpl)('/api/v1/workspaces')).toEqual(res(200))
    expect(fetchImpl).toHaveBeenNthCalledWith(2, REFRESH, { method: 'POST' })
    expect(fetchImpl).toHaveBeenNthCalledWith(3, '/api/v1/workspaces', undefined)
  })

  it('replays with the original method and body', async () => {
    const init = { method: 'POST', body: '{"a":1}', headers: { 'Content-Type': 'application/json' } }
    const fetchImpl = vi.fn()
      .mockResolvedValueOnce(res(401))
      .mockResolvedValueOnce(res(200))
      .mockResolvedValueOnce(res(201))

    await build(fetchImpl)('/api/v1/tasks', init)

    expect(fetchImpl).toHaveBeenNthCalledWith(3, '/api/v1/tasks', init)
  })

  // Signed out in another tab, and somebody else in: the renewed session is
  // theirs, and so would be the message.
  it('replays a write only for the person who made it', async () => {
    const run = async (init, now) => {
      localStorage.setItem('agentrq:owner', 'alice')
      Object.assign(lastShown, { person: 'alice', ownerKept: true })
      const fetchImpl = vi.fn()
        .mockResolvedValueOnce(res(401))
        .mockImplementationOnce(async () => { if (now) localStorage.setItem('agentrq:owner', now); else localStorage.removeItem('agentrq:owner'); return res(200) })
        .mockResolvedValueOnce(res(201))
      const { status } = await build(fetchImpl)('/api/v1/tasks', init)
      localStorage.clear()
      Object.assign(lastShown, { person: null, ownerKept: false })
      return [status, fetchImpl.mock.calls.length]
    }
    expect(await run({ method: 'POST' }, 'alice')).toEqual([201, 3])
    expect(await run({ method: 'POST' }, 'bob')).toEqual([401, 2])
    expect(await run({ method: 'POST' }, null)).toEqual([401, 2])
    expect(await run({ method: 'GET' }, 'bob')).toEqual([201, 3])
    expect(await run(undefined, 'bob')).toEqual([201, 3])
  })

  it('gives up when the session cannot be renewed', async () => {
    const fetchImpl = vi.fn()
      .mockResolvedValueOnce(res(401))
      .mockResolvedValueOnce(res(401))  // refresh itself rejected

    expect(await build(fetchImpl)('/api/v1/workspaces')).toEqual(res(401))
    expect(fetchImpl).toHaveBeenCalledTimes(2)  // no replay
  })

  it('answers unavailable when the refresh cannot be reached', async () => {
    const fetchImpl = vi.fn()
      .mockResolvedValueOnce(res(401))
      .mockRejectedValueOnce(new Error('offline'))

    expect((await build(fetchImpl)('/api/v1/workspaces')).status).toBe(503)
  })

  it('does not retry a second time when the replay also fails', async () => {
    // Otherwise a server that simply says no becomes an infinite loop.
    const fetchImpl = vi.fn()
      .mockResolvedValueOnce(res(401))
      .mockResolvedValueOnce(res(200))
      .mockResolvedValueOnce(res(401))

    expect(await build(fetchImpl)('/api/v1/workspaces')).toEqual(res(401))
    expect(fetchImpl).toHaveBeenCalledTimes(3)
  })

  it('refreshes once for a burst of simultaneous expiries', async () => {
    // The app fires several requests at once, so one expiry means several
    // 401s. Each starting its own refresh would rotate the cookie out from
    // under the others and can sign the user out.
    let refreshes = 0
    const fetchImpl = vi.fn(async (input) => {
      if (input === REFRESH) {
        refreshes += 1
        return res(200)
      }
      return refreshes === 0 ? res(401) : res(200)
    })

    const authed = build(fetchImpl)
    const results = await Promise.all([authed('/a'), authed('/b'), authed('/c')])

    expect(refreshes).toBe(1)
    expect(results.every((r) => r.status === 200)).toBe(true)
  })

  it('refreshes again for a later expiry, rather than only ever once', async () => {
    const fetchImpl = vi.fn()
      .mockResolvedValueOnce(res(401)).mockResolvedValueOnce(res(200)).mockResolvedValueOnce(res(200))
      .mockResolvedValueOnce(res(401)).mockResolvedValueOnce(res(200)).mockResolvedValueOnce(res(200))

    const authed = build(fetchImpl)
    await authed('/a')
    await authed('/b')

    expect(fetchImpl).toHaveBeenCalledTimes(6)
  })

  // A request out while the session was renewed is answered 401 after it.
  // `late` holds that answer back until the refresh has ended.
  function withLateAnswer(refreshAnswer) {
    let renewed = false
    let late
    const fetchImpl = vi.fn((input) => {
      if (input === REFRESH) {
        renewed = true
        return refreshAnswer()
      }
      if (input === '/slow' && !late) return new Promise((done) => { late = () => done(res(401)) })
      return Promise.resolve(renewed ? res(200) : res(401))
    })
    const refreshes = () => fetchImpl.mock.calls.filter(([input]) => input === REFRESH).length
    return { fetchImpl, refreshes, answerLate: () => late() }
  }

  it('gives a 401 that arrives after the refresh its outcome, with no second one', async () => {
    const { fetchImpl, refreshes, answerLate } = withLateAnswer(async () => res(200))
    const authed = build(fetchImpl)

    const slow = authed('/slow')
    await authed('/a')
    answerLate()

    expect((await slow).status).toBe(200)
    expect(refreshes()).toBe(1)
  })

  it.each([
    ['refused', async () => res(401), 401],
    ['unreachable', () => Promise.reject(new TypeError('offline')), 503],
  ])('gives a late 401 the answer of a refresh that was %s', async (_, refresh, status) => {
    const { fetchImpl, refreshes, answerLate } = withLateAnswer(refresh)
    const authed = build(fetchImpl)

    const slow = authed('/slow')
    await authed('/a')
    answerLate()

    expect((await slow).status).toBe(status)
    expect(refreshes()).toBe(1)
  })

  it('never tries to refresh the refresh call itself', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(res(401))

    expect(await build(fetchImpl)(REFRESH, { method: 'POST' })).toEqual(res(401))
    expect(fetchImpl).toHaveBeenCalledOnce()
  })

  // A 401 sends the person to the login page. A server that cannot tell who
  // is signed in right now has not signed them out.
  it('passes on a refresh the server could not answer, to each caller', async () => {
    const fetchImpl = vi.fn(async (input) =>
      input === REFRESH ? new Response('{"error":"try again"}', { status: 503 }) : res(401))

    const authed = build(fetchImpl)
    const results = await Promise.all([authed('/a'), authed('/b')])

    expect(results.map((r) => r.status)).toEqual([503, 503])
    expect(await Promise.all(results.map((r) => r.json()))).toEqual([{ error: 'try again' }, { error: 'try again' }])
    expect(fetchImpl).toHaveBeenCalledTimes(3)
  })

  it('copes with a fetch that resolves to nothing', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(undefined)

    expect(await build(fetchImpl)('/a')).toBeUndefined()
  })
})

describe('a session the server ended', () => {
  const run = async (refresh) => {
    const onSessionEnded = vi.fn()
    const fetchImpl = vi.fn(async (url) => {
      if (url !== REFRESH) return { status: 401 }
      if (refresh instanceof Error) throw refresh
      return refresh
    })
    await createAuthedFetch({ fetchImpl, refreshUrl: REFRESH, onSessionEnded })('/api/v1/tasks')
    return onSessionEnded
  }

  it('is told of when the renewal is refused', async () => {
    expect(await run({ ok: false, status: 401 })).toHaveBeenCalledOnce()
  })

  it.each([
    ['a server error', { ok: false, status: 500 }],
    ['a proxy with no server behind it', { ok: false, status: 502 }],
    ['a throttle', { ok: false, status: 429 }],
    ['a proxy that turns it away', { ok: false, status: 403 }],
    ['a server that has no such address', { ok: false, status: 404 }],
    ['no network', new Error('offline')],
  ])('is not told of on %s, and the caller is not told it is signed out', async (_, refresh) => {
    expect(await run(refresh)).not.toHaveBeenCalled()
    const fetchImpl = vi.fn(async (url) => {
      if (url !== REFRESH) return { status: 401 }
      if (refresh instanceof Error) throw refresh
      return refresh
    })
    const res = await createAuthedFetch({ fetchImpl, refreshUrl: REFRESH })('/api/v1/tasks')
    expect(res.status).toBe(503)
    expect((await res.json()).error.code).toBe(503)
  })
})

// A renewal sent before a switch and answered after it would put the session
// back on the last account.
describe('switching the account', () => {
  const later = () => {
    let done
    const promise = new Promise((resolve) => { done = resolve })
    return { promise, done }
  }

  it('waits for the renewal in flight, and renews after the switch', async () => {
    const order = []
    const first = later()
    let renewals = 0
    const fetchImpl = vi.fn(async (url) => {
      if (url !== REFRESH) return res(renewals ? 200 : 401)
      renewals += 1
      order.push(`renewal ${renewals}`)
      if (renewals === 1) await first.promise
      return res(200)
    })
    const fetch = build(fetchImpl)
    const read = fetch('/api/v1/workspaces')
    await vi.waitFor(() => expect(order).toEqual(['renewal 1']))

    const switched = fetch.switching(async () => { order.push('switch'); return 'a' })
    await new Promise((r) => setTimeout(r, 0))
    expect(order).toEqual(['renewal 1'])
    first.done()

    expect(await switched).toBe('a')
    await read
    expect(order).toEqual(['renewal 1', 'switch', 'renewal 2'])
  })

  it('holds a renewal asked for meanwhile until the switch is made', async () => {
    const order = []
    const change = later()
    let refused = true
    const fetchImpl = vi.fn(async (url) => {
      if (url !== REFRESH) return res(refused ? 401 : 200)
      order.push('renewal')
      refused = false
      return res(200)
    })
    const fetch = build(fetchImpl)
    const switched = fetch.switching(async () => { await change.promise; order.push('switch'); return '' })
    const read = fetch('/api/v1/workspaces')
    await new Promise((r) => setTimeout(r, 0))
    expect(order).toEqual([])
    change.done()

    await switched
    await read
    expect(order).toEqual(['switch', 'renewal'])
  })

  it('says why it failed, and renews all the same', async () => {
    const fetchImpl = vi.fn(async () => res(200))
    await expect(build(fetchImpl).switching(async () => { throw new Error('no') })).rejects.toThrow('no')
    expect(fetchImpl).toHaveBeenCalledWith(REFRESH, { method: 'POST' })
  })
})
