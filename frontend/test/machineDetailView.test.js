// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the machine page does after you start an agent on it.
 *
 * The rules of the launch itself are tested in `agentLaunch.test.js`, and
 * where a terminal lives in `terminalView.test.js`. This is the join between
 * them, and it is the whole point of the page: an agent's first minute is when
 * it asks the questions that stop it dead — trust this folder, allow this
 * tool, paste a key — and a pseudo-terminal is the only place those appear.
 * Launching and staying put leaves somebody watching a row say "starting"
 * while the agent waits for an answer to a question nobody can see it asking.
 *
 * Mounted with plain `createApp` into the jsdom the suite already runs in,
 * the same way `startAgentPanel.test.js` does, so it costs no new dependency.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, ref } from 'vue'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'm1' } }),
  useRouter: () => ({ push }),
}))

// The page opens a live stream on mount. Nothing here is about the stream, and
// a real EventSource in jsdom is a connection that never resolves.
const stream = { handler: null }
const connected = ref(false)
vi.mock('../src/useEventBus', () => ({
  useEventBus: () => ({ connect() {}, disconnect() {}, onEvent: (fn) => { stream.handler = fn }, isConnected: connected }),
}))

const MACHINE = {
  id: 'm1',
  name: 'workshop-pi',
  enabled: true,
  online: true,
  os: 'linux',
  arch: 'arm64',
  version: '0.7.1',
}
const WORKSPACE = { id: 'ws1', name: 'Ops', agentConnected: false, workingDirectory: '/srv/app' }
const OTHER = { id: 'ws2', name: 'Web', agentConnected: false, workingDirectory: '/srv/web' }
// Two, so there is a workspace to pick; one is picked for you.
let workspaces = [WORKSPACE, OTHER]
// One live session, so the card's two actions are rendered — for another
// workspace, or its presence would block the launches tested below.
const SESSIONS = [
  { id: 'sess-1', kind: 'claude-code', status: 'running', workspaceId: 'ws9', workspaceName: 'Billing' },
]

const getMachine = vi.fn(() => Promise.resolve({ machine: MACHINE }))
let launchResult = { session: { id: 'sess-9', kind: 'claude-code', status: 'starting' } }
const launchAgent = vi.fn(() => Promise.resolve(launchResult))
let modelsAnswer = { agent: '', models: [] }
const recordTelemetry = vi.fn()

vi.mock('../src/api', () => ({
  getMachine: (...args) => getMachine(...args),
  fetchMachineSessions: () => Promise.resolve({ sessions: SESSIONS }),
  fetchWorkspaces: () => Promise.resolve({ workspaces }),
  launchAgent: (...args) => launchAgent(...args),
  fetchAcpAgents: () =>
    Promise.resolve({
      agents: [
        { id: 'codex-acp', name: 'Codex', runtimes: ['npx'] },
        { id: 'crow-cli', name: 'crow-cli', runtimes: ['binary'], unverified: true },
      ],
    }),
  fetchAcpModels: () => Promise.resolve(modelsAnswer),
  recordTelemetry: (...args) => recordTelemetry(...args),
  TELEMETRY_UI_ACP_AGENT_PICK: 'ui_acp_agent_pick',
  updateMachine: vi.fn(),
  deleteMachine: vi.fn(),
  killSession: vi.fn(),
  restartDaemon: vi.fn(),
  API_BASE_URL: '/api/v1',
}))

const { default: MachineDetailView } = await import('../src/views/MachineDetailView.vue')
// Not mocked: the toast store is module-level state, so the one the page
// writes to is the one read here. It is the only place a refused launch is
// said out loud, since this page renders no error of its own.
const { useToasts } = await import('../src/composables/useToasts')

// Every page mounted is unmounted after its test: the stream mock is shared, so
// a page left mounted would read again on the next test's reconnect.
const apps = []
afterEach(() => {
  while (apps.length) apps.pop().unmount()
  connected.value = false
})

/** Let the page's own load() and the launch resolve. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 30))

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(MachineDetailView) })
  apps.push(app)
  // A blocker renders its fix as a link; the real router is mocked away.
  app.component('RouterLink', {
    props: ['to'],
    setup: (p, { slots }) => () => h('a', {}, slots.default?.()),
  })
  app.mount(el)
  await settle()

  // A workspace is picked from the list its search field opens, pressed as
  // a mouse does (the list keeps the field focused); anything else is a row
  // of the agent picker, clicked.
  const choose = async (id) => {
    if (id.startsWith('launch-workspace-')) {
      el.querySelector('[data-test=launch-workspace]').focus()
      await settle()
      el.querySelector(`#${id}`).dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
    } else {
      el.querySelector(id).click()
    }
    await settle()
  }

  // The button names what it starts.
  const clickStart = async () => {
    el.querySelector('[data-test=launch-start]').click()
    await settle()
  }

  const clickTab = async (label) => {
    const button = [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === label)
    button.click()
    await settle()
  }

  return { el, choose, clickStart, clickTab }
}

describe('MachineDetailView: starting an agent', () => {
  beforeEach(() => {
    push.mockClear()
    launchAgent.mockClear()
    launchResult = { session: { id: 'sess-9', kind: 'claude-code', status: 'starting' } }
    workspaces = [WORKSPACE, OTHER]
  })

  it('opens the terminal of the Claude Code session it just started', async () => {
    const { el, choose, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    await choose('launch-workspace-ws1')
    expect(el.querySelector('[data-test=launch-start]').textContent.trim()).toBe('Start Claude Code')
    await clickStart()

    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ kind: 'claude-code' }))
    expect(push).toHaveBeenCalledWith('/sessions/sess-9')
  })

  it('lists the gateway agents the machine knows, and a click picks one', async () => {
    launchResult = { session: { id: 'sess-10', kind: 'acp-gateway', status: 'starting' } }
    const { el, choose, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    await choose('launch-workspace-ws1')

    // Codex is on the rail, and under + marked Added beside the agent only this machine lists.
    await choose('[data-agent=add]')
    expect([...el.querySelectorAll('[data-add]')].map((b) => b.dataset.add)).toEqual(['codex-acp', 'crow-cli'])
    expect(el.querySelector('[data-add=codex-acp] [data-test=agent-added]')).toBeTruthy()
    expect(el.querySelector('[data-add=crow-cli] [data-test=agent-added]')).toBeNull()
    await choose('[data-agent=add]')
    await choose('[data-agent=codex-acp]')
    expect(el.querySelector('[data-agent=codex-acp]').getAttribute('aria-checked')).toBe('true')
    expect(recordTelemetry).toHaveBeenCalledWith('ui_acp_agent_pick', 'ws1')
    expect(el.querySelector('[data-test=launch-start]').textContent.trim()).toBe('Start Codex')
    await clickStart()
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ kind: 'acp-gateway', agent: 'codex-acp' }))
    localStorage.clear()
  })

  // The gateway refuses to install an agent with no checksum unless told to.
  it('asks before installing a gateway agent with no checksum', async () => {
    launchResult = { session: { id: 'sess-10', kind: 'acp-gateway', status: 'starting' } }
    const { el, choose, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    await choose('launch-workspace-ws1')
    await choose('[data-agent=add]')
    await choose('[data-add=crow-cli]')

    const consent = el.querySelector('#launch-allow-unverified')
    expect(consent.checked).toBe(false)
    await clickStart()
    expect(launchAgent).not.toHaveBeenCalled()

    consent.click()
    await new Promise((resolve) => setTimeout(resolve, 30))
    await clickStart()
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ agent: 'crow-cli', allowUnverified: true }))
    localStorage.clear() // the launch remembered crow-cli, which the next form would open on
  })

  it('does the same for a gateway, which asks its own questions on the way up', async () => {
    launchResult = { session: { id: 'sess-10', kind: 'acp-gateway', status: 'starting' } }
    const { choose, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    await choose('launch-workspace-ws1')
    await choose('[data-agent=codex-acp]')
    await clickStart()

    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ kind: 'acp-gateway' }))
    expect(push).toHaveBeenCalledWith('/sessions/sess-10')
    localStorage.clear()
  })

  it('the ACP gateway form offers an effort and no protocol, and a launch sends the effort', async () => {
    localStorage.clear()
    launchResult = { session: { id: 'sess-10', kind: 'acp-gateway', status: 'starting' } }
    const { el, choose, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    await choose('launch-workspace-ws1')
    await choose('[data-agent=codex-acp]')
    expect(el.querySelector('#launch-acp-version')).toBeNull()
    await choose('[data-effort=max]')
    await clickStart()

    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ kind: 'acp-gateway', effort: 'max' }))
    localStorage.clear()
  })

  it("offers the agent's session modes under the picker, and a launch starts in the one picked", async () => {
    localStorage.clear()
    launchResult = { session: { id: 'sess-10', kind: 'acp-gateway', status: 'starting' } }
    modelsAnswer = { agent: 'codex-acp', models: [], currentMode: 'agent', modes: [{ id: 'agent', name: 'Agent' }, { id: 'ask', name: 'Ask' }] }
    try {
      const { el, choose, clickStart, clickTab } = await mount()
      await clickTab('New Session')
      await choose('launch-workspace-ws1')
      await choose('[data-agent=codex-acp]')
      const ask = el.querySelector('[data-test=agent-picker-modes] [data-test=agent-picker-mode-ask] input')
      ask.checked = true
      ask.dispatchEvent(new Event('change', { bubbles: true }))
      await clickStart()
      expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ kind: 'acp-gateway', mode: 'ask' }))
    } finally {
      modelsAnswer = { agent: '', models: [] }
      localStorage.clear()
    }
  })

  it('sends the model and effort chosen in the picker for Claude Code', async () => {
    localStorage.clear()
    const { choose, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    await choose('launch-workspace-ws1')
    await choose('[data-model=haiku]')
    await choose('[data-effort=low]')
    await clickStart()

    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ kind: 'claude-code', model: 'haiku', effort: 'low' }))
    localStorage.clear()
  })

  it('stays put when the launch was refused', async () => {
    launchAgent.mockRejectedValueOnce(new Error('that workspace already has an agent'))
    const { choose, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    await choose('launch-workspace-ws1')
    await clickStart()

    expect(push).not.toHaveBeenCalled()
    // And the refusal is said, not swallowed.
    const { toasts } = useToasts()
    expect(toasts.value.at(-1)).toMatchObject({
      type: 'error',
      message: 'that workspace already has an agent',
    })
  })

  it('stays put when the server names no session, rather than opening a dead page', async () => {
    // `/sessions/undefined` resolves, loads, finds nothing and reports that
    // the agent has ended — which is a lie, and worse than staying here.
    launchResult = { session: {} }
    const { choose, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    await choose('launch-workspace-ws1')
    await clickStart()

    expect(launchAgent).toHaveBeenCalled()
    expect(push).not.toHaveBeenCalled()
  })

  it('asks which workspace with a search field when there are several', async () => {
    const { el, clickTab } = await mount()
    await clickTab('New Session')
    expect(el.querySelector('[data-test=launch-workspace]').value).toBe('')
    expect(el.querySelector('[data-test=launch-only-workspace]')).toBe(null)
    expect(el.textContent).toMatch(/No workspace selected/)
  })

  // One workspace is not a choice: the field is left out and the line above
  // names it, as a single machine is named on the workspace's own form.
  it('names the only workspace instead of asking, and launches in it', async () => {
    workspaces = [WORKSPACE]
    launchResult = { session: {} }
    const { el, clickStart, clickTab } = await mount()
    await clickTab('New Session')
    expect(el.querySelector('[data-test=launch-workspace]')).toBe(null)
    expect(el.querySelector('[data-test=launch-only-workspace]').textContent).toBe('Ops')
    expect(el.textContent).toMatch(/Ops, your only workspace\./)
    await clickStart()
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ kind: 'claude-code' }))
    // Still picked after the launch clears the form, with no field to pick it again.
    expect(el.textContent).not.toMatch(/No workspace selected/)
  })
})

// The two actions on a live session card are icons, which say nothing on their
// own: a control that cannot be read out or hovered is not a control for
// everybody, and the label is the first thing a redraw loses.
describe('MachineDetailView: the session cards', () => {
  it('names its icon-only actions', async () => {
    const { el } = await mount()
    const labels = [...el.querySelectorAll('button[aria-label]')].map((b) => b.getAttribute('aria-label'))
    expect(labels).toContain('Open the terminal')
    expect(labels).toContain('Stop this session')
    // And each one says the same thing on hover.
    for (const b of el.querySelectorAll('button[aria-label]')) {
      expect(b.getAttribute('title')).toBe(b.getAttribute('aria-label'))
    }
  })
})

// Two things the page's layout promises, both invisible to a unit test of the
// composables: what it leads with, and what it no longer offers.
describe('MachineDetailView: the shape of the page', () => {
  it("offers no way to rename the machine: the name is the daemon's", async () => {
    const { el, clickTab } = await mount()
    expect(el.querySelector('#machine-name')).toBe(null)
    const labels = [...el.querySelectorAll('button')].map((b) => b.textContent.trim())
    expect(labels).not.toContain('Rename')

    // The settings card itself is still there, or this would pass by
    // rendering nothing at all.
    await clickTab('Settings')
    expect([...el.querySelectorAll('h2')].map((h) => h.textContent.trim())).toContain('Settings')
  })

  it('leads with the Sessions tab, before the one that starts another', async () => {
    const { el } = await mount()
    const tabLabels = [...el.querySelectorAll('button')]
      .map((b) => b.textContent.trim())
      .filter((t) => ['Sessions', 'New Session', 'Machine Info', 'Settings'].includes(t))

    expect(tabLabels).toEqual(['Sessions', 'New Session', 'Machine Info', 'Settings'])
  })

  it('opens on the Sessions tab when the machine already has sessions', async () => {
    const { el } = await mount()
    const headings = [...el.querySelectorAll('h2')].map((h) => h.textContent.trim())
    expect(headings.some((t) => t.startsWith('Sessions'))).toBe(true)
    expect(headings).not.toContain('Run an agent here')
  })
})

describe('MachineDetailView: Machine Info', () => {
  const metricsWith = (cpuPercent) => ({
    cpuPercent,
    memAvailable: 15_400_000_000,
    memTotal: 32_000_000_000,
    uptimeSec: 273_600,
    loadAvg: [3.4, 1.21, 0.55],
    disks: [{ mount: '/', free: 412_000_000_000, total: 1_000_000_000_000 }],
    reportedAt: new Date().toISOString(),
  })

  const shown = async (cpuPercent) => {
    MACHINE.metrics = metricsWith(cpuPercent)
    try {
      const { el, clickTab } = await mount()
      await clickTab('Machine Info')
      return el
    } finally {
      delete MACHINE.metrics
    }
  }

  it('fills the CPU meter and turns it black past half', async () => {
    const el = await shown(71.9)
    const cpu = el.querySelector('[data-testid=tile-cpu]')
    const cells = [...cpu.querySelectorAll('span')]
    expect(cells).toHaveLength(10)
    expect(cells.filter((c) => c.className.includes('bg-black'))).toHaveLength(7)
    expect(cpu.textContent).toContain('71.9%')
    // Busy, but not near the limit: the figures stay neutral.
    expect(cpu.querySelector('p:nth-child(2)').className).not.toContain('text-red-800')
    expect(el.querySelector('[data-testid=tile-load] p:nth-child(2)').className).toContain('text-gray-900')
    expect(el.textContent).toContain('1-, 5- and 15-minute')
    expect(el.textContent).toContain('412 GB free of 1.0 TB')
  })

  it('meters memory in use, and the columns follow the tiles', async () => {
    const el = await shown(8)
    const mem = [...el.querySelector('[data-testid=tile-memory]').querySelectorAll('span')]
    expect(mem).toHaveLength(10)
    expect(mem.filter((c) => c.className.includes('bg-gray-500'))).toHaveLength(5)
    const cpu = [...el.querySelector('[data-testid=tile-cpu]').querySelectorAll('span')]
    expect([...mem, ...cpu].every((c) => c.className.includes('flex-1') && !c.className.includes('max-w-'))).toBe(true)
    // Both meters come straight after the reading, so they sit on one line.
    for (const id of ['tile-cpu', 'tile-memory']) {
      expect(el.querySelector(`[data-testid=${id}]`).children[2].getAttribute('aria-hidden')).toBe('true')
    }
    const grid = el.querySelector('[data-testid=tile-cpu]').parentElement
    expect(grid.className).toContain('@min-[48rem]:grid-cols-4')
    const bar = el.querySelector('[data-testid=disk-bar]')
    expect(bar.className).not.toContain('max-w-')
    expect(bar.firstElementChild.className).toContain('bg-gray-500')
    expect(bar.firstElementChild.style.width).toBe('58.8%')
  })

  it('warns on nearly full memory and disks, and drops the load column on Windows', async () => {
    MACHINE.metrics = {
      ...metricsWith(95),
      memAvailable: 1_000_000_000,
      loadAvg: null,
      disks: [{ mount: 'C:', free: 50_000_000_000, total: 1_000_000_000_000 }, { mount: 'Z:', free: 0, total: 0 }],
    }
    try {
      const { el, clickTab } = await mount()
      await clickTab('Machine Info')
      const mem = [...el.querySelector('[data-testid=tile-memory]').querySelectorAll('span')]
      expect(mem.filter((c) => c.className.includes('bg-black'))).toHaveLength(10)
      expect(el.querySelector('[data-testid=tile-cpu] p:nth-child(2)').className).toContain('text-red-800')
      expect(el.querySelector('[data-testid=tile-load]')).toBeNull()
      const grid = el.querySelector('[data-testid=tile-cpu]').parentElement
      expect(grid.className).toContain('@min-[48rem]:grid-cols-3')
      expect(el.querySelector('[data-testid=disk-bar]').firstElementChild.className).toContain('bg-red-800')
      // Every row sits on the shared grid, a bar-less one keeping the bar's column.
      const rows = [...el.querySelector('[data-testid=disks]').children]
      expect(rows.map((r) => r.className.includes('grid-cols-subgrid'))).toEqual([true, true])
      expect(rows.map((r) => r.children.length)).toEqual([3, 3])
      expect(el.querySelectorAll('[data-testid=disk-bar]')).toHaveLength(1)
    } finally {
      delete MACHINE.metrics
    }
  })

  it('stays neutral below half', async () => {
    const el = await shown(8)
    const cpu = el.querySelector('[data-testid=tile-cpu]')
    expect([...cpu.querySelectorAll('span')].filter((c) => c.className.includes('bg-gray-500'))).toHaveLength(1)
    expect(cpu.querySelector('p:nth-child(2)').className).not.toContain('text-red-800')
  })
})

// After a restart nothing on this page works until the daemon is back, so how
// to start it leads, with the command to copy, and goes when it connects.
describe('MachineDetailView: an offline machine', () => {
  it('says how to start agentrqd again, and goes when the machine is back', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    Object.assign(MACHINE, { online: false, lastSeenAt: new Date(Date.now() - 10 * 60_000).toISOString() })
    try {
      const { el } = await mount()
      const panel = el.querySelector('[data-test=machine-offline]')
      expect(panel.textContent.replace(/\s+/g, ' ')).toContain(
        'Offline, last seen 10m ago agentrqd is not running there, or cannot reach this server. On the machine, run this to start it again: agentrqd serve'
      )
      panel.querySelector('button[aria-label="Copy command"]').click()
      await settle()
      expect(writeText).toHaveBeenCalledWith('agentrqd serve')
      expect(useToasts().toasts.value.at(-1)).toMatchObject({ message: 'Command copied', type: 'success' })

      stream.handler({ type: 'machine.updated', payload: { id: 'm1', version: '0.9.5', online: true } })
      await settle()
      expect(el.querySelector('[data-test=machine-offline]')).toBeNull()
    } finally {
      Object.assign(MACHINE, { online: true, lastSeenAt: undefined })
    }
  })

  it('says nothing of the kind for a machine the panel disabled', async () => {
    Object.assign(MACHINE, { online: false, enabled: false })
    try {
      const { el } = await mount()
      expect(el.querySelector('[data-test=machine-offline]')).toBeNull()
    } finally {
      Object.assign(MACHINE, { online: true, enabled: true })
    }
  })
})

// Nothing replays a machine event sent while the stream was down.
describe('MachineDetailView: the stream reconnecting', () => {
  const offline = { ...MACHINE, online: false, lastSeenAt: new Date(Date.now() - 10 * 60_000).toISOString() }
  const panel = (el) => el.querySelector('[data-test=machine-offline]')

  afterEach(() => {
    getMachine.mockImplementation(() => Promise.resolve({ machine: MACHINE }))
  })

  it('reads the machine again, and shows it back online', async () => {
    getMachine.mockImplementation(() => Promise.resolve({ machine: offline }))
    const { el } = await mount()
    connected.value = true
    await settle()
    expect(panel(el)).not.toBeNull()

    getMachine.mockImplementation(() => Promise.resolve({ machine: MACHINE }))
    connected.value = false
    await settle()
    expect(panel(el)).not.toBeNull()
    connected.value = true
    await settle()
    expect(panel(el)).toBeNull()
  })

  // The re-read's answer predates an event that lands while it is in flight:
  // written over it, the machine would show offline again until the next read.
  it('keeps a live update that lands while it re-reads, and reads again', async () => {
    getMachine.mockImplementation(() => Promise.resolve({ machine: offline }))
    const { el } = await mount()
    connected.value = true
    await settle()

    let answer
    getMachine.mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    connected.value = false
    await settle()
    connected.value = true
    await settle()
    const asked = getMachine.mock.calls.length

    stream.handler({ type: 'machine.updated', payload: { id: 'm1', version: '0.9.5', online: true } })
    await settle()
    expect(panel(el)).toBeNull()

    getMachine.mockImplementation(() => Promise.resolve({ machine: { ...MACHINE, version: '0.9.5' } }))
    answer({ machine: offline })
    await settle()
    expect(panel(el)).toBeNull()
    expect(getMachine).toHaveBeenCalledTimes(asked + 1)
  })
})
