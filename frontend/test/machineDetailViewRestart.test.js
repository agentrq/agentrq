// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Restarting a session from its machine's page: the button beside Stop, the
 * card that counts down once the old row has left the list, and the new
 * terminal it ends at. The restart itself is tested in sessionRestart.test.js.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'm1' } }),
  useRouter: () => ({ push }),
}))

let streamHandler
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: (fn) => (streamHandler = fn) }),
}))

// Each step of the countdown waits on `step`, which a test may hold open.
let step
vi.mock('../src/composables/useSessionRestart', async (importOriginal) => {
  const real = await importOriginal()
  return { ...real, useSessionRestart: () => real.useSessionRestart({ wait: () => step() }) }
})

const MACHINE = { id: 'm1', name: 'pi', enabled: true, online: true, os: 'linux', arch: 'arm64', version: '0.9.3' }
let sessions
const killSession = vi.fn()
const launchAgent = vi.fn()

vi.mock('../src/api', () => ({
  getMachine: () => Promise.resolve({ machine: MACHINE }),
  fetchMachineSessions: () => Promise.resolve({ sessions }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  launchAgent: (...a) => launchAgent(...a),
  killSession: (...a) => killSession(...a),
  fetchAcpAgents: () => Promise.resolve({ agents: [] }),
  fetchAcpModels: () => Promise.resolve({ agent: '', models: [] }),
  recordTelemetry: vi.fn(),
  TELEMETRY_UI_SESSION_RESTART: 'ui_session_restart',
  updateMachine: vi.fn(),
  deleteMachine: vi.fn(),
  restartDaemon: vi.fn(),
  API_BASE_URL: '/api/v1',
}))

const { default: MachineDetailView } = await import('../src/views/MachineDetailView.vue')
const { useToasts } = await import('../src/composables/useToasts')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const restartButton = () => document.body.querySelector('[aria-label="Restart this session"]')

let app
async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(MachineDetailView) })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  localStorage.clear()
  sessions = [
    { id: 'sess-1', machineId: 'm1', kind: 'claude-code', status: 'running', workspaceId: 'ws1', workspaceName: 'Billing' },
  ]
  push.mockReset()
  killSession.mockReset().mockResolvedValue(true)
  launchAgent.mockReset().mockResolvedValue({ session: { id: 'sess-2' } })
  step = () => Promise.resolve()
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('MachineDetailView: restarting a session', () => {
  it('stops it, starts it again, and opens the new terminal', async () => {
    await mount()
    restartButton().click()
    await settle()

    expect(killSession).toHaveBeenCalledWith('sess-1')
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1', kind: 'claude-code' }))
    expect(push).toHaveBeenCalledWith('/sessions/sess-2')
  })

  it('counts down on a card of its own once the stopped row has left', async () => {
    let next
    step = () => new Promise((resolve) => (next = resolve))
    const el = await mount()
    restartButton().click()
    await settle()
    expect(restartButton().disabled).toBe(true)

    streamHandler({ type: 'session.updated', payload: { id: 'sess-1', status: 'killed' } })
    await settle()
    expect(el.textContent).toContain('Billing')
    expect(el.textContent).toContain('Restarting in 10')
    expect(el.textContent).not.toContain('No agents have run on this machine yet.')

    next()
    await settle()
    expect(el.textContent).toContain('Restarting in 9')
  })

  it('says why when the start is refused', async () => {
    launchAgent.mockRejectedValue(new Error('this workspace already has an agent'))
    await mount()
    restartButton().click()
    await settle()

    expect(push).not.toHaveBeenCalled()
    expect(useToasts().toasts.value.at(-1)?.message).toContain('this workspace already has an agent')
  })

  it('starts nothing, and says nothing, once the page is left mid-countdown', async () => {
    let next
    step = () => new Promise((resolve) => (next = resolve))
    await mount()
    restartButton().click()
    await settle()
    const toasts = useToasts().toasts.value.length
    app.unmount()
    app = null
    next()
    await settle()
    expect(launchAgent).not.toHaveBeenCalled()
    expect(push).not.toHaveBeenCalled()
    expect(useToasts().toasts.value.length).toBe(toasts)
  })

  it('opens on New Session for a machine with nothing running', async () => {
    sessions = []
    const el = await mount()
    expect(el.textContent).toContain('Run an agent here')
    ;[...el.querySelectorAll('[role="tab"]')].find((b) => b.textContent.trim() === 'Sessions').click()
    await settle()
    expect(el.textContent).toContain('No agents have run on this machine yet.')
    expect(restartButton()).toBe(null)
  })

  it('offers no restart for a session that names no workspace', async () => {
    sessions = [{ ...sessions[0], workspaceId: '' }]
    await mount()
    expect(restartButton()).toBe(null)
    expect(document.body.querySelector('[aria-label="Stop this session"]')).not.toBe(null)
  })
})
