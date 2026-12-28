// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Several tabs in one page: each tab is a fresh instance of useEventBus, over
// a fake lock manager and channel standing in for the browser's, which jsdom
// lacks.

export class FakeEventSource {
  static instances = []

  constructor(url) {
    this.url = url
    this.closed = false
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

  fail() {
    this.onerror?.(new Error('stream died'))
  }

  static live(url) {
    return FakeEventSource.instances.filter((es) => !es.closed && (!url || es.url === url))
  }
}

/** Exclusive Web Locks, with steal and abort, and a tab's locks freed when it goes. */
export class FakeLocks {
  held = new Map()
  queues = new Map()

  queue(name) {
    if (!this.queues.has(name)) this.queues.set(name, [])
    return this.queues.get(name)
  }

  // `refuse`: a page that has Web Locks but may not use them.
  facade(owner, refuse = false) {
    return {
      request: (name, options, cb) => (refuse
        ? Promise.reject(new DOMException('refused', 'SecurityError'))
        : this.request(owner, name, options, cb)),
    }
  }

  request(owner, name, options, cb) {
    if (typeof options === 'function') {
      cb = options
      options = {}
    }
    return new Promise((resolve, reject) => {
      const req = { owner, cb, resolve, reject }
      const queue = this.queue(name)
      if (options.steal) {
        const holder = this.held.get(name)
        if (holder) {
          this.held.delete(name)
          holder.reject(new DOMException('stolen', 'AbortError'))
        }
        queue.unshift(req)
      } else {
        options.signal?.addEventListener('abort', () => {
          const i = queue.indexOf(req)
          if (i < 0) return
          queue.splice(i, 1)
          reject(new DOMException('aborted', 'AbortError'))
        })
        queue.push(req)
      }
      queueMicrotask(() => this.pump(name))
    })
  }

  pump(name) {
    if (this.held.has(name)) return
    const req = this.queue(name).shift()
    if (!req) return
    this.held.set(name, req)
    // Granted in a task of its own: an abort after the grant changes nothing.
    const free = () => {
      if (this.held.get(name) !== req) return
      this.held.delete(name)
      this.pump(name)
    }
    queueMicrotask(() => new Promise((resolve) => resolve(req.cb({ name }))).then((value) => {
      free()
      req.resolve(value)
    }, (err) => {
      free()
      req.reject(err)
    }))
  }

  close(owner) {
    for (const [name, queue] of this.queues) {
      this.queues.set(name, queue.filter((req) => req.owner !== owner))
    }
    for (const [name, req] of [...this.held]) {
      if (req.owner !== owner) continue
      this.held.delete(name)
      queueMicrotask(() => this.pump(name))
    }
  }
}

/** One BroadcastChannel bus: a message reaches every other channel of its name. */
export function channelClass(channels, owner) {
  return class {
    constructor(name) {
      this.name = name
      this.owner = owner
      this.onmessage = null
      this.closed = false
      channels.add(this)
    }

    postMessage(data) {
      if (this.closed) return
      const copy = structuredClone(data)
      for (const other of channels) {
        if (other === this || other.closed || other.name !== this.name) continue
        queueMicrotask(() => {
          if (!other.closed) other.onmessage?.({ data: structuredClone(copy) })
        })
      }
    }

    close() {
      this.closed = true
    }
  }
}

export const flush = async () => {
  for (let i = 0; i < 40; i++) await Promise.resolve()
}

export const ACCOUNT = '/api/v1/events/stream'
export const ws = (id) => `/api/v1/workspaces/${id}/events`
// A leader's term, as the module writes one: its time, then its tab.
export const termAt = (ms, tab) => `${String(ms).padStart(16, '0')}.${tab}`

export const connectedEvent = (workspaceId, connected) => ({ type: 'agent.connected', payload: { workspaceId, connected } })

/**
 * The tabs of one test: call `setup` in beforeEach and `teardown` in afterEach.
 * `openTab` gives a tab its own module instance, locks and channel.
 */
export function tabHarness(vi) {
  const h = { locks: null, channels: null, tabs: [], fetchMock: null }

  // Fake timers throughout: a timer a tab of an earlier test left behind is
  // dropped with them, and never opens a stream in a later one.
  h.setup = () => {
    vi.useFakeTimers()
    FakeEventSource.instances = []
    vi.stubGlobal('EventSource', FakeEventSource)
    h.fetchMock = vi.fn().mockResolvedValue({ status: 200 })
    vi.stubGlobal('fetch', h.fetchMock)
    delete window.__AGENTRQ_BASE_PATH__
    h.locks = new FakeLocks()
    h.channels = new Set()
    h.tabs = []
  }

  // Every tab leaves its streams, and the leader hears it before the
  // channels close, so no connection outlives the test.
  h.teardown = async () => {
    for (const tab of h.tabs) for (const bus of tab.buses) bus.disconnect()
    await flush()
    for (const channel of h.channels) channel.close()
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    delete navigator.locks
  }

  // `locks: false` is a page that is no secure context: no Web Locks.
  // `refuse`: Web Locks that refuse every request.
  h.openTab = async ({ locks = true, refuse = false } = {}) => {
    const owner = {}
    vi.resetModules()
    const mod = await import('../src/useEventBus')
    const state = await import('../src/utils/personState')
    const closed = await import('../src/utils/closedAccount')
    const buses = []
    const tab = {
      owner,
      mod,
      state,
      closed,
      buses,
      // Its first connect decides the tab's locks and channel: install its own.
      bus(workspaceId, options) {
        Object.defineProperty(navigator, 'locks', { value: locks ? h.locks.facade(owner, refuse) : undefined, configurable: true })
        vi.stubGlobal('BroadcastChannel', channelClass(h.channels, owner))
        const bus = mod.useEventBus(workspaceId, options)
        buses.push(bus)
        bus.connect()
        return bus
      },
      // Gone without a word, as a closed or crashed tab: its locks are freed,
      // and its channel and streams die with it. (Its module lives on here:
      // with no streams it asks for nothing, and says nothing.)
      crash() {
        h.locks.close(owner)
        for (const channel of h.channels) if (channel.owner === owner) channel.close()
        for (const bus of buses) bus.disconnect()
      },
      // Frozen: it holds its locks, and says and hears nothing.
      freeze() {
        for (const channel of h.channels) if (channel.owner === owner) channel.closed = true
      },
    }
    h.tabs.push(tab)
    return tab
  }

  // A raw channel, to speak as a tab the module would not send as.
  h.rawChannel = () => {
    const Channel = channelClass(h.channels, {})
    return new Channel('agentrq-events')
  }

  return h
}
