// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A question asking for a date and time, mounted for real: the time is picked
 * on the account's clock (DateTimeInput), never the browser's datetime-local,
 * and the fields are the chat's own size, as the A2UI cards' are.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: { view: 'x' } }),
  useRouter: () => ({ push, back: vi.fn() }),
}))

vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: () => () => {}, events: ref([]), isConnected: ref(false) }),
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

const respondToElicitation = vi.fn(() => Promise.resolve({}))

const task = () => ({
  id: 't1',
  title: 'Book it',
  status: 'ongoing',
  assignee: 'agent',
  body: '',
  messages: [
    {
      id: 'm2', sender: 'agent', text: 'When?', createdAt: new Date().toISOString(),
      metadata: {
        type: 'elicitation_request', mode: 'form', status: 'pending', requestId: 'r1',
        requestedSchema: {
          type: 'object',
          properties: {
            at: { type: 'string', format: 'date-time', title: 'At' },
            email: { type: 'string', format: 'email', title: 'Email' },
          },
        },
      },
    },
  ],
  toolCalls: [],
})

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true } }),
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
  respondToElicitation,
  stopTask: vi.fn(),
  updateTaskAllowAllCommands: vi.fn(),
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
const { fieldClass } = await import('../src/utils/formStyles.js')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
let app

beforeEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  localStorage.clear()
  respondToElicitation.mockClear()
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

describe('a question asking for a date and time', () => {
  it('picks the time on the account clock, not with datetime-local', async () => {
    const el = await mount()
    expect(el.querySelector('input[type=datetime-local], input[type=time]')).toBeNull()
    const picker = el.querySelector('[data-test="elicit-datetime"]')
    expect(picker, 'the date-time field should be a DateTimeInput').not.toBeNull()
    expect(picker.querySelector('[data-test="datetime-date"]')).not.toBeNull()
  })

  it('draws its fields at the chat size the A2UI cards use', async () => {
    const el = await mount()
    const chat = fieldClass(false, { size: 'chat' }).split(' ')
    const email = el.querySelector('input[type=email]')
    for (const c of chat) expect(email.classList.contains(c), `email field lacks ${c}`).toBe(true)
    const picker = el.querySelector('[data-test="elicit-datetime"]')
    for (const c of chat) expect(picker.classList.contains(c), `date-time field lacks ${c}`).toBe(true)
  })

  it('sends the date and time picked', async () => {
    const el = await mount()
    const date = el.querySelector('[data-test="datetime-date"]')
    date.value = '2026-12-01'
    date.dispatchEvent(new Event('input'))
    await settle()
    const submit = [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Submit')
    submit.click()
    await settle()
    expect(respondToElicitation).toHaveBeenCalledWith('ws1', 't1', 'r1', 'accept', { at: '2026-12-01T00:00' })
  })
})
