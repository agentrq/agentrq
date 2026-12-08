// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A link made before its task moved to another workspace opens the task where
 * it is now: the page takes the workspace the server names and reads again.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

const replace = vi.fn(() => Promise.resolve())
const taskRoute = () => ({ name: 'task-detail', path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: { q: '1' }, hash: '#m2' })
let route = taskRoute()
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: vi.fn(), back: vi.fn(), replace: (...args) => replace(...args) }),
}))

const events = ref([])
const isConnected = ref(false)
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events, isConnected }),
}))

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

const getWorkspace = vi.fn()
vi.mock('../src/api', () => ({
  getWorkspace: (...args) => getWorkspace(...args),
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
  count = 0
  loaded = []
  listTaskToolCalls.mockReset()
  getTaskPlan.mockReset().mockResolvedValue(null)
  getTask.mockReset().mockImplementation(() => Promise.resolve({ task: task() }))
  getWorkspace.mockReset().mockResolvedValue({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true } })
  replace.mockClear()
  notifyError.mockClear()
  route = taskRoute()
})

afterEach(() => {
  while (mounted.length) mounted.pop().unmount()
})

describe('TaskDetailView for a task that moved', () => {
  it('opens the task in the workspace it moved to', async () => {
    getTask.mockReset()
      .mockRejectedValueOnce(Object.assign(new Error('Failed to fetch task'), { movedTo: 'ws2' }))
      .mockResolvedValue({ task: task() })
    const el = await mount()

    expect(replace).toHaveBeenCalledWith({ name: 'task-detail', params: { id: 'ws2', taskId: 't1' }, query: { q: '1' }, hash: '#m2' })
    expect(getTask).toHaveBeenCalledTimes(2)
    expect(notifyError).not.toHaveBeenCalled()
    expect(el.textContent).toContain('Run the migration')
  })

  it('opens it beside a Pano doc, whose route names the workspace workspaceId', async () => {
    route = { name: 'pano-doc-chat', path: '/pano/d1/chat/ws1/t1', params: { docId: 'd1', workspaceId: 'ws1', taskId: 't1' }, query: {}, hash: '' }
    getTask.mockReset()
      .mockRejectedValueOnce(Object.assign(new Error('Failed to fetch task'), { movedTo: 'ws2' }))
      .mockResolvedValue({ task: task() })
    await mount()

    expect(replace).toHaveBeenCalledWith({ name: 'pano-doc-chat', params: { docId: 'd1', workspaceId: 'ws2', taskId: 't1' }, query: {}, hash: '' })
  })

  it('reports a failure that names the workspace it was read in, rather than reading it again', async () => {
    getTask.mockReset().mockRejectedValue(Object.assign(new Error('Failed to fetch task'), { movedTo: 'ws1' }))
    await mount()

    expect(replace).not.toHaveBeenCalled()
    expect(getTask).toHaveBeenCalledOnce()
    expect(notifyError).toHaveBeenCalledWith('Failed to load task context: Failed to fetch task')
  })

  it('follows it from a link whose workspace is gone', async () => {
    getWorkspace.mockReset().mockImplementation((id) => (id === 'ws1'
      ? Promise.reject(new Error('Failed to fetch workspace'))
      : Promise.resolve({ workspace: { id, name: 'Ops', agentConnected: true } })))
    getTask.mockReset()
      .mockRejectedValueOnce(Object.assign(new Error('Failed to fetch task'), { movedTo: 'ws2' }))
      .mockResolvedValue({ task: task() })
    await mount()

    expect(replace).toHaveBeenCalledWith({ name: 'task-detail', params: { id: 'ws2', taskId: 't1' }, query: { q: '1' }, hash: '#m2' })
  })

  it('follows it when it moves while the page is open', async () => {
    await mount()
    getTask.mockReset()
      .mockRejectedValueOnce(Object.assign(new Error('Failed to fetch task'), { movedTo: 'ws2' }))
      .mockResolvedValue({ task: task() })
    events.value = [{ type: 'task.deleted', payload: { id: 't1' } }]
    await settle()

    expect(replace).toHaveBeenCalledWith({ name: 'task-detail', params: { id: 'ws2', taskId: 't1' }, query: { q: '1' }, hash: '#m2' })
    expect(getTask).toHaveBeenCalledTimes(2)
    expect(notifyError).not.toHaveBeenCalled()
  })

  it('stays put when the open task was deleted, or another task left', async () => {
    await mount()
    getTask.mockReset().mockRejectedValue(new Error('Failed to fetch task'))
    events.value = [{ type: 'task.deleted', payload: { id: 'other' } }]
    await settle()
    expect(getTask).not.toHaveBeenCalled()

    events.value = [...events.value, { type: 'task.deleted', payload: { id: 't1' } }]
    await settle()
    expect(getTask).toHaveBeenCalledOnce()
    expect(replace).not.toHaveBeenCalled()
    expect(notifyError).not.toHaveBeenCalled()
  })
})
