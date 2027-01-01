// Copyright 2027 Contextual, Inc. https://agentrq.com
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
// The account's stream, which the panel listens to.
const heard = new Set()
vi.mock('../src/useEventBus', () => ({
  useEventBus: (workspaceId) => ({ connect() {}, disconnect() {}, onEvent: (fn) => { if (!workspaceId) heard.add(fn) }, events, isConnected: ref(false) }),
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
  heard.clear()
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
  const send = async (payload, type = 'task.updated') => {
    events.value = [...events.value, { type, payload }]
    heard.forEach((fn) => fn({ type, payload }))
    await settle()
  }

  it('is read with the task, and again as the linked tasks change', async () => {
    const el = await mount()
    expect(chips(el)).toEqual(['Build', 'Notes'])
    expect($(el, 'task-blocked-by').textContent).toContain('Waiting on 2')
    expect($(el, 'task-blocks').textContent).toContain('Post it')

    // One of another workspace: only the account's stream tells of it.
    blocks = [{ ...linked('z', 'Post it now', 'notstarted'), workspaceId: 'ws2' }]
    await send({ id: 'z', title: 'Post it now', status: 'notstarted' })
    expect($(el, 'needed-by-chip').textContent.trim()).toBe('Post it now')
    blocks = []
    await send({ id: 'z' }, 'task.deleted')
    expect($(el, 'needed-by-chip')).toBeNull()
    blocks = [linked('y', 'Tell them', 'notstarted')]
    await send({ id: 'y', title: 'Tell them', status: 'notstarted', waitingOn: 1 }, 'task.created')
    expect($(el, 'needed-by-chip').textContent.trim()).toBe('Tell them')
    getTask.mockClear()
    await send(undefined)
    await send({ id: 'x', title: 'Something else', status: 'ongoing' })
    expect(getTask).not.toHaveBeenCalled()
  })

  it('shows one task swapped for another, though it waits on as many', async () => {
    const el = await mount()
    blockedBy = [linked('c', 'Review', 'ongoing'), linked('b', 'Notes', 'notstarted')]
    blocks = undefined
    await send(task())
    expect(chips(el)).toEqual(['Review', 'Notes'])
    expect($(el, 'needed-by-chip')).toBeNull()
  })

  it('keeps a change made here over a read asked for before it', async () => {
    const el = await mount()
    let late
    getTask.mockImplementationOnce(() => new Promise((r) => { late = r }))
    await send(task())
    updateTaskBlockers.mockResolvedValueOnce({ task: { ...task(), waitingOn: 1 }, blockedBy: [linked('b', 'Notes', 'notstarted')], blocks })
    $(el, 'blocker-remove').click()
    await settle()
    late({ task: task(), blockedBy, blocks })
    await settle()
    expect(chips(el)).toEqual(['Notes'])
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

  it('is in the Links panel, pinned or on a narrow page, and changed in both', async () => {
    const el = await mount()
    const [narrow, pinned] = el.querySelectorAll('[data-testid="task-links"]')
    expect($(pinned, 'task-blocked-by')).not.toBeNull()
    expect(narrow.querySelector('[data-testid="task-links-summary"]').textContent).toBe('· Waiting on 2 · Needed by 1')
    narrow.querySelector('[data-testid="task-links-toggle"]').click()
    await settle()
    expect($(narrow, 'blocker-add')).not.toBeNull()
    updateTaskBlockers.mockResolvedValue({ task: { ...task(), id: 'z' }, blockedBy: [], blocks: [] })
    for (const panel of [narrow, pinned]) {
      blocks = [linked('z', 'Post it', 'notstarted')]
      await send(task())
      // No event comes here: the page reads the task again by itself.
      blocks = []
      $(panel, 'needed-by-remove').click()
      await settle()
      expect(updateTaskBlockers).toHaveBeenLastCalledWith('ws1', 'z', { removeTaskIds: ['t1'] })
      expect($(el, 'needed-by-chip')).toBeNull()
    }
  })
})
