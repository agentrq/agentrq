// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A workflow's page: its title row, as an event's or a hook's, with Edit
 * (name, description and start event, in the dialog New workflow uses) and
 * Delete.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

const push = vi.fn()
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'wf1' } }),
  useRouter: () => ({ push }),
}))

const server = {}
vi.mock('../src/api', () => ({
  getWorkflow: vi.fn(async () => ({ workflow: { ...server.workflow } })),
  updateWorkflow: vi.fn(async (_id, fields) => {
    if (server.refuse) throw new Error(server.refuse)
    Object.assign(server.workflow, fields)
    return { workflow: { ...server.workflow } }
  }),
  createWorkflow: vi.fn(),
  deleteWorkflow: vi.fn(async () => {
    if (server.refuseDelete) throw new Error('Failed to delete workflow')
    return true
  }),
  fetchWorkflowSteps: vi.fn(async () => ({ workflowSteps: [] })),
  createWorkflowStep: vi.fn(),
  deleteWorkflowStep: vi.fn(),
  fetchWorkflowTasks: vi.fn(async () => ({ tasks: [] })),
  fetchWorkflowText: vi.fn(async () => ({ text: 'workflow release' })),
  replaceWorkflowFromText: vi.fn(),
  fetchEvents: vi.fn(async () => ({ events: [{ id: 'e1', name: 'deploy_requested' }, { id: 'e2', name: 'deploy_done' }] })),
  fetchEventTriggers: vi.fn(async () => ({ eventTriggers: [] })),
  fetchWorkspaces: vi.fn(async () => ({ workspaces: [] })),
  API_BASE_URL: '/api/v1',
}))

const api = await import('../src/api')
const { default: WorkflowDetailView } = await import('../src/views/WorkflowDetailView.vue')
const { useToasts } = await import('../src/composables/useToasts')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const q = (root, test) => root.querySelector(`[data-test="${test}"]`)
const toasts = () => useToasts().toasts.value.map((t) => t.message)
const dialogButton = (label) => [...document.body.querySelectorAll('[role="dialog"] button')].find((b) => b.textContent.trim() === label)
const type = (input, value) => {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

let app
async function mount() {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const pinia = createPinia()
  setActivePinia(pinia)
  app = createApp({ render: () => h(WorkflowDetailView) })
  app.use(pinia)
  app.component('RouterLink', { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  await settle()
  return el
}

beforeEach(() => {
  server.workflow = { id: 'wf1', name: 'release', description: 'Ship it', startEventId: 'e1' }
  server.refuse = ''
  server.refuseDelete = false
  push.mockClear()
  vi.clearAllMocks()
})
afterEach(() => {
  app?.unmount()
  document.body.innerHTML = ''
  useToasts().toasts.value.splice(0)
})

describe('a workflow\'s title row', () => {
  it('links back to the list, names the workflow and says what it does', async () => {
    const el = await mount()
    const back = el.querySelector('h1 a')
    expect(back.getAttribute('href')).toBe('/workflows')
    expect(back.textContent).toBe('Workflows')
    expect(q(el, 'workflow-name').textContent).toBe('release')
    expect(q(el, 'workflow-description').textContent).toBe('Ship it')
    expect(q(el, 'workflow-edit').getAttribute('aria-label')).toBe('Edit workflow')
    expect(q(el, 'workflow-delete').getAttribute('aria-label')).toBe('Delete workflow')
  })

  it('edits the name, description and start event in a dialog', async () => {
    const el = await mount()
    const triggerReads = api.fetchEventTriggers.mock.calls.length
    q(el, 'workflow-edit').click()
    await settle()
    const dialog = q(document.body, 'workflow-modal')
    expect(dialog.textContent).toContain('Edit workflow')
    expect(q(dialog, 'workflow-name-input').value).toBe('release')
    expect(q(dialog, 'workflow-description-input').value).toBe('Ship it')
    expect(q(dialog, 'workflow-start-input').value).toBe('e1')
    type(q(dialog, 'workflow-name-input'), 'release_train')
    q(dialog, 'workflow-start-input').value = 'e2'
    q(dialog, 'workflow-start-input').dispatchEvent(new Event('change'))
    dialogButton('Save changes').click()
    await settle()
    expect(api.updateWorkflow).toHaveBeenCalledWith('wf1', { name: 'release_train', startEventId: 'e2' })
    expect(q(document.body, 'workflow-modal')).toBeNull()
    expect(q(el, 'workflow-name').textContent).toBe('release_train')
    expect(toasts()).toContain('Workflow saved')
    // The new start event's triggers are read for the graph; the text was not open.
    expect(api.fetchEventTriggers.mock.calls.length).toBeGreaterThan(triggerReads)
    expect(api.fetchWorkflowText).not.toHaveBeenCalled()
  })

  it('keeps the dialog open with the reason when the name is taken', async () => {
    server.refuse = 'name already exists: "deploy"'
    const el = await mount()
    q(el, 'workflow-edit').click()
    await settle()
    type(q(document.body, 'workflow-name-input'), 'deploy')
    dialogButton('Save changes').click()
    await settle()
    expect(q(document.body, 'workflow-modal').textContent).toContain('name already exists')
    expect(q(el, 'workflow-name').textContent).toBe('release')
    dialogButton('Cancel').click()
    await settle()
    expect(q(document.body, 'workflow-modal')).toBeNull()
  })

  it('re-reads the text after an edit, unless it holds unsaved changes', async () => {
    const el = await mount()
    q(el, 'workflow-mode-text').querySelector('input').click()
    await settle()
    expect(api.fetchWorkflowText).toHaveBeenCalledTimes(1)
    q(el, 'workflow-edit').click()
    await settle()
    type(q(document.body, 'workflow-description-input'), 'Ship it twice')
    dialogButton('Save changes').click()
    await settle()
    expect(api.fetchWorkflowText).toHaveBeenCalledTimes(2)

    type(el.querySelector('textarea'), 'workflow release\nmine')
    q(el, 'workflow-edit').click()
    await settle()
    type(q(document.body, 'workflow-description-input'), 'Ship it')
    dialogButton('Save changes').click()
    await settle()
    expect(api.fetchWorkflowText).toHaveBeenCalledTimes(2)
    expect(el.querySelector('textarea').value).toBe('workflow release\nmine')
  })

  it('deletes the workflow once confirmed, and stays when the server refuses', async () => {
    server.refuseDelete = true
    const el = await mount()
    q(el, 'workflow-delete').click()
    await settle()
    expect(document.body.textContent).toContain('Delete Workflow')
    dialogButton('Cancel').click()
    await settle()
    expect(dialogButton('Delete')).toBeUndefined()
    expect(api.deleteWorkflow).not.toHaveBeenCalled()

    q(el, 'workflow-delete').click()
    await settle()
    dialogButton('Delete').click()
    await settle()
    expect(toasts()).toContain('Failed to delete workflow')
    expect(push).not.toHaveBeenCalled()
    expect(dialogButton('Delete')).toBeUndefined()

    server.refuseDelete = false
    q(el, 'workflow-delete').click()
    await settle()
    dialogButton('Delete').click()
    await settle()
    expect(api.deleteWorkflow).toHaveBeenLastCalledWith('wf1')
    expect(toasts()).toContain('Workflow deleted')
    expect(push).toHaveBeenCalledWith('/workflows')
  })

  it('picks a start event with the shared field', async () => {
    server.workflow = { id: 'wf1', name: 'release', description: '' }
    const el = await mount()
    expect(q(el, 'workflow-description')).toBeNull()
    const pick = q(el, 'workflow-start-pick')
    expect(pick.getAttribute('aria-label')).toBe('Start event')
    pick.value = 'e2'
    pick.dispatchEvent(new Event('change'))
    await settle()
    expect(api.updateWorkflow).toHaveBeenCalledWith('wf1', { startEventId: 'e2' })
  })
})
