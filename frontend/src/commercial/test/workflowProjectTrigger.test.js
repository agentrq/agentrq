// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

/**
 * A global trigger into a team's project, drawn on a workflow's graph: it
 * names no workspace, so its box names the project, and says it makes an
 * issue, rather than reading as a trigger into a deleted workspace.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'wf1' } }),
  useRouter: () => ({ push: vi.fn() }),
}))

const triggers = []
vi.mock('../../api', () => ({
  getWorkflow: vi.fn(async () => ({ workflow: { id: 'wf1', name: 'release', startEventId: 'e1' } })),
  updateWorkflow: vi.fn(),
  fetchWorkflowSteps: vi.fn(async () => ({ workflowSteps: [] })),
  createWorkflowStep: vi.fn(),
  deleteWorkflowStep: vi.fn(),
  fetchWorkflowTasks: vi.fn(async () => ({ tasks: [] })),
  fetchWorkflowText: vi.fn(async () => ({ text: '' })),
  replaceWorkflowFromText: vi.fn(),
  fetchEvents: vi.fn(async () => ({ events: [{ id: 'e1', name: 'deploy_requested' }] })),
  fetchEventTriggers: vi.fn(async (id) => ({ eventTriggers: id === 'e1' ? triggers : [] })),
  fetchWorkspaces: vi.fn(async () => ({ workspaces: [{ id: 'ws1', name: 'Payments' }] })),
  listTeams: vi.fn(async () => ({ teams: [{ id: 't1', name: 'Core', projectsEnabled: true }] })),
  API_BASE_URL: '/api/v1',
}))
vi.mock('../projectApi', () => ({
  searchProjects: vi.fn(async () => ({ projects: [{ id: 'p1', name: 'Checkout', status: 'ongoing' }] })),
}))

const api = await import('../api')
const { default: WorkflowDetailView } = await import('../../views/WorkflowDetailView.vue')

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
let apps = []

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

const nodes = (el) => [...el.querySelectorAll('div.select-none.rounded-xl')].map((n) => n.textContent.replace(/\s+/g, ' ').trim())

afterEach(() => {
  apps.forEach((app) => app.unmount())
  apps = []
  document.body.innerHTML = ''
  triggers.length = 0
  vi.clearAllMocks()
})

describe('a global trigger into a project on the workflow graph', () => {
  it('names the project and says it makes an issue', async () => {
    triggers.push({ id: 'r1', eventId: 'e1', projectId: 'p1', title: 'Triage' })
    const el = await mount()
    const box = nodes(el).find((n) => n.includes('Checkout'))
    expect(box).toContain('issue')
    expect(el.textContent).not.toContain('(deleted workspace)')
  })

  it('says so when the project is out of reach', async () => {
    triggers.push({ id: 'r1', eventId: 'e1', projectId: 'gone', title: 'Triage' })
    const el = await mount()
    expect(el.textContent).toContain('(project out of reach)')
  })

  it('reads no teams while every trigger names a workspace', async () => {
    triggers.push({ id: 'r1', eventId: 'e1', workspaceId: 'ws1', title: 'Ship' })
    const el = await mount()
    expect(nodes(el).some((n) => n.includes('Payments') && n.includes('agent'))).toBe(true)
    expect(api.listTeams).not.toHaveBeenCalled()
  })
})
