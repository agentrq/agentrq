// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The answer a native agent is still writing, in the task view: shown as it
 * arrives and after a refresh mid-turn, with a line of its reasoning on the
 * working row, and replaced in place by the stored reply. A draft never ends
 * the turn: only the footer does.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'ws1', taskId: 't1' } }),
  useRouter: () => ({ push: vi.fn() }),
}))

const events = ref([])
const handlers = new Set()
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({
    connect() {}, disconnect() {}, events, isConnected: ref(false),
    onEvent(fn) { handlers.add(fn) },
  }),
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

const WORKSPACE = { id: 'ws1', name: 'Ops', agentConnected: true, agentSupportsStop: true }
const fromHuman = { id: 'h1', sender: 'human', text: 'fix it', createdAt: '2026-12-03T09:00:00Z' }
const reply = { id: 'a1', sender: 'agent', text: 'Found it.\n\nThe fix is in, and the tests pass.', createdAt: '2026-12-03T09:01:00Z' }
const footer = { id: 'u1', sender: 'agent', text: '', metadata: { type: 'agent_usage' }, createdAt: '2026-12-03T09:01:01Z' }

const task = (messages, status = taskStatus) => ({
  id: 't1', title: 'Fix', status, assignee: 'agent', body: taskBody, messages, toolCalls: [], chosenAgent: chosen,
})

let snapshot = null
let taskStatus = 'ongoing'
let taskBody = ''
let chosen = ''
let opened = [fromHuman]

vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: WORKSPACE }),
  getTask: () => Promise.resolve({ task: task(opened), agentDraft: snapshot }),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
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

  const frame = async (payload) => {
    for (const fn of handlers) fn({ type: 'agent.draft', payload: { taskId: 't1', ...payload } })
    await settle()
  }
  const taskEvent = async (messages) => {
    events.value = [...events.value, { type: 'reply.received', payload: task(messages) }]
    await settle()
  }
  return {
    el, frame, taskEvent,
    draft: () => el.querySelector('[data-testid="agent-draft"]'),
    thought: () => el.querySelector('[data-testid="agent-working-thought"]'),
    working: () => el.querySelector('[data-testid="agent-working"]'),
  }
}

beforeEach(() => {
  while (mounted.length) mounted.pop().unmount()
  handlers.clear()
  document.body.innerHTML = ''
  localStorage.clear()
  events.value = []
  snapshot = null
  taskStatus = 'ongoing'
  taskBody = ''
  chosen = ''
  opened = [fromHuman]
})

describe('the agent\'s draft in the task view', () => {
  it('shows the answer so far on a page opened mid-turn, with its reasoning on the working row', async () => {
    snapshot = { turn: 7, text: 'Found it.', thought: 'Reading the handler.' }
    const page = await mount()
    expect(page.draft().textContent).toContain('Found it.')
    expect(page.draft().textContent).toContain('Agent · writing…')
    expect(page.thought().textContent).toBe('Reading the handler.')
    expect(page.working().contains(page.thought())).toBe(true)
  })

  // A task that names its agent says which one is at work.
  it("names the task's own agent on the working row and the draft", async () => {
    chosen = 'claude-code'
    snapshot = { turn: 7, text: 'Found it.' }
    const page = await mount()
    expect(page.draft().textContent).toContain('Claude Code · writing…')
    expect(page.working().textContent).toContain('Claude Code is working')
  })

  it('grows as frames arrive, and never ends the turn', async () => {
    const page = await mount()
    expect(page.draft()).toBe(null)
    await page.frame({ turn: 7, offset: 0, text: 'Found', full: true, thought: 'Looking.' })
    await page.frame({ turn: 7, offset: 5, text: ' it.\n\nThe fix', full: false, thought: 'Looking.' })
    expect(page.draft().querySelectorAll('.md-body > div')).toHaveLength(2)
    expect(page.draft().textContent).toContain('The fix')
    expect(page.working()).not.toBe(null)
    expect(page.thought().textContent).toBe('Looking.')
  })

  it('is replaced in place by the stored reply, which does not animate in', async () => {
    const page = await mount()
    await page.frame({ turn: 7, offset: 0, text: 'Found it.\n\nThe fix is in', full: true, thought: '' })
    const before = page.draft().previousElementSibling
    expect(page.thought()).toBe(null)

    await page.taskEvent([fromHuman, reply])
    expect(page.draft()).toBe(null)
    const shown = [...page.el.querySelectorAll('.group')].find((n) => n.textContent.includes('the tests pass'))
    expect(shown.previousElementSibling).toBe(before)
    expect(shown.className).not.toContain('animate-in')
    expect(page.working()).not.toBe(null) // the reply alone does not end the turn

    await page.frame({ done: true })
    await page.taskEvent([fromHuman, reply, footer])
    expect(page.working()).toBe(null)
    expect(page.draft()).toBe(null)
  })

  it('is shown on a task the agent marked completed before writing its answer, until the footer', async () => {
    taskStatus = 'completed'
    const page = await mount()
    const turn = Date.parse('2026-12-03T09:00:30Z')
    await page.frame({ turn, offset: 0, text: 'All done: the fix', full: true, thought: '' })
    expect(page.draft().textContent).toContain('All done: the fix')
    expect(page.working()).toBe(null) // not working on the task, but still writing

    // The footer ends it even if its done frame was lost.
    const ended = { ...footer, metadata: { type: 'agent_usage', reportedAt: '2026-12-03T09:01:01Z' } }
    await page.taskEvent([fromHuman, ended])
    expect(page.draft()).toBe(null)
  })

  it('closes the description as it starts on a new task, so the reply lands where it was', async () => {
    taskBody = 'Explain Bloom filters'
    opened = []
    const page = await mount()
    const open = () => page.el.querySelector('button[title="Collapse details"]')
    expect(open()).not.toBe(null)
    await page.frame({ turn: 7, offset: 0, text: 'A Bloom', full: true, thought: '' })
    expect(open()).toBe(null)
  })

  it('leaves the description as it is on a task that already has a conversation', async () => {
    taskBody = 'Explain Bloom filters'
    const page = await mount()
    const open = () => page.el.querySelector('button[title="Collapse details"]')
    expect(open()).toBe(null)
    page.el.querySelector('.truncate.cursor-pointer').click() // the person opens it to read it again
    await settle()
    expect(open()).not.toBe(null)
    await page.frame({ turn: 7, offset: 0, text: 'A Bloom', full: true, thought: '' })
    expect(page.draft()).not.toBe(null)
    expect(open()).not.toBe(null)
  })

  it('shows nothing for a draft of only blank space', async () => {
    const page = await mount()
    await page.frame({ turn: 7, offset: 0, text: '\n\n', full: true, thought: '' })
    expect(page.draft()).toBe(null)
  })
})
