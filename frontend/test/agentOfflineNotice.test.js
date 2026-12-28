// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, reactive } from 'vue'

const fetchMachines = vi.fn()
const fetchWorkspaceSessions = vi.fn()
vi.mock('../src/api', () => ({
  fetchMachines: () => fetchMachines(),
  fetchWorkspaceSessions: (id) => fetchWorkspaceSessions(id),
}))
let account = ''
let heard
let reconnected
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: (fn) => (heard = fn), isConnected: { value: false } }),
}))
vi.mock('../src/composables/useStreamReconnect', () => ({
  useStreamReconnect: (_, fn) => (reconnected = fn),
}))
vi.mock('../src/utils/pageAccount', () => ({ pageAccount: () => account }))

const { default: AgentOfflineNotice } = await import('../src/components/AgentOfflineNotice.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 10))
const held = { id: 'm1', name: 'box', enabled: true, online: true, needsConfirmation: true }
const free = { id: 'm2', name: 'pi', enabled: true, online: true }

let app
async function mount(props) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(AgentOfflineNotice, props) })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()) })
  app.mount(el)
  await settle()
}
const said = () => document.body.textContent.replace(/\s+/g, ' ').trim()

beforeEach(() => {
  account = ''
  fetchMachines.mockReset().mockResolvedValue({ machines: [held] })
  fetchWorkspaceSessions.mockReset().mockResolvedValue([])
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('AgentOfflineNotice', () => {
  it('names the machine to confirm and leads to it', async () => {
    await mount({ workspace: { id: 'w1' } })
    expect(said()).toContain('box waits to be confirmed')
    expect(document.body.querySelector('a').getAttribute('href')).toBe('/machines/m1')
  })

  it('tells somebody on another’s account who can', async () => {
    account = 'u2'
    await mount({ workspace: { id: 'w1' }, onlyHeld: true })
    expect(said()).toContain('The person whose account this is has to confirm a machine first')
    expect(document.body.querySelector('a')).toBeNull()
  })

  it('speaks of the machine the agent is on, though another is free', async () => {
    fetchMachines.mockResolvedValue({ machines: [free, held] })
    fetchWorkspaceSessions.mockResolvedValue([{ machineId: 'm1', status: 'running' }])
    await mount({ workspace: { id: 'w1' } })
    expect(said()).toContain('box waits')
  })

  it('says only that it is offline with a machine free to start on', async () => {
    fetchMachines.mockResolvedValue({ machines: [free, held] })
    fetchWorkspaceSessions.mockResolvedValue([])
    await mount({ workspace: { id: 'w1' } })
    expect(said()).toBe('Agent Offline. Messages cannot be delivered.')
  })

  it('says nothing more when it cannot tell', async () => {
    fetchMachines.mockRejectedValue(new Error('down'))
    await mount({ workspace: { id: 'w1' } })
    expect(said()).toBe('Agent Offline. Messages cannot be delivered.')
    app.unmount()
    document.body.innerHTML = ''
    fetchMachines.mockResolvedValue({})
    await mount({ workspace: { id: 'w1' }, onlyHeld: true })
    expect(said()).toBe('')
  })

  it('reads nothing while the agent is connected, and drops a late answer', async () => {
    let answer
    fetchMachines.mockReturnValue(new Promise((resolve) => (answer = resolve)))
    const props = reactive({ workspace: { id: 'w1' }, onlyHeld: true })
    await mount(props)
    props.workspace = { id: 'w1', agentConnected: true }
    await settle()
    answer({ machines: [held] })
    await settle()
    expect(said()).toBe('')
    expect(fetchMachines).toHaveBeenCalledTimes(1)
  })

  it('reads again at a word of the machine it names', async () => {
    await mount({ workspace: { id: 'w1' }, onlyHeld: true })
    heard({ type: 'machine.updated', payload: { id: 'other' } })
    heard({ type: 'session.updated', payload: { id: 'm1' } })
    expect(fetchMachines).toHaveBeenCalledTimes(1)
    fetchMachines.mockResolvedValue({ machines: [{ ...held, needsConfirmation: false }] })
    heard({ type: 'machine.updated', payload: { id: 'm1' } })
    await settle()
    expect(said()).toBe('')
  })

  it('appears on an open page once a machine waits', async () => {
    fetchMachines.mockResolvedValue({ machines: [free] })
    await mount({ workspace: { id: 'w1' }, onlyHeld: true })
    expect(said()).toBe('')
    heard({ type: 'machine.updated', payload: { id: 'm1', online: true } })
    expect(fetchMachines).toHaveBeenCalledTimes(1)
    fetchMachines.mockResolvedValue({ machines: [held] })
    heard({ type: 'machine.updated', payload: { id: 'm1', needsConfirmation: true } })
    await settle()
    expect(said()).toContain('box waits to be confirmed')
  })

  it('keeps the newer answer when an older one comes after it', async () => {
    let older
    fetchMachines.mockReturnValueOnce(new Promise((resolve) => (older = resolve)))
    await mount({ workspace: { id: 'w1' }, onlyHeld: true })
    heard({ type: 'machine.updated', payload: { id: 'm1', needsConfirmation: true } })
    await settle()
    older({ machines: [free] })
    await settle()
    expect(said()).toContain('box waits to be confirmed')
  })

  it('reads again once the server is back', async () => {
    fetchMachines.mockRejectedValueOnce(new Error('restarting'))
    await mount({ workspace: { id: 'w1' }, onlyHeld: true })
    expect(said()).toBe('')
    reconnected()
    await settle()
    expect(said()).not.toBe('')
  })
})
