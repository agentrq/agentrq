// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The task header's Copy link button and its L key, mounted for real: the
 * coverage gate does not see `.vue` files, and the promise is in the wiring.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/workspaces/ws1/tasks/t1', params: { id: 'ws1', taskId: 't1' }, query: { view: 'x' } }),
  // A server behind a reverse proxy under /agentrq: the router's href carries it.
  useRouter: () => ({ push, back: vi.fn(), resolve: (path) => ({ href: `/agentrq${path}` }) }),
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
  status: 'completed',
  assignee: 'agent',
  body: '',
  messages: [
    { id: 'm1', sender: 'human', text: 'do the thing', createdAt: '2026-09-22T07:00:00Z' },
    { id: 'm2', sender: 'agent', text: 'done', createdAt: '2026-09-22T07:01:00Z' },
  ],
  toolCalls: [],
})

const forkTask = vi.fn()
const recordTelemetry = vi.fn()

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: { id: 'ws1', name: 'Ops', agentConnected: true } }),
  getTask: () => Promise.resolve({ task: task() }),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  forkTask: (...args) => forkTask(...args),
  serverOrigin: () => Promise.resolve('https://agentrq.example'),
  recordTelemetry: (...args) => recordTelemetry(...args),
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
  TELEMETRY_UI_COPY_LINK: 'ui.copy_link',
  TELEMETRY_UI_COPY_MARKDOWN: 'ui.copy_markdown',
  TELEMETRY_UI_SHORTCUT_USE: 'ui.shortcut_use',
  TELEMETRY_UI_TRAJECTORY_VIEW: 'ui.trajectory_view',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
const { useToasts } = await import('../src/composables/useToasts')
const { resetShortcuts } = await import('../src/composables/useKeyboardShortcuts')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const mounted = []
const writeText = vi.fn()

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
  return { el, button: () => el.querySelector('[data-test="task-copy-link"]') }
}

const lastToast = () => useToasts().toasts.value.at(-1)
const URL = 'https://agentrq.example/agentrq/workspaces/ws1/tasks/t1'

beforeEach(() => {
  while (mounted.length) mounted.pop().unmount()
  resetShortcuts()
  document.body.innerHTML = ''
  localStorage.clear()
  writeText.mockReset().mockResolvedValue()
  recordTelemetry.mockReset()
  Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
  useToasts().toasts.value.splice(0)
})

describe('Copy link', () => {
  it('is an icon button named for its key', async () => {
    const { button } = await mount()
    expect(button().getAttribute('aria-label')).toBe('Copy link (L)')
  })

  it("copies the task's web address and says so", async () => {
    const { button } = await mount()
    button().click()
    await settle()
    expect(writeText).toHaveBeenCalledWith(URL)
    expect(lastToast()).toMatchObject({ message: 'Link copied', type: 'success' })
    // Counted like every other link copy.
    expect(recordTelemetry).toHaveBeenCalledWith('ui.copy_link', 'ws1')
  })

  it('does the same on L', async () => {
    await mount()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'l' }))
    await settle()
    expect(writeText).toHaveBeenCalledWith(URL)
  })

  it('leaves L alone while typing', async () => {
    const { el } = await mount()
    const input = document.createElement('input')
    el.appendChild(input)
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'l', bubbles: true }))
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'l', ctrlKey: true }))
    await settle()
    expect(writeText).not.toHaveBeenCalled()
  })

  it('says so when the clipboard refuses', async () => {
    writeText.mockRejectedValue(new Error('not focused'))
    const { button } = await mount()
    button().click()
    await settle()
    expect(lastToast()).toMatchObject({ message: 'Could not copy to the clipboard.', type: 'error' })
    expect(recordTelemetry).not.toHaveBeenCalled()
  })
})
