// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The wiring of "a machine just enrolled": the machines page, with its code on
 * screen, hears the new daemon announce itself and opens that machine's Info
 * tab; the machine page opens on the tab its hash names.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'

const push = vi.fn()
let hash = ''
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'm9' }, hash }),
  useRouter: () => ({ push }),
}))

let handler = null
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({
    connect() {},
    disconnect() {},
    onEvent(fn) {
      handler = fn
    },
  }),
}))

const MACHINE = { id: 'm9', name: 'box', enabled: true, online: true, os: 'linux', arch: 'amd64', version: '0.9.3' }

vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchMachines: () => Promise.resolve({ machines: [] }),
  createEnrolmentCode: () => Promise.resolve({ code: 'ABCD-EFGH' }),
  serverOrigin: () => Promise.resolve('https://agentrq.example'),
  getMachine: () => Promise.resolve({ machine: MACHINE }),
  fetchMachineSessions: () => Promise.resolve({ sessions: [] }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  fetchAcpAgents: () => Promise.resolve({ agents: [] }),
  fetchAcpModels: () => Promise.resolve({ agent: '', models: [] }),
}))

const { default: MachinesView } = await import('../src/views/MachinesView.vue')
const { default: MachineDetailView } = await import('../src/views/MachineDetailView.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))

let app
async function mount(view) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(view) })
  app.component('RouterLink', { setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.mount(el)
  await settle()
  return el
}

const headings = (el) => [...el.querySelectorAll('h2')].map((h2) => h2.textContent.trim())

beforeEach(() => {
  push.mockReset()
  handler = null
  hash = ''
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('MachinesView: a machine enrolled while the code is on screen', () => {
  it("opens the new machine's Info tab", async () => {
    const el = await mount(MachinesView)
    expect(headings(el)).toContain('Add a machine')

    handler({ type: 'machine.updated', payload: { id: 'm9', version: '0.9.3' } })
    await settle()

    expect(push).toHaveBeenCalledWith('/machines/m9#info')
    expect(headings(el)).not.toContain('Add a machine')
  })
})

describe('MachineDetailView: a tab named in the hash', () => {
  it('opens on it', async () => {
    hash = '#info'
    const el = await mount(MachineDetailView)
    expect(headings(el)).toContain('Resources')
    expect(headings(el)).not.toContain('Run an agent here')
  })

  it('falls back to the default for a hash that names no tab', async () => {
    hash = '#nope'
    const el = await mount(MachineDetailView)
    expect(headings(el)).toContain('Run an agent here')
  })
})
