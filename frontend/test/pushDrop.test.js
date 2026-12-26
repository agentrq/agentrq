// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, describe, expect, it, vi } from 'vitest'
import { finishPushDrop, PUSH_DROP_LIMIT_MS } from '../src/utils/pushDrop'

function browser(unsubscribe) {
  const marks = new Set(['agentrq-push-drop', 'agentrq-push-lapsed'])
  const held = { sub: { unsubscribe: vi.fn(unsubscribe) } }
  return {
    marks,
    held,
    registration: { pushManager: { getSubscription: async () => held.sub } },
    caches: { has: async (name) => marks.has(name), delete: async (name) => marks.delete(name) },
  }
}

// One at a time, as the browser's own.
function oneByOne() {
  let last = Promise.resolve()
  return { request: vi.fn((_name, run) => { last = last.then(run); return last }) }
}

describe('finishPushDrop', () => {
  afterEach(() => vi.useRealTimers())

  it('drops it and takes the marks off', async () => {
    const b = browser(async () => true)
    await expect(finishPushDrop(b)).resolves.toBe(true)
    expect([...b.marks]).toEqual([])
  })

  it('has nothing to wait for with no worker, or no push', async () => {
    const { caches } = browser()
    await expect(finishPushDrop({ caches })).resolves.toBe(true)
    await expect(finishPushDrop({ caches: browser().caches, registration: {} })).resolves.toBe(true)
    await expect(finishPushDrop({ unmarked: true })).resolves.toBe(true)
  })

  it('takes a no for one that is already dropped, not for one still there', async () => {
    const gone = browser(async () => { gone.held.sub = null; return false })
    await expect(finishPushDrop(gone)).resolves.toBe(true)
    expect([...gone.marks]).toEqual([])

    const kept = browser(async () => false)
    await expect(finishPushDrop(kept)).resolves.toBe(false)
    expect(kept.marks.size).toBe(2)
  })

  it('stops waiting for a push service that never answers', async () => {
    vi.useFakeTimers()
    const b = browser(() => new Promise(() => {}))
    const done = finishPushDrop(b)
    await vi.advanceTimersByTimeAsync(PUSH_DROP_LIMIT_MS)
    await expect(done).resolves.toBe(false)
    expect(b.marks.size).toBe(2)
  })

  it('lets the next one try when a push service never answered the first', async () => {
    vi.useFakeTimers()
    const locks = oneByOne()
    const b = browser(() => new Promise(() => {}))
    const first = finishPushDrop({ ...b, locks })
    const second = finishPushDrop({ ...b, locks })
    await vi.advanceTimersByTimeAsync(PUSH_DROP_LIMIT_MS)
    await expect(first).resolves.toBe(false)
    b.held.sub.unsubscribe.mockResolvedValue(true)
    const third = finishPushDrop({ ...b, locks })
    await vi.advanceTimersByTimeAsync(PUSH_DROP_LIMIT_MS)
    await second
    await expect(third).resolves.toBe(true)
    expect([...b.marks]).toEqual([])
  })

  it('leaves a newer mark alone when the push service answers late', async () => {
    vi.useFakeTimers()
    let answer
    const b = browser(() => new Promise((resolve) => { answer = resolve }))
    const first = finishPushDrop(b)
    await vi.advanceTimersByTimeAsync(PUSH_DROP_LIMIT_MS)
    await expect(first).resolves.toBe(false)
    b.held.sub.unsubscribe.mockResolvedValue(true)
    await expect(finishPushDrop(b)).resolves.toBe(true)
    // The next person's session ended meanwhile.
    b.marks.add('agentrq-push-lapsed')
    answer(true)
    await vi.advanceTimersByTimeAsync(0)
    expect([...b.marks]).toEqual(['agentrq-push-lapsed'])
  })

  it('takes no turn where nothing waits', async () => {
    const locks = oneByOne()
    const b = browser()
    b.marks.clear()
    await expect(finishPushDrop({ ...b, locks })).resolves.toBe(true)
    expect(locks.request).not.toHaveBeenCalled()
  })

  it('leaves the next person\'s own alone when another tab was first', async () => {
    const locks = oneByOne()
    const b = browser(async () => { b.held.sub = null; return true })
    const mine = { unsubscribe: vi.fn() }
    const first = finishPushDrop({ ...b, locks }).then(() => { b.held.sub = mine })
    const second = finishPushDrop({ ...b, locks })
    await expect(Promise.all([first, second])).resolves.toEqual([undefined, true])
    expect(mine.unsubscribe).not.toHaveBeenCalled()
    expect(locks.request).toHaveBeenCalledTimes(2)
  })
})
