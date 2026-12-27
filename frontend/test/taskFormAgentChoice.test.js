// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The model and effort picked in the New Task form are the new task's alone:
 * sent with it, never to the running agent, whose other tasks they would move.
 * A scheduled task's edit shows its pick and sends it back.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'

const route = { params: { id: 'ws1' }, query: {} }
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))
vi.mock('../src/composables/useSpeechToText', () => ({
  useSpeechToText: () => ({
    isRecording: ref(false), isTranscribing: ref(false), isModelLoading: ref(false), modelProgress: ref(0),
    error: ref(null), isSupported: ref(false), toggleRecording: vi.fn(),
  }),
}))
vi.mock('../src/composables/useUntitledTaskTitles', () => ({ nameUntitledTask: vi.fn() }))

const WORKSPACE = {
  id: 'ws1', name: 'ops', agentConnected: true, agentClient: { name: 'codex-acp', title: 'Codex' },
  agentModels: { configId: 'model', currentModel: 'gpt-5', canSet: true, models: [{ id: 'gpt-5', name: 'GPT-5' }, { id: 'gpt-5-mini', name: 'GPT-5 mini' }] },
  agentEffort: { canSet: true, currentEffort: 'medium', efforts: [{ id: 'low', name: 'Low' }, { id: 'medium', name: 'Medium' }, { id: 'high', name: 'High' }] },
}
const api = vi.hoisted(() => ({
  createTask: vi.fn(), updateScheduledTask: vi.fn(), getTask: vi.fn(), setAgentModel: vi.fn(), setAgentEffort: vi.fn(),
  fetchWorkspaceSessions: vi.fn(), fetchMachines: vi.fn(), launchAgent: vi.fn(),
}))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  getWorkspace: () => Promise.resolve({ workspace: WORKSPACE }),
  fetchEvents: () => Promise.resolve({ events: [] }),
  fetchWorkflows: () => Promise.resolve({ workflows: [] }),
  fetchWorkspaceSession: () => Promise.resolve(null),
  createTask: (...a) => api.createTask(...a),
  updateScheduledTask: (...a) => api.updateScheduledTask(...a),
  getTask: (...a) => api.getTask(...a),
  setAgentModel: (...a) => api.setAgentModel(...a),
  setAgentEffort: (...a) => api.setAgentEffort(...a),
  fetchWorkspaceSessions: (...a) => api.fetchWorkspaceSessions(...a),
  fetchMachines: (...a) => api.fetchMachines(...a),
  launchAgent: (...a) => api.launchAgent(...a),
}))

const { default: TaskFormView } = await import('../src/views/TaskFormView.vue')
const { useToasts } = await import('../src/composables/useToasts')
const { loadAcpRegistry, resetAcpRegistry } = await import('../src/composables/useAcpRegistry')

const settle = () => new Promise((r) => setTimeout(r, 30))
const press = async (node) => {
  node.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
  await settle()
}
let app

async function mount(params) {
  route.params = params
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(TaskFormView) })
  app.use(createPinia())
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

// An edit is sent only once something was changed in it.
async function rename(el) {
  const title = el.querySelector('#taskForm input')
  title.value = 'Nightly run'
  title.dispatchEvent(new Event('input', { bubbles: true }))
  await settle()
  el.querySelector('#taskForm').dispatchEvent(new Event('submit', { cancelable: true }))
  await settle()
}

const chip = () => document.querySelector('[data-test="agent-picker-chip"]')
const chipLabel = () => chip().querySelector('[data-test="agent-picker-chip-label"]').textContent.trim()
async function pick(model, effort) {
  await press(chip())
  await press(document.querySelector(`[data-model="${model}"]`))
  await press(document.querySelector(`[data-effort="${effort}"]`))
  await press(chip()) // closing it keeps the pick
}
async function submit(el, body) {
  const field = el.querySelector('#taskForm textarea')
  field.value = body
  field.dispatchEvent(new Event('input'))
  await settle()
  el.querySelector('#taskForm').dispatchEvent(new Event('submit', { cancelable: true }))
  await settle()
}

beforeEach(() => {
  document.body.innerHTML = ''
  vi.clearAllMocks()
  api.createTask.mockResolvedValue({ task: { id: 't9', title: 'Fix' } })
  api.updateScheduledTask.mockResolvedValue({ task: { id: 't1' } })
})
afterEach(() => app?.unmount())

describe('the New Task form\'s model and effort', () => {
  it('are sent with the task, and never asked of the running agent', async () => {
    const el = await mount({ id: 'ws1' })
    expect(chipLabel()).toBe('GPT-5 · Medium')
    await pick('gpt-5-mini', 'high')
    expect(chipLabel()).toBe('GPT-5 mini · High')
    await submit(el, 'Fix the login page')
    expect(api.setAgentModel).not.toHaveBeenCalled()
    expect(api.setAgentEffort).not.toHaveBeenCalled()
    expect(api.createTask.mock.calls[0].at(-1)).toEqual({ agent: 'codex-acp', model: 'gpt-5-mini', effort: 'high' })
  })

  it('are left to the agent when nothing was picked', async () => {
    const el = await mount({ id: 'ws1' })
    await submit(el, 'Fix the login page')
    expect(api.createTask.mock.calls[0].at(-1)).toBe(null)
  })

  it('of a scheduled task are shown, and sent back on its edit', async () => {
    api.getTask.mockResolvedValue({ task: { id: 't1', title: 'Nightly', body: 'b', assignee: 'agent', cronSchedule: '0 9 * * *',
      chosenAgent: 'codex-acp', chosenModel: 'gpt-5-mini', chosenEffort: 'low', chosenMode: 'plan' } })
    const el = await mount({ id: 'ws1', taskId: 't1' })
    expect(chipLabel()).toBe('GPT-5 mini · Low')
    await rename(el)
    expect(api.updateScheduledTask.mock.calls[0][8]).toEqual({ agent: 'codex-acp', model: 'gpt-5-mini', effort: 'low', mode: 'plan' })
  })

  it('of a scheduled task with none stay none', async () => {
    api.getTask.mockResolvedValue({ task: { id: 't1', title: 'Nightly', body: 'b', assignee: 'agent', cronSchedule: '0 9 * * *' } })
    const el = await mount({ id: 'ws1', taskId: 't1' })
    await rename(el)
    expect(api.updateScheduledTask.mock.calls[0][8]).toBe(null)
  })

  it('for an agent not running start it, or say how it can be started', async () => {
    api.fetchWorkspaceSessions.mockResolvedValue([{ agent: 'codex-acp', status: 'running', machineId: 'm1' }])
    api.fetchMachines.mockResolvedValue({ machines: [{ id: 'm1', name: 'm1', enabled: true, online: true }] })
    api.launchAgent.mockResolvedValue({ session: { id: 's2' } })
    // With Codex running over ACP, another ACP agent: never Claude Code in a terminal.
    await loadAcpRegistry(async () => ({ agents: [{ id: 'claude-acp', name: 'Claude Agent' }] }))
    const el = await mount({ id: 'ws1' })
    await press(chip())
    await press(document.querySelector('[data-agent="claude-acp"]'))
    await press(chip())
    await submit(el, 'Fix the login page')
    await settle()
    expect(api.createTask.mock.calls[0].at(-1)).toEqual({ agent: 'claude-acp', model: '', effort: '' })
    expect(api.launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1', kind: 'acp-gateway', agent: 'claude-acp' }))

    // With no machine to start it on, the person is told.
    api.fetchMachines.mockResolvedValue({ machines: [] })
    app.unmount()
    const again = await mount({ id: 'ws1' })
    await press(chip())
    await press(document.querySelector('[data-agent="claude-acp"]'))
    await press(chip())
    await submit(again, 'Fix the login page')
    await settle()
    expect(useToasts().toasts.value.map((t) => t.message)).toContain('Pick a machine to start Claude Agent on.')
    resetAcpRegistry()
  })

  it('are not sent for a person\'s task', async () => {
    const el = await mount({ id: 'ws1' })
    await pick('gpt-5-mini', 'high')
    await press(el.querySelector('[data-test="task-assignee-human"]'))
    await submit(el, 'Call the client')
    expect(api.createTask.mock.calls[0].at(-1)).toBe(null)
  })
})
