// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The webhook calls on the wire, and a refusal that keeps its status. */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import * as api from '../src/api.js'

const ok = (body, status = 200) => ({ ok: true, status, json: async () => body })
const base = '/api/v1/workspaces/w%2F1/webhooks'

describe('the webhooks API', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(ok({ webhook: { id: 'h1' } })))
  })
  afterEach(() => vi.unstubAllGlobals())

  const call = (i = 0) => ({ url: fetch.mock.calls[i][0], init: fetch.mock.calls[i][1] ?? {} })

  it('reads the event types, the list and one webhook', async () => {
    await api.fetchWebhookEventTypes()
    await api.listWebhooks('w/1')
    await api.getWebhook('w/1', 'h/1')
    expect([call(0).url, call(1).url, call(2).url]).toEqual(['/api/v1/webhooks/eventTypes', base, `${base}/h%2F1`])
    expect(call(1).init.method).toBeUndefined()
  })

  it('adds one, on by default with no description', async () => {
    await api.createWebhook('w/1', { url: 'https://x.test', events: ['*'] })
    expect(call().url).toBe(base)
    expect(call().init.method).toBe('POST')
    expect(JSON.parse(call().init.body)).toEqual({ url: 'https://x.test', description: '', events: ['*'], enabled: true })
  })

  it('changes, deletes and acts on one', async () => {
    await api.updateWebhook('w/1', 'h1', { enabled: false })
    expect(call(0).init.method).toBe('PATCH')
    expect(JSON.parse(call(0).init.body)).toEqual({ enabled: false })
    fetch.mockResolvedValueOnce({ ok: true, status: 204 })
    expect(await api.deleteWebhook('w/1', 'h1')).toBe(true)
    await api.revealWebhookSecret('w/1', 'h1')
    await api.rotateWebhookSecret('w/1', 'h1')
    await api.testWebhook('w/1', 'h1')
    await api.redeliverWebhook('w/1', 'h1', 'd/1')
    expect(fetch.mock.calls.slice(1).map(([url, init]) => `${init.method} ${url}`)).toEqual([
      `DELETE ${base}/h1`,
      `POST ${base}/h1/secret/reveal`,
      `POST ${base}/h1/secret/rotate`,
      `POST ${base}/h1/test`,
      `POST ${base}/h1/deliveries/d%2F1/redeliver`,
    ])
  })

  it('reads a page of deliveries, after the last one shown', async () => {
    await api.fetchWebhookDeliveries('w/1', 'h1')
    await api.fetchWebhookDeliveries('w/1', 'h1', { before: 'd9', limit: 5 })
    expect(call(0).url).toBe(`${base}/h1/deliveries?limit=25`)
    expect(call(1).url).toBe(`${base}/h1/deliveries?limit=5&before=d9`)
  })

  it('throws the server\'s sentence with its status, or says what failed', async () => {
    fetch.mockResolvedValue({ ok: false, status: 422, json: async () => ({ error: { message: 'the endpoint did not verify' } }) })
    const err = await api.createWebhook('w/1', { url: 'https://x.test', events: ['*'] }).catch((e) => e)
    expect(err.message).toBe('the endpoint did not verify')
    expect(err.status).toBe(422)
    fetch.mockResolvedValue({ ok: false, status: 500, json: async () => ({}) })
    await expect(api.listWebhooks('w')).rejects.toThrow('Failed to fetch webhooks')
  })
})
