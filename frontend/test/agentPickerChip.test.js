// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The running agent's model and effort, as one chip in a task's reply box and
 * the New Task form. It asks the agent as AgentModelPicker and
 * AgentEffortPicker do, and shows "…" until the agent's own report says so;
 * its popover stays inside the box it is typed in; on a phone it is the
 * agent's icon alone, centred.
 */

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createPinia } from 'pinia'

const api = vi.hoisted(() => ({ setAgentModel: vi.fn(), setAgentEffort: vi.fn(), setAgentMode: vi.fn(), fetchWorkspaceSession: vi.fn(), fetchAcpModels: vi.fn() }))
vi.mock('../src/api', () => api)

const { default: AgentPickerChip } = await import('../src/components/AgentPickerChip.vue')
const { default: ComposerBox } = await import('../src/components/ComposerBox.vue')
const { useToasts } = await import('../src/composables/useToasts')
const { loadAcpRegistry, resetAcpRegistry } = await import('../src/composables/useAcpRegistry')
const { useTooltipStore } = await import('../src/stores/tooltipStore')

const MODELS = { configId: 'model', currentModel: 'gpt-5', canSet: true, models: [{ id: 'gpt-5', name: 'GPT-5' }, { id: 'gpt-5-mini', name: 'GPT-5 mini' }, null] }
const EFFORT = { canSet: true, currentEffort: 'medium', efforts: [{ id: 'low', name: 'Low' }, { id: 'medium', name: 'Medium' }, { id: 'high', name: 'High', description: 'Thinks longer' }] }
const WORKSPACE = { id: 'ws1', agentConnected: true, agentClient: { name: 'codex-acp', title: 'Codex' }, agentModels: MODELS, agentEffort: EFFORT }

const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
const apps = []

/** The chip, in the reply box as the task page has it, or on its own. */
function mount({ workspace = WORKSPACE, variant = 'composer', inReplyBox = false, pinia = null, choice = null, taskAgent = '', staged = null } = {}) {
  const ws = ref(workspace)
  const host = document.createElement('div')
  document.body.append(host)
  const chip = () => h(AgentPickerChip, {
    workspace: ws.value, variant, taskAgent,
    ...(choice && { choice: choice.value, 'onUpdate:choice': (v) => { choice.value = v } }),
    ...(staged && { handoff: true, staged: staged.value, 'onUpdate:staged': (v) => { staged.value = v } }),
  })
  const app = createApp({ render: () => (inReplyBox ? h(ComposerBox, null, { tools: chip }) : chip()) })
  if (pinia) app.use(pinia)
  app.component('router-link', { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) })
  app.mount(host)
  apps.push(app)
  const q = (s) => document.body.querySelector(s)
  return { host, ws, q, chip: () => host.querySelector('[data-test="agent-picker-chip"]') }
}

const press = async (node, type = 'click') => {
  node.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true }))
  await settle()
}
/** A pointer entering or leaving, a mouse's unless said: jsdom has no PointerEvent. */
const point = async (node, type, pointerType = 'mouse') => {
  node.dispatchEvent(Object.assign(new MouseEvent(type, { bubbles: false }), { pointerType }))
  await settle()
}
const key = async (k) => {
  document.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }))
  await settle()
}
const label = (chip) => chip.querySelector('[data-test="agent-picker-chip-label"]').textContent.trim()

beforeEach(() => {
  api.setAgentModel.mockReset().mockResolvedValue({})
  api.setAgentEffort.mockReset().mockResolvedValue({})
  api.setAgentMode.mockReset().mockResolvedValue({})
  // No Claude Code in a terminal unless a test says so.
  api.fetchWorkspaceSession.mockReset().mockResolvedValue(null)
  api.fetchAcpModels.mockReset().mockResolvedValue(null)
})

afterEach(() => {
  while (apps.length) apps.pop().unmount()
  document.body.innerHTML = ''
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('the agent picker chip', () => {
  it('shows nothing unless the running agent offers a choice it will act on', () => {
    for (const workspace of [null, { ...WORKSPACE, agentConnected: false }, { id: 'ws1', agentConnected: true, agentClient: { name: 'claude-code' } }]) {
      expect(mount({ workspace }).chip()).toBeNull()
    }
  })

  it('names the running agent, its model and its effort', () => {
    const { chip } = mount()
    expect(label(chip())).toBe('GPT-5 · Medium')
    expect(chip().getAttribute('aria-label')).toBe('Agent: Codex · GPT-5 · Medium')
    expect(chip().querySelector('[data-test="agent-logo"]')).toBeTruthy()
  })

  it('says only what the agent offers, and what is not yet chosen', () => {
    expect(label(mount({ workspace: { ...WORKSPACE, agentEffort: null } }).chip())).toBe('GPT-5')
    expect(label(mount({ workspace: { ...WORKSPACE, agentModels: null } }).chip())).toBe('Medium')
    const unset = { ...WORKSPACE, agentModels: { ...MODELS, currentModel: '' }, agentEffort: { ...EFFORT, currentEffort: '' } }
    expect(label(mount({ workspace: unset }).chip())).toBe('Model · Effort')
    // An agent that names itself without a title, or not at all.
    expect(mount({ workspace: { ...WORKSPACE, agentClient: { name: 'goose' } } }).chip().getAttribute('aria-label')).toBe('Agent: goose · GPT-5 · Medium')
    expect(mount({ workspace: { ...WORKSPACE, agentClient: undefined } }).chip().getAttribute('aria-label')).toBe('Agent: Agent · GPT-5 · Medium')
  })

  it('opens on that agent alone, and asks for what changed as it closes', async () => {
    const { chip, q } = mount()
    await press(chip())
    expect(chip().getAttribute('aria-expanded')).toBe('true')
    // No other agent is offered while one runs: no rail, the agent in the header.
    expect(document.body.querySelector('[data-agent]')).toBeNull()
    expect(q('[aria-label=Model]').previousElementSibling.textContent).toContain('Codex')
    expect(q('[data-effort=high]').getAttribute('title')).toBe('Thinks longer')

    // Neither pick closes it or asks for anything, in either order: it waits
    // for the person to close it.
    await press(q('[data-effort=high]'))
    await press(q('[data-model=gpt-5-mini]'))
    expect(q('[role=dialog]')).toBeTruthy()
    expect(api.setAgentModel).not.toHaveBeenCalled()
    expect(api.setAgentEffort).not.toHaveBeenCalled()
    // Closed with the chip, both changes are asked for.
    await press(chip())
    expect(q('[role=dialog]')).toBeNull()
    expect(api.setAgentModel).toHaveBeenCalledWith('ws1', 'gpt-5-mini', undefined)
    expect(api.setAgentEffort).toHaveBeenCalledWith('ws1', 'high', undefined)
    expect(chip().querySelector('[aria-label="waiting for the agent"]').textContent).toBe('…')
    expect(label(chip())).toBe('GPT-5 mini · High')
  })

  // Drawn first where it has no place yet, it would be seen travelling from the
  // screen's corner: it shows once placed, and does not slide in.
  it('appears where it opens, without travelling there', async () => {
    const { chip, q } = mount()
    chip().dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }))
    await nextTick()
    expect(q('[role=dialog]').className).toContain('invisible')
    await settle()
    const dialog = q('[role=dialog]')
    expect(dialog.className).not.toContain('invisible')
    expect(dialog.className).not.toMatch(/animate-in|slide-in|fade-in/)
  })

  it('is as tall as its longer column, and stops at the launch picker\'s height', async () => {
    const short = mount()
    await press(short.chip())
    // Two models, three efforts: three rows under a 40px header.
    expect(short.q('[data-test=agent-picker]').style.height).toBe(`${52 + 29 * 3}px`)
    await key('Escape')
    const many = Array.from({ length: 12 }, (_, i) => ({ id: `m${i}`, name: `M${i}`, group: i < 6 ? 'A' : 'B' }))
    const long = mount({ workspace: { ...WORKSPACE, agentModels: { ...MODELS, models: many } } })
    await press(long.chip())
    expect(document.body.querySelectorAll('[data-test=agent-picker]')[0].style.height).toBe('296px')
  })

  it('in the form is as tall as its rail, a tile and + at 40px each', async () => {
    await loadAcpRegistry(async () => ({ agents: ['claude-acp', 'antigravity-acp', 'kilo', 'opencode'].map((id) => ({ id, name: id })) }))
    try {
      const form = mount({ variant: 'form', choice: ref(null) })
      await press(form.chip())
      // Codex, Claude Code and the registry's first four: taller than Codex's three rows.
      expect(form.q('[data-test=agent-picker]').style.height).toBe(`${44 + 40 * 6}px`)
    } finally {
      resetAcpRegistry()
    }
  })

  it('opens on only what the agent offers: its models, or its efforts', async () => {
    const modelsOnly = mount({ workspace: { ...WORKSPACE, agentEffort: null } })
    await press(modelsOnly.chip())
    expect(modelsOnly.q('[aria-label=Model]')).toBeTruthy()
    expect(modelsOnly.q('[aria-label=Effort]')).toBeNull()
    await key('Escape')
    const effortsOnly = mount({ workspace: { ...WORKSPACE, agentModels: null } })
    await press(effortsOnly.chip())
    expect(effortsOnly.q('[aria-label=Model]')).toBeNull()
    expect(effortsOnly.q('[aria-label=Effort]')).toBeTruthy()
  })

  it('shows the task\'s own agent, and asks that agent alone to switch', async () => {
    const gemini = {
      agent: 'gemini', name: 'gemini-cli', title: 'Gemini',
      models: { configId: 'model', currentModel: 'pro', canSet: true, models: [{ id: 'pro', name: 'Pro' }, { id: 'flash', name: 'Flash' }] },
      effort: { canSet: true, currentEffort: 'low', efforts: [{ id: 'low', name: 'Low' }, { id: 'high', name: 'High' }] },
    }
    const workspace = { ...WORKSPACE, agents: [{ agent: 'codex-acp', name: 'codex-acp', models: MODELS, effort: EFFORT }, gemini] }
    // Named by the id it was started as, or by the name it gave.
    for (const taskAgent of ['gemini', 'gemini-cli']) {
      const { chip, q } = mount({ workspace, taskAgent })
      expect(label(chip())).toBe('Pro · Low')
      expect(chip().getAttribute('aria-label')).toBe('Agent: Gemini · Pro · Low')
      await press(chip())
      await press(q('[data-model=flash]'))
      await press(q('[data-effort=high]'))
      await press(document.body, 'mousedown')
      expect(api.setAgentModel).toHaveBeenLastCalledWith('ws1', 'flash', 'gemini')
      expect(api.setAgentEffort).toHaveBeenLastCalledWith('ws1', 'high', 'gemini')
    }
  })

  it('shows the workspace\'s agent while the task\'s is not attached, and none of another\'s', () => {
    expect(label(mount({ taskAgent: 'gemini' }).chip())).toBe('GPT-5 · Medium')
    // The task's agent is attached but offers nothing: no other agent's choice stands in.
    const quiet = { ...WORKSPACE, agents: [{ agent: 'gemini', name: 'gemini-cli' }] }
    expect(mount({ workspace: quiet, taskAgent: 'gemini' }).chip()).toBeNull()
  })

  it('stops waiting when the agent reports the change', async () => {
    const { chip, q, ws } = mount()
    await press(chip())
    await press(q('[data-effort=high]'))
    await press(document.body, 'mousedown')
    expect(chip().querySelector('[aria-label="waiting for the agent"]')).toBeTruthy()
    ws.value = { ...WORKSPACE, agentEffort: { ...EFFORT, currentEffort: 'high' } }
    await settle()
    expect(chip().querySelector('[aria-label="waiting for the agent"]')).toBeNull()
    expect(label(chip())).toBe('GPT-5 · High')
  })

  it('asks for nothing when nothing changed, or when Escape closes it', async () => {
    const { chip, q } = mount()
    await press(chip())
    await press(chip(), 'mousedown')
    await press(chip())
    expect(q('[role=dialog]')).toBeNull()
    await press(chip())
    await press(q('[data-model=gpt-5-mini]'))
    await key('Escape')
    expect(q('[role=dialog]')).toBeNull()
    expect(document.activeElement).toBe(chip())
    expect(api.setAgentModel).not.toHaveBeenCalled()
    expect(api.setAgentEffort).not.toHaveBeenCalled()
    // Escape with nothing open, and another key while open, do nothing.
    await key('Escape')
    await press(chip())
    await key('Enter')
    expect(q('[role=dialog]')).toBeTruthy()
  })

  it('closes on a click outside, never on one inside', async () => {
    const { chip, q } = mount()
    await press(document.body, 'mousedown')
    await press(chip())
    await press(q('[data-model=gpt-5-mini]'))
    await press(q('[role=dialog]'), 'mousedown')
    expect(q('[role=dialog]')).toBeTruthy()
    await press(document.body, 'mousedown')
    expect(q('[role=dialog]')).toBeNull()
    expect(api.setAgentModel).toHaveBeenCalledWith('ws1', 'gpt-5-mini', undefined)
  })

  it('says a refusal and a silence, having gone back to what is true', async () => {
    // The chip's clock and the time it reads, moved by hand; the rest runs.
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] })
    const { toasts } = useToasts()
    api.setAgentModel.mockRejectedValueOnce(new Error('The agent is busy'))
    const { chip, q } = mount()
    await press(chip())
    await press(q('[data-model=gpt-5-mini]'))
    await press(document.body, 'mousedown')
    expect(toasts.value.at(-1)).toMatchObject({ type: 'error', message: 'The agent is busy' })
    expect(label(chip())).toBe('GPT-5 · Medium')

    await press(chip())
    await press(q('[data-effort=low]'))
    await press(document.body, 'mousedown')
    expect(chip().querySelector('[aria-label="waiting for the agent"]')).toBeTruthy()
    vi.advanceTimersByTime(31_000)
    await settle()
    expect(toasts.value.at(-1)).toMatchObject({ type: 'error', message: 'The agent did not confirm the change' })
    expect(chip().querySelector('[aria-label="waiting for the agent"]')).toBeNull()
  })

  it('cannot be pressed again while a change is being sent', async () => {
    let release
    api.setAgentModel.mockImplementationOnce(() => new Promise((resolve) => (release = resolve)))
    const { chip, q } = mount()
    await press(chip())
    await press(q('[data-model=gpt-5-mini]'))
    await press(document.body, 'mousedown')
    expect(chip().disabled).toBe(true)
    release({})
    await settle()
    expect(chip().disabled).toBe(false)
  })

  it('names itself on hover, but not over its own open picker', async () => {
    const pinia = createPinia()
    const { chip } = mount({ pinia })
    const tooltip = useTooltipStore(pinia)
    await point(chip(), 'pointerenter')
    expect(tooltip.text).toBe('Codex · GPT-5 · Medium')
    await point(chip(), 'pointerleave')
    expect(tooltip.visible).toBe(false)
    await point(chip(), 'pointerenter')
    await press(chip())
    expect(tooltip.visible).toBe(false)
    tooltip.text = ''
    await point(chip(), 'pointerenter')
    expect(tooltip.text).toBe('')
    await point(chip(), 'pointerleave')
    await nextTick()
  })

  // iOS takes a tap that shows something on hover for the hover alone, and
  // the picker would not open until a second tap.
  it('shows no tip for a finger, so the first tap opens it', async () => {
    const pinia = createPinia()
    const { chip, q } = mount({ pinia })
    const tooltip = useTooltipStore(pinia)
    await point(chip(), 'pointerenter', 'touch')
    expect(tooltip.visible).toBe(false)
    await press(chip())
    expect(q('[role="dialog"]')).not.toBeNull()
  })
})

const rect = ({ left = 0, right = 0, top = 0, bottom = 0 }) => ({ left, right, top, bottom, x: left, y: top, width: right - left, height: bottom - top })

/** Lays the page out as a browser would: the popover 420px wide unless held narrower, 298px tall. */
function layout({ screen, box = null, chip }) {
  vi.stubGlobal('innerWidth', screen.width)
  vi.stubGlobal('innerHeight', screen.height)
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function () {
    if (box && this.matches('[data-input-box]')) return rect(box)
    if (this.matches('[data-test="agent-picker-chip"]')) return rect(chip)
    if (this.matches('[role="dialog"]')) return rect({ right: Math.min(420, parseFloat(this.style.maxWidth) || 420), bottom: 298 })
    return rect({})
  })
}

async function opened(host) {
  await press(host.querySelector('[data-test="agent-picker-chip"]'))
  const menu = document.body.querySelector('[role="dialog"]')
  return { left: menu.style.left, top: menu.style.top, maxWidth: menu.style.maxWidth }
}

describe('the agent picker popover', () => {
  it('on a phone is as wide as the reply box, and lines up with its edges', async () => {
    layout({ screen: { width: 390, height: 844 }, box: { left: 12, right: 378, top: 728, bottom: 812 }, chip: { left: 134, right: 158, top: 779, bottom: 803 } })
    expect(await opened(mount({ inReplyBox: true }).host)).toEqual({ left: '12px', top: '473px', maxWidth: '366px' })
  })

  it('on a wide screen opens from the chip, its left edge on the chip’s', async () => {
    layout({ screen: { width: 1400, height: 900 }, box: { left: 481, right: 1351, top: 783, bottom: 867 }, chip: { left: 603, right: 708, top: 834, bottom: 858 } })
    expect(await opened(mount({ inReplyBox: true }).host)).toEqual({ left: '603px', top: '528px', maxWidth: '870px' })
  })

  it('moves left rather than reach past the box’s right edge', async () => {
    layout({ screen: { width: 1400, height: 900 }, box: { left: 481, right: 1351, top: 783, bottom: 867 }, chip: { left: 1200, right: 1305, top: 834, bottom: 858 } })
    expect((await opened(mount({ inReplyBox: true }).host)).left).toBe(`${1351 - 420}px`)
  })

  it('opens below when there is no room above, and keeps 8px from the screen’s edges with no box around it', async () => {
    layout({ screen: { width: 390, height: 844 }, chip: { left: 134, right: 239, top: 100, bottom: 124 } })
    expect(await opened(mount().host)).toEqual({ left: '8px', top: '132px', maxWidth: '374px' })
  })

  it('follows the window as it is resized while open, and ignores it while closed', async () => {
    layout({ screen: { width: 1400, height: 900 }, chip: { left: 603, right: 708, top: 834, bottom: 858 } })
    const { host } = mount()
    window.dispatchEvent(new Event('resize'))
    await opened(host)
    vi.stubGlobal('innerWidth', 1000)
    window.dispatchEvent(new Event('resize'))
    await settle()
    expect(document.body.querySelector('[role="dialog"]').style.maxWidth).toBe('984px')
  })

  // Tapped with the keyboard up, it is placed above the raised reply box; the
  // keyboard then closes, resizing only the visual viewport, and the box drops.
  it('follows the reply box down as a phone’s keyboard closes, and stops once gone', async () => {
    const viewport = new EventTarget()
    vi.stubGlobal('visualViewport', viewport)
    const chip = { left: 134, right: 158, top: 479, bottom: 503 }
    layout({ screen: { width: 390, height: 844 }, chip })
    const { host } = mount()
    expect((await opened(host)).top).toBe('173px')
    Object.assign(chip, { top: 779, bottom: 803 })
    viewport.dispatchEvent(new Event('resize'))
    await settle()
    const menu = document.body.querySelector('[role="dialog"]')
    expect(menu.style.top).toBe('473px')
    apps.pop().unmount()
    Object.assign(chip, { top: 479, bottom: 503 })
    viewport.dispatchEvent(new Event('resize'))
    await settle()
    expect(menu.style.top).toBe('473px')
  })
})

// On a phone the chip is the agent's icon alone, so Send keeps its row. Its
// padding is wider on the left beside a label; left like that around the icon
// alone, the icon sat 1px right of centre.
describe('the agent picker chip on a phone', () => {
  const phonePadding = (classes, side) => classes.split(/\s+/).find((c) => c.startsWith(`max-sm:p${side}-`))?.slice(`max-sm:p${side}-`.length)

  for (const variant of ['composer', 'form']) {
    it(`centres the icon in the ${variant}'s chip: the same padding each side`, () => {
      const chip = mount({ variant }).chip()
      const left = phonePadding(chip.className, 'l')
      expect(left).toBeTruthy()
      expect(phonePadding(chip.className, 'r')).toBe(left)
      // The label and chevron go; the icon stays.
      expect(chip.querySelector('[data-test="agent-picker-chip-label"]').className).toContain('max-sm:hidden')
      expect(chip.querySelector('svg.transition-transform').getAttribute('class')).toContain('max-sm:hidden')
      expect(chip.querySelector('[data-test="agent-logo"]').className).not.toContain('max-sm:hidden')
    })
  }

  it('keeps the waiting mark beside the icon', async () => {
    const { chip, q } = mount()
    await press(chip())
    await press(q('[data-effort=high]'))
    await press(document.body, 'mousedown')
    expect(chip().querySelector('[aria-label="waiting for the agent"]').className).not.toContain('max-sm:hidden')
  })
})

// Claude Code in a terminal reports neither model nor effort: the chip reads
// them from its session, and a switch is typed into its terminal by the server.
const CLAUDE_WS = { id: 'ws1', agentConnected: true, agentClient: { name: 'claude-code', title: 'Claude Code' } }
const CLAUDE_SESSION = { id: 's7', machineId: 'm1', workspaceId: 'ws1', kind: 'claude-code', status: 'running', model: 'opus', effort: 'high' }

describe('the agent picker chip for Claude Code in a terminal', () => {
  it('shows the model and effort its session runs on', async () => {
    api.fetchWorkspaceSession.mockResolvedValue(CLAUDE_SESSION)
    const { chip } = mount({ workspace: CLAUDE_WS })
    await settle()
    await settle()
    expect(label(chip())).toBe('Opus · High')
    expect(chip().getAttribute('aria-label')).toBe('Agent: Claude Code · Opus · High')
    expect(api.fetchWorkspaceSession).toHaveBeenCalledWith('ws1')
    expect(api.fetchAcpModels).toHaveBeenCalledWith('ws1', 'm1', 'claude-acp')
  })

  it('switches by having it typed, says what that means, and shows the switch at once', async () => {
    api.fetchWorkspaceSession.mockResolvedValue(CLAUDE_SESSION)
    const { chip, q } = mount({ workspace: CLAUDE_WS })
    await settle()
    await settle()
    await press(chip())
    expect(q('[aria-label=Model]').previousElementSibling.textContent).toContain('Claude Code')
    const note = q('[data-test="agent-picker-chip-terminal-note"]')
    expect(note.textContent).toContain('which it also saves as its default')
    expect(note.textContent).toContain('Mid-turn it may ask you to confirm there')
    expect(q('[data-test="agent-picker-chip-terminal"]').getAttribute('href')).toBe('/sessions/s7')

    await press(q('[data-model=sonnet]'))
    await press(q('[data-effort=max]'))
    await press(document.body, 'mousedown')
    expect(api.setAgentModel).toHaveBeenCalledWith('ws1', 'sonnet')
    expect(api.setAgentEffort).toHaveBeenCalledWith('ws1', 'max')
    // Typed is done: nothing to wait for.
    expect(chip().querySelector('[aria-label="waiting for the agent"]')).toBeNull()
    expect(label(chip())).toBe('Sonnet · Max')
  })

  it('closes on the way to its terminal', async () => {
    api.fetchWorkspaceSession.mockResolvedValue(CLAUDE_SESSION)
    const { chip, q } = mount({ workspace: CLAUDE_WS })
    await settle()
    await settle()
    await press(chip())
    await press(q('[data-test="agent-picker-chip-terminal"]'))
    expect(q('[role=dialog]')).toBeNull()
  })

  it('leaves an agent that switches itself to its own reports', async () => {
    api.fetchWorkspaceSession.mockResolvedValue(CLAUDE_SESSION)
    const { chip, q } = mount()
    await settle()
    await settle()
    expect(label(chip())).toBe('GPT-5 · Medium')
    await press(chip())
    expect(q('[data-test="agent-picker-chip-terminal-note"]')).toBeNull()
  })
})

// In the New Task form a pick is the new task's alone: the running agent, and
// every task it runs, is left as it is.
describe('the agent picker chip in the New Task form', () => {
  it('keeps the pick for the task, asking the running agent for nothing', async () => {
    const choice = ref(null)
    const { chip, q } = mount({ variant: 'form', choice })
    expect(label(chip())).toBe('GPT-5 · Medium')
    await press(chip())
    await press(q('[data-model=gpt-5-mini]'))
    await press(q('[data-effort=high]'))
    expect(choice.value).toBe(null)
    // Kept as the person closes it, as a live switch is sent then.
    await press(chip())
    expect(api.setAgentModel).not.toHaveBeenCalled()
    expect(api.setAgentEffort).not.toHaveBeenCalled()
    expect(choice.value).toEqual({ agent: 'codex-acp', model: 'gpt-5-mini', effort: 'high' })
    expect(chip().querySelector('[aria-label="waiting for the agent"]')).toBeNull()
    expect(label(chip())).toBe('GPT-5 mini · High')
  })

  it('opens on the pick, and keeps none when nothing changed', async () => {
    const choice = ref({ agent: 'codex-acp', model: 'gpt-5-mini', effort: 'low' })
    const { chip, q } = mount({ variant: 'form', choice })
    expect(label(chip())).toBe('GPT-5 mini · Low')
    await press(chip())
    expect(q('[data-model=gpt-5-mini]').getAttribute('aria-checked')).toBe('true')
    await key('Escape')
    await press(chip())
    await press(chip())
    expect(choice.value).toEqual({ agent: 'codex-acp', model: 'gpt-5-mini', effort: 'low' })

    // A pick the agent no longer lists is still named, by its id.
    const gone = ref({ agent: 'codex-acp', model: 'gpt-6', effort: 'max' })
    expect(label(mount({ variant: 'form', choice: gone }).chip())).toBe('gpt-6 · max')
  })

  it('shows a pick for an agent not running, its model by the id it was given', () => {
    const choice = ref({ agent: 'claude-acp', model: 'opus', effort: 'high' })
    const { chip } = mount({ variant: 'form', choice })
    expect(label(chip())).toBe('opus')
    expect(chip().getAttribute('aria-label')).toBe('Agent: claude-acp · opus')
    expect(label(mount({ variant: 'form', choice: ref({ agent: 'claude-acp', model: '', effort: '' }) }).chip())).toBe('Default')
    // The running agent, on no effort it names yet.
    const unset = { ...WORKSPACE, agentEffort: { ...EFFORT, currentEffort: '' } }
    expect(label(mount({ workspace: unset, variant: 'form' }).chip())).toBe('GPT-5 · Effort')
    const noModel = { ...WORKSPACE, agentModels: { ...MODELS, currentModel: '' } }
    expect(label(mount({ workspace: noModel, variant: 'form' }).chip())).toBe('Default · Medium')
  })

  it('offers every agent on its rail, a stopped one on its default, and keeps the one picked', async () => {
    await loadAcpRegistry(async () => ({ agents: [{ id: 'claude-acp', name: 'Claude Agent' }] }))
    const choice = ref(null)
    const { chip, q } = mount({ variant: 'form', choice })
    await press(chip())
    const rail = [...document.body.querySelectorAll('[data-agent]')].map((b) => b.dataset.agent)
    expect(rail.slice(0, 3)).toEqual(['codex-acp', 'claude-code', 'claude-acp'])
    // The running agent is the one on, with its own columns.
    expect(q('[data-agent=codex-acp]').getAttribute('aria-checked')).toBe('true')
    expect(q('[data-effort=high]')).toBeTruthy()

    // Claude Agent, not running here: its default model alone, no effort.
    expect(document.body.textContent).not.toContain("isn't running here")
    await press(q('[data-agent=claude-acp]'))
    expect(document.body.textContent).toContain("Claude Agent isn't running here. The task waits for it, and starts on its default model.")
    expect([...document.body.querySelectorAll('[data-model]')].map((b) => b.dataset.model)).toEqual(['default'])
    expect(q('[data-effort]')).toBeNull()
    await press(chip())
    // The running agent's effort meant nothing to Claude Agent.
    expect(choice.value).toEqual({ agent: 'claude-acp', model: '', effort: '' })
    expect(label(chip())).toBe('Default')
    expect(api.setAgentModel).not.toHaveBeenCalled()
    resetAcpRegistry()
  })

  it('reads each attached agent\'s own models and effort', async () => {
    const workspace = {
      ...WORKSPACE,
      agents: [
        { agent: 'codex-acp', name: 'codex', title: 'Codex', models: MODELS, effort: EFFORT },
        { agent: 'gemini', name: 'gemini-cli', models: { canSet: true, currentModel: 'pro', models: [{ id: 'pro', name: 'Pro' }] } },
      ],
    }
    const choice = ref({ agent: 'gemini', model: 'pro', effort: '' })
    const { chip, q } = mount({ workspace, variant: 'form', choice })
    expect(label(chip())).toBe('Pro')
    await press(chip())
    expect(q('[data-agent=gemini]').getAttribute('aria-checked')).toBe('true')
    expect([...document.body.querySelectorAll('[data-model]')].map((b) => b.dataset.model)).toEqual(['pro'])
    await press(q('[data-agent=codex-acp]'))
    await press(q('[data-model=gpt-5-mini]'))
    await press(chip())
    expect(choice.value).toEqual({ agent: 'codex-acp', model: 'gpt-5-mini', effort: '' })
  })

  it('names no agent with none running and none picked, and keeps none when nothing changed', async () => {
    const choice = ref(null)
    const { chip } = mount({ workspace: { id: 'ws1', agentConnected: false }, variant: 'form', choice })
    expect(chip().getAttribute('aria-label')).toBe('Agent: Agent · Default')
    await press(chip())
    expect(document.body.querySelector('[data-agent=claude-code]').getAttribute('aria-checked')).toBe('true')
    await press(chip())
    expect(choice.value).toBe(null)
    expect(mount({ workspace: null, variant: 'form' }).chip()).toBeNull()
  })

  it('offers Claude Code in a terminal as the task\'s agent, on its terminal\'s models and levels', async () => {
    api.fetchWorkspaceSession.mockResolvedValue(CLAUDE_SESSION)
    const choice = ref(null)
    const form = mount({ workspace: CLAUDE_WS, variant: 'form', choice })
    await settle()
    await settle()
    // What its session runs on, as the reply box shows it.
    expect(label(form.chip())).toBe('Opus · High')
    await press(form.chip())
    expect(document.body.querySelector('[data-test="agent-picker-chip-terminal-note"]')).toBeNull()
    expect(document.body.querySelector('[data-model=default]')).toBeTruthy()
    expect(document.body.querySelector('[data-model=opus]').getAttribute('aria-checked')).toBe('true')
    expect(document.body.querySelector('[data-effort=high]').getAttribute('aria-checked')).toBe('true')
    await press(document.body.querySelector('[data-model=sonnet]'))
    await press(document.body.querySelector('[data-effort=max]'))
    await press(form.chip())
    // Kept for the task, typed in by the server as it hands it over: the
    // terminal is asked for nothing now.
    expect(choice.value).toEqual({ agent: 'claude-code', model: 'sonnet', effort: 'max' })
    expect(api.setAgentModel).not.toHaveBeenCalled()
    expect(api.setAgentEffort).not.toHaveBeenCalled()
    expect(label(form.chip())).toBe('Sonnet · Max')
  })

  it('offers no agent of another kind than those running', async () => {
    const off = () => [...document.body.querySelectorAll('[data-agent][aria-disabled="true"]')].map((b) => b.getAttribute('data-agent'))
    const open = async (workspace) => {
      const form = mount({ workspace, variant: 'form', choice: ref(null) })
      await settle()
      await settle()
      await press(form.chip())
      return off()
    }
    await loadAcpRegistry(async () => ({ agents: [{ id: 'codex-acp', name: 'Codex' }] }))
    // Claude Code in a terminal: no ACP agent, and no + to add one.
    api.fetchWorkspaceSession.mockResolvedValue(CLAUDE_SESSION)
    expect(await open(CLAUDE_WS)).toEqual(['codex-acp'])
    expect(document.body.querySelector('[data-agent=add]')).toBeNull()
    document.body.innerHTML = ''
    // An ACP agent: no Claude Code in a terminal.
    api.fetchWorkspaceSession.mockResolvedValue(null)
    expect(await open({ ...WORKSPACE, agents: [CODEX] })).toEqual(['claude-code'])
    document.body.innerHTML = ''
    // Both kinds, or none: every agent.
    expect(await open({ ...WORKSPACE, agents: [CODEX, { agent: 'claude-code', name: 'claude-code' }] })).toEqual([])
    document.body.innerHTML = ''
    expect(await open({ id: 'ws1', agentConnected: false })).toEqual([])
    resetAcpRegistry()
  })
})

const GEMINI_MODELS = { configId: 'model', currentModel: 'g3', canSet: true, models: [{ id: 'g3', name: 'Gemini 3' }] }
const CODEX = { agent: 'codex-acp', name: 'codex', title: 'Codex', models: MODELS, effort: EFFORT }
const GEMINI = { agent: 'gemini', name: 'gemini', title: 'Gemini CLI', models: GEMINI_MODELS, effort: null }
const TWO = { ...WORKSPACE, agents: [CODEX, GEMINI] }

describe('the agent picker chip handing a task off', () => {
  const rail = (q) => [...document.body.querySelectorAll('[data-agent]')].map((b) => b.getAttribute('data-agent')).filter((id) => id !== 'add')
  const checked = () => document.body.querySelector('[data-agent][aria-checked="true"]').getAttribute('data-agent')
  const note = () => document.body.querySelector('[role=dialog]').textContent

  it("offers every agent, the task's own picked and the running ones marked", async () => {
    const staged = ref(null)
    const { chip } = mount({ workspace: TWO, taskAgent: 'codex-acp', staged })
    expect(label(chip())).toBe('GPT-5 · Medium')
    await press(chip())
    expect(rail()).toEqual(['codex-acp', 'gemini', 'claude-code'])
    expect(checked()).toBe('codex-acp')
    expect(document.body.querySelectorAll('[data-test="agent-running"]')).toHaveLength(2)
    expect(document.body.querySelector('[data-agent=gemini]').getAttribute('aria-label')).toBe('Gemini CLI · over ACP · running')
    expect(note()).not.toContain('Send')
  })

  it('stages another agent, asking the running one for nothing', async () => {
    const staged = ref(null)
    const { chip } = mount({ workspace: TWO, taskAgent: 'codex-acp', staged })
    await press(chip())
    await press(document.body.querySelector('[data-agent=gemini]'))
    expect(note()).toContain('Send hands this task to Gemini CLI, which starts it over and reads the thread.')
    await press(document.body.querySelector('[data-model=g3]'))
    await press(chip())
    expect(staged.value).toEqual({ agent: 'gemini', model: 'g3', effort: '' })
    await nextTick()
    expect(api.setAgentModel).not.toHaveBeenCalled()
    expect(api.setAgentEffort).not.toHaveBeenCalled()
    expect(label(chip())).toBe('Gemini 3')
    expect(chip().getAttribute('aria-label')).toBe('Agent: Gemini CLI · Gemini 3')
  })

  it('stages a running agent on what it runs, or its default when it reports nothing', async () => {
    const staged = ref(null)
    const quiet = { agent: 'goose', name: 'goose' }
    const { chip } = mount({ workspace: { ...TWO, agents: [CODEX, { ...GEMINI, effort: { currentEffort: 'max', efforts: [{ id: 'max', name: 'Max' }] } }, quiet] }, taskAgent: 'codex-acp', staged })
    await press(chip())
    await press(document.body.querySelector('[data-agent=gemini]'))
    await press(chip())
    expect(staged.value).toEqual({ agent: 'gemini', model: 'g3', effort: 'max' })
    await nextTick()
    expect(label(chip())).toBe('Gemini 3 · Max')
    await press(chip())
    await press(document.body.querySelector('[data-agent=goose]'))
    await press(chip())
    expect(staged.value).toEqual({ agent: 'goose', model: '', effort: '' })
  })

  it('stages an agent not running here on its default, saying Send starts it', async () => {
    const staged = ref(null)
    const { chip } = mount({ workspace: TWO, taskAgent: 'codex-acp', staged })
    await press(chip())
    await press(document.body.querySelector('[data-agent=claude-code]'))
    expect(note()).toContain("Claude Code isn't running here: Send starts it and hands it this task, on its default model.")
    await press(chip())
    expect(staged.value).toEqual({ agent: 'claude-code', model: '', effort: '' })
    await nextTick()
    expect(label(chip())).toBe('Default')
  })

  it('reopens on the staged agent, and leaves it be when nothing changed', async () => {
    const staged = ref({ agent: 'gemini', model: 'g3', effort: '' })
    const { chip } = mount({ workspace: TWO, taskAgent: 'codex-acp', staged })
    await press(chip())
    expect(checked()).toBe('gemini')
    await press(chip())
    expect(staged.value).toEqual({ agent: 'gemini', model: 'g3', effort: '' })
  })

  it("drops the handoff on going back to the task's own agent, asking only for what changed", async () => {
    const staged = ref({ agent: 'gemini', model: 'g3', effort: '' })
    const { chip } = mount({ workspace: TWO, taskAgent: 'codex-acp', staged })
    await press(chip())
    await press(document.body.querySelector('[data-agent=codex-acp]'))
    // What it runs now comes back with it.
    expect(document.body.querySelector('[data-model=gpt-5]').className).toContain('bg-')
    await press(chip())
    expect(staged.value).toBeNull()
    expect(api.setAgentModel).not.toHaveBeenCalled()
    expect(api.setAgentEffort).not.toHaveBeenCalled()

    staged.value = { agent: 'gemini', model: 'g3', effort: '' }
    await nextTick()
    await press(chip())
    await press(document.body.querySelector('[data-agent=codex-acp]'))
    await press(document.body.querySelector('[data-model=gpt-5-mini]'))
    await press(chip())
    expect(staged.value).toBeNull()
    expect(api.setAgentModel).toHaveBeenCalledWith('ws1', 'gpt-5-mini', 'codex-acp')
  })

  it("switches the task's own agent in place, as without a handoff", async () => {
    const staged = ref(null)
    const { chip } = mount({ workspace: TWO, taskAgent: 'codex-acp', staged })
    await press(chip())
    await press(document.body.querySelector('[data-effort=high]'))
    await press(chip())
    expect(api.setAgentEffort).toHaveBeenCalledWith('ws1', 'high', 'codex-acp')
    expect(staged.value).toBeNull()
  })

  it('names an agent that offers no choice by itself, and opens on whatever the task is on', async () => {
    const quiet = { id: 'ws1', agentConnected: true, agentClient: { name: 'claude-code' }, agents: [{ agent: 'claude-code', name: 'claude-code' }] }
    const { chip } = mount({ workspace: quiet, staged: ref(null) })
    expect(label(chip())).toBe('claude-code')
    expect(chip().getAttribute('aria-label')).toBe('Agent: claude-code')
    await press(chip())
    expect(checked()).toBe('claude-code')
  })

  it('opens on a stopped agent the task names, or the rail\'s first with none at all', async () => {
    const { chip } = mount({ workspace: { id: 'ws1', agents: [] }, taskAgent: 'kilo', staged: ref(null) })
    await press(chip())
    expect(checked()).toBe('kilo')
    await press(chip())

    while (apps.length) apps.pop().unmount()
    document.body.innerHTML = ''
    const none = mount({ workspace: { id: 'ws1', agents: [] }, staged: ref(null) })
    await press(none.chip())
    expect(checked()).toBe('claude-code')
  })

  it("says typing into Claude Code's terminal only while it is the agent picked", async () => {
    api.fetchWorkspaceSession.mockResolvedValue(CLAUDE_SESSION)
    const ws = { ...CLAUDE_WS, agents: [{ agent: 'claude-code', name: 'claude-code' }, CODEX] }
    const { chip, q } = mount({ workspace: ws, taskAgent: 'claude-code', staged: ref(null) })
    await settle()
    await settle()
    await press(chip())
    expect(q('[data-test="agent-picker-chip-terminal-note"]')).toBeTruthy()
    await press(q('[data-agent=codex-acp]'))
    expect(q('[data-test="agent-picker-chip-terminal-note"]')).toBeNull()
  })
})

const CURSOR_MODES = {
  currentMode: 'agent',
  modes: [
    { id: 'agent', name: 'Agent', description: 'Full agent capabilities with tool access' },
    { id: 'plan', name: 'Plan', description: 'Read-only mode for planning' },
    { id: 'ask', name: 'Ask', description: 'Q&A mode - no edits or command execution' },
  ],
}
const CURSOR = { agent: 'cursor', name: 'cursor', title: 'Cursor', models: MODELS, effort: EFFORT, mode: CURSOR_MODES }
const WITH_MODES = { ...WORKSPACE, agentClient: { name: 'cursor', title: 'Cursor' }, agents: [CURSOR] }

describe('the agent picker chip with session modes', () => {
  const pill = (id) => document.body.querySelector(`[data-test=agent-picker-mode-${id}] input`)
  const checkedMode = () => document.body.querySelector('[data-test=agent-picker-modes] input:checked')?.value
  const modeNote = () => document.body.querySelector('[data-test=agent-picker-mode-note]')?.textContent.trim()
  const modeLabels = () => [...document.body.querySelectorAll('[data-test=agent-picker-modes] label')].map((l) => l.textContent.trim())
  const pick = async (id) => {
    pill(id).checked = true
    pill(id).dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
  }

  it('in the New Task form, offers the modes in a row under the columns, saying what each does', async () => {
    const choice = ref(null)
    const { chip, q } = mount({ workspace: WITH_MODES, variant: 'form', choice })
    expect(label(chip())).toBe('GPT-5 · Medium · Agent')
    await press(chip())
    const row = q('[data-test=agent-picker-modes]')
    expect(row.querySelector('[role=radiogroup]').getAttribute('aria-label')).toBe('Mode')
    expect(modeLabels()).toEqual(['Agent', 'Plan', 'Ask'])
    expect(checkedMode()).toBe('agent')
    expect(modeNote()).toBe('Full agent capabilities with tool access')
    await pick('ask')
    expect(modeNote()).toBe('Q&A mode - no edits or command execution')
    // The columns keep their own height: the row is under them.
    expect(q('[data-test=agent-picker]').style.height).toBe(`${52 + 29 * 3}px`)
  })

  it('keeps the picked mode for the new task, asking the running agent for nothing', async () => {
    const choice = ref(null)
    const { chip } = mount({ workspace: WITH_MODES, variant: 'form', choice })
    await press(chip())
    await pick('plan')
    await press(chip())
    expect(choice.value).toEqual({ agent: 'cursor', model: 'gpt-5', effort: 'medium', mode: 'plan' })
    expect(api.setAgentMode).not.toHaveBeenCalled()
    expect(label(chip())).toBe('GPT-5 · Medium · Plan')

    // Opened on the pick; nothing changed, nothing kept anew.
    await press(chip())
    expect(checkedMode()).toBe('plan')
    await press(chip())
    expect(choice.value).toEqual({ agent: 'cursor', model: 'gpt-5', effort: 'medium', mode: 'plan' })
  })

  it("drops a mode another agent does not offer, and names a pick's mode the agent no longer lists by its id", async () => {
    const choice = ref(null)
    const { chip, q } = mount({ workspace: { ...WITH_MODES, agents: [CURSOR, GEMINI] }, variant: 'form', choice })
    await press(chip())
    await pick('plan')
    await press(q('[data-agent=gemini]'))
    expect(q('[data-test=agent-picker-modes]')).toBeNull()
    await press(chip())
    expect(choice.value).toEqual({ agent: 'gemini', model: '', effort: '' })
    expect(label(chip())).toBe('Default')

    const gone = mount({ workspace: WITH_MODES, variant: 'form', choice: ref({ agent: 'cursor', model: 'gpt-5', effort: 'medium', mode: 'yolo' }) })
    expect(label(gone.chip())).toBe('GPT-5 · Medium · yolo')
    // A mode with no name is named by its id.
    const unnamed = { ...CURSOR_MODES, currentMode: '', modes: [...CURSOR_MODES.modes, { id: 'debug' }] }
    const unset = mount({ workspace: { ...WITH_MODES, agents: [{ ...CURSOR, mode: unnamed }] }, variant: 'form', choice: ref(null) })
    expect(label(unset.chip())).toBe('GPT-5 · Medium · Mode')
    await press(unset.chip())
    expect(modeLabels()).toEqual(['Agent', 'Plan', 'Ask', 'debug'])
    expect(checkedMode()).toBeUndefined()
    expect(modeNote()).toBeUndefined()
  })

  it('offers no mode with only one, and none in the reply box, where /mode switches it', async () => {
    const one = { ...WITH_MODES, agents: [{ ...CURSOR, mode: { currentMode: 'default', modes: [{ id: 'default', name: 'Default' }, { name: 'nameless' }] } }] }
    const form = mount({ workspace: one, variant: 'form', choice: ref(null) })
    expect(label(form.chip())).toBe('GPT-5 · Medium')
    await press(form.chip())
    expect(form.q('[data-test=agent-picker-modes]')).toBeNull()
    await key('Escape')

    const reply = mount({ workspace: WITH_MODES, taskAgent: 'cursor' })
    expect(label(reply.chip())).toBe('GPT-5 · Medium')
    await press(reply.chip())
    expect(reply.q('[data-test=agent-picker-modes]')).toBeNull()
  })
})
