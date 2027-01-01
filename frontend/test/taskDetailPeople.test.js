// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Who did it, on a task several people work on, mounted for real: the coverage
 * gate does not see `.vue` files, and the promise — names only for someone
 * else, and nothing new for a person working alone — lives in the wiring.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: { view: 'x' } }),
  useRouter: () => ({ push: vi.fn(), back: vi.fn() }),
}))

vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: ref([]), isConnected: ref(false) }),
}))

vi.mock('../src/composables/useSpeechToText', () => ({
  useSpeechToText: () => ({
    isRecording: ref(false), isTranscribing: ref(false), isModelLoading: ref(false),
    modelProgress: ref(0), error: ref(null), isSupported: ref(false), toggleRecording: vi.fn(),
  }),
}))

vi.mock('../src/composables/useCachedTasks', () => ({
  cacheTask: vi.fn(),
  cacheTaskUpdate: (_cache, current, payload) => ({ ...current, ...payload }),
  sharedCache: () => null,
}))

const ME = 'u1'
let task
let transitions
const getTaskPeople = vi.fn()

const at = (minute) => `2026-09-22T07:0${minute}:00Z`
const permission = (id, extra, byUserId) => ({
  id, sender: 'agent', text: 'Run it?', createdAt: at(3), byUserId,
  metadata: { type: 'permission_request', request_id: id, requestId: id, tool_name: 'ls', toolName: 'ls', status: 'allow', ...extra },
})
const question = (id, status, byUserId) => ({
  id, sender: 'agent', text: 'Which?', createdAt: at(4), byUserId,
  metadata: {
    type: 'elicitation_request', mode: 'form', status, requestId: id,
    requestedSchema: { type: 'object', properties: { which: { type: 'string', title: 'Which' } } },
    content: status === 'accept' ? { which: 'a' } : undefined,
  },
})

/** A task another person created, wrote in, answered and moved. */
const shared = () => ({
  task: {
    id: 't1', workspaceId: 'ws1', title: 'Ship it', status: 'ongoing', assignee: 'agent', body: 'b', createdByUserId: 'u2',
    messages: [
      { id: 'm1', sender: 'human', text: 'mine', createdAt: at(0), byUserId: ME },
      { id: 'm2', sender: 'human', text: 'hers', createdAt: at(1), byUserId: 'u2' },
      { id: 'm3', sender: 'agent', text: 'Done.', createdAt: at(2) },
      { id: 'm4', sender: 'human', text: '👍', createdAt: at(2), byUserId: 'u2' },
      permission('p1', {}, 'u2'),
      permission('p2', { decidedBy: 'guard' }, 'u2'),
      permission('p3', {}, ME),
      question('q1', 'accept', 'u3'),
      question('q2', 'decline', 'u2'),
    ],
    toolCalls: [],
  },
  stateTransitions: [
    { toState: 'notstarted', createdAt: at(0), byUserId: 'u2' },
    { toState: 'ongoing', createdAt: at(1), byUserId: ME },
  ],
})

const people = [
  { id: 'u2', name: 'Ada', picture: 'https://example.com/ada.png' },
  { id: 'u3', former: true },
]

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true } }),
  getTask: () => Promise.resolve({ task, stateTransitions: transitions }),
  getTaskPeople: (...args) => getTaskPeople(...args),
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
  updateTaskAllowAllCommands: vi.fn(),
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
let app

async function mounted() {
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

const texts = (el, test) => [...el.querySelectorAll(`[data-test="${test}"]`)].map((n) => n.textContent.replace(/\s+/g, ' ').trim())
const titles = (el) => [...el.querySelectorAll('[data-testid="task-timeline"] li')].map((n) => n.getAttribute('title'))

beforeEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  localStorage.clear()
  getTaskPeople.mockReset().mockResolvedValue({ people })
  ;({ task, stateTransitions: transitions } = shared())
})

describe('a task of one person alone', () => {
  it('reads as it always has, and asks for no names', async () => {
    task.createdByUserId = ME
    task.messages = [
      { id: 'm1', sender: 'human', text: 'mine', createdAt: at(0), byUserId: ME },
      { id: 'm0', sender: 'human', text: 'from before names were kept', createdAt: at(1) },
      permission('p1', {}, ME),
    ]
    transitions = [{ toState: 'ongoing', createdAt: at(1), byUserId: ME }]
    const el = await mounted()

    expect(getTaskPeople).not.toHaveBeenCalled()
    expect(texts(el, 'person-writer')).toEqual(['You', 'You'])
    expect(texts(el, 'task-created-by')).toEqual([])
    expect(texts(el, 'answered-by')).toEqual([])
    expect(titles(el).join()).not.toContain('by ')
  })
})

describe('a task someone else worked on', () => {
  it('names them where they wrote, answered, moved and created it', async () => {
    const el = await mounted()

    expect(getTaskPeople).toHaveBeenCalledTimes(1)
    expect(getTaskPeople).toHaveBeenCalledWith('ws1', 't1')
    expect(texts(el, 'person-writer')).toEqual(['You', 'Ada'])
    expect(texts(el, 'task-created-by')).toEqual(['Created by Ada'])
    expect(el.querySelector('[data-test="task-created-by"] img').getAttribute('src')).toBe('https://example.com/ada.png')
    // The extension that decided stays named as it is, and one's own answer is not.
    expect(texts(el, 'answered-by')).toEqual(['Answered by Former member'])
    expect(el.textContent).toContain('Declined by Ada')
    // Both timelines, the wide one and the phone's: the change someone else made names them.
    expect(titles(el).map((t) => t.endsWith(' · by Ada'))).toEqual([true, false, true, false])
    expect([...el.querySelectorAll('[role="img"][aria-label]')].map((n) => n.getAttribute('aria-label'))).toContain('Ada reacted 👍')
  })

  it('says you created it when they only joined', async () => {
    task.createdByUserId = ME
    const el = await mounted()

    expect(texts(el, 'task-created-by')).toEqual(['DCreated by you'])
  })

  it('guesses no name while none is read', async () => {
    getTaskPeople.mockRejectedValue(new Error('down'))
    const el = await mounted()

    expect(texts(el, 'person-writer')).toEqual(['You', 'Member'])
    expect(el.textContent).not.toContain('Former member')
  })
})
