// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

import assert from 'node:assert/strict'
import { test } from 'node:test'

import { listRegions, TIMEOUT_MS } from '../src/regions.js'

const US = { id: 'us', name: 'United States', appUrl: 'https://us.app.agentrq.com' }
const EU = { id: 'eu', name: 'Europe', appUrl: 'https://eu.app.agentrq.com' }
const answer = (body, ok = true) => async (url, init) => {
  answer.asked = [url, init]
  return { ok, json: async () => body }
}

test('the regions come from the server\'s sign-in config, without its cookie', async () => {
  const fetchImpl = answer({ regions: [US, EU], region: 'us' })
  assert.deepEqual(await listRegions(fetchImpl, 'https://app.agentrq.com'), { current: 'us', regions: [US, EU] })
  const [url, { signal, ...init }] = answer.asked
  assert.deepEqual([url, init], ['https://app.agentrq.com/api/v1/auth/config', { credentials: 'omit' }])
  assert.ok(signal instanceof AbortSignal && !signal.aborted)
})

test('a server that never answers is given up on, and offers no choice', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const real = AbortSignal.timeout
  // AbortSignal.timeout's own timer is not a mockable setTimeout.
  AbortSignal.timeout = (ms) => {
    const c = new AbortController()
    setTimeout(() => c.abort(new DOMException('timed out', 'TimeoutError')), ms)
    return c.signal
  }
  t.after(() => { AbortSignal.timeout = real })
  const hang = (url, { signal }) => new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason)))
  const read = listRegions(hang, 'https://x')
  t.mock.timers.tick(TIMEOUT_MS)
  assert.deepEqual(await read, { current: '', regions: [] })
})

test('a region with no address is left out, unless it is the server\'s own', async () => {
  const local = { id: 'ap', name: 'Asia', appUrl: '' }
  const own = { ...US, appUrl: '' }
  assert.deepEqual(await listRegions(answer({ regions: [own, EU, local], region: 'us' }), 'https://x'), { current: 'us', regions: [own, EU] })
})

test('there is no choice without regions, with one, or when the server cannot be read', async () => {
  const none = { current: '', regions: [] }
  for (const body of [{}, null, { regions: [], region: '' }, { regions: [US], region: 'us' }, { regions: [US, EU], region: 'ap' }, { regions: [US, { ...EU, appUrl: '' }], region: 'us' }]) {
    assert.deepEqual(await listRegions(answer(body), 'https://x'), none, JSON.stringify(body))
  }
  assert.deepEqual(await listRegions(answer({ regions: [US, EU], region: 'us' }, false), 'https://x'), none)
  assert.deepEqual(await listRegions(async () => { throw new TypeError('offline') }, 'https://x'), none)
  assert.deepEqual(await listRegions(async () => ({ ok: true, json: async () => { throw new SyntaxError('html') } }), 'https://x'), none)
})
