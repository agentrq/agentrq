// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'

const api = vi.hoisted(() => ({
  fetchWorkspaceSessions: vi.fn(), interruptSession: vi.fn(), killSession: vi.fn(),
  restartSession: vi.fn(), recordTelemetry: vi.fn(), TELEMETRY_UI_SESSION_RESTART: 1,
}))
vi.mock('../src/api', () => api)
const toasts = vi.hoisted(() => ({ notifySuccess: vi.fn(), notifyError: vi.fn() }))
vi.mock('../src/composables/useToasts', () => ({ useToasts: () => toasts }))
vi.mock('../src/composables/useLaunchTerminalSize', () => ({ launchTerminalSize: async () => ({ cols: 80, rows: 24 }) }))
vi.mock('../src/components/DeleteModal.vue', async () => {
  const { h } = await import('vue')
  return {
    default: {
      props: ['show', 'title', 'message', 'confirmLabel'],
      emits: ['close', 'confirm'],
      setup: (p, { emit, slots }) => () => (p.show
        ? h('div', { 'data-testid': 'confirm' }, [
          slots.icon?.(),
          h('p', `${p.title}|${p.message}`),
          h('button', { 'data-testid': 'confirm-yes', onClick: () => emit('confirm') }, p.confirmLabel),
          h('button', { 'data-testid': 'confirm-no', onClick: () => emit('close') }, 'No'),
        ])
        : null),
    },
  }
})

import NoAnswer from '../src/components/NoAnswer.vue'
import { forgetPersonState } from '../src/utils/personState'

const session = { id: 's1', workspaceId: 'w1', machineId: 'm1', kind: 'claude-code' }
let app
let el
let props

const flush = async () => {
  await vi.advanceTimersByTimeAsync(0)
  await nextTick()
}
const at = (id) => el.querySelector(`[data-testid="${id}"]`)
const press = async (id) => {
  at(id).dispatchEvent(new MouseEvent('click'))
  await flush()
}

async function mount(initial) {
  props = reactive({ workspaceId: 'w1', since: null, sessionId: 's1', ...initial })
  el = document.createElement('div')
  app = createApp({ render: () => h(NoAnswer, { ...props }) })
  app.mount(el)
  await flush()
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-01-01T10:12:30Z'))
  api.fetchWorkspaceSessions.mockReset().mockResolvedValue([{ id: 's9', workspaceId: 'w1', machineId: 'm9', kind: 'codex' }, session])
  api.interruptSession.mockReset().mockResolvedValue()
  api.killSession.mockReset().mockResolvedValue()
  api.restartSession.mockReset().mockResolvedValue({ session: { id: 's2' } })
  toasts.notifySuccess.mockReset()
  toasts.notifyError.mockReset()
})
afterEach(() => {
  app.unmount()
  vi.useRealTimers()
})

const since = '2026-01-01T10:00:00Z'

/** A restart the server has not answered yet. */
function underWay() {
  const done = {}
  api.restartSession.mockReturnValueOnce(new Promise((resolve, reject) => Object.assign(done, { resolve, reject })))
  return done
}

describe('NoAnswer', () => {
  it('shows nothing while the agent answers, and asks for nothing', async () => {
    await mount()
    expect(at('no-answer')).toBeNull()
    expect(api.fetchWorkspaceSessions).not.toHaveBeenCalled()
  })

  it('counts the minutes, and goes when the agent answers', async () => {
    await mount({ since })
    expect(at('no-answer-text').textContent).toBe('No answer for 12 minutes')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(at('no-answer-text').textContent).toBe('No answer for 13 minutes')
    props.since = null
    await flush()
    expect(at('no-answer')).toBeNull()
  })

  it('sends Esc at once, and says so or why not', async () => {
    await mount({ since })
    await press('no-answer-interrupt')
    expect(api.interruptSession).toHaveBeenCalledWith('s1')
    expect(toasts.notifySuccess).toHaveBeenCalledWith('Asked the machine to send Esc')
    api.interruptSession.mockRejectedValue(new Error('update agentrqd'))
    await press('no-answer-interrupt')
    expect(toasts.notifyError).toHaveBeenCalledWith('update agentrqd')
    api.interruptSession.mockRejectedValue({})
    await press('no-answer-interrupt')
    expect(toasts.notifyError).toHaveBeenLastCalledWith('Failed to interrupt the agent')
  })

  it('stops only once it is confirmed', async () => {
    await mount({ since })
    await press('no-answer-stop')
    expect(api.killSession).not.toHaveBeenCalled()
    await press('confirm-no')
    expect(at('confirm')).toBeNull()
    await press('no-answer-stop')
    await press('confirm-yes')
    expect(api.killSession).toHaveBeenCalledWith('s1')
  })

  it('starts again after saying what is kept, and says so until it has', async () => {
    const done = underWay()
    await mount({ since })
    await press('no-answer-restart')
    expect(at('confirm').textContent).toContain('The task and its messages are kept; what the agent had in its head is not.')
    expect(at('confirm').textContent).toContain('Start the agent again|')
    expect(at('confirm-yes').textContent).toBe('Start again')
    await press('confirm-yes')
    expect(api.restartSession).toHaveBeenCalledWith('s1', { cols: 80, rows: 24 })
    expect(api.killSession).not.toHaveBeenCalled()
    // The old agent gone, the page says it answers again: this is still said.
    props.since = null
    await flush()
    expect(at('no-answer-text').textContent).toBe('Restarting…')
    expect(at('no-answer-interrupt')).toBeNull()
    done.resolve({ session: { id: 's2' } })
    await flush()
    expect(at('no-answer')).toBeNull()
    expect(toasts.notifyError).not.toHaveBeenCalled()
  })

  it('tells how it went though the page is left', async () => {
    const done = underWay()
    await mount({ since })
    await press('no-answer-restart')
    await press('confirm-yes')
    app.unmount()
    done.reject(new Error('that machine is not connected'))
    await flush()
    expect(toasts.notifyError).toHaveBeenCalledWith('that machine is not connected')
    await mount({ since: null })
  })

  it('says it for its own workspace alone, and starts one at a time', async () => {
    const done = underWay()
    await mount({ since })
    await press('no-answer-restart')
    await press('confirm-yes')
    api.fetchWorkspaceSessions.mockResolvedValue([{ id: 's3', workspaceId: 'w2', machineId: 'm1', kind: 'codex' }])
    Object.assign(props, { workspaceId: 'w2', sessionId: 's3' })
    await flush()
    expect(at('no-answer-text').textContent).toContain('No answer for')
    expect(at('no-answer-restart').disabled).toBe(true)
    done.resolve({ session: { id: 's2' } })
    await flush()
    expect(at('no-answer-restart').disabled).toBe(false)
  })

  it.each([
    ['another agent is named', { sessionId: 's2' }],
    ['the agent answers', { since: null }],
  ])('asks nothing more once %s', async (_, change) => {
    await mount({ since })
    await press('no-answer-stop')
    Object.assign(props, change)
    await flush()
    expect(at('confirm')).toBeNull()
    expect(api.killSession).not.toHaveBeenCalled()
  })

  it('names the agent it is about to stop', async () => {
    await mount({ since })
    await press('no-answer-stop')
    expect(at('confirm').textContent).toContain('Claude Code stops now.')
    await press('confirm-no')
    props.sessionId = 's9'
    await flush()
    await press('no-answer-stop')
    expect(at('confirm').textContent).toContain('The agent stops now.')
  })

  it('starts nothing once somebody signed out as the terminal is measured', async () => {
    await mount({ since })
    await press('no-answer-restart')
    at('confirm-yes').dispatchEvent(new MouseEvent('click'))
    forgetPersonState()
    await flush()
    expect(api.restartSession).not.toHaveBeenCalled()
    expect(toasts.notifyError).not.toHaveBeenCalled()
  })

  it.each([
    ['answered', (done) => done.resolve()],
    ['refused', (done) => done.reject(new Error('gone'))],
  ])('says nothing of a stop %s once the person who asked has left', async (_, answer) => {
    const done = {}
    api.interruptSession.mockReturnValueOnce(new Promise((resolve, reject) => Object.assign(done, { resolve, reject })))
    await mount({ since })
    await press('no-answer-interrupt')
    forgetPersonState()
    answer(done)
    await flush()
    expect(toasts.notifySuccess).not.toHaveBeenCalled()
    expect(toasts.notifyError).not.toHaveBeenCalled()
  })

  it('says nothing of a restart that failed for the person who left', async () => {
    const done = underWay()
    await mount({ since })
    await press('no-answer-restart')
    await press('confirm-yes')
    forgetPersonState()
    done.reject(new Error('signed out'))
    await flush()
    expect(toasts.notifyError).not.toHaveBeenCalled()
  })

  it('says when it could not be started again', async () => {
    api.restartSession.mockRejectedValue(new Error('no room'))
    await mount({ since })
    await press('no-answer-restart')
    await press('confirm-yes')
    expect(toasts.notifyError).toHaveBeenCalledWith('no room')
  })

  it('acts at once, and offers Start again once the session is read', async () => {
    api.fetchWorkspaceSessions.mockRejectedValueOnce(new Error('away'))
    await mount({ since })
    expect(at('no-answer-interrupt').disabled).toBe(false)
    expect(at('no-answer-stop').disabled).toBe(false)
    expect(at('no-answer-restart').disabled).toBe(true)
    await vi.advanceTimersByTimeAsync(30_000)
    await flush()
    expect(at('no-answer-restart').disabled).toBe(false)
    // Read once, it is not asked for again.
    await vi.advanceTimersByTimeAsync(30_000)
    expect(api.fetchWorkspaceSessions).toHaveBeenCalledTimes(2)
  })

  it('has nothing to act on without the session named', async () => {
    await mount({ since, sessionId: '' })
    for (const id of ['no-answer-interrupt', 'no-answer-stop', 'no-answer-restart']) expect(at(id).disabled).toBe(true)
    expect(api.fetchWorkspaceSessions).not.toHaveBeenCalled()
  })

  it('keeps no session read for another agent', async () => {
    let answer
    api.fetchWorkspaceSessions.mockReturnValueOnce(new Promise((resolve) => { answer = resolve }))
    await mount({ since })
    api.fetchWorkspaceSessions.mockResolvedValue([])
    props.sessionId = 's2'
    await flush()
    answer([session])
    await flush()
    expect(at('no-answer-restart').disabled).toBe(true)
  })
})
