// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Restarting a session from its terminal: Restart beside Stop, both icons, a countdown
 * that stays on screen after the old session has ended, and the new
 * terminal it ends at. The restart itself is tested in sessionRestart.test.js.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'sess-1' } }),
  useRouter: () => ({ push }),
}))

let streamHandler
const connected = ref(false)
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: (fn) => (streamHandler = fn), isConnected: connected }),
}))

// xterm needs a real canvas; nothing here is about the terminal itself.
vi.mock('../src/components/SessionTerminal.vue', () => ({ default: { render: () => h('div') } }))

let step
vi.mock('../src/composables/useSessionRestart', async (importOriginal) => {
  const real = await importOriginal()
  return { ...real, useSessionRestart: () => real.useSessionRestart({ wait: () => step() }) }
})

let session
const getSession = vi.fn(() => Promise.resolve({ session }))
const killSession = vi.fn()
const launchAgent = vi.fn()
vi.mock('../src/api', () => ({
  getSession: (...a) => getSession(...a),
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
// The header's Restart and Stop are icons, found by what they say to a screen reader.
const RESTART = 'Restart this session'
const STOP = 'Stop this session'
const iconButton = (label) => document.body.querySelector(`button[aria-label="${label}"]`)
// The dialog's confirm: drawn after the header, so the last button of that name.
const confirmButton = (label) => [...document.body.querySelectorAll('button')].filter((b) => b.textContent.trim() === label).at(-1)

// Restart, then the confirm it now asks for (#1832).
async function restartConfirmed() {
  iconButton(RESTART).click()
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
  getSession.mockReset().mockImplementation(() => Promise.resolve({ session }))
})
afterEach(() => {
  connected.value = false
  app?.unmount()
  document.body.innerHTML = ''
})

describe('SessionTerminalView: restarting the session', () => {
  it('stops it, starts it again, and opens the new terminal', async () => {
    await mount()
    expect(iconButton(STOP)).toBeTruthy()
    await restartConfirmed()
    await settle()

    expect(killSession).toHaveBeenCalledWith('sess-1', { restart: true })
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1', kind: 'claude-code' }))
    expect(push).toHaveBeenCalledWith('/sessions/sess-2')
  })

  it('keeps counting down after the old session has ended, and hides Stop meanwhile', async () => {
    let next
    step = () => new Promise((resolve) => (next = resolve))
    await mount()
    await restartConfirmed()
    await settle()
    expect(iconButton(RESTART).textContent.trim()).toBe('Restarting in 10')
    expect(iconButton(RESTART).disabled).toBe(true)
    expect(iconButton(STOP)).toBeFalsy()

    streamHandler({ type: 'session.updated', payload: { id: 'sess-1', status: 'killed' } })
    await settle()
    next()
    await settle()
    expect(iconButton(RESTART).textContent.trim()).toBe('Restarting in 9')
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
    expect(iconButton(RESTART)).toBeFalsy()
    expect(iconButton(STOP)).toBeTruthy()
    app.unmount()

    session = { ...session, workspaceId: 'ws1', status: 'exited' }
    await mount()
    expect(iconButton(RESTART)).toBeFalsy()
  })
})

describe('SessionTerminalView: Restart and Stop ask first (#1832)', () => {
  const dialogText = () => document.body.querySelector('[role="dialog"]')?.textContent ?? ''

  it('does nothing on the first click of Restart, and nothing at all on Cancel', async () => {
    await mount()
    iconButton(RESTART).click()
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
    iconButton(STOP).click()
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
    iconButton(STOP).click()
    await settle()
    confirmButton('Stop').click()
    await settle()
    expect(useToasts().toasts.value.at(-1)?.message).toBe('that machine is not connected')
  })
})

describe('SessionTerminalView: Restart and Stop are icons', () => {
  it('draws the arrow and the square the confirms show, with no words beside them', async () => {
    await mount()
    const restart = iconButton(RESTART)
    const stop = iconButton(STOP)
    expect(restart.textContent.trim()).toBe('')
    expect(stop.textContent.trim()).toBe('')
    expect(restart.title).toBe(RESTART)
    expect(stop.title).toBe(STOP)
    expect(restart.querySelector('polyline')).not.toBe(null)
    expect(stop.querySelector('rect')).not.toBe(null)
    // Stop keeps the red of the button that asks before it destroys.
    expect(stop.classList.contains('text-red-600')).toBe(true)
  })

  it('names the countdown in its tooltip while a restart is on its way', async () => {
    step = () => new Promise(() => {})
    await mount()
    await restartConfirmed()
    await settle()
    expect(iconButton(RESTART).title).toBe('Restarting in 10')
  })
})

// Nothing replays a session event sent while the stream was down.
describe('SessionTerminalView: the stream reconnecting', () => {
  it('reads the session again, and sees it ended meanwhile', async () => {
    await mount()
    connected.value = true
    await settle()
    expect(iconButton(STOP)).toBeTruthy()

    session = { ...session, status: 'exited' }
    connected.value = false
    await settle()
    connected.value = true
    await settle()
    expect(iconButton(STOP)).toBeNull()
  })

  // The re-read's answer predates the session ending while it is in flight:
  // written over that, the page would offer to stop an agent long gone.
  it('keeps an end that lands while it re-reads, and reads again', async () => {
    await mount()
    connected.value = true
    await settle()

    let answer
    getSession.mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    connected.value = false
    await settle()
    connected.value = true
    await settle()
    const asked = getSession.mock.calls.length

    streamHandler({ type: 'session.updated', payload: { id: 'sess-1', status: 'exited' } })
    await settle()
    expect(iconButton(STOP)).toBeNull()

    const stale = session
    session = { ...session, status: 'exited' }
    getSession.mockImplementation(() => Promise.resolve({ session }))
    answer({ session: stale })
    await settle()
    expect(iconButton(STOP)).toBeNull()
    expect(getSession).toHaveBeenCalledTimes(asked + 1)
  })
})
