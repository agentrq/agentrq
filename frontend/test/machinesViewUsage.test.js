// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The machines list draws each machine's CPU and memory with the same tiles as
 * Machine Info: meters, free memory of the total, and red past 90%.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: {} }),
  useRouter: () => ({ push: vi.fn() }),
}))
const connected = ref(false)
const stream = { handler: null }
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent(fn) { stream.handler = fn }, isConnected: connected }),
}))

let machines = []
const fetchMachines = vi.fn(() => Promise.resolve({ machines }))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchMachines: (...args) => fetchMachines(...args),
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
  connected.value = false
  fetchMachines.mockImplementation(() => Promise.resolve({ machines }))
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

// After a restart the daemon is down: its last readings stopped being true,
// and the card says what brings it back instead.
describe('MachinesView: an offline machine', () => {
  it('says when it was last seen and how to start it again, in place of its readings', async () => {
    const lastSeenAt = new Date(Date.now() - 10 * 60_000).toISOString()
    machines = [
      { ...base, id: 'm1', name: 'down', online: false, lastSeenAt, metrics: metrics(10, 1_000_000_000) },
      { ...base, id: 'm2', name: 'off', online: false, enabled: false },
      { ...base, id: 'm3', name: 'up', metrics: metrics(10, 1_000_000_000) },
    ]
    const el = await mount()
    const notes = [...el.querySelectorAll('[data-test=machine-offline]')]
    expect(notes).toHaveLength(1)
    expect(notes[0].textContent.replace(/\s+/g, ' ').trim()).toBe(
      'Offline, last seen 10m ago. Run agentrqd serve on it to bring it back.'
    )
    // Its stale tiles go; the online machine keeps them.
    expect(el.querySelectorAll('[data-testid=tile-cpu]')).toHaveLength(1)
  })
})

// With no machine the page opens on the add panel; the empty state's own
// "Add your first machine" beneath it would offer the same thing twice.
describe('MachinesView: no machine yet', () => {
  it('shows the add panel alone, and the empty state once it is closed', async () => {
    machines = []
    const el = await mount()
    expect(el.textContent).toContain('Add a machine')
    expect(el.textContent).not.toContain('No machines yet')
    ;[...el.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Done').click()
    await settle()
    expect(el.textContent).toContain('No machines yet')
    expect(el.textContent).toContain('Add your first machine')
  })
})

// Nothing replays a machine event sent while the stream was down.
describe('MachinesView: the stream reconnecting', () => {
  it('reads the machines again', async () => {
    machines = [{ ...base, id: 'm1', name: 'box' }]
    const el = await mount()
    connected.value = true
    await settle()

    machines = [...machines, { ...base, id: 'm2', name: 'spare-laptop' }]
    connected.value = false
    await settle()
    expect(el.textContent).not.toContain('spare-laptop')
    connected.value = true
    await settle()
    expect(el.textContent).toContain('spare-laptop')
  })

  // The re-read's answer predates a session that starts while it is in flight:
  // written over it, the card would count one agent too few for good.
  it('keeps a live change that lands while it re-reads, and reads again', async () => {
    machines = [{ ...base, id: 'm1', name: 'box', sessions: 0 }]
    const el = await mount()
    connected.value = true
    await settle()
    const agents = () => el.querySelector('p.tabular-nums').parentElement.textContent.replace(/\s+/g, '')
    expect(agents()).toBe('0agents')

    let answer
    fetchMachines.mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    connected.value = false
    await settle()
    connected.value = true
    await settle()
    const asked = fetchMachines.mock.calls.length

    stream.handler({ type: 'session.updated', payload: { id: 's1', machineId: 'm1', status: 'running' } })
    await settle()
    expect(agents()).toBe('1agent')

    const stale = machines
    machines = [{ ...base, id: 'm1', name: 'box', sessions: 1 }]
    fetchMachines.mockImplementation(() => Promise.resolve({ machines }))
    answer({ machines: stale })
    await settle()
    expect(agents()).toBe('1agent')
    expect(fetchMachines).toHaveBeenCalledTimes(asked + 1)
  })
})

describe('a held machine in the list', () => {
  it('is marked, and read again at its next event', async () => {
    machines = [{ ...base, id: 'm1', name: 'box', needsConfirmation: true }]
    const el = await mount()
    const mark = () => el.querySelector('[data-test="machine-held"]')
    expect(mark().textContent).toBe('Confirm')
    machines = [{ ...base, id: 'm1', name: 'box' }]
    stream.handler({ type: 'machine.updated', payload: { id: 'm1', online: true } })
    await settle()
    expect(mark()).toBeNull()
  })

  // A machine enrolled just now must still be missing from the list when its
  // first event comes.
  it('is not read again while a code is on screen', async () => {
    machines = [{ ...base, id: 'm1', name: 'box', needsConfirmation: true }]
    const el = await mount()
    ;[...el.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Add machine').click()
    await settle()
    const asked = fetchMachines.mock.calls.length
    stream.handler({ type: 'machine.updated', payload: { id: 'm1', online: true } })
    await settle()
    expect(fetchMachines).toHaveBeenCalledTimes(asked)
  })
})
