// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A session whose agent waits on a sign-in, or failed one: the page says to
 * update an agentrqd too old to sign agents in, and otherwise offers Sign in,
 * in place of the agent's own pointer to a terminal on the machine.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'sess-1' } }),
  useRouter: () => ({ push }),
}))

vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {}, isConnected: ref(false) }),
}))

// The terminal only matters here for telling the page the agent waits on a sign-in.
let tellAuth
vi.mock('../src/components/SessionTerminal.vue', () => ({
  default: {
    emits: ['auth'],
    setup(_, { emit }) {
      tellAuth = () => emit('auth')
      return () => h('div')
    },
  },
}))

// The dialog's own behaviour is tested with it; here, what it is opened with.
let dialog
vi.mock('../src/components/AgentSignInDialog.vue', () => ({
  default: {
    props: ['show', 'agent', 'machine', 'workspaceId'],
    emits: ['close'],
    setup(props, { emit }) {
      dialog = { props, close: () => emit('close') }
      return () => h('div')
    },
  },
}))

let session
const getSession = vi.fn(() => Promise.resolve({ session }))
const getMachine = vi.fn()
vi.mock('../src/api', () => ({
  getSession: (...a) => getSession(...a),
  getMachine: (...a) => getMachine(...a),
  killSession: vi.fn(),
  launchAgent: vi.fn(),
  recordTelemetry: vi.fn(),
  API_BASE_URL: '/api/v1',
}))

const { default: SessionTerminalView } = await import('../src/views/SessionTerminalView.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const q = (name) => document.body.querySelector(`[data-test="${name}"]`)

let app
async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(SessionTerminalView) })
  app.mount(el)
  await settle()
}

beforeEach(() => {
  session = { id: 'sess-1', machineId: 'm1', machineName: 'build-box', kind: 'acp-gateway', agent: 'antigravity', status: 'running', workspaceId: 'ws1' }
  push.mockReset()
  dialog = null
  getSession.mockReset().mockImplementation(() => Promise.resolve({ session }))
  getMachine.mockReset().mockResolvedValue({ machine: { id: 'm1', name: 'build-box', version: '0.27.2' } })
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('SessionTerminalView: an agent that is not signed in', () => {
  it('says nothing, and asks nothing, for an agent that never asks', async () => {
    await mount()
    expect(q('agent-auth-notice')).toBeNull()
    expect(getMachine).not.toHaveBeenCalled()
  })

  it('on an older agentrqd, says to update it, and leads to the machine', async () => {
    getMachine.mockResolvedValue({ machine: { id: 'm1', name: 'build-box', version: '0.27.1' } })
    await mount()
    tellAuth()
    await settle()
    expect(getMachine).toHaveBeenCalledWith('m1')
    expect(q('agent-auth-notice').textContent).toContain('Update agentrqd on build-box to sign this agent in from AgentRQ.')
    expect(q('agent-auth-sign-in')).toBeNull()
    expect(dialog).toBeNull()
    q('agent-auth-update').click()
    expect(push).toHaveBeenCalledWith('/machines/m1')
  })

  it('on one that can, offers Sign in, which opens the dialog for this agent and machine', async () => {
    await mount()
    tellAuth()
    await settle()
    expect(q('agent-auth-notice').textContent).toContain("This agent isn't signed in on build-box.")
    expect(q('agent-auth-update')).toBeNull()
    expect(dialog.props.show).toBe(false)
    q('agent-auth-sign-in').click()
    await settle()
    expect(dialog.props).toMatchObject({ show: true, agent: { id: 'antigravity' }, machine: { id: 'm1', name: 'build-box' }, workspaceId: 'ws1' })
    dialog.close()
    await settle()
    expect(dialog.props.show).toBe(false)
  })

  it('after a start that failed on the sign-in, says so with no output to read', async () => {
    session = { ...session, status: 'failed', error: '[auth] Authentication failed (oauth-personal): No browser is available here', workspaceId: undefined }
    getMachine.mockResolvedValue({ machine: { id: 'm1', name: 'build-box', version: '0.26.0' } })
    await mount()
    expect(q('agent-auth-notice').textContent).toContain('Update agentrqd on build-box')
  })

  it("offers Sign in when the machine can't be read, whose dialog says what the machine lacks", async () => {
    getMachine.mockRejectedValue(new Error('offline'))
    await mount()
    tellAuth()
    await settle()
    expect(q('agent-auth-notice').textContent).toContain("This agent isn't signed in on build-box.")
    q('agent-auth-sign-in').click()
    await settle()
    expect(dialog.props.machine).toEqual({ id: 'm1', name: 'build-box' })
  })

  it('reads an answer with no machine in it as unread', async () => {
    getMachine.mockResolvedValue({})
    await mount()
    tellAuth()
    await settle()
    expect(dialog.props.machine).toEqual({ id: 'm1', name: 'build-box' })
  })

  it('names the update without a Sign in it cannot offer, for a session with no agent or machine', async () => {
    session = { ...session, agent: undefined }
    await mount()
    tellAuth()
    await settle()
    expect(q('agent-auth-notice')).toBeTruthy()
    expect(q('agent-auth-sign-in')).toBeNull()
    expect(dialog).toBeNull()

    app.unmount()
    session = { ...session, machineId: undefined }
    getMachine.mockClear()
    await mount()
    tellAuth()
    await settle()
    expect(getMachine).not.toHaveBeenCalled()
    expect(q('agent-auth-notice')).toBeNull()
  })
})
