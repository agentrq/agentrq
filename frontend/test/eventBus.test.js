// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref } from 'vue'

import { RESUME_RECONNECT_MS, STALL_MS, reopenStreams, useEventBus as realUseEventBus } from '../src/useEventBus'
import { apiBreaker } from '../src/utils/circuitBreaker'
import { forgetPersonState, onSessionEnded } from '../src/utils/personState'
import { notePageAccount, refusal } from '../src/utils/pageAccount'

/**
 * A stand-in for the browser's EventSource that lets a test drive the stream:
 * open it, push a message, fail it.
 */
class FakeEventSource {
  static instances = []

  constructor(url) {
    this.url = url
    this.closed = false
    this.onopen = null
    this.onerror = null
    this.onmessage = null
    this.listeners = {}
    FakeEventSource.instances.push(this)
  }

  addEventListener(type, fn) {
    this.listeners[type] = fn
  }

  ping() {
    this.listeners.ping?.({ data: '{}' })
  }

  close() {
    this.closed = true
  }

  open() {
    this.onopen?.()
  }

  send(payload) {
    this.onmessage?.({ data: JSON.stringify(payload) })
  }

  sendRaw(data) {
    this.onmessage?.({ data })
  }

  fail() {
    this.onerror?.(new Error('stream died'))
  }

  static last() {
    return FakeEventSource.instances[FakeEventSource.instances.length - 1]
  }
}

const connectedEvent = (workspaceId, connected) => ({
  type: 'agent.connected',
  payload: { workspaceId, connected },
})

let fetchMock

// Streams are shared by URL across the page, so a bus a test leaves connected
// would hand its stream to the next test: every bus is disconnected after each.
let buses = []
const useEventBus = (...args) => {
  const bus = realUseEventBus(...args)
  buses.push(bus)
  return bus
}

beforeEach(() => {
  // No spread, but where a test asks for one.
  vi.spyOn(Math, 'random').mockReturnValue(0)
  FakeEventSource.instances = []
  vi.stubGlobal('EventSource', FakeEventSource)
  // One tab alone, as in a browser without BroadcastChannel: tabs sharing
  // their streams are eventBusTabs.test.js.
  vi.stubGlobal('BroadcastChannel', undefined)
  fetchMock = vi.fn().mockResolvedValue({ status: 200 })
  vi.stubGlobal('fetch', fetchMock)
  delete window.__AGENTRQ_BASE_PATH__
  vi.useFakeTimers()
})

afterEach(() => {
  for (const bus of buses) bus.disconnect()
  buses = []
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('useEventBus', () => {
  describe('the URL it opens', () => {
    it('uses the user-wide stream when no workspace is named', () => {
      useEventBus().connect()

      expect(FakeEventSource.last().url).toBe('/api/v1/events/stream')
    })

    it('scopes to one workspace when given an ID', () => {
      useEventBus('0ZzhYQG2qtl').connect()

      expect(FakeEventSource.last().url).toBe('/api/v1/workspaces/0ZzhYQG2qtl/events')
    })

    it('unwraps a ref, so a route param can be passed straight in', () => {
      const id = ref('0iAx25vra8v')
      useEventBus(id).connect()

      expect(FakeEventSource.last().url).toBe('/api/v1/workspaces/0iAx25vra8v/events')
    })

    it('honours the base path the backend injects for a sub-path deployment', () => {
      window.__AGENTRQ_BASE_PATH__ = '/agentrq/'

      useEventBus().connect()

      expect(FakeEventSource.last().url).toBe('/agentrq/api/v1/events/stream')
    })

    it('opens one stream however many times connect is called', () => {
      const bus = useEventBus()

      bus.connect()
      bus.connect()

      expect(FakeEventSource.instances).toHaveLength(1)
    })
  })

  // A browser holds six connections to a host over HTTP/1.1, and a stream
  // keeps one for good: a task page subscribed three times, two of them to
  // its workspace, so two tabs left no connection for any request.
  describe('one stream per URL across the page', () => {
    it('opens one connection for every subscriber to a URL', () => {
      const page = useEventBus('0ZzhYQG2qtl')
      const chat = useEventBus('0ZzhYQG2qtl')
      page.connect()
      chat.connect()

      expect(FakeEventSource.instances).toHaveLength(1)
    })

    it('opens its own connection for another URL', () => {
      useEventBus().connect()
      useEventBus('0ZzhYQG2qtl').connect()

      expect(FakeEventSource.instances.map((s) => s.url)).toEqual([
        '/api/v1/events/stream', '/api/v1/workspaces/0ZzhYQG2qtl/events',
      ])
    })

    it('gives every subscriber the event, each into its own buffer', () => {
      const page = useEventBus('w')
      const shell = useEventBus('w', { buffer: false })
      const seen = vi.fn()
      shell.onEvent(seen)
      page.connect()
      shell.connect()

      FakeEventSource.last().send(connectedEvent('w', true))

      expect(page.events.value).toEqual([connectedEvent('w', true)])
      expect(shell.events.value).toEqual([])
      expect(seen).toHaveBeenCalledWith(connectedEvent('w', true))
    })

    it('reports a stream already open as connected to a subscriber joining it', () => {
      const first = useEventBus('w')
      first.connect()
      FakeEventSource.last().open()
      first.events.value.push(connectedEvent('w', true))

      const second = useEventBus('w')
      second.connect()

      expect(second.isConnected.value).toBe(true)
      expect(first.events.value).toHaveLength(1)
    })

    it('keeps the stream for the others when one subscriber leaves', () => {
      const first = useEventBus('w')
      const second = useEventBus('w')
      first.connect()
      second.connect()
      FakeEventSource.last().open()

      first.disconnect()
      FakeEventSource.last().send(connectedEvent('w', true))

      expect(FakeEventSource.last().closed).toBe(false)
      expect(first.isConnected.value).toBe(false)
      expect(first.events.value).toEqual([])
      expect(second.isConnected.value).toBe(true)
      expect(second.events.value).toEqual([connectedEvent('w', true)])
    })

    it('closes the stream with its last subscriber, and opens a new one for the next', () => {
      const first = useEventBus('w')
      const second = useEventBus('w')
      first.connect()
      second.connect()

      first.disconnect()
      second.disconnect()
      expect(FakeEventSource.instances[0].closed).toBe(true)

      useEventBus('w').connect()
      expect(FakeEventSource.instances).toHaveLength(2)
    })

    it('keeps its buffer when a subscriber connects again', () => {
      const bus = useEventBus('w')
      bus.connect()
      FakeEventSource.last().send(connectedEvent('w', true))

      bus.connect()

      expect(bus.events.value).toHaveLength(1)
    })

    it('starts every subscriber clean, and reports each connected, on a reconnect', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const first = useEventBus('w')
      const second = useEventBus('w')
      first.connect()
      second.connect()
      FakeEventSource.last().send(connectedEvent('w', true))

      FakeEventSource.last().fail()
      expect(second.isConnected.value).toBe(false)
      await vi.advanceTimersByTimeAsync(1000)
      FakeEventSource.last().open()

      expect(FakeEventSource.instances).toHaveLength(2)
      expect(first.events.value).toEqual([])
      expect(second.events.value).toEqual([])
      expect(first.isConnected.value).toBe(true)
      expect(second.isConnected.value).toBe(true)
    })

    it('stays on a public page when any subscriber is on one', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      // Still refused after a renewal: a refused renewal ends the session by itself.
      fetchMock.mockImplementation(async (url) => (url.endsWith('/auth/refresh') ? { ok: true, status: 200 } : { status: 401 }))
      const ended = vi.fn()
      onSessionEnded(ended)

      useEventBus().connect()
      useEventBus(undefined, { isPublicPage: () => true }).connect()
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(0)

      expect(ended).not.toHaveBeenCalled()
    })

    // A board reused from one workspace for the next kept the first one's
    // stream, and its connection, for as long as the page stayed open.
    it('moves to the new workspace\'s stream when its workspace changes', async () => {
      const id = ref('a')
      const bus = useEventBus(id)
      bus.connect()

      id.value = 'b'
      await nextTick()

      const [old, fresh] = FakeEventSource.instances
      expect(old.closed).toBe(true)
      expect(fresh.url).toBe('/api/v1/workspaces/b/events')
      expect(fresh.closed).toBe(false)
    })

    it('opens the new stream once when the page reconnects itself as well', async () => {
      const id = ref('a')
      const bus = useEventBus(id)
      bus.connect()

      id.value = 'b'
      bus.disconnect()
      bus.connect()
      await nextTick()

      expect(FakeEventSource.instances.map((s) => s.url)).toEqual([
        '/api/v1/workspaces/a/events', '/api/v1/workspaces/b/events',
      ])
    })

    it('opens nothing when its workspace changes while it is disconnected', async () => {
      const id = ref('a')
      useEventBus(id)

      id.value = 'b'
      await nextTick()

      expect(FakeEventSource.instances).toHaveLength(0)
    })
  })

  // A stream carries the session it was opened with: after a sign-out, or a
  // sign-in with no reload, the next person's views must not join it.
  describe('reopenStreams', () => {
    it('opens every stream the page holds anew', () => {
      const shell = useEventBus()
      const page = useEventBus('w')
      shell.connect()
      page.connect()
      FakeEventSource.instances.forEach((s) => s.open())

      reopenStreams()

      expect(FakeEventSource.instances.slice(0, 2).every((s) => s.closed)).toBe(true)
      expect(FakeEventSource.instances.slice(2).map((s) => s.url)).toEqual([
        '/api/v1/events/stream', '/api/v1/workspaces/w/events',
      ])
      expect(shell.isConnected.value).toBe(false)
      expect(page.isConnected.value).toBe(false)
    })

    // On the login page a signed-out stream stops retrying; the sign-in that
    // leaves it starts it again.
    it('starts a stream that stopped when its session was gone', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      fetchMock.mockResolvedValue({ status: 401 })
      vi.stubGlobal('location', { pathname: '/login', set href(v) {} })
      useEventBus().connect()
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(60000)
      expect(FakeEventSource.instances).toHaveLength(1)

      reopenStreams()

      expect(FakeEventSource.instances).toHaveLength(2)
      expect(FakeEventSource.last().closed).toBe(false)
    })
  })

  describe('onEvent', () => {
    // The reason this exists. A Vue watcher on the buffer is scheduled, so two
    // events arriving in one flush collapse into a single callback and a
    // handler reading the last element loses the earlier one — which for
    // `agent.connected` means an indicator that never moves.
    it('delivers every event, not just the last of a burst', () => {
      const bus = useEventBus()
      const seen = []
      bus.onEvent((e) => seen.push(e))
      bus.connect()

      FakeEventSource.last().send(connectedEvent('a', true))
      FakeEventSource.last().send(connectedEvent('b', true))

      expect(seen.map(e => e.payload.workspaceId)).toEqual(['a', 'b'])
    })

    it('delivers to every handler', () => {
      const bus = useEventBus()
      const first = vi.fn()
      const second = vi.fn()
      bus.onEvent(first)
      bus.onEvent(second)
      bus.connect()

      FakeEventSource.last().send(connectedEvent('a', true))

      expect(first).toHaveBeenCalledOnce()
      expect(second).toHaveBeenCalledOnce()
    })

    it('stops delivering once unsubscribed', () => {
      const bus = useEventBus()
      const handler = vi.fn()
      const off = bus.onEvent(handler)
      bus.connect()

      off()
      FakeEventSource.last().send(connectedEvent('a', true))

      expect(handler).not.toHaveBeenCalled()
    })

    it('keeps the other handlers running when one throws', () => {
      const err = vi.spyOn(console, 'error').mockImplementation(() => {})
      const bus = useEventBus()
      const survivor = vi.fn()
      bus.onEvent(() => { throw new Error('handler blew up') })
      bus.onEvent(survivor)
      bus.connect()

      FakeEventSource.last().send(connectedEvent('a', true))

      expect(survivor).toHaveBeenCalledOnce()
      expect(err).toHaveBeenCalled()
    })

    it('drops a malformed frame without reaching the handlers', () => {
      const err = vi.spyOn(console, 'error').mockImplementation(() => {})
      const bus = useEventBus()
      const handler = vi.fn()
      bus.onEvent(handler)
      bus.connect()

      FakeEventSource.last().sendRaw('not json')

      expect(handler).not.toHaveBeenCalled()
      expect(bus.events.value).toEqual([])
      expect(err).toHaveBeenCalled()
    })
  })

  describe('the buffer', () => {
    it('collects events for views that render the whole list', () => {
      const bus = useEventBus()
      bus.connect()

      FakeEventSource.last().send(connectedEvent('a', true))

      expect(bus.events.value).toEqual([connectedEvent('a', true)])
    })

    // The shell holds its stream open for the life of the app. An array nobody
    // reads would grow for every event that had ever arrived.
    it('stays empty when the subscriber asked not to buffer', () => {
      const bus = useEventBus(undefined, { buffer: false })
      const handler = vi.fn()
      bus.onEvent(handler)
      bus.connect()

      FakeEventSource.last().send(connectedEvent('a', true))

      expect(bus.events.value).toEqual([])
      expect(handler).toHaveBeenCalledOnce()
    })

    // A draft frame comes several times a second while an agent writes:
    // buffered, it would grow the list every task view deep-watches.
    it('leaves out the agent\'s draft frames, which go to onEvent only', () => {
      const bus = useEventBus()
      const handler = vi.fn()
      bus.onEvent(handler)
      bus.connect()

      FakeEventSource.last().send({ type: 'agent.draft', payload: { taskId: 't1', text: 'Hi', full: true } })

      expect(bus.events.value).toEqual([])
      expect(handler).toHaveBeenCalledOnce()
    })

    // A call's activity streams a few times a second; only its handler reads it.
    it('leaves a tool call\'s activity to the handlers', () => {
      const bus = useEventBus()
      const handler = vi.fn()
      bus.onEvent(handler)
      bus.connect()

      const activity = { type: 'toolCall.activity', payload: { toolCallId: 'c1', output: 'ok' } }
      FakeEventSource.last().send(activity)

      expect(bus.events.value).toEqual([])
      expect(handler).toHaveBeenCalledWith(activity)
    })

    it('starts clean on a reconnect, so nothing is replayed as new', () => {
      const bus = useEventBus()
      bus.connect()
      FakeEventSource.last().send(connectedEvent('a', true))

      bus.disconnect()
      bus.connect()

      expect(bus.events.value).toEqual([])
    })
  })

  describe('connection state', () => {
    it('reports connected once the stream opens', () => {
      const bus = useEventBus()
      bus.connect()
      expect(bus.isConnected.value).toBe(false)

      FakeEventSource.last().open()

      expect(bus.isConnected.value).toBe(true)
    })

    it('lets every call through again once the stream opens: each page re-reads on it', async () => {
      const call = apiBreaker.wrap(async () => ({ status: 502, headers: new Headers() }))
      for (let i = 0; i < 3; i++) await call('/x')
      expect(apiBreaker.retryIn()).toBeGreaterThan(0)

      useEventBus().connect()
      FakeEventSource.last().open()

      expect(apiBreaker.retryIn()).toBe(0)
    })

    it('takes a page joining an open stream for no answer from the server', async () => {
      const first = useEventBus()
      first.connect()
      FakeEventSource.last().open()
      const call = apiBreaker.wrap(async () => ({ status: 502, headers: new Headers() }))
      for (let i = 0; i < 3; i++) await call('/x')

      useEventBus().connect()

      expect(apiBreaker.retryIn()).toBeGreaterThan(0)
      apiBreaker.answered()
    })

    it('reports disconnected on failure', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const bus = useEventBus()
      bus.connect()
      FakeEventSource.last().open()

      FakeEventSource.last().fail()

      expect(bus.isConnected.value).toBe(false)
    })

    it('reports disconnected when closed deliberately', () => {
      const bus = useEventBus()
      bus.connect()
      FakeEventSource.last().open()

      bus.disconnect()

      expect(bus.isConnected.value).toBe(false)
      expect(FakeEventSource.instances[0].closed).toBe(true)
    })

    it('does nothing when disconnecting a stream that was never opened', () => {
      const bus = useEventBus()

      bus.disconnect()

      expect(FakeEventSource.instances).toHaveLength(0)
    })
  })

  describe('inside a component', () => {
    /** Mount a component that runs `setup`, and return a function to unmount it. */
    const mount = (setup) => {
      const app = createApp(defineComponent({ setup, render: () => h('div') }))
      app.mount(document.createElement('div'))
      return () => app.unmount()
    }

    it('closes the stream when the component goes away', () => {
      let bus
      const unmount = mount(() => {
        bus = useEventBus()
        bus.connect()
      })

      unmount()

      expect(FakeEventSource.instances[0].closed).toBe(true)
      expect(bus.isConnected.value).toBe(false)
    })

    it('drops a handler registered in a component that has unmounted', () => {
      const handler = vi.fn()
      let bus
      const unmount = mount(() => {
        bus = useEventBus()
        bus.onEvent(handler)
        bus.connect()
      })
      const source = FakeEventSource.instances[0]

      unmount()
      source.send(connectedEvent('a', true))

      expect(handler).not.toHaveBeenCalled()
    })
  })

  describe('reconnection', () => {
    it('spreads the retries of pages that lost the server together', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(Math, 'random').mockReturnValue(1)
      useEventBus().connect()
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(1999)
      expect(FakeEventSource.instances).toHaveLength(1)
      await vi.advanceTimersByTimeAsync(1)
      expect(FakeEventSource.instances).toHaveLength(2)
    })

    it('retries after a second, then backs off', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const bus = useEventBus()
      bus.connect()

      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(0)
      expect(FakeEventSource.instances).toHaveLength(1)

      await vi.advanceTimersByTimeAsync(1000)
      expect(FakeEventSource.instances).toHaveLength(2)

      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(1000)
      expect(FakeEventSource.instances).toHaveLength(2)

      await vi.advanceTimersByTimeAsync(1000)
      expect(FakeEventSource.instances).toHaveLength(3)
    })

    it('caps the backoff at thirty seconds', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const bus = useEventBus()
      bus.connect()

      // 1s, 2s, 4s, 8s, 16s, 30s, 30s...
      for (const delay of [1000, 2000, 4000, 8000, 16000, 30000]) {
        FakeEventSource.last().fail()
        await vi.advanceTimersByTimeAsync(0)
        const before = FakeEventSource.instances.length
        await vi.advanceTimersByTimeAsync(delay)
        expect(FakeEventSource.instances.length).toBe(before + 1)
      }

      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(0)
      const before = FakeEventSource.instances.length
      await vi.advanceTimersByTimeAsync(30000)
      expect(FakeEventSource.instances.length).toBe(before + 1)
    })

    it('waits out the API breaker instead of reconnecting into a busy server', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(apiBreaker, 'retryIn').mockReturnValue(20000)
      const bus = useEventBus()
      bus.connect()

      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(19999)
      expect(FakeEventSource.instances).toHaveLength(1)
      // Nor does it ask the server who is signed in while it is backing off.
      expect(fetchMock).not.toHaveBeenCalled()

      await vi.advanceTimersByTimeAsync(1)
      expect(FakeEventSource.instances).toHaveLength(2)
    })

    it('cancels a back-off reconnect on disconnect', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(apiBreaker, 'retryIn').mockReturnValue(20000)
      const bus = useEventBus()
      bus.connect()

      FakeEventSource.last().fail()
      bus.disconnect()
      await vi.advanceTimersByTimeAsync(60000)
      expect(FakeEventSource.instances).toHaveLength(1)
    })

    it('cancels an ordinary reconnect on disconnect', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const bus = useEventBus()
      bus.connect()

      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(0)
      bus.disconnect()
      await vi.advanceTimersByTimeAsync(60000)
      expect(FakeEventSource.instances).toHaveLength(1)
    })

    it('schedules nothing when it is disconnected during the auth check', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      let answer
      fetchMock.mockReturnValue(new Promise((resolve) => { answer = resolve }))
      const bus = useEventBus()
      bus.connect()

      FakeEventSource.last().fail()
      bus.disconnect()
      answer({ status: 200 })
      await vi.advanceTimersByTimeAsync(60000)
      expect(FakeEventSource.instances).toHaveLength(1)
    })

    it('opens nothing for a component left while it loaded', () => {
      let bus
      const app = createApp(defineComponent({ setup() { bus = useEventBus(); return () => h('div') } }))
      app.mount(document.createElement('div'))
      app.unmount()
      bus.connect()
      expect(FakeEventSource.instances).toHaveLength(0)
    })

    // The workspace page unmounts while the API is backing off: the old
    // workspace's stream must not come back after it is gone.
    it('does not reopen the stream after its component unmounts', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(apiBreaker, 'retryIn').mockReturnValue(20000)
      const app = createApp(defineComponent({
        setup() { useEventBus('0ZzhYQG2qtl').connect() },
        render: () => h('div'),
      }))
      app.mount(document.createElement('div'))

      FakeEventSource.last().fail()
      app.unmount()
      await vi.advanceTimersByTimeAsync(60000)
      expect(FakeEventSource.instances).toHaveLength(1)
    })

    it('connects at once when asked during a wait, and only once', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(apiBreaker, 'retryIn').mockReturnValue(20000)
      const bus = useEventBus()
      bus.connect()

      FakeEventSource.last().fail()
      bus.connect()
      expect(FakeEventSource.instances).toHaveLength(2)
      await vi.advanceTimersByTimeAsync(60000)
      expect(FakeEventSource.instances).toHaveLength(2)
    })

    it('resets the backoff once a stream opens again', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const bus = useEventBus()
      bus.connect()

      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(1000)
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(2000)
      FakeEventSource.last().open()

      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(0)
      const before = FakeEventSource.instances.length
      await vi.advanceTimersByTimeAsync(1000)
      expect(FakeEventSource.instances.length).toBe(before + 1)
    })

    it('stops retrying and goes to the login page when the session is gone', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
      fetchMock.mockResolvedValue({ status: 401 })
      const ended = vi.fn()
      onSessionEnded(ended)

      const bus = useEventBus()
      bus.connect()
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(60000)

      expect(ended).toHaveBeenCalled()
      expect(FakeEventSource.instances).toHaveLength(1)
      expect(warn).toHaveBeenCalled()
    })

    // The access token lasts a day, the refresh cookie a month: a stream that
    // drops after a day must renew the session, not send it to login.
    it('renews an expired access token instead of going to the login page', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      fetchMock
        .mockResolvedValueOnce({ status: 401 })
        .mockResolvedValueOnce({ ok: true, status: 200 })
        .mockResolvedValueOnce({ status: 200 })
      const ended = vi.fn()
      onSessionEnded(ended)

      useEventBus('0n1RenewTest').connect()
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(1000)

      expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
        '/api/v1/auth/user', '/api/v1/auth/refresh', '/api/v1/auth/user',
      ])
      expect(ended).not.toHaveBeenCalled()
      expect(FakeEventSource.last().url).toBe('/api/v1/workspaces/0n1RenewTest/events')
    })

    it('keeps reconnecting when the renewal only fails, as while the server restarts', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      fetchMock.mockImplementation(async (url) => ({ status: url.endsWith('/auth/refresh') ? 502 : 401 }))
      const ended = vi.fn()
      onSessionEnded(ended)

      useEventBus().connect()
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(1000)

      expect(ended).not.toHaveBeenCalled()
      expect(FakeEventSource.instances).toHaveLength(2)
    })

    it('stays on a public page, which offers its own sign-in', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      // Still refused after a renewal: a refused renewal ends the session by itself.
      fetchMock.mockImplementation(async (url) => (url.endsWith('/auth/refresh') ? { ok: true, status: 200 } : { status: 401 }))
      const ended = vi.fn()
      onSessionEnded(ended)

      useEventBus(undefined, { isPublicPage: () => true }).connect()
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(60000)

      expect(ended).not.toHaveBeenCalled()
      expect(FakeEventSource.instances).toHaveLength(1)
    })

    it('keeps retrying when the auth check itself cannot be reached', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      fetchMock.mockRejectedValue(new Error('offline'))

      useEventBus().connect()
      FakeEventSource.last().fail()
      await vi.advanceTimersByTimeAsync(1000)

      expect(FakeEventSource.instances).toHaveLength(2)
    })

    // Every stream errors at once when the backend restarts. One auth check
    // between them, not one per stream.
    it('shares a single auth check across simultaneous failures', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      let resolveAuth
      fetchMock.mockReturnValue(new Promise((r) => { resolveAuth = r }))

      const first = useEventBus()
      const second = useEventBus('0ZzhYQG2qtl')
      first.connect()
      second.connect()
      FakeEventSource.instances[0].fail()
      FakeEventSource.instances[1].fail()
      await vi.advanceTimersByTimeAsync(0)

      expect(fetchMock).toHaveBeenCalledOnce()

      resolveAuth({ status: 200 })
      await vi.advanceTimersByTimeAsync(1000)
    })
  })

  // iOS suspends a backgrounded Home Screen app, and its stream often dies with
  // no error: back from the background, the stream is reopened, which is the
  // reconnect the views re-read on. Earlier tests leave their buses connected,
  // so each test here names a workspace of its own and counts only its streams.
  describe('coming back from the background', () => {
    let visibility
    beforeEach(() => {
      visibility = 'visible'
      vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility)
    })

    const streams = (id) => FakeEventSource.instances.filter((s) => s.url.endsWith(`/${id}/events`))
    const away = (ms) => {
      visibility = 'hidden'
      document.dispatchEvent(new Event('visibilitychange'))
      vi.advanceTimersByTime(ms)
      visibility = 'visible'
      document.dispatchEvent(new Event('visibilitychange'))
    }

    it('reopens the stream after a while away', () => {
      const bus = useEventBus('resume-long')
      bus.connect()
      streams('resume-long')[0].open()

      away(RESUME_RECONNECT_MS)

      const [old, fresh] = streams('resume-long')
      expect(old.closed).toBe(true)
      expect(fresh).toBeDefined()
      expect(bus.isConnected.value).toBe(false)
      fresh.open()
      expect(bus.isConnected.value).toBe(true)
    })

    it('keeps the stream through a short absence', () => {
      const bus = useEventBus('resume-short')
      bus.connect()

      away(RESUME_RECONNECT_MS - 1)

      expect(streams('resume-short')).toHaveLength(1)
      expect(streams('resume-short')[0].closed).toBe(false)
    })

    // A failed stream waits out its backoff, up to 30 s; coming back is when
    // the person wants it now.
    it('reconnects at once when the stream had failed and was waiting', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      vi.spyOn(apiBreaker, 'retryIn').mockReturnValue(30000)
      const bus = useEventBus('resume-failed')
      bus.connect()
      streams('resume-failed')[0].fail()
      await vi.advanceTimersByTimeAsync(0)

      away(RESUME_RECONNECT_MS)

      expect(streams('resume-failed')).toHaveLength(2)
    })

    it('does nothing once disconnected', () => {
      const bus = useEventBus('resume-off')
      bus.connect()
      bus.disconnect()

      away(RESUME_RECONNECT_MS)

      expect(streams('resume-off')).toHaveLength(1)
    })

    it('does nothing when it was never hidden', () => {
      const bus = useEventBus('resume-never')
      bus.connect()

      document.dispatchEvent(new Event('visibilitychange'))

      expect(streams('resume-never')).toHaveLength(1)
    })
  })

  // A stream can die with no error — after a laptop's sleep, say — and the
  // page would then miss every agent arriving until it was reloaded.
  describe('a stream gone silent', () => {
    const streams = (id) => FakeEventSource.instances.filter((s) => s.url.endsWith(`/${id}/events`))

    it('is reopened once its server has pinged and then fallen quiet', () => {
      const bus = useEventBus('stall')
      bus.connect()
      const [first] = streams('stall')
      first.open()
      first.ping()

      vi.advanceTimersByTime(STALL_MS - 1)
      expect(streams('stall')).toHaveLength(1)

      vi.advanceTimersByTime(1)
      const [old, fresh] = streams('stall')
      expect(old.closed).toBe(true)
      expect(fresh).toBeDefined()
      expect(bus.isConnected.value).toBe(false)
    })

    it('is kept while events keep coming', () => {
      const bus = useEventBus('stall-busy')
      bus.connect()
      const [first] = streams('stall-busy')
      first.ping()

      vi.advanceTimersByTime(STALL_MS - 1)
      first.send(connectedEvent('w', true))
      vi.advanceTimersByTime(STALL_MS - 1)
      first.ping()
      vi.advanceTimersByTime(STALL_MS - 1)

      expect(streams('stall-busy')).toHaveLength(1)
    })

    it('is left alone when its server never pings, as an older one does not', () => {
      const bus = useEventBus('stall-old')
      bus.connect()
      streams('stall-old')[0].send(connectedEvent('w', true))

      vi.advanceTimersByTime(STALL_MS * 3)

      expect(streams('stall-old')).toHaveLength(1)
    })

    it('reopens a replacement that never opens', () => {
      const bus = useEventBus('stall-again')
      bus.connect()
      streams('stall-again')[0].ping()

      vi.advanceTimersByTime(STALL_MS * 2)

      expect(streams('stall-again')).toHaveLength(3)
    })

    it('leaves a failed stream to its own retry', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const bus = useEventBus('stall-failed')
      bus.connect()
      const [first] = streams('stall-failed')
      first.ping()
      first.fail()
      await vi.advanceTimersByTimeAsync(1000)
      expect(streams('stall-failed')).toHaveLength(2)

      streams('stall-failed')[1].open()
      streams('stall-failed')[1].ping()
      await vi.advanceTimersByTimeAsync(STALL_MS - 1000)

      expect(streams('stall-failed')).toHaveLength(2)
    })

    // A page that moves to another task closes its stream and opens a fresh
    // one: that one must be held to the ping from its start too.
    it('holds a reopened page\'s fresh stream to the ping its server was heard to send', () => {
      const bus = useEventBus('stall-reconnect')
      bus.connect()
      streams('stall-reconnect')[0].ping()
      bus.disconnect()

      bus.connect()
      vi.advanceTimersByTime(STALL_MS)

      expect(streams('stall-reconnect')).toHaveLength(3)
    })

    it('stops watching once disconnected', () => {
      const bus = useEventBus('stall-off')
      bus.connect()
      streams('stall-off')[0].ping()
      bus.disconnect()

      vi.advanceTimersByTime(STALL_MS * 2)

      expect(streams('stall-off')).toHaveLength(1)
    })
  })

  describe('coming back online', () => {
    const streams = (id) => FakeEventSource.instances.filter((s) => s.url.endsWith(`/${id}/events`))

    it('reopens the stream, which may have died with the network', () => {
      const bus = useEventBus('online')
      bus.connect()
      streams('online')[0].open()

      window.dispatchEvent(new Event('online'))

      const [old, fresh] = streams('online')
      expect(old.closed).toBe(true)
      expect(fresh).toBeDefined()
    })

    it('does nothing once disconnected', () => {
      const bus = useEventBus('online-off')
      bus.connect()
      bus.disconnect()

      window.dispatchEvent(new Event('online'))

      expect(streams('online-off')).toHaveLength(1)
    })
  })
})

describe('a stream of a page on another account', () => {
  afterEach(() => forgetPersonState())

  const user = (accountId) => new Response(JSON.stringify({ id: 'p', accountId }), { status: 200 })

  it('names the account it was loaded for', () => {
    notePageAccount({ accountId: 'a' })
    useEventBus().connect()
    expect(FakeEventSource.last().url).toBe('/api/v1/events/stream?pageAccount=a')
  })

  // Refused for its account it would be refused for ever.
  it('stops asking once the session is on another, and says so', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    notePageAccount({ accountId: 'a' })
    fetchMock.mockImplementation(async () => user('b'))
    useEventBus().connect()
    FakeEventSource.last().fail()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(refusal.value).toBe('another_account')
    expect(FakeEventSource.instances).toHaveLength(1)
  })

  it('goes on reconnecting while the session is on the page\'s', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    notePageAccount({ accountId: 'a' })
    fetchMock.mockImplementation(async () => user('a'))
    useEventBus().connect()
    FakeEventSource.last().fail()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(refusal.value).toBe('')
    expect(FakeEventSource.instances.length).toBeGreaterThan(1)
  })

  it('goes on where the answer cannot be read', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    notePageAccount({ accountId: 'a' })
    fetchMock.mockImplementation(async () => new Response('not json', { status: 200 }))
    useEventBus().connect()
    FakeEventSource.last().fail()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(FakeEventSource.instances.length).toBeGreaterThan(1)
  })

  it('shares its streams with the tabs of its account alone', async () => {
    const names = []
    vi.stubGlobal('BroadcastChannel', class { constructor(name) { names.push(name) } postMessage() {} close() {} })
    localStorage.setItem('agentrq:ownerAccount', 'a')
    vi.resetModules()
    const fresh = await import('../src/useEventBus')
    const bus = fresh.useEventBus()
    bus.connect()
    expect(names).toEqual(['agentrq-events:a'])
    bus.disconnect()
    localStorage.removeItem('agentrq:ownerAccount')
  })
})
