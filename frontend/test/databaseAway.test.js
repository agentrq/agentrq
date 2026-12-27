// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, beforeEach, vi, afterEach } from 'vitest'
import { databaseAway, watchForDatabase } from '../src/utils/databaseAway'
import { respondToElicitation, setAgentModel, setAgentMode, setAgentEffort, stopTask } from '../src/api'

const AWAY = { error: { message: 'Try again in a moment.', code: 503, reason: 'databaseAway' } }
const says = (status, body) => watchForDatabase(async () => new Response(body === undefined ? null : JSON.stringify(body), { status }))()
const throws = (err) => watchForDatabase(async () => { throw err })()

describe('a server that has lost its database', () => {
  beforeEach(() => { databaseAway.value = false })
  afterEach(() => vi.unstubAllGlobals())

  it('is told by the reason of its 503, whose body is left to the caller', async () => {
    const res = await says(503, AWAY)
    expect(databaseAway.value).toBe(true)
    expect(await res.json()).toEqual(AWAY)
  })

  it('is told by a header where the body is for the proxy of a cluster', async () => {
    await watchForDatabase(async () => new Response('{"error":"cluster_fenced"}', { status: 503, headers: { 'X-AgentRQ-Reason': 'databaseAway' } }))()
    expect(databaseAway.value).toBe(true)
  })

  it('has not answered with its database yet when any other call is fine, or refused', async () => {
    await says(503, AWAY)
    await says(200, {})
    await says(403, { error: 'forbidden' })
    await expect(throws(new DOMException('left', 'AbortError'))).rejects.toThrow('left')
    expect(databaseAway.value).toBe(true)
  })

  it('is no longer what is wrong once the server itself does not answer', async () => {
    for (const gone of [() => says(502), () => says(504, {}), () => says(503, { error: 'busy' }), () => says(503), () => throws(new TypeError('Failed to fetch')).catch(() => {})]) {
      await says(503, AWAY)
      await gone()
      expect(databaseAway.value).toBe(false)
    }
  })

  // These routes else answer with a bare string.
  it('is said in words by every call whose other refusals are a bare string', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(AWAY), { status: 503 })))
    for (const call of [respondToElicitation, setAgentModel, setAgentMode, setAgentEffort, stopTask]) {
      await expect(call('w', 't', 'x', 'accept')).rejects.toThrow(/Try again in a moment|server is busy/)
    }
  })
})
