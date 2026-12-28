// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'm1' } }),
  useRouter: () => ({ push: vi.fn() }),
}))
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {} }),
}))

const HELD = {
  id: 'm1', name: 'pi', enabled: true, online: true, os: 'linux', arch: 'arm64', version: '0.9.3',
  needsConfirmation: true, connectedFrom: '192.0.2.7',
}
let machine
const confirmMachine = vi.fn()
let unreadable = false

vi.mock('../src/api', () => ({
  getMachine: () => (unreadable ? Promise.reject(new Error('down')) : Promise.resolve({ machine })),
  fetchMachineSessions: () => Promise.resolve({ sessions: [] }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  fetchAcpAgents: () => Promise.resolve({ agents: [] }),
  fetchAcpModels: () => Promise.resolve({ agent: '', models: [] }),
  confirmMachine: (...a) => confirmMachine(...a),
  updateMachine: vi.fn(),
  deleteMachine: vi.fn(),
  killSession: vi.fn(),
  restartDaemon: vi.fn(),
  recordTelemetry: vi.fn(),
  launchAgent: vi.fn(),
  restartSession: vi.fn(),
  API_BASE_URL: '/api/v1',
}))

const { default: MachineDetailView } = await import('../src/views/MachineDetailView.vue')
const { useToasts } = await import('../src/composables/useToasts')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const banner = () => document.body.querySelector('[data-test="machine-confirm"]')
const button = () => [...(banner()?.querySelectorAll('button') ?? [])][0]
const stale = () => document.body.querySelector('[data-test="machine-stale"]')

let app
async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(MachineDetailView) })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.mount(el)
  await settle()
}

beforeEach(() => {
  localStorage.clear()
  machine = HELD
  confirmMachine.mockReset()
  useToasts().toasts.value = []
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('MachineDetailView: a held machine', () => {
  it('shows where it connects from and confirms that address', async () => {
    confirmMachine.mockImplementation(() => {
      machine = { ...HELD, needsConfirmation: undefined, connectedFrom: undefined }
      return Promise.resolve(true)
    })
    await mount()
    expect(banner().textContent).toContain('192.0.2.7')
    expect(banner().textContent).toContain('online')
    expect(stale()).toBeNull()

    button().click()
    await settle()
    expect(confirmMachine).toHaveBeenCalledWith('m1', '192.0.2.7')
    expect(banner()).toBeNull()
    expect(useToasts().toasts.value.map((t) => t.message)).toContain('Machine confirmed')
  })

  it('says why it could not, and asks again', async () => {
    confirmMachine.mockRejectedValueOnce(new Error('it connects from elsewhere now')).mockRejectedValueOnce({})
    await mount()
    button().click()
    await settle()
    expect(banner()).not.toBeNull()
    expect(useToasts().toasts.value.map((t) => t.message)).toContain('it connects from elsewhere now')
    button().click()
    await settle()
    expect(useToasts().toasts.value.map((t) => t.message)).toContain('Failed to confirm this machine')
  })

  it('reads the address again after a refusal, whatever its agentrqd is', async () => {
    machine = { ...HELD, version: '0.8.0' }
    confirmMachine.mockImplementation(() => {
      machine = { ...machine, connectedFrom: '192.0.2.8' }
      return Promise.reject(new Error('it connects from elsewhere now'))
    })
    await mount()
    button().click()
    await settle()
    expect(banner().textContent).toContain('192.0.2.8')
  })

  it('keeps what it shows when it cannot be read again after a refusal', async () => {
    await mount()
    confirmMachine.mockImplementation(() => {
      unreadable = true
      return Promise.reject(new Error('it connects from elsewhere now'))
    })
    button().click()
    await settle()
    expect(banner().textContent).toContain('192.0.2.7')
    unreadable = false
  })

  it('takes the yes even when the machine cannot be read after it', async () => {
    await mount()
    confirmMachine.mockImplementation(() => {
      unreadable = true
      return Promise.resolve()
    })
    button().click()
    await settle()
    expect(document.body.textContent).not.toContain('Failed to confirm')
    unreadable = false
  })

  it('cannot be confirmed while it is not connected', async () => {
    machine = { ...HELD, online: false, connectedFrom: '' }
    await mount()
    expect(button().disabled).toBe(true)
    expect(banner().textContent).toContain('an unknown address')
    expect(banner().textContent).toContain('Offline')
  })

  it('says a machine still has its old token', async () => {
    machine = { ...HELD, needsConfirmation: false, credentialStale: true }
    await mount()
    expect(banner()).toBeNull()
    expect(stale().textContent).toContain('update agentrqd')
  })
})

// jsdom lays nothing out, so what keeps a phone's box readable is read from
// the classes.
describe('the box of a held machine on a phone', () => {
  it('has its button under the text, and breaks no address in two', async () => {
    machine = { ...HELD }
    await mount()
    expect([...banner().classList]).toEqual(expect.arrayContaining(['flex-col', 'sm:flex-row', 'sm:items-start']))
    expect([...banner().classList]).not.toContain('items-start')
    const address = [...banner().querySelectorAll('p')].at(-1)
    expect(address.textContent).toContain('192.0.2.7')
    expect([...address.classList]).toContain('break-words')
    expect([...address.classList]).not.toContain('break-all')
  })
})
