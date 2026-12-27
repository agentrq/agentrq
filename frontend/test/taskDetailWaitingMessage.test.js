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
vi.mock('vue-router', () => ({
  useRoute: () => ({ path, params: { id: 'ws1', taskId: 't1' }, query: { view: 'x' } }),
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

const task = () => ({
  id: 't1',
  title: 'Ship it',
  status: 'ongoing',
  assignee: 'agent',
  body: '',
  messages: [
    { id: 'm1', sender: 'human', text: 'do the thing', createdAt: '2026-10-03T04:00:00Z' },
    { id: 'm2', sender: 'human', text: 'and this', createdAt: '2026-10-03T04:50:00Z', waitsForAgent: true },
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

beforeEach(() => {
  app?.unmount()
  app = null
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
