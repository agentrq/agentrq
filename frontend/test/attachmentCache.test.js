// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi } from 'vitest'

import {
  DESKTOP_BUDGET_BYTES,
  MAX_ATTACHMENT_BYTES,
  WEB_BUDGET_BYTES,
  attachmentUrlsForTask,
  attachmentUrlsForWorkspace,
  budgetFor,
  evictionPlan,
  isAttachmentRequest,
  isCacheableApiRead,
  isEventStream,
  isTaskRead,
  serveOpenedAttachment,
  touchCacheEntry,
  withinSizeCap,
} from '../src/composables/useAttachmentCache'

const attachment = '/api/v1/workspaces/ws1/tasks/0iCYTqxKOqv/attachments/a1'

describe('isAttachmentRequest', () => {
  it('recognises an attachment', () => {
    expect(isAttachmentRequest(attachment)).toBe(true)
  })

  it('does not mistake a task for one', () => {
    expect(isAttachmentRequest('/api/v1/workspaces/ws1/tasks/0iCYTqxKOqv')).toBe(false)
    expect(isAttachmentRequest('/api/v1/workspaces/ws1/tasks')).toBe(false)
    expect(isAttachmentRequest('')).toBe(false)
    expect(isAttachmentRequest(null)).toBe(false)
  })
})

describe('isTaskRead', () => {
  it('recognises the reads the local database now owns', () => {
    expect(isTaskRead('/api/v1/tasks')).toBe(true)
    expect(isTaskRead('/api/v1/workspaces/ws1/tasks')).toBe(true)
    expect(isTaskRead('/api/v1/workspaces/ws1/tasks/0iCYTqxKOqv')).toBe(true)
  })

  it('leaves alone the paths that only look like task reads', () => {
    // An attachment lives under /tasks/, and so do the action endpoints, which
    // are not reads at all.
    expect(isTaskRead(attachment)).toBe(false)
    expect(isTaskRead('/api/v1/workspaces/ws1/tasks/0iCYTqxKOqv/reply')).toBe(false)
    expect(isTaskRead('/api/v1/workspaces/ws1/tasks/0iCYTqxKOqv/status')).toBe(false)
    expect(isTaskRead('/api/v1/workspaces/ws1/tasks/counts')).toBe(true)
  })

  it('ignores anything outside the API', () => {
    expect(isTaskRead('/tasks/all')).toBe(false)
    expect(isTaskRead('')).toBe(false)
    expect(isTaskRead(null)).toBe(false)
  })
})

describe('isCacheableApiRead', () => {
  it('keeps what nothing else claims', () => {
    // These are what the shell needs to render at all.
    expect(isCacheableApiRead('/api/v1/workspaces')).toBe(true)
    expect(isCacheableApiRead('/api/v1/workspaces/ws1')).toBe(true)
    expect(isCacheableApiRead('/api/v1/auth/user')).toBe(true)
  })

  it('stops shadowing the task reads the database owns', () => {
    // Two caches with different lifetimes answering the same question disagree
    // in a way that looks like a bug in the database.
    expect(isCacheableApiRead('/api/v1/tasks')).toBe(false)
    expect(isCacheableApiRead('/api/v1/workspaces/ws1/tasks')).toBe(false)
    expect(isCacheableApiRead('/api/v1/workspaces/ws1/tasks/0iCYTqxKOqv')).toBe(false)
  })

  it('leaves attachments to their own cache', () => {
    expect(isCacheableApiRead(attachment)).toBe(false)
  })

  it('never keeps what a terminal showed', () => {
    // It can hold a secret, and is kept in the server's memory alone.
    expect(isCacheableApiRead('/api/v1/workspaces/ws1/terminal-text')).toBe(false)
  })

  it('leaves the event streams to the network', () => {
    // An open stream held by the worker stops a new version activating.
    expect(isCacheableApiRead('/api/v1/events/stream')).toBe(false)
    expect(isCacheableApiRead('/api/v1/workspaces/ws1/events')).toBe(false)
  })

  it('ignores anything outside the API', () => {
    expect(isCacheableApiRead('/tasks/all')).toBe(false)
    expect(isCacheableApiRead('')).toBe(false)
    expect(isCacheableApiRead(null)).toBe(false)
    expect(isCacheableApiRead(undefined)).toBe(false)
  })
})

describe('isEventStream', () => {
  it('recognises both streams', () => {
    expect(isEventStream('/api/v1/events/stream')).toBe(true)
    expect(isEventStream('/base/api/v1/workspaces/ws1/events')).toBe(true)
  })

  it('does not mistake the events a workspace publishes for one', () => {
    expect(isEventStream('/api/v1/events')).toBe(false)
    expect(isEventStream('/api/v1/workspaces/ws1/events/e1')).toBe(false)
    expect(isEventStream('')).toBe(false)
    expect(isEventStream(null)).toBe(false)
  })
})

describe('budgetFor', () => {
  it('gives the desktop an order of magnitude more', () => {
    // It writes into a partition folder it owns, under no browser quota
    // pressure, unlike a web origin sharing a quota with everything else.
    expect(budgetFor('desktop')).toBe(DESKTOP_BUDGET_BYTES)
    expect(budgetFor('web')).toBe(WEB_BUDGET_BYTES)
    expect(budgetFor(undefined)).toBe(WEB_BUDGET_BYTES)
    expect(DESKTOP_BUDGET_BYTES).toBeGreaterThan(WEB_BUDGET_BYTES * 5)
  })
})

describe('withinSizeCap', () => {
  const withLength = (bytes) => ({ headers: { get: () => String(bytes) } })

  it('keeps a small file and refuses a large one', () => {
    expect(withinSizeCap(withLength(1024))).toBe(true)
    expect(withinSizeCap(withLength(MAX_ATTACHMENT_BYTES))).toBe(true)
    expect(withinSizeCap(withLength(MAX_ATTACHMENT_BYTES + 1))).toBe(false)
  })

  it('accepts an override for the cap', () => {
    expect(withinSizeCap(withLength(500), 100)).toBe(false)
    expect(withinSizeCap(withLength(50), 100)).toBe(true)
  })

  it('keeps a response whose size cannot be read', () => {
    // Refusing everything unmeasurable would mean caching almost nothing, and
    // buffering the body to measure it would cost the memory this is saving.
    expect(withinSizeCap({ headers: { get: () => null } })).toBe(true)
    expect(withinSizeCap({ headers: { get: () => 'unknown' } })).toBe(true)
    expect(withinSizeCap({})).toBe(true)
    expect(withinSizeCap(null)).toBe(true)
  })
})

describe('evictionPlan', () => {
  const entry = (url, size) => ({ url, size })

  it('drops nothing while the total fits', () => {
    expect(evictionPlan([entry('a', 10), entry('b', 20)], 100)).toEqual([])
    expect(evictionPlan([entry('a', 100)], 100)).toEqual([])
  })

  it('drops the least recently used first, and only as many as it must', () => {
    // Entries arrive oldest first, which is the order Cache Storage returns
    // keys in — and the worker re-inserts an entry when it serves it, so
    // insertion order is a recency list.
    const entries = [entry('oldest', 50), entry('middle', 50), entry('newest', 50)]

    expect(evictionPlan(entries, 100)).toEqual(['oldest'])
    expect(evictionPlan(entries, 40)).toEqual(['oldest', 'middle'])
  })

  it('never drops the newest entry to make room for itself', () => {
    // A single file larger than the whole budget would otherwise be written and
    // immediately deleted on every request for it.
    const entries = [entry('only', 500)]

    expect(evictionPlan(entries, 100)).toEqual([])
  })

  it('treats a missing or unreadable size as zero rather than throwing', () => {
    const entries = [entry('a', undefined), entry('b', 'huge'), entry('c', 200)]

    expect(evictionPlan(entries, 100)).toEqual(['a', 'b'])
  })

  it('has nothing to plan for an empty or missing list', () => {
    expect(evictionPlan([], 100)).toEqual([])
    expect(evictionPlan(null, 100)).toEqual([])
    expect(evictionPlan(undefined, 100)).toEqual([])
  })
})

describe('attachmentUrlsForTask', () => {
  const urls = [
    'https://x/api/v1/workspaces/ws1/tasks/t1/attachments/a1',
    'https://x/api/v1/workspaces/ws1/tasks/t1/attachments/a2',
    'https://x/api/v1/workspaces/ws1/tasks/t2/attachments/a3',
    'https://x/api/v1/workspaces/ws2/tasks/t1/attachments/a4',
  ]

  it('finds one task\'s attachments and no other task\'s', () => {
    expect(attachmentUrlsForTask(urls, 'ws1', 't1')).toEqual([urls[0], urls[1]])
  })

  it('does not confuse the same task id in another workspace', () => {
    expect(attachmentUrlsForTask(urls, 'ws2', 't1')).toEqual([urls[3]])
  })

  it('has nothing to find without both ids or a list', () => {
    expect(attachmentUrlsForTask(urls, 'ws1', '')).toEqual([])
    expect(attachmentUrlsForTask(urls, '', 't1')).toEqual([])
    expect(attachmentUrlsForTask(null, 'ws1', 't1')).toEqual([])
    expect(attachmentUrlsForTask(undefined, 'ws1', 't1')).toEqual([])
  })
})

describe('attachmentUrlsForWorkspace', () => {
  it('finds a workspace’s attachments among everything cached', () => {
    // Clearing a workspace has to reach the bytes as well as the rows, and the
    // workspace is already in the path.
    const urls = [
      'https://x/api/v1/workspaces/ws1/tasks/t1/attachments/a1',
      'https://x/api/v1/workspaces/ws2/tasks/t2/attachments/a2',
      'https://x/api/v1/workspaces/ws1/tasks/t1',
    ]

    expect(attachmentUrlsForWorkspace(urls, 'ws1')).toEqual([
      'https://x/api/v1/workspaces/ws1/tasks/t1/attachments/a1',
    ])
  })

  it('has nothing to find without a workspace or a list', () => {
    expect(attachmentUrlsForWorkspace(['x'], '')).toEqual([])
    expect(attachmentUrlsForWorkspace(null, 'ws1')).toEqual([])
    expect(attachmentUrlsForWorkspace(undefined, 'ws1')).toEqual([])
  })
})

describe('touchCacheEntry', () => {
  // The bug this replaced: Workbox's cachedResponseWillBeUsed carries a
  // cacheName and no cache, so reaching for one threw on every cache hit --
  // and CacheFirst does not guard its cache read, so an attachment that had
  // loaded once never loaded again.
  const fakeStorage = (cache) => ({ open: vi.fn().mockResolvedValue(cache) })

  it('re-inserts the entry under the name it was given', async () => {
    const cache = { put: vi.fn().mockResolvedValue(undefined), delete: vi.fn() }
    const storage = fakeStorage(cache)
    const request = new Request('https://x/api/v1/workspaces/ws1/tasks/t1/attachments/a1')
    const response = new Response('bytes')

    expect(await touchCacheEntry({ cacheName: 'attachment-cache', request, response, storage })).toBe(true)
    expect(storage.open).toHaveBeenCalledWith('attachment-cache')
    expect(cache.put).toHaveBeenCalledWith(request, response)
    // A put already removes the matching record and appends the new one, so the
    // delete that used to come first bought nothing and could lose the bytes.
    expect(cache.delete).not.toHaveBeenCalled()
  })

  it('serves the attachment anyway when the cache cannot be opened', async () => {
    const storage = { open: vi.fn().mockRejectedValue(new Error('no storage')) }
    await expect(touchCacheEntry({ cacheName: 'attachment-cache', request: 'r', response: 'x', storage })).resolves.toBe(false)
  })

  it('serves the attachment anyway when the re-insert fails', async () => {
    // Quota, most likely. A recency hint must never cost a served file.
    const cache = { put: vi.fn().mockRejectedValue(new Error('QuotaExceededError')) }
    await expect(
      touchCacheEntry({ cacheName: 'attachment-cache', request: 'r', response: 'x', storage: fakeStorage(cache) })
    ).resolves.toBe(false)
  })

  it('falls back to the worker\'s own caches when none is passed', async () => {
    const cache = { put: vi.fn().mockResolvedValue(undefined) }
    const caches = fakeStorage(cache)
    vi.stubGlobal('caches', caches)
    try {
      expect(await touchCacheEntry({ cacheName: 'attachment-cache', request: 'r', response: 'x' })).toBe(true)
      expect(caches.open).toHaveBeenCalledWith('attachment-cache')
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

describe('serveOpenedAttachment', () => {
  const url = 'https://app.test/base/api/v1/workspaces/w/tasks/t/attachments/a'
  const request = { url }
  const cacheNames = ['attachment-cache', 'api-cache']
  const answers = (...list) => {
    const fn = vi.fn()
    for (const item of list) {
      if (item instanceof Error) fn.mockRejectedValueOnce(item)
      else fn.mockResolvedValueOnce(item)
    }
    return fn
  }
  const store = (held) => ({ delete: vi.fn(async () => true), open: vi.fn(async () => ({ match: async () => held })) })

  it('answers what the server says, not what is cached', async () => {
    const served = new Response('new', { status: 200 })
    const res = await serveOpenedAttachment(request, { cacheNames, fetchImpl: answers(served), caches: store('cached') })
    expect(res).toBe(served)
  })

  it('keeps what the server served, for when there is no network', async () => {
    const put = vi.fn(async () => {})
    const caches = { open: vi.fn(async () => ({ put })) }
    const served = () => new Response('pdf', { status: 200, headers: { 'content-length': '3' } })
    const waitUntil = vi.fn()
    const afterStore = vi.fn(async () => {})

    await serveOpenedAttachment(request, { cacheNames, fetchImpl: answers(served()), caches, waitUntil, afterStore })
    await serveOpenedAttachment(request, { cacheNames, fetchImpl: answers({ status: 401 }, { ok: true, status: 200 }, served()), caches, waitUntil })
    await serveOpenedAttachment(request, { cacheNames, fetchImpl: answers({ status: 404 }), caches })
    await Promise.all(waitUntil.mock.calls.map(([work]) => work))

    expect(put.mock.calls.map(([key]) => key)).toEqual([url, url])
    expect(caches.open).toHaveBeenCalledWith('attachment-cache')
    expect(afterStore).toHaveBeenCalledWith('attachment-cache')
  })

  it('stores with nobody to wait on it', async () => {
    const caches = { open: vi.fn(async () => ({ put: async () => {} })) }
    const served = new Response('pdf', { status: 200, headers: { 'content-length': '3' } })
    await expect(serveOpenedAttachment(request, { cacheNames, fetchImpl: answers(served), caches })).resolves.toBe(served)
  })

  it('renews after a switch of account under way, not across it', async () => {
    const order = []
    const locks = { request: async (name, _options, run) => { order.push(name); const res = await run(); order.push('released'); return res } }
    const fetchImpl = vi.fn(async (input) => {
      if (typeof input === 'string') { order.push('renewed'); return { ok: true, status: 200 } }
      return order.length ? { status: 404 } : { status: 401 }
    })
    await serveOpenedAttachment(new Request('http://localhost/api/v1/workspaces/w/tasks/t/attachments/a'), { cacheNames: ['a'], fetchImpl, caches: { open: async () => ({ match: async () => undefined }) }, locks })
    expect(order).toEqual(['agentrq:session', 'renewed', 'released'])
  })

  it('serves the cached copy while the server cannot answer, and the answer without one', async () => {
    const down = { status: 502 }
    await expect(serveOpenedAttachment(request, { cacheNames, fetchImpl: answers(down), caches: store('cached') })).resolves.toBe('cached')
    await expect(serveOpenedAttachment(request, { cacheNames, fetchImpl: answers(down), caches: store() })).resolves.toBe(down)
    const renewed = answers({ status: 401 }, { ok: true, status: 200 }, down)
    await expect(serveOpenedAttachment(request, { cacheNames, fetchImpl: renewed, caches: store('cached') })).resolves.toBe('cached')
  })

  it('renews an aged-out session and asks again', async () => {
    const caches = store()
    const fetchImpl = answers({ status: 401 }, { ok: true, status: 200 }, { status: 200, again: true, clone: () => ({}) })
    const res = await serveOpenedAttachment(request, { cacheNames, fetchImpl, caches })
    expect(res.again).toBe(true)
    expect(fetchImpl).toHaveBeenNthCalledWith(2, 'https://app.test/base/api/v1/auth/refresh', { method: 'POST', credentials: 'same-origin' })
    expect(caches.delete).not.toHaveBeenCalled()
  })

  it('empties every cache once the server will not renew it', async () => {
    const caches = store('cached')
    const fetchImpl = answers({ status: 401, first: true }, { ok: false, status: 401 })
    const res = await serveOpenedAttachment(request, { cacheNames, fetchImpl, caches })
    expect(res.first).toBe(true)
    expect(caches.delete.mock.calls).toEqual([['attachment-cache'], ['api-cache']])
  })

  it('keeps the caches when the renewal only fails, and still refuses the file', async () => {
    const caches = store('cached')
    for (const second of [{ ok: false, status: 503 }, new Error('offline')]) {
      const fetchImpl = answers({ status: 401, first: true }, second)
      const res = await serveOpenedAttachment(request, { cacheNames, fetchImpl, caches })
      expect(res.first).toBe(true)
    }
    expect(caches.delete).not.toHaveBeenCalled()
  })

  it('draws the cached copy in a preview while the session cannot be renewed', async () => {
    const frame = { url, destination: 'iframe' }
    const trouble = () => [{ ok: false, status: 503 }, { ok: false, status: 403 }, new Error('offline')]
      .map((second) => answers({ status: 401, first: true }, second))
    for (const fetchImpl of trouble()) {
      expect(await serveOpenedAttachment(frame, { cacheNames, fetchImpl, caches: store('cached') })).toBe('cached')
    }
    for (const fetchImpl of trouble()) {
      expect((await serveOpenedAttachment(frame, { cacheNames, fetchImpl, caches: store() })).first).toBe(true)
    }
    // Signed out: never from the cache.
    const refused = answers({ status: 401, first: true }, { ok: false, status: 401 })
    expect((await serveOpenedAttachment(frame, { cacheNames, fetchImpl: refused, caches: store('cached') })).first).toBe(true)
  })

  it('serves the cached copy only with no network', async () => {
    const offline = () => answers(new Error('offline'))
    await expect(serveOpenedAttachment(request, { cacheNames, fetchImpl: offline(), caches: store('cached') })).resolves.toBe('cached')
    vi.stubGlobal('Response', { error: () => 'network error' })
    await expect(serveOpenedAttachment(request, { cacheNames, fetchImpl: offline(), caches: store() })).resolves.toBe('network error')
    vi.unstubAllGlobals()
  })
})
