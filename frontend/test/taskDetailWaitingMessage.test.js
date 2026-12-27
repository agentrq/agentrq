// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A message the agent does not have yet, on the task's page mounted for real:
 * said on your own task, and never on somebody else's, whose page is not told
 * when the agent has it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
let path
let params
vi.mock('vue-router', async () => ({
  useRoute: () => ({ path, params, query: { view: 'x' } }),
  useRouter: () => ({ push, back: vi.fn() }),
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
}))

const notDelivered = { id: 'm3', sender: 'human', text: 'held back', createdAt: '2026-10-03T04:55:00Z', notDelivered: true }
const sendHeldMessage = vi.fn()
let workspaceExtra = {}
let messagesExtra = []

const task = () => ({
  id: 't1',
  title: 'Ship it',
  status: 'ongoing',
  assignee: 'agent',
  body: '',
  messages: [
    { id: 'm1', sender: 'human', text: 'do the thing', createdAt: '2026-10-03T04:00:00Z' },
    { id: 'm2', sender: 'human', text: 'and this', createdAt: '2026-10-03T04:50:00Z', waitsForAgent: true },
    notDelivered,
    ...messagesExtra,
  ],
  toolCalls: [],
})

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true, ...workspaceExtra } }),
  getTask: () => Promise.resolve({ task: task() }),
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
  sendPermissionVerdict: vi.fn(),
  respondToElicitation: vi.fn(),
  stopTask: vi.fn(),
  sendHeldMessage: (...args) => sendHeldMessage(...args),
  updateTaskAllowAllCommands: vi.fn(),
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
const { addPageModes } = await import('../src/pageModes')
const { useToasts } = await import('../src/composables/useToasts')

// Somebody else's work under a prefix, as an add-on brings it.
addPageModes([{
  name: 'crew',
  prefix: '/crew/:crewId',
  keyOf: (at) => /^\/crew\/([^/]+)/.exec(at)?.[1] || '',
  strip: (at) => at.replace(/^\/crew\/[^/]+/, '') || '/',
  to: (to) => to,
  readOnly: true,
  parts: { taskActions: { render: () => null } },
  event: (ev) => ev,
  lost: () => false,
  getTask: async () => ({ task: task(), workspace: { id: 'ws1', name: 'Ops' }, owner: { id: 'u2', name: 'Sam' } }),
  fileUrl: () => '',
  workspaces: () => [],
  loadedWorkspaces: () => true,
  loadWorkspaces: async () => {},
}])

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
let app

beforeEach(async () => {
  params = (await import('vue')).reactive({ id: 'ws1', taskId: 't1' })
  app?.unmount()
  app = null
  workspaceExtra = {}
  document.body.innerHTML = ''
  localStorage.clear()
  vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
  vi.setSystemTime(new Date('2026-10-03T05:00:00Z'))
})

afterEach(() => {
  // The view's clock is still ticking; stop it before jsdom goes away.
  app?.unmount()
  app = null
  vi.useRealTimers()
})

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(TaskDetailView) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

describe('a message the agent does not have yet', () => {
  it('says so on your own task', async () => {
    path = '/workspaces/ws1/tasks/t1'
    const el = await mount()
    expect(el.querySelectorAll('[data-test=not-with-agent]')).toHaveLength(1)
  })

  it('says nothing on a task read through a page mode', async () => {
    path = '/crew/c1/workspaces/ws1/tasks/t1'
    const el = await mount()
    expect(el.textContent).toContain('and this')
    expect(el.querySelector('[data-test=not-with-agent]')).toBeNull()
  })
})

describe('a message a stop kept from the agent', () => {
  afterEach(() => { messagesExtra = [] })

  it('says so, with Send, on a Slack reply and on a single emoji', async () => {
    path = '/workspaces/ws1/tasks/t1'
    messagesExtra = [
      { id: 'm4', sender: 'agent', text: 'done', createdAt: '2026-10-03T04:56:00Z' },
      { id: 'm5', sender: 'slack', text: 'from slack', createdAt: '2026-10-03T04:57:00Z', notDelivered: true },
      { id: 'm6', sender: 'human', text: '👍', createdAt: '2026-10-03T04:58:00Z', notDelivered: true },
    ]
    sendHeldMessage.mockReset().mockReturnValue(new Promise(() => {}))
    const el = await mount()
    const rows = [...el.querySelectorAll('[data-test=not-delivered]')]
    expect(rows).toHaveLength(3)

    rows[1].querySelector('button').click()
    await settle()
    expect(sendHeldMessage.mock.calls).toEqual([['ws1', 't1', 'm5']])
  })

  const label = (el) => el.querySelector('[data-test=not-delivered]')
  const sendButton = (el) => label(el).querySelector('button')

  it('says it was not delivered, and sends it once when asked', async () => {
    path = '/workspaces/ws1/tasks/t1'
    let answer
    sendHeldMessage.mockReset().mockReturnValue(new Promise((resolve) => { answer = resolve }))
    const el = await mount()
    expect(el.querySelectorAll('[data-test=not-delivered]')).toHaveLength(1)
    expect(label(el).textContent).toContain('Not delivered')

    const button = sendButton(el)
    button.click()
    await settle()
    expect(button.disabled).toBe(true)
    button.dispatchEvent(new Event('click'))
    expect(sendHeldMessage.mock.calls).toEqual([['ws1', 't1', 'm3']])

    const sent = task()
    sent.messages[2] = { ...notDelivered, notDelivered: undefined }
    answer({ task: sent })
    await settle()
    expect(label(el)).toBeNull()
  })

  it('keeps what was heard meanwhile over a late answer', async () => {
    path = '/workspaces/ws1/tasks/t1'
    let answer
    sendHeldMessage.mockReset().mockReturnValue(new Promise((resolve) => { answer = resolve }))
    const el = await mount()
    sendButton(el).click()
    await settle()
    // A Stop since: the message is held again.
    events.value = [{ type: 'task.updated', payload: { ...task(), updatedAt: '2026-10-03T05:00:00Z' } }]
    await settle()
    const sent = task()
    sent.messages[2] = { ...notDelivered, notDelivered: undefined }
    answer({ task: sent })
    await settle()
    expect(label(el)).not.toBeNull()
  })

  it('paints no other task with an answer that comes after leaving', async () => {
    path = '/workspaces/ws1/tasks/t1'
    let answer
    sendHeldMessage.mockReset().mockReturnValue(new Promise((resolve) => { answer = resolve }))
    const el = await mount()
    sendButton(el).click()
    params.taskId = 't2'
    await settle()
    answer({ task: { ...task(), title: 'Another', messages: [] } })
    await settle()
    expect(el.textContent).not.toContain('Another')
  })

  it('stays, and says why, when it cannot be sent', async () => {
    path = '/workspaces/ws1/tasks/t1'
    sendHeldMessage.mockReset().mockRejectedValue(new Error('the workspace is archived'))
    const el = await mount()
    sendButton(el).click()
    await settle()
    expect(sendButton(el).disabled).toBe(false)
    expect(useToasts().toasts.value.map((t) => t.message)).toContain('Failed to send the message: the workspace is archived')
  })

  it('waits for the turn to end rather than send into the middle of it', async () => {
    path = '/workspaces/ws1/tasks/t1'
    workspaceExtra = { agentSupportsStop: true }
    const el = await mount()
    expect(label(el).textContent).toContain('Not delivered · send it when the agent finishes')
    expect(sendButton(el).disabled).toBe(true)
  })

  it('offers no sending on a task read through a page mode', async () => {
    path = '/crew/c1/workspaces/ws1/tasks/t1'
    const el = await mount()
    expect(label(el).textContent).toContain('Not delivered')
    expect(label(el).querySelector('button')).toBeNull()
  })
})
