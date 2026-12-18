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
const PI = { id: 'm1', name: 'pi', enabled: true, online: true }
let machines = [PI]
let modelsAnswer = { agent: '', models: [] }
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
  fetchAcpModels: () => Promise.resolve(modelsAnswer),
  recordTelemetry: (...a) => recordTelemetry(...a),
}))
const recordTelemetry = vi.fn()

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
  localStorage.clear()
  vi.clearAllMocks()
})
afterEach(() => app?.unmount())

describe('Spin up on a task row', () => {
  const PARENT = { id: 'p1', name: 'ops', workingDirectory: '/srv/ops' }

  it('comes before Move, Edit and Delete on unfinished work, and not on a schedule or a finished task', async () => {
    const { row } = await mount(PARENT)
    const titles = [...row('Fix login').querySelectorAll('button[title]')].map((b) => b.title)
    expect(titles.slice(titles.indexOf('Spin up in a fork'))).toEqual(['Spin up in a fork', 'Move Task', 'Edit Task', 'Delete Task'])
    expect(row('Nightly').querySelector('[title="Spin up in a fork"]')).toBe(null)
    expect(row('Done thing').querySelector('[title="Spin up in a fork"]')).toBe(null)
  })

  it('asks which machine with the sidebar\'s machine icon when several are online, and spins up on the one picked', async () => {
    machines = [PI, { id: 'm2', name: 'laptop', enabled: true, online: true }]
    const { row } = await mount(PARENT)
    row('Fix login').querySelector('[title="Spin up in a fork"]').click()
    await settle()
    const field = document.body.querySelector('[data-test=spin-up-machine]')
    expect(document.body.querySelector('#spin-up-machine')).toBe(field)
    expect(document.body.querySelectorAll('[data-test=spin-up] select')).toHaveLength(0)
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

  it('asks Claude Code\'s model and effort on sliders in the popover and sends them', async () => {
    const { row } = await mount(PARENT)
    row('Fix login').querySelector('[title="Spin up in a fork"]').click()
    await settle()
    expect(document.body.querySelector('#spin-up-agent')).toBe(null)
    const model = document.body.querySelector('#spin-up-model')
    model.value = '4'
    model.dispatchEvent(new Event('input'))
    const effort = document.body.querySelector('#spin-up-effort')
    effort.value = '3'
    effort.dispatchEvent(new Event('input'))
    await settle()
    ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', expect.objectContaining({ kind: 'claude-code', model: 'fable', effort: 'high' }))
  })

  it('the ACP gateway form offers an effort and no protocol, and a spin-up sends the effort', async () => {
    const { row } = await mount(PARENT)
    row('Fix login').querySelector('[title="Spin up in a fork"]').click()
    await settle()
    expect(document.body.querySelector('#spin-up-acp-effort')).toBe(null)
    document.body.querySelector('#spin-up-kind-acp-gateway').click()
    await settle()
    expect(document.body.querySelector('#spin-up-acp-version')).toBe(null)
    const effort = document.body.querySelector('#spin-up-acp-effort')
    effort.value = '2'
    effort.dispatchEvent(new Event('input'))
    await settle()
    ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('f1', expect.objectContaining({ kind: 'acp-gateway', effort: 'medium' }))
  })

  it("offers the agent's session modes, its own first, and spins up in the one picked", async () => {
    modelsAnswer = { agent: 'cursor', models: [], currentMode: 'agent', modes: [{ id: 'agent', name: 'Agent' }, { id: 'plan', name: 'Plan', description: 'Plans only' }] }
    try {
      const { row } = await mount(PARENT)
      row('Fix login').querySelector('[title="Spin up in a fork"]').click()
      await settle()
      document.body.querySelector('#spin-up-kind-acp-gateway').click()
      await settle()
      const agent = document.body.querySelector('#spin-up-agent')
      agent.value = 'cursor'
      agent.dispatchEvent(new Event('input'))
      await settle()
      const modes = document.body.querySelector('[data-test=spin-up] [data-test=agent-picker-modes]')
      expect(modes.querySelector('input:checked').value).toBe('agent')
      const plan = modes.querySelector('[data-test=agent-picker-mode-plan] input')
      plan.checked = true
      plan.dispatchEvent(new Event('change', { bubbles: true }))
      await settle()
      expect(modes.querySelector('[data-test=agent-picker-mode-note]').textContent).toBe('Plans only')
      ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
      await settle()
      expect(launchAgent).toHaveBeenCalledWith('f1', expect.objectContaining({ kind: 'acp-gateway', agent: 'cursor', mode: 'plan' }))
    } finally {
      modelsAnswer = { agent: '', models: [] }
    }
  })

  it('lists the ACP registry\'s agents in the popover, and a click is what it launches', async () => {
    await loadAcpRegistry(() =>
      Promise.resolve({ agents: [{ id: 'gemini', name: 'Gemini CLI', description: "Google's agent", runtimes: ['npx'] }] })
    )
    try {
      const { row } = await mount(PARENT)
      row('Fix login').querySelector('[title="Spin up in a fork"]').click()
      await settle()
      document.body.querySelector('#spin-up-kind-acp-gateway').click()
      await settle()
      document.body.querySelector('[data-test=spin-up-acp-agents] li button').click()
      await settle()
      expect(document.body.querySelector('#spin-up-agent').value).toBe('gemini')
      expect(recordTelemetry).toHaveBeenCalledWith('ui_acp_agent_pick', 'p1')
      ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
      await settle()
      expect(launchAgent).toHaveBeenCalledWith('f1', expect.objectContaining({ kind: 'acp-gateway', agent: 'gemini' }))
    } finally {
      resetAcpRegistry()
    }
  })

  // The gateway refuses to install an agent with no checksum unless told to.
  it('asks before spinning up an agent with no checksum', async () => {
    acpAgents = [{ id: 'crow-cli', name: 'crow-cli', runtimes: ['binary'], unverified: true }]
    try {
      const { row } = await mount(PARENT)
      row('Fix login').querySelector('[title="Spin up in a fork"]').click()
      await settle()
      document.body.querySelector('#spin-up-kind-acp-gateway').click()
      await settle()
      document.body.querySelector('[data-test=spin-up-acp-agents] li button').click()
      await settle()
      const consent = document.body.querySelector('#spin-up-allow-unverified')
      expect(consent.checked).toBe(false)
      expect(document.body.querySelector('[data-test=spin-up]').textContent).toContain('Confirm installing this agent without a checksum.')

      consent.click()
      await settle()
      ;[...document.body.querySelectorAll('[data-test=spin-up] button')].find((b) => b.textContent.trim() === 'Spin up').click()
      await settle()
      expect(launchAgent).toHaveBeenCalledWith('f1', expect.objectContaining({ agent: 'crow-cli', allowUnverified: true }))
    } finally {
      acpAgents = []
    }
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
