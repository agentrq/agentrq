// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A browser agent's change to the workflow the person has open shows up on it.
 *
 * The join the unit tests cannot see: the agent's call goes through the real
 * WebMCP catalogue, and the page — loaded once on mount — has to re-read.
 * Before this, setting a start event and adding steps through WebMCP stayed
 * invisible until the person left the page and came back.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'wf1' } }),
  useRouter: () => ({ push: vi.fn() }),
}))

// What the server holds; the agent's calls below change it.
const server = {}
function reset() {
  server.workflow = { id: 'wf1', name: 'release', startEventId: '' }
  server.steps = []
  server.text = 'workflow release'
  server.tasks = []
  server.tasksFail = false
}

vi.mock('../src/api', () => ({
  getWorkflow: vi.fn(async () => ({ workflow: { ...server.workflow } })),
  updateWorkflow: vi.fn(async (_id, fields) => {
    Object.assign(server.workflow, fields)
    return { workflow: { ...server.workflow } }
  }),
  fetchWorkflowSteps: vi.fn(async () => ({ workflowSteps: server.steps.map((s) => ({ ...s })) })),
  createWorkflowStep: vi.fn(async (_id, step) => {
    const created = { id: `st${server.steps.length + 1}`, emitEventId: '', ...step }
    server.steps.push(created)
    return { workflowStep: created }
  }),
  deleteWorkflowStep: vi.fn(),
  fetchWorkflowTasks: vi.fn(async () => {
    if (server.tasksFail) throw new Error('Failed to fetch workflow tasks')
    return { tasks: server.tasks }
  }),
  fetchWorkflowText: vi.fn(async () => ({ text: server.text })),
  replaceWorkflowFromText: vi.fn(),
  fetchWorkflows: vi.fn(async () => ({ workflows: [{ ...server.workflow }] })),
  fetchEvents: vi.fn(async () => ({ events: [{ id: 'e1', name: 'deploy_requested' }, { id: 'e2', name: 'deploy_done' }] })),
  fetchEventTriggers: vi.fn(async () => ({ eventTriggers: [] })),
  fetchWorkspaces: vi.fn(async () => ({ workspaces: [{ id: 'ws1', name: 'Payments' }] })),
  API_BASE_URL: '/api/v1',
}))

const api = await import('../src/api')
const { default: WorkflowDetailView } = await import('../src/views/WorkflowDetailView.vue')
const { connectWebMCP } = await import('../src/composables/useWebMCP')
const { useToasts } = await import('../src/composables/useToasts')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))

let apps = []
let tools = {}

async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(WorkflowDetailView) })
  app.use(createPinia())
  app.component('RouterLink', { setup: (_, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  apps.push(app)
  await settle()
  return el
}

/** An agent calling a tool, through the same wiring the app registers. */
async function agentCalls(name, args) {
  await tools[name].execute(args, {})
  await settle()
}

beforeEach(async () => {
  apps.forEach((app) => app.unmount())
  apps = []
  document.body.innerHTML = ''
  localStorage.clear()
  reset()
  vi.clearAllMocks()

  const context = { registerTool: vi.fn().mockResolvedValue(undefined) }
  const router = { push: vi.fn(), resolve: () => ({ matched: [{}] }), currentRoute: { value: { path: '/workflows/wf1' } } }
  await connectWebMCP({ api, router, context })
  tools = Object.fromEntries(context.registerTool.mock.calls.map(([t]) => [t.name, t]))
})

describe('the open workflow page', () => {
  it('shows a start event and a step an agent added, without being left', async () => {
    const el = await mount()
    expect(el.textContent).toContain('Pick a start event')

    const nodes = () => [...el.querySelectorAll('[data-test="workflow-node"]')].map((n) => n.textContent.trim())

    await agentCalls('updateWorkflow', { workflowId: 'wf1', startEventId: 'e1' })
    expect(el.textContent).not.toContain('Pick a start event')
    expect(nodes()).toEqual([expect.stringContaining('deploy_requested')])

    await agentCalls('createWorkflowStep', { workflowId: 'wf1', eventId: 'e1', workspaceId: 'ws1', title: 'Ship it' })
    expect(nodes()).toHaveLength(2)
    expect(nodes()[1]).toContain('Payments')
  })

  it('marks a step that waits since its person left', async () => {
    server.workflow.startEventId = 'e1'
    server.steps = [
      { id: 'st1', eventId: 'e1', workspaceId: 'ws1', emitEventId: '', title: 'Ship it', status: 'paused' },
      { id: 'st2', eventId: 'e1', workspaceId: 'ws1', emitEventId: '', title: 'Tell them' },
    ]
    const none = api.fetchEventTriggers.getMockImplementation()
    api.fetchEventTriggers.mockImplementation(async (id) => ({ eventTriggers: id === 'e1' ? [{ id: 't1', eventId: 'e1', workspaceId: 'ws1', title: 'Global', status: 'paused' }] : [] }))
    const el = await mount()
    api.fetchEventTriggers.mockImplementation(none)
    const marked = [...el.querySelectorAll('[data-test=workflow-node]')].filter((n) => n.querySelector('[data-test=node-paused]'))
    expect(marked.map((n) => n.querySelector('[data-test=node-title]').textContent.trim()).sort()).toEqual(['Global', 'Ship it'])
    expect(el.querySelector('[data-test=node-paused]').title).toContain('Paused since its person left the account')
  })

  it('re-reads in place, without the loading screen', async () => {
    const el = await mount()

    const call = tools.updateWorkflow.execute({ workflowId: 'wf1', startEventId: 'e1' }, {})
    await Promise.resolve()
    expect(el.textContent).not.toContain('Loading workflow')
    await call
    await settle()
  })

  it('does not re-read for an agent that only looked', async () => {
    await mount()
    api.getWorkflow.mockClear()

    await agentCalls('getWorkflow', { workflowId: 'wf1' })
    api.getWorkflow.mockClear()
    await agentCalls('listWorkflows', {})

    expect(api.getWorkflow).not.toHaveBeenCalled()
  })

  it('refreshes the text view too, unless it holds unsaved edits', async () => {
    // Text mode is offered only once there is a start event.
    server.workflow.startEventId = 'e1'
    const el = await mount()
    const button = (label) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === label)
    el.querySelector('[data-test="workflow-mode-text"]').click()
    await settle()
    const textarea = () => el.querySelector('textarea')
    expect(textarea().value).toBe('workflow release')

    server.text = 'workflow release\nstep one'
    await agentCalls('updateWorkflow', { workflowId: 'wf1', startEventId: 'e1' })
    expect(textarea().value).toBe('workflow release\nstep one')

    textarea().value = 'my draft'
    textarea().dispatchEvent(new Event('input'))
    server.text = 'workflow release\nstep two'
    await agentCalls('updateWorkflow', { workflowId: 'wf1', startEventId: 'e1' })
    expect(textarea().value).toBe('my draft')
  })

  it('stops refreshing once the page is gone', async () => {
    await mount()
    apps.pop().unmount()
    api.getWorkflow.mockClear()

    await agentCalls('updateWorkflow', { workflowId: 'wf1', startEventId: 'e1' })

    expect(api.getWorkflow).not.toHaveBeenCalled()
  })

  it('inserts the event subject into a step title at the cursor', async () => {
    server.workflow.startEventId = 'e1'
    server.steps = [{ id: 'st1', eventId: 'e1', workspaceId: 'ws1', title: 'Fix  now', body: '', assignee: 'agent', emitEventId: '' }]
    const el = await mount()
    el.querySelector('[data-test="step-edit"]').click()
    await settle()
    const title = el.querySelector('input[placeholder="Update the changelog"]')
    expect(title.value).toBe('Fix  now')
    title.setSelectionRange(4, 4)
    const chip = el.querySelector('[data-test="step-insert-subject"]')
    chip.dispatchEvent(new MouseEvent('mouseenter'))
    chip.dispatchEvent(new MouseEvent('mouseleave'))
    chip.click()
    await settle()
    expect(title.value).toBe('Fix {{EVENT_SUBJECT}} now')
    expect(document.activeElement).toBe(title)
    expect(title.selectionStart).toBe('Fix {{EVENT_SUBJECT}}'.length)
  })

  it('offers the event subject only on a step of the start event, the one a hook can fire', async () => {
    server.workflow.startEventId = 'e1'
    server.steps = [
      { id: 'st1', eventId: 'e1', workspaceId: 'ws1', title: 'Deploy', body: '', assignee: 'agent', emitEventId: 'e2' },
      { id: 'st2', eventId: 'e2', workspaceId: 'ws1', title: 'Announce', body: '', assignee: 'agent', emitEventId: '' },
    ]
    const el = await mount()
    const edits = el.querySelectorAll('[data-test="step-edit"]')
    expect(edits).toHaveLength(2)
    edits[1].click()
    await settle()
    expect(el.querySelector('input[placeholder="Update the changelog"]').value).toBe('Announce')
    expect(el.querySelector('[data-test="step-insert-subject"]')).toBeNull()
  })

  it('groups its tasks by status, as the other run lists do', async () => {
    server.tasks = ['ongoing', 'blocked', 'cron', 'completed'].map((status, i) => ({ id: `t${i}`, workspaceId: 'ws1', title: status, status, createdAt: '2026-12-01T10:00:00Z' }))
    const el = await mount()
    expect(el.querySelector('[data-test="runs"]')).toBeNull()
    el.querySelector('[data-test="workflow-mode-runs"]').click()
    await settle()
    // The runs show with no start event yet: the picker is for the graph.
    expect(el.textContent).not.toContain('Pick a start event')
    const groups = [...el.querySelectorAll('[data-test="list-group-name"]')].map((n) => n.textContent)
    expect(groups).toEqual(['Ongoing', 'Blocked', 'Done', 'Scheduled'])
    // Done starts folded; every row's status is named, never only coloured.
    const icons = [...el.querySelectorAll('[data-test="run-row"] [data-test="status-icon"]')].map((i) => i.getAttribute('aria-label'))
    expect(icons).toEqual(['Ongoing', 'Blocked', 'Scheduled'])
    expect(el.querySelector('[data-test="run-title"]').textContent).toBe('ongoing')
  })

  it('says the runs did not load, with Try again; a failed quiet reload keeps the list', async () => {
    server.workflow.startEventId = 'e1'
    server.tasksFail = true
    const el = await mount()
    el.querySelector('[data-test="workflow-mode-runs"]').click()
    await settle()
    expect(el.querySelector('[data-test="runs-failed"]').textContent).toContain("The runs didn't load")
    // An agent's change re-reads quietly: still failing, it still says so.
    await agentCalls('updateWorkflow', { workflowId: 'wf1', name: 'release-2' })
    expect(el.querySelector('[data-test="runs-failed"]')).not.toBeNull()
    expect(useToasts().toasts.value.map((t) => t.message)).not.toContain('Failed to fetch workflow tasks')
    server.tasksFail = false
    el.querySelector('[data-test="runs-retry"]').click()
    await settle()
    expect(el.querySelector('[data-test="runs-empty"]').textContent).toContain('No runs yet')
    server.tasksFail = true
    await agentCalls('updateWorkflow', { workflowId: 'wf1', name: 'release-3' })
    expect(el.querySelector('[data-test="runs-empty"]')).not.toBeNull()
    expect(useToasts().toasts.value.map((t) => t.message)).toContain('Failed to fetch workflow tasks')
  })

  it('keeps unsaved text across a look at the runs', async () => {
    server.workflow.startEventId = 'e1'
    const el = await mount()
    const tab = (name) => el.querySelector(`[data-test="workflow-mode-${name}"]`).click()
    tab('text')
    await settle()
    const textarea = () => el.querySelector('textarea')
    textarea().value = 'my draft'
    textarea().dispatchEvent(new Event('input'))
    tab('runs')
    await settle()
    expect(textarea()).toBeNull()
    expect(el.textContent).toContain('No runs yet')
    api.fetchWorkflowText.mockClear()
    tab('text')
    await settle()
    expect(api.fetchWorkflowText).not.toHaveBeenCalled()
    expect(textarea().value).toBe('my draft')
  })
})
