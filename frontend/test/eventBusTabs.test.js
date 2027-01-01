// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Tabs sharing their streams: one leads and holds them for all.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

import { ANSWER_MS, CHECK_MS, CLAIM_MS, STALL_MS } from '../src/useEventBus'

import { ACCOUNT, FakeEventSource, channelClass, connectedEvent, flush, tabHarness, termAt, ws } from './fakeTabs'

const tabs = tabHarness(vi)
const openTab = tabs.openTab
const rawChannel = tabs.rawChannel

beforeEach(tabs.setup)
afterEach(tabs.teardown)

describe('tabs sharing their streams', () => {
  it('holds one connection per URL for three tabs on the same task', async () => {
    for (let i = 0; i < 3; i++) {
      const tab = await openTab()
      tab.bus(undefined, { buffer: false })
      tab.bus('w')
      await flush()
    }

    expect(FakeEventSource.live().map((es) => es.url).sort()).toEqual([ACCOUNT, ws('w')])
  })

  it('passes every open and event to the tabs that subscribe to its URL', async () => {
    const a = await openTab()
    const leaderBus = a.bus('w')
    await flush()
    const b = await openTab()
    const followerBus = b.bus('w')
    const otherBus = b.bus('x')
    await flush()
    const handler = vi.fn()
    b.mod.useEventBus('w').onEvent(handler)

    FakeEventSource.live(ws('w'))[0].open()
    await flush()
    expect(leaderBus.isConnected.value).toBe(true)
    expect(followerBus.isConnected.value).toBe(true)
    expect(otherBus.isConnected.value).toBe(false)

    FakeEventSource.live(ws('w'))[0].send(connectedEvent('w', true))
    await flush()
    expect(leaderBus.events.value).toEqual([connectedEvent('w', true)])
    expect(followerBus.events.value).toEqual([connectedEvent('w', true)])
    expect(otherBus.events.value).toEqual([])
  })

  it('tells a tab that joins later that the stream is already open', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    FakeEventSource.live(ws('w'))[0].open()

    const b = await openTab()
    const bus = b.bus('w')
    expect(bus.isConnected.value).toBe(false)
    await flush()

    expect(bus.isConnected.value).toBe(true)
    expect(FakeEventSource.live()).toHaveLength(1)
  })

  it('lets every tab call the server again when the stream opens, and not when it is only told its state', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    const b = await openTab()
    const { apiBreaker } = await import('../src/utils/circuitBreaker')
    const trip = async () => {
      const call = apiBreaker.wrap(async () => ({ status: 502, headers: new Headers() }))
      for (let i = 0; i < 3; i++) await call('/x')
    }
    b.bus('w')
    await flush()
    await trip()
    FakeEventSource.live(ws('w'))[0].open()
    await flush()
    expect(apiBreaker.retryIn()).toBe(0)

    await trip()
    b.bus('w')
    await flush()
    expect(apiBreaker.retryIn()).toBeGreaterThan(0)
  })

  it('opens a URL only another tab wants, and closes it when that tab leaves it', async () => {
    const a = await openTab()
    a.bus()
    await flush()
    const b = await openTab()
    const bus = b.bus('w')
    await flush()
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)

    bus.disconnect()
    await flush()

    expect(FakeEventSource.live(ws('w'))).toHaveLength(0)
    expect(FakeEventSource.live(ACCOUNT)).toHaveLength(1)
  })

  it('reconnects at once when a tab joins a stream that failed and waits out its backoff', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    const first = FakeEventSource.live(ws('w'))[0]
    first.fail()
    await flush()
    expect(FakeEventSource.live(ws('w'))).toHaveLength(0)

    const b = await openTab()
    b.bus('w')
    await flush()

    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
  })

  it('ignores a request for a URL the tab has left since it asked', async () => {
    const a = await openTab()
    a.bus()
    await flush()
    const b = await openTab()
    const bus = b.bus('w')
    bus.disconnect()
    await flush()

    expect(FakeEventSource.live(ws('w'))).toHaveLength(0)
  })

  describe('handover', () => {
    it('moves the streams to another tab when the leader goes, and every tab re-reads', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      const bBus = b.bus('w')
      await flush()
      const c = await openTab()
      const cBus = c.bus('w')
      await flush()
      FakeEventSource.live(ws('w'))[0].open()
      await flush()
      expect(cBus.isConnected.value).toBe(true)

      const old = FakeEventSource.live(ws('w'))[0]
      a.crash()
      old.close()
      await flush()

      // Closed until the new leader's stream opens: the reconnect each view re-reads on.
      expect(bBus.isConnected.value).toBe(false)
      expect(cBus.isConnected.value).toBe(false)
      const fresh = FakeEventSource.live(ws('w'))
      expect(fresh).toHaveLength(1)
      expect(fresh[0]).not.toBe(old)

      fresh[0].open()
      fresh[0].send(connectedEvent('w', false))
      await flush()
      expect(bBus.isConnected.value).toBe(true)
      expect(cBus.isConnected.value).toBe(true)
      expect(cBus.events.value).toEqual([connectedEvent('w', false)])
    })

    it('forgets the URLs of a tab that has gone', async () => {
      const a = await openTab()
      a.bus()
      await flush()
      const b = await openTab()
      b.bus('w')
      await flush()
      expect(FakeEventSource.live(ws('w'))).toHaveLength(1)

      b.crash()
      await flush()

      expect(FakeEventSource.live(ws('w'))).toHaveLength(0)
    })

    it('ignores a tab that no longer leads', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      const bus = b.bus('w')
      await flush()
      const stale = rawChannel()

      stale.postMessage({ t: 'event', url: ws('w'), payload: connectedEvent('w', true), from: termAt(1, 'gone') })
      await flush()

      expect(bus.events.value).toEqual([])
    })

    it('steps down when another tab says hello while it leads', async () => {
      const a = await openTab()
      const aBus = a.bus('w')
      await flush()
      FakeEventSource.live(ws('w'))[0].open()
      await flush()
      expect(aBus.isConnected.value).toBe(true)
      const other = rawChannel()
      const wants = []
      other.onmessage = (e) => wants.push(e.data)

      other.postMessage({ t: 'hello', from: termAt(Date.now() + 1e6, 'other') })
      await flush()

      expect(FakeEventSource.live()).toHaveLength(0)
      expect(aBus.isConnected.value).toBe(false)
      expect(wants.find((m) => m.t === 'want')).toMatchObject({ urls: [ws('w')] })

      other.postMessage({ t: 'open', url: ws('w'), open: true, from: termAt(Date.now() + 1e6, 'other') })
      await flush()
      expect(aBus.isConnected.value).toBe(true)
    })

    it('heeds the first leader it hears when it opened after the hello', async () => {
      const LEAD = termAt(Date.now(), 'lead')
      const b = await openTab()
      // Another tab holds the lead, so this one only follows.
      tabs.locks.held.set('agentrq-events', { owner: {}, resolve() {}, reject() {} })
      const bus = b.bus('w')
      await flush()
      const leader = rawChannel()

      leader.postMessage({ t: 'open', url: ws('w'), open: true, from: LEAD })
      leader.postMessage({ t: 'event', url: ws('x'), payload: connectedEvent('x', true), from: LEAD })
      leader.postMessage({ t: 'event', url: ws('w'), payload: connectedEvent('w', true), from: LEAD })
      leader.postMessage({ t: 'event', url: ws('w'), payload: connectedEvent('w', false), from: termAt(1, 'stale') })
      await flush()

      expect(bus.isConnected.value).toBe(true)
      expect(bus.events.value).toEqual([connectedEvent('w', true)])
    })

    it('leaves a want and a reopen to the leader', async () => {
      const b = await openTab()
      tabs.locks.held.set('agentrq-events', { owner: {}, resolve() {}, reject() {} })
      b.bus('w')
      await flush()
      const other = rawChannel()

      other.postMessage({ t: 'want', tab: 'z', urls: [ws('z')], from: null })
      other.postMessage({ t: 'reopen', from: null })
      await flush()

      expect(FakeEventSource.instances).toHaveLength(0)
    })

    it('ignores what another tab says it streams while it leads', async () => {
      const a = await openTab()
      const bus = a.bus('w')
      await flush()

      rawChannel().postMessage({ t: 'event', url: ws('w'), payload: connectedEvent('w', true), from: termAt(1, 'x') })
      await flush()

      expect(bus.events.value).toEqual([])
    })
  })

  describe('a leader going', () => {
    it('waits on the next tab to hold the lock after a bye, and takes the lead if it does not answer', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      const bus = b.bus('w')
      const heard = []
      const raw = rawChannel()
      raw.onmessage = (e) => heard.push(e.data)
      await flush()
      FakeEventSource.live(ws('w'))[0].open()
      await flush()
      const aTerm = heard.find((m) => m.from).from

      // a says bye, and the tab the lock goes to next is frozen.
      a.freeze()
      raw.postMessage({ t: 'bye', from: aTerm })
      await flush()
      expect(bus.isConnected.value).toBe(false)
      await vi.advanceTimersByTimeAsync(ANSWER_MS)
      await flush()

      expect(tabs.locks.held.get('agentrq-events').owner).toBe(b.owner)
      expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    })
  })

  describe('a leader gone quiet', () => {
    afterEach(() => {
      Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
    })

    it('is checked on by a tab in front, which takes the lead within CHECK_MS and ANSWER_MS', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      const bBus = b.bus('w')
      await flush()
      const old = FakeEventSource.live(ws('w'))[0]
      old.open()
      await flush()

      // Still answering: nothing changes.
      await vi.advanceTimersByTimeAsync(CHECK_MS + ANSWER_MS)
      await flush()
      expect(old.closed).toBe(false)
      expect(bBus.isConnected.value).toBe(true)

      // Frozen by the browser, as a background tab may be at any moment. The
      // next check comes CHECK_MS after the last, and its ask goes unanswered.
      // (Only to the steal: a fake frozen tab still runs its timers, and
      // would ask in turn.)
      a.freeze()
      await vi.advanceTimersByTimeAsync(CHECK_MS)
      await flush()

      expect(tabs.locks.held.get('agentrq-events').owner).toBe(b.owner)
      expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
      expect(FakeEventSource.live(ws('w'))[0]).not.toBe(old)
    })

    it('is asked as soon as a tab comes to the front', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      b.bus('w')
      await flush()
      FakeEventSource.live(ws('w'))[0].open()
      await flush()

      Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true })
      document.dispatchEvent(new Event('visibilitychange'))
      a.freeze()
      await vi.advanceTimersByTimeAsync(1000)
      Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(ANSWER_MS)
      await flush()

      expect(tabs.locks.held.get('agentrq-events').owner).toBe(b.owner)
    })

    it('asks a leader that stops passing on its pings, and takes the lead when it does not answer', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      const bBus = b.bus('w')
      const bAccount = b.bus()
      await flush()
      const old = FakeEventSource.live(ws('w'))[0]
      old.open()
      old.ping()
      await flush()
      expect(bBus.isConnected.value).toBe(true)

      // Frozen: it holds the lock and passes nothing on, though its stream
      // still pings. b is in the background, so only the pings tell.
      Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true })
      a.freeze()
      for (let i = 0; i < 2; i++) {
        await vi.advanceTimersByTimeAsync(30000)
        old.ping()
      }
      await vi.advanceTimersByTimeAsync(15000 + ANSWER_MS - 1000)
      await flush()
      expect(old.closed).toBe(false)
      await vi.advanceTimersByTimeAsync(2000)
      await flush()

      // b leads; a, its lock taken, has closed its connections.
      expect(old.closed).toBe(true)
      expect(FakeEventSource.live().map((es) => es.url).sort()).toEqual([ACCOUNT, ws('w')])
      expect(tabs.locks.held.get('agentrq-events').owner).toBe(b.owner)
      FakeEventSource.live(ws('w'))[0].open()
      expect(bBus.isConnected.value).toBe(true)
      expect(bAccount.isConnected.value).toBe(false)
    })

    it('keeps a leader that answers, as after a laptop wakes and every timer has run out', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      const bus = b.bus('w')
      await flush()
      const stream = FakeEventSource.live(ws('w'))[0]
      stream.open()
      stream.ping()
      await flush()

      // Asleep: nothing for a long while, then every timer at once.
      await vi.advanceTimersByTimeAsync(10 * 60000)
      await flush()

      expect(tabs.locks.held.get('agentrq-events').owner).toBe(a.owner)
      // a reopened its own stream, and b follows it.
      const fresh = FakeEventSource.live(ws('w'))
      expect(fresh).toHaveLength(1)
      fresh[0].open()
      await flush()
      expect(bus.isConnected.value).toBe(true)
    })

    it('takes the lead when nobody answers its first request', async () => {
      const b = await openTab()
      tabs.locks.held.set('agentrq-events', { owner: {}, resolve() {}, reject() {} })
      b.bus('w')
      await flush()
      await vi.advanceTimersByTimeAsync(ANSWER_MS - 1)
      expect(FakeEventSource.instances).toHaveLength(0)

      await vi.advanceTimersByTimeAsync(1)
      await flush()

      expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    })

    it('stops waiting on the leader once it has stopped for a sign-in', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      b.bus('w')
      await flush()
      const old = FakeEventSource.live(ws('w'))[0]
      old.open()
      old.ping()
      await flush()
      tabs.fetchMock.mockResolvedValue({ status: 401 })
      const href = vi.fn()
      vi.stubGlobal('location', { pathname: '/invite', set href(v) { href(v) } })

      old.fail()
      await flush()
      await vi.advanceTimersByTimeAsync(200000)
      await flush()

      expect(FakeEventSource.instances).toEqual([old])
      expect(tabs.locks.held.get('agentrq-events').owner).toBe(a.owner)
    })

    it('keeps waiting on a leader that passes its pings on', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      b.bus('w')
      await flush()
      const stream = FakeEventSource.live(ws('w'))[0]
      stream.open()

      for (let i = 0; i < 5; i++) {
        stream.ping()
        await flush()
        await vi.advanceTimersByTimeAsync(30000)
      }

      expect(FakeEventSource.instances).toEqual([stream])
    })
  })

  describe('the latest leader', () => {
    it('tells a tab that claimed before it that it leads', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const other = rawChannel()
      const heard = []
      other.onmessage = (e) => heard.push(e.data)

      other.postMessage({ t: 'hello', from: termAt(1, 'older') })
      await flush()

      expect(heard.filter((m) => m.t === 'hello')).toHaveLength(1)
      expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    })

    it('steps down for a later leader it hears without its hello, and re-reads rather than take its event twice', async () => {
      const a = await openTab()
      const bus = a.bus('w')
      await flush()
      const own = FakeEventSource.live(ws('w'))[0]
      own.open()
      own.send(connectedEvent('w', true))
      const later = termAt(Date.now() + 1e6, 'later')

      // The same event, from the later leader's own stream.
      const leader = rawChannel()
      leader.postMessage({ t: 'event', url: ws('w'), payload: connectedEvent('w', true), from: later })
      await flush()

      expect(FakeEventSource.live()).toHaveLength(0)
      expect(bus.events.value).toEqual([connectedEvent('w', true)])
      expect(bus.isConnected.value).toBe(false)

      // Its next events arrive as ever.
      leader.postMessage({ t: 'open', url: ws('w'), open: true, from: later })
      leader.postMessage({ t: 'event', url: ws('w'), payload: connectedEvent('w', false), from: later })
      await flush()
      expect(bus.events.value).toEqual([connectedEvent('w', false)])
    })

    it('stays open when its leader says hello again', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      const bus = b.bus('w')
      await flush()
      FakeEventSource.live(ws('w'))[0].open()
      await flush()
      // An older claim than a's: a says hello again, which b already heeds.
      rawChannel().postMessage({ t: 'hello', from: termAt(1, 'older') })
      await flush()

      expect(bus.isConnected.value).toBe(true)
    })

    it('claims later than any leader it has heard, even with its clock behind', async () => {
      const b = await openTab()
      tabs.locks.held.set('agentrq-events', { owner: {}, resolve() {}, reject() {} })
      b.bus('w')
      await flush()
      const ahead = termAt(Date.now() + 1e6, 'ahead')
      const leader = rawChannel()
      const heard = []
      leader.onmessage = (e) => heard.push(e.data)
      leader.postMessage({ t: 'open', url: ws('w'), open: false, from: ahead })
      await flush()

      // The leader stops answering: b takes the lead.
      leader.postMessage({ t: 'alive', url: ws('w'), from: ahead })
      await flush()
      await vi.advanceTimersByTimeAsync(STALL_MS + ANSWER_MS)
      await flush()

      const hello = heard.find((m) => m.t === 'hello')
      expect(hello.from > ahead).toBe(true)
    })

    it('leaves a steal alone once it has stepped down for a later leader', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      rawChannel().postMessage({ t: 'hello', from: termAt(Date.now() + 1e6, 'later') })
      await flush()
      expect(FakeEventSource.live()).toHaveLength(0)

      // A new tab, answered by nobody, takes the lock a still held: a, which
      // stepped down already, has nothing to undo.
      const c = await openTab()
      c.bus('w')
      await flush()
      await vi.advanceTimersByTimeAsync(ANSWER_MS)
      await flush()

      expect(tabs.locks.held.get('agentrq-events').owner).toBe(c.owner)
      expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
    })

    it('ignores a hello in a tab with no streams, which needs no leader', async () => {
      const a = await openTab()
      a.bus('w')
      await flush()
      const b = await openTab()
      b.bus().disconnect()
      await flush()

      rawChannel().postMessage({ t: 'hello', from: termAt(Date.now() + 1e6, 'later') })
      await flush()
      await vi.advanceTimersByTimeAsync(ANSWER_MS * 2)
      await flush()

      // b, with nothing to stream, takes no lead.
      expect(tabs.locks.held.get('agentrq-events').owner).toBe(a.owner)
    })
  })

  it('forgets nothing of a tab that went while it stepped down', async () => {
    const a = await openTab()
    a.bus()
    await flush()
    const b = await openTab()
    b.bus('w')
    await flush()
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)

    // b goes, and a steps down before its wait on b's lock is answered.
    b.crash()
    rawChannel().postMessage({ t: 'hello', from: termAt(Date.now() + 1e6, 'later') })
    await flush()

    expect(FakeEventSource.live()).toHaveLength(0)
  })

  it('elects over the channel where Web Locks refuse it', async () => {
    const a = await openTab({ refuse: true })
    a.bus('w')
    await flush()
    await vi.advanceTimersByTimeAsync(CLAIM_MS)
    await flush()
    const b = await openTab({ refuse: true })
    b.bus('w')
    await flush()
    await vi.advanceTimersByTimeAsync(CLAIM_MS)
    await flush()

    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
  })

  it('sends every tab to the login page on a 401, unless its page signs in itself', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    const b = await openTab()
    b.bus('w')
    await flush()
    const c = await openTab()
    c.bus('w', { isPublicPage: () => true })
    await flush()
    tabs.fetchMock.mockResolvedValue({ status: 401 })
    const ended = [a, b, c].map((tab) => {
      const fn = vi.fn()
      tab.state.onSessionEnded(fn)
      return fn
    })

    FakeEventSource.live(ws('w'))[0].fail()
    await flush()

    // The leader and one follower; the invitation page stays.
    expect(ended[0]).toHaveBeenCalled()
    expect(ended[1]).toHaveBeenCalled()
    expect(ended[2]).not.toHaveBeenCalled()
  })

  it('does not redirect for a connection closed while it checked the session', async () => {
    const a = await openTab()
    const bus = a.bus('w')
    await flush()
    let answer
    tabs.fetchMock.mockReturnValue(new Promise((resolve) => { answer = resolve }))
    const href = vi.fn()
    vi.stubGlobal('location', { pathname: '/workspaces/w', set href(v) { href(v) } })

    FakeEventSource.live(ws('w'))[0].fail()
    bus.disconnect()
    answer({ status: 401 })
    await flush()

    expect(href).not.toHaveBeenCalled()
  })

  it('asks the leader to reopen every stream after a sign-in in another tab', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    const b = await openTab()
    const bus = b.bus('w')
    await flush()
    const old = FakeEventSource.live(ws('w'))[0]
    old.open()
    await flush()

    b.mod.reopenStreams()
    await flush()

    expect(old.closed).toBe(true)
    const fresh = FakeEventSource.live(ws('w'))
    expect(fresh).toHaveLength(1)
    expect(bus.isConnected.value).toBe(false)
    fresh[0].open()
    await flush()
    expect(bus.isConnected.value).toBe(true)
  })

  // Signing in on a freshly opened login page: the other tabs' streams still
  // carry whoever was signed in before.
  it('asks the leader to reopen from a tab that has not streamed yet', async () => {
    const a = await openTab()
    a.bus('w')
    await flush()
    const old = FakeEventSource.live(ws('w'))[0]
    const b = await openTab()
    Object.defineProperty(navigator, 'locks', { value: tabs.locks.facade(b.owner), configurable: true })
    vi.stubGlobal('BroadcastChannel', channelClass(tabs.channels, b.owner))

    b.mod.reopenStreams()
    await flush()

    expect(old.closed).toBe(true)
    expect(FakeEventSource.live(ws('w'))).toHaveLength(1)
  })

  it('reopens nothing in a tab that never streamed', async () => {
    const a = await openTab()

    a.mod.reopenStreams()
    await flush()

    expect(FakeEventSource.instances).toHaveLength(0)
  })

  it('leads its own streams in a browser without BroadcastChannel', async () => {
    const a = await openTab()
    Object.defineProperty(navigator, 'locks', { value: tabs.locks.facade(a.owner), configurable: true })
    vi.stubGlobal('BroadcastChannel', undefined)
    const first = a.mod.useEventBus('w')
    a.buses.push(first)
    first.connect()
    const b = await openTab()
    vi.stubGlobal('BroadcastChannel', undefined)
    const bus = b.mod.useEventBus('w')
    b.buses.push(bus)
    bus.connect()

    expect(FakeEventSource.live(ws('w'))).toHaveLength(2)
  })

  it('scopes its lock and channel to the base path', async () => {
    window.__AGENTRQ_BASE_PATH__ = '/agentrq/'
    const a = await openTab()
    a.bus('w')
    await flush()

    expect([...tabs.channels][0].name).toBe('agentrq-events/agentrq')
    expect(tabs.locks.held.has('agentrq-events/agentrq')).toBe(true)
  })
})
