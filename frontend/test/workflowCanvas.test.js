// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The workflow graph's cards and the step form they open: the one way to
 * build a workflow on every screen, since a phone has nothing to drag from.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'wf1' } }),
  useRouter: () => ({ push: vi.fn() }),
}))

const server = {}
vi.mock('../src/api', () => ({
  getWorkflow: vi.fn(async () => ({ workflow: { ...server.workflow } })),
  updateWorkflow: vi.fn(async () => ({ workflow: { ...server.workflow } })),
  fetchWorkflowSteps: vi.fn(async () => ({ workflowSteps: server.steps.map((s) => ({ ...s })) })),
  createWorkflowStep: vi.fn(async (_id, step) => ({ workflowStep: { id: 'new', ...step } })),
  deleteWorkflowStep: vi.fn(async () => ({})),
  fetchWorkflowTasks: vi.fn(async () => ({ tasks: [] })),
  fetchWorkflowText: vi.fn(async () => ({ text: '' })),
  replaceWorkflowFromText: vi.fn(),
  fetchEvents: vi.fn(async () => ({ events: ['merged', 'published', 'passed'].map((name, i) => ({ id: `e${i + 1}`, name })) })),
  fetchEventTriggers: vi.fn(async (id) => ({ eventTriggers: server.triggers[id] ?? [] })),
  fetchWorkspaces: vi.fn(async () => ({ workspaces: [
    { id: 'w1', name: 'docs', agentClient: { name: 'claude-code' } },
    { id: 'w2', name: 'qa' },
    { id: 'w3', name: 'docs-fork001', forkOfId: 'w1' },
  ] })),
  API_BASE_URL: '/api/v1',
}))

const toasts = vi.hoisted(() => ({ notifyError: vi.fn(), notifySuccess: vi.fn() }))
vi.mock('../src/composables/useToasts', () => ({ useToasts: () => toasts }))

const api = await import('../src/api')
const { useTooltipStore } = await import('../src/stores/tooltipStore')
const { default: WorkflowDetailView } = await import('../src/views/WorkflowDetailView.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 20))
const step = (id, eventId, workspaceId, title, emitEventId = '') =>
  ({ id, eventId, workspaceId, title, emitEventId, body: 'do it', assignee: 'agent', allowAllCommands: false })

let app, el, pinia
async function mount() {
  el = document.createElement('div')
  document.body.appendChild(el)
  pinia = createPinia()
  app = createApp({ render: () => h(WorkflowDetailView) })
  app.use(pinia)
  app.component('RouterLink', { props: ['to'], setup: (p, { slots }) => () => h('a', { href: p.to }, slots.default?.()) })
  app.mount(el)
  await settle()
}

const $ = (name) => el.querySelector(`[data-test="${name}"]`)
const $$ = (name) => [...el.querySelectorAll(`[data-test="${name}"]`)]
const titles = () => $$('node-title').map((n) => n.textContent)
const click = async (node) => { node.click(); await settle() }
const set = async (node, value) => {
  node.value = value
  node.dispatchEvent(new Event(node.tagName === 'SELECT' ? 'change' : 'input'))
  await settle()
}
const submit = async () => { $('step-form').querySelector('form').requestSubmit(); await settle() }
const pointer = (target, type, x, y, button = 0) =>
  target.dispatchEvent(new MouseEvent(type, { clientX: x, clientY: y, button, bubbles: true }))

beforeEach(() => {
  vi.clearAllMocks()
  server.workflow = { id: 'wf1', name: 'ship', startEventId: 'e1' }
  server.steps = [step('s1', 'e1', 'w1', 'Write the guide', 'e2'), step('s2', 'e1', 'w2', 'Test it'), step('s3', 'e2', 'w2', 'Announce it')]
  server.triggers = {}
})
afterEach(() => {
  app.unmount()
  document.body.innerHTML = ''
})

describe('the cards', () => {
  it('say who does what, each branch read to its end before the next', async () => {
    await mount()
    expect(titles()).toEqual(['merged', 'Write the guide', 'published', 'Announce it', 'Test it'])
    expect($$('node-badge').map((n) => n.textContent)).toEqual(['Start event', 'Event'])
    expect($$('node-name').map((n) => n.textContent)).toEqual(['docs', 'qa', 'qa'])
    // Only docs has an agent attached, so only its card has an icon.
    expect($$('agent-logo')).toHaveLength(1)
  })

  it('hang a branch on the line a workspace\'s forks do, and join a chain with a short one', async () => {
    await mount()
    const links = $$('workflow-node').map((n) => ['elbow', 'line', 'rail'].filter((l) => n.querySelector(`[data-test="stack-${l}"]`)).join('+'))
    expect(links).toEqual(['', 'elbow+rail', 'line+rail', 'line+rail', 'elbow'])
    expect($$('workflow-node').map((n) => n.style.getPropertyValue('--indent'))).toEqual(['0px', '24px', '24px', '24px', '24px'])
    // Every piece of a branch's line is at one x, whichever card draws it.
    const x = (name) => $$(name).map((l) => l.style.left)
    expect(new Set([...x('stack-elbow'), ...x('stack-rail')])).toEqual(new Set(['-15px']))
  })

  it('are all one width, so they line up', async () => {
    await mount()
    expect(new Set($$('workflow-node').map((n) => n.style.getPropertyValue('--w'))).size).toBe(1)
  })

  it('show the full name in a tooltip', async () => {
    await mount()
    const tooltip = useTooltipStore(pinia)
    const show = vi.spyOn(tooltip, 'show')
    const hide = vi.spyOn(tooltip, 'hide')
    $$('workflow-node')[1].dispatchEvent(new MouseEvent('mouseenter'))
    expect(show.mock.calls[0][1]).toBe('docs\nWorkspace · creates "Write the guide"')
    $$('workflow-node')[1].dispatchEvent(new MouseEvent('mouseleave'))
    expect(hide).toHaveBeenCalled()
  })

  it('link a global subscriber to its event, with nothing to edit', async () => {
    server.steps = []
    server.triggers = { e1: [{ id: 't1', eventId: 'e1', workspaceId: 'w1', title: 'Log it', emitEventId: 'e3' }] }
    await mount()
    expect(titles()).toEqual(['merged', 'Log it', 'passed'])
    const global = $$('workflow-node')[1]
    expect(global.querySelector('a').getAttribute('href')).toBe('/events/e1')
    expect(global.querySelector('button')).toBeNull()
    await click(global)
    expect($('step-form')).toBeNull()
    // Published outside this workflow, so no step of it can hang off it.
    expect($$('step-add')).toHaveLength(1)
  })

  it('say how to begin when there is only the start event', async () => {
    server.steps = []
    await mount()
    expect(el.textContent).toContain('Press + on the event to add the first step')
  })
})

describe('the step form', () => {
  it('adds a step to the event whose + was pressed', async () => {
    await mount()
    await click($$('step-add')[1])
    expect($('step-form').textContent).toContain('When published fires')

    await submit()
    expect(toasts.notifyError).toHaveBeenLastCalledWith('Choose a workspace')
    await set($('step-workspace'), 'w1')
    await submit()
    expect(toasts.notifyError).toHaveBeenLastCalledWith('Title is required')
    expect(api.createWorkflowStep).not.toHaveBeenCalled()

    await set($('step-form').querySelector('input[type=text]'), ' Post it ')
    await set($('step-form').querySelector('textarea'), 'Say it is out')
    await set($('step-emit'), 'e3')
    await click($('step-yolo-on'))
    await submit()
    expect(api.createWorkflowStep).toHaveBeenCalledWith('wf1', {
      eventId: 'e2', workspaceId: 'w1', emitEventId: 'e3', title: 'Post it', body: 'Say it is out', assignee: 'agent', allowAllCommands: true,
    })
    expect($('step-form')).toBeNull()
    expect(titles()).toContain('passed')
  })

  it('offers no fork as the workspace, since a merge deletes it', async () => {
    await mount()
    await click($$('step-add')[1])
    expect([...$('step-workspace').options].map((o) => o.textContent)).toEqual(['Choose a workspace…', 'docs', 'qa'])
  })

  it('offers only events that close no loop', async () => {
    await mount()
    await click($$('step-edit')[1]) // Announce it, which published fires
    expect([...$('step-emit').options].map((o) => o.textContent)).toEqual(['No event', 'passed'])
  })

  it('changes the event a step fires', async () => {
    await mount()
    await click($$('step-edit')[0])
    expect($('step-emit').value).toBe('e2')
    await set($('step-emit'), 'e3')
    await submit()
    expect(api.deleteWorkflowStep).toHaveBeenCalledWith('wf1', 's1')
    expect(api.createWorkflowStep.mock.calls[0][1]).toMatchObject({ title: 'Write the guide', emitEventId: 'e3' })
    expect(titles()).toContain('passed')
  })

  it('offers YOLO mode for an agent only, and saves none for a human', async () => {
    server.steps[0].allowAllCommands = true
    await mount()
    await click($$('step-edit')[0])
    expect($('step-form').textContent).toContain('YOLO mode')
    expect($('step-form').textContent).not.toContain('Allow all commands')
    await click($('step-assignee-human'))
    expect($('step-yolo-on')).toBeNull()
    await submit()
    expect(api.createWorkflowStep.mock.calls[0][1]).toMatchObject({ assignee: 'human', allowAllCommands: false })
  })

  it('opens from a press anywhere on the card', async () => {
    await mount()
    await click($$('workflow-node')[1])
    expect($('step-form').querySelector('input[type=text]').value).toBe('Write the guide')
  })

  it('inserts what the event carried, and closes on Cancel', async () => {
    await mount()
    await click($$('step-edit')[0])
    const tooltip = useTooltipStore(pinia)
    const show = vi.spyOn(tooltip, 'show')
    for (const name of ['step-insert-payload', 'step-insert-faq']) {
      $(name).dispatchEvent(new MouseEvent('mouseenter'))
      $(name).dispatchEvent(new MouseEvent('mouseleave'))
      await click($(name))
    }
    expect(show).toHaveBeenCalledTimes(2)
    const body = $('step-form').querySelector('textarea').value
    expect(body).toContain('{{EVENT_PAYLOAD}}')
    expect(body).toContain('{{EVENT_FAQ}}')
    await click([...$('step-form').querySelectorAll('button')].find((b) => b.textContent === 'Cancel'))
    expect($('step-form')).toBeNull()
    expect(api.createWorkflowStep).not.toHaveBeenCalled()
  })
})

describe('a step\'s own controls', () => {
  it('say what they do', async () => {
    await mount()
    const show = vi.spyOn(useTooltipStore(pinia), 'show')
    for (const name of ['step-clear', 'step-edit', 'step-delete']) {
      $(name).dispatchEvent(new MouseEvent('mouseenter'))
      $(name).dispatchEvent(new MouseEvent('mouseleave'))
    }
    expect(show.mock.calls.map((c) => c[1])).toEqual(['Clear: stop firing published', 'Edit step', 'Remove step'])
    // Only the step that fires an event has one to clear.
    expect($$('step-clear')).toHaveLength(1)
    expect($$('step-edit')).toHaveLength(3)
  })

  it('clear the event it fires, keeping the rest and where it was put', async () => {
    server.workflow.layout = JSON.stringify({ 'step:s1': { x: 400, y: 90 } })
    await mount()
    await click($('step-clear'))
    expect(api.deleteWorkflowStep).toHaveBeenCalledWith('wf1', 's1')
    expect(api.createWorkflowStep).toHaveBeenCalledWith('wf1', {
      eventId: 'e1', workspaceId: 'w1', emitEventId: '', title: 'Write the guide', body: 'do it', assignee: 'agent', allowAllCommands: false,
    })
    expect(JSON.parse(api.updateWorkflow.mock.calls[0][1].layout)).toEqual({ 'step:new': { x: 400, y: 90 } })
    expect(titles()).not.toContain('published')
    expect($('step-form')).toBeNull()
  })

  it('read the steps again when clearing fails half way', async () => {
    await mount()
    api.createWorkflowStep.mockRejectedValueOnce(new Error('no room'))
    api.fetchWorkflowSteps.mockClear()
    await click($('step-clear'))
    expect(toasts.notifyError).toHaveBeenCalledWith('no room')
    expect(api.fetchWorkflowSteps).toHaveBeenCalled()
  })

  it('remove the step once confirmed', async () => {
    await mount()
    await click($$('step-delete')[2])
    expect(api.deleteWorkflowStep).not.toHaveBeenCalled()
    const confirm = document.querySelector('[role=dialog]')
    expect(confirm.textContent).toContain('Remove Step')
    await click([...confirm.querySelectorAll('button')].at(-1))
    expect(api.deleteWorkflowStep).toHaveBeenCalledWith('wf1', 's2')
    expect(titles()).not.toContain('Test it')
  })
})

describe('moving a card', () => {
  const layout = () => JSON.parse(api.updateWorkflow.mock.calls.at(-1)[1].layout)

  it('saves where it was dropped, and does not open the step', async () => {
    await mount()
    expect($('layout-reset')).toBeNull()
    const card = $$('workflow-node')[1]
    card.style.position = 'absolute' // what lg:absolute does on a wide screen
    const left = parseInt(card.style.getPropertyValue('--x'))
    const top = parseInt(card.style.getPropertyValue('--y'))

    pointer(card, 'pointerdown', 100, 100)
    pointer(window, 'pointermove', 130, 150)
    pointer(window, 'pointerup', 130, 150)
    await click(card)
    expect(layout()).toEqual({ 'step:s1': { x: left + 30, y: top + 50 } })
    expect($('step-form')).toBeNull()

    await click(card)
    expect($('step-form')).not.toBeNull()
    await click([...$('step-form').querySelectorAll('button')].find((b) => b.textContent === 'Cancel'))

    await click($('layout-reset'))
    expect(layout()).toEqual({})
    expect($('layout-reset')).toBeNull()
  })

  it('takes a press that barely moves for a press', async () => {
    await mount()
    const card = $$('workflow-node')[1]
    card.style.position = 'absolute'
    pointer(card, 'pointerdown', 100, 100)
    pointer(window, 'pointermove', 102, 101)
    pointer(window, 'pointerup', 102, 101)
    await click(card)
    expect(api.updateWorkflow).not.toHaveBeenCalled()
    expect($('step-form')).not.toBeNull()
  })

  it('leaves the controls of a card to their own presses', async () => {
    server.triggers = { e1: [{ id: 't1', eventId: 'e1', workspaceId: 'w1', title: 'Log it' }] }
    await mount()
    $$('workflow-node').forEach((n) => { n.style.position = 'absolute' })
    for (const target of [$('step-add'), $('step-edit'), el.querySelector('a[href="/events/e1"]')]) {
      pointer(target, 'pointerdown', 100, 100)
      pointer(window, 'pointermove', 200, 200)
      pointer(window, 'pointerup', 200, 200)
    }
    await settle()
    expect(api.updateWorkflow).not.toHaveBeenCalled()
  })

  it('does nothing in the stack on a phone, nor with the right button', async () => {
    await mount()
    const card = $$('workflow-node')[1]
    pointer(card, 'pointerdown', 100, 100)
    pointer(window, 'pointermove', 200, 200)
    card.style.position = 'absolute'
    pointer(card, 'pointerdown', 100, 100, 2)
    pointer(window, 'pointermove', 200, 200)
    pointer(window, 'pointerup', 200, 200)
    await settle()
    expect(api.updateWorkflow).not.toHaveBeenCalled()
  })
})
