// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: {} }),
  useRouter: () => ({ push: vi.fn() }),
}))
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {}, isConnected: ref(false) }),
}))

let machines = []
const createEnrolmentCode = vi.fn(() => Promise.resolve({ code: 'ABCD-EFGH' }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchMachines: () => Promise.resolve({ machines }),
  createEnrolmentCode: () => createEnrolmentCode(),
  serverOrigin: () => Promise.resolve('https://agentrq.example'),
  fetchUser: () => Promise.resolve({ id: 'bob' }),
}))

const { default: MachinesView } = await import('../src/views/MachinesView.vue')
const { startPageAccount } = await import('../src/utils/pageAccount.js')

let app
async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(MachinesView) })
  app.mount(el)
  await new Promise((resolve) => setTimeout(resolve, 30))
  return el
}
const buttons = (el) => [...el.querySelectorAll('button')].map((b) => b.textContent.trim())

afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  createEnrolmentCode.mockClear()
  startPageAccount(null)
  machines = []
})

describe('MachinesView on a second account', () => {
  it('requests a first code', async () => {
    startPageAccount('ada')
    const el = await mount()
    expect(createEnrolmentCode).toHaveBeenCalledTimes(1)
    expect(el.textContent).not.toContain('Failed')
  })

  it('offers to add another machine', async () => {
    startPageAccount('ada')
    machines = [{ id: 'm1', name: 'box', enabled: true, online: true, os: 'linux', arch: 'amd64', version: '0.9.3' }]
    const el = await mount()
    expect(el.textContent).toContain('box')
    expect(buttons(el).some((b) => b.startsWith('Add'))).toBe(true)
    expect(el.textContent).not.toContain('Nothing here yet')
  })

  it('still offers a first machine on one\'s own account', async () => {
    startPageAccount('')
    const el = await mount()
    expect(createEnrolmentCode).toHaveBeenCalledTimes(1)
    expect(buttons(el).some((b) => b.startsWith('Add machine'))).toBe(true)
  })
})
