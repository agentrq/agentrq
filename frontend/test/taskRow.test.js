// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The rows a person's lists and sidebar share with a team's: a task's own row,
 * what it says of its age and whose it is, and the sidebar's two, with the
 * parts only one of the two gives them.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'
import ItemPicker from '../src/components/ItemPicker.vue'
import SidebarTaskRow from '../src/components/SidebarTaskRow.vue'
import SidebarWorkspaceRow from '../src/components/SidebarWorkspaceRow.vue'
import TaskRow from '../src/components/TaskRow.vue'
import { fetchTaskCounts, fetchTasks } from '../src/api'

let app
function mount(component, props = {}, slots = {}) {
  app?.unmount()
  document.body.innerHTML = ''
  const el = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => h(component, props, slots) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots: s, attrs }) => () => h('a', { ...attrs, href: String(p.to) }, s.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  return el
}
afterEach(() => { app?.unmount(); app = null; document.body.innerHTML = ''; vi.useRealTimers(); vi.unstubAllGlobals() })
const text = (n) => n.textContent.replace(/\s+/g, ' ').trim()

describe('a task\'s row', () => {
  const NOW = new Date('2026-12-30T12:00:00Z')
  const made = (minutes, more = {}) => ({ id: 't1', title: 'Ship it', status: 'ongoing', assignee: 'agent', createdAt: new Date(NOW - minutes * 60000).toISOString(), ...more })
  const says = (task, props) => text(mount(TaskRow, { task, ...props }).querySelector('.tabular-nums'))

  it('says how long ago the task was made, in fewer letters on a phone', () => {
    vi.useFakeTimers({ now: NOW })
    for (const [minutes, wide, narrow] of [[0, 'Just now', 'now'], [5, '5m ago', '5m'], [180, '3h ago', '3h'], [3 * 1440, '3d ago', '3d']]) {
      expect(says(made(minutes), { wide: true })).toBe(wide)
      expect(says(made(minutes), { narrow: true })).toBe(narrow)
    }
    const day = (d) => new Date(d).toLocaleDateString([], { month: 'short', day: 'numeric' })
    const old = made(8 * 1440)
    expect(says(old, { wide: true })).toBe(day(old.createdAt))
    const nightly = made(5, { status: 'cron', cronSchedule: '0 0 * * *' })
    expect(says(nightly, { wide: true })).toBe(day(nightly.createdAt))
    expect([says(made(0, { createdAt: undefined })), says(made(0, { createdAt: 'soon' }))]).toEqual(['', ''])
  })

  it('keeps room for its buttons before the pointer is on it, so that an Allow never moves from under it', () => {
    const el = mount(TaskRow, { task: made(5), wide: true, actions: [{ key: 'edit' }, { key: 'delete' }] }, { answer: () => h('button', 'Allow') })
    const buttons = el.querySelector('[title="Delete Task"]').parentElement
    expect(buttons.className).toContain('opacity-0')
    expect(buttons.className).not.toMatch(/\bhidden\b/)
  })

  it('names a teammate where there is room, and shows their face where there is not', () => {
    const owner = { userId: 'U1', name: 'Sam' }
    expect(text(mount(TaskRow, { task: made(5), owner, wide: true }).querySelector('[data-test=task-owner]'))).toContain('Sam')
    expect(text(mount(TaskRow, { task: made(5), owner }).querySelector('[data-test=task-owner]'))).toBe('S')
    expect(mount(TaskRow, { task: made(5) }).querySelector('[data-test=task-owner]')).toBe(null)
  })

  const place = (props) => mount(TaskRow, { task: made(5), ...props }).querySelector('[data-test=task-workspace], [data-test=task-fork]')
  const marked = (n) => [n.dataset.test, text(n), !!n.querySelector('svg circle')]

  it('says its workspace under the title on a phone, and in its own column on a wide list, a fork marked', () => {
    expect(marked(place({ workspace: 'ops' }))).toEqual(['task-workspace', 'ops', false])
    expect(marked(place({ workspace: 'ops-one', fork: 'ops-one' }))).toEqual(['task-workspace', 'ops-one', true])
    expect(place({ workspace: 'ops', wide: true }).className).toContain('w-40')
    expect(marked(place({ workspace: 'ops-one', fork: 'ops-one', wide: true }))).toEqual(['task-workspace', 'ops-one', true])
  })

  it('names the fork on its parent\'s list, and draws who the task is on', () => {
    expect(marked(place({ fork: 'one' }))).toEqual(['task-fork', 'one', true])
    expect(marked(place({ fork: 'one', wide: true }))).toEqual(['task-fork', 'one', true])
    expect(place({ wide: true })).toBe(null)
    const on = (assignee) => mount(TaskRow, { task: made(5, { assignee }), wide: true }).querySelector('[data-test=task-assignee]')
    expect([on('agent').title, !!on('agent').querySelector('rect')]).toEqual(['Agent', true])
    expect([on('human').title, !!on('human').querySelector('rect')]).toEqual(['Human', false])
  })
})

describe('the sidebar\'s rows', () => {
  it('a workspace\'s has room for what a team puts at its end, with a menu or without', () => {
    const end = () => h('i', 'S A K')
    expect(mount(SidebarWorkspaceRow, { to: '/a', name: 'ops' }, { end }).querySelector('i').parentElement.className).not.toContain('max-md:mr-5')
    expect(mount(SidebarWorkspaceRow, { to: '/a', name: 'ops' }, { end, menu: () => h('b') }).querySelector('i').parentElement.className).toContain('max-md:mr-5')
  })

  it('a task\'s counts what is queued, and is lit while open', () => {
    const el = mount(SidebarTaskRow, { to: '/a', task: 'Ship it', name: 'one', queued: 3, open: true })
    expect(text(el.querySelector('[data-test=sidebar-queued]'))).toBe('3')
    expect(el.querySelector('a').parentElement.className).toContain('font-medium')
    expect(mount(SidebarTaskRow, { to: '/a', label: 'one' }, { menu: () => h('b') }).querySelector('a').parentElement.className).toContain('pr-12')
  })
})

describe('a picker', () => {
  const items = [{ value: 'a', label: 'ops', detail: 'Ship it' }, { value: 'b', label: 'web' }]
  const open = async (props) => {
    const el = mount(ItemPicker, { items, modelValue: 'a', dataTest: 'pick', ...props }, { default: () => h('svg', { 'data-test': 'icon' }) })
    el.querySelector('[data-test=pick]').click()
    await new Promise((r) => setTimeout(r, 10))
    return el
  }

  it('says what goes with an item, the whole of it when it is cut', async () => {
    await open()
    const [label, detail] = ['label', 'detail'].map((part) => document.querySelector(`[data-test=picker-option-${part}]`))
    for (const [n, cut] of [[label, true], [detail, true]]) {
      Object.defineProperty(n, 'scrollWidth', { value: cut ? 90 : 10 })
      n.dispatchEvent(new MouseEvent('mouseenter'))
    }
    expect([label.title, detail.title]).toEqual(['ops', 'Ship it'])
    expect(document.querySelectorAll('[data-test=picker-option-detail]')).toHaveLength(1)
  })

  it('opens below its button, and above it among a composer\'s tools, as the menus beside it do', async () => {
    const edges = async (props) => {
      const el = mount(ItemPicker, { items, modelValue: 'a', dataTest: 'pick', ...props }, { default: () => h('svg') })
      const button = el.querySelector('[data-test=pick]')
      button.getBoundingClientRect = () => ({ left: 20, right: 48, top: 400, bottom: 428, width: 28, height: 28 })
      button.click()
      await new Promise((r) => setTimeout(r, 10))
      const { top, bottom } = document.querySelector('[data-test=pick-menu]').style
      return [top === 'auto', bottom === 'auto']
    }
    expect(await edges({})).toEqual([false, true])
    expect(await edges({ tool: true })).toEqual([true, false])
  })

  it('is a field, or only an icon among a composer\'s tools', async () => {
    let button = (await open({ block: true, icon: 'M0 0' })).querySelector('[data-test=pick]')
    expect([text(button), button.className.includes('h-9'), button.querySelector('[data-test=icon]')]).toEqual(['ops', true, null])
    button = (await open({ tool: true })).querySelector('[data-test=pick]')
    expect([text(button), !!button.querySelector('[data-test=icon]'), button.className.includes('bg-gray-100')]).toEqual(['', true, true])
    button = (await open({ tool: true, chosen: true })).querySelector('[data-test=pick]')
    expect(button.className).toContain('bg-gray-900')
  })
})

describe('the task list API', () => {
  it('asks for the forks\' tasks only when told to', async () => {
    const fetch = vi.fn(async () => new Response('{}'))
    vi.stubGlobal('fetch', fetch)
    await fetchTasks('p1')
    await fetchTasks('p1', { withForks: true })
    await fetchTaskCounts('p1')
    await fetchTaskCounts('p1', { withForks: true })
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([
      '/api/v1/workspaces/p1/tasks?limit=10', '/api/v1/workspaces/p1/tasks?limit=10&withForks=true',
      '/api/v1/workspaces/p1/tasks/counts', '/api/v1/workspaces/p1/tasks/counts?withForks=true',
    ])
  })
})
