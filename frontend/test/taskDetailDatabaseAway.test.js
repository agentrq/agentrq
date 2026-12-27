// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The task page while its server has no database: one line for as long as it
 * lasts, an Allow that says it was not sent and works afterwards, and messages
 * that are kept. The real API module over a server that is only a fetch.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: {} }),
  useRouter: () => ({ push: vi.fn(), back: vi.fn() }),
}))

let heard = []
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: (f) => { heard.push(f); return () => {} }, events: ref([]), isConnected: ref(true) }),
}))

const notifyError = vi.fn()
vi.mock('../src/composables/useToasts', () => ({
  useToasts: () => ({ notifyError, notifySuccess: vi.fn(), notifyInfo: vi.fn() }),
}))

const SAID = 'The server could not reach its database. Try again in a moment.'
const LINE = 'The server has no connection to its database. Your messages are kept.'
const json = (status, body, headers = {}) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } })
const away = () => json(503, { error: { message: SAID, code: 503, reason: 'databaseAway' } }, { 'Retry-After': '5' })

// What the server answers: with a function, that; else with its database.
let failing
let answered
let calls
let messages
const task = () => ({
  id: 't1', workspaceId: 'ws1', title: 'Ship it', status: 'ongoing', assignee: 'agent', body: '', toolCalls: [],
  messages: [
    { id: 'm1', sender: 'agent', text: 'May I?', createdAt: '2026-10-03T04:50:00Z', metadata: { type: 'permission_request', status: answered ?? 'pending', requestId: 'r1', toolName: 'Bash', inputPreview: '{"command":"ls"}' } },
    ...messages,
  ],
})
async function server(input, init) {
  const path = String(input).replace(/^.*\/api\/v1/, '').replace(/\?.*$/, '')
  calls.push(`${init?.method ?? 'GET'} ${path}`)
  if (path === '/auth/user') return json(200, { id: 'u1', name: 'Dev' })
  if (path.startsWith('/telemetry')) return json(200, {})
  if (failing) return failing(path)
  if (path.endsWith('/permission')) { answered = JSON.parse(init.body).behavior; return json(200, {}) }
  if (path.endsWith('/respond')) {
    const { text, clientKey } = JSON.parse(init.body).response
    messages.push({ id: `h${messages.length}`, sender: 'human', text, clientKey, createdAt: '2026-10-03T05:00:00Z' })
    return json(200, { task: task() })
  }
  if (path === '/workspaces/ws1') return json(200, { workspace: { id: 'ws1', name: 'Ops', agentConnected: true } })
  if (path === '/workspaces/ws1/tasks/t1') return json(200, { task: task() })
  return json(200, {})
}

let el
let app
const settle = (ms = 0) => vi.advanceTimersByTimeAsync(ms)
const line = () => el.querySelector('[data-test=database-away]')?.textContent.trim()
const unsent = () => el.querySelector('[data-test=verdict-unsent]')?.textContent.trim()
const button = (label) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === label)
const reads = () => calls.filter((c) => c === 'GET /workspaces/ws1').length

beforeEach(async () => {
  vi.useFakeTimers()
  vi.resetModules()
  vi.stubGlobal('fetch', vi.fn(server))
  localStorage.clear()
  notifyError.mockReset()
  heard = []; calls = []; messages = []; failing = null; answered = undefined
  const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
  el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(TaskDetailView) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle(500)
  calls = []
})

afterEach(() => {
  app.unmount()
  el.remove()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('a server with no database', () => {
  it('keeps the card, says the answer was not sent, and takes it afterwards', async () => {
    failing = away
    button('Allow Once').click()
    await settle(100)
    expect(unsent()).toBe('Not sent: the server could not take your answer. Please answer again.')
    expect(line()).toBe(LINE)
    expect(notifyError).not.toHaveBeenCalled()

    await settle(120000)
    expect(line()).toBe(LINE)
    expect(el.querySelectorAll('[data-test=database-away]')).toHaveLength(1)
    expect(notifyError).not.toHaveBeenCalled()

    failing = null
    await settle(60000)
    expect(line()).toBeUndefined()
    // It is still not sent, line or none.
    expect(unsent()).toBeTruthy()

    button('Allow Once').click()
    await settle(100)
    expect(answered).toBe('allow')
    expect(unsent()).toBeUndefined()
    expect(button('Allow Once')).toBeUndefined()
  })

  it('shows no line for one call that failed', async () => {
    let failed = 0
    failing = () => { failed += 1; failing = null; return away() }
    button('Deny').click()
    const seen = []
    for (let i = 0; i < 50; i += 1) { await settle(100); seen.push(line()) }
    expect(failed).toBe(1)
    expect(new Set(seen)).toEqual(new Set([undefined]))
    expect(unsent()).toBeTruthy()

    // The next outage is told as the first is.
    failing = away
    button('Deny').click()
    await settle(100)
    expect(line()).toBe(LINE)
  })

  it('shows no line for an answer that is only slow', async () => {
    failing = (path) => new Promise((resolve) => { setTimeout(() => { failing = null; resolve(server(path, { body: '{"behavior":"deny"}' })) }, 20000) })
    button('Deny').click()
    await settle(19000)
    expect(line()).toBeUndefined()
    await settle(2000)
    expect([line(), unsent(), answered]).toEqual([undefined, undefined, 'deny'])
  })

  it('looks for itself once the server says so, on a page nobody uses', async () => {
    failing = away
    const say = () => heard.forEach((f) => f({ type: 'server.databaseAway', payload: null }))
    say()
    await settle(100)
    expect(line()).toBe(LINE)
    // Said again every few seconds, it starts no read beside the one that waits.
    const before = reads()
    say()
    say()
    await settle(0)
    expect(reads()).toBe(before)

    failing = null
    await settle(60000)
    expect(line()).toBeUndefined()
  })

  it('keeps a message, without a toast, and sends it once by itself', async () => {
    failing = away
    const box = el.querySelector('textarea')
    box.value = 'hold on'
    box.dispatchEvent(new Event('input'))
    await settle()
    box.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', metaKey: true }))
    await settle(100)
    expect(line()).toBe(LINE)
    expect(el.textContent).toContain('hold on')
    expect(notifyError).not.toHaveBeenCalled()

    failing = null
    await settle(60000)
    expect(messages.map((m) => m.text)).toEqual(['hold on'])
    expect(line()).toBeUndefined()
  })

  it('says nothing of a database when it is the server that is gone', async () => {
    failing = away
    button('Deny').click()
    await settle(100)
    expect(line()).toBe(LINE)
    failing = () => new Response('<html>', { status: 502 })
    await settle(60000)
    expect(line()).toBeUndefined()
    failing = away
    await settle(60000)
    expect(line()).toBe(LINE)
    failing = () => { throw new TypeError('Failed to fetch') }
    await settle(60000)
    expect(line()).toBeUndefined()
  })
})
