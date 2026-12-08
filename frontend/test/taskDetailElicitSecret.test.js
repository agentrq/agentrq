// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * An agent's request for a secret, on the task page: the card opens the
 * secure page, and its Decline closes the link as well as the question.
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

let metadata
const task = () => ({
  id: 't1', title: 'Ship it', status: 'ongoing', assignee: 'agent', body: '', toolCalls: [],
  messages: [{ id: 'm2', sender: 'agent', text: 'The hook needs its secret.', createdAt: '2026-09-22T07:01:00Z', metadata }],
})

const api = vi.hoisted(() => ({ respondToElicitation: null, declineSecretRequest: null }))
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
  respondToElicitation: (...a) => api.respondToElicitation(...a),
  declineSecretRequest: (...a) => api.declineSecretRequest(...a),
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

beforeEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  localStorage.clear()
  metadata = {
    type: 'elicitation_request', mode: 'secret', status: 'pending', requestId: 'r1', secretName: 'PD_SECRET',
    url: 'https://rq.example/secrets/request/tok', expiresAt: new Date(Date.now() + 600000).toISOString(),
  }
  api.respondToElicitation = vi.fn().mockResolvedValue({})
  api.declineSecretRequest = vi.fn().mockResolvedValue({ name: 'PD_SECRET', agentWaiting: true })
})

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(TaskDetailView) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots, attrs }) => () => h('a', { ...attrs, href: p.to }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}
const q = (el, t) => el.querySelector(`[data-test="${t}"]`)

describe('a request for a secret', () => {
  it('opens the secure page by its link', async () => {
    const el = await mount()
    expect(el.textContent).toContain('The agent asks for the secret PD_SECRET.')
    expect(q(el, 'elicit-secret-open').getAttribute('href')).toBe('/secrets/request/tok')
    expect(q(el, 'elicit-secret-no-link')).toBeNull()
  })

  it('declines by the link, closing it, and shows the card answered', async () => {
    const el = await mount()
    q(el, 'elicit-secret-decline').click()
    await settle()
    expect(api.declineSecretRequest).toHaveBeenCalledWith('tok')
    expect(api.respondToElicitation).not.toHaveBeenCalled()
    expect(q(el, 'elicit-secret-decline')).toBeNull()
  })

  it('declines the question alone when its link is gone, or says why it failed', async () => {
    api.declineSecretRequest = vi.fn().mockRejectedValue(Object.assign(new Error('not found'), { status: 404 }))
    let el = await mount()
    q(el, 'elicit-secret-decline').click()
    await settle()
    expect(api.respondToElicitation).toHaveBeenCalledWith('ws1', 't1', 'r1', 'decline', undefined)

    api.respondToElicitation.mockClear()
    api.declineSecretRequest = vi.fn().mockRejectedValue(Object.assign(new Error('down'), { status: 500 }))
    el = await mount()
    q(el, 'elicit-secret-decline').click()
    await settle()
    expect(api.respondToElicitation).not.toHaveBeenCalled()
    expect(q(el, 'elicit-secret-decline')).not.toBeNull()
  })

  it('says a missing link, and declines the question alone', async () => {
    metadata.url = ''
    const el = await mount()
    expect(q(el, 'elicit-secret-open')).toBeNull()
    expect(q(el, 'elicit-secret-no-link').textContent).toBe('The link is missing: decline, and the agent can ask again.')
    q(el, 'elicit-secret-decline').click()
    await settle()
    expect(api.declineSecretRequest).not.toHaveBeenCalled()
    expect(api.respondToElicitation).toHaveBeenCalledWith('ws1', 't1', 'r1', 'decline', undefined)
  })
})
