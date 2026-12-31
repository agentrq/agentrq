// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Maintenance mode, as the users' app meets it: noted from any refused call,
 * the page over every other, and gone by itself once it is over.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { ASK_EVERY_MS, askMaintenance, followMaintenance, maintenance, noteMaintenance, watchForMaintenance } from '../src/utils/maintenance'
import { createCircuitBreaker } from '../src/utils/circuitBreaker'
import { createAuthGuard } from '../src/app'
import { fetchMaintenance } from '../src/api'
import MaintenancePage from '../src/components/MaintenancePage.vue'

const refused = (body) => new Response(JSON.stringify(body), { status: 503, headers: { 'Retry-After': '60' } })
let unmount = () => {}

async function mount() {
  const el = document.createElement('div')
  document.body.append(el)
  const app = createApp({ render: () => h(MaintenancePage) })
  app.mount(el)
  unmount = () => { app.unmount(); el.remove() }
  await nextTick()
  return el
}

beforeEach(() => { vi.useFakeTimers() })
afterEach(() => {
  unmount()
  unmount = () => {}
  maintenance.value = null
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('noting it', () => {
  it('reads it from a refused call, and leaves the answer to the caller', async () => {
    const res = await watchForMaintenance(async () => refused({ error: { reason: 'maintenance' }, maintenance: { active: true, message: 'We move.', endsAt: '2026-01-02T03:04:05Z' } }))('/x')
    expect(maintenance.value).toEqual({ message: 'We move.', endsAt: '2026-01-02T03:04:05Z' })
    expect((await res.json()).error.reason).toBe('maintenance')
  })

  it('leaves every other answer alone', async () => {
    for (const res of [refused({ error: { reason: 'databaseAway' } }), new Response('x', { status: 503 }), new Response('{}')]) {
      await watchForMaintenance(async () => res)('/x')
      expect(maintenance.value).toBeNull()
    }
  })

  it('goes by the server alone: a read that fails ends nothing', async () => {
    noteMaintenance()
    expect(maintenance.value).toEqual({ message: '', endsAt: null })
    await askMaintenance(async () => { throw new Error('away') })
    expect(maintenance.value).not.toBeNull()
    await askMaintenance(async () => ({ active: true, message: 'longer' }))
    expect(maintenance.value.message).toBe('longer')
    await askMaintenance(async () => ({ active: false }))
    expect(maintenance.value).toBeNull()
  })

  it('asks until it is over, then no more, nor once stopped', async () => {
    noteMaintenance()
    const read = vi.fn().mockResolvedValueOnce({ active: true }).mockResolvedValue({ active: false })
    followMaintenance(read)
    await vi.advanceTimersByTimeAsync(ASK_EVERY_MS - 1)
    expect(read).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(ASK_EVERY_MS * 10)
    expect(read).toHaveBeenCalledTimes(2)
    noteMaintenance()
    followMaintenance(read)()
    await vi.advanceTimersByTimeAsync(ASK_EVERY_MS * 10)
    expect(read).toHaveBeenCalledTimes(2)
  })
})

describe('the page', () => {
  it('says the admin\'s text and the end, and goes by itself', async () => {
    vi.setSystemTime(new Date('2026-01-02T02:00:00Z'))
    noteMaintenance({ message: 'We move.', endsAt: '2026-01-02T03:04:05Z' })
    const fetched = vi.fn(async () => new Response('{"active":false}'))
    vi.stubGlobal('fetch', fetched)
    const el = await mount()
    expect(el.querySelector('[data-test="maintenance-message"]').textContent).toBe('We move.')
    expect(el.querySelector('[data-test="maintenance-ends"]').textContent).toContain('Expected to end')
    await vi.advanceTimersByTimeAsync(ASK_EVERY_MS * 2)
    expect(fetched).toHaveBeenCalledWith('/api/v1/maintenance', { cache: 'no-store' })
    expect(maintenance.value).toBeNull()
  })

  it('leaves out a text nobody wrote, and an end that has passed', async () => {
    vi.setSystemTime(new Date('2026-01-02T04:00:00Z'))
    noteMaintenance({ endsAt: '2026-01-02T03:04:05Z' })
    const el = await mount()
    expect(el.querySelector('[data-test="maintenance"]')).not.toBeNull()
    expect(el.querySelector('[data-test="maintenance-message"], [data-test="maintenance-ends"]')).toBeNull()
  })

  it('fails to ask with the status', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 502 })))
    await expect(fetchMaintenance()).rejects.toMatchObject({ status: 502 })
  })
})

it('keeps the address of a page opened in it, and sends nobody to sign in', async () => {
  const guard = createAuthGuard(async () => {
    noteMaintenance()
    throw Object.assign(new Error('x'), { status: 503 })
  })
  expect(await guard({ meta: {}, path: '/pano', fullPath: '/pano' })).toBeUndefined()
})

it('ends the pause the server asked every call for', async () => {
  const breaker = createCircuitBreaker({ now: () => 0, random: () => 0 })
  const answer = vi.fn(async () => refused({}))
  const call = breaker.wrap(answer)
  for (let i = 0; i < 3; i++) await call('/x')
  expect(breaker.retryIn()).toBe(60_000)
  breaker.over()
  expect(breaker.retryIn()).toBe(0)
})
