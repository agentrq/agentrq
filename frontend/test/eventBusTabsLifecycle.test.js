// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Tabs sharing their streams as the page comes and goes, in a file of its
// own: every tab a test leaves behind still hears the page's events.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

import { ANSWER_MS, CLAIM_MS, RESUME_PING_MS } from '../src/useEventBus'

import { FakeEventSource, connectedEvent, flush, tabHarness, ws } from './fakeTabs'

const tabs = tabHarness(vi)
const openTab = tabs.openTab

beforeEach(tabs.setup)
afterEach(tabs.teardown)

function setVisibility(state) {
  Object.defineProperty(document, 'visibilityState', { value: state, configurable: true })
  document.dispatchEvent(new Event('visibilitychange'))
}

afterEach(() => {
  Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
})

async function away(ms) {
  setVisibility('hidden')
  await vi.advanceTimersByTimeAsync(ms)
  setVisibility('visible')
}

// A leader holding `w`, which a follower shares.
async function leaderAndFollower() {
  const a = await openTab()
  a.bus('w')
  await flush()
  const b = await openTab()
  const bus = b.bus('w')
  await flush()
  const stream = FakeEventSource.live(ws('w'))[0]
  stream.open()
  await flush()
  return { a, b, bus, stream }
}

describe('a follower coming back', () => {
  it('opens its streams again on the leader answer, when it heard nothing while away', async () => {
    const { a, bus, stream } = await leaderAndFollower()
    expect(bus.isConnected.value).toBe(true)

    await away(6000)

    // Closed until the leader answers, so its views re-read.
    expect(bus.isConnected.value).toBe(false)
    await flush()
    expect(bus.isConnected.value).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toEqual([stream])
    expect(tabs.locks.held.get('agentrq-events').owner).toBe(a.owner)
  })

  it('takes the lead when the leader, frozen, does not answer', async () => {
    const { a, b, stream } = await leaderAndFollower()
    a.freeze()

    await away(6000)
    await flush()
    await vi.advanceTimersByTimeAsync(ANSWER_MS)
    await flush()

    expect(stream.closed).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    expect(tabs.locks.held.get('agentrq-events').owner).toBe(b.owner)
  })

  it('stays open when it heard the leader while away', async () => {
    const { bus, stream } = await leaderAndFollower()

    setVisibility('hidden')
    await vi.advanceTimersByTimeAsync(3000)
    stream.send(connectedEvent('w', true))
    await flush()
    await vi.advanceTimersByTimeAsync(3000)
    setVisibility('visible')

    expect(bus.isConnected.value).toBe(true)
    expect(bus.events.value).toEqual([connectedEvent('w', true)])
  })

  it('stays as it is after a moment away', async () => {
    const { a, bus, stream } = await leaderAndFollower()

    setVisibility('visible')
    await away(1000)

    expect(bus.isConnected.value).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toEqual([stream])
    expect(tabs.locks.held.get('agentrq-events').owner).toBe(a.owner)
  })

  it('leaves the lead where it is when it has nothing to stream', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    const c = await openTab()
    c.bus().disconnect()
    await flush()

    await away(6000)
    await flush()
    await vi.advanceTimersByTimeAsync(ANSWER_MS)
    await flush()

    expect(tabs.locks.held.get('agentrq-events').owner).toBe(a.owner)
  })
})

describe('the leader coming back', () => {
  it('reopens a stream no other tab shares, as an iOS Home Screen app must', async () => {
    const a = await openTab()
    const bus = a.bus('w')
    await flush()
    const old = FakeEventSource.live(ws('w'))[0]

    await away(6000)

    expect(old.closed).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    expect(bus.isConnected.value).toBe(false)
  })

  it('holds a stream other tabs share to the next ping, rather than reopen it for them all', async () => {
    const { stream } = await leaderAndFollower()
    stream.ping()
    await flush()

    await away(6000)
    expect(stream.closed).toBe(false)
    await vi.advanceTimersByTimeAsync(RESUME_PING_MS - 1)
    expect(stream.closed).toBe(false)
    await vi.advanceTimersByTimeAsync(1)

    expect(stream.closed).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
  })

  it('keeps a shared stream that pings after it comes back', async () => {
    const { stream } = await leaderAndFollower()
    stream.ping()
    await flush()

    await away(6000)
    await vi.advanceTimersByTimeAsync(20000)
    stream.ping()
    await vi.advanceTimersByTimeAsync(RESUME_PING_MS)

    expect(stream.closed).toBe(false)
  })

  it('leaves a shared stream of a server that never pings as it is', async () => {
    const { stream } = await leaderAndFollower()

    await away(6000)
    await vi.advanceTimersByTimeAsync(10 * RESUME_PING_MS)

    expect(stream.closed).toBe(false)
  })
})

describe('a tab closing', () => {
  it('gives its URLs up as it goes', async () => {
    const a = await openTab()
    a.bus()
    await flush()
    const b = await openTab()
    b.bus('x')
    await flush()
    expect(FakeEventSource.live(ws('x'))).toHaveLength(1)

    window.dispatchEvent(new Event('pagehide'))
    await flush()

    // Web Locks hand the lead on: the leader's bye changes nothing.
    expect(FakeEventSource.live(ws('x'))).toHaveLength(0)
    expect(tabs.locks.held.get('agentrq-events').owner).toBe(a.owner)
  })

  it('hands the lead on as the leader goes, where there are no Web Locks', async () => {
    const a = await openTab({ locks: false })
    a.bus('w')
    await vi.advanceTimersByTimeAsync(CLAIM_MS)
    await flush()
    const b = await openTab({ locks: false })
    const bus = b.bus('w')
    await flush()
    const old = FakeEventSource.live(ws('w'))[0]
    // Halfway through CLAIM_MS: a moment of its own (each tab's id is drawn
    // from Math.random too, so only now).
    vi.spyOn(Math, 'random').mockReturnValue(0.5)

    // a goes: only its bye is heard. (The page is shared, so b hears the
    // pagehide too, and says it is going: a, gone, never hears that.)
    window.dispatchEvent(new Event('pagehide'))
    a.crash()
    old.close()
    await flush()
    await vi.advanceTimersByTimeAsync(CLAIM_MS / 2 - 1)
    expect(FakeEventSource.live(ws('w'))).toHaveLength(0)
    await vi.advanceTimersByTimeAsync(1)
    await flush()

    const fresh = FakeEventSource.live(ws('w'))
    expect(fresh).toHaveLength(1)
    fresh[0].open()
    expect(bus.isConnected.value).toBe(true)
  })
})
