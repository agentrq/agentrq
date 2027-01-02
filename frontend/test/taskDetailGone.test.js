// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A task that leaves the workspace while its page is open, deleted or moved:
 * the page says so, as it does when opened afterwards, and keeps no button
 * that would answer for it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive, ref } from 'vue'
import { createPinia } from 'pinia'

const route = reactive({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: {} })
const replace = vi.fn(({ path }) => {
  route.path = path
  route.params = { ...route.params, id: path.split('/')[2] }
})
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: vi.fn(), back: vi.fn(), replace }),
}))

const events = ref([])
const isConnected = ref(false)
// The account's stream, which names no workspace.
const heard = new Set()
vi.mock('../src/useEventBus', () => ({
  useEventBus: (workspaceId) => ({ connect() {}, disconnect() {}, onEvent: (fn) => { if (!workspaceId) heard.add(fn) }, events, isConnected }),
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
const task = () => ({ id: 't1', title: 'Run it', status: 'ongoing', assignee: 'agent', body: 'b', createdAt, messages: [card], toolCalls: [] })
const getTask = vi.fn(() => Promise.resolve({ task: task() }))

const respondToTask = vi.fn()

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true } }),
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
const { useToasts } = await import('../src/composables/useToasts')

// A mode that shows other people's tasks under /shared/<key>.
const read = vi.fn(() => Promise.resolve({ task: { ...task(), workspaceId: 'ws1' } }))
addPageModes([{
  name: 'shared',
  keyOf: (path) => path.match(/^\/shared\/([^/]+)/)?.[1] || '',
  strip: (path) => path.replace(/^\/shared\/[^/]+/, ''),
  to: (location) => location,
  event: (ev) => ev,
  lost: () => false,
  getTask: (...args) => read(...args),
  fileUrl: () => '',
  parts: {},
  workspaces: () => [],
  loadedWorkspaces: () => true,
  loadWorkspaces: () => Promise.resolve(),
  copy: { gone: { title: 'No longer shared', text: 'It is not shown to you any more.' } },
}])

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

const gone = (el) => el.querySelector('[data-test="no-longer-shared"]')
const allow = (el) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Allow Once')

async function publish(type, payload) {
  events.value.push({ type, payload })
  await settle()
}

beforeEach(() => {
  while (mounted.length) mounted.pop().unmount()
  heard.clear()
  replace.mockClear()
  respondToTask.mockReset()
  document.body.innerHTML = ''
  localStorage.clear()
  events.value = []
  isConnected.value = false
  route.path = '/workspaces/ws1/tasks/t1'
  route.params = { id: 'ws1', taskId: 't1' }
  getTask.mockClear()
  read.mockClear()
})

afterEach(() => {
  while (mounted.length) mounted.pop().unmount()
})

describe('TaskDetailView when its task leaves the workspace', () => {
  it('says the task is not found, with no button left to answer by', async () => {
    const el = await mount()
    expect(allow(el)).toBeTruthy()

    await publish('task.deleted', { id: 't1', workspaceId: 'ws1' })

    expect(gone(el).textContent).toContain('Task not found')
    expect(allow(el)).toBeFalsy()
  })

  it('stays as it is for another task', async () => {
    const el = await mount()

    await publish('task.deleted', { id: 't2', workspaceId: 'ws1' })

    expect(gone(el)).toBeNull()
    expect(allow(el)).toBeTruthy()
  })

  it('keeps saying so when the live stream reconnects', async () => {
    const el = await mount()
    isConnected.value = true
    await settle()
    await publish('task.deleted', { id: 't1', workspaceId: 'ws1' })

    getTask.mockRejectedValueOnce(Object.assign(new Error('Task not found'), { status: 404 }))
    isConnected.value = false
    await settle()
    isConnected.value = true
    await settle()

    expect(gone(el).textContent).toContain('Task not found')
    expect(allow(el)).toBeFalsy()
  })

  it('reads the task again where it was moved to', async () => {
    const el = await mount()
    await publish('task.deleted', { id: 't1', workspaceId: 'ws1' })

    route.params = { id: 'ws2', taskId: 't1' }
    await settle()

    expect(getTask).toHaveBeenLastCalledWith('ws2', 't1')
    expect(gone(el)).toBeNull()
    expect(allow(el)).toBeTruthy()
  })

  it('reads it again on a page of all workspaces too, whose address names the workspace otherwise', async () => {
    route.path = '/kanban/chat/ws1/t1'
    route.params = { workspaceId: 'ws1', taskId: 't1' }
    const el = await mount()
    await publish('task.deleted', { id: 't1', workspaceId: 'ws1' })

    route.params = { workspaceId: 'ws2', taskId: 't1' }
    await settle()

    expect(getTask).toHaveBeenLastCalledWith('ws2', 't1')
    expect(gone(el)).toBeNull()
  })

  it('reads nothing again for another workspace address while the task is there', async () => {
    await mount()

    route.params = { id: 'ws2', taskId: 't1' }
    await settle()

    expect(getTask).toHaveBeenCalledTimes(1)
  })

  describe('followed to where it went', () => {
    const created = (payload) => {
      for (const fn of [...heard]) fn({ type: 'task.created', payload })
      return settle()
    }
    const forked = { ...task(), workspaceId: 'ws2' }

    it('opens it there, and reads it once more', async () => {
      const el = await mount()
      await publish('task.deleted', { id: 't1', workspaceId: 'ws1' })
      await created(forked)

      expect(replace.mock.calls).toEqual([[{ path: '/workspaces/ws2/tasks/t1', query: {} }]])
      expect(getTask.mock.calls.filter(([ws]) => ws === 'ws2')).toHaveLength(1)
      expect(gone(el)).toBeNull()
      expect(allow(el)).toBeTruthy()
    })

    it('stays there when the workspace it left says so late', async () => {
      const el = await mount()
      await created(forked)
      await publish('task.deleted', { id: 't1', workspaceId: 'ws1' })

      expect(getTask).toHaveBeenLastCalledWith('ws2', 't1')
      expect(gone(el)).toBeNull()
    })

    it('goes nowhere for another task, nor for one made where it is', async () => {
      await mount()
      await created({ ...forked, id: 't2' })
      await created({ ...forked, workspaceId: 'ws1' })

      expect(replace).not.toHaveBeenCalled()
    })

    it('takes the messages still queued along', async () => {
      const held = [{ id: 1, key: 'k1', text: 'and the docs', atts: [], refused: true, held: true }]
      localStorage.setItem('agentrq:queued:ws1:t1', JSON.stringify(held))
      await mount()
      await created(forked)

      expect(Object.keys(localStorage).join()).not.toContain('agentrq:queued:ws1:t1')
      expect(JSON.parse(localStorage.getItem('agentrq:queued:ws2:t1:k1'))).toMatchObject(held[0])
    })

    it('goes with the message that had it forked, and says why', async () => {
      getTask.mockResolvedValueOnce({ task: { ...task(), status: 'completed', messages: [] } })
      respondToTask.mockResolvedValue({ task: forked })
      const el = await mount()
      const box = el.querySelector('textarea')
      box.value = 'one more thing'
      box.dispatchEvent(new Event('input'))
      await settle()
      el.querySelector('form').dispatchEvent(new Event('submit'))
      await settle()
      const now = [...el.querySelectorAll('button')].find((b) => /send now/i.test(b.textContent + (b.getAttribute('aria-label') || '') + (b.title || '')))
      now?.click()
      await settle()

      expect(respondToTask).toHaveBeenCalledTimes(1)
      expect(replace).toHaveBeenCalledTimes(1)
      expect(getTask).toHaveBeenLastCalledWith('ws2', 't1')
      expect(useToasts().toasts.value.map((t) => t.message).join()).toContain('in a fork of its own')
      expect(Object.keys(localStorage).join()).not.toContain('agentrq:queued:ws1:t1')
    })
  })

  it('asks a page mode what became of the task', async () => {
    route.path = '/shared/k1/workspaces/ws1/tasks/t1'
    const el = await mount()
    read.mockRejectedValueOnce(Object.assign(new Error('gone'), { status: 404 }))

    await publish('task.deleted', { id: 't1', workspaceId: 'ws1' })

    expect(read).toHaveBeenCalledTimes(2)
    expect(gone(el).textContent).toContain('No longer shared')
  })
})
