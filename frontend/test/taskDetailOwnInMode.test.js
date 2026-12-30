// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A task opened in a page mode, such as a team's: one of a workspace of yours
 * is read and answered as on your own page, chat box included; anybody else's
 * stays the mode's, with nothing to write in.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive, ref, unref } from 'vue'
import { createPinia } from 'pinia'

const route = reactive({ path: '', params: {}, query: {} })
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: vi.fn(), back: vi.fn() }),
}))

const events = ref([])
const isConnected = ref(false)
let streamOf
vi.mock('../src/useEventBus', () => ({
  useEventBus: (workspaceId) => {
    streamOf = workspaceId
    return { connect() {}, disconnect() {}, onEvent: () => () => {}, events, isConnected }
  },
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
}))

const createdAt = new Date().toISOString()
const card = { id: 'm1', sender: 'agent', text: '', createdAt, metadata: { type: 'permission_request', requestId: 'r1', toolName: 'Bash', status: 'pending', inputPreview: 'ls' } }
const task = (extra) => ({ id: 't1', title: 'Run it', status: 'ongoing', assignee: 'human', body: 'b', createdAt, messages: [card], toolCalls: [], ...extra })
const getTask = vi.fn()
const respondToTask = vi.fn()

vi.mock('../src/api', () => ({
  getWorkspace: (id) => Promise.resolve({ workspace: { id, name: 'Ops', agentConnected: true } }),
  getTask: (...args) => getTask(...args),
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
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
const { addPageModes } = await import('../src/pageModes')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

const read = vi.fn()
addPageModes([{
  name: 'crew',
  prefix: '/crew/:crewId',
  keyOf: (at) => /^\/crew\/([^/]+)/.exec(at)?.[1] || '',
  strip: (at) => at.replace(/^\/crew\/[^/]+/, '') || '/',
  to: (to) => to,
  readOnly: true,
  parts: { taskActions: { render: () => h('i', { 'data-test': 'crew-actions' }) } },
  // The mode's events carry its name; anything else is not for its pages.
  event: (ev) => (ev?.type?.startsWith('crew.') ? { ...ev, type: ev.type.slice(5) } : null),
  lost: () => false,
  getTask: (...args) => read(...args),
  fileUrl: () => '',
  workspaces: () => [],
  loadedWorkspaces: () => true,
  loadWorkspaces: async () => {},
  copy: { gone: { title: 'No longer shared', text: '' } },
}])

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const mine = { id: 'ws1', name: 'Ops', agentConnected: true }
let app
let store

function open(workspaceId, taskId = 't1') {
  route.path = `/crew/c1/workspaces/${workspaceId}/tasks/${taskId}`
  route.params = { id: workspaceId, taskId }
}

async function mount(workspaces) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(TaskDetailView) })
  const pinia = createPinia()
  app.use(pinia)
  store = useWorkspaceStore(pinia)
  store.workspaces = workspaces
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

const chatBox = (el) => el.querySelector('footer textarea')
const allow = (el) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Allow Once')
const title = (el) => el.querySelector('[data-test="task-title"]').textContent.trim()

beforeEach(() => {
  document.body.innerHTML = ''
  localStorage.clear()
  events.value = []
  isConnected.value = false
  getTask.mockReset().mockImplementation(async (_ws, id) => ({ task: task({ id }) }))
  read.mockReset().mockImplementation(async (_key, id) => ({ task: task({ id }), workspace: { id: 'ws2', name: 'Theirs' }, owner: { userId: 'u2', name: 'Sam' } }))
  respondToTask.mockReset().mockResolvedValue({ task: task() })
})

afterEach(() => {
  app?.unmount()
  app = null
})

describe('a task opened in a read-only page mode', () => {
  it('has the chat box when it is yours, read and followed as on your own page', async () => {
    open('ws1')
    const el = await mount([mine])

    expect(getTask).toHaveBeenCalledWith('ws1', 't1')
    expect(read).not.toHaveBeenCalled()
    expect(unref(streamOf)).toBe('ws1')
    expect(chatBox(el)).toBeTruthy()
    expect(allow(el)).toBeTruthy()
    // The header's actions stay the mode's.
    expect(el.querySelector('[data-test="crew-actions"]')).toBeTruthy()

    events.value.push({ type: 'task.updated', payload: { id: 't1', title: 'Renamed' } })
    await settle()
    expect(title(el)).toBe('Renamed')
  })

  it('sends what is typed there to your task', async () => {
    open('ws1')
    const el = await mount([mine])
    const box = chatBox(el)
    box.value = 'looks good'
    box.dispatchEvent(new Event('input'))
    await settle()
    el.querySelector('footer form').dispatchEvent(new Event('submit'))
    await settle()

    expect(respondToTask.mock.calls[0].slice(0, 2)).toEqual(['ws1', 't1'])
    expect(JSON.stringify(respondToTask.mock.calls[0])).toContain('looks good')
  })

  it('has none when it is somebody else\'s', async () => {
    open('ws2')
    const el = await mount([mine])

    expect(read).toHaveBeenCalledWith('c1', 't1')
    expect(getTask).not.toHaveBeenCalled()
    expect(unref(streamOf)).toBe('')
    expect(chatBox(el)).toBeNull()
    expect(allow(el)).toBeFalsy()

    events.value.push({ type: 'task.updated', payload: { id: 't1', title: 'Not the mode\'s' } })
    await settle()
    expect(title(el)).toBe('Run it')
  })

  it('gets the chat box once your workspaces are known, reading the task once more', async () => {
    open('ws1')
    const el = await mount([])
    expect(chatBox(el)).toBeNull()
    isConnected.value = true
    await settle()

    store.workspaces = [mine]
    isConnected.value = false
    await settle()
    isConnected.value = true
    await settle()

    expect(chatBox(el)).toBeTruthy()
    expect(getTask).toHaveBeenCalledTimes(1)
  })

  it('is the mode\'s again when the workspace is no longer among yours', async () => {
    open('ws1')
    const el = await mount([mine, { id: 'ws9', name: 'Other' }])
    read.mockRejectedValue(Object.assign(new Error('gone'), { status: 404 }))

    store.workspaces = [{ id: 'ws9', name: 'Other' }]
    await settle()

    expect(el.textContent).toContain('No longer shared')
  })

  it('asks nothing more as a sign-out forgets your workspaces', async () => {
    open('ws1')
    await mount([mine])

    store.workspaces = []
    await settle()

    expect(read).not.toHaveBeenCalled()
  })

  it('reads another task opened from it once, whosever it is', async () => {
    open('ws2')
    const el = await mount([mine])

    open('ws1', 't2')
    await settle()
    expect(getTask.mock.calls).toEqual([['ws1', 't2']])
    expect(read).toHaveBeenCalledTimes(1)
    expect(chatBox(el)).toBeTruthy()

    open('ws2', 't3')
    await settle()
    expect(read.mock.calls.at(-1)).toEqual(['c1', 't3'])
    expect(read).toHaveBeenCalledTimes(2)
    expect(chatBox(el)).toBeNull()
  })

  it('says your own deleted task is not found, not that it is unshared', async () => {
    open('ws1')
    const el = await mount([mine])
    events.value.push({ type: 'task.deleted', payload: { id: 't1' } })
    await settle()
    expect(el.textContent).toContain('Task not found')
  })
})
