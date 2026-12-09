// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The order of the controls in a task's reply box. YOLO keeps the place it had
 * before the model and effort chip existed, straight after Emoji, and the chip
 * comes after it, as in the New Task form.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'ws1', taskId: 't1' } }),
  useRouter: () => ({ push: vi.fn() }),
}))

vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, events: ref([]), isConnected: ref(false), onEvent() {} }),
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

const MODELS = { configId: 'model', currentModel: 'gpt-5', canSet: true, models: [{ id: 'gpt-5', name: 'GPT-5' }, { id: 'gpt-5-mini', name: 'GPT-5 mini' }] }
const WORKSPACE = { id: 'ws1', name: 'Ops', agentConnected: true, agentClient: { name: 'codex-acp', title: 'Codex' }, agentModels: MODELS }

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: WORKSPACE }),
  getTask: () => Promise.resolve({ task: { id: 't1', title: 'Fix', status: 'ongoing', assignee: 'agent', body: '', messages: [], toolCalls: [] } }),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  fetchWorkspaceSession: () => Promise.resolve(null),
  fetchAcpModels: () => Promise.resolve(null),
  setAgentModel: vi.fn(),
  setAgentEffort: vi.fn(),
  setAgentMode: vi.fn(),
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
})

describe('the task reply box', () => {
  it('keeps YOLO straight after Emoji, with the model chip after it', async () => {
    const el = await mount()
    const emoji = el.querySelector('button[aria-label="Emoji"]').parentElement
    const yolo = [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === 'YOLO')
    const chip = el.querySelector('[data-test="agent-picker-chip"]')
    expect(chip).not.toBeNull()
    expect(emoji.nextElementSibling).toBe(yolo)
    expect(yolo.compareDocumentPosition(chip) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})
