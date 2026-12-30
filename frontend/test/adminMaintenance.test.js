// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The operator's switch for maintenance mode: the calls, and the page. */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

const replace = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ replace, push: vi.fn() }),
  useRoute: () => ({ path: '/admin/maintenance', query: {} }),
}))

const RouterLink = { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) }

import AdminMaintenanceView from '../src/views/AdminMaintenanceView.vue'

const PATH = '/admin/v1/maintenance'
const off = { phase: 'off', message: 'last time', quiet: false, unguarded: [], servers: [], openTables: ['cluster_notices'] }
const on = { ...off, phase: 'on', message: 'We move.', endsAt: '2026-01-02T03:04:00Z', quiet: true, servers: [{ name: 'a', drained: true }, { name: 'b', drained: false }] }

let now
let answer
let calls
let app

const get = (name) => document.querySelector(`[data-test="${name}"]`)
const settle = async () => { await vi.advanceTimersByTimeAsync(1); await nextTick() }
const type = (el, value) => { el.value = value; el.dispatchEvent(new Event('input')) }
const submit = (el) => el.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))

beforeEach(() => {
  vi.useFakeTimers()
  now = off
  calls = []
  answer = null
  vi.stubGlobal('fetch', vi.fn(async (url, init = {}) => {
    if (url === '/admin/v1/license') return new Response('{"status":"notNeeded"}')
    if (init.method !== 'GET') calls.push([init.method, url, init.body && JSON.parse(init.body)])
    if (answer) return answer(init.method)
    return new Response(JSON.stringify(now))
  }))
})

afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  vi.useRealTimers()
  vi.unstubAllGlobals()
  replace.mockClear()
})

async function mount() {
  const el = document.createElement('div')
  document.body.append(el)
  app = createApp({ render: () => h(AdminMaintenanceView) })
  app.component('RouterLink', RouterLink)
  app.component('router-link', RouterLink)
  app.mount(el)
  await settle()
}

describe('the page', () => {
  it('asks once, then switches it on with the text and the end', async () => {
    await mount()
    expect(get('maintenance-status')).toBeNull()
    expect(get('maintenance-text').value).toBe('')
    type(get('maintenance-text'), 'We move.')
    type(get('datetime-date'), '2026-01-02')
    await settle()
    submit(get('maintenance-form'))
    await settle()
    expect(calls).toEqual([])
    now = { ...on, phase: 'closing', quiet: false }
    get('maintenance-confirm-on').click()
    await settle()
    expect(calls).toEqual([['POST', `${PATH}/start`, { message: 'We move.', endsAt: new Date('2026-01-02T00:00').toISOString() }]])
    expect(get('maintenance-status').textContent).toContain('not quiet yet')
  })

  it('says when it is quiet, and names the open tables and each server', async () => {
    now = on
    await mount()
    expect(get('maintenance-status').textContent).toContain('a copy can begin')
    expect(get('maintenance-status').textContent).toContain('cluster_notices')
    expect([...document.querySelectorAll('[data-test="maintenance-server"]')].map((e) => e.textContent.trim())).toEqual([
      'a: has stopped writing', 'b: did not finish in time; what it still writes is refused'])
    now = { ...on, quiet: false, unguarded: ['odd'] }
    await vi.advanceTimersByTimeAsync(2000)
    expect(get('maintenance-status').textContent).toContain('cannot be proved for these tables: odd')
    now = { ...on, phase: 'closing', quiet: false, waitingFor: 'tasks' }
    await vi.advanceTimersByTimeAsync(2000)
    expect(get('maintenance-status').textContent).toContain('A write to tasks is still open')
    expect(get('maintenance-status').textContent).toContain('b: is finishing')
    now = { ...on, phase: 'closing', quiet: false, problem: 'guard odd: permission denied' }
    await vi.advanceTimersByTimeAsync(2000)
    expect(get('maintenance-status').textContent).toContain('cannot be closed yet, it is tried again: guard odd: permission denied')
  })

  it('follows another admin\'s text until this one types, and saves it', async () => {
    now = on
    await mount()
    expect(get('maintenance-text').value).toBe('We move.')
    expect(get('maintenance-save').disabled).toBe(true)
    now = { ...on, message: 'Longer.' }
    await vi.advanceTimersByTimeAsync(2000)
    expect(get('maintenance-text').value).toBe('Longer.')
    type(get('maintenance-text'), 'Mine.')
    await vi.advanceTimersByTimeAsync(2000)
    expect(get('maintenance-text').value).toBe('Mine.')
    submit(get('maintenance-form'))
    await settle()
    expect(calls).toEqual([['PUT', PATH, { message: 'Mine.', endsAt: '2026-01-02T03:04:00.000Z' }]])
  })

  it('switches it off', async () => {
    now = on
    await mount()
    now = off
    get('maintenance-off').click()
    await settle()
    expect(calls).toEqual([['POST', `${PATH}/end`, undefined]])
    expect(get('maintenance-status')).toBeNull()
  })

  it('says what the server refused, and signs in again once the session has ended', async () => {
    now = on
    await mount()
    answer = () => new Response('{"error":{"message":"Maintenance mode is off already."}}', { status: 409 })
    get('maintenance-off').click()
    await settle()
    expect(get('maintenance-error').textContent).toContain('off already')
    answer = () => new Response('', { status: 401 })
    get('maintenance-off').click()
    await settle()
    expect(replace).toHaveBeenCalledWith('/admin/login')
    replace.mockClear()
    await vi.advanceTimersByTimeAsync(2000)
    expect(replace).toHaveBeenCalledWith('/admin/login')
  })

  it('tries again when it cannot be read', async () => {
    answer = () => new Response('', { status: 502 })
    await mount()
    expect(get('maintenance-error').textContent).toContain('could not be read')
    answer = null
    await vi.advanceTimersByTimeAsync(2000)
    expect(get('maintenance-error')).toBeNull()
    expect(get('maintenance-form')).not.toBeNull()
  })
})
