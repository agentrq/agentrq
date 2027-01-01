// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Back from the background, the task shows what was said meanwhile: the stream
 * reopening re-reads the task, since nothing replays the events it missed. So
 * does what is said while the page loads, which its read may be too old for.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: {} }),
  useRouter: () => ({ push: vi.fn(), back: vi.fn() }),
}))

const events = ref([])
const isConnected = ref(false)
const connect = vi.fn()
const disconnect = vi.fn()
let handlers = []
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect, disconnect, onEvent: (fn) => { handlers.push(fn); return () => {} }, events, isConnected }),
}))
// An event as the stream gives it: to the handlers, and into the buffer.
function tell(event) {
  for (const fn of handlers) fn(event)
  events.value = [...events.value, event]
}

vi.mock('../src/composables/useSpeechToText', () => ({
  useSpeechToText: () => ({
    isRecording: ref(false),
    isTranscribing: ref(false),
    isModelLoading: ref(false),
    modelProgress: ref(0),
    error: ref(null),
    isSupported: ref(false),
    toggleRecording: vi.fn(),
  }),
}))

const cacheTask = vi.fn()
vi.mock('../src/composables/useCachedTasks', () => ({
  cacheTask: (...args) => cacheTask(...args),
  cacheTaskUpdate: (_cache, current, payload) => ({ ...current, ...payload }),
  sharedCache: () => null,
  readCachedTask: () => Promise.resolve(null),
}))

const at = (minute) => new Date(Date.UTC(2026, 9, 15, 10, minute)).toISOString()
const call = (n) => ({ id: `c${n}`, taskId: 't1', toolName: 'Bash', inputPreview: `{"command":"step ${n}"}`, status: 'auto_allowed', createdAt: at(n) })
const calls = (from, to) => Array.from({ length: to - from + 1 }, (_, i) => call(from + i))

let loaded
let count
const task = () => ({
  id: 't1',
  title: 'Run the migration',
  status: 'ongoing',
  assignee: 'agent',
  body: 'Migrate the users table',
  createdAt: at(0),
  // A permission request for a call not loaded yet, then one for a loaded call.
  messages: [
    { id: 'm1', sender: 'agent', text: 'Before the window', createdAt: at(1) },
    { id: 'm2', sender: 'agent', text: 'Inside the window', createdAt: at(50) },
  ],
  toolCalls: loaded,
  toolCallCount: count,
})

const listTaskToolCalls = vi.fn()
const getTask = vi.fn()
const getTaskPlan = vi.fn()
const respondToTask = vi.fn()
const recordTelemetry = vi.fn()
const notifyError = vi.fn()
vi.mock('../src/composables/useToasts', () => ({
  useToasts: () => ({ notifyError, notifySuccess: vi.fn(), notifyInfo: vi.fn() }),
}))

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true, agentSupportsStop: true } }),
  getTask: (...args) => getTask(...args),
  listTaskToolCalls: (...args) => listTaskToolCalls(...args),
  getTaskPlan: (...args) => getTaskPlan(...args),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  forkTask: vi.fn(),
  respondToTask: (...args) => respondToTask(...args),
  getAttachmentUrl: () => '',
  getWorkspaceToken: vi.fn(),
  archiveWorkspace: vi.fn(),
  unarchiveWorkspace: vi.fn(),
  updateWorkspace: vi.fn(),
  updateTaskStatus: vi.fn(),
  updateTaskAssignee: vi.fn(),
  updateTaskTitle: vi.fn(),
  sendPermissionVerdict: vi.fn(),
  respondToElicitation: vi.fn(),
  stopTask: vi.fn(),
  updateTaskAllowAllCommands: vi.fn(),
  recordTelemetry: (...args) => recordTelemetry(...args),
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  TELEMETRY_UI_PLAN_COMMENT: 'ui_plan_comment',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const mounted = []

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(TaskDetailView) })
  mounted.push(app)
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  while (mounted.length) mounted.pop().unmount()
  document.body.innerHTML = ''
  localStorage.clear()
  events.value = []
  isConnected.value = false
  handlers = []
  connect.mockReset()
  disconnect.mockReset()
  count = 0
  loaded = []
  listTaskToolCalls.mockReset()
  getTaskPlan.mockReset().mockResolvedValue(null)
  getTask.mockReset().mockImplementation(() => Promise.resolve({ task: task() }))
})

afterEach(() => {
  while (mounted.length) mounted.pop().unmount()
})

describe('TaskDetailView when its stream reopens', () => {
  it('re-reads the task, and shows what was said meanwhile, when it reopens', async () => {
    const el = await mount()
    isConnected.value = true
    await settle()
    getTask.mockClear()

    getTask.mockImplementation(() => {
      const t = task()
      return Promise.resolve({ task: { ...t, messages: [...t.messages, { id: 'm3', sender: 'agent', text: 'Said while you were away', createdAt: at(55) }] } })
    })
    isConnected.value = false
    await settle()
    isConnected.value = true
    await settle()

    expect(getTask).toHaveBeenCalledOnce()
    expect(el.textContent).toContain('Said while you were away')
  })
})

describe('TaskDetailView while its first read is under way', () => {
  const said = (text) => {
    const t = task()
    return { ...t, messages: [...t.messages, { id: 'm3', sender: 'human', text, createdAt: at(55) }] }
  }
  // The first read is answered when the test says so, with the task as it was.
  let answer
  beforeEach(() => {
    getTask.mockImplementationOnce(() => new Promise((resolve) => { answer = () => resolve({ task: task() }) }))
    connect.mockImplementation(() => { isConnected.value = true })
  })

  it('reads the task once when the stream was open before it and told nothing', async () => {
    await mount()
    answer()
    await settle()
    expect(getTask).toHaveBeenCalledOnce()
  })

  it.each([
    ['a message', () => ({ type: 'task.updated', payload: said('Said meanwhile') })],
    ['a message given to the agent', () => ({ type: 'messages.given', payload: { taskId: 't1', messageIds: ['m1'] } })],
    ['a plan', () => ({ type: 'taskPlan.updated', payload: { taskId: 't1', plan: null } })],
    ['a tool call', () => ({ type: 'toolCall.updated', payload: { toolCall: call(52) } })],
  ])('shows what came meanwhile, told of %s', async (_what, event) => {
    const el = await mount()
    getTask.mockImplementation(() => Promise.resolve({ task: said('Said meanwhile') }))
    tell(event())
    await settle()
    // Nothing is drawn before the server's answer.
    expect(el.textContent).not.toContain('Said meanwhile')

    answer()
    await settle()
    expect(el.textContent).toContain('Said meanwhile')
    expect(getTask).toHaveBeenCalledTimes(2)
  })

  it('does not read it again for another task\'s events, or a draft\'s frames', async () => {
    await mount()
    tell({ type: 'task.updated', payload: { ...task(), id: 't2' } })
    tell({ type: 'agent.draft', payload: { taskId: 't1', turn: 1, offset: 0, text: 'Hm' } })
    answer()
    await settle()
    expect(getTask).toHaveBeenCalledOnce()
  })

  it('shows what was said before the stream opened, during the read or after it', async () => {
    for (const during of [true, false]) {
      connect.mockReset()
      isConnected.value = false
      if (!during) getTask.mockReset().mockImplementationOnce(() => new Promise((resolve) => { answer = () => resolve({ task: task() }) }))
      const el = await mount()
      getTask.mockImplementation(() => Promise.resolve({ task: said('Said meanwhile') }))
      if (during) isConnected.value = true
      await settle()
      answer()
      await settle()
      if (!during) {
        expect(el.textContent).not.toContain('Said meanwhile')
        isConnected.value = true
        await settle()
      }
      expect(el.textContent).toContain('Said meanwhile')
      expect(getTask).toHaveBeenCalledTimes(2)
      mounted.pop().unmount()
    }
  })

  it('stays gone when the task is deleted before the answer', async () => {
    const el = await mount()
    tell({ type: 'task.deleted', payload: { id: 't1' } })
    await settle()
    answer()
    await settle()
    expect(el.textContent).toContain('Task not found')
    expect(el.textContent).not.toContain('Inside the window')
  })

  it('draws what comes after the answer as it is told, with no read of its own', async () => {
    const el = await mount()
    answer()
    await settle()
    tell({ type: 'messages.given', payload: { taskId: 't1', messageIds: ['m1'] } })
    await settle()
    expect(getTask).toHaveBeenCalledOnce()
    // The blockers' panel looks again by itself at this one.
    tell({ type: 'task.updated', payload: said('Said afterwards') })
    await settle()
    expect(el.textContent).toContain('Said afterwards')
  })

  it('keeps the task, and its stream, when the read after it fails', async () => {
    const el = await mount()
    getTask.mockRejectedValue(Object.assign(new Error('broken'), { status: 500 }))
    tell({ type: 'task.updated', payload: said('Said meanwhile') })
    answer()
    await settle()
    expect(getTask).toHaveBeenCalledTimes(2)
    expect(el.textContent).toContain('Inside the window')
    expect(disconnect).not.toHaveBeenCalled()
  })

  it.each([
    ['holds a queued message when that read finds the agent at work', true],
    ['sends a queued message once that read finds the agent free', false],
  ])('%s', async (name, working) => {
    const footer = { id: 'u1', sender: 'agent', text: '', createdAt: at(51), metadata: { type: 'agent_usage' } }
    const idle = { ...task(), messages: [...task().messages, footer] }
    localStorage.setItem('agentrq:queued:ws1:t1', JSON.stringify([{ id: 1, key: name, text: 'left', atts: [] }]))
    respondToTask.mockReset().mockReturnValue(new Promise(() => {}))
    getTask.mockReset()
      .mockImplementationOnce(() => new Promise((resolve) => { answer = () => resolve({ task: idle }) }))
      .mockResolvedValue({ task: working ? { ...idle, messages: [...idle.messages, { id: 'm3', sender: 'human', text: 'Go on', createdAt: at(55) }] } : idle })
    await mount()
    tell({ type: 'task.updated', payload: idle })
    answer()
    await settle()
    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(working ? [] : ['left'])
  })

  it.each([
    ['when that read fails', true],
    ['when the turn ended before the stream opened', false],
  ])('sends a queued message %s', async (name, fails) => {
    const footer = { id: 'u1', sender: 'agent', text: '', createdAt: at(56), metadata: { type: 'agent_usage' } }
    const idle = { ...task(), messages: [...task().messages, footer] }
    const busy = said('Go on')
    localStorage.setItem('agentrq:queued:ws1:t1', JSON.stringify([{ id: 1, key: name, text: 'left', atts: [] }]))
    respondToTask.mockReset().mockReturnValue(new Promise(() => {}))
    getTask.mockReset().mockImplementationOnce(() => new Promise((resolve) => { answer = () => resolve({ task: fails ? idle : busy }) }))
    if (fails) getTask.mockRejectedValue(Object.assign(new Error('broken'), { status: 500 }))
    else {
      getTask.mockResolvedValue({ task: idle })
      connect.mockReset()
    }
    await mount()
    if (fails) tell({ type: 'task.updated', payload: idle })
    answer()
    await settle()
    if (!fails) {
      expect(respondToTask).not.toHaveBeenCalled()
      isConnected.value = true
      await settle()
    }
    expect(respondToTask.mock.calls.map((c) => c[3])).toEqual(['left'])
  })

  // The second read's answer is older than what the stream told since.
  it.each([
    ['the task', () => ({ type: 'task.updated', payload: { ...said('Said since'), title: 'Renamed since' } }), 'Renamed since'],
    ['a tool call', () => ({ type: 'toolCall.updated', payload: { toolCall: { ...call(52), status: 'denied' } } }), 'Run the migration'],
    ['a message given', () => ({ type: 'messages.given', payload: { taskId: 't1', messageIds: ['m1'] } }), 'Run the migration'],
  ])('keeps what was told during the second read, of %s', async (_what, event, title) => {
    const el = await mount()
    let second
    getTask.mockImplementationOnce(() => new Promise((resolve) => { second = () => resolve({ task: said('Said meanwhile') }) }))
    tell({ type: 'task.updated', payload: said('Said meanwhile') })
    answer()
    await settle()
    tell(event())
    await settle()
    const cached = cacheTask.mock.calls.length
    second()
    await settle()
    expect(el.querySelector('[data-test="task-title"]').textContent.trim()).toBe(title)
    // The older answer never goes over the merged copy on this device.
    expect(cacheTask.mock.calls).toHaveLength(cached)
  })

  it('leaves the stream when there is no such task', async () => {
    getTask.mockReset().mockRejectedValue(Object.assign(new Error('not found'), { status: 404 }))
    await mount()
    expect(connect).toHaveBeenCalled()
    expect(disconnect).toHaveBeenCalled()
  })
})
