// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Tabs sharing their streams on a page that is no secure context, as a
// plain-HTTP server at a LAN address: there are no Web Locks, and the tabs
// elect their leader over the channel alone.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

import { ANSWER_MS, CLAIM_MS, STALL_MS, TAB_EXPIRY_MS } from '../src/useEventBus'

import { ACCOUNT, FakeEventSource, connectedEvent, flush, tabHarness, ws } from './fakeTabs'

const tabs = tabHarness(vi)
const openTab = () => tabs.openTab({ locks: false })

beforeEach(tabs.setup)
afterEach(tabs.teardown)

async function claimed() {
  await vi.advanceTimersByTimeAsync(CLAIM_MS)
  await flush()
}

describe('tabs without Web Locks', () => {
  it('claims the lead when no leader answers within CLAIM_MS', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    await vi.advanceTimersByTimeAsync(CLAIM_MS - 1)
    expect(FakeEventSource.instances).toHaveLength(0)

    await vi.advanceTimersByTimeAsync(1)

    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
  })

  it('holds one connection per URL for three tabs on the same task', async () => {
    const buses = []
    for (let i = 0; i < 3; i++) {
      const tab = await openTab()
      tab.bus(undefined, { buffer: false })
      buses.push(tab.bus('w'))
      await claimed()
    }

    expect(FakeEventSource.live().map((es) => es.url).sort()).toEqual([ACCOUNT, ws('w')])
    const stream = FakeEventSource.live(ws('w'))[0]
    stream.open()
    stream.send(connectedEvent('w', true))
    await flush()
    for (const bus of buses) expect(bus.events.value).toEqual([connectedEvent('w', true)])
  })

  it('keeps one leader when two tabs claim at once', async () => {
    const a = await openTab()
    const aBus = a.bus('w')
    const b = await openTab()
    const bBus = b.bus('w')
    await flush()

    await claimed()

    const live = FakeEventSource.live(ws('w'))
    expect(live).toHaveLength(1)
    live[0].open()
    live[0].send(connectedEvent('w', true))
    await flush()
    expect(aBus.events.value).toEqual([connectedEvent('w', true)])
    expect(bBus.events.value).toEqual([connectedEvent('w', true)])
  })

  it('takes the lead at once from a frozen leader that does not answer, which steps down when it wakes', async () => {
    const a = await openTab()
    a.bus('w')
    await claimed()
    const b = await openTab()
    const bus = b.bus('w')
    await flush()
    const old = FakeEventSource.live(ws('w'))[0]
    old.open()
    old.ping()
    await flush()

    // Frozen: it passes nothing on, though its stream still pings.
    a.freeze()
    for (let i = 0; i < 2; i++) {
      await vi.advanceTimersByTimeAsync(30000)
      old.ping()
    }
    await vi.advanceTimersByTimeAsync(STALL_MS - 60000 + ANSWER_MS)
    await flush()

    const fresh = FakeEventSource.live(ws('w')).filter((es) => es !== old)
    expect(fresh).toHaveLength(1)
    fresh[0].open()
    await flush()
    expect(bus.isConnected.value).toBe(true)

    // a wakes and hears the later leader.
    for (const channel of tabs.channels) if (channel.owner === a.owner) channel.closed = false
    fresh[0].ping()
    await flush()
    expect(old.closed).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toEqual(fresh)
  })

  it('forgets the URLs of a tab that went without a word, and keeps those of one that tells it again', async () => {
    const a = await openTab()
    a.bus()
    await claimed()
    const b = await openTab()
    b.bus('x')
    const c = await openTab()
    c.bus('y')
    await flush()
    const account = FakeEventSource.live(ACCOUNT)[0]
    account.open()
    account.ping()
    await flush()

    // b crashes: no pagehide. c is in the background, where it checks on
    // nothing, and tells the leader again only on the pings it hears.
    b.crash()
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true })
    try {
      for (let t = 0; t <= TAB_EXPIRY_MS; t += 30000) {
        await vi.advanceTimersByTimeAsync(30000)
        account.ping()
        for (const es of FakeEventSource.live()) if (es !== account) es.ping()
        await flush()
      }
    } finally {
      Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
    }

    expect(FakeEventSource.live(ws('x'))).toHaveLength(0)
    expect(FakeEventSource.live(ws('y'))).toHaveLength(1)
  })
})
