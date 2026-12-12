// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The machine page's acp-gateway setting: the program a machine runs for this
 * account in place of npx, and its API calls.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

const fetchMachineAcpGateway = vi.fn()
const setMachineAcpGateway = vi.fn()

vi.mock('../src/api', () => ({
  fetchMachineAcpGateway: (...a) => fetchMachineAcpGateway(...a),
  setMachineAcpGateway: (...a) => setMachineAcpGateway(...a),
}))

const { default: MachineAcpGateway } = await import('../src/components/MachineAcpGateway.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 20))
const GW = '/opt/acp-gateway/bin/acp-gateway'

let app
async function mount(props = { machineId: 'm1' }) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(MachineAcpGateway, typeof props === 'function' ? props() : props) })
  app.mount(el)
  await settle()
}

const q = (t) => document.querySelector(`[data-test="${t}"]`)
const button = (label) => [...document.body.querySelectorAll('button')].find((b) => b.textContent.trim() === label)
const input = () => document.getElementById('acp-gateway-program')
async function type(value) {
  input().value = value
  input().dispatchEvent(new Event('input'))
  await settle()
}
async function submit() {
  q('acp-gateway-form').dispatchEvent(new Event('submit'))
  await settle()
}

beforeEach(() => {
  fetchMachineAcpGateway.mockReset().mockResolvedValue({ program: '', default: '' })
  setMachineAcpGateway.mockReset()
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('MachineAcpGateway', () => {
  it('says npx runs when nothing is set', async () => {
    await mount()
    expect(fetchMachineAcpGateway).toHaveBeenCalledWith('m1')
    expect(q('acp-gateway-runs').textContent).toContain('npx -y @agentrq/acp-gateway@latest, the default.')
    expect(input().value).toBe('')
    expect(button('Clear')).toBeUndefined()
    expect(button('Save').disabled).toBe(true)
  })

  it('names the machine\'s own --acp-gateway when the account set none', async () => {
    fetchMachineAcpGateway.mockResolvedValue({ default: '/usr/bin/acp-gateway' })
    await mount()
    expect(q('acp-gateway-runs').textContent).toContain('/usr/bin/acp-gateway, set on this machine with --acp-gateway.')
    expect(input().placeholder).toBe('/usr/bin/acp-gateway')
  })

  it('shows the account\'s own program, and a setting the machine could not read', async () => {
    fetchMachineAcpGateway.mockResolvedValue({ program: GW, default: '', error: 'read gateway/work.json: bad' })
    await mount()
    expect(input().value).toBe(GW)
    expect(q('acp-gateway-runs').textContent.trim()).toBe(`Runs ${GW}`)
    expect(q('acp-gateway-read-error').textContent).toContain('bad')
  })

  it('offers to clear a setting the machine could not use', async () => {
    fetchMachineAcpGateway.mockResolvedValue({ program: '', error: 'gateway/work.json: no such file' })
    setMachineAcpGateway.mockResolvedValue({})
    await mount()
    button('Clear').click()
    await settle()
    expect(setMachineAcpGateway).toHaveBeenCalledWith('m1', '')
    expect(q('acp-gateway-read-error')).toBeNull()
    expect(button('Clear')).toBeUndefined()
  })

  it('saves a trimmed path, and shows what the machine answered', async () => {
    setMachineAcpGateway.mockResolvedValue({ program: GW, default: '' })
    await mount()
    await type(`  ${GW} `)
    expect(button('Save').disabled).toBe(false)
    await submit()
    expect(setMachineAcpGateway).toHaveBeenCalledWith('m1', GW)
    expect(q('acp-gateway-runs').textContent).toContain(GW)
    expect(button('Clear')).toBeDefined()
  })

  it('clears it, back to the default', async () => {
    fetchMachineAcpGateway.mockResolvedValue({ program: GW })
    setMachineAcpGateway.mockResolvedValue({})
    await mount()
    button('Clear').click()
    await settle()
    expect(setMachineAcpGateway).toHaveBeenCalledWith('m1', '')
    expect(input().value).toBe('')
    expect(q('acp-gateway-runs').textContent).toContain('the default.')
  })

  it('shows the machine\'s refusal and keeps what was typed', async () => {
    let fail
    setMachineAcpGateway.mockReturnValue(new Promise((_, reject) => { fail = reject }))
    await mount()
    await type('acp-gateway')
    await submit()
    expect(button('Saving…').disabled).toBe(true)
    fail(new Error('give the program\'s full path'))
    await settle()
    expect(q('acp-gateway-save-error').textContent).toContain('full path')
    expect(input().value).toBe('acp-gateway')
  })

  it('says why a machine cannot be asked, with no form', async () => {
    for (const [unavailable, says] of [['offline', 'not connected'], ['outdated', 'Update agentrqd'], ['something new', 'not connected']]) {
      fetchMachineAcpGateway.mockResolvedValue({ unavailable })
      await mount()
      expect(q('acp-gateway-unavailable').textContent).toContain(says)
      expect(q('acp-gateway-form')).toBeNull()
      app.unmount()
      document.body.innerHTML = ''
    }
  })

  it('shows a load failure, and retries', async () => {
    fetchMachineAcpGateway.mockRejectedValue(new Error('Failed to load the acp-gateway setting'))
    await mount()
    expect(q('acp-gateway-error').textContent).toBe('Failed to load the acp-gateway setting')
    fetchMachineAcpGateway.mockResolvedValue({ program: GW })
    button('Retry').click()
    await settle()
    expect(q('acp-gateway-error')).toBeNull()
    expect(input().value).toBe(GW)
  })

  it('asks again when the machine comes back', async () => {
    const online = ref(false)
    fetchMachineAcpGateway.mockResolvedValue({ unavailable: 'offline' })
    await mount(() => ({ machineId: 'm1', online: online.value }))
    expect(q('acp-gateway-unavailable')).not.toBeNull()
    fetchMachineAcpGateway.mockResolvedValue({ program: GW })
    online.value = true
    await settle()
    expect(input().value).toBe(GW)
    online.value = false
    await settle()
    expect(fetchMachineAcpGateway).toHaveBeenCalledTimes(2)
  })
})
