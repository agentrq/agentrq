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

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'sess-1' } }),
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

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const button = (label) => [...document.body.querySelectorAll('button')].find((b) => b.textContent.trim() === label)
// The dialog's confirm: drawn after the header, so the last button of that name.
const confirmButton = (label) => [...document.body.querySelectorAll('button')].filter((b) => b.textContent.trim() === label).at(-1)

// Restart, then the confirm it now asks for (#1832).
async function restartConfirmed() {
  button('Restart').click()
  await settle()
  confirmButton('Restart').click()
}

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
  localStorage.clear()
  session = { id: 'sess-1', machineId: 'm1', kind: 'claude-code', status: 'running', workspaceId: 'ws1', workspaceName: 'Billing' }
  push.mockReset()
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
    await restartConfirmed()
    await settle()

    expect(killSession).toHaveBeenCalledWith('sess-1')
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1', kind: 'claude-code' }))
    expect(push).toHaveBeenCalledWith('/sessions/sess-2')
  })

  it('keeps counting down after the old session has ended, and hides Stop meanwhile', async () => {
    let next
    step = () => new Promise((resolve) => (next = resolve))
    await mount()
    await restartConfirmed()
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
    await restartConfirmed()
    await settle()

    expect(push).not.toHaveBeenCalled()
    expect(useToasts().toasts.value.at(-1)?.message).toBe('this workspace already has an agent')
  })

  it('starts nothing, and says nothing, once the page is left mid-countdown', async () => {
    let next
    step = () => new Promise((resolve) => (next = resolve))
    await mount()
    await restartConfirmed()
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

describe('SessionTerminalView: Restart and Stop ask first (#1832)', () => {
  const dialogText = () => document.body.querySelector('[role="dialog"]')?.textContent ?? ''

  it('does nothing on the first click of Restart, and nothing at all on Cancel', async () => {
    await mount()
    button('Restart').click()
    await settle()
    expect(dialogText()).toContain('Restart this session')
    // The row's arrow, not DeleteModal's bin: this is no delete.
    expect(document.body.querySelector('[role="dialog"] polyline')).not.toBe(null)
    expect(dialogText()).toContain('Billing stops now and starts again in 10 seconds')
    expect(killSession).not.toHaveBeenCalled()

    button('Cancel').click()
    await settle()
    expect(killSession).not.toHaveBeenCalled()
    expect(launchAgent).not.toHaveBeenCalled()
  })

  it('stops the session only after the confirm', async () => {
    await mount()
    button('Stop').click()
    await settle()
    expect(dialogText()).toContain('Stop this session')
    expect(document.body.querySelector('[role="dialog"] rect')).not.toBe(null)
    expect(dialogText()).toContain('Billing stops now.')
    expect(killSession).not.toHaveBeenCalled()

    confirmButton('Stop').click()
    await settle()
    expect(killSession).toHaveBeenCalledWith('sess-1')
    expect(launchAgent).not.toHaveBeenCalled()
    expect(useToasts().toasts.value.at(-1)?.message).toBe('Asked the machine to stop this session')
  })

  it('says why when the stop is refused', async () => {
    killSession.mockRejectedValue(new Error('that machine is not connected'))
    await mount()
    button('Stop').click()
    await settle()
    confirmButton('Stop').click()
    await settle()
    expect(useToasts().toasts.value.at(-1)?.message).toBe('that machine is not connected')
  })
})
