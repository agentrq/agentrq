// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What a task waits on, on its page mounted for real: read with the task, kept
 * current by the live stream, and changed from the page.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: {} }),
  useRouter: () => ({ push: vi.fn(), back: vi.fn() }),
}))

const events = ref([])
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events, isConnected: ref(false) }),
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

vi.mock('../src/composables/useCachedTasks', () => ({
  cacheTask: vi.fn(),
  cacheTaskUpdate: (_cache, current, payload) => ({ ...current, ...payload }),
  sharedCache: () => null,
  readCachedTask: () => Promise.resolve(null),
}))

const at = (minute) => new Date(Date.UTC(2026, 9, 15, 10, minute)).toISOString()

const linked = (id, title, status) => ({ id, workspaceId: 'ws1', title, status })
let blockedBy
let blocks
const task = () => ({
  id: 't1',
  title: 'Ship the fix',
  status: 'notstarted',
  waitingOn: blockedBy.filter((t) => t.status !== 'completed').length,
  assignee: 'agent',
  body: 'Fix the login',
  createdAt: at(0),
  messages: [],
  toolCalls: [],
  toolCallCount: 0,
})

const getTask = vi.fn()
const updateTaskBlockers = vi.fn()
vi.mock('../src/composables/useToasts', () => ({
  useToasts: () => ({ notifyError: vi.fn(), notifySuccess: vi.fn(), notifyInfo: vi.fn() }),
}))

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true } }),
  getTask: (...args) => getTask(...args),
  updateTaskBlockers: (...args) => updateTaskBlockers(...args),
  listTaskToolCalls: () => Promise.resolve({ toolCalls: [] }),
  getTaskPlan: () => Promise.resolve(null),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  forkTask: vi.fn(),
  respondToTask: vi.fn(),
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
  serverOrigin: () => Promise.resolve(window.location.origin),
  recordTelemetry: vi.fn(),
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
  blockedBy = [linked('a', 'Build', 'ongoing'), linked('b', 'Notes', 'notstarted')]
  blocks = [linked('z', 'Post it', 'notstarted')]
  getTask.mockReset().mockImplementation(() => Promise.resolve({ task: task(), blockedBy, blocks }))
  updateTaskBlockers.mockReset()
})

afterEach(() => {
  while (mounted.length) mounted.pop().unmount()
})

describe('TaskDetailView and what the task waits on', () => {
  const $ = (el, test) => el.querySelector(`[data-test="${test}"]`)
  const chips = (el) => [...el.querySelectorAll('[data-test="blocker-chip"]')].map((c) => c.textContent.trim())
  const send = async (payload) => { events.value = [...events.value, { type: 'task.updated', payload }]; await settle() }

  it('is read with the task, and follows the linked tasks live', async () => {
    const el = await mount()
    expect(chips(el)).toEqual(['Build', 'Notes'])
    expect($(el, 'task-blocked-by').textContent).toContain('Waiting on 2')
    expect($(el, 'task-blocks').textContent).toContain('Post it')

    await send({ id: 'z', title: 'Post it now', status: 'notstarted' })
    expect($(el, 'needed-by-chip').textContent.trim()).toBe('Post it now')
    await send({ id: 'a', title: 'Build', status: 'completed' })
    expect(el.querySelector('.line-through').textContent).toBe('Build')
    events.value = [...events.value, { type: 'task.updated' }]
    await settle()
    expect(chips(el)).toEqual(['Build', 'Notes'])
  })

  it('is read again when the count of them changes, as an agent changing them does', async () => {
    const el = await mount()
    blockedBy = [linked('b', 'Notes', 'notstarted')]
    blocks = undefined
    await send({ ...task(), waitingOn: 1 })
    expect(getTask).toHaveBeenCalledTimes(2)
    expect(chips(el)).toEqual(['Notes'])
    expect($(el, 'task-blocks')).toBeNull()
  })

  it('takes the answer to a change made here, unless another task is open by then', async () => {
    const el = await mount()
    blockedBy = [linked('b', 'Notes', 'notstarted')]
    updateTaskBlockers.mockResolvedValueOnce({ task: { ...task(), id: 'other' }, blockedBy: [], blocks: [] })
    $(el, 'blocker-remove').click()
    await settle()
    expect(updateTaskBlockers).toHaveBeenCalledWith('ws1', 't1', { removeTaskIds: ['a'] })
    expect(chips(el)).toEqual(['Build', 'Notes'])

    updateTaskBlockers.mockResolvedValueOnce({ task: task(), blockedBy, blocks })
    $(el, 'blocker-remove').click()
    await settle()
    expect(chips(el)).toEqual(['Notes'])
    expect($(el, 'task-blocked-by').textContent).toContain('Waiting on 1')
  })
})
