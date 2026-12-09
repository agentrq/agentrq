// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Handing a task to another agent on its page: another agent picked on the
 * chip is staged, the reply box says whom Send hands the task to, and Send
 * hands it over with what was typed. The thread shows each handoff as a
 * divider, not a message.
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

const MODELS = { configId: 'model', currentModel: 'gpt-5', canSet: true, models: [{ id: 'gpt-5', name: 'GPT-5' }] }
const CODEX = { agent: 'codex-acp', name: 'codex', title: 'Codex', models: MODELS, effort: null }
const GEMINI = { agent: 'gemini', name: 'gemini', title: 'Gemini CLI' }
const WORKSPACE = { id: 'ws1', name: 'Ops', agentConnected: true, agentSupportsStop: true, agentClient: CODEX, agentModels: MODELS, agents: [CODEX, GEMINI] }
const divider = { id: 'd1', sender: 'human', text: 'Handed off · claude-code → codex-acp · gpt-5 · high', createdAt: '2026-12-03T09:00:00Z',
  metadata: { type: 'agent_handoff', from: 'claude-code', to: 'codex-acp', model: 'gpt-5', effort: 'high' } }
const task = () => ({ id: 't1', title: 'Fix', status: 'ongoing', assignee: 'agent', body: '', chosenAgent: 'codex-acp', toolCalls: [],
  messages: [{ id: 'h1', sender: 'human', text: 'fix it', createdAt: '2026-12-03T08:59:00Z' }, divider] })

const api = vi.hoisted(() => ({ handOffTask: vi.fn() }))
vi.mock('../src/api', () => ({
  getWorkspace: () => Promise.resolve({ workspace: WORKSPACE }),
  getTask: () => Promise.resolve({ task: task() }),
  fetchUser: () => Promise.resolve({ id: 'u1', name: 'Dev' }),
  fetchTasks: () => Promise.resolve({ tasks: [] }),
  respondToTask: vi.fn(),
  handOffTask: api.handOffTask,
  setAgentModel: vi.fn(),
  setAgentEffort: vi.fn(),
  setAgentMode: vi.fn(),
  fetchWorkspaceSession: () => Promise.resolve(null),
  fetchAcpModels: () => Promise.resolve(null),
  getAttachmentUrl: () => '',
  API_BASE_URL: '/api/v1',
}))

const { default: TaskDetailView } = await import('../src/views/TaskDetailView.vue')
const { useToasts } = await import('../src/composables/useToasts')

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
  const click = async (node) => {
    node.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    await settle()
  }
  const chip = () => el.querySelector('[data-test="agent-picker-chip"]')
  const box = () => el.querySelector('textarea')
  return {
    el, click, chip, box,
    notice: () => el.querySelector('[data-test="handoff-notice"]'),
    async stage(agent) {
      await click(chip())
      await click(document.body.querySelector(`[data-agent="${agent}"]`))
      await click(chip())
    },
    async send(text) {
      box().value = text
      box().dispatchEvent(new Event('input', { bubbles: true }))
      await settle()
      el.querySelector('form').dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
      await settle()
    },
  }
}

beforeEach(() => {
  while (mounted.length) mounted.pop().unmount()
  document.body.innerHTML = ''
  localStorage.clear()
  api.handOffTask.mockReset()
  useToasts().toasts.value.splice(0)
})

describe('a handoff on the task page', () => {
  it('shows each handoff as a divider naming the agents, not a message', async () => {
    const { el } = await mount()
    const line = el.querySelector('[data-test="handoff-divider"]')
    expect(line.getAttribute('aria-label')).toBe('Handed off · Claude Code → Codex · gpt-5 · high')
    expect(el.textContent.match(/Handed off/g)).toHaveLength(1)
  })

  it('stages another agent picked on the chip, and Send hands the task to it with what was typed', async () => {
    const { messages, ...handed } = task()
    api.handOffTask.mockResolvedValue({ task: { ...handed, status: 'notstarted', chosenAgent: 'gemini' } })
    const page = await mount()
    expect(page.notice()).toBeNull()
    await page.stage('gemini')
    expect(page.box().getAttribute('placeholder')).toBe('Hand this task to Gemini CLI… (Cmd ⌘ + Enter to send)')
    expect(page.notice().textContent).toContain('Send hands this task to Gemini CLI, which starts it over and reads the thread.')

    await page.send('Pick it up from the fork path')
    expect(api.handOffTask).toHaveBeenCalledWith('ws1', 't1', { agent: 'gemini', model: '', effort: '', text: 'Pick it up from the fork path' })
    expect(page.box().value).toBe('')
    expect(page.notice()).toBeNull()
    // The answer carries the task without its thread, which stays.
    expect(messages).toHaveLength(2)
    expect(page.el.querySelector('[data-test="handoff-divider"]')).toBeTruthy()
    // The task is the new agent's now: the chip shows it.
    expect(page.chip().getAttribute('aria-label')).toBe('Agent: Gemini CLI')
  })

  it('says why the server refused, and keeps the handoff staged with what was typed', async () => {
    api.handOffTask.mockRejectedValue(new Error("the task is already gemini's"))
    const page = await mount()
    await page.stage('gemini')
    await page.send('again')
    expect(useToasts().toasts.value.map((t) => t.message)).toContain("the task is already gemini's")
    expect(page.box().value).toBe('again')
    expect(page.notice()).toBeTruthy()
  })
})
