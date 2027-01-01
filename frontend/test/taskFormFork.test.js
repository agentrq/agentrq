// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A workspace with forks has an agent in each, so the New Task form's fork icon
 * says which one takes the task, or that it goes to a new fork, made as it is
 * sent. What was written stays, and only that one gets it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive, ref } from 'vue'
import { createPinia } from 'pinia'

const route = reactive({ params: { id: 'p1' }, query: {} })
const push = vi.fn()
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push }) }))
vi.mock('../src/composables/useSpeechToText', () => ({
  useSpeechToText: () => ({
    isRecording: ref(false), isTranscribing: ref(false), isModelLoading: ref(false), modelProgress: ref(0),
    error: ref(null), isSupported: ref(false), toggleRecording: vi.fn(),
  }),
}))
vi.mock('../src/composables/useUntitledTaskTitles', () => ({ nameUntitledTask: vi.fn() }))

const LIST = [
  { id: 'f1', name: 'ops-one', forkOfId: 'p1', agentConnected: true, allowAllCommands: true },
  { id: 'p1', name: 'ops', agentConnected: true },
  { id: 'f2', name: 'ops-two', forkOfId: 'p1', agentConnected: false },
  { id: 'f3', name: 'ops-old', forkOfId: 'p1', archivedAt: '2026-12-01T10:00:00Z' },
  { id: 'w1', name: 'web', agentConnected: true },
]
// A new fork as the server answers it: with settings of its own.
const MADE = { id: 'f9', name: 'ops-fork001', forkOfId: 'p1', agentConnected: false, allowAllCommands: false }
const api = vi.hoisted(() => ({ forkWorkspace: vi.fn(), fetchWorkspaces: vi.fn(), createTask: vi.fn(), fetchWorkspaceSession: vi.fn(), getWorkspace: vi.fn(), getTask: vi.fn() }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchEvents: () => Promise.resolve({ events: [] }),
  fetchWorkflows: () => Promise.resolve({ workflows: [] }),
  createTask: (...a) => api.createTask(...a),
  forkWorkspace: (...a) => api.forkWorkspace(...a),
  fetchWorkspaces: (...a) => api.fetchWorkspaces(...a),
  fetchWorkspaceSession: (...a) => api.fetchWorkspaceSession(...a),
  getWorkspace: (...a) => api.getWorkspace(...a),
  getTask: (...a) => api.getTask(...a),
}))

const start = vi.hoisted(() => vi.fn())
vi.mock('../src/composables/useTaskAgentStart', () => ({ startTaskAgent: (...a) => start(...a) }))

const { default: TaskFormView } = await import('../src/views/TaskFormView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { nameUntitledTask } = await import('../src/composables/useUntitledTaskTitles')

const settle = () => new Promise((r) => setTimeout(r, 30))
let app, el
async function open(params, query = {}) {
  Object.assign(route, { params, query })
  el = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => h(TaskFormView) })
  const pinia = createPinia()
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = LIST.map((w) => ({ ...w }))
  app.provide('taskOverview', ref(new Map([['f1', { tasks: [{ id: 't1', status: 'ongoing', title: 'Fix the login page' }] }]])))
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
}
const $ = (sel) => document.querySelector(sel)
const text = (n) => n.textContent.replace(/\s+/g, ' ').trim()
const click = async (n) => { n.click(); await settle() }
async function write(body) {
  const field = el.querySelector('#taskForm textarea')
  field.value = body
  field.dispatchEvent(new Event('input'))
  await settle()
}
async function send() {
  el.querySelector('#taskForm').dispatchEvent(new Event('submit', { cancelable: true }))
  await settle()
}
const picker = () => $('[data-test=fork-picker]')
const says = () => picker().getAttribute('aria-label')
const pick = async (id) => { await click($('[data-test=fork-picker]')); await click($(`[data-test=fork-picker-option][data-value=${id}]`)) }

beforeEach(() => {
  api.createTask.mockResolvedValue({ task: { id: 't9', title: '' } })
  api.fetchWorkspaceSession.mockResolvedValue(null)
  api.forkWorkspace.mockResolvedValue({ workspace: MADE })
  api.fetchWorkspaces.mockImplementation(async () => ({ workspaces: [...LIST, MADE].map((w) => ({ ...w })) }))
  start.mockResolvedValue({ state: 'starting' })
  api.getWorkspace.mockImplementation(async (id) => ({ workspace: { ...LIST.find((w) => w.id === id) } }))
})
afterEach(() => { app?.unmount(); document.body.innerHTML = ''; vi.clearAllMocks() })

describe('which fork takes a new task', () => {
  it('is an icon right after who takes it, with what each is on, the workspace first and an archived fork left out', async () => {
    await open({ id: 'p1' })
    expect([text(picker()), says()]).toEqual(['', 'Goes to ops'])
    expect(picker().parentElement.previousElementSibling.textContent).toContain('Human')
    expect(picker().className).not.toContain('bg-gray-900')
    await click($('[data-test=fork-picker]'))
    expect([...document.querySelectorAll('[data-test=fork-picker-option]')].map((o) => [...o.querySelectorAll('.truncate')].map(text)))
      .toEqual([['ops', 'Free'], ['one', 'Fix the login page'], ['two', 'No agent running'], ['New fork', 'Made with the task']])
  })

  it('says on hover which one that is', async () => {
    await open({ id: 'p1' })
    const { useTooltipStore } = await import('../src/stores/tooltipStore')
    picker().dispatchEvent(new MouseEvent('mouseenter', { bubbles: false }))
    picker().parentElement.dispatchEvent(new MouseEvent('mouseenter'))
    await settle()
    expect(useTooltipStore().text).toBe('Goes to ops')
    picker().parentElement.dispatchEvent(new MouseEvent('mouseleave'))
    expect(useTooltipStore().visible).toBe(false)
  })

  it('goes to the one picked, with what was written, and back to the list that holds it', async () => {
    await open({ id: 'p1' })
    await write('Try the other layout')
    await pick('f1')
    expect(api.fetchWorkspaceSession).toHaveBeenLastCalledWith('f1')
    expect(says()).toBe('Goes to one')
    expect(picker().className).toContain('bg-gray-900')
    await send()
    const sent = api.createTask.mock.calls[0]
    expect([sent[0], sent[2], sent[7]]).toEqual(['f1', 'Try the other layout', true])
    expect(nameUntitledTask).toHaveBeenCalledWith('f1', 't9', 'Try the other layout')
    expect(push).toHaveBeenCalledWith('/workspaces/p1')
  })

  it('starts on the fork the form was opened from, and leads back to its parent', async () => {
    await open({ id: 'f2' })
    expect(says()).toBe('Goes to two')
    expect([text(el.querySelector('header a')), el.querySelector('header a').getAttribute('href')]).toEqual(['ops', '/workspaces/p1'])
  })

  it('takes the picked fork\'s defaults, though the first one\'s are read later, and that one\'s terminal', async () => {
    let answer
    api.getWorkspace.mockReturnValue(new Promise((resolve) => { answer = resolve }))
    let first
    const late = new Promise((resolve) => { first = resolve })
    api.fetchWorkspaceSession.mockImplementation((id) => (id === 'p1' ? late : Promise.resolve(null)))
    await open({ id: 'p1' })
    await pick('f1')
    answer({ workspace: { ...LIST[1] } })
    first({ id: 's1', kind: 'claude-code', status: 'running' })
    await settle()
    expect(el.querySelector('[data-test=task-form-tools]').innerHTML).not.toContain('clean context')
    await write('Go')
    await send()
    expect(api.createTask.mock.calls[0][7]).toBe(true)
  })

  it('offers only a new fork without any, and nothing for a task that already has its workspace', async () => {
    await open({ id: 'w1' })
    await click(picker())
    expect([...document.querySelectorAll('[data-test=fork-picker-option]')].map((o) => o.dataset.value)).toEqual(['w1', 'new'])
    app.unmount()
    api.getTask.mockResolvedValue({ task: { id: 't1', title: 'Nightly', body: 'Run', assignee: 'agent', cronSchedule: '0 0 * * *' } })
    await open({ id: 'f1', taskId: 't1' })
    expect(picker()).toBe(null)
  })
})

describe('opened for a fork, with ?fork=', () => {
  it('has it picked, and sends it the task from its parent\'s form', async () => {
    await open({ id: 'p1' }, { fork: 'f1' })
    expect(says()).toBe('Goes to one')
    expect(api.getWorkspace).toHaveBeenCalledExactlyOnceWith('f1')
    await write('Try the other layout')
    await send()
    const sent = api.createTask.mock.calls[0]
    expect([sent[0], sent[7]]).toEqual(['f1', true])
    expect(push).toHaveBeenCalledExactlyOnceWith('/workspaces/p1')
  })

  it('changes to another fork asked for while it is open, and keeps what was written', async () => {
    await open({ id: 'p1' }, { fork: 'f1' })
    await write('Try the other layout')
    route.query = { fork: 'f2' }
    await settle()
    expect([says(), el.querySelector('#taskForm textarea').value]).toEqual(['Goes to two', 'Try the other layout'])
    route.query = {}
    await settle()
    expect(says()).toBe('Goes to two')
    Object.assign(route, { params: { id: 'w1' }, query: { fork: 'f1' } })
    await settle()
    expect(says()).toBe('Goes to two')
  })

  it('goes to the parent when the fork was merged since', async () => {
    api.getWorkspace.mockImplementationOnce(() => Promise.reject(Object.assign(new Error('not found'), { status: 404 })))
    await open({ id: 'p1' }, { fork: 'gone' })
    expect(says()).toBe('Goes to ops')
    expect(push).not.toHaveBeenCalled()
    await write('Go')
    await send()
    expect(api.createTask.mock.calls[0][0]).toBe('p1')
  })

  it('leaves a parent that is gone too, as before', async () => {
    api.getWorkspace.mockImplementation(() => Promise.reject(Object.assign(new Error('not found'), { status: 404 })))
    await open({ id: 'p1' }, { fork: 'gone' })
    expect(push).toHaveBeenCalledExactlyOnceWith('/workspaces/p1')
  })

  it('stays on the fork when reading it fails any other way', async () => {
    api.getWorkspace.mockImplementation(() => Promise.reject(Object.assign(new Error('not allowed'), { status: 403 })))
    await open({ id: 'p1' }, { fork: 'f1' })
    expect(says()).toBe('Goes to one')
    expect(api.getWorkspace).toHaveBeenCalledExactlyOnceWith('f1')
    expect(push).not.toHaveBeenCalled()
  })

  it('means nothing to a task that already has its workspace', async () => {
    api.getTask.mockResolvedValue({ task: { id: 't1', title: 'Nightly', body: 'Run', assignee: 'agent', cronSchedule: '0 0 * * *' } })
    await open({ id: 'p1', taskId: 't1' }, { fork: 'f1' })
    expect(api.getTask).toHaveBeenCalledWith('p1', 't1')
  })
})

describe('a new fork for a new task', () => {
  const written = async () => {
    await open({ id: 'p1' })
    await write('Try the other layout')
    await pick('new')
  }

  it('is made only as the task is sent, and its page starts its agent', async () => {
    await written()
    expect(says()).toBe('Goes to a new fork')
    expect(api.forkWorkspace).not.toHaveBeenCalled()
    await send()
    expect(api.forkWorkspace).toHaveBeenCalledWith('p1', { name: 'ops-fork001' })
    expect([api.createTask.mock.calls[0][0], api.createTask.mock.calls[0][2]]).toEqual(['f9', 'Try the other layout'])
    expect(push).toHaveBeenCalledExactlyOnceWith('/workspaces/f9')
  })

  it('takes the options as they were picked, not its own, and no clean context', async () => {
    api.fetchWorkspaceSession.mockResolvedValue({ id: 's1', kind: 'claude-code', status: 'running' })
    await open({ id: 'f1' })
    await write('Go')
    await pick('new')
    await click($('[data-test=task-yolo]'))
    await send()
    const sent = api.createTask.mock.calls[0]
    expect([sent[0], sent[7], sent[10]]).toEqual(['f9', true, false])
  })

  it('is made once, though the task is refused the first time', async () => {
    await written()
    api.createTask.mockRejectedValueOnce(new Error('busy'))
    await send()
    expect(push).not.toHaveBeenCalled()
    expect(says()).toBe('Goes to fork001')
    await send()
    expect(api.forkWorkspace).toHaveBeenCalledTimes(1)
    expect(api.createTask).toHaveBeenLastCalledWith('f9', ...api.createTask.mock.calls[0].slice(1))
    expect(push).toHaveBeenCalledExactlyOnceWith('/workspaces/f9')
  })

  it('sends nothing when it cannot be made, and keeps what was written', async () => {
    await written()
    api.forkWorkspace.mockRejectedValueOnce(new Error('too many workspaces'))
    await send()
    expect(api.createTask).not.toHaveBeenCalled()
    expect([says(), el.querySelector('#taskForm textarea').value]).toEqual(['Goes to a new fork', 'Try the other layout'])
  })
})
