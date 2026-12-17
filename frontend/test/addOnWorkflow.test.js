// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A workflow's events' triggers into an add-on's target (addOnFixture.js's
 * board) on the workflow's canvas: named by their target, badged with what
 * they make, and left out when their kind's add-on is off.
 */

import { describe, it, expect, vi, afterEach } from 'vitest'
import { createApp, h } from 'vue'
import { createPinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'wf1' } }),
  useRouter: () => ({ push: vi.fn() }),
}))
vi.mock('../addons/index.js', async () => ({ default: [(await import('./addOnFixture.js')).boards] }))

const triggers = {
  e1: [
    { id: 'r1', eventId: 'e1', workspaceId: '', targetKind: 'board', targetId: 'b1', title: 'Card it' },
    { id: 'r2', eventId: 'e1', workspaceId: '', targetKind: 'board', targetId: 'gone', title: 'Lost' },
    { id: 'r3', eventId: 'e1', workspaceId: '', targetKind: 'pin', targetId: 'p1', title: 'Pinned' },
    { id: 'r4', eventId: 'e1', workspaceId: 'ws1', title: 'Run it' },
  ],
}
const user = { id: 'u1', addons: ['boards'] }

vi.mock('../src/api', () => ({
  fetchUser: vi.fn(async () => user),
  getWorkflow: vi.fn(async () => ({ workflow: { id: 'wf1', name: 'release', startEventId: 'e1' } })),
  fetchWorkflowSteps: vi.fn(async () => ({ workflowSteps: [] })),
  fetchWorkflowTasks: vi.fn(async () => ({ tasks: [] })),
  fetchWorkflowText: vi.fn(async () => ({ text: '' })),
  fetchWorkflows: vi.fn(async () => ({ workflows: [] })),
  fetchEvents: vi.fn(async () => ({ events: [{ id: 'e1', name: 'deploy_requested' }] })),
  fetchEventTriggers: vi.fn(async (id) => ({ eventTriggers: triggers[id] ?? [] })),
  fetchWorkspaces: vi.fn(async () => ({ workspaces: [{ id: 'ws1', name: 'Payments' }] })),
  API_BASE_URL: '/api/v1',
}))

const settle = () => new Promise((resolve) => setTimeout(resolve, 30))
const apps = []

afterEach(() => {
  apps.splice(0).forEach((app) => app.unmount())
  document.body.innerHTML = ''
})

async function mount() {
  const { default: WorkflowDetailView } = await import('../src/views/WorkflowDetailView.vue')
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({ render: () => h(WorkflowDetailView) })
  app.use(createPinia())
  app.component('RouterLink', { setup: (_, { slots }) => () => h('a', {}, slots.default?.()) })
  app.directive('click-outside', {})
  app.mount(el)
  apps.push(app)
  await settle()
  await settle()
  return el
}

// Each box on the canvas: its badge, if any, its name and its task's title.
const nodes = (el) => [...el.querySelectorAll('[data-test="workflow-node"]')].map((n) =>
  ['badge', 'name', 'title'].map((part) => n.querySelector(`[data-test="node-${part}"]`)?.textContent.trim()))

describe('a workflow\'s global triggers into an add-on\'s target', () => {
  it('names each by its target, badged with what it makes, a kind that is off left out', async () => {
    const el = await mount()
    expect(nodes(el)).toEqual([
      ['Start event', undefined, 'deploy_requested'],
      ['card', 'Checkout', 'Card it'],
      ['card', '(board out of reach)', 'Lost'],
      [undefined, 'Payments', 'Run it'],
    ])
  })

  it('lists none while the add-on is off', async () => {
    vi.resetModules()
    user.addons = []
    const el = await mount()
    expect(nodes(el)).toEqual([
      ['Start event', undefined, 'deploy_requested'],
      [undefined, 'Payments', 'Run it'],
    ])
  })
})
