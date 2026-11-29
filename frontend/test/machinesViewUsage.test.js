// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The machines list draws each machine's CPU and memory with the same tiles as
 * Machine Info: meters, free memory of the total, and red past 90%.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: {} }),
  useRouter: () => ({ push: vi.fn() }),
}))
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {} }),
}))

let machines = []
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchMachines: () => Promise.resolve({ machines }),
  createEnrolmentCode: () => Promise.resolve({ code: 'ABCD-EFGH' }),
  serverOrigin: () => Promise.resolve('https://agentrq.example'),
}))

const { default: MachinesView } = await import('../src/views/MachinesView.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))

let app
async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(MachinesView) })
  app.mount(el)
  await settle()
  return el
}

afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

const base = { enabled: true, online: true, os: 'linux', arch: 'amd64', version: '0.9.3' }
const metrics = (cpuPercent, memAvailable) => ({
  cpuPercent,
  memAvailable,
  memTotal: 32_000_000_000,
  reportedAt: new Date().toISOString(),
})

describe('MachinesView: CPU and memory on each card', () => {
  it('meters both, as Machine Info does', async () => {
    machines = [{ ...base, id: 'm1', name: 'box', metrics: metrics(71.9, 15_400_000_000) }]
    const el = await mount()
    const cpu = el.querySelector('[data-testid=tile-cpu]')
    expect(cpu.textContent).toContain('71.9%')
    const cpuCells = [...cpu.querySelectorAll('span')]
    expect(cpuCells).toHaveLength(10)
    expect(cpuCells.filter((c) => c.className.includes('bg-black'))).toHaveLength(7)
    expect(cpu.querySelector('p:nth-child(2)').className).not.toContain('text-red-800')

    const mem = el.querySelector('[data-testid=tile-memory]')
    expect(mem.textContent).toContain('15.4 GB')
    expect(mem.textContent).toContain('free of 32.0 GB')
    const memCells = [...mem.querySelectorAll('span')]
    expect(memCells.filter((c) => c.className.includes('bg-gray-500'))).toHaveLength(5)
    expect(cpu.parentElement.className).toContain('grid-cols-2')
  })

  it('warns past 90%, and shows no tiles before a first reading', async () => {
    machines = [
      { ...base, id: 'm1', name: 'hot', metrics: metrics(95, 1_000_000_000) },
      { ...base, id: 'm2', name: 'new' },
    ]
    const el = await mount()
    expect(el.querySelectorAll('[data-testid=tile-cpu]')).toHaveLength(1)
    expect(el.querySelector('[data-testid=tile-cpu] p:nth-child(2)').className).toContain('text-red-800')
    const mem = [...el.querySelector('[data-testid=tile-memory]').querySelectorAll('span')]
    expect(mem.filter((c) => c.className.includes('bg-black'))).toHaveLength(10)
    expect(el.textContent).toContain('No readings yet')
  })
})
