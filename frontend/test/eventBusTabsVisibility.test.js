// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A tab coming back to the screen, in a file of its own: every tab a test
// leaves behind still hears the page's visibility.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

import { FakeEventSource, flush, tabHarness, ws } from './fakeTabs'

const tabs = tabHarness(vi)
const openTab = tabs.openTab

beforeEach(tabs.setup)
afterEach(tabs.teardown)

describe('a tab coming back', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  function setVisibility(state) {
    Object.defineProperty(document, 'visibilityState', { value: state, configurable: true })
    document.dispatchEvent(new Event('visibilitychange'))
  }

  afterEach(() => {
    Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
  })

  it('takes the lead after a while away, as its own stream would have been reopened', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    const b = await openTab()
    b.bus('w')
    await flush()
    const old = FakeEventSource.live(ws('w'))[0]
    // a stops hearing anything: only b's return may act.
    a.buses[0].disconnect()
    await flush()
    expect(FakeEventSource.live(ws('w'))).toEqual([old])

    setVisibility('hidden')
    await vi.advanceTimersByTimeAsync(6000)
    setVisibility('visible')
    await flush()

    expect(old.closed).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
  })

  it('stays a follower after a moment away', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    const b = await openTab()
    b.bus('w')
    await flush()
    const stream = FakeEventSource.live(ws('w'))[0]

    setVisibility('visible')
    setVisibility('hidden')
    await vi.advanceTimersByTimeAsync(1000)
    setVisibility('visible')
    await flush()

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

    setVisibility('hidden')
    await vi.advanceTimersByTimeAsync(6000)
    setVisibility('visible')
    await flush()

    expect(tabs.locks.held.get('agentrq-events').owner).toBe(a.owner)
  })
})
