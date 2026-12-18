// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Spin up on the workspace's task list: the button beside Edit, on the rows
 * that can be handed off, and the row leaving the list once it has been.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push, currentRoute: { value: { query: {} } } }),
  useRoute: () => ({ params: {}, query: {} }),
}))

const rows = {
  'ongoing,blocked': [],
  notstarted: [{ id: 't1', title: 'Fix login', status: 'notstarted', assignee: 'agent', workspaceId: 'p1' }],
  cron: [{ id: 't2', title: 'Nightly', status: 'cron', cronSchedule: '0 0 * * *', assignee: 'agent', workspaceId: 'p1' }],
  'completed,rejected': [{ id: 't3', title: 'Done thing', status: 'completed', assignee: 'agent', workspaceId: 'p1' }],
}
const forkWorkspace = vi.fn(() => Promise.resolve({ workspace: { id: 'f1', name: 'fix-login' } }))
const moveTask = vi.fn(() => Promise.resolve({}))
const launchAgent = vi.fn(() => Promise.resolve({ session: { id: 's1' } }))
let acpAgents = []
const PI = { id: 'm1', name: 'pi', enabled: true, online: true, version: '0.9.3' }
let machines = [PI]
let modelsAnswer = { agent: '', models: [] }
const fetchAcpModels = vi.fn(() => Promise.resolve(modelsAnswer))
vi.mock('../src/api', async (importOriginal) => ({
  ...(await importOriginal()),
  fetchTasks: (_ws, { status }) => Promise.resolve({ tasks: (rows[status] ?? []).map((t) => ({ ...t })) }),
  fetchTaskCounts: () => Promise.resolve({ notstarted: 1 }),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  fetchMachines: () => Promise.resolve({ machines: machines.map((m) => ({ ...m })) }),
  forkWorkspace: (...a) => forkWorkspace(...a),
  moveTask: (...a) => moveTask(...a),
  launchAgent: (...a) => launchAgent(...a),
  fetchAcpAgents: () => Promise.resolve({ agents: acpAgents }),
  fetchAcpModels: (...a) => fetchAcpModels(...a),
  recordTelemetry: (...a) => recordTelemetry(...a),
}))
const recordTelemetry = vi.fn()

// The sign-in dialog's own behaviour is tested with it; here, what it is
// opened with, and what Spin up does with what it says.
let signIn
vi.mock('../src/components/AgentSignInDialog.vue', () => ({
  default: {
    props: ['show', 'agent', 'machine', 'workspaceId', 'allowUnverified', 'startLabel'],
    emits: ['close', 'signed-in', 'start'],
    setup(props, { emit }) {
      signIn = { props, emit }
      return () => h('div', { 'data-test': 'agent-sign-in', 'data-show': String(!!props.show) })
    },
  },
}))

const { default: TaskFeed } = await import('../src/components/TaskFeed.vue')
const { CANCEL_BUTTON, PRIMARY_BUTTON } = await import('../src/utils/formStyles')
const { expectButtonRow } = await import('./buttonRow')
const { useWorkspaceStore } = await import('../src/stores/workspaceStore')
const { loadAcpRegistry, resetAcpRegistry } = await import('../src/composables/useAcpRegistry')

const settle = () => new Promise((r) => setTimeout(r, 30))
let app

async function mount(workspace, props = {}) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  app = createApp({ render: () => h(TaskFeed, { workspaceId: 'p1', ...props }) })
  app.use(pinia)
  useWorkspaceStore(pinia).workspaces = [workspace]
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  const row = (title) => [...el.querySelectorAll('h3')].find((n) => n.textContent.trim() === title)?.closest('.group')
  return { el, row }
}

beforeEach(() => {
  document.body.innerHTML = ''
  machines = [PI]
  acpAgents = []
  modelsAnswer = { agent: '', models: [] }
  signIn = null
  localStorage.clear()
  vi.clearAllMocks()
})
afterEach(() => app?.unmount())

describe('Spin up on a task row', () => {
  const PARENT = { id: 'p1', name: 'ops', workingDirectory: '/srv/ops' }
  const popover = () => document.body.querySelector('[data-test=spin-up]')
  const spinUpButton = () => [...popover().querySelectorAll('button')].find((b) => b.textContent.trim() === 'Spin up')
  const openOn = async (title = 'Fix login', workspace = PARENT) => {
    const mounted = await mount(workspace)
    mounted.row(title).querySelector('[title="Spin up in a fork"]').click()
    await settle()
    return mounted
  }
  const pick = async (selector) => {
    popover().querySelector(selector).click()
    await settle()
  }
  // The body the launch sends: the terminal's size is measured, the rest is the pick.
  const body = (fields) => ({ machineId: 'm1', cols: expect.any(Number), rows: expect.any(Number), ...fields })

  it('comes before Move, Edit and Delete on unfinished work, and not on a schedule or a finished task', async () => {
    const { row } = await mount(PARENT)
    const titles = [...row('Fix login').querySelectorAll('button[title]')].map((b) => b.title)
    expect(titles.slice(titles.indexOf('Spin up in a fork'))).toEqual(['Spin up in a fork', 'Move Task', 'Edit Task', 'Delete Task'])
    expect(row('Nightly').querySelector('[title="Spin up in a fork"]')).toBe(null)
    expect(row('Done thing').querySelector('[title="Spin up in a fork"]')).toBe(null)
  })

  it('asks which machine with the sidebar\'s machine icon when several are online, and spins up on the one picked', async () => {
    machines = [PI, { id: 'm2', name: 'laptop', enabled: true, online: true, version: '0.9.4' }]
    const { row } = await mount(PARENT)
    row('Fix login').querySelector('[title="Spin up in a fork"]').click()
    await settle()
    const field = document.body.querySelector('[data-test=spin-up-machine]')
    expect(document.body.querySelector('#spin-up-machine')).toBe(field)
    // A field that searches, never a native select; the picker's auto-compact window is its own.
    expect(document.body.querySelectorAll('[data-test=spin-up] select:not([data-test=agent-picker-autocompact])')).toHaveLength(0)
    field.focus()
    await settle()
    document.body.querySelector('#spin-up-machine-option-m2').dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
    await settle()
    expect(field.value).toBe('laptop')
    ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', expect.objectContaining({ machineId: 'm2' }))
  })

  it('puts its buttons at the right, Cancel first and Spin up last', async () => {
    const { row } = await mount(PARENT)
    row('Fix login').querySelector('[title="Spin up in a fork"]').click()
    await settle()
    expectButtonRow(document.body.querySelector('[data-test=spin-up-actions]'), { labels: ['Cancel', 'Spin up'], primary: PRIMARY_BUTTON, cancel: CANCEL_BUTTON })
  })

  it('is not offered in a fork', async () => {
    const { row } = await mount({ ...PARENT, forkOfId: 'x' })
    expect(row('Fix login').querySelector('[title="Spin up in a fork"]')).toBe(null)
  })

  it('hands the task off and takes it off the list', async () => {
    const { row } = await mount(PARENT)
    row('Fix login').querySelector('[title="Spin up in a fork"]').click()
    await settle()
    ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
    await settle()
    expect(forkWorkspace).toHaveBeenCalledWith('p1', { name: 'fix-login' })
    expect(moveTask).toHaveBeenCalledWith('p1', 't1', 'f1')
    expect(push).toHaveBeenCalledWith('/sessions/s1')
    expect(row('Fix login')).toBeUndefined()
  })

  it('is in the swipe tray on a phone, and hands the task off from there', async () => {
    const { row } = await mount(PARENT, { narrow: true })
    expect(row('Fix login').querySelector('[title="Spin up in a fork"]')).toBe(null)
    const slider = row('Fix login').parentElement
    for (const [type, x] of [['pointerdown', 380], ['pointermove', 300], ['pointermove', 20], ['pointerup', 20]]) {
      slider.dispatchEvent(new MouseEvent(type, { bubbles: true, clientX: x, clientY: 100 }))
    }
    await settle()
    slider.parentElement.querySelector('[data-test=swipe-spinUp]').click()
    await settle()
    ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
    await settle()
    expect(moveTask).toHaveBeenCalledWith('p1', 't1', 'f1')
  })

  it('keeps the hover buttons on a desktop, where the list is a column narrower than a phone', async () => {
    const Observer = globalThis.ResizeObserver
    globalThis.ResizeObserver = class { constructor(cb) { this.cb = cb } observe() { this.cb([{ contentRect: { width: 384 } }]) } disconnect() {} }
    try {
      const { el, row } = await mount(PARENT)
      expect(row('Fix login').querySelector('[title="Spin up in a fork"]')).not.toBe(null)
      expect(row('Fix login').querySelector('[title="Edit Task"]')).not.toBe(null)
      expect(el.querySelector('[data-test=swipe-tray]')).toBe(null)
    } finally {
      globalThis.ResizeObserver = Observer
    }
  })

  it('picks with the launch forms\' picker: the agents on a rail, Claude Code\'s models, effort and auto-compact window', async () => {
    await openOn()
    const panel = popover().querySelector('[data-test=agent-picker]')
    expect(panel).toBeTruthy()
    // The old switch and sliders are gone.
    expect(popover().querySelector('#spin-up-kind-acp-gateway')).toBe(null)
    expect(popover().querySelector('input[type=range]')).toBe(null)
    expect(popover().querySelector('[data-agent=claude-code]').getAttribute('aria-checked')).toBe('true')
    expect([...panel.querySelectorAll('[data-model]')].map((b) => b.dataset.model)).toEqual(['default', 'haiku', 'sonnet', 'opus', 'fable'])
    expect([...panel.querySelectorAll('[data-effort]')].map((b) => b.dataset.effort)).toEqual(['default', 'low', 'medium', 'high', 'xhigh', 'max'])
    await pick('[data-model=fable]')
    await pick('[data-effort=high]')
    const window = popover().querySelector('[data-test=agent-picker-autocompact]')
    window.value = '600k'
    window.dispatchEvent(new Event('change'))
    await settle()
    spinUpButton().click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', body({ kind: 'claude-code', model: 'fable', effort: 'high', autocompact: '600k' }))
  })

  it('sends Claude Code with nothing picked as its defaults, with no model, effort or window', async () => {
    await openOn()
    spinUpButton().click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', body({ kind: 'claude-code' }))
  })

  it('picks an ACP agent on the rail, with the models the machine lists for it, and sends it through the gateway', async () => {
    acpAgents = [{ id: 'codex-acp', name: 'Codex' }]
    modelsAnswer = { agent: 'codex-acp', models: [{ id: 'gpt-5.5', name: 'GPT-5.5' }] }
    await openOn()
    await pick('[data-agent=codex-acp]')
    expect(popover().querySelector('[data-agent=codex-acp]').getAttribute('aria-checked')).toBe('true')
    expect(fetchAcpModels).toHaveBeenLastCalledWith('p1', 'm1', 'codex-acp')
    expect(recordTelemetry).toHaveBeenCalledWith('ui_acp_agent_pick', 'p1')
    // An auto-compact window is Claude Code's alone.
    expect(popover().querySelector('[data-test=agent-picker-autocompact]')).toBe(null)
    await pick('[data-model="gpt-5.5"]')
    await pick('[data-effort=medium]')
    spinUpButton().click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', body({ kind: 'acp-gateway', agent: 'codex-acp', model: 'gpt-5.5', effort: 'medium' }))
  })

  it('opens on the agent, model and effort the parent last ran', async () => {
    acpAgents = [{ id: 'codex-acp', name: 'Codex' }]
    localStorage.setItem('agentrq:lastLaunch', JSON.stringify({
      p1: { machineId: 'm1', kind: 'acp-gateway', params: { 'acp-gateway': { agent: 'codex-acp', model: 'gpt-5.5', effort: 'high' } } },
    }))
    await openOn()
    expect(popover().querySelector('[data-agent=codex-acp]').getAttribute('aria-checked')).toBe('true')
    expect(popover().querySelector('[data-model="gpt-5.5"]').getAttribute('aria-checked')).toBe('true')
    expect(popover().querySelector('[data-effort=high]').getAttribute('aria-checked')).toBe('true')
    spinUpButton().click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', body({ kind: 'acp-gateway', agent: 'codex-acp', model: 'gpt-5.5', effort: 'high' }))
  })

  it("offers the agent's session modes under the picker, its own first, and spins up in the one picked", async () => {
    acpAgents = [{ id: 'codex-acp', name: 'Codex' }]
    modelsAnswer = { agent: 'codex-acp', models: [], currentMode: 'agent', modes: [{ id: 'agent', name: 'Agent' }, { id: 'plan', name: 'Plan', description: 'Plans only' }] }
    await openOn()
    expect(popover().querySelector('[data-test=agent-picker-modes]')).toBe(null)
    await pick('[data-agent=codex-acp]')
    const modes = popover().querySelector('[data-test=agent-picker-modes]')
    expect(modes.parentElement.querySelector('[data-test=agent-picker]')).toBeTruthy()
    expect(modes.querySelector('input:checked').value).toBe('agent')
    const plan = modes.querySelector('[data-test=agent-picker-mode-plan] input')
    plan.checked = true
    plan.dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
    expect(modes.querySelector('[data-test=agent-picker-mode-note]').textContent).toBe('Plans only')
    spinUpButton().click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', body({ kind: 'acp-gateway', agent: 'codex-acp', mode: 'plan' }))
  })

  it("adds an agent from the ACP registry with the picker's +, and a click is what it launches", async () => {
    await loadAcpRegistry(() =>
      Promise.resolve({ agents: [{ id: 'gemini', name: 'Gemini CLI', description: "Google's agent", runtimes: ['npx'] }] })
    )
    try {
      await openOn()
      expect(popover().querySelector('[data-agent=gemini]')).toBe(null)
      await pick('[data-agent=add]')
      await pick('[data-add=gemini]')
      expect(popover().querySelector('[data-agent=gemini]').getAttribute('aria-checked')).toBe('true')
      expect(recordTelemetry).toHaveBeenCalledWith('ui_acp_agent_pick', 'p1')
      spinUpButton().click()
      await settle()
      expect(launchAgent).toHaveBeenCalledWith('f1', body({ kind: 'acp-gateway', agent: 'gemini' }))
    } finally {
      resetAcpRegistry()
    }
  })

  // The gateway refuses to install an agent with no checksum unless told to.
  it('asks before spinning up an agent with no checksum', async () => {
    acpAgents = [{ id: 'crow-cli', name: 'crow-cli', runtimes: ['binary'], unverified: true }]
    await openOn()
    await pick('[data-agent=add]')
    await pick('[data-add=crow-cli]')
    const consent = document.body.querySelector('#spin-up-allow-unverified')
    expect(consent.checked).toBe(false)
    expect(popover().textContent).toContain('Confirm installing this agent without a checksum.')
    expect(spinUpButton().disabled).toBe(true)

    consent.click()
    await settle()
    spinUpButton().click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', body({ kind: 'acp-gateway', agent: 'crow-cli', allowUnverified: true }))
  })

  it('signs in an agent the machine says is signed out, in place of Spin up, and spins up when the sign-in ends on it', async () => {
    acpAgents = [{ id: 'codex-acp', name: 'Codex' }]
    modelsAnswer = { agent: 'codex-acp', models: [], signInRequired: true }
    await openOn()
    expect(signIn.props.show).toBe(false)
    await pick('[data-agent=codex-acp]')
    expect(popover().querySelector('[data-test=agent-picker-state]').dataset.state).toBe('signInRequired')
    expect(popover().textContent).toContain('Not signed in on pi')
    expectButtonRow(popover().querySelector('[data-test=spin-up-actions]'), { labels: ['Cancel', 'Sign in'], primary: PRIMARY_BUTTON, cancel: CANCEL_BUTTON })

    await pick('[data-test=spin-up-sign-in]')
    expect(signIn.props).toMatchObject({ show: true, agent: { id: 'codex-acp', name: 'Codex' }, machine: PI, workspaceId: 'p1', allowUnverified: false, startLabel: 'Spin up' })
    // The dialog is drawn over the page: the popover and its backdrop step aside.
    expect(popover().style.display).toBe('none')
    expect(document.body.querySelector('[data-test=spin-up-backdrop]')).toBe(null)

    // Signed in, the machine is asked again, and now lists its models.
    modelsAnswer = { agent: 'codex-acp', models: [{ id: 'gpt-5.5', name: 'GPT-5.5' }] }
    const asked = fetchAcpModels.mock.calls.length
    signIn.emit('signed-in')
    await settle()
    expect(fetchAcpModels.mock.calls.length).toBe(asked + 1)

    signIn.emit('start')
    signIn.emit('close')
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', body({ kind: 'acp-gateway', agent: 'codex-acp' }))
    expect(push).toHaveBeenCalledWith('/sessions/s1')
  })

  it('comes back as it was when the sign-in is closed', async () => {
    acpAgents = [{ id: 'codex-acp', name: 'Codex' }]
    modelsAnswer = { agent: 'codex-acp', models: [], signInRequired: true }
    await openOn()
    await pick('[data-agent=codex-acp]')
    await pick('[data-test=spin-up-sign-in]')
    signIn.emit('close')
    await settle()
    expect(signIn.props.show).toBe(false)
    expect(popover().style.display).toBe('')
    expect(document.body.querySelector('[data-test=spin-up-backdrop]')).toBeTruthy()
    expect(launchAgent).not.toHaveBeenCalled()
  })

  it('says, before forking, that a machine whose agentrqd is too old cannot run the fork, and leads to it', async () => {
    machines = [{ ...PI, version: '0.9.2' }]
    await openOn()
    expect(popover().textContent).toContain('pi runs agentrqd 0.9.2, and a fork needs 0.9.3 or newer.')
    expect(spinUpButton().disabled).toBe(true)
    spinUpButton().click()
    await settle()
    expect(forkWorkspace).not.toHaveBeenCalled()
    // Following the way to fix it closes the popover.
    ;[...popover().querySelectorAll('a')].find((a) => a.textContent.trim() === 'Update it').click()
    await settle()
    expect(popover()).toBe(null)
  })

  it('closes on Cancel', async () => {
    await openOn()
    ;[...popover().querySelectorAll('button')].find((b) => b.textContent.trim() === 'Cancel').click()
    await settle()
    expect(popover()).toBe(null)
    expect(forkWorkspace).not.toHaveBeenCalled()
  })

  it('names the step a spin up is on while it runs', async () => {
    const steps = []
    const held = (answer) => () => {
      steps.push(popover().querySelector('[data-test=spin-up-run]').textContent.trim())
      return answer
    }
    forkWorkspace.mockImplementationOnce(() => Promise.resolve().then(held({ workspace: { id: 'f1', name: 'fix-login' } })))
    moveTask.mockImplementationOnce(() => Promise.resolve().then(held({})))
    launchAgent.mockImplementationOnce(() => Promise.resolve().then(held({ session: { id: 's1' } })))
    await openOn()
    spinUpButton().click()
    await settle()
    expect(steps).toEqual(['Forking…', 'Moving…', 'Starting…'])
  })

  it('does nothing when a sign-in ends on Spin up while something still stands in the way', async () => {
    acpAgents = [{ id: 'crow-cli', name: 'crow-cli', unverified: true }]
    modelsAnswer = { agent: 'crow-cli', models: [], signInRequired: true }
    await openOn()
    await pick('[data-agent=add]')
    await pick('[data-add=crow-cli]')
    await pick('[data-test=spin-up-sign-in]')
    signIn.emit('start')
    signIn.emit('close')
    await settle()
    expect(forkWorkspace).not.toHaveBeenCalled()
    expect(popover().textContent).toContain('Confirm installing this agent without a checksum.')
  })

  it('stays on the page when the launch names no session to watch', async () => {
    launchAgent.mockImplementationOnce(() => Promise.resolve({ session: {} }))
    await openOn()
    spinUpButton().click()
    await settle()
    expect(launchAgent).toHaveBeenCalled()
    expect(push).not.toHaveBeenCalled()
  })

  it('closes on a click or a right click outside it', async () => {
    for (const type of ['click', 'contextmenu']) {
      await openOn()
      document.body.querySelector('[data-test=spin-up-backdrop]').dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true }))
      await settle()
      expect(popover()).toBe(null)
      app.unmount()
    }
  })

  it('offers the fork a failed spin up left behind, and closes on the way to it', async () => {
    moveTask.mockImplementationOnce(() => Promise.reject(new Error('task not found')))
    await openOn()
    spinUpButton().click()
    await settle()
    expect(popover().querySelector('[data-test=spin-up-error]').textContent).toContain('could not move the task into the fork')
    const open = [...popover().querySelectorAll('a')].find((a) => a.textContent.trim() === 'Open fix-login')
    open.click()
    await settle()
    expect(popover()).toBe(null)
  })

  it('opens in the middle of a wide screen, and beside the button on a phone', async () => {
    const wide = window.innerWidth
    try {
      const { row } = await mount(PARENT)
      row('Fix login').querySelector('[title="Spin up in a fork"]').click()
      await settle()
      const dialog = document.body.querySelector('[data-test=spin-up]')
      expect(dialog.style.top).toBe('50%')
      expect(dialog.style.transform).toBe('translate(-50%, -50%)')
      // Wide enough for the picker's rail, models and effort.
      expect(dialog.style.width).toBe('440px')
      expect(document.body.querySelector('[data-test=spin-up-backdrop]').className).toContain('bg-black/20')
      app.unmount()

      window.innerWidth = 390
      const phone = await mount(PARENT)
      phone.row('Fix login').querySelector('[title="Spin up in a fork"]').click()
      await settle()
      const beside = [...document.body.querySelectorAll('[data-test=spin-up]')].at(-1)
      expect(beside.style.transform).toBe('')
      expect(beside.style.top).not.toBe('50%')
    } finally {
      window.innerWidth = wide
    }
  })

  it('fits a phone screen and scrolls inside, on the side of the button with more room', async () => {
    const [wide, tall] = [window.innerWidth, window.innerHeight]
    const open = async (top) => {
      const phone = await mount(PARENT)
      const button = phone.row('Fix login').querySelector('[title="Spin up in a fork"]')
      button.getBoundingClientRect = () => ({ top, bottom: top + 32, left: 300, right: 332 })
      button.click()
      await settle()
      const dialog = [...document.body.querySelectorAll('[data-test=spin-up]')].at(-1)
      app.unmount()
      return dialog
    }
    try {
      window.innerWidth = 390
      window.innerHeight = 844

      const below = await open(100)
      // As wide as the screen allows, inside an 8px margin.
      expect(below.style.left).toBe('8px')
      expect(below.style.width).toBe('374px')
      expect(below.style.top).toBe('140px')
      expect(below.style.maxHeight).toBe('696px')
      expect(below.className).toContain('overflow-y-auto')

      const above = await open(700)
      expect(above.style.top).toBe('')
      expect(above.style.bottom).toBe('152px')
      expect(above.style.maxHeight).toBe('684px')
    } finally {
      window.innerWidth = wide
      window.innerHeight = tall
    }
  })

  it('keeps the row when the move is what failed', async () => {
    moveTask.mockImplementationOnce(() => Promise.reject(new Error('task not found')))
    const { row } = await mount(PARENT)
    row('Fix login').querySelector('[title="Spin up in a fork"]').click()
    await settle()
    ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
    await settle()
    expect(row('Fix login')).toBeTruthy()
    document.body.querySelector('[data-test=spin-up]').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await settle()
    expect(document.body.querySelector('[data-test=spin-up]')).toBe(null)
  })
})
