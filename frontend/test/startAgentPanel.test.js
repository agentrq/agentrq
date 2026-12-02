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
vi.mock('../src/api', () => ({
  fetchMachines: () => Promise.resolve({ machines }),
  launchAgent: (...args) => launchAgent(...args),
  fetchAcpAgents: () => agentsGate ?? Promise.resolve({ agents: acpAgents }),
  fetchAcpModels: () => Promise.resolve({ agent: '', models: [] }),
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
  return { el, text, open, availability, noMachine, opened }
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

  it('ends the form with Start on the right, set apart by a divider', async () => {
    const { el } = await mount({ workspace: WORKSPACE }, [ONLINE])
    ;(el.querySelector('[data-test=start-agent-change]') ?? el.querySelector('button')).click()
    await settle()
    const row = el.querySelector('[data-test=start-agent-start]').parentElement
    expect(row.className).toContain('justify-end')
    expect(row.className).toContain('border-t')
    expect(row.lastElementChild.dataset.test).toBe('start-agent-start')
  })

  it('says the card on the setup page is open from the start', async () => {
    const { opened } = await mount({ workspace: WORKSPACE, variant: 'card' }, [ONLINE])
    expect(opened.at(-1)).toBe(true)
  })

  it('renders nothing, and says so, when no machine is online', async () => {
    // The setup guide is still the honest answer here, so the page must be
    // able to keep it as its primary action.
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
    expect(el.querySelector('#start-agent-agent')).toBeTruthy()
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

  it('does not ask which machine when there is only one', async () => {
    const { el, text, open } = await mount({ workspace: WORKSPACE }, [ONLINE])
    await open()
    // The only dropdown left on this form is the machine, and there is
    // nothing to pick: what to run is a segmented control.
    expect(el.querySelectorAll('select')).toHaveLength(0)
    expect(el.querySelector('#start-agent-kind-claude-code')).toBeTruthy()
    expect(text()).toMatch(/Runs in \/srv\/app on workshop-pi, your only machine that is online\./)
  })

  // The machine page's width too, whatever the number of machines (#1425).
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
  it('renders the same options form as the machine page', async () => {
    const { readFileSync } = await import('node:fs')
    const source = (f) => readFileSync(new URL(f, import.meta.url), 'utf8')
    expect(source('../src/components/StartAgentPanel.vue')).toContain('<AgentLaunchOptions')
    expect(source('../src/views/MachineDetailView.vue')).toContain('<AgentLaunchOptions')
  })

  it('asks which machine when there are several, and says so before the button', async () => {
    const { el, text, open } = await mount({ workspace: WORKSPACE }, [ONLINE, SECOND])
    await open()
    // Every machine is in the list the field opens, by name: laptop first.
    const field = el.querySelector('[data-test=start-agent-machine]')
    expect(field.value).toBe('')
    field.focus()
    await settle()
    expect([...el.querySelectorAll('[data-test=start-agent-machine-option]')].map((o) => o.id)).toEqual([
      'start-agent-machine-m2',
      'start-agent-machine-m1',
    ])
    expect(el.querySelectorAll('select')).toHaveLength(0)
    expect(text()).toMatch(/on the machine you pick/)
    expect(text()).toMatch(/Pick a machine to run on/)
    expect(el.querySelector('button[disabled]')).toBeTruthy()
  })

  it('launches on the machine that was picked', async () => {
    // None is preselected with several to choose from, so the choice made here
    // is the one that has to reach the daemon.
    const { el, open } = await mount({ workspace: WORKSPACE }, [ONLINE, SECOND])
    await open()
    const field = el.querySelector('[data-test=start-agent-machine]')
    field.focus()
    await settle()
    el.querySelector('#start-agent-machine-m2').dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }))
    await settle()
    expect(field.value).toBe(SECOND.name)

    const go = [...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent))
    go.click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm2' }))
  })

  it('opens straight into the form on the setup page, with nothing to cancel back to', async () => {
    const { el, text } = await mount({ workspace: WORKSPACE, variant: 'card' }, [ONLINE])
    expect(el.querySelector('#start-agent-kind-claude-code')).toBeTruthy()
    expect(text()).not.toMatch(/Cancel/)
  })

  it('explains a workspace with no folder, and links to the fix', async () => {
    // Likely to be common: a workspace that has never run an agent is exactly
    // the one somebody is looking at when it is offline.
    const { el, text } = await mount(
      { workspace: { ...WORKSPACE, workingDirectory: '' }, variant: 'card' },
      [ONLINE]
    )
    expect(text()).toMatch(/no working directory/)
    expect(text()).toMatch(/Set one in workspace settings/)
    expect(el.querySelector('button[disabled]')).toBeTruthy()
  })

  it('starts the agent and goes to its terminal', async () => {
    // Where the daemon reports what happened next, and the only place a
    // missing folder or a failed boot is visible.
    const { el, variant } = await mount({ workspace: WORKSPACE, variant: 'card' }, [ONLINE])
    const go = [...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent))
    go.click()
    await settle()
    expect(launchAgent).toHaveBeenCalledWith('ws1', expect.objectContaining({ machineId: 'm1' }))
    expect(push).toHaveBeenCalledWith('/sessions/sess-9')
  })

  it('picks Claude Code\'s model and effort on two sliders, and shows neither for the gateway', async () => {
    localStorage.clear()
    const { el } = await mount({ workspace: WORKSPACE, variant: 'card' }, [ONLINE])
    const model = el.querySelector('#start-agent-model')
    const effort = el.querySelector('#start-agent-effort')
    expect(model.type).toBe('range')
    expect(effort.type).toBe('range')
    expect(el.querySelector('[data-test=start-agent-model-value]').textContent.trim()).toBe('Default')

    model.value = '3'
    model.dispatchEvent(new Event('input'))
    effort.value = '4'
    effort.dispatchEvent(new Event('input'))
    await settle()
    expect(el.querySelector('[data-test=start-agent-model-value]').textContent.trim()).toBe('Opus')
    expect(el.querySelector('[data-test=start-agent-effort-value]').textContent.trim()).toBe('Extra high')

    el.querySelector('#start-agent-kind-acp-gateway').click()
    await settle()
    expect(el.querySelector('#start-agent-effort')).toBeNull()
    expect(el.querySelector('#start-agent-agent')).toBeTruthy()
    el.querySelector('#start-agent-kind-claude-code').click()
    await settle()

    const go = [...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent))
    go.click()
    await settle()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ kind: 'claude-code', model: 'opus', effort: 'xhigh' }))
    localStorage.clear()
  })

  it('starts Claude Code on a 400k auto-compact window, and sends another when one is picked', async () => {
    localStorage.clear()
    const { el } = await mount({ workspace: WORKSPACE, variant: 'card' }, [ONLINE])
    expect(el.querySelector('[data-test=start-agent-autocompact-value]').textContent.trim()).toBe('400k (default)')
    const window = el.querySelector('#start-agent-autocompact')
    window.value = '5'
    window.dispatchEvent(new Event('input'))
    await settle()

    const go = [...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent))
    go.click()
    await settle()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ kind: 'claude-code', autocompact: '600k' }))
    // Remembered for this workspace, so its next launch opens on it.
    expect(JSON.parse(localStorage.getItem('agentrq:lastLaunch')).ws1.params['claude-code'].autocompact).toBe('600k')
    localStorage.clear()
  })

  it('the ACP gateway form offers an effort and no protocol, and a launch sends the effort', async () => {
    localStorage.clear()
    const { el } = await mount({ workspace: WORKSPACE, variant: 'card' }, [ONLINE])
    expect(el.querySelector('#start-agent-acp-effort')).toBeNull()
    el.querySelector('#start-agent-kind-acp-gateway').click()
    await settle()
    expect(el.querySelector('#start-agent-acp-version')).toBeNull()
    const effort = el.querySelector('#start-agent-acp-effort')
    effort.value = '4'
    effort.dispatchEvent(new Event('input'))
    await settle()

    const go = [...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent))
    go.click()
    await settle()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ kind: 'acp-gateway', effort: 'xhigh' }))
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
      const { el, text } = await mount({ workspace: FORK, variant: 'card' }, [ONLINE], [WORKSPACE, FORK])
      expect(el.querySelector('[data-test=fork-folder-note]').textContent).toBe(
        'Runs in a folder of its own — a folder will be made from /srv/app'
      )
      expect(text()).not.toMatch(/no working directory/)
      const go = [...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent))
      expect(go.disabled).toBe(false)
    })

    it('refuses when the parent has no folder to make it from, and links to the parent', async () => {
      const parent = { ...WORKSPACE, workingDirectory: '' }
      const { el, text } = await mount({ workspace: FORK, variant: 'card' }, [ONLINE], [parent, FORK])
      expect(text()).toMatch(/This fork's folder is made from Ops's, and Ops has no working directory\./)
      expect(text()).toMatch(/Set one in Ops's settings/)
      expect(el.querySelector('button[disabled]')).toBeTruthy()
    })

    it('shows the server\'s refusal from a machine whose agentrqd is too old', async () => {
      launchAgent.mockImplementationOnce(() => Promise.reject(new Error('update agentrqd on this machine to run a fork')))
      const { el, text } = await mount({ workspace: FORK, variant: 'card' }, [ONLINE], [WORKSPACE, FORK])
      ;[...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent)).click()
      await settle()
      expect(text()).toMatch(/update agentrqd on this machine to run a fork/)
    })
  })

  it('lists the available gateway agents under Agent, and a click fills it in', async () => {
    localStorage.clear()
    const { el } = await mount({ workspace: WORKSPACE, variant: 'card' }, [ONLINE])
    expect(el.querySelector('[data-test=start-agent-acp-agents]')).toBeNull()
    el.querySelector('#start-agent-kind-acp-gateway').click()
    await settle()

    const rows = [...el.querySelectorAll('[data-test=start-agent-acp-agents] li button')]
    // The registry's first, then the one only this machine reports.
    expect(rows.map((b) => b.querySelector('span span').textContent.trim())).toEqual(['Codex', 'Local'])
    expect(rows[0].textContent).toContain('OpenAI coding agent')
    rows[0].click()
    await settle()
    expect(el.querySelector('#start-agent-agent').value).toBe('codex-acp')
    expect(recordTelemetry).toHaveBeenCalledWith('ui_acp_agent_pick', 'ws1')

    const go = [...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent))
    go.click()
    await settle()
    expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ kind: 'acp-gateway', agent: 'codex-acp' }))
  })

  // The gateway refuses to install an agent with no checksum unless told to,
  // so the panel asks first and sends the answer.
  it('asks before installing an agent with no checksum', async () => {
    localStorage.clear()
    acpAgents = [{ id: 'crow-cli', name: 'crow-cli', runtimes: ['binary'], unverified: true }]
    try {
      const { el, text } = await mount({ workspace: WORKSPACE, variant: 'card' }, [ONLINE])
      el.querySelector('#start-agent-kind-acp-gateway').click()
      await settle()
      expect(el.querySelector('#start-agent-allow-unverified')).toBeNull()

      ;[...el.querySelectorAll('[data-test=start-agent-acp-agents] li button')].find((b) => b.textContent.includes('crow-cli')).click()
      await settle()
      const consent = el.querySelector('#start-agent-allow-unverified')
      expect(consent.checked).toBe(false)
      expect(text()).toContain('Install crow-cli without a checksum.')
      expect(text()).toContain('Confirm installing this agent without a checksum.')

      consent.click()
      await settle()
      const go = [...el.querySelectorAll('button')].find((b) => /Start an agent/i.test(b.textContent))
      go.click()
      await settle()
      expect(launchAgent).toHaveBeenLastCalledWith('ws1', expect.objectContaining({ agent: 'crow-cli', allowUnverified: true }))
    } finally {
      acpAgents = LOCAL_AGENTS
    }
  })
})
