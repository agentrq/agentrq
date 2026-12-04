// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the start-an-agent panel actually puts on the page.
 *
 * The rules it follows are tested in `workspaceAgentLaunch.test.js`; this is
 * the other half — that the right one of them reaches the screen. Mounted with
 * plain `createApp` into the jsdom the suite already runs in, so it costs no
 * new dependency.
 *
 * It earns its place: the first version of this panel told somebody with one
 * machine that it would run "on the machine you pick" and then, two lines
 * below, named the only machine there was. Both strings were individually
 * fine and the pair was nonsense, which is not something a test of the
 * composable could ever have seen.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useWorkspaceStore } from '../src/stores/workspaceStore'

const push = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))

let machines = []
const LOCAL_AGENTS = [{ id: 'local-acp', name: 'Local' }]
let acpAgents = LOCAL_AGENTS
// Set to a pending promise to hold the machine's agent list back.
let agentsGate = null
const launchAgent = vi.fn(() => Promise.resolve({ session: { id: 'sess-9' } }))
// What the machine's check says of the picked agent.
let modelsReply = { agent: '', models: [] }
vi.mock('../src/api', () => ({
  fetchMachines: () => Promise.resolve({ machines }),
  launchAgent: (...args) => launchAgent(...args),
  fetchAcpAgents: () => agentsGate ?? Promise.resolve({ agents: acpAgents }),
  fetchAcpModels: () => Promise.resolve(modelsReply),
  fetchWorkspaces: () => Promise.resolve({ workspaces: [] }),
  recordTelemetry: (...args) => recordTelemetry(...args),
  TELEMETRY_UI_ACP_AGENT_PICK: 'ui_acp_agent_pick',
}))
const recordTelemetry = vi.fn()

const { loadAcpRegistry } = await import('../src/composables/useAcpRegistry')
await loadAcpRegistry(() =>
  Promise.resolve({ agents: [{ id: 'codex-acp', name: 'Codex', description: 'OpenAI coding agent', runtimes: ['npx'] }] })
)

const { default: StartAgentPanel } = await import('../src/components/StartAgentPanel.vue')

const WORKSPACE = { id: 'ws1', name: 'Ops', agentConnected: false, workingDirectory: '/srv/app' }
const ONLINE = { id: 'm1', name: 'workshop-pi', enabled: true, online: true }
const SECOND = { id: 'm2', name: 'laptop', enabled: true, online: true }

/** Let the mounted component's own load() resolve. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 30))

async function mount(props, list, workspaces = []) {
  machines = list
  const pinia = createPinia()
  setActivePinia(pinia)
  useWorkspaceStore(pinia).workspaces = workspaces
  const el = document.createElement('div')
  document.body.appendChild(el)
  const availability = []
  const noMachine = []
  const opened = []
  const app = createApp({
    render: () =>
      h(StartAgentPanel, {
        ...props,
        onAvailability: (v) => availability.push(v),
        onNoMachine: (v) => noMachine.push(v),
        onOpen: (v) => opened.push(v),
      }),
  })
  // Blockers render their fix as a link; the real router is mocked away.
  app.use(pinia)
  app.component('RouterLink', {
    props: ['to'],
    setup: (p, { slots }) => () => h('a', {}, slots.default?.()),
  })
  app.mount(el)
  await settle()
  const text = () => el.textContent.replace(/\s+/g, ' ').trim()
  // Into the form: "Change" when the folded button would start straight
  // away, the folded button itself when it only opens the form.
  const open = async () => {
    ;(el.querySelector('[data-test=start-agent-change]') ?? el.querySelector('button')).click()
    await settle()
  }
  // The picker's rows are buttons named by what they pick.
  const pick = async (selector) => {
    el.querySelector(selector).click()
    await settle()
  }
  const start = () => pick('[data-test=start-agent-start]')
  return { el, text, open, pick, start, availability, noMachine, opened }
}

// Mounted with its form already open.
async function mountOpen(...args) {
  const mounted = await mount(...args)
  await mounted.open()
  return mounted
}

describe('StartAgentPanel', () => {
  // The folded state follows the remembered launch, so no test may inherit one.
  beforeEach(() => {
    localStorage.clear()
    agentsGate = null
  })

  // The workspace page folds its own introduction away while the form is open.
  it('tells the page when its form opens and closes', async () => {
    localStorage.clear()
    const { el, open, opened } = await mount({ workspace: WORKSPACE }, [ONLINE])
    expect(opened).toEqual([false])
    await open()
    expect(opened.at(-1)).toBe(true)
    ;[...el.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Cancel').click()
    await settle()
    expect(opened.at(-1)).toBe(false)
  })

  it('ends the form with Start on the right, after the picker', async () => {
    const { el, open } = await mount({ workspace: WORKSPACE }, [ONLINE])
    await open()
    const row = el.querySelector('[data-test=start-agent-start]').parentElement
    expect(row.className).toContain('justify-end')
    expect(row.lastElementChild.dataset.test).toBe('start-agent-start')
    expect(el.querySelector('[data-test=agent-picker]').compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it('renders nothing, and says so, when no machine is online', async () => {
    // The page offers to set a machine up instead.
    const { el, availability, noMachine } = await mount({ workspace: WORKSPACE }, [
      { id: 'x', name: 'off', enabled: true, online: false },
    ])
    expect(el.textContent.trim()).toBe('')
    expect(availability.at(-1)).toBe(false)
    expect(noMachine.at(-1)).toBe(true)
  })

  it('offers one folded action naming what it will start, and where', async () => {
    localStorage.clear()
    const { text, el, availability } = await mount({ workspace: WORKSPACE }, [ONLINE])
    expect(text()).toBe('Start Claude Code on workshop-pi · default model · Change')
    expect(el.querySelectorAll('select')).toHaveLength(0)
    expect(availability.at(-1)).toBe(true)
  })

  // In the workspace, starting an agent should take one click (#1425).
  it('starts with one click when nothing is left to decide, and goes to its terminal', async () => {
    localStorage.clear()
    const { el } = await mount({ workspace: WORKSPACE }, [ONLINE])
    el.querySelector('[data-test=start-agent-quick]').click()
    await settle()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ machineId: 'm1', kind: 'claude-code' }))
    expect(push).toHaveBeenLastCalledWith('/sessions/sess-9')
    localStorage.clear()
  })

  it('names the gateway agent last launched here, by its own name', async () => {
    localStorage.clear()
    localStorage.setItem(
      'agentrq:lastLaunch',
      JSON.stringify({ ws1: { machineId: 'm1', kind: 'acp-gateway', params: { 'acp-gateway': { agent: 'codex-acp', model: 'gpt-5' } } } })
    )
    const { text } = await mount({ workspace: WORKSPACE }, [ONLINE])
    expect(text()).toBe('Start Codex on workshop-pi · gpt-5 · Change')
    localStorage.clear()
  })

  it('opens the form instead of starting when a machine is still to be picked', async () => {
    localStorage.clear()
    const calls = launchAgent.mock.calls.length
    const { el, text } = await mount({ workspace: WORKSPACE }, [ONLINE, SECOND])
    expect(text()).toBe('Start an agent')
    el.querySelector('[data-test=start-agent-quick]').click()
    await settle()
    expect(launchAgent.mock.calls.length).toBe(calls)
    expect(el.querySelector('[data-test=start-agent-machine]')).toBeTruthy()
  })

  // Several machines are a choice left to the person, even when this
  // workspace remembers one of them.
  it('opens the form rather than starting on a remembered machine when there are several', async () => {
    localStorage.setItem('agentrq:lastLaunch', JSON.stringify({ ws1: { machineId: 'm1', kind: 'claude-code' } }))
    const calls = launchAgent.mock.calls.length
    const { el, text } = await mount({ workspace: WORKSPACE }, [ONLINE, SECOND])
    expect(text()).toBe('Start an agent')
    el.querySelector('[data-test=start-agent-quick]').click()
    await settle()
    expect(launchAgent.mock.calls.length).toBe(calls)
    expect(el.querySelector('[data-test=start-agent-machine]')).toBeTruthy()
  })

  // Until the machine's agent list is in, a consent the agent needs is unknown.
  it('opens the form rather than starting a gateway agent while the agent list is loading', async () => {
    localStorage.setItem(
      'agentrq:lastLaunch',
      JSON.stringify({ ws1: { machineId: 'm1', kind: 'acp-gateway', params: { 'acp-gateway': { agent: 'codex-acp' } } } })
    )
    agentsGate = new Promise(() => {})
    const calls = launchAgent.mock.calls.length
    const { el, text } = await mount({ workspace: WORKSPACE }, [ONLINE])
    expect(text()).toMatch(/^Start an agent ?on workshop-pi$/)
    el.querySelector('[data-test=start-agent-quick]').click()
    await settle()
    expect(launchAgent.mock.calls.length).toBe(calls)
    expect(el.querySelector('[data-agent=codex-acp]').getAttribute('aria-checked')).toBe('true')
  })

  it('cannot be clicked again once it has started an agent', async () => {
    push.mockImplementationOnce(() => {})
    launchAgent.mockImplementationOnce(() => Promise.resolve({ session: { id: 'sess-1' } }))
    const { el } = await mount({ workspace: WORKSPACE }, [ONLINE])
    const quick = el.querySelector('[data-test=start-agent-quick]')
    quick.click()
    await settle()
    expect(quick.disabled).toBe(true)
    expect(quick.textContent.trim()).toBe('Starting…')
  })

  it('does not say there is no machine when one is online', async () => {
    const { noMachine } = await mount({ workspace: WORKSPACE }, [ONLINE])
    expect(noMachine).toEqual([false])
  })

  it('does not ask which machine when there is only one, and names it', async () => {
    const { el, open } = await mount({ workspace: WORKSPACE }, [ONLINE])
    await open()
    expect(el.querySelector('[data-test=start-agent-machine]')).toBeNull()
    expect(el.querySelector('[data-test=start-agent-only-machine]').textContent.trim()).toBe('workshop-pi')
    // No folder field: the agent runs in the workspace's own.
    expect(el.querySelector('input[type=text]')).toBeNull()
    expect(el.querySelector('[data-agent=claude-code]').getAttribute('aria-checked')).toBe('true')
  })

  // Whatever the number of machines, the open form keeps one width.
  it('opens at one width, with one machine or several', async () => {
    localStorage.clear()
    const one = await mount({ workspace: WORKSPACE }, [ONLINE])
    await one.open()
    expect(one.el.firstElementChild.className).toContain('max-w-2xl')
    one.el.remove()
    const several = await mount({ workspace: WORKSPACE }, [ONLINE, SECOND])
    await several.open()
    expect(several.el.firstElementChild.className).toContain('max-w-2xl')
  })

  // Two hand-written copies of this form drifted apart once (#1425).
  it('draws the same picker as the machine page, through the same function', async () => {
    const { readFileSync } = await import('node:fs')
    const source = (f) => readFileSync(new URL(f, import.meta.url), 'utf8')
    for (const file of ['../src/components/StartAgentPanel.vue', '../src/views/MachineDetailView.vue']) {
      expect(source(file)).toContain('<AgentPickerPanel')
      expect(source(file)).toContain('useLaunchPicker(launcher')
    }
  })

  it('asks which machine when there are several, and says so before the button', async () => {
    const { el, text, open } = await mount({ workspace: WORKSPACE }, [ONLINE, SECOND])
    await open()
    // Every machine is a choice beside the buttons, by name: laptop first.
    const choice = el.querySelector('[data-test=start-agent-machine]')
    expect([...choice.querySelectorAll('label')].map((l) => l.textContent.trim())).toEqual(['laptop', 'workshop-pi'])
    expect(choice.querySelector('input:checked')).toBeNull()
    expect(text()).toMatch(/Pick a machine to run on/)
    expect(el.querySelector('[data-test=start-agent-start]').disabled).toBe(true)
  })

  it('launches on the machine that was picked', async () => {
    // None is preselected with several to choose from, so the choice made here
    // is the one that has to reach the daemon.
    const { el, open, pick, start } = await mount({ workspace: WORKSPACE }, [ONLINE, SECOND])
    await open()
    await pick('[data-test=start-agent-machine-m2] input')
    expect(el.querySelector('[data-test=start-agent-machine-m2] input').checked).toBe(true)
    await start()
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm2' }))
  })

  it('explains a workspace with no folder, and links to the fix', async () => {
    // Likely to be common: a workspace that has never run an agent is exactly
    // the one somebody is looking at when it is offline.
    const { el, text } = await mountOpen({ workspace: { ...WORKSPACE, workingDirectory: '' } }, [ONLINE])
    expect(text()).toMatch(/no working directory/)
    expect(text()).toMatch(/Set one in workspace settings/)
    expect(el.querySelector('button[disabled]')).toBeTruthy()
  })

  it('starts the agent and goes to its terminal', async () => {
    // Where the daemon reports what happened next, and the only place a
    // missing folder or a failed boot is visible.
    const { el, start } = await mountOpen({ workspace: WORKSPACE }, [ONLINE])
    expect(el.querySelector('[data-test=start-agent-start]').textContent.trim()).toBe('Start Claude Code')
    await start()
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1' }))
    expect(push).toHaveBeenCalledWith('/sessions/sess-9')
  })

  it('picks Claude Code\'s model and effort in the picker, and keeps them through another agent', async () => {
    localStorage.clear()
    const { el, pick, start } = await mountOpen({ workspace: WORKSPACE }, [ONLINE])
    const checked = (attr) => el.querySelector(`[${attr}][aria-checked=true]`)?.getAttribute(attr)
    expect(checked('data-model')).toBe('default')
    await pick('[data-model=opus]')
    await pick('[data-effort=xhigh]')
    expect(checked('data-model')).toBe('opus')
    expect(checked('data-effort')).toBe('xhigh')

    // The gateway's agent has no auto-compact, and Claude Code comes back as it was left.
    await pick('[data-agent=codex-acp]')
    expect(el.querySelector('[data-test=agent-picker-autocompact]')).toBeNull()
    await pick('[data-agent=claude-code]')
    expect(checked('data-model')).toBe('opus')

    await start()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ kind: 'claude-code', model: 'opus', effort: 'xhigh' }))
    localStorage.clear()
  })

  it('starts Claude Code on a 400k auto-compact window, and sends another when one is picked', async () => {
    localStorage.clear()
    const { el, start } = await mountOpen({ workspace: WORKSPACE }, [ONLINE])
    const window = el.querySelector('[data-test=agent-picker-autocompact]')
    expect(window.selectedOptions[0].textContent.trim()).toBe('400k (default)')
    window.value = '600k'
    window.dispatchEvent(new Event('change'))
    await settle()

    await start()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ kind: 'claude-code', autocompact: '600k' }))
    // Remembered for this workspace, so its next launch opens on it.
    expect(JSON.parse(localStorage.getItem('agentrq:lastLaunch')).ws1.params['claude-code'].autocompact).toBe('600k')
    localStorage.clear()
  })

  // An API key or a login is the gateway agent's own; Claude Code in a terminal
  // signs in where it runs.
  it('offers Sign in for a gateway agent, folded, and none for Claude Code in a terminal', async () => {
    localStorage.clear()
    modelsReply = { agent: 'codex-acp', models: [], signInRequired: true }
    const { el, pick } = await mountOpen({ workspace: WORKSPACE }, [ONLINE])
    expect(el.querySelector('[data-test="start-agent-sign-in"]')).toBeNull()
    await pick('[data-agent=codex-acp]')
    // The machine's check found the agent signed out: said at the bottom of
    // the picker's box, the agent's name over its state, beside the button.
    const state = el.querySelector('[data-test="start-agent-box"] [data-test="start-agent-sign-in-state"]')
    expect([...state.querySelectorAll('p')].map((p) => p.textContent.trim())).toEqual(['Codex', 'Not signed in'])
    expect(el.querySelector('[data-test="start-agent-box"] [data-test="start-agent-sign-in-open"]').textContent.trim()).toBe('Sign in')

    // Signing in folds the picker to a line, and Choose another agent unfolds it.
    el.querySelector('[data-test="start-agent-sign-in-open"]').click()
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(el.querySelector('[data-agent=codex-acp]')).toBeNull()
    expect(el.querySelector('[data-test="agent-picker-summary"]').textContent).toContain('Codex · Default model')
    // Opened below the folded picker, the one way to sign in.
    expect(el.querySelectorAll('[data-test="start-agent-sign-in"]')).toHaveLength(1)
    expect(el.querySelector('[data-test="start-agent-sign-in-status"]')).toBeTruthy()
    el.querySelector('[data-test="agent-picker-summary-change"]').click()
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(el.querySelector('[data-test="agent-picker-summary"]')).toBeNull()
    expect(el.querySelector('[data-agent=codex-acp]')).toBeTruthy()
    expect(el.querySelector('[data-test="start-agent-sign-in-open"]')).toBeTruthy()
    localStorage.clear()
    modelsReply = { agent: '', models: [] }
  })

  it('the ACP gateway form offers an effort and no protocol, and a launch sends the effort', async () => {
    localStorage.clear()
    const { el, pick, start } = await mountOpen({ workspace: WORKSPACE }, [ONLINE])
    await pick('[data-agent=codex-acp]')
    expect(el.querySelector('#start-agent-acp-version')).toBeNull()
    await pick('[data-effort=xhigh]')

    await start()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ kind: 'acp-gateway', agent: 'codex-acp', effort: 'xhigh' }))
    expect(launchAgent.mock.lastCall[1]).not.toHaveProperty('acpVersion')
    // Remembered for this workspace, so its next launch opens on it.
    expect(JSON.parse(localStorage.getItem('agentrq:lastLaunch')).ws1.params['acp-gateway']).toMatchObject({ effort: 'xhigh' })
    localStorage.clear()
  })

  describe('on a fork', () => {
    // A fork's folder is made from its parent's on the first launch, so "no
    // working directory" is not a reason to refuse it — its parent's is.
    const FORK = { id: 'f1', name: 'ops fork', agentConnected: false, forkOfId: 'ws1', workingDirectory: '' }

    it('says a folder will be made from the parent\'s, instead of refusing', async () => {
      const { el, text } = await mountOpen({ workspace: FORK }, [ONLINE], [WORKSPACE, FORK])
      expect(el.querySelector('[data-test=fork-folder-note]').textContent.trim()).toBe(
        'Runs in a folder of its own — a folder will be made from /srv/app'
      )
      expect(text()).not.toMatch(/no working directory/)
      expect(el.querySelector('[data-test=start-agent-start]').disabled).toBe(false)
    })

    it('refuses when the parent has no folder to make it from, and links to the parent', async () => {
      const parent = { ...WORKSPACE, workingDirectory: '' }
      const { el, text } = await mountOpen({ workspace: FORK }, [ONLINE], [parent, FORK])
      expect(text()).toMatch(/This fork's folder is made from Ops's, and Ops has no working directory\./)
      expect(text()).toMatch(/Set one in Ops's settings/)
      expect(el.querySelector('button[disabled]')).toBeTruthy()
    })

    it('shows the server\'s refusal from a machine whose agentrqd is too old', async () => {
      launchAgent.mockImplementationOnce(() => Promise.reject(new Error('update agentrqd on this machine to run a fork')))
      const { text, start } = await mountOpen({ workspace: FORK }, [ONLINE], [WORKSPACE, FORK])
      await start()
      expect(text()).toMatch(/update agentrqd on this machine to run a fork/)
    })
  })

  it('offers the registry\'s agents on the rail and the machine\'s own under +, and a pick starts it', async () => {
    localStorage.clear()
    const { el, pick, start } = await mountOpen({ workspace: WORKSPACE }, [ONLINE])
    // Claude Code in a terminal, then the registry's agent; the one only this
    // machine reports is a search away.
    expect([...el.querySelectorAll('[data-agent]')].map((b) => b.dataset.agent)).toEqual(['claude-code', 'codex-acp', 'add'])
    await pick('[data-agent=add]')
    expect([...el.querySelectorAll('[data-add]')].map((b) => b.dataset.add)).toEqual(['local-acp'])
    await pick('[data-add=local-acp]')
    expect(el.querySelector('[data-agent=local-acp]').getAttribute('aria-checked')).toBe('true')
    expect(recordTelemetry).toHaveBeenCalledWith('ui_acp_agent_pick', 'ws1')
    expect(el.querySelector('[data-test=start-agent-start]').textContent.trim()).toBe('Start Local')

    await start()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ kind: 'acp-gateway', agent: 'local-acp' }))
  })

  // The gateway refuses to install an agent with no checksum unless told to,
  // so the panel asks first and sends the answer.
  it('asks before installing an agent with no checksum', async () => {
    localStorage.clear()
    acpAgents = [{ id: 'crow-cli', name: 'crow-cli', runtimes: ['binary'], unverified: true }]
    try {
      const { el, text, pick, start } = await mountOpen({ workspace: WORKSPACE }, [ONLINE])
      await pick('[data-agent=codex-acp]')
      expect(el.querySelector('#start-agent-allow-unverified')).toBeNull()

      await pick('[data-agent=add]')
      await pick('[data-add=crow-cli]')
      const consent = el.querySelector('#start-agent-allow-unverified')
      expect(consent.checked).toBe(false)
      expect(text()).toContain('Install crow-cli without a checksum.')
      expect(text()).toContain('Confirm installing this agent without a checksum.')

      consent.click()
      await settle()
      await start()
      expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ agent: 'crow-cli', allowUnverified: true }))
    } finally {
      acpAgents = LOCAL_AGENTS
    }
  })
})
