// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The picker itself: three columns on one grid, every row a pick, a search
 * where a list is long or takes an id typed in, and + for every other agent.
 */

import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { createPinia } from 'pinia'
import AgentPickerPanel from '../src/components/AgentPickerPanel.vue'
import { useTooltipStore } from '../src/stores/tooltipStore'
import { CLAUDE_CODE_AUTOCOMPACTS, CLAUDE_CODE_MODELS } from '../src/composables/useAgentLaunch'

const RAIL = [
  { id: 'claude-code', kind: 'terminal', name: 'Claude Code' },
  { id: 'codex-acp', kind: 'acp', name: 'Codex' },
]
const CATALOGUE = [
  { id: 'codex-acp', name: 'Codex' },
  { id: 'goose', name: 'goose', description: 'An open agent' },
  { id: 'cline', name: 'Cline' },
]
const LONG = [{ id: '', name: 'Default' }, ...Array.from({ length: 12 }, (_, i) => ({ id: `m${i}`, name: `Model ${i}`, group: i < 6 ? 'Alpha' : 'Beta' }))]

const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
let app

afterEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
})

function mount(props = {}, { selection = { agent: 'claude-code', model: '', effort: '', autocompact: '' }, pinia = null } = {}) {
  const sel = ref(selection)
  const live = ref({ agents: RAIL, catalogue: CATALOGUE, models: CLAUDE_CODE_MODELS, ...props })
  const el = document.createElement('div')
  document.body.appendChild(el)
  app = createApp({
    render: () => h(AgentPickerPanel, { ...live.value, modelValue: sel.value, 'onUpdate:modelValue': (v) => (sel.value = v) }),
  })
  if (pinia) app.use(pinia)
  app.mount(el)
  const q = (s) => el.querySelector(s)
  const click = async (s) => {
    q(s).click()
    await settle()
  }
  const type = async (input, value) => {
    input.value = value
    input.dispatchEvent(new Event('input'))
    await settle()
  }
  const key = async (input, k) => {
    input.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true }))
    await settle()
  }
  return { el, sel, live, q, click, type, key }
}

describe('AgentPickerPanel', () => {
  it('draws the rail, the chosen agent\'s models and its efforts, each pick checked', async () => {
    const { el, q } = mount()
    await settle()
    expect([...el.querySelectorAll('[data-agent]')].map((b) => b.dataset.agent)).toEqual(['claude-code', 'codex-acp', 'add'])
    expect(q('[data-agent=claude-code]').getAttribute('aria-checked')).toBe('true')
    expect(q('[data-agent=claude-code] [data-test=agent-logo-terminal]')).toBeTruthy()
    expect(q('[data-agent=codex-acp] [data-test=agent-logo-terminal]')).toBeNull()
    expect(q('[data-agent=codex-acp]').getAttribute('aria-label')).toBe('Codex · over ACP')
    // A short list is headed by the agent's name and kind.
    expect([...q('[aria-label=Model]').previousElementSibling.children].map((s) => s.textContent)).toEqual(['Claude Code', 'Terminal'])
    expect(q('[data-model=default]').getAttribute('aria-checked')).toBe('true')
    expect(q('[data-effort=default]').getAttribute('aria-checked')).toBe('true')
    expect(q('[data-test=agent-picker]').style.height).toBe('296px')
    expect(q('[data-test=agent-picker-autocompact]')).toBeNull()
  })

  it('leaves its height to the parent when given none', () => {
    const { q } = mount({ height: 0 })
    expect(q('[data-test=agent-picker]').style.height).toBe('')
  })

  it('picks a model, an effort and an auto-compact window', async () => {
    const { sel, q, click } = mount({ autocompacts: CLAUDE_CODE_AUTOCOMPACTS })
    await click('[data-model=opus]')
    await click('[data-effort=high]')
    expect(sel.value).toMatchObject({ agent: 'claude-code', model: 'opus', effort: 'high' })
    const select = q('[data-test=agent-picker-autocompact]')
    expect([...select.options].map((o) => o.textContent)).toContain('400k (default)')
    select.value = '600k'
    select.dispatchEvent(new Event('change'))
    await settle()
    expect(sel.value.autocompact).toBe('600k')
    expect(q('[data-model=opus]').getAttribute('aria-checked')).toBe('true')
  })

  it('searches a long list in its groups, and Enter picks the first match', async () => {
    const { el, sel, q, type, key } = mount({ models: LONG }, { selection: { agent: 'claude-code', model: 'm3', effort: '', autocompact: '' } })
    await settle()
    const search = q('input[aria-label="Search 12 Claude Code models"]')
    expect([...el.querySelectorAll('[aria-label=Model] p')].map((p) => p.textContent)).toEqual(['Alpha', 'Beta'])
    await type(search, 'model 7')
    expect([...el.querySelectorAll('[data-model]')].map((b) => b.dataset.model)).toEqual(['m7'])
    await key(search, 'Enter')
    expect(sel.value.model).toBe('m7')
    // Nothing found, and nothing to type in for Claude Code.
    await type(search, 'zzz')
    expect(q('[aria-label=Model]').textContent).toContain('No match')
    await key(search, 'Enter')
    expect(sel.value.model).toBe('m7')
  })

  it('takes a model id typed in for a gateway agent in a launch', async () => {
    const { el, sel, q, type, key, click } = mount(
      { launch: true, models: [{ id: '', name: 'Default' }, { id: 'gpt-5', name: 'GPT-5' }], note: 'Listed none yet.' },
      { selection: { agent: 'codex-acp', model: '', effort: 'low', autocompact: '' } }
    )
    await settle()
    const search = q('input[aria-label="Search 1 Codex models"]')
    expect(q('[aria-label=Model]').previousElementSibling.textContent).toContain('ACP')
    expect(q('[data-test=agent-picker-note]').textContent).toBe('Listed none yet.')
    await type(search, 'gpt-6-preview')
    // The note gives way while something is typed.
    expect(q('[data-test=agent-picker-note]')).toBeNull()
    expect(q('[data-model-typed]').textContent.replace(/\s+/g, ' ').trim()).toBe('Use gpt-6-preview')
    await key(search, 'Enter')
    expect(sel.value.model).toBe('gpt-6-preview')

    await type(search, 'gpt')
    await click('[data-model-typed]')
    expect(sel.value.model).toBe('gpt')
    // An id the daemon would refuse is not offered, and one listed is picked as listed.
    await type(search, '-bad id')
    expect(q('[data-model-typed]')).toBeNull()
    expect(el.textContent).toContain('No match')
    await type(search, 'gpt-5')
    expect(q('[data-model-typed]')).toBeNull()
  })

  it('asks a gateway agent with no models listed for one typed in, and says it is loading', async () => {
    const { q, live } = mount({ launch: true, models: [{ id: '', name: 'Default' }], loading: true, note: 'never shown while loading' },
      { selection: { agent: 'codex-acp', model: 'gone', effort: '', autocompact: '' } })
    await settle()
    expect(q('input[aria-label="Type a Codex model"]')).toBeTruthy()
    expect(q('[data-test=agent-picker-loading]').textContent).toBe("Loading Codex's models…")
    expect(q('[data-test=agent-picker-note]')).toBeNull()
    // No row is chosen when the model is not in the list.
    expect(q('[aria-checked=true][data-model]')).toBeNull()
    live.value = { ...live.value, loading: false }
    await settle()
    expect(q('[data-test=agent-picker-note]').textContent).toBe('never shown while loading')
  })

  it('brings a picked agent\'s own last choices back, else its defaults with the effort kept', async () => {
    const recall = (id) => (id === 'claude-code' ? { model: 'haiku', effort: 'low', autocompact: '200k' } : null)
    const { sel, q, click } = mount({ recall, launch: true }, { selection: { agent: 'codex-acp', model: 'gpt-5', effort: 'max', autocompact: '' } })
    await settle()
    await click('[data-agent=claude-code]')
    expect(sel.value).toEqual({ agent: 'claude-code', model: 'haiku', effort: 'low', autocompact: '200k' })
    await click('[data-agent=codex-acp]')
    expect(sel.value).toEqual({ agent: 'codex-acp', model: '', effort: 'low', autocompact: '' })
    // A list that takes a typed id is ready to type into.
    expect(document.activeElement).toBe(q('[aria-label=Model]').previousElementSibling.querySelector('input'))
    // Picking the agent already chosen changes nothing.
    await click('[data-agent=codex-acp]')
    expect(sel.value.effort).toBe('low')
  })

  it('without a recall, gives a picked agent its defaults', async () => {
    const { sel, click } = mount({}, { selection: { agent: 'codex-acp', model: 'gpt-5', effort: 'max', autocompact: '' } })
    await settle()
    await click('[data-agent=claude-code]')
    expect(sel.value).toEqual({ agent: 'claude-code', model: '', effort: 'max', autocompact: '' })
  })

  it('lists every agent from +, searched by name, id or description, those on the rail marked Added', async () => {
    const { el, sel, q, click, type, key } = mount()
    await click('[data-agent=add]')
    const search = q('input[aria-label="Search agents"]')
    expect(document.activeElement).toBe(search)
    expect(q('[data-agent=add]').getAttribute('aria-expanded')).toBe('true')
    // Those already on the rail are listed too, marked.
    expect([...el.querySelectorAll('[data-add]')].map((b) => b.dataset.add)).toEqual(['codex-acp', 'goose', 'cline'])
    expect([...el.querySelectorAll('[data-add] [data-test=agent-added]')].map((b) => b.closest('[data-add]').dataset.add)).toEqual(['codex-acp'])
    expect(q('[data-test=agent-added]').textContent.trim()).toBe('Added')
    await type(search, 'codex')
    expect([...el.querySelectorAll('[data-add]')].map((b) => b.dataset.add)).toEqual(['codex-acp'])
    // Picking one selects it on the rail.
    await key(search, 'Enter')
    expect(sel.value.agent).toBe('codex-acp')
    expect(q('[data-agent=codex-acp]').getAttribute('aria-checked')).toBe('true')

    await click('[data-agent=add]')
    await type(q('input[aria-label="Search agents"]'), 'open agent')
    expect([...el.querySelectorAll('[data-add]')].map((b) => b.dataset.add)).toEqual(['goose'])
    await key(q('input[aria-label="Search agents"]'), 'Enter')
    expect(sel.value.agent).toBe('goose')
    expect(q('[data-test=agent-picker-add]')).toBeNull()

    await click('[data-agent=add]')
    await click('[data-add=cline]')
    expect(sel.value.agent).toBe('cline')
  })

  it('takes an agent id nothing lists, and closes on Escape', async () => {
    const { el, sel, q, click, type, key } = mount()
    await click('[data-agent=add]')
    const search = q('input[aria-label="Search agents"]')
    await type(search, 'my-agent')
    expect(q('[data-add-typed]').textContent.replace(/\s+/g, ' ').trim()).toMatch(/Use my-agent$/)
    await key(search, 'Enter')
    expect(sel.value.agent).toBe('my-agent')

    await click('[data-agent=add]')
    await type(q('input[aria-label="Search agents"]'), 'my-other')
    await click('[data-add-typed]')
    expect(sel.value.agent).toBe('my-other')

    // Nothing listed and nothing the daemon would take: no match, Enter does nothing.
    await click('[data-agent=add]')
    for (const query of ['-x', 'codex-acp', 'claude-code']) {
      await type(q('input[aria-label="Search agents"]'), query)
      expect(q('[data-add-typed]')).toBeNull()
    }
    await type(q('input[aria-label="Search agents"]'), '-x')
    expect(el.textContent).toContain('No match')
    await key(q('input[aria-label="Search agents"]'), 'Enter')
    expect(sel.value.agent).toBe('my-other')
    await key(q('input[aria-label="Search agents"]'), 'Escape')
    expect(q('[data-test=agent-picker-add]')).toBeNull()
    // + again closes it the way it opened.
    await click('[data-agent=add]')
    await click('[data-agent=add]')
    expect(q('[data-test=agent-picker-add]')).toBeNull()
  })

  it('falls back to the first agent on the rail when the chosen one is not on it', async () => {
    const { q } = mount({}, { selection: { agent: 'elsewhere', model: '', effort: '', autocompact: '' } })
    await settle()
    expect(q('[aria-label=Model]').previousElementSibling.textContent).toContain('Claude Code')
  })

  it('keeps the chosen model in view when the form picks another agent, even with + open', async () => {
    const { sel, q, click } = mount()
    await click('[data-agent=add]')
    sel.value = { ...sel.value, agent: 'codex-acp' }
    await settle()
    expect(q('[data-test=agent-picker-add]')).toBeTruthy()
    await click('[data-agent=add]')
    sel.value = { ...sel.value, agent: 'claude-code', model: 'opus' }
    await settle()
    expect(q('[data-model=opus]').getAttribute('aria-checked')).toBe('true')
  })

  it('names each agent on hover, and needs no store until it does', async () => {
    const pinia = createPinia()
    const { q, click } = mount({}, { pinia })
    const tooltip = useTooltipStore(pinia)
    q('[data-agent=codex-acp]').dispatchEvent(new MouseEvent('mouseenter'))
    expect(tooltip.text).toBe('Codex · over ACP')
    q('[data-agent=codex-acp]').dispatchEvent(new MouseEvent('mouseleave'))
    expect(tooltip.visible).toBe(false)
    q('[data-agent=add]').dispatchEvent(new MouseEvent('mouseenter'))
    expect(tooltip.text).toBe('Add an agent')
    await click('[data-agent=add]')
    expect(tooltip.visible).toBe(false)
    q('[data-agent=add]').dispatchEvent(new MouseEvent('mouseleave'))
    q('[data-agent=claude-code]').dispatchEvent(new MouseEvent('mouseenter'))
    expect(tooltip.text).toBe('Claude Code · in a terminal')
    await nextTick()
  })

  // A running agent's own lists, as AgentPickerChip opens it: no other agent is on offer.
  const RUNNING = [{ id: 'codex-acp', kind: 'acp', name: 'Codex' }]
  const ON_RUNNING = { selection: { agent: 'codex-acp', model: 'gpt-5', effort: 'low', autocompact: '' } }

  it('without a rail, names the one agent in the header and draws the lists it reports', async () => {
    const { sel, q, click } = mount({
      rail: false,
      agents: RUNNING,
      models: [{ id: 'gpt-5' }, { id: 'gpt-5-mini', name: 'GPT-5 mini' }],
      efforts: [{ id: 'low' }, { id: 'high', name: 'High', description: 'Thinks longer' }],
    }, ON_RUNNING)
    await settle()
    expect(q('[data-agent]')).toBeNull()
    const head = q('[aria-label=Model]').previousElementSibling
    expect(head.querySelector('[data-test=agent-logo]')).toBeTruthy()
    expect(head.textContent).toContain('Codex')
    // An agent's list may name nothing: its ids stand in.
    expect(q('[data-model=gpt-5]').textContent.trim()).toBe('gpt-5')
    expect(q('[data-effort=low]').textContent.trim()).toBe('low')
    expect(q('[data-effort=high]').getAttribute('title')).toBe('Thinks longer')
    expect(q('[data-effort=low]').hasAttribute('title')).toBe(false)
    // An effort, then a model: a pick only changes the selection, so the
    // person may pick in any order before closing the popover around it.
    await click('[data-effort=high]')
    await click('[data-model=gpt-5-mini]')
    expect(sel.value).toMatchObject({ model: 'gpt-5-mini', effort: 'high' })
    expect(q('[data-effort=high]').getAttribute('aria-checked')).toBe('true')
  })

  it('draws only the columns the agent offers', async () => {
    const { q, live } = mount({ rail: false, agents: RUNNING, models: [], efforts: [{ id: 'low', name: 'Low' }] }, ON_RUNNING)
    await settle()
    expect(q('[aria-label=Model]')).toBeNull()
    expect(q('[aria-label=Effort]').parentElement.className).toContain('flex-1')
    live.value = { ...live.value, models: [{ id: 'm', name: 'M' }], efforts: [] }
    await settle()
    expect(q('[aria-label=Effort]')).toBeNull()
    expect(q('[data-model=m]')).toBeTruthy()
  })

  // A task never moves between a terminal and ACP: the other kind is drawn,
  // said, and not picked.
  it('offers no agent of the kind that cannot be picked, nor + while that is ACP', async () => {
    const pinia = createPinia()
    const { q, click, sel, live } = mount({ offKind: 'acp' }, { pinia })
    const codex = q('[data-agent=codex-acp]')
    expect(codex.getAttribute('aria-disabled')).toBe('true')
    expect(codex.className).toContain('opacity-40')
    expect(q('[data-agent=claude-code]').getAttribute('aria-disabled')).toBe('false')
    expect(q('[data-agent=add]')).toBeNull()
    codex.dispatchEvent(new MouseEvent('mouseenter'))
    expect(useTooltipStore(pinia).text).toBe('Codex · over ACP · not while an agent runs in a terminal')
    await click('[data-agent=codex-acp]')
    expect(sel.value.agent).toBe('claude-code')

    live.value = { ...live.value, offKind: 'terminal' }
    await settle()
    expect(q('[data-agent=add]')).toBeTruthy()
    q('[data-agent=claude-code]').dispatchEvent(new MouseEvent('mouseenter'))
    expect(useTooltipStore(pinia).text).toBe('Claude Code · in a terminal · not while agents run over ACP')
    await click('[data-agent=claude-code]')
    await click('[data-agent=codex-acp]')
    expect(sel.value.agent).toBe('codex-acp')
  })

  // Where the agent stands takes the models' place: there are none to show
  // until it is signed in, and one not installed yet is installed by Start.
  it('says the agent is not signed in or not installed, in place of its models', async () => {
    const { q } = mount({ state: 'signInRequired', machineName: 'studio', models: [] }, { selection: { agent: 'codex-acp', model: '', effort: '', autocompact: '' } })
    await settle()
    const state = q('[data-test=agent-picker-state]')
    expect(state.getAttribute('role')).toBe('status')
    expect(state.dataset.state).toBe('signInRequired')
    expect(state.textContent).toContain('Not signed in on studio')
    expect(state.textContent).toContain('Sign in to list its models and start it.')
    app.unmount()
    document.body.innerHTML = ''

    const other = mount({ state: 'notInstalled', models: [] }, { selection: { agent: 'codex-acp', model: '', effort: '', autocompact: '' } })
    await settle()
    expect(other.q('[data-test=agent-picker-state]').textContent).toContain('Not installed yet')
  })
})
