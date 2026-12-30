// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, effectScope, h, nextTick, ref } from 'vue'

const api = vi.hoisted(() => ({ getTerminalText: vi.fn() }))
vi.mock('../src/api', () => api)
const bus = vi.hoisted(() => ({ handlers: new Set(), joined: 0 }))
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({
    onEvent: (fn) => bus.handlers.add(fn),
    connect: () => bus.joined++,
    disconnect: () => bus.joined--,
  }),
}))

import { useTerminalText, ASKING_POLL, SCREEN_POLL, AFTER_STOP } from '../src/composables/useTerminalText'
import TerminalText from '../src/components/TerminalText.vue'

const flush = async () => {
  await vi.advanceTimersByTimeAsync(0)
  await nextTick()
}

beforeEach(() => {
  vi.useFakeTimers()
  api.getTerminalText.mockReset().mockResolvedValue({})
  bus.handlers.clear()
  bus.joined = 0
})
afterEach(() => vi.useRealTimers())

function use(deps) {
  const scope = effectScope()
  const out = scope.run(() => useTerminalText(deps))
  return { ...out, scope }
}

describe('useTerminalText', () => {
  it('asks only while a question waits or no agent runs', async () => {
    const connected = ref(undefined)
    const asking = ref(false)
    use({ workspaceId: ref('w'), asking, connected })
    await flush()
    connected.value = true
    await flush()
    expect(api.getTerminalText).not.toHaveBeenCalled()
  })

  it('shows the question while it waits, and asks again', async () => {
    api.getTerminalText.mockResolvedValue({ question: 'Proceed?', questionSessionId: 'sA' })
    const asking = ref(true)
    const t = use({ workspaceId: ref('w'), asking })
    await flush()
    expect(t.question.value).toBe('Proceed?')
    expect(t.questionPath.value).toBe('/sessions/sA')
    expect(t.screen.value).toBe('')
    // Gone at the server, as when the right to it is lost: gone here too.
    api.getTerminalText.mockResolvedValue({})
    await vi.advanceTimersByTimeAsync(ASKING_POLL)
    expect(t.question.value).toBe('')
    asking.value = false
    await flush()
    api.getTerminalText.mockClear()
    await vi.advanceTimersByTimeAsync(ASKING_POLL * 3)
    expect(api.getTerminalText).not.toHaveBeenCalled()
  })

  it('shows a stopped agent\'s last screen, which can arrive a moment later', async () => {
    const connected = ref(true)
    const t = use({ workspaceId: ref('w'), asking: ref(false), connected })
    connected.value = false
    await flush()
    expect(t.screen.value).toBe('')
    api.getTerminalText.mockResolvedValue({ screen: 'bye', screenAt: '2026-01-01T10:00:00Z' })
    await vi.advanceTimersByTimeAsync(AFTER_STOP[0])
    expect(t.screen.value).toBe('bye')
    expect(t.screenAt.value).toBe('2026-01-01T10:00:00Z')
    api.getTerminalText.mockResolvedValue({})
    await vi.advanceTimersByTimeAsync(SCREEN_POLL)
    expect(t.screen.value).toBe('')
    expect(t.screenAt.value).toBe(null)
  })

  it('looks for a late last screen a few times, then stops', async () => {
    const connected = ref(true)
    use({ workspaceId: ref('w'), asking: ref(false), connected })
    connected.value = false
    await flush()
    api.getTerminalText.mockClear()
    for (const wait of AFTER_STOP) await vi.advanceTimersByTimeAsync(wait)
    expect(api.getTerminalText).toHaveBeenCalledTimes(AFTER_STOP.length)
    await vi.advanceTimersByTimeAsync(SCREEN_POLL * 3)
    expect(api.getTerminalText).toHaveBeenCalledTimes(AFTER_STOP.length)
  })

  it('reads again when a session ends, for one that never connected', async () => {
    const connected = ref(false)
    const t = use({ workspaceId: ref('w'), asking: ref(false), connected })
    await flush()
    expect(t.screen.value).toBe('')
    expect(bus.joined).toBe(1)
    const say = (event) => bus.handlers.forEach((fn) => fn(event))
    api.getTerminalText.mockClear().mockResolvedValue({ screen: 'command not found' })
    say(null)
    say({ type: 'machine.updated', payload: {} })
    say({ type: 'session.updated' })
    say({ type: 'session.updated', payload: { status: 'running' } })
    await flush()
    expect(api.getTerminalText).not.toHaveBeenCalled()
    say({ type: 'session.updated', payload: { status: 'failed' } })
    await flush()
    expect(t.screen.value).toBe('command not found')
    // With an agent connected there is no screen to read.
    connected.value = true
    await flush()
    api.getTerminalText.mockClear()
    say({ type: 'session.updated', payload: { status: 'exited' } })
    await flush()
    expect(api.getTerminalText).not.toHaveBeenCalled()
    t.scope.stop()
    expect(bus.joined).toBe(0)
  })

  it('keeps what it shows while the server does not answer, not once it refuses', async () => {
    api.getTerminalText.mockResolvedValue({ screen: 'bye' })
    const t = use({ workspaceId: ref('w'), asking: ref(false), connected: ref(false) })
    await flush()
    api.getTerminalText.mockRejectedValue(Object.assign(new Error('bad gateway'), { status: 502 }))
    await vi.advanceTimersByTimeAsync(SCREEN_POLL)
    expect(t.screen.value).toBe('bye')
    api.getTerminalText.mockRejectedValue(new Error('offline'))
    await vi.advanceTimersByTimeAsync(SCREEN_POLL)
    expect(t.screen.value).toBe('bye')
    api.getTerminalText.mockRejectedValue(Object.assign(new Error('no'), { status: 403 }))
    await vi.advanceTimersByTimeAsync(SCREEN_POLL)
    expect(t.screen.value).toBe('')
  })

  it('drops what a refused or late answer would show', async () => {
    let answer
    api.getTerminalText.mockImplementation(() => new Promise((resolve) => { answer = resolve }))
    const workspaceId = ref('one')
    const t = use({ workspaceId, asking: ref(true) })
    const first = answer
    workspaceId.value = 'two'
    await flush()
    first({ question: 'of one' })
    await flush()
    expect(t.question.value).toBe('')
    expect(t.questionPath.value).toBe('')
    // A late failure of an earlier read is as stale as a late answer.
    let fail
    api.getTerminalText.mockImplementationOnce(() => new Promise((_, reject) => { fail = reject }))
    workspaceId.value = 'late'
    await flush()
    workspaceId.value = 'two'
    await flush()
    fail(new Error('offline'))
    await flush()
    api.getTerminalText.mockRejectedValue(Object.assign(new Error('no'), { status: 403 }))
    workspaceId.value = 'three'
    await flush()
    expect(t.question.value).toBe('')
    workspaceId.value = ''
    await flush()
    t.scope.stop()
    api.getTerminalText.mockClear()
    await vi.advanceTimersByTimeAsync(SCREEN_POLL)
    expect(api.getTerminalText).not.toHaveBeenCalled()
  })

  it('treats an empty body as nothing', async () => {
    api.getTerminalText.mockResolvedValue(null)
    const t = use({ workspaceId: ref('w'), asking: ref(true) })
    await flush()
    expect(t.question.value).toBe('')
  })
})

describe('TerminalText', () => {
  function mount(props) {
    const el = document.createElement('div')
    const app = createApp({ render: () => h(TerminalText, props) })
    app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default()) })
    app.mount(el)
    return el
  }

  it('says a question waits in one line, with a way to the terminal and never its text', () => {
    const el = mount({ asking: true, to: '/sessions/s/terminal' })
    expect(el.textContent).toContain('Claude Code is waiting for you in its terminal')
    expect(el.querySelector('pre')).toBe(null)
    expect(el.querySelector('button')).toBe(null)
    expect(el.querySelector('[data-testid="terminal-question-open"]').getAttribute('href')).toBe('/sessions/s/terminal')
  })

  it('offers no way there when there is no terminal to open', () => {
    const el = mount({ asking: true })
    expect(el.textContent).toContain('Claude Code is waiting for you in its terminal')
    expect(el.querySelector('pre')).toBe(null)
    expect(el.querySelector('a')).toBe(null)
  })

  it('folds a stopped agent\'s last screen, and draws nothing without one', () => {
    const el = mount({ screen: 'bye', screenAt: '2026-01-01T10:00:00Z' })
    expect(el.querySelector('[data-testid="terminal-last-screen-text"]').textContent).toBe('bye')
    expect(el.querySelector('summary').textContent).toContain('·')
    expect(mount({ screen: 'bye' }).querySelector('summary').textContent).not.toContain('·')
    expect(mount({}).querySelector('pre')).toBe(null)
  })
})
