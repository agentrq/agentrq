// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A page's read waits out a server that is away, with growing waits, and ends
 * at once on an answer, whatever it says.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h } from 'vue'
import { retryDelay, serverIsAway, useServerWait } from '../src/composables/useServerWait'
import { createCircuitBreaker } from '../src/utils/circuitBreaker'

const refusal = (status) => Object.assign(new Error('Failed'), { status })
const down = () => new TypeError('Failed to fetch')

/** A breaker that says how long to wait, and recovers when told. */
function fakeBreaker(wait = 0) {
  const listeners = new Set()
  return {
    wait,
    retryIn() { return this.wait },
    onRecover(fn) { listeners.add(fn); return () => listeners.delete(fn) },
    recover() { for (const fn of [...listeners]) fn() },
    listeners,
  }
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.spyOn(Math, 'random').mockReturnValue(1)
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('serverIsAway', () => {
  it('is a network failure, an overload or a gateway without its server', () => {
    expect(serverIsAway(down())).toBe(true)
    for (const status of [429, 502, 503, 504, 521]) expect(serverIsAway(refusal(status)), status).toBe(true)
  })

  it('is no answer the server gave, nor a call the page cancelled', () => {
    for (const status of [400, 401, 403, 404, 500]) expect(serverIsAway(refusal(status)), status).toBe(false)
    expect(serverIsAway(new DOMException('aborted', 'AbortError'))).toBe(false)
    expect(serverIsAway(undefined)).toBe(false)
  })
})

describe('retryDelay', () => {
  it('doubles from a second to thirty, spread over its upper half', () => {
    expect([1, 2, 3, 4, 5, 6, 60].map((n) => retryDelay(n))).toEqual([1000, 2000, 4000, 8000, 16000, 30000, 30000])
    expect(retryDelay(3, () => 0)).toBe(2000)
  })
})

describe('useServerWait', () => {
  it('answers at once while the server is there', async () => {
    const { read, waiting } = useServerWait({ breaker: fakeBreaker() })
    await expect(read(() => Promise.resolve('here'))).resolves.toBe('here')
    expect(waiting.value).toBe(false)
  })

  it('tries again with growing waits until the server answers', async () => {
    const { read, waiting } = useServerWait({ breaker: fakeBreaker() })
    const fetch = vi.fn().mockRejectedValueOnce(down()).mockRejectedValueOnce(refusal(502)).mockResolvedValue('back')
    const answer = read(fetch)
    await vi.advanceTimersByTimeAsync(999)
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(waiting.value).toBe(true)
    await vi.advanceTimersByTimeAsync(1)
    expect(fetch).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(1999)
    expect(fetch).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(1)
    await expect(answer).resolves.toBe('back')
    expect(waiting.value).toBe(false)
  })

  it('passes on what the server says after it was away', async () => {
    const { read, waiting } = useServerWait({ breaker: fakeBreaker() })
    const gone = refusal(404)
    const answer = read(vi.fn().mockRejectedValueOnce(down()).mockRejectedValue(gone))
    const caught = expect(answer).rejects.toBe(gone)
    await vi.advanceTimersByTimeAsync(1000)
    await caught
    expect(waiting.value).toBe(false)
  })

  it('never asks while the breaker would refuse, and asks at once when it recovers', async () => {
    const breaker = fakeBreaker(60000)
    const { read } = useServerWait({ breaker })
    const fetch = vi.fn().mockRejectedValueOnce(refusal(503)).mockResolvedValue('back')
    const answer = read(fetch)
    await vi.advanceTimersByTimeAsync(59000)
    expect(fetch).toHaveBeenCalledTimes(1)
    breaker.recover()
    await expect(answer).resolves.toBe('back')
    expect(breaker.listeners.size, 'listeners left behind').toBe(0)
    expect(vi.getTimerCount(), 'timers left behind').toBe(0)
  })

  it('waits until every read has its answer', async () => {
    const { read, waiting } = useServerWait({ breaker: fakeBreaker() })
    const first = read(vi.fn().mockRejectedValueOnce(down()).mockResolvedValue(1))
    const second = read(vi.fn().mockRejectedValueOnce(down()).mockRejectedValueOnce(down()).mockResolvedValue(2))
    await vi.advanceTimersByTimeAsync(1000)
    await first
    expect(waiting.value).toBe(true)
    await vi.advanceTimersByTimeAsync(2000)
    await second
    expect(waiting.value).toBe(false)
  })

  it('drops an abandoned read, waiting or under way, whatever it brings', async () => {
    const { read, abandon, waiting } = useServerWait({ breaker: fakeBreaker() })
    const settled = vi.fn()
    let answer
    let refuse
    const waitingFetch = vi.fn().mockRejectedValue(down())
    read(waitingFetch).then(settled, settled)
    read(() => new Promise((resolve) => { answer = resolve })).then(settled, settled)
    read(() => new Promise((_, reject) => { refuse = reject })).then(settled, settled)
    await vi.advanceTimersByTimeAsync(0)
    expect(waiting.value).toBe(true)

    abandon()
    answer('late')
    refuse(refusal(404))
    await vi.advanceTimersByTimeAsync(60000)
    expect(settled).not.toHaveBeenCalled()
    expect(waitingFetch).toHaveBeenCalledTimes(1)
    expect(waiting.value).toBe(false)

    await expect(read(() => Promise.resolve('new'))).resolves.toBe('new')
    expect(waiting.value).toBe(false)
  })

  it('waits in a hidden tab until somebody looks, whatever wakes it', async () => {
    const seen = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    const breaker = fakeBreaker()
    const { read, waiting } = useServerWait({ breaker })
    const fetch = vi.fn().mockRejectedValueOnce(down()).mockResolvedValue('back')
    const answer = read(fetch)
    await vi.advanceTimersByTimeAsync(0)
    breaker.recover()
    await vi.advanceTimersByTimeAsync(600000)
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(0)
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(waiting.value).toBe(true)
    seen.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    await expect(answer).resolves.toBe('back')
  })

  it('drops a read of a hidden tab with its page', async () => {
    const seen = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    const { read, abandon } = useServerWait({ breaker: fakeBreaker() })
    const fetch = vi.fn().mockRejectedValue(down())
    read(fetch)
    await vi.advanceTimersByTimeAsync(60000)
    abandon()
    seen.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60000)
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('stops with its page, on the app\'s own breaker', async () => {
    const fetch = vi.fn().mockRejectedValue(down())
    const app = createApp({ setup() { useServerWait().read(fetch); return () => h('div') } })
    app.mount(document.createElement('div'))
    await vi.advanceTimersByTimeAsync(1000)
    expect(fetch).toHaveBeenCalledTimes(2)
    app.unmount()
    await vi.advanceTimersByTimeAsync(120000)
    expect(fetch).toHaveBeenCalledTimes(2)
  })

  it('tries a read once when its page is gone already', async () => {
    let wait
    const app = createApp({ setup() { wait = useServerWait({ breaker: fakeBreaker() }); return () => h('div') } })
    app.mount(document.createElement('div'))
    app.unmount()
    const fetch = vi.fn().mockRejectedValue(down())
    await expect(wait.read(fetch)).rejects.toThrow('Failed to fetch')
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('brings back every read of a page as soon as one gets through', async () => {
    let t = 0
    const breaker = createCircuitBreaker({ now: () => t })
    const tick = async (ms) => { t += ms; await vi.advanceTimersByTimeAsync(ms) }
    let up = false
    const server = vi.fn(async () => ({ status: up ? 200 : 502, ok: up, headers: new Headers() }))
    const api = breaker.wrap(server)
    const { read } = useServerWait({ breaker })
    const get = async () => { const res = await api('/x'); if (!res.ok) throw refusal(res.status); return res.status }
    const reads = Promise.all([read(get), read(get), read(get), read(get)])
    for (let i = 0; i < 60; i += 1) await tick(1000)
    up = true
    const before = server.mock.calls.length
    let done = false
    reads.then(() => { done = true })
    for (let i = 0; i < 60 && !done; i += 1) await tick(1000)
    expect(await reads).toEqual([200, 200, 200, 200])
    expect(server.mock.calls.length - before, 'calls to a server that is back').toBe(4)
  })
})
