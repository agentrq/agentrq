// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Restarting a session from its terminal: Restart beside Stop, a countdown
 * that stays on screen after the old session has ended, and the new
 * terminal it ends at. The restart itself is tested in sessionRestart.test.js.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const push = vi.fn()
let query = {}
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'sess-1' }, query }),
  useRouter: () => ({ push }),
}))

let streamHandler
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: (fn) => (streamHandler = fn) }),
}))

// xterm needs a real canvas; nothing here is about the terminal itself.
vi.mock('../src/components/SessionTerminal.vue', () => ({ default: { render: () => h('div') } }))

let step
vi.mock('../src/composables/useSessionRestart', async (importOriginal) => {
  const real = await importOriginal()
  return { ...real, useSessionRestart: () => real.useSessionRestart({ wait: () => step() }) }
})

let session
const killSession = vi.fn()
const launchAgent = vi.fn()
vi.mock('../src/api', () => ({
  getSession: () => Promise.resolve({ session }),
  killSession: (...a) => killSession(...a),
  launchAgent: (...a) => launchAgent(...a),
  recordTelemetry: vi.fn(),
  TELEMETRY_UI_SESSION_RESTART: 'ui_session_restart',
  API_BASE_URL: '/api/v1',
}))

const { default: SessionTerminalView } = await import('../src/views/SessionTerminalView.vue')
const { useToasts } = await import('../src/composables/useToasts')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const button = (label) => [...document.body.querySelectorAll('button')].find((b) => b.textContent.trim() === label)

let app
async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(SessionTerminalView) })
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  session = { id: 'sess-1', machineId: 'm1', kind: 'claude-code', status: 'running', workspaceId: 'ws1', workspaceName: 'Billing' }
  push.mockReset()
  query = {}
  killSession.mockReset().mockResolvedValue(true)
  launchAgent.mockReset().mockResolvedValue({ session: { id: 'sess-2' } })
  step = () => Promise.resolve()
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('SessionTerminalView: restarting the session', () => {
  it('stops it, starts it again, and opens the new terminal', async () => {
    await mount()
    expect(button('Stop')).toBeTruthy()
    button('Restart').click()
    await settle()

    expect(killSession).toHaveBeenCalledWith('sess-1')
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1', kind: 'claude-code' }))
    expect(push).toHaveBeenCalledWith('/sessions/sess-2')
  })

  it('keeps counting down after the old session has ended, and hides Stop meanwhile', async () => {
    let next
    step = () => new Promise((resolve) => (next = resolve))
    await mount()
    button('Restart').click()
    await settle()
    expect(button('Restarting in 10').disabled).toBe(true)
    expect(button('Stop')).toBeFalsy()

    streamHandler({ type: 'session.updated', payload: { id: 'sess-1', status: 'killed' } })
    await settle()
    next()
    await settle()
    expect(button('Restarting in 9')).toBeTruthy()
  })

  it('says why when the start is refused', async () => {
    launchAgent.mockRejectedValue(new Error('this workspace already has an agent'))
    await mount()
    button('Restart').click()
    await settle()

    expect(push).not.toHaveBeenCalled()
    expect(useToasts().toasts.value.at(-1)?.message).toBe('this workspace already has an agent')
  })

  it('starts nothing, and says nothing, once the page is left mid-countdown', async () => {
    let next
    step = () => new Promise((resolve) => (next = resolve))
    await mount()
    button('Restart').click()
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

  it('offers no restart for a session that names no workspace, or has ended', async () => {
    session = { ...session, workspaceId: '' }
    await mount()
    expect(button('Restart')).toBeFalsy()
    expect(button('Stop')).toBeTruthy()
    app.unmount()

    session = { ...session, workspaceId: 'ws1', status: 'exited' }
    await mount()
    expect(button('Restart')).toBeFalsy()
  })
})

// An agent that asks for a sign-in as it starts asks while its terminal is on
// screen, so the link shows there as well as on the workspace.
describe('SessionTerminalView: an agent waiting for a sign-in', () => {
  it('shows the link above the terminal, and only for its own workspace', async () => {
    const store = useWorkspaceStore()
    const signIn = { requestId: 'r1', message: 'Enter code ABCD-1234', url: 'https://auth.example/device', expiresAt: '2999-01-01T00:00:00Z' }
    store.workspaces = [{ id: 'ws1', agentSignIn: signIn }, { id: 'ws2' }]
    const el = await mount()
    expect(el.querySelector('[data-test="agent-sign-in-message"]').textContent).toBe('Enter code ABCD-1234')

    app.unmount()
    store.workspaces = [{ id: 'ws1' }, { id: 'ws2', agentSignIn: signIn }]
    expect((await mount()).querySelector('[data-test="agent-sign-in-card"]')).toBeNull()
  })

  it('shows none for a session that names no workspace', async () => {
    session = { ...session, workspaceId: '' }
    expect((await mount()).querySelector('[data-test="agent-sign-in-card"]')).toBeNull()
  })
})

// A sign-in opened from a task or a launch form goes back there once it ends.
describe('SessionTerminalView: a sign-in that has ended', () => {
  const reason = (el) => el.querySelector('[data-test="session-ended-reason"]').textContent

  it('says it finished, and goes back where it was started from', async () => {
    session = { ...session, kind: 'acp-login', status: 'exited', exitCode: 0 }
    query = { back: '/workspaces/ws1/tasks/t1' }
    const el = await mount()
    expect(reason(el)).toBe('The sign-in has finished.')
    expect(el.textContent).toContain('Go back and start the agent, or send your message again.')
    el.querySelector('[data-test="session-ended-back"]').click()
    expect(push).toHaveBeenCalledWith('/workspaces/ws1/tasks/t1')
    expect(button('Back to the machine').className).not.toBe(el.querySelector('[data-test="session-ended-back"]').className)
  })

  it('claims no sign-in for a login that failed, and goes nowhere off this app', async () => {
    session = { ...session, kind: 'acp-login', status: 'exited', exitCode: 1 }
    query = { back: '//elsewhere.example' }
    const el = await mount()
    expect(reason(el)).toBe('The sign-in ended with code 1.')
    expect(el.textContent).toContain('Its terminal is gone with it')
    expect(el.querySelector('[data-test="session-ended-back"]')).toBeNull()
  })

  it('claims none for one stopped or that never started', async () => {
    for (const status of ['killed', 'failed']) {
      session = { ...session, kind: 'acp-login', status }
      const el = await mount()
      expect(el.textContent).toContain('Its terminal is gone with it')
      app.unmount()
      document.body.innerHTML = ''
    }
    app = null
  })
})
