// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Restarting a session: the stop, the ten-second countdown, and the launch of
 * the same kind in the same workspace on the same machine, with what that
 * workspace last launched with.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'

const recordTelemetry = vi.fn()
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  killSession: vi.fn(() => Promise.resolve(true)),
  launchAgent: vi.fn(() => Promise.resolve({ session: { id: 'new' } })),
  recordTelemetry: (...a) => recordTelemetry(...a),
}))

const api = await import('../src/api')
const {
  useSessionRestart,
  canRestart,
  restartLabel,
  RESTART_DELAY_SECONDS,
  sessionConfirm,
} = await import('../src/composables/useSessionRestart')
const { rememberLaunchChoice } = await import('../src/composables/useAgentLaunch')
const { forgetPersonState } = await import('../src/utils/personState')

const SESSION = { id: 's1', workspaceId: 'ws1', machineId: 'm1', kind: 'claude-code' }

let apps = []
function mount(deps) {
  let restarter
  const app = createApp({
    setup() {
      restarter = useSessionRestart(deps)
      return () => h('div')
    },
  })
  app.mount(document.createElement('div'))
  apps.push(app)
  return { restarter, app }
}

// Each wait resolves at once and records what the countdown said while it waited.
function deps(extra = {}) {
  const seen = []
  let restarter
  const d = {
    killSession: vi.fn(() => Promise.resolve(true)),
    launchAgent: vi.fn(() => Promise.resolve({ session: { id: 's2' } })),
    measureTerminalSize: vi.fn(() => Promise.resolve({ cols: 100, rows: 30 })),
    recordTelemetry: vi.fn(),
    wait: vi.fn(() => {
      seen.push(restarter.countdown.value)
      return Promise.resolve()
    }),
    ...extra,
  }
  const mounted = mount(d)
  restarter = mounted.restarter
  return { d, seen, restarter, app: mounted.app }
}

beforeEach(() => {
  localStorage.clear()
  recordTelemetry.mockReset()
})
afterEach(() => {
  for (const app of apps) app.unmount()
  apps = []
})

describe('canRestart', () => {
  it('needs the session, its workspace, its machine and its kind', () => {
    expect(canRestart(SESSION)).toBe(true)
    expect(canRestart(null)).toBe(false)
    for (const field of ['id', 'workspaceId', 'machineId', 'kind']) {
      expect(canRestart({ ...SESSION, [field]: '' })).toBe(false)
    }
  })
})

describe('restartLabel', () => {
  it('names the button, then counts down, then says it is starting', () => {
    expect(restartLabel(null, 0)).toBe('Restart')
    expect(restartLabel(SESSION, 7)).toBe('Restarting in 7')
    expect(restartLabel(SESSION, 0)).toBe('Restarting…')
  })
})

describe('useSessionRestart', () => {
  it('stops, counts down from ten, then starts the same agent again', async () => {
    const { d, seen, restarter } = deps()
    const next = await restarter.restart(SESSION)

    expect(next).toEqual({ id: 's2' })
    expect(d.killSession).toHaveBeenCalledWith('s1')
    expect(RESTART_DELAY_SECONDS).toBe(10)
    expect(seen).toEqual([10, 9, 8, 7, 6, 5, 4, 3, 2, 1])
    expect(d.launchAgent).toHaveBeenCalledWith('ws1', {
      machineId: 'm1',
      kind: 'claude-code',
      cols: 100,
      rows: 30,
    })
    expect(d.killSession.mock.invocationCallOrder[0]).toBeLessThan(d.wait.mock.invocationCallOrder[0])
    expect(d.recordTelemetry).toHaveBeenCalledWith('ui_session_restart', 'ws1')
    expect(restarter.session.value).toBe(null)
    expect(restarter.countdown.value).toBe(0)
  })

  it('starts with the selections the workspace last launched with', async () => {
    rememberLaunchChoice('ws1', {
      machineId: 'm1',
      kind: 'acp-gateway',
      params: { agent: 'codex-acp', model: 'gpt-x', effort: 'high' },
    })
    const { d, restarter } = deps()
    await restarter.restart({ ...SESSION, kind: 'acp-gateway' })

    expect(d.launchAgent).toHaveBeenCalledWith('ws1', {
      machineId: 'm1',
      kind: 'acp-gateway',
      cols: 100,
      rows: 30,
      agent: 'codex-acp',
      model: 'gpt-x',
      effort: 'high',
    })
  })

  it('holds the session while it restarts, and refuses a second restart meanwhile', async () => {
    let release
    const { d, restarter } = deps({ killSession: vi.fn(() => new Promise((r) => (release = r))) })
    const first = restarter.restart(SESSION)
    expect(restarter.session.value).toEqual(SESSION)
    expect(await restarter.restart(SESSION)).toBe(null)
    release(true)
    await first
    expect(d.killSession).toHaveBeenCalledTimes(1)
  })

  it('does nothing for a session it cannot start again', async () => {
    const { d, restarter } = deps()
    expect(await restarter.restart({ ...SESSION, workspaceId: '' })).toBe(null)
    expect(d.killSession).not.toHaveBeenCalled()
    expect(restarter.error.value).toBe('')
  })

  it('says why when the stop or the start is refused', async () => {
    const stop = deps({ killSession: vi.fn(() => Promise.reject(new Error('machine offline'))) })
    expect(await stop.restarter.restart(SESSION)).toBe(null)
    expect(stop.restarter.error.value).toBe('machine offline')
    expect(stop.d.launchAgent).not.toHaveBeenCalled()

    const start = deps({ launchAgent: vi.fn(() => Promise.reject(new Error('already has an agent'))) })
    expect(await start.restarter.restart(SESSION)).toBe(null)
    expect(start.restarter.error.value).toBe('already has an agent')
    expect(start.d.recordTelemetry).not.toHaveBeenCalled()

    const bare = deps({ launchAgent: vi.fn(() => Promise.reject(new Error(''))) })
    await bare.restarter.restart(SESSION)
    expect(bare.restarter.error.value).toBe('Failed to restart the session')
  })

  it('says so when the start answers no session', async () => {
    const { restarter } = deps({ launchAgent: vi.fn(() => Promise.resolve({})) })
    expect(await restarter.restart(SESSION)).toBe(null)
    expect(restarter.error.value).toBe('Failed to restart the session')
  })

  it('starts nothing once the page is left mid-countdown', async () => {
    let app
    const d = {
      killSession: vi.fn(() => Promise.resolve(true)),
      launchAgent: vi.fn(),
      wait: vi.fn(() => {
        app.unmount()
        apps = apps.filter((a) => a !== app)
        return Promise.resolve()
      }),
    }
    const mounted = mount(d)
    app = mounted.app
    expect(await mounted.restarter.restart(SESSION)).toBe(null)
    expect(d.wait).toHaveBeenCalledTimes(1)
    expect(d.launchAgent).not.toHaveBeenCalled()
    expect(mounted.restarter.error.value).toBe('')
  })

  it('waits a real second per step by default, and uses the api by default', async () => {
    vi.useFakeTimers()
    try {
      const { restarter } = mount({ measureTerminalSize: () => Promise.resolve({ cols: 80, rows: 24 }) })
      const done = restarter.restart(SESSION)
      await vi.advanceTimersByTimeAsync(0)
      expect(restarter.countdown.value).toBe(10)
      await vi.advanceTimersByTimeAsync(1000)
      expect(restarter.countdown.value).toBe(9)
      await vi.advanceTimersByTimeAsync(9000)
      expect(await done).toEqual({ id: 'new' })
      expect(api.killSession).toHaveBeenCalledWith('s1')
      expect(api.launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1' }))
      expect(recordTelemetry).toHaveBeenCalledWith('ui_session_restart', 'ws1')
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('sessionConfirm', () => {
  it('names the session, the delay and what is lost before a restart', () => {
    expect(sessionConfirm('restart', 'Billing')).toEqual({
      title: 'Restart this session',
      message: `Billing stops now and starts again in ${RESTART_DELAY_SECONDS} seconds as a new session. Whatever it is doing is cut off, and its terminal is not kept.`,
      confirmLabel: 'Restart',
    })
  })

  it('names the session and what is lost before a stop', () => {
    expect(sessionConfirm('stop', 'Billing')).toEqual({
      title: 'Stop this session',
      message: 'Billing stops now. Whatever it is doing is cut off, and its terminal is not kept.',
      confirmLabel: 'Stop',
    })
  })
})

describe('a restart whose person has left', () => {
  it('starts nothing once they sign out as the terminal is measured', async () => {
    const { d, restarter } = deps({
      measureTerminalSize: vi.fn(async () => {
        forgetPersonState()
        return { cols: 100, rows: 30 }
      }),
    })
    expect(await restarter.restart(SESSION)).toBeNull()
    expect(d.launchAgent).not.toHaveBeenCalled()
    expect(restarter.error.value).toBe('')
  })
})
