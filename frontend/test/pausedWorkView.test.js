// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The page an account's admins start the paused work of people who left from:
 * who made each thing and since when it waits, one or all of it started, and
 * what the server said when it did not.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createPinia } from 'pinia'

const fetchPausedTasks = vi.fn()
const startPausedTasks = vi.fn()
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchPausedTasks: (...a) => fetchPausedTasks(...a),
  startPausedTasks: (...a) => startPausedTasks(...a),
}))

const { default: PausedWorkView } = await import('../src/views/PausedWorkView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { useToasts } = await import('../src/composables/useToasts')

const nobody = { id: '', name: '', email: '' }
const bo = { id: 'u1', name: 'Bo', email: 'bo@example.com' }
const ann = { id: 'u2', name: '', email: 'ann@example.com' }
const task = (id, extra) => ({
  id, workspaceId: 'w1', title: `Task ${id}`, createdAt: '2026-12-01T09:00:00Z', pausedAt: new Date(Date.now() - 3600e3).toISOString(),
  madeBy: bo, changedBy: bo, ...extra,
})

const settled = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); await nextTick() }
const toasts = () => useToasts().toasts.value.map((t) => t.message)
let app, el
async function mount() {
  el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  app = createApp({ render: () => h(PausedWorkView) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = [{ id: 'w1', name: 'ops' }]
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()) })
  app.mount(el)
  await settled()
}
const serve = (...tasks) => fetchPausedTasks.mockResolvedValue({ tasks, total: tasks.length })
const rows = () => [...el.querySelectorAll('[data-test=paused-task]')].map((r) => r.textContent.replace(/\s+/g, ' ').trim())
const button = (name) => el.querySelector(`[data-test=${name}]`)

beforeEach(() => {
  fetchPausedTasks.mockReset()
  startPausedTasks.mockReset()
  useToasts().toasts.value = []
})
afterEach(() => {
  app.unmount()
  document.body.innerHTML = ''
})

describe('Paused work', () => {
  it('says what waits, where, whose it was and since when', async () => {
    serve(
      task('t1', { cronSchedule: '0 9 * * *' }),
      task('t2', { workspaceId: 'gone', changedBy: ann }),
      task('t3', { madeBy: nobody, changedBy: { id: 'u9', name: '', email: '' } }),
      task('t4', { changedBy: nobody }),
    )
    await mount()
    expect(rows()[0]).toMatch(/^Task t1 ?Schedule, .+, in ops ?Made by Bo · paused 1h ago ?Start again$/)
    expect(rows()[1]).toContain('Made by Bo, last changed by ann@example.com')
    expect(rows()[1]).toContain('Task not begun in a workspace')
    expect(rows()[2]).toContain('Last changed by somebody whose account was deleted')
    expect(rows()[3]).toContain('Made by Bo · paused')
    expect(el.querySelector('a').getAttribute('href')).toBe('/workspaces/w1/tasks/t1')
    expect(el.querySelector('[data-test="paused-notes"]').textContent).toContain('in an archived workspace is listed here once you unarchive')
  })

  it('starts one, and drops it', async () => {
    serve(task('t1'), task('t2'))
    await mount()
    startPausedTasks.mockResolvedValue({ started: ['t1'] })
    serve(task('t2'))
    button('start-again').click()
    await settled()
    expect(startPausedTasks).toHaveBeenCalledWith({ taskIds: ['t1'] })
    expect(toasts()).toEqual(['Started again: Task t1'])
    expect(rows()).toHaveLength(1)
    // One is started by its own button.
    expect(button('start-all')).toBeNull()
  })

  it('starts all, those past the list too', async () => {
    fetchPausedTasks.mockResolvedValue({ tasks: [task('t1'), task('t2')], total: 600 })
    await mount()
    expect(button('start-all').textContent.trim()).toBe('Start all 600')
    expect(button('paused-more').textContent).toContain('The 2 longest paused of 600.')
    startPausedTasks.mockResolvedValue({ started: ['t1', 't2'] })
    serve()
    button('start-all').click()
    await nextTick()
    expect(button('start-all').disabled).toBe(true)
    await settled()
    expect(startPausedTasks).toHaveBeenCalledWith({ all: true })
    expect(toasts()).toEqual(['Started 2 again'])
    expect(button('paused-empty').textContent.trim()).toBe('Nothing is paused.')
  })

  it('says when somebody was faster, and when it failed', async () => {
    serve(task('t1'))
    await mount()
    startPausedTasks.mockResolvedValueOnce({ started: [] })
    button('start-again').click()
    await settled()
    startPausedTasks.mockRejectedValueOnce(new Error('no database'))
    button('start-again').click()
    await settled()
    expect(toasts()).toEqual(['Somebody started it already', 'no database'])
    expect(button('start-again').disabled).toBe(false)
  })

  it('says why it cannot be read', async () => {
    fetchPausedTasks.mockRejectedValue(Object.assign(new Error('only an admin of this account can do this'), { status: 403 }))
    await mount()
    expect(button('paused-error').textContent).toBe('only an admin of this account can do this')
  })

  it('waits for a server that is away', async () => {
    fetchPausedTasks.mockRejectedValue(Object.assign(new Error('away'), { status: 503 }))
    await mount()
    expect(el.textContent).toContain('The server is not available right now')
  })
})
