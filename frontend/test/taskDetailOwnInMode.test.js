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
const replace = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: vi.fn(), back: vi.fn(), replace: (...args) => replace(...args) }),
}))

const events = ref([])
const isConnected = ref(false)
let streamOf
let handlers = []
vi.mock('../src/useEventBus', () => ({
  useEventBus: (workspaceId) => {
    // The page's own stream, not the account's one its parts listen to.
    if (workspaceId) streamOf = workspaceId
    return { connect() {}, disconnect() {}, onEvent: (fn) => { handlers.push(fn); return () => {} }, events, isConnected }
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
  handlers = []
  replace.mockReset()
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

  it('says how many tasks somebody else\'s waits on, and names none', async () => {
    read.mockResolvedValue({ task: task({ status: 'notstarted', waitingOn: 2 }), workspace: { id: 'ws2', name: 'Theirs' }, owner: { userId: 'u2', name: 'Sam' } })
    open('ws2')
    const el = await mount([mine])
    expect(el.querySelector('[data-test="task-waiting-on"]').textContent.trim()).toBe('Waiting on 2')
    expect(el.querySelector('[data-test="task-blockers"]')).toBeNull()
  })

  it('gets the chat box once your workspaces are known, reading the task again', async () => {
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
    // Once more after that: its stream opened only after the read.
    expect(getTask).toHaveBeenCalledTimes(2)
  })

  it('shows what was said on somebody else\'s while the page loaded', async () => {
    const theirs = (extra) => ({ task: task(extra), workspace: { id: 'ws2', name: 'Theirs' }, owner: { userId: 'u2', name: 'Sam' } })
    let answer
    read.mockReset()
      .mockImplementationOnce(() => new Promise((resolve) => { answer = () => resolve(theirs()) }))
      .mockResolvedValue(theirs({ messages: [card, { id: 'm2', sender: 'human', text: 'Said meanwhile', createdAt }] }))
    open('ws2')
    const el = await mount([mine])
    for (const fn of handlers) {
      fn({ type: 'task.updated', payload: { id: 't1' } })
      fn({ type: 'crew.task.updated', payload: { id: 't1' } })
    }
    answer()
    await settle()
    expect(read).toHaveBeenCalledTimes(2)
    expect(el.textContent).toContain('Said meanwhile')
  })

  it('says so when somebody else\'s is not there to read', async () => {
    read.mockReset().mockRejectedValue(Object.assign(new Error('not found'), { status: 404 }))
    open('ws2')
    const el = await mount([mine])
    expect(el.textContent).toContain('No longer shared')
  })

  it('reads it again at the first reconnect when your workspace\'s stream was open already', async () => {
    open('ws1')
    await mount([])
    isConnected.value = true
    await settle()
    store.workspaces = [mine]
    await settle()
    expect(getTask).toHaveBeenCalledTimes(1)

    isConnected.value = false
    await settle()
    isConnected.value = true
    await settle()

    expect(getTask).toHaveBeenCalledTimes(2)
  })

  it('stays yours when your list drops the workspace, archived or on a sign-out', async () => {
    open('ws1')
    const el = await mount([mine])

    store.workspaces = []
    await settle()

    expect(chatBox(el)).toBeTruthy()
    expect(title(el)).toBe('Run it')
    expect(read).not.toHaveBeenCalled()
    expect(getTask).toHaveBeenCalledTimes(1)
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

  it('says why your own task could not be read, and asks the mode nothing', async () => {
    getTask.mockRejectedValue(Object.assign(new Error('it broke'), { status: 500 }))
    open('ws1')
    const el = await mount([mine])

    expect(el.textContent).toContain('it broke')
    expect(read).not.toHaveBeenCalled()
  })

  it('says your own deleted task is not found, not that it is unshared', async () => {
    open('ws1')
    const el = await mount([mine])
    events.value.push({ type: 'task.deleted', payload: { id: 't1' } })
    await settle()
    expect(el.textContent).toContain('Task not found')
  })

  describe('moved to another workspace of yours', () => {
    const other = { id: 'ws9', name: 'Other', agentConnected: true }
    const notFound = () => Object.assign(new Error('not found'), { status: 404 })
    beforeEach(() => {
      getTask.mockImplementation(async (ws, id) => {
        if (ws !== 'ws9') throw notFound()
        return { task: task({ id }) }
      })
      read.mockImplementation(async (_key, id) => ({ task: task({ id, workspaceId: 'ws9' }) }))
      replace.mockImplementation(({ path }) => open(path.split('/')[4]))
    })

    it('is opened there from an old link', async () => {
      open('ws1')
      const el = await mount([mine, other])

      expect(replace.mock.calls).toEqual([[{ path: '/crew/c1/workspaces/ws9/tasks/t1', query: {} }]])
      expect(chatBox(el)).toBeTruthy()
    })

    it('is followed there while it is open', async () => {
      getTask.mockResolvedValueOnce({ task: task() })
      open('ws1')
      const el = await mount([mine, other])
      events.value.push({ type: 'task.deleted', payload: { id: 't1' } })
      await settle()

      expect(replace).toHaveBeenCalledTimes(1)
      expect(getTask).toHaveBeenLastCalledWith('ws9', 't1')
      expect(chatBox(el)).toBeTruthy()
    })

    it('is not found when the mode does not show it either', async () => {
      read.mockRejectedValue(notFound())
      open('ws1')
      const el = await mount([mine, other])

      expect(replace).not.toHaveBeenCalled()
      expect(el.textContent).toContain('Task not found')
    })

    it('takes nobody back who has left the page meanwhile', async () => {
      let answer
      read.mockReturnValue(new Promise((resolve) => { answer = resolve }))
      open('ws1')
      await mount([mine, other])
      open('ws9', 't2')
      answer({ task: task({ workspaceId: 'ws9' }) })
      await settle()

      expect(replace).not.toHaveBeenCalled()
    })
  })
})
