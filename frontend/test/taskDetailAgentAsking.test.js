// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The task's working line when the agent is stopped on a question in its
 * terminal (#1669).
 *
 * A turn waiting on an answer typed into the terminal still has no usage
 * footer, so the line kept saying the agent was working, for hours, on the
 * screen the person was looking at. It must say who it waits for, and lead
 * to the terminal.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'ws1', taskId: 't1' } }),
  useRouter: () => ({ push }),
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

const WORKSPACE = { id: 'ws1', name: 'Ops', agentConnected: true, agentSupportsStop: true }

const workingTask = () => ({
  id: 't1',
  title: 'Ship it',
  status: 'ongoing',
  assignee: 'agent',
  body: '',
  messages: [{ id: 'h1', sender: 'human', text: 'do the thing', createdAt: '2026-09-22T07:00:00Z' }],
  toolCalls: [],
})

const fetchWorkspaceSession = vi.fn(() => Promise.resolve({ id: 'sess9', kind: 'claude-code', status: 'running' }))

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: WORKSPACE }),
  getTask: () => Promise.resolve({ task: workingTask() }),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  fetchWorkspaceSession: (...args) => fetchWorkspaceSession(...args),
  fetchWorkspaceSessions: () => Promise.resolve([]),
  getTerminalText: () => Promise.resolve({ question: 'Do you want to proceed?' }),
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
  recordTelemetry: () => Promise.resolve(),
  TELEMETRY_UI_AUTOSCROLL_PAUSE: 'ui_autoscroll_pause',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { resetAutoscrollPauses } = await import('../src/composables/useChatMinimap')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const mounted = []

async function mount(asking, onShows, more = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(TaskDetailView, { onShowsQuestion: onShows, onShowsNoAnswer: more.onShowsNoAnswer }) })
  mounted.push(app)
  const pinia = createPinia()
  app.use(pinia)
  setActivePinia(pinia)
  const store = useWorkspaceStore()
  store.workspaces = [{ ...WORKSPACE, agentAsking: asking, noAnswerSince: more.noAnswerSince, noAnswerSessionId: 'sess9', noAnswerTaskIds: more.noAnswerTaskIds ?? ['t1'] }]
  app.component('RouterLink', {
    props: ['to'],
    setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()),
  })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  const line = () => el.querySelector('[data-testid="agent-working"]')
  const link = () => el.querySelector('[data-testid="agent-asking-terminal"]')
  return { el, store, line, link }
}

beforeEach(() => {
  while (mounted.length) mounted.pop().unmount()
  document.body.innerHTML = ''
  events.value = []
  fetchWorkspaceSession.mockClear()
  push.mockClear()
})

describe('the working line while a question waits in the terminal', () => {
  it('says the agent is working, with no link, when nothing waits', async () => {
    const { line, link } = await mount(false)
    expect(line().textContent).toContain('is working')
    expect(line().className).not.toContain('yellow')
    expect(link()).toBeNull()
  })

  it('turns yellow, says it waits for you, and links to the terminal', async () => {
    const { line, link } = await mount(true)
    expect(line().textContent).toContain('is waiting for you in its terminal')
    expect(line().textContent).not.toContain('is working')
    expect(line().className).toContain('yellow')
    expect(fetchWorkspaceSession).toHaveBeenCalledWith('ws1')
    expect(link().getAttribute('href')).toBe('/sessions/sess9')
  })

  it('is one line until opened, and the next question keeps that choice', async () => {
    const { el, store } = await mount(true)
    const text = () => el.querySelector('[data-testid="agent-asking-question"]')
    const toggle = () => el.querySelector('[data-testid="agent-asking-toggle"]')
    const next = async () => {
      store.updateAgentAsking('ws1', false)
      await settle()
      expect(text()).toBeNull()
      expect(toggle()).toBeNull()
      store.updateAgentAsking('ws1', true)
      await settle()
    }
    expect(text()).toBeNull()
    expect(toggle().textContent).toBe('Show')
    await next()
    expect(text()).toBeNull()
    toggle().click()
    await settle()
    expect(text().textContent).toBe('Do you want to proceed?')
    expect(toggle().textContent).toBe('Hide')
    expect(toggle().getAttribute('aria-expanded')).toBe('true')
    await next()
    expect(text().textContent).toBe('Do you want to proceed?')
    toggle().click()
    await settle()
    expect(text()).toBeNull()
  })

  it('brings the opened question into view, and to its end', async () => {
    const tall = vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(900)
    const { el } = await mount(true)
    const toggle = () => el.querySelector('[data-testid="agent-asking-toggle"]')
    const pane = toggle().closest('.overflow-y-auto')
    pane.scrollTop = 0
    toggle().click()
    await settle()
    expect(pane.scrollTop).toBe(900)
    expect(el.querySelector('[data-testid="agent-asking-question"]').scrollTop).toBe(900)
    tall.mockRestore()
  })

  it('brings a question opened by hand into view while autoscroll is paused', async () => {
    const tall = vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(900)
    const { el } = await mount(true)
    await vi.waitFor(() => expect(el.querySelector('[data-testid="chat-minimap-autoscroll"]')).not.toBeNull())
    el.querySelector('[data-testid="chat-minimap-autoscroll"]').click()
    await settle()
    const toggle = el.querySelector('[data-testid="agent-asking-toggle"]')
    const pane = toggle.closest('.overflow-y-auto')
    pane.scrollTop = 0
    toggle.click()
    await settle()
    expect(pane.scrollTop).toBe(900)
    tall.mockRestore()
    resetAutoscrollPauses()
  })

  it('keeps a chat at its end there when the minimap narrows it, and no other', async () => {
    const { el } = await mount(true)
    const minimap = () => el.querySelector('[data-testid="chat-minimap-autoscroll"]')
    const pane = el.querySelector('[data-testid="agent-asking-toggle"]').closest('.overflow-y-auto')
    expect(minimap()).toBeNull()
    // Drawn with the minimap, the text wraps onto more lines.
    let height = 900
    const tall = vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(() => (minimap() ? height + 200 : height))
    pane.scrollTop = 900
    pane.dispatchEvent(new Event('scroll'))
    await vi.waitFor(() => expect(minimap()).not.toBeNull())
    await settle()
    expect(pane.scrollTop).toBe(1100)

    height = -200
    pane.dispatchEvent(new Event('scroll'))
    await vi.waitFor(() => expect(minimap()).toBeNull())
    height = 900
    pane.scrollTop = 100
    pane.dispatchEvent(new Event('scroll'))
    await vi.waitFor(() => expect(minimap()).not.toBeNull())
    await settle()
    expect(pane.scrollTop).toBe(100)
    tall.mockRestore()
  })

  it('tells the workspace whether it shows the question', async () => {
    const told = vi.fn()
    const { store } = await mount(true, told)
    expect(told).toHaveBeenLastCalledWith(true)
    store.updateAgentAsking('ws1', false)
    await settle()
    expect(told).toHaveBeenLastCalledWith(false)
    mounted.pop().unmount()
    expect(told).toHaveBeenLastCalledWith(false)
  })

  it('goes back to working once the question is answered', async () => {
    const { store, line, link } = await mount(true)
    store.updateAgentAsking('ws1', false)
    await settle()
    expect(line().textContent).toContain('is working')
    expect(line().className).not.toContain('yellow')
    expect(link()).toBeNull()
  })

  it('still says it waits, without a link, when the session cannot be read', async () => {
    fetchWorkspaceSession.mockImplementationOnce(() => Promise.reject(new Error('gone')))
    const { line, link } = await mount(true)
    expect(line().textContent).toContain('is waiting for you in its terminal')
    expect(link()).toBeNull()
  })
})

describe('a task whose agent does not answer', () => {
  const banner = (el) => el.querySelector('[data-testid="no-answer"]')

  it('says so above the chat and tells the workspace, until it answers', async () => {
    const told = vi.fn()
    const { el, store } = await mount(false, undefined, {
      noAnswerSince: new Date(Date.now() - 11 * 60_000).toISOString(),
      onShowsNoAnswer: told,
    })
    expect(banner(el).textContent).toContain('No answer for 11 minutes')
    expect(told).toHaveBeenLastCalledWith(true)
    store.updateNoAnswer('ws1', null)
    await settle()
    expect(banner(el)).toBeNull()
    expect(told).toHaveBeenLastCalledWith(false)
    mounted.pop().unmount()
    expect(told).toHaveBeenLastCalledWith(false)
  })

  it('says nothing from a copy of a workspace the list has not got', async () => {
    const quiet = { noAnswerSince: new Date(Date.now() - 11 * 60_000).toISOString(), noAnswerTaskIds: ['t1'] }
    Object.assign(WORKSPACE, quiet)
    const { el, store } = await mount(false, undefined, quiet)
    store.workspaces = []
    await settle()
    expect(banner(el)).toBeNull()
    delete WORKSPACE.noAnswerSince
    delete WORKSPACE.noAnswerTaskIds
  })

  it('offers nothing in a task of another agent', async () => {
    const told = vi.fn()
    const { el } = await mount(false, undefined, {
      noAnswerSince: new Date(Date.now() - 11 * 60_000).toISOString(),
      noAnswerTaskIds: ['t2'],
      onShowsNoAnswer: told,
    })
    expect(banner(el)).toBeNull()
    expect(told).toHaveBeenLastCalledWith(false)
  })
})
