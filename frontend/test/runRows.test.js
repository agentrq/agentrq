// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A Runs tab's list, the status icon it draws each status with, and what it
 * lists: an event's or a workflow's tasks, an add-on's items, a hook's
 * requests.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'

import RunRows from '../src/components/RunRows.vue'
import RunStatusIcon from '../src/components/RunStatusIcon.vue'
import { GLYPHS, SIZES, runGlyph } from '../src/utils/runGlyphs'
import { REQUEST_STATUSES, TASK_RUN_STATUSES, fullTime, madeStatuses, requestRow, taskRunRow } from '../src/utils/runRows'
import { isTypingTarget } from '../src/composables/useKeyboardShortcuts'

const q = (el, test) => el.querySelector(`[data-test="${test}"]`)
const qa = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)]

let apps = []
afterEach(() => {
  apps.forEach((a) => a.unmount())
  apps = []
  document.body.innerHTML = ''
  vi.useRealTimers()
})

function mount(component, props, slots = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(component, props, slots) })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots: s, attrs }) => () => h('a', { ...attrs, href: p.to }, s.default?.()) })
  app.mount(el)
  apps.push(app)
  return el
}

const at = (minutesAgo) => new Date(Date.now() - minutesAgo * 60_000).toISOString()

describe('the run status icon', () => {
  it('draws every mark at every size, on a diamond, named, in a task colour', () => {
    for (const glyph of GLYPHS) {
      for (const size of SIZES) {
        const el = mount(RunStatusIcon, { glyph, label: glyph, size })
        const svg = q(el, 'status-icon')
        expect(svg.getAttribute('viewBox')).toBe(`0 0 ${size} ${size}`)
        expect(svg.getAttribute('aria-label')).toBe(glyph)
        expect(svg.querySelector('title').textContent).toBe(glyph)
        // Every frame is a diamond about the icon's centre.
        expect(svg.querySelector('path').getAttribute('d')).toMatch(new RegExp(`^M${size / 2} `))
      }
    }
    // Solid marks cut theirs out with a mask of their own.
    const done = mount(RunStatusIcon, { glyph: 'done', label: 'Done' })
    const mask = done.querySelector('mask')
    expect(done.querySelector('g[mask]').getAttribute('mask')).toBe(`url(#${mask.id})`)
    expect(q(done, 'status-icon').getAttribute('class')).toContain('text-green-500')
    expect(q(mount(RunStatusIcon, { glyph: 'stuck', label: 'Failed' }), 'status-icon').getAttribute('class')).toContain('text-red-500')
    // The running core breathes, unless less motion was asked for.
    expect(q(mount(RunStatusIcon, { glyph: 'running', label: 'Ongoing' }), 'status-run').getAttribute('class')).toContain('motion-safe:animate-[run-breathe')
  })

  it('draws a mark it does not know as waiting, in grey, at 14px for a size it has no master for', () => {
    const el = mount(RunStatusIcon, { glyph: 'weird', label: 'weird', size: 20 })
    const svg = q(el, 'status-icon')
    expect(svg.getAttribute('viewBox')).toBe('0 0 14 14')
    expect(svg.getAttribute('class')).toContain('text-gray-400')
    expect(svg.querySelectorAll('path')).toHaveLength(1)
    expect(runGlyph('running', 13)).toEqual(runGlyph('running', 14))
  })
})

describe('what a Runs tab lists', () => {
  it('orders a task’s statuses as the issue list, Done and Rejected folded', () => {
    expect(TASK_RUN_STATUSES.map((s) => s.label)).toEqual(['Not started', 'Ongoing', 'Blocked', 'Done', 'Rejected', 'Scheduled', 'Paused'])
    expect(TASK_RUN_STATUSES.filter((s) => s.folded).map((s) => s.value)).toEqual(['completed', 'rejected'])
    expect(TASK_RUN_STATUSES.map((s) => s.glyph)).toEqual(['waiting', 'running', 'stuck', 'done', 'refused', 'scheduled', 'waiting'])
    expect(taskRunRow({ id: 'k1', workspaceId: 'w1', status: 'ongoing', title: 'T', createdAt: 'x' }, 'backend'))
      .toEqual({ key: 'k1', to: '/workspaces/w1/tasks/k1', status: 'ongoing', title: 'T', place: 'backend', at: 'x' })
  })

  it('orders an add-on’s statuses as the issue list, its own last, worded by the add-on', () => {
    const source = { statusLabel: (s) => s.toUpperCase() }
    const statuses = madeStatuses(source, [{ status: 'shipped' }, { status: 'completed' }, { status: 'backlog' }, { status: 'completed' }])
    expect(statuses).toEqual([
      { value: 'backlog', label: 'BACKLOG', glyph: 'backlog', folded: false },
      { value: 'completed', label: 'COMPLETED', glyph: 'completed', folded: true },
      { value: 'shipped', label: 'SHIPPED', glyph: 'shipped', folded: false },
    ])
  })

  it('words a hook request by the events it fired, else its error, else what it is doing', () => {
    const d = { id: 'd1', status: 'published', receivedAt: 'x', durationMs: 4, replayable: false, attempts: 1 }
    expect(requestRow({ ...d, eventNames: ['a', 'b'], error: '' })).toMatchObject({ title: 'a, b', mono: true, detail: '' })
    expect(requestRow({ ...d, eventNames: ['a'], error: 'late', attempts: 2 })).toMatchObject({ title: 'a', detail: 'late · 2 attempts' })
    expect(requestRow({ ...d, status: 'rejected', eventNames: [], error: 'bad signature' })).toMatchObject({ title: 'bad signature', detail: '' })
    expect(requestRow({ ...d, status: 'duplicate', error: '' })).toMatchObject({ title: 'Seen before, so not run again', quiet: true })
    expect(requestRow({ ...d, status: 'processing', eventNames: [] }).title).toBe('Running the hook')
    expect(requestRow({ ...d, status: 'published', eventNames: [] }).title).toBe('Fired nothing')
    expect(requestRow({ ...d, eventNames: [] })).toMatchObject({ key: 'd1', status: 'published', at: 'x', durationMs: 4, replayable: false })
    expect(REQUEST_STATUSES.filter((s) => s.folded).map((s) => s.value)).toEqual(['published', 'rejected', 'ignored', 'duplicate'])
  })

  it('gives the whole moment for a tooltip', () => {
    expect(fullTime('2026-11-23T09:00:00Z')).toMatch(/2026/)
  })
})

describe('the Runs list', () => {
  const statuses = [{ value: 'ongoing', label: 'Ongoing', glyph: 'ongoing' }, { value: 'done', label: 'Done', glyph: 'completed', folded: true }]

  it('counts the times on by the minute, and stops when it goes', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
    const el = mount(RunRows, { title: 'Runs', rows: [{ key: 'a', status: 'ongoing', title: 'A', at: at(0) }], statuses })
    await nextTick()
    expect(q(el, 'run-time').textContent).toBe('now')
    vi.advanceTimersByTime(120_000)
    await nextTick()
    expect(q(el, 'run-time').textContent).toBe('2m ago')
    apps.pop().unmount()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('shows rows with no place, no link and no help; fetches more from the server', async () => {
    const more = vi.fn()
    const el = mount(RunRows, {
      title: 'Requests', rows: [{ key: 'a', status: 'ongoing', title: 'A', at: at(5) }], statuses, more: true, onMore: more,
    })
    await nextTick()
    expect(q(el, 'runs').querySelector('p')).toBeNull()
    expect(q(el, 'run-place')).toBeNull()
    expect(q(el, 'run-folded')).toBeNull()
    expect(q(el, 'run-title').tagName).toBe('SPAN')
    expect(q(el, 'run-title').hasAttribute('data-row')).toBe(false)
    q(el, 'runs-more').click()
    expect(more).toHaveBeenCalledTimes(1)
    const busy = mount(RunRows, { title: 'Requests', rows: [{ key: 'a', status: 'ongoing', title: 'A', at: at(5) }], statuses, more: true, loadingMore: true })
    await nextTick()
    expect(q(busy, 'runs-more').textContent).toContain('Loading…')
  })

  it('takes `/` only while it has a search to give it', async () => {
    const el = mount(RunRows, { title: 'Runs', rows: [], statuses }, { empty: () => h('p', 'Nothing yet') })
    await nextTick()
    expect(q(el, 'runs-empty').textContent).toBe('Nothing yet')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '/' }))
    expect(document.activeElement).toBe(document.body)
  })
})

describe('a key pressed on a control that takes no text', () => {
  it('is not typing: a tab, a box or a button lets the shortcut through', () => {
    for (const type of ['radio', 'checkbox', 'button', 'submit', 'reset', 'RADIO']) {
      expect(isTypingTarget({ tagName: 'INPUT', type })).toBe(false)
    }
    for (const type of ['text', 'search', 'number', 'email']) {
      expect(isTypingTarget({ tagName: 'INPUT', type })).toBe(true)
    }
  })
})
