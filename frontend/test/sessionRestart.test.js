// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Restarting a session: the one call the server answers with the new session,
 * and what the page says meanwhile.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'

const recordTelemetry = vi.fn()
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  restartSession: vi.fn(() => Promise.resolve({ session: { id: 'new' } })),
  recordTelemetry: (...a) => recordTelemetry(...a),
}))

const api = await import('../src/api')
const { useSessionRestart, canRestart, restartLabel, sessionConfirm } = await import(
  '../src/composables/useSessionRestart'
)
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

function deps(extra = {}) {
  const d = {
    restartSession: vi.fn(() => Promise.resolve({ session: { id: 's2' } })),
    measureTerminalSize: vi.fn(() => Promise.resolve({ cols: 100, rows: 30 })),
    recordTelemetry: vi.fn(),
    ...extra,
  }
  return { d, ...mount(d) }
}

beforeEach(() => recordTelemetry.mockReset())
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
  it('names the button, then says it is restarting', () => {
    expect(restartLabel(null)).toBe('Restart')
    expect(restartLabel(SESSION)).toBe('Restarting…')
  })
})

describe('useSessionRestart', () => {
  it('asks the server to restart it, with the size of the terminal to come', async () => {
    const { d, restarter } = deps()
    expect(await restarter.restart(SESSION)).toEqual({ id: 's2' })
    expect(d.restartSession).toHaveBeenCalledWith('s1', { cols: 100, rows: 30 })
    expect(d.recordTelemetry).toHaveBeenCalledWith('ui_session_restart', 'ws1')
    expect(restarter.session.value).toBe(null)
  })

  it('holds the session while it restarts, and refuses a second restart meanwhile', async () => {
    let release
    const { d, restarter } = deps({ restartSession: vi.fn(() => new Promise((r) => (release = r))) })
    const first = restarter.restart(SESSION)
    expect(restarter.session.value).toEqual(SESSION)
    expect(await restarter.restart(SESSION)).toBe(null)
    await vi.waitFor(() => expect(d.restartSession).toHaveBeenCalledTimes(1))
    release({ session: { id: 's2' } })
    await first
    expect(d.restartSession).toHaveBeenCalledTimes(1)
  })

  it('does nothing for a session it cannot start again', async () => {
    const { d, restarter } = deps()
    expect(await restarter.restart({ ...SESSION, workspaceId: '' })).toBe(null)
    expect(d.restartSession).not.toHaveBeenCalled()
    expect(restarter.error.value).toBe('')
  })

  it('says why when it is refused', async () => {
    const refused = deps({ restartSession: vi.fn(() => Promise.reject(new Error('that machine is not connected'))) })
    expect(await refused.restarter.restart(SESSION)).toBe(null)
    expect(refused.restarter.error.value).toBe('that machine is not connected')
    expect(refused.d.recordTelemetry).not.toHaveBeenCalled()

    const bare = deps({ restartSession: vi.fn(() => Promise.reject(new Error(''))) })
    await bare.restarter.restart(SESSION)
    expect(bare.restarter.error.value).toBe('Failed to restart the session')
  })

  it('says so when the answer names no session', async () => {
    const { restarter } = deps({ restartSession: vi.fn(() => Promise.resolve(null)) })
    expect(await restarter.restart(SESSION)).toBe(null)
    expect(restarter.error.value).toBe('Failed to restart the session')
  })

  it('takes a page left meanwhile nowhere, and tells it nothing', async () => {
    for (const answer of [
      () => Promise.resolve({ session: { id: 's2' } }),
      () => Promise.reject(new Error('refused')),
    ]) {
      let app
      const mounted = deps({
        restartSession: vi.fn(() => {
          app.unmount()
          apps = apps.filter((a) => a !== app)
          return answer()
        }),
      })
      app = mounted.app
      expect(await mounted.restarter.restart(SESSION)).toBe(null)
      expect(mounted.restarter.error.value).toBe('')
    }
  })

  it('uses the api by default', async () => {
    const { restarter } = mount({ measureTerminalSize: () => Promise.resolve({ cols: 80, rows: 24 }) })
    expect(await restarter.restart(SESSION)).toEqual({ id: 'new' })
    expect(api.restartSession).toHaveBeenCalledWith('s1', { cols: 80, rows: 24 })
    expect(recordTelemetry).toHaveBeenCalledWith('ui_session_restart', 'ws1')
  })
})

describe('sessionConfirm', () => {
  it('names the session and what is lost before a restart', () => {
    expect(sessionConfirm('restart', 'Billing')).toEqual({
      title: 'Restart this session',
      message: 'Billing stops now and starts again as a new session. Whatever it is doing is cut off, and its terminal is not kept.',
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
    expect(d.restartSession).not.toHaveBeenCalled()
    expect(restarter.error.value).toBe('')
  })

  it.each([
    ['answered', async () => ({ session: { id: 's2' } })],
    ['refused', async () => { throw new Error('gone') }],
  ])('tells them nothing of one %s after they signed out', async (_, answer) => {
    const { d, restarter } = deps({
      restartSession: vi.fn(() => {
        forgetPersonState()
        return answer()
      }),
    })
    expect(await restarter.restart(SESSION)).toBeNull()
    expect(d.recordTelemetry).not.toHaveBeenCalled()
    expect(restarter.error.value).toBe('')
  })
})
