// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A task whose agent is not running here starts it: on the machine of an
 * agent running for the workspace, else the one last launched on, else the
 * only one online; with none, the person is asked. An agent starting already
 * is left to start. The task's page says which.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'

const api = vi.hoisted(() => ({ fetchWorkspaceSessions: vi.fn(), fetchMachines: vi.fn(), launchAgent: vi.fn() }))
vi.mock('../src/api', () => api)

const { startTaskAgent, useTaskAgentStart } = await import('../src/composables/useTaskAgentStart')
const { default: TaskAgentWaiting } = await import('../src/components/TaskAgentWaiting.vue')
const { loadAcpRegistry, resetAcpRegistry } = await import('../src/composables/useAcpRegistry')
const { rememberLaunchChoice } = await import('../src/composables/useAgentLaunch')
const { isAgentAttached, attachedAgents, agentTitle, agentDisplayName, messageWriter, taskAgentTip } = await import('../src/composables/useAgentPicker')

const settle = () => new Promise((r) => setTimeout(r, 0))
const WS = { id: 'ws1', agents: [{ agent: 'codex-acp', name: 'codex', title: 'Codex' }] }
const online = (id) => ({ id, name: id, enabled: true, online: true })
const size = async () => ({ cols: 120, rows: 40 })

beforeEach(() => {
  api.fetchWorkspaceSessions.mockReset().mockResolvedValue([])
  api.fetchMachines.mockReset().mockResolvedValue({ machines: [] })
  api.launchAgent.mockReset().mockResolvedValue({ session: { id: 's9' } })
})
afterEach(() => {
  localStorage.clear()
  resetAcpRegistry()
  document.body.innerHTML = ''
})

describe('the agents attached', () => {
  it('are those listed, else the one a server that lists none names, by either name', () => {
    expect(attachedAgents(null)).toEqual([])
    expect(attachedAgents({ agentConnected: false, agentClient: { name: 'x' } })).toEqual([])
    expect(attachedAgents({ agentConnected: true, agentClient: {} })).toEqual([])
    expect(attachedAgents({ agentConnected: true, agentClient: { name: 'goose' }, agentModels: 'm', agentEffort: 'e' })).toEqual([{ name: 'goose', agent: 'goose', models: 'm', effort: 'e' }])
    expect(isAgentAttached(WS, 'codex')).toBe(true)
    expect(isAgentAttached(WS, 'codex-acp')).toBe(true)
    expect(isAgentAttached(WS, 'gemini')).toBe(false)
  })

  it('are named as people know them', () => {
    expect(agentTitle('claude-code')).toBe('Claude Code')
    expect(agentTitle('codex-acp', [null, { id: 'codex-acp', name: 'Codex' }])).toBe('Codex')
    expect(agentTitle('mine')).toBe('mine')
  })

  it('names an agent and the writer of a reply as people know them', () => {
    const ws = { agents: [{ agent: 'codex-acp', name: 'codex', title: 'Codex' }, { agent: 'gemini', name: 'gemini' }] }
    expect(agentDisplayName(ws, '')).toBe('Agent')
    expect(agentDisplayName(ws, 'codex')).toBe('Codex')
    expect(agentDisplayName(ws, 'codex-acp')).toBe('Codex')
    expect(agentDisplayName(ws, 'gemini')).toBe('gemini')
    expect(agentDisplayName(ws, 'claude-code')).toBe('Claude Code')
    expect(messageWriter(ws, { sender: 'agent' })).toBe('Agent')
    expect(messageWriter(ws, { agent: 'codex', agentModel: 'GPT-5', agentEffort: 'High' })).toBe('Codex · GPT-5 · High')
    expect(messageWriter(ws, { agent: 'claude-code' })).toBe('Claude Code')
  })

  it('says of a list icon who is working or worked, and on what', () => {
    const ran = { agent: 'claude-code', agentModel: 'Opus 5.6', agentEffort: 'High' }
    expect(taskAgentTip(null, { ...ran, status: 'ongoing' })).toBe('Claude Code is working\nOpus 5.6 · High')
    for (const status of ['completed', 'blocked', 'rejected']) expect(taskAgentTip(null, { ...ran, status })).toBe('Claude Code worked\nOpus 5.6 · High')
    expect(taskAgentTip(null, { agent: 'claude-code', agentModel: 'Opus 5.6', status: 'ongoing' })).toBe('Claude Code is working\nOpus 5.6')
    expect(taskAgentTip(null, { agent: 'gemini-cli', status: 'completed' })).toBe('gemini-cli worked')
    expect(taskAgentTip(null, { status: 'ongoing' })).toBe('')
  })
})

describe('startTaskAgent', () => {
  const start = (ws, agent) => startTaskAgent(ws, agent, { terminalSize: size, registry: [{ id: 'claude-acp', name: 'Claude Agent' }] })

  it('leaves alone an agent running, a task naming none, and a workspace not loaded', async () => {
    for (const [ws, agent] of [[WS, 'codex-acp'], [WS, ''], [null, 'claude-acp']]) {
      expect(await start(ws, agent)).toEqual({ state: 'running' })
    }
    expect(api.fetchWorkspaceSessions).not.toHaveBeenCalled()
  })

  it('leaves an agent already starting to start', async () => {
    api.fetchWorkspaceSessions.mockResolvedValue([{ agent: 'claude-acp', status: 'starting', machineId: 'm1' }])
    expect(await start(WS, 'claude-acp')).toEqual({ state: 'starting' })
    expect(api.launchAgent).not.toHaveBeenCalled()
  })

  it('starts on the machine of the agent running here', async () => {
    api.fetchWorkspaceSessions.mockResolvedValue([
      { agent: 'claude-acp', status: 'exited', machineId: 'm1' },
      { agent: 'gone', status: 'running', machineId: 'm-off' },
      { agent: 'codex-acp', status: 'running', machineId: 'm2' },
    ])
    api.fetchMachines.mockResolvedValue({ machines: [online('m1'), online('m2')] })
    rememberLaunchChoice('ws1', { machineId: 'm1', kind: 'acp-gateway', params: {} })
    expect(await start(WS, 'claude-acp')).toEqual({ state: 'starting' })
    expect(api.launchAgent).toHaveBeenCalledWith('ws1', { machineId: 'm2', kind: 'acp-gateway', agent: 'claude-acp', cols: 120, rows: 40 })
  })

  it('else on the machine last launched on, Claude Code in its terminal', async () => {
    api.fetchMachines.mockResolvedValue({ machines: [online('m1'), online('m2')] })
    rememberLaunchChoice('ws1', { machineId: 'm1', kind: 'claude-code', params: {} })
    expect(await start(WS, 'claude-code')).toEqual({ state: 'starting' })
    expect(api.launchAgent).toHaveBeenCalledWith('ws1', { machineId: 'm1', kind: 'claude-code', agent: '', cols: 120, rows: 40 })
  })

  it('asks with no machine to choose, or when the start is refused', async () => {
    api.fetchMachines.mockResolvedValue({ machines: [online('m1'), online('m2')] })
    expect(await start(WS, 'claude-acp')).toEqual({ state: 'ask', reason: 'Pick a machine to start Claude Agent on.' })
    api.fetchMachines.mockResolvedValue(null)
    expect((await start(WS, 'claude-acp')).state).toBe('ask')
    api.fetchMachines.mockResolvedValue({ machines: [{ ...online('m1'), needsConfirmation: true }] })
    expect(await start(WS, 'claude-acp')).toEqual({ state: 'ask', reason: 'Confirm your machine on its page, then start Claude Agent.' })

    api.fetchMachines.mockResolvedValue({ machines: [online('m1')] })
    api.launchAgent.mockRejectedValue(new Error('set this workspace\'s working directory before launching an agent'))
    expect(await start(WS, 'claude-acp')).toEqual({ state: 'ask', reason: 'set this workspace\'s working directory before launching an agent' })
    api.launchAgent.mockRejectedValue({})
    expect(await start(WS, 'goose')).toEqual({ state: 'ask', reason: 'Could not start goose.' })
  })

  it('reads the registry it is given by default', async () => {
    await loadAcpRegistry(async () => ({ agents: [{ id: 'claude-acp', name: 'Claude Agent' }] }))
    api.fetchMachines.mockResolvedValue({ machines: [] })
    expect(await startTaskAgent(WS, 'claude-acp')).toEqual({ state: 'ask', reason: 'Pick a machine to start Claude Agent on.' })
  })
})

describe('useTaskAgentStart', () => {
  function use({ workspace = WS, agent = 'claude-acp', start, fetchSessions } = {}) {
    const ws = ref(workspace)
    const name = ref(agent)
    let got
    const app = createApp({
      setup() {
        got = useTaskAgentStart({ workspace: () => ws.value, agent: () => name.value, ...(start && { start }), ...(fetchSessions && { fetchSessions }) })
        return () => null
      },
    })
    app.mount(document.createElement('div'))
    return { ...got, ws, agentRef: name, app }
  }

  it('waits for an agent not running, and says when it is starting already', async () => {
    const waiting = use()
    await settle()
    expect(waiting.state.value).toBe('waiting')
    expect(waiting.name.value).toBe('claude-acp')

    api.fetchWorkspaceSessions.mockResolvedValue([{ agent: 'claude-acp', status: 'running' }])
    const starting = use()
    await settle()
    expect(starting.state.value).toBe('starting')

    api.fetchWorkspaceSessions.mockRejectedValue(new Error('down'))
    const unknown = use()
    await settle()
    expect(unknown.state.value).toBe('waiting')
  })

  it('says nothing while the agent runs, or once it arrives', async () => {
    const running = use({ agent: 'codex-acp' })
    await settle()
    expect(running.state.value).toBe('')
    const arriving = use()
    await settle()
    arriving.ws.value = { ...WS, agents: [...WS.agents, { agent: 'claude-acp' }] }
    await nextTick()
    await settle()
    expect(arriving.state.value).toBe('')
  })

  it('starts it, and asks when it cannot', async () => {
    const start = vi.fn().mockResolvedValueOnce({ state: 'starting' }).mockResolvedValueOnce({ state: 'ask', reason: 'Pick a machine.' })
    const s = use({ start })
    await settle()
    await s.start()
    expect(start).toHaveBeenCalledWith(WS, 'claude-acp')
    expect(s.state.value).toBe('starting')
    await s.start()
    expect([s.state.value, s.reason.value]).toEqual(['ask', 'Pick a machine.'])

    // Arrived while it was being started: nothing more to say.
    let resolve
    const slow = use({ start: () => new Promise((r) => { resolve = r }) })
    await settle()
    const started = slow.start()
    slow.ws.value = { ...WS, agents: [{ agent: 'claude-acp' }] }
    resolve({ state: 'starting' })
    await started
    await settle()
    expect(slow.state.value).toBe('')
  })
})

describe('the waiting line on a task', () => {
  function mount(task, workspace = WS) {
    const host = document.createElement('div')
    document.body.append(host)
    createApp({ render: () => h(TaskAgentWaiting, { workspace, task }) }).mount(host)
    return () => host.querySelector('[data-test=task-agent-waiting]')
  }
  const TASK = { id: 't1', assignee: 'agent', status: 'notstarted', chosenAgent: 'claude-acp' }

  it('says the task waits, and starts the agent', async () => {
    api.fetchMachines.mockResolvedValue({ machines: [online('m1')] })
    const line = mount(TASK)
    await settle()
    expect(line().textContent).toContain("Waiting for claude-acp, which isn't running here.")
    line().querySelector('[data-test=task-agent-start]').click()
    await settle()
    await settle()
    expect(line().dataset.state).toBe('starting')
    expect(line().textContent).toContain('Starting claude-acp…')
    expect(line().querySelector('[data-test=task-agent-start]')).toBeNull()
  })

  it('offers to try again with the reason it could not', async () => {
    const line = mount(TASK)
    await settle()
    line().querySelector('[data-test=task-agent-start]').click()
    await settle()
    await settle()
    expect(line().textContent).toContain('Pick a machine to start claude-acp on.')
    expect(line().querySelector('[data-test=task-agent-start]').textContent.trim()).toBe('Try again')
  })

  it('is not there for a task its agent runs, a person\'s, one done, or none', async () => {
    for (const task of [{ ...TASK, chosenAgent: 'codex-acp' }, { ...TASK, assignee: 'human' }, { ...TASK, status: 'completed' }, { ...TASK, chosenAgent: '' }, null]) {
      const line = mount(task)
      await settle()
      expect(line()).toBeNull()
    }
  })
})
