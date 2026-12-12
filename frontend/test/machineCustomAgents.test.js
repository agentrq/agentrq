// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The machine page's Custom Agents tab: ACP agents the registry does not list,
 * kept by agentrqd with the command that starts each.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'm1' }, hash: '' }),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
}))
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent() {} }),
}))

const fetchMachineCustomAgents = vi.fn()
const saveMachineCustomAgent = vi.fn()
const removeMachineCustomAgent = vi.fn()

vi.mock('../src/api', () => ({
  getMachine: () => Promise.resolve({ machine: { id: 'm1', name: 'pi', enabled: true, online: true, os: 'linux', arch: 'arm64', version: '0.22.17' } }),
  fetchMachineSessions: () => Promise.resolve({ sessions: [] }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  launchAgent: vi.fn(),
  fetchAcpAgents: () => Promise.resolve({ agents: [] }),
  fetchAcpModels: () => Promise.resolve({ agent: '', models: [] }),
  updateMachine: vi.fn(),
  deleteMachine: vi.fn(),
  killSession: vi.fn(),
  restartDaemon: vi.fn(),
  fetchMachineCustomAgents: (...a) => fetchMachineCustomAgents(...a),
  saveMachineCustomAgent: (...a) => saveMachineCustomAgent(...a),
  removeMachineCustomAgent: (...a) => removeMachineCustomAgent(...a),
  fetchMachineAcpGateway: () => Promise.resolve({ program: '', default: '' }),
  setMachineAcpGateway: vi.fn(),
  API_BASE_URL: '/api/v1',
}))

const { default: MachineCustomAgents } = await import('../src/components/MachineCustomAgents.vue')
const { default: MachineDetailView } = await import('../src/views/MachineDetailView.vue')
const { useToasts } = await import('../src/composables/useToasts')

const settle = () => new Promise((resolve) => setTimeout(resolve, 20))
const bub = { id: 'bub', name: 'Bub', command: ['bub-acp-server', '--stdio'] }

let app
async function mount(component = MachineCustomAgents, props = { machineId: 'm1' }) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({ render: () => h(component, props) })
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.mount(el)
  await settle()
  return el
}

// The last one named so: a dialog's confirm comes after the list's own buttons.
const button = (label) => [...document.body.querySelectorAll('button')].findLast((b) => b.textContent.trim() === label)
const byAria = (label) => document.body.querySelector(`[aria-label="${label}"]`)
const text = () => document.body.textContent
async function type(id, value) {
  const input = document.getElementById(id)
  input.value = value
  input.dispatchEvent(new Event('input'))
  await settle()
}
async function submit() {
  document.querySelector('[data-test="custom-agent-form"]').dispatchEvent(new Event('submit'))
  await settle()
}

beforeEach(() => {
  fetchMachineCustomAgents.mockReset().mockResolvedValue({ agents: [bub] })
  saveMachineCustomAgent.mockReset()
  removeMachineCustomAgent.mockReset()
  useToasts().toasts.value = []
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
})

describe('MachineCustomAgents', () => {
  it('lists the machine\'s agents with their commands', async () => {
    await mount()
    expect(fetchMachineCustomAgents).toHaveBeenCalledWith('m1')
    expect(text()).toContain('Bub')
    expect(text()).toContain('bub-acp-server --stdio')
  })

  it('says so when there are none, and shows an id when there is no name', async () => {
    fetchMachineCustomAgents.mockResolvedValue({ agents: [] })
    await mount()
    expect(text()).toContain('No custom agents yet.')
    app.unmount()
    fetchMachineCustomAgents.mockResolvedValue({})
    await mount()
    expect(text()).toContain('No custom agents yet.')
  })

  it('says why a machine cannot be asked, with no form', async () => {
    for (const [unavailable, says] of [['offline', 'not connected'], ['outdated', 'Update agentrqd'], ['something new', 'not connected']]) {
      fetchMachineCustomAgents.mockResolvedValue({ agents: [], unavailable })
      await mount()
      expect(document.querySelector('[data-test="custom-agents-unavailable"]').textContent).toContain(says)
      expect(document.querySelector('[data-test="custom-agent-form"]')).toBeNull()
      app.unmount()
      document.body.innerHTML = ''
    }
  })

  it('shows a load failure', async () => {
    fetchMachineCustomAgents.mockRejectedValue(new Error('Failed to load custom agents'))
    await mount()
    expect(document.querySelector('[data-test="custom-agents-error"]').textContent).toBe('Failed to load custom agents')
    fetchMachineCustomAgents.mockResolvedValue({ agents: [bub] })
    button('Retry').click()
    await settle()
    expect(document.querySelector('[data-test="custom-agents-error"]')).toBeNull()
    expect(text()).toContain('bub-acp-server --stdio')
  })

  it('asks again, quietly, when the machine comes back', async () => {
    const { ref } = await import('vue')
    const online = ref(false)
    fetchMachineCustomAgents.mockResolvedValue({ agents: [], unavailable: 'offline' })
    const el = document.createElement('div')
    document.body.appendChild(el)
    app = createApp({ render: () => h(MachineCustomAgents, { machineId: 'm1', online: online.value }) })
    app.mount(el)
    await settle()
    expect(text()).toContain('not connected')
    fetchMachineCustomAgents.mockResolvedValue({ agents: [bub] })
    online.value = true
    await settle()
    expect(text()).toContain('bub-acp-server --stdio')
    expect(text()).not.toContain('Loading')
    online.value = false
    await settle()
    expect(fetchMachineCustomAgents).toHaveBeenCalledTimes(2)
  })

  it('saves a new agent, splitting the command into words', async () => {
    saveMachineCustomAgent.mockResolvedValue({ agents: [bub, { id: 'x', command: ['/opt/x'] }] })
    await mount()
    expect(button('Save agent').disabled).toBe(true)
    await type('custom-agent-id', 'x')
    await type('custom-agent-name', '  ')
    await type('custom-agent-command', '  /opt/x   --acp  ')
    await submit()
    expect(saveMachineCustomAgent).toHaveBeenCalledWith('m1', 'x', { name: '', command: ['/opt/x', '--acp'] })
    expect(text()).toContain('/opt/x')
    expect(document.getElementById('custom-agent-id').value).toBe('')
  })

  it('keeps a quoted word whole, and quotes it again when editing', async () => {
    const spaced = { id: 'win', command: ['C:\\Program Files\\Agent\\agent.exe', "it's here", '--acp'] }
    saveMachineCustomAgent.mockResolvedValue({ agents: [spaced] })
    await mount()
    await type('custom-agent-id', 'win')
    await type('custom-agent-command', `"C:\\Program Files\\Agent\\agent.exe" "it's here" '' --acp`)
    await submit()
    expect(saveMachineCustomAgent).toHaveBeenCalledWith('m1', 'win', { name: '', command: spaced.command })
    expect(text()).toContain(`"C:\\Program Files\\Agent\\agent.exe" "it's here" --acp`)

    fetchMachineCustomAgents.mockResolvedValue({ agents: [{ id: 'q', command: ['/opt/q', 'say "hi" there'] }] })
    app.unmount()
    await mount()
    byAria('Edit q').click()
    await settle()
    expect(document.getElementById('custom-agent-command').value).toBe(`/opt/q 'say "hi" there'`)
  })

  it('says which of the machine\'s agents were left out, until the next change', async () => {
    fetchMachineCustomAgents.mockResolvedValue({ agents: [bub], error: 'left out 1 agent(s) that cannot run' })
    saveMachineCustomAgent.mockResolvedValue({ agents: [bub] })
    await mount()
    expect(document.querySelector('[data-test="custom-agents-left-out"]').textContent).toContain('left out 1 agent(s)')
    await type('custom-agent-id', 'bub')
    await type('custom-agent-command', '/opt/bub')
    await submit()
    expect(document.querySelector('[data-test="custom-agents-left-out"]')).toBeNull()
  })

  it('clears the left-out notice after a remove', async () => {
    fetchMachineCustomAgents.mockResolvedValue({ agents: [bub], error: 'left out 1 agent(s) that cannot run' })
    removeMachineCustomAgent.mockResolvedValue({ agents: [] })
    await mount()
    byAria('Remove bub').click()
    await settle()
    button('Remove').click()
    await settle()
    expect(document.querySelector('[data-test="custom-agents-left-out"]')).toBeNull()
  })

  it('refuses an id the machine would refuse, before asking it', async () => {
    await mount()
    await type('custom-agent-id', '-x')
    await type('custom-agent-command', 'x')
    expect(text()).toContain('starting with a letter or digit')
    expect(button('Save agent').disabled).toBe(true)
    await submit()
    expect(saveMachineCustomAgent).not.toHaveBeenCalled()
  })

  it('shows the machine\'s reason for refusing', async () => {
    saveMachineCustomAgent.mockRejectedValue(new Error('program not found on this machine: "nope"'))
    await mount()
    await type('custom-agent-id', 'nope')
    await type('custom-agent-command', 'nope')
    await submit()
    expect(document.querySelector('[data-test="custom-agent-save-error"]').textContent).toContain('program not found')
    expect(button('Save agent')).toBeTruthy()
  })

  it('edits an agent in place, keeping its id, and can cancel', async () => {
    saveMachineCustomAgent.mockResolvedValue({ agents: [{ ...bub, command: ['bub-acp-server'] }] })
    await mount()
    byAria('Edit bub').click()
    await settle()
    expect(text()).toContain('Edit bub')
    expect(document.getElementById('custom-agent-id').disabled).toBe(true)
    expect(document.getElementById('custom-agent-command').value).toBe('bub-acp-server --stdio')
    expect(document.activeElement.id).toBe('custom-agent-command')
    button('Cancel').click()
    await settle()
    expect(text()).toContain('Add a custom agent')

    fetchMachineCustomAgents.mockResolvedValue({ agents: [{ id: 'plain', command: ['p'] }] })
    app.unmount()
    await mount()
    byAria('Edit plain').click()
    await settle()
    expect(document.getElementById('custom-agent-name').value).toBe('')
    await type('custom-agent-command', 'p2')
    await submit()
    expect(saveMachineCustomAgent).toHaveBeenCalledWith('m1', 'plain', { name: '', command: ['p2'] })
  })

  it('removes an agent after a confirm, and clears the form if it was being edited', async () => {
    removeMachineCustomAgent.mockResolvedValue({ agents: [] })
    await mount()
    byAria('Edit bub').click()
    await settle()
    byAria('Remove bub').click()
    await settle()
    expect(text()).toContain('Remove bub from this machine?')
    expect(removeMachineCustomAgent).not.toHaveBeenCalled()
    button('Remove').click()
    await settle()
    expect(removeMachineCustomAgent).toHaveBeenCalledWith('m1', 'bub')
    expect(text()).toContain('No custom agents yet.')
    expect(text()).toContain('Add a custom agent')
  })

  it('removes without touching a form editing another agent, and can be dismissed', async () => {
    fetchMachineCustomAgents.mockResolvedValue({ agents: [bub, { id: 'x', command: ['x'] }] })
    removeMachineCustomAgent.mockResolvedValue({ agents: [{ id: 'x', command: ['x'] }] })
    await mount()
    byAria('Edit x').click()
    await settle()
    byAria('Remove bub').click()
    await settle()
    button('Remove').click()
    await settle()
    expect(text()).toContain('Edit x')

    byAria('Remove x').click()
    await settle()
    expect(text()).toContain('Remove x from this machine?')
    button('Cancel').click()
    await settle()
    expect(text()).not.toContain('Remove x from this machine?')
    expect(removeMachineCustomAgent).toHaveBeenCalledTimes(1)
  })

  it('takes a missing list in a remove\'s answer as none', async () => {
    removeMachineCustomAgent.mockResolvedValue({})
    await mount()
    byAria('Remove bub').click()
    await settle()
    button('Remove').click()
    await settle()
    expect(text()).toContain('No custom agents yet.')
  })

  it('takes a missing list in a save\'s answer as none', async () => {
    saveMachineCustomAgent.mockResolvedValue({})
    await mount()
    await type('custom-agent-id', 'x')
    await type('custom-agent-command', 'x')
    await submit()
    expect(text()).toContain('No custom agents yet.')
  })

  it('toasts a failed remove', async () => {
    removeMachineCustomAgent.mockRejectedValue(new Error('that machine is not connected'))
    await mount()
    byAria('Remove bub').click()
    await settle()
    button('Remove').click()
    await settle()
    expect(useToasts().toasts.value.at(-1).message).toBe('that machine is not connected')
  })
})

describe('MachineDetailView: the Custom Agents tab', () => {
  it('opens the machine\'s custom agents', async () => {
    await mount(MachineDetailView, {})
    const tab = [...document.body.querySelectorAll('button, [role="tab"]')].find((b) => b.textContent.trim() === 'Custom Agents')
    tab.click()
    await settle()
    expect(fetchMachineCustomAgents).toHaveBeenCalledWith('m1')
    expect(text()).toContain('bub-acp-server --stdio')
    // The acp-gateway setting sits under the list.
    expect(text()).toContain('ACP gateway')
  })
})
