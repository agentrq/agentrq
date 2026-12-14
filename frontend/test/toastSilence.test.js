// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Silencing the stream's toasts on this device: an account-wide entry and one
 * per workspace, each an end time and the kinds it holds back, in
 * localStorage, expiring by themselves; and the control the settings pages
 * draw for it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import {
  ALL_SILENCE_TYPES, TOAST_SILENCE_KEY, isToastSilenced, readSilences, silenceOf, silenceToasts, unsilenceToasts, useToastSilence,
} from '../src/composables/useToastSilence'
import { toastFor, createPresenceToasts } from '../src/composables/useStreamToasts'
import { timeFormat } from '../src/composables/useTimeFormat'
import ToastSilence from '../src/components/ToastSilence.vue'

const NOW = 1_800_000_000_000
const MIN = 60_000
const reply = (workspaceId = 'w1') => ({ kind: 'reply', workspaceId })

beforeEach(() => {
  localStorage.clear()
})
afterEach(() => {
  vi.useRealTimers()
})

describe('the stored silences', () => {
  it('is empty with nothing stored, junk stored, or a non-object stored', () => {
    expect(readSilences(NOW)).toEqual({})
    localStorage.setItem(TOAST_SILENCE_KEY, '{not json')
    expect(readSilences(NOW)).toEqual({})
    localStorage.setItem(TOAST_SILENCE_KEY, '7')
    expect(readSilences(NOW)).toEqual({})
    localStorage.setItem(TOAST_SILENCE_KEY, 'null')
    expect(readSilences(NOW)).toEqual({})
  })

  it('drops the ones that have ended or are malformed', () => {
    const w1 = { until: NOW + MIN, types: ['taskCreated'] }
    localStorage.setItem(TOAST_SILENCE_KEY, JSON.stringify({
      '*': { until: NOW - 1, types: [] }, w1, w2: { until: NOW, types: [] }, w3: NOW + MIN, w4: { until: NOW + MIN }, w5: null,
    }))
    expect(readSilences(NOW)).toEqual({ w1 })
  })

  it('silences every kind in every workspace for the account, and for toasts with none', () => {
    expect(silenceToasts('', 15, undefined, NOW)).toBe(NOW + 15 * MIN)
    expect(silenceOf('', NOW)).toEqual({ until: NOW + 15 * MIN, types: ALL_SILENCE_TYPES })
    expect(isToastSilenced(reply('w9'), NOW)).toBe(true)
    expect(isToastSilenced({ kind: 'failed', workspaceId: '' }, NOW)).toBe(true)
    expect(isToastSilenced(reply('w9'), NOW + 15 * MIN)).toBe(false)
  })

  it('holds back only the kinds picked', () => {
    silenceToasts('', 60, ['taskReceivedMessage', 'agentConnection'], NOW)
    expect(isToastSilenced({ kind: 'reply', workspaceId: 'w1' }, NOW)).toBe(true)
    expect(isToastSilenced({ kind: 'notice', workspaceId: 'w1' }, NOW)).toBe(true)
    expect(isToastSilenced({ kind: 'disconnected', workspaceId: 'w1' }, NOW)).toBe(true)
    expect(isToastSilenced({ kind: 'status', workspaceId: 'w1' }, NOW)).toBe(false)
    expect(isToastSilenced({ kind: 'permission', workspaceId: 'w1' }, NOW)).toBe(false)
    expect(isToastSilenced({ kind: 'created', workspaceId: 'w1' }, NOW)).toBe(false)
  })

  it('never holds back a kind it does not know, or no toast', () => {
    silenceToasts('', 60, ALL_SILENCE_TYPES, NOW)
    expect(isToastSilenced({ kind: 'something-new', workspaceId: 'w1' }, NOW)).toBe(false)
    expect(isToastSilenced(null, NOW)).toBe(false)
  })

  it('silences one workspace and no other, nor the account', () => {
    silenceToasts('w1', 60, ['agentNeedsInput'], NOW)
    expect(isToastSilenced({ kind: 'permission', workspaceId: 'w1' }, NOW)).toBe(true)
    expect(isToastSilenced({ kind: 'reply', workspaceId: 'w1' }, NOW)).toBe(false)
    expect(isToastSilenced({ kind: 'permission', workspaceId: 'w2' }, NOW)).toBe(false)
    expect(isToastSilenced({ kind: 'failed', workspaceId: '' }, NOW)).toBe(false)
    expect(silenceOf('', NOW)).toBeNull()
    expect(silenceOf(undefined, NOW)).toBeNull()
    expect(silenceOf('w1', NOW).until).toBe(NOW + 60 * MIN)
  })

  it('keeps the others when one is set or ended, and forgets the expired on the way', () => {
    localStorage.setItem(TOAST_SILENCE_KEY, JSON.stringify({ old: { until: NOW - 1, types: [] } }))
    silenceToasts('w1', 30, ['taskCreated'], NOW)
    silenceToasts('', 60, undefined, NOW)
    unsilenceToasts('', NOW)
    expect(JSON.parse(localStorage.getItem(TOAST_SILENCE_KEY))).toEqual({ w1: { until: NOW + 30 * MIN, types: ['taskCreated'] } })
    unsilenceToasts('w1', NOW)
    expect(readSilences(NOW)).toEqual({})
  })

  it('reads and writes the storage it is given, and survives one that refuses a write', () => {
    const store = new Map()
    const storage = { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, v) }
    silenceToasts('w1', 15, undefined, NOW, storage)
    expect(isToastSilenced(reply(), NOW, storage)).toBe(true)
    expect(localStorage.getItem(TOAST_SILENCE_KEY)).toBeNull()
    const full = { getItem: () => null, setItem: () => { throw new Error('QuotaExceededError') } }
    expect(() => silenceToasts('w1', 15, undefined, NOW, full)).not.toThrow()
    expect(() => unsilenceToasts('w1', NOW, full)).not.toThrow()
    expect(silenceOf('w1', NOW, full)).toBeNull()
  })

  it('knows the kind of every toast the stream raises', () => {
    silenceToasts('', 60, ALL_SILENCE_TYPES, NOW)
    const task = { id: 't1', workspaceId: 'w1', title: 'T' }
    const toasts = [
      toastFor({ type: 'session.updated', payload: { status: 'failed', error: 'no binary' } }),
      toastFor({ type: 'task.status', payload: { taskId: 't1', workspaceId: 'w1', from: 'ongoing', to: 'completed' } }),
      toastFor({ type: 'task.created', payload: { ...task, parentId: 'p' } }),
      toastFor({ type: 'task.created', payload: { ...task, createdBy: 'agent' } }),
      toastFor({ type: 'reply.received', payload: { ...task, messages: [{ sender: 'agent', metadata: { type: 'permission_request', toolName: 'Bash' } }] } }),
      toastFor({ type: 'reply.received', payload: { ...task, messages: [{ sender: 'agent', text: 'hello' }] } }),
    ]
    const notify = vi.fn()
    vi.useFakeTimers()
    const presence = createPresenceToasts({ notify, wasConnected: (id) => id === 'w1', graceMs: 1 })
    presence({ workspaceId: 'w1', connected: false })
    presence({ workspaceId: 'w2', connected: true })
    vi.advanceTimersByTime(1)
    toasts.push(...notify.mock.calls.map(([t]) => t))
    expect(toasts.map((t) => t.kind)).toEqual(['failed', 'status', 'scheduled', 'created', 'permission', 'reply', 'connected', 'disconnected'])
    for (const toast of toasts) expect(isToastSilenced(toast, NOW), toast.kind).toBe(true)
  })
})

describe('useToastSilence', () => {
  it('reads the scope, silences and resumes it, and turns off by itself when the time is up', async () => {
    vi.useFakeTimers({ now: NOW })
    const { current, silence, resume, stop } = useToastSilence(() => 'w1')
    expect(current.value).toBeNull()
    silence(15, ['taskCreated'])
    expect(current.value).toEqual({ until: NOW + 15 * MIN, types: ['taskCreated'] })
    expect(isToastSilenced({ kind: 'created', workspaceId: 'w1' })).toBe(true)
    await vi.advanceTimersByTimeAsync(15 * MIN)
    expect(current.value).toBeNull()
    silence(30)
    resume()
    expect(current.value).toBeNull()
    expect(isToastSilenced(reply())).toBe(false)
    silence(30)
    stop()
    await vi.advanceTimersByTimeAsync(30 * MIN)
    // Stopped: nothing re-read it.
    expect(current.value.until).toBe(NOW + 45 * MIN)
  })

  it('is the account\'s scope with no workspace given', () => {
    silenceToasts('', 15)
    const { current, stop } = useToastSilence()
    expect(current.value.until).toBeGreaterThan(Date.now())
    stop()
  })
})

describe('the ToastSilence control', () => {
  let app

  async function mount(props) {
    const el = document.createElement('div')
    document.body.appendChild(el)
    const workspaceId = ref(props.workspaceId)
    app = createApp({ render: () => h(ToastSilence, workspaceId.value === undefined ? {} : { workspaceId: workspaceId.value }) })
    app.mount(el)
    await nextTick()
    const q = (t) => el.querySelector(`[data-test=${t}]`)
    return { el, q, workspaceId }
  }
  const toggle = async (q, type) => {
    q(`toast-silence-type-${type}`).querySelector('[role=switch]').click()
    await nextTick()
  }

  beforeEach(() => {
    document.body.innerHTML = ''
    timeFormat.value = '24h'
  })
  afterEach(() => {
    app?.unmount()
    timeFormat.value = 'browser'
  })

  it('silences every kind for the account for the picked time, says until when, and turns back on', async () => {
    vi.useFakeTimers({ now: new Date(2026, 11, 14, 10, 0) })
    const { q, el } = await mount({})
    expect(q('account-toast-silence')).not.toBeNull()
    expect(el.textContent).toContain('every workspace')
    const hour = [...el.querySelectorAll('input[type=radio]')].find((i) => i.value === '60')
    hour.checked = true
    hour.dispatchEvent(new Event('change'))
    await nextTick()
    q('toast-silence-start').click()
    await nextTick()
    expect(q('toast-silence-until').textContent).toMatch(/All toasts\s+silenced until 11:00/)
    expect(isToastSilenced(reply('any'))).toBe(true)
    q('toast-silence-resume').click()
    await nextTick()
    expect(q('toast-silence-until')).toBeNull()
    expect(isToastSilenced(reply('any'))).toBe(false)
  })

  it('silences only the kinds left on, names them, and needs one on', async () => {
    const { q } = await mount({ workspaceId: 'w1' })
    expect(q('workspace-toast-silence')).not.toBeNull()
    for (const type of ['taskCreated', 'taskStatusUpdated', 'agentNeedsInput', 'agentConnection']) await toggle(q, type)
    await toggle(q, 'taskReceivedMessage')
    expect(q('toast-silence-start').disabled).toBe(true)
    await toggle(q, 'taskReceivedMessage')
    await toggle(q, 'agentNeedsInput')
    q('toast-silence-start').click()
    await nextTick()
    expect(q('toast-silence-until').textContent).toContain('New Message, Agent Needs You')
    expect(isToastSilenced(reply('w1'))).toBe(true)
    expect(isToastSilenced({ kind: 'status', workspaceId: 'w1' })).toBe(false)
    expect(isToastSilenced(reply('w2'))).toBe(false)
  })

  it('names the weekday when it ends on another day, and clears itself at the end', async () => {
    vi.useFakeTimers({ now: new Date(2026, 11, 14, 23, 30) })
    const { q } = await mount({ workspaceId: 'w1' })
    q('toast-silence-start').click()
    await nextTick()
    // 30 minutes, the default, ends at midnight: the next day.
    expect(q('toast-silence-until').textContent).toMatch(/Tue,? 00:00/)
    await vi.advanceTimersByTimeAsync(30 * MIN)
    expect(q('toast-silence-until')).toBeNull()
  })

  it('shows the workspace it is moved to', async () => {
    silenceToasts('w2', 15)
    const { q, workspaceId, el } = await mount({ workspaceId: 'w1' })
    expect(el.textContent).toContain('this workspace')
    expect(q('toast-silence-until')).toBeNull()
    workspaceId.value = 'w2'
    await nextTick()
    await nextTick()
    expect(q('toast-silence-until')).not.toBeNull()
  })
})
