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
const fetchPausedWork = vi.fn()
const startPausedWork = vi.fn()
const rotateHookToken = vi.fn()
const removeWorkspaceSlackChannel = vi.fn()
const push = vi.fn()
// An add-on with a part of the page (addons.js's pausedWorkParts).
vi.mock('../src/addons', async (importOriginal) => {
  const { computed, h } = await import('vue')
  const Part = { render: () => h('p', { 'data-test': 'add-on-part' }, 'Teams') }
  return { ...(await importOriginal()), useAddOns: () => computed(() => [{ name: 'teams', pausedWorkParts: [Part] }]) }
})
vi.mock('vue-router', async (importOriginal) => ({ ...(await importOriginal()), useRouter: () => ({ push }) }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchPausedTasks: (...a) => fetchPausedTasks(...a),
  startPausedTasks: (...a) => startPausedTasks(...a),
  fetchPausedWork: (...a) => fetchPausedWork(...a),
  startPausedWork: (...a) => startPausedWork(...a),
  rotateHookToken: (...a) => rotateHookToken(...a),
  removeWorkspaceSlackChannel: (...a) => removeWorkspaceSlackChannel(...a),
}))

const { default: PausedWorkView } = await import('../src/views/PausedWorkView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { useToasts } = await import('../src/composables/useToasts')
const { startPageAccount } = await import('../src/utils/pageAccount')
const { takeTokenUrl } = await import('../src/utils/hooks')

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
const rows = () => section('tasks')
const button = (name) => el.querySelector(`[data-test=${name}]`)

const nothing = { paused: [], total: 0, agentMade: [], hooks: [], slackChannels: [] }
const serveWork = (work) => fetchPausedWork.mockResolvedValue({ ...nothing, total: work.paused?.length ?? 0, ...work })
const section = (key) => [...el.querySelectorAll(`[data-test=row-${key}]`)].map((r) => r.textContent.replace(/\s+/g, ' ').trim())

beforeEach(() => {
  for (const mock of [fetchPausedTasks, startPausedTasks, fetchPausedWork, startPausedWork, rotateHookToken, removeWorkspaceSlackChannel, push]) mock.mockReset()
  serveWork({})
  startPageAccount('')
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

const trigger = (id, extra) => ({
  id, kind: 'trigger', title: `Trigger ${id}`, workspaceId: 'w1', eventId: 'e1', eventName: 'build_done',
  pausedAt: new Date(Date.now() - 3600e3).toISOString(), madeBy: bo, changedBy: bo, ...extra,
})
const step = (id, extra) => trigger(id, { kind: 'step', title: `Step ${id}`, workflowId: 'f1', workflowName: 'release', ...extra })
const link = (row) => el.querySelectorAll('[data-test=row-triggers] a')[row].getAttribute('href')
const modalButton = (name) => [...document.body.querySelectorAll('button')].find((b) => b.textContent.trim() === name && !b.closest('[data-test^=row-]'))

describe('Paused triggers and steps', () => {
  it('says what sets each off, where, and whose it was', async () => {
    serve()
    serveWork({ paused: [trigger('g1'), step('s1', { changedBy: ann }), trigger('g2', { workspaceId: '', eventName: '' }), step('s2', { workflowName: '' })] })
    await mount()
    const rows = section('triggers')
    expect(rows[0]).toMatch(/^Trigger g1 ?Trigger on build_done, in ops ?Made by Bo · paused 1h ago ?Start again$/)
    expect(rows[1]).toContain('Step of release on build_done, in ops')
    expect(rows[1]).toContain('Made by Bo, last changed by ann@example.com')
    expect(rows[2]).toContain('Trigger on a deleted eventMade by Bo')
    expect(rows[3]).toContain('Step of a deleted workflow on build_done')
    expect([link(0), link(1)]).toEqual(['/events/e1', '/workflows/f1'])
    expect(button('paused-empty')).toBeNull()
  })

  it('starts a trigger or a step by itself', async () => {
    serve()
    serveWork({ paused: [trigger('g1'), step('s1')] })
    await mount()
    startPausedWork.mockResolvedValue({ started: ['g1'] })
    const buttons = () => el.querySelectorAll('[data-test=row-triggers] [data-test=start-again]')
    buttons()[0].click()
    await settled()
    buttons()[1].click()
    await settled()
    expect(startPausedWork.mock.calls).toEqual([[{ triggerIds: ['g1'] }], [{ stepIds: ['s1'] }]])
    expect(toasts()).toEqual(['Started again: Trigger g1', 'Started again: Step s1'])
    expect(startPausedTasks).not.toHaveBeenCalled()
  })

  it('starts everything that waits with one button', async () => {
    serve(task('t1'))
    serveWork({ paused: [trigger('g1')] })
    await mount()
    expect(button('start-all').textContent.trim()).toBe('Start all 2')
    startPausedTasks.mockResolvedValue({ started: ['t1'] })
    startPausedWork.mockResolvedValue({ started: ['g1'] })
    button('start-all').click()
    await settled()
    expect(startPausedTasks).toHaveBeenCalledWith({ all: true })
    expect(startPausedWork).toHaveBeenCalledWith({ all: true })
    expect(toasts()).toEqual(['Started 2 again'])
  })

  it('asks only for what waits', async () => {
    serve()
    serveWork({ paused: [trigger('g1'), trigger('g2')] })
    await mount()
    startPausedWork.mockResolvedValue({ started: ['g1', 'g2'] })
    button('start-all').click()
    await settled()
    expect(startPausedTasks).not.toHaveBeenCalled()

    serve(task('t1'), task('t2'))
    serveWork({})
    startPausedTasks.mockResolvedValue({ started: [] })
    button('start-all').click()
    await settled()
    startPausedWork.mockClear()
    startPausedTasks.mockResolvedValue({ started: ['t1', 't2'] })
    button('start-all').click()
    await settled()
    expect(startPausedWork).not.toHaveBeenCalled()
  })

  it('lists what an agent made, with no button', async () => {
    serve()
    serveWork({
      agentMade: [trigger('g1', { pausedAt: undefined }), step('s1', { pausedAt: undefined }),
        { id: 't7', kind: 'schedule', title: 'nightly', workspaceId: 'w1', cronSchedule: '0 9 * * *' }],
    })
    await mount()
    const rows = section('agent')
    expect(rows[0]).toContain('Trigger on build_done, in ops · made by an agent')
    expect(rows[2]).toMatch(/Schedule, .+, in ops · made by an agent$/)
    expect(el.querySelectorAll('[data-test=row-agent] button')).toHaveLength(0)
    expect([...el.querySelectorAll('[data-test=row-agent] a')].map((a) => a.getAttribute('href')))
      .toEqual(['/events/e1', '/workflows/f1', '/workspaces/w1/tasks/t7'])
    expect(button('paused-empty').textContent.trim()).toBe('Nothing is paused.')
  })
})

describe('What somebody who left may still reach', () => {
  const hooks = [{ id: 'h1', name: 'ci', enabled: true }, { id: 'h2', name: 'old', enabled: false }]
  const slackChannels = [{ workspaceId: 'w1', name: 'eng' }]

  it('lets the owner give an address a new secret, shown on its own page', async () => {
    serve()
    serveWork({ hooks, slackChannels })
    await mount()
    expect(section('hooks')).toEqual([expect.stringMatching(/^ci ?New secret$/), expect.stringMatching(/^old ?Turned off ?New secret$/)])
    el.querySelector('[data-test=new-secret]').click()
    await settled()
    expect(rotateHookToken).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('The address of ci stops working at once.')
    rotateHookToken.mockResolvedValue({ urlWithToken: 'https://x/h1?token=t' })
    modalButton('New secret').click()
    await settled()
    expect(rotateHookToken).toHaveBeenCalledWith('h1')
    expect(takeTokenUrl('h1')).toBe('https://x/h1?token=t')
    expect(push).toHaveBeenCalledWith('/events/hooks/h1')
  })

  it('says when a new secret failed, and stays', async () => {
    serve()
    serveWork({ hooks })
    await mount()
    el.querySelector('[data-test=new-secret]').click()
    await settled()
    rotateHookToken.mockRejectedValue(new Error('no database'))
    modalButton('New secret').click()
    await settled()
    expect(toasts()).toEqual(['no database'])
    expect(push).not.toHaveBeenCalled()
  })

  it('lets the owner disconnect a channel', async () => {
    serve()
    serveWork({ slackChannels })
    await mount()
    expect(section('slack')[0]).toMatch(/^#eng ?Connected to ops ?Disconnect$/)
    el.querySelector('[data-test=disconnect]').click()
    await settled()
    expect(document.body.textContent).toContain('#eng stops reaching ops.')
    removeWorkspaceSlackChannel.mockResolvedValue(true)
    serveWork({})
    modalButton('Disconnect').click()
    await settled()
    expect(removeWorkspaceSlackChannel).toHaveBeenCalledWith('w1')
    expect(toasts()).toEqual(['Disconnected #eng'])
    expect(section('slack')).toEqual([])
  })

  it('changes nothing when the question is cancelled', async () => {
    serve()
    serveWork({ hooks: [hooks[0]], slackChannels })
    await mount()
    for (const ask of ['new-secret', 'disconnect']) {
      el.querySelector(`[data-test=${ask}]`).click()
      await settled()
      modalButton('Cancel').click()
      await settled()
    }
    expect(rotateHookToken).not.toHaveBeenCalled()
    expect(removeWorkspaceSlackChannel).not.toHaveBeenCalled()
  })

  it('says when the triggers are more than those listed', async () => {
    serve()
    serveWork({ paused: [{ id: 'a1', kind: 'trigger', title: 't', eventId: 'e1', pausedAt: new Date().toISOString(), madeBy: { id: 'u1', name: 'Bo' }, changedBy: { id: 'u1', name: 'Bo' } }], total: 700 })
    await mount()
    expect(el.querySelector('[data-test=paused-more]').textContent).toBe('1 of 700 are listed.')
    expect(el.textContent).toContain('Start all 700')
  })

  it('tells an admin that the owner changes them', async () => {
    startPageAccount('acc1')
    serve()
    serveWork({ hooks: [hooks[0]], slackChannels })
    await mount()
    expect(el.querySelector('[data-test=new-secret]')).toBeNull()
    expect(el.querySelector('[data-test=disconnect]')).toBeNull()
    expect([...el.querySelectorAll('[data-test=owner-only]')].map((p) => p.textContent.trim()))
      .toEqual(["The account's owner can give it a new secret.", "The account's owner can disconnect it."])
  })
})

describe("An add-on's part", () => {
  it('is drawn at the end of the page', async () => {
    serve()
    await mount()
    expect(button('add-on-part').textContent).toBe('Teams')
  })
})
