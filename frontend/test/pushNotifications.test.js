// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../src/api', () => ({ API_BASE_URL: '/api/v1', apiFetch: (...args) => fetch(...args) }))

import { usePushNotifications } from '../src/composables/usePushNotifications'

// ready never settles, as on a page with no service worker: nothing below may wait on it.
function worker(registration) {
  Object.defineProperty(navigator, 'serviceWorker', {
    value: { ready: new Promise(() => {}), getRegistration: vi.fn().mockResolvedValue(registration) },
    configurable: true,
  })
}

let fetchSpy

beforeEach(() => {
  vi.useFakeTimers()
  window.PushManager = function PushManager() {}
  fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue({ ok: true, json: () => Promise.resolve({ subscribed: true }) })
})

afterEach(() => {
  vi.useRealTimers()
  fetchSpy.mockRestore()
  delete window.PushManager
  delete navigator.serviceWorker
})

describe('usePushNotifications on sign-out', () => {
  it('returns at once when no service worker is registered', async () => {
    worker(undefined)
    await usePushNotifications().unsubscribe()
    expect(fetchSpy).not.toHaveBeenCalled()
  })

  it('deletes the subscription on the server without waiting for the push service', async () => {
    const sub = { endpoint: 'https://push.example/1', unsubscribe: vi.fn(() => new Promise(() => {})) }
    worker({ pushManager: { getSubscription: () => Promise.resolve(sub) } })
    const push = usePushNotifications()
    push.isSubscribed.value = true

    await push.unsubscribe()

    expect(fetchSpy).toHaveBeenCalledWith('/api/v1/push/subscribe', expect.objectContaining({
      method: 'DELETE',
      body: JSON.stringify({ endpoint: sub.endpoint }),
    }))
    expect(sub.unsubscribe).toHaveBeenCalled()
    expect(push.isSubscribed.value).toBe(false)
  })

  it('ignores a push service that refuses the unsubscribe', async () => {
    const sub = { endpoint: 'e', unsubscribe: vi.fn().mockRejectedValue(new Error('gone')) }
    worker({ pushManager: { getSubscription: () => Promise.resolve(sub) } })
    await expect(usePushNotifications().unsubscribe()).resolves.toBeUndefined()
  })

  it('does nothing in a browser without push', async () => {
    worker(undefined)
    delete window.PushManager
    await usePushNotifications().unsubscribe()
    expect(navigator.serviceWorker.getRegistration).not.toHaveBeenCalled()
  })

  it('returns no subscription when the registration lookup fails', async () => {
    Object.defineProperty(navigator, 'serviceWorker', {
      value: { getRegistration: vi.fn().mockRejectedValue(new Error('denied')) },
      configurable: true,
    })
    await expect(usePushNotifications().checkWorkspaceSubscription('ws1')).resolves.toBe(false)
  })

  it('reads a workspace subscription through the registration', async () => {
    worker({ pushManager: { getSubscription: () => Promise.resolve({ endpoint: 'e' }) } })
    await expect(usePushNotifications().checkWorkspaceSubscription('ws1')).resolves.toBe(true)
  })
})

// The last person's subscription, which the push service has not let go yet,
// must not become the next one's.
describe('turning push on while a subscription waits to be dropped', () => {
  const subscribe = async (unsubscribe) => {
    const marks = new Set(['agentrq-push-drop', 'agentrq-push-lapsed'])
    vi.stubGlobal('caches', { has: async (name) => marks.has(name), delete: async (name) => marks.delete(name) })
    vi.stubGlobal('Notification', { requestPermission: async () => 'granted' })
    let held = { endpoint: 'theirs', unsubscribe: vi.fn(async () => { const done = await unsubscribe(); if (done) held = null; return done }) }
    const fresh = { endpoint: 'mine', getKey: () => new Uint8Array([1]).buffer }
    const pushManager = { getSubscription: async () => held, subscribe: vi.fn(async () => fresh) }
    Object.defineProperty(navigator, 'serviceWorker', {
      value: { ready: Promise.resolve({ pushManager }) },
      configurable: true,
    })
    fetchSpy.mockResolvedValue({ ok: true, json: () => Promise.resolve({ publicKey: 'AQAB' }) })
    const ok = await usePushNotifications().subscribeWorkspace('ws1')
    return { ok, marks }
  }

  afterEach(() => vi.unstubAllGlobals())

  it('drops the old one first, and keeps no mark against the new one', async () => {
    const { ok, marks } = await subscribe(async () => true)
    expect(ok).toBe(true)
    expect([...marks]).toEqual([])
    expect(JSON.parse(fetchSpy.mock.calls.at(-1)[1].body).endpoint).toBe('mine')
  })

  it.each([
    ['says no', async () => false],
    ['fails', async () => { throw new Error('unreachable') }],
  ])('registers nothing while the push service %s', async (_, unsubscribe) => {
    const { ok, marks } = await subscribe(unsubscribe)
    expect(ok).toBe(false)
    expect(marks.has('agentrq-push-drop')).toBe(true)
    expect(fetchSpy.mock.calls.every(([url]) => url.endsWith('vapid-public-key'))).toBe(true)
  })

  it('goes on where the caches cannot be read', async () => {
    const pushManager = { getSubscription: async () => ({ endpoint: 'mine', getKey: () => new Uint8Array([1]).buffer }) }
    vi.stubGlobal('caches', { has: async () => { throw new Error('denied') } })
    vi.stubGlobal('Notification', { requestPermission: async () => 'granted' })
    Object.defineProperty(navigator, 'serviceWorker', { value: { ready: Promise.resolve({ pushManager }) }, configurable: true })
    fetchSpy.mockResolvedValue({ ok: true, json: () => Promise.resolve({ publicKey: 'AQAB' }) })
    await expect(usePushNotifications().subscribeWorkspace('ws1')).resolves.toBe(true)
  })
})

describe('a subscription the server does not take', () => {
  afterEach(() => vi.unstubAllGlobals())

  it.each([[true, true], [false, false]])('is on only if saving it answers ok (%s)', async (ok, want) => {
    const sub = { endpoint: 'e', getKey: () => new Uint8Array([1]).buffer }
    vi.stubGlobal('caches', { has: async () => false, delete: async () => false })
    vi.stubGlobal('Notification', { requestPermission: async () => 'granted' })
    Object.defineProperty(navigator, 'serviceWorker', {
      value: { ready: Promise.resolve({ pushManager: { getSubscription: async () => sub, subscribe: async () => sub } }) },
      configurable: true,
    })
    fetchSpy.mockImplementation(async (url, options) => options?.method === 'POST'
      ? { ok, status: ok ? 201 : 422 }
      : { ok: true, json: async () => ({ publicKey: 'AQAB' }) })
    expect(await usePushNotifications().subscribeWorkspace('w1')).toBe(want)
  })
})
